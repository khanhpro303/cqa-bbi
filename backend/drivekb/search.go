package drivekb

import (
	"cmp"
	"context"
	"database/sql"
	"log"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/sync/errgroup"
	"golang.org/x/text/unicode/norm"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/vietbui/chat-quality-agent/chatmemory"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/knowledge"
)

const (
	// MaxPassages is the most a search returns.
	MaxPassages = 10
	// neighbours is how many vectors one access tag proposes. It leaves room
	// for those that MySQL drops: replaced versions, removed notes and notes
	// the Google guard closes. Vectorize returns no more with metadata.
	neighbours = 50
	// vectorBudget leaves time for the word search when a service hangs.
	vectorBudget  = 10 * time.Second
	queriesAtOnce = 8
	maxQueryWords = 8
	// passageIDLength is the UUID a vectorID starts with.
	passageIDLength = 36
)

// ErrNoVectorStore says that no vector store is configured.
const ErrNoVectorStore = "vector_store_off"

// Asker loads whom passages would be shown to. Search asks again after the
// vector store has answered, because their rights may have changed by then.
type Asker func(tx *gorm.DB) (Reader, error)

// Question is one search.
type Question struct {
	Text  string
	Asker Asker
	Limit int
	// Exact is text that passages must hold as it is, such as a code: up to
	// half of the answer is for them, first. Empty asks for none.
	Exact string
	// Viewer is set when someone else looks at what Asker would get: an admin
	// who tries the search. They get only passages that they may read too.
	Viewer Asker
}

// Passage is a piece of a note that answers a question.
type Passage struct {
	File models.DriveKnowledgeFile
	// Position is where in its note it stands, from 0.
	Position int
	Heading  string
	Content  string
	// Open says that everyone who works here may read it. Whoever keeps or
	// shows it elsewhere must hide the others.
	Open bool
	// Score is the similarity the vector store gave. ByWords passages have
	// none: they hold words of the question.
	Score   float64
	ByWords bool
}

// SearchResult is what one reader finds, best first.
type SearchResult struct {
	Passages []Passage
	// Exact is how many of them, the first, hold Question.Exact.
	Exact int
	// Closed are the notes with a passage that the asker would get and the
	// viewer may not read, by name: their rank would hint at what they say.
	Closed []models.DriveKnowledgeFile
	// Problem is the error code that kept the search from using the meaning of
	// the question, or empty.
	Problem string
}

// Search returns the passages closest to the question that its asker may read.
//
// The vector store only proposes. What is current, who may read it and the
// text itself come from MySQL, read together after the store has answered.
// When too few of its proposals are readable, or it does not answer, passages
// with the words of the question fill up the rest.
func (s *Service) Search(ctx context.Context, tenantID string, q Question) (SearchResult, error) {
	out, err := s.search(ctx, tenantID, q)
	if err != nil {
		if ctx.Err() == nil {
			log.Printf("[drivekb] tenant=%s search: %v", tenantID, err)
		}
		return SearchResult{}, err
	}
	return out, nil
}

func (s *Service) search(ctx context.Context, tenantID string, q Question) (out SearchResult, err error) {
	limit := min(max(q.Limit, 1), MaxPassages)
	database := db.DB.WithContext(ctx)
	reader, err := q.Asker(database)
	if err != nil {
		return out, err
	}
	rules, notes, err := readableNotes(database, tenantID, reader)
	if err != nil || len(notes) == 0 {
		return out, err
	}
	var held []string
	for _, f := range notes {
		held = append(held, f.LiveTags...)
	}
	slices.Sort(held)
	scores, problem := s.nearest(ctx, tenantID, intersect(Readable(rules.Tags, reader), slices.Compact(held)), q.Text)
	out.Problem = problem
	err = database.Transaction(func(tx *gorm.DB) error {
		reader, err := q.Asker(tx)
		if err != nil {
			return err
		}
		rules, notes, err := readableNotes(tx, tenantID, reader)
		if err != nil {
			return err
		}
		proposals, err := s.proposed(tx, tenantID, notes, scores)
		if err != nil {
			return err
		}
		if q.Viewer != nil {
			viewer, err := q.Viewer(tx)
			if err != nil {
				return err
			}
			out.Closed = closedNotes(proposals[:min(len(proposals), limit)], rules, viewer)
			// The word search must not even look at these: finding a word in a
			// note tells that it is there.
			maps.DeleteFunc(notes, func(_ string, f models.DriveKnowledgeFile) bool { return !rules.CanRead(f, viewer) })
			proposals = slices.DeleteFunc(proposals, func(p Passage) bool { return !rules.CanRead(p.File, viewer) })
		}
		if q.Exact != "" {
			exact, err := holding(tx, tenantID, notes, q.Exact, (limit+1)/2)
			if err != nil {
				return err
			}
			out.Exact = len(exact)
			proposals = append(exact, slices.DeleteFunc(proposals, func(p Passage) bool { return slices.ContainsFunc(exact, p.same) })...)
		}
		out.Passages = proposals[:min(len(proposals), limit)]
		if len(out.Passages) < limit {
			words, err := byWords(tx, tenantID, notes, q.Text, limit)
			if err != nil {
				return err
			}
			for _, p := range words {
				if len(out.Passages) < limit && !slices.ContainsFunc(out.Passages, p.same) {
					out.Passages = append(out.Passages, p)
				}
			}
		}
		for i, p := range out.Passages {
			out.Passages[i].Open = rules.openToStaff(p.File)
		}
		return nil
	}, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	return out, err
}

// closedNotes returns the notes of passages that viewer may not read, by name.
func closedNotes(passages []Passage, rules Rules, viewer Reader) []models.DriveKnowledgeFile {
	var out []models.DriveKnowledgeFile
	for _, p := range passages {
		if !rules.CanRead(p.File, viewer) {
			out = append(out, p.File)
		}
	}
	slices.SortFunc(out, func(a, b models.DriveKnowledgeFile) int {
		return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.FileID, b.FileID))
	})
	return slices.CompactFunc(out, func(a, b models.DriveKnowledgeFile) bool { return a.FileID == b.FileID })
}

