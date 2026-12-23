package drivekb

import (
	"context"
	"crypto/md5"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"unicode/utf8"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/vietbui/chat-quality-agent/chatmemory"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
)

const (
	vectorBatch = 20
	sweepBatch  = 200
	// giveUpAfter stops a run when this many notes in a row fail to embed:
	// the service behind it is down, not the notes.
	giveUpAfter = 5
)

// nextToLoad finds one note whose current version is not loaded yet, whose
// tags grant access to someone, and whose turn it is.
func (s *Service) nextToLoad(ctx context.Context, src models.DriveKnowledgeSource) (models.DriveKnowledgeFile, bool, error) {
	var f models.DriveKnowledgeFile
	rights, err := ListRights(ctx, db.DB, src.TenantID)
	if err != nil || len(rights) == 0 {
		return f, false, err
	}
	known, _ := json.Marshal(RightTags(rights))
	err = db.DB.WithContext(ctx).
		Where("tenant_id = ? AND is_folder = ? AND removed_at IS NULL AND tags_md5 = md5", src.TenantID, false).
		Where("loaded_md5 <> md5 OR index_key <> ?", s.indexKey).
		Where("size_bytes <= ?", int64(src.MaxFileKB)<<10).
		Where("retry_at IS NULL OR retry_at <= ?", s.now()).
		Where("JSON_OVERLAPS(access_tags, CAST(? AS JSON))", string(known)).
		Order("modified_at DESC, file_id").Take(&f).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return f, false, nil
	}
	return f, err == nil, err
}

// load loads the due notes one by one, for at most loadRunLimit. The rest
// waits for the next run.
func (s *Service) load(ctx context.Context, src *models.DriveKnowledgeSource, client *driveClient) error {
	deadline := s.now().Add(loadRunLimit)
	failures := 0
	for s.now().Before(deadline) {
		f, found, err := s.nextToLoad(ctx, *src)
		if err != nil {
			return err
		}
		if !found {
			return s.finishLoad(ctx, src)
		}
		err = s.loadFile(ctx, *src, client, f)
		if err == nil {
			failures = 0
			continue
		}
		if errors.Is(err, errLeaseLost) {
			return err
		}
		if saveErr := s.fileFailed(ctx, *src, f, err); saveErr != nil {
			return saveErr
		}
		if code := CodeOf(err); code == ErrEmbedding || code == ErrVectorStore {
			if failures++; failures >= giveUpAfter {
				return err
			}
		}
	}
	return nil
}

func (s *Service) finishLoad(ctx context.Context, src *models.DriveKnowledgeSource) error {
	return s.guarded(ctx, *src, func(tx *gorm.DB) error {
		if err := updateSource(tx, src.TenantID, map[string]any{"error": "", "error_count": 0}); err != nil {
			return err
		}
		// A request made while this run was working stays open.
		return tx.Model(&models.DriveKnowledgeSource{}).
			Where("tenant_id = ? AND sync_requested_at <= ?", src.TenantID, src.CheckedAt).
			Update("sync_requested_at", nil).Error
	})
}

// loadFile replaces the passages of one note. The new version is written
// next to the old one and takes over in one update, so readers always see a
// complete note. Version and passage IDs follow from the content, which
// makes a repeated attempt overwrite itself.
func (s *Service) loadFile(ctx context.Context, src models.DriveKnowledgeSource, client *driveClient, f models.DriveKnowledgeFile) error {
	data, err := client.content(ctx, f.FileID, 0, int64(src.MaxFileKB)<<10)
	if err != nil {
		return err
	}
	if sum := md5.Sum(data); hex.EncodeToString(sum[:]) != f.MD5 {
		return coded(ErrChanged, errors.New("the note changed after the last check"))
	}
	// Tags are taken from these exact bytes, so text and rights always
	// belong to the same version.
	n := parseNote(data)
	title := noteTitle(n, f.Name)
	version := uuid.NewSHA1(uuid.Nil, []byte(digest(f.TenantID, f.FileID, f.MD5, title, s.indexKey))).String()
	passages := splitPassages(n.Body)
	chunks := make([]models.DriveKnowledgeChunk, len(passages))
	for i, p := range passages {
		input := embedInput(title, p)
		chunk := models.DriveKnowledgeChunk{
			ID:       uuid.NewSHA1(uuid.Nil, fmt.Appendf(nil, "%s/%d", version, i)).String(),
			TenantID: f.TenantID, FileID: f.FileID, Version: version, Position: i, Heading: p.Heading, Content: p.Content,
			Tags: n.Access, EmbedHash: digest(s.embedModel, input),
		}
		if s.index != nil {
			if chunk.Vector, err = s.vectorFor(ctx, f.TenantID, chunk.EmbedHash, input); err != nil {
				return err
			}
		}
		chunks[i] = chunk
	}
	if len(chunks) > 0 {
		if err := s.guarded(ctx, src, func(tx *gorm.DB) error {
			return tx.Clauses(clause.OnConflict{UpdateAll: true}).CreateInBatches(&chunks, 50).Error
		}); err != nil {
			return err
		}
	}
	if err := s.upsertVectors(ctx, chunks); err != nil {
		return err
	}
	now := s.now()
	return s.guarded(ctx, src, func(tx *gorm.DB) error {
		return tx.Model(&models.DriveKnowledgeFile{}).
			Where("tenant_id = ? AND file_id = ? AND md5 = ? AND removed_at IS NULL", f.TenantID, f.FileID, f.MD5).
			Updates(map[string]any{
				"version": version, "loaded_md5": f.MD5, "index_key": s.indexKey, "title": title, "loaded_at": now,
				"access_tags": models.KnowledgeTagList(n.Access), "live_tags": models.KnowledgeTagList(n.Access), "tag_error": n.Err,
				"char_count": utf8.RuneCountInString(n.Body), "chunk_count": len(chunks), "error": "", "retry_at": nil, "retry_count": 0,
			}).Error
	})
}