func (p Passage) same(other Passage) bool {
	return p.File.FileID == other.File.FileID && p.Heading == other.Heading && p.Content == other.Content
}

// rulesOf returns the rules of a tenant; false when no folder is connected.
func rulesOf(tx *gorm.DB, tenantID string) (Rules, bool, error) {
	var sources []models.DriveKnowledgeSource
	if err := tx.Select("google_guard").Where("tenant_id = ?", tenantID).Limit(1).Find(&sources).Error; err != nil || len(sources) == 0 {
		return Rules{}, false, err
	}
	rights, err := ListRights(tx.Statement.Context, tx, tenantID)
	return Rules{Tags: rights, GoogleGuard: sources[0].GoogleGuard}, err == nil, err
}

// readableNotes returns the notes r may read now, by file ID.
func readableNotes(tx *gorm.DB, tenantID string, r Reader) (Rules, map[string]models.DriveKnowledgeFile, error) {
	rules, connected, err := rulesOf(tx, tenantID)
	if err != nil || !connected {
		return Rules{}, nil, err
	}
	var files []models.DriveKnowledgeFile
	if err := tx.Where("tenant_id = ? AND is_folder = ? AND removed_at IS NULL AND loaded_md5 <> ''", tenantID, false).Find(&files).Error; err != nil {
		return Rules{}, nil, err
	}
	notes := map[string]models.DriveKnowledgeFile{}
	for _, f := range files {
		if rules.CanRead(f, r) {
			notes[f.FileID] = f
		}
	}
	return rules, notes, nil
}

// nearest asks the vector store for the passages closest to query under each
// tag and returns their scores by passage ID, or why it could not.
func (s *Service) nearest(ctx context.Context, tenantID string, tags []string, query string) (map[string]float64, string) {
	if s.index == nil {
		return nil, ErrNoVectorStore
	}
	ctx, cancel := context.WithTimeout(ctx, vectorBudget)
	defer cancel()
	found := make([][]chatmemory.VectorHit, len(tags))
	vector, err := s.embed(ctx, tenantID, query)
	if err != nil {
		err = coded(ErrEmbedding, err)
	} else {
		group, ctx := errgroup.WithContext(ctx)
		group.SetLimit(queriesAtOnce)
		for i, tag := range tags {
			group.Go(func() (err error) {
				found[i], err = s.index.Query(ctx, vector, map[string]string{"tenant_id": tenantID, "acl": tag}, neighbours)
				return err
			})
		}
		if err = group.Wait(); err != nil {
			err = coded(ErrVectorStore, err)
		}
	}
	if err != nil {
		// The code only: these services may repeat the question or a note in
		// their errors. Loading notes uses them too and logs the cause.
		log.Printf("[drivekb] tenant=%s search by meaning: %s (timeout: %v)", tenantID, CodeOf(err), ctx.Err() != nil)
		return nil, CodeOf(err)
	}
	scores := map[string]float64{}
	for _, hits := range found {
		for _, h := range hits {
			// A passage has one vector per tag, all with the same score.
			if len(h.ID) > passageIDLength {
				scores[h.ID[:passageIDLength]] = h.Score
			}
		}
	}
	return scores, ""
}

// proposed keeps the passages of scores that belong to the loaded version of
// one of notes, best first.
func (s *Service) proposed(tx *gorm.DB, tenantID string, notes map[string]models.DriveKnowledgeFile, scores map[string]float64) ([]Passage, error) {
	if len(scores) == 0 {
		return nil, nil
	}
	ids := make([]string, 0, len(scores))
	for id := range scores {
		ids = append(ids, id)
	}
	var chunks []models.DriveKnowledgeChunk
	if err := tx.Select("id", "file_id", "version", "position", "heading", "content", "embed_hash").Where("tenant_id = ? AND id IN ?", tenantID, ids).
		Order("file_id, position").Find(&chunks).Error; err != nil {
		return nil, err
	}
	var out []Passage
	for _, c := range chunks {
		f, ok := notes[c.FileID]
		// Scores of another embedding model mean nothing for this question.
		// The index key can't tell: renaming a note clears it too.
		if ok && f.Version == c.Version && c.EmbedHash == digest(s.embedModel, embedInput(f.Title, passage{Heading: c.Heading, Content: c.Content})) {
			out = append(out, Passage{File: f, Position: c.Position, Heading: c.Heading, Content: c.Content, Score: scores[c.ID]})
		}
	}
	slices.SortStableFunc(out, func(a, b Passage) int { return cmp.Compare(b.Score, a.Score) })
	return out, nil
}

// byWords ranks the passages of notes by how many words of query they hold.
func byWords(tx *gorm.DB, tenantID string, notes map[string]models.DriveKnowledgeFile, query string, limit int) ([]Passage, error) {
	words := queryWords(query)
	if len(words) == 0 {
		return nil, nil
	}
	args := make([]any, len(words))
	for i, word := range words {
		args[i] = "%" + word + "%"
	}
	matched := strings.TrimSuffix(strings.Repeat("(CONCAT_WS(' ', f.title, c.heading, c.content) LIKE ?) + ", len(words)), " + ")
	return ranked(tx, tenantID, notes, matched, args, limit)
}

// holding returns passages of notes that hold text as whole words, whatever
// the case: BH-05 is not in BH-050. A bare number is whole between letters too:
// 807 is in FF807, 1.200.000 in 1.200.000đ. Those that say it themselves come
// before those whose note is named so.
func holding(tx *gorm.DB, tenantID string, notes map[string]models.DriveKnowledgeFile, text string, limit int) ([]Passage, error) {
	text = norm.NFC.String(text) // as notes are stored
	word := `[\p{L}\p{N}]`
	if !strings.ContainsFunc(text, unicode.IsLetter) {
		word = `\p{N}`
	}
	whole := "(?<!" + word + ")" + regexp.QuoteMeta(text) + "(?!" + word + ")"
	return ranked(tx, tenantID, notes, "(INSTR(CONCAT_WS(' ', c.heading, c.content), ?) > 0 AND REGEXP_LIKE(CONCAT_WS(' ', c.heading, c.content), ?, 'i')) * 2 + "+
		"(INSTR(f.title, ?) > 0 AND REGEXP_LIKE(f.title, ?, 'i'))", []any{text, whole, text, whole}, limit)
}

// ranked returns the passages of notes that matched, an SQL number with args,
// counts above 0, the highest first.
func ranked(tx *gorm.DB, tenantID string, notes map[string]models.DriveKnowledgeFile, matched string, args []any, limit int) ([]Passage, error) {
	versions := make([]string, 0, len(notes))
	for _, f := range notes {
		versions = append(versions, f.Version)
	}
	var rows []struct {
		FileID   string
		Position int
		Heading  string
		Content  string
	}
	// GORM logs slow and failed statements with their values, here the question.
	quiet := tx.Session(&gorm.Session{Logger: tx.Logger.LogMode(logger.Silent)})
	if err := quiet.Table("drive_knowledge_chunks AS c").Select("c.file_id, c.position, c.heading, c.content, "+matched+" AS matched", args...).
		Joins("JOIN drive_knowledge_files AS f ON f.tenant_id = c.tenant_id AND f.file_id = c.file_id").
		Where("c.tenant_id = ? AND c.version IN ?", tenantID, versions).Having("matched > 0").
		Order("matched DESC, f.modified_at DESC, c.file_id, c.position").Limit(limit).Scan(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]Passage, len(rows))
	for i, row := range rows {
		out[i] = Passage{File: notes[row.FileID], Position: row.Position, Heading: row.Heading, Content: row.Content, ByWords: true}
	}
	return out, nil
}

// queryWords returns the most telling distinct words of query: those with a
// digit, such as product codes, then the longest. They hold letters and digits
// only, so they need no escaping in LIKE.
func queryWords(query string) []string {
	words := strings.FieldsFunc(knowledge.NormalizeTag(query), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	words = slices.DeleteFunc(words, func(w string) bool { return utf8.RuneCountInString(w) < 2 })
	slices.Sort(words)
	words = slices.Compact(words)
	weight := func(w string) int {
		if strings.ContainsFunc(w, unicode.IsDigit) {
			return 1000
		}
		return utf8.RuneCountInString(w)
	}
	slices.SortStableFunc(words, func(a, b string) int { return cmp.Compare(weight(b), weight(a)) })
	return words[:min(len(words), maxQueryWords)]
}