func embedInput(title string, p passage) string {
	if p.Heading == "" {
		return title + "\n\n" + p.Content
	}
	return title + "\n" + p.Heading + "\n\n" + p.Content
}

// vectorFor reuses the embedding of an identical passage, from an earlier
// version, a moved note or a failed attempt.
func (s *Service) vectorFor(ctx context.Context, tenantID, hash, input string) ([]byte, error) {
	var same models.DriveKnowledgeChunk
	err := db.DB.WithContext(ctx).Select("vector").
		Where("tenant_id = ? AND embed_hash = ? AND vector IS NOT NULL", tenantID, hash).Take(&same).Error
	if err == nil {
		return same.Vector, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	vector, err := s.embed(ctx, tenantID, input)
	if err != nil {
		return nil, coded(ErrEmbedding, err)
	}
	return encodeVector(vector), nil
}

func (s *Service) upsertVectors(ctx context.Context, chunks []models.DriveKnowledgeChunk) error {
	if s.index == nil {
		return nil
	}
	var docs []chatmemory.VectorDoc
	for _, c := range chunks {
		for _, tag := range c.Tags {
			docs = append(docs, chatmemory.VectorDoc{
				ID: vectorID(c.ID, tag), Vector: decodeVector(c.Vector), Text: c.Content,
				Metadata: map[string]string{"tenant_id": c.TenantID, "acl": tag, "document_id": c.FileID},
			})
		}
	}
	for len(docs) > 0 {
		n := min(len(docs), vectorBatch)
		if err := s.index.Upsert(ctx, docs[:n]); err != nil {
			return coded(ErrVectorStore, err)
		}
		docs = docs[n:]
	}
	return nil
}

// vectorID gives a passage one vector per access tag, because the vector
// stores only filter on equality. It stays under Vectorize's 64 bytes.
func vectorID(chunkID, tag string) string { return chunkID + "-" + digest(tag)[:16] }

func encodeVector(v []float32) []byte {
	out := make([]byte, 0, 4*len(v))
	for _, x := range v {
		out = binary.LittleEndian.AppendUint32(out, math.Float32bits(x))
	}
	return out
}

func decodeVector(b []byte) []float32 {
	out := make([]float32, len(b)/4)
	for i := range out {
		out[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[4*i:]))
	}
	return out
}

// sweep purges notes removed longer than purgeAfter ago and every passage
// that belongs to no current note version. Nothing here is visible to
// readers any more, so a failure only means trying again later. Only the
// lease holder may do it: to anyone else, passages that another worker is
// loading right now look stale.
func (s *Service) sweep(ctx context.Context, src models.DriveKnowledgeSource) error {
	if err := s.guarded(ctx, src, func(tx *gorm.DB) error {
		return tx.Where("tenant_id = ? AND removed_at < ?", src.TenantID, s.now().Add(-purgeAfter)).
			Delete(&models.DriveKnowledgeFile{}).Error
	}); err != nil {
		return err
	}
	for {
		var stale []models.DriveKnowledgeChunk
		if err := db.DB.WithContext(ctx).Table("drive_knowledge_chunks AS c").Select("c.id, c.tags").
			Joins("LEFT JOIN drive_knowledge_files AS f ON f.tenant_id = c.tenant_id AND f.file_id = c.file_id AND f.version = c.version").
			Where("c.tenant_id = ? AND f.file_id IS NULL", src.TenantID).Limit(sweepBatch).Find(&stale).Error; err != nil {
			return err
		}
		if len(stale) == 0 {
			return nil
		}
		ids := make([]string, len(stale))
		var vectors []string
		for i, c := range stale {
			ids[i] = c.ID
			for _, tag := range c.Tags {
				vectors = append(vectors, vectorID(c.ID, tag))
			}
		}
		if s.index != nil {
			for len(vectors) > 0 {
				n := min(len(vectors), vectorBatch)
				if err := s.index.Delete(ctx, vectors[:n]); err != nil {
					return err
				}
				vectors = vectors[n:]
			}
		}
		if err := s.guarded(ctx, src, func(tx *gorm.DB) error {
			return tx.Where("id IN ?", ids).Delete(&models.DriveKnowledgeChunk{}).Error
		}); err != nil {
			return err
		}
	}
}
