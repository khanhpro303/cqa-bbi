package worksuggest

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"runtime/debug"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

// Managers is the audience of the owner and the admins: they share one look,
// which reads what every admin may.
const Managers = "managers"

const (
	// lookRounds bounds how often one look has the AI look around the app, each
	// time afresh but for its notes, and lookAgain the looks of a day after the
	// first. Messages that are still to read may take more, up to maxRounds.
	lookRounds = 4
	lookAgain  = 1
	maxRounds  = 12
	// roundTimeout bounds one of them, askTimeout one that only reads messages.
	roundTimeout = 4 * time.Minute
	askTimeout   = 3 * time.Minute

	noteDays           = 14
	notesMax           = 30
	pastDays           = 30
	pastOpen, pastDone = 40, 20
	// pagesMax bounds the page names a look leaves for its settings.
	pagesMax = 40
)

// note is what the AI wrote down for its next looks, with the groups whose
// messages it had read by then.
type note struct {
	Day    string   `json:"day"`
	Note   string   `json:"note"`
	Groups []string `json:"groups,omitempty"`
}

// past is an earlier suggestion.
type past struct {
	ID    string         `json:"id"`
	Title string         `json:"title"`
	Todo  string         `json:"todo"`
	At    string         `json:"at,omitempty"`
	Since string         `json:"since"`
	State string         `json:"state"`
	Said  map[string]int `json:"said,omitempty"`
}

// Page is a page of the app as the AI is given it to begin with.
type Page struct {
	Code string          `json:"id"`
	Page string          `json:"page"`
	Says json.RawMessage `json:"says"`
}

type groupInput struct {
	Group    string `json:"group"`
	Messages []line `json:"messages"`
}

// input is everything a round gives the AI.
type input struct {
	Now       string       `json:"now"`
	For       string       `json:"for"`
	App       []Page       `json:"app"`
	Groups    []groupInput `json:"groups"`
	Notes     []note       `json:"notes"`
	Suggested []past       `json:"suggested"`
	More      string       `json:"more,omitempty"`
	Tools     []Tool       `json:"tools"`
	Teachings []string     `json:"teachings"`
}

// look is one look through the app for somebody.
type look struct {
	*looker
	audience string
	state    models.WorkSuggestionLook
	person   Person
	places   map[string]place
	notes    []note
	// groups are the chosen ones they may read, by ID, in the order to read them.
	groups []string
	// behind are those with messages still to read, trouble why one is not read.
	behind  map[string]bool
	trouble map[string]string
	pages   []string
	// saved: a round came to its end, so this counts as a look.
	saved bool
	// first: nothing of the day's budget was spent before it.
	first bool
}

// audience is somebody to look for, and when that was done last.
type audience struct {
	id   string
	last *time.Time
}

// audiences are all there are, those who wait the longest first.
func (r *looker) audiences(ctx context.Context, groups []models.WorkSuggestionGroup) ([]audience, error) {
	conn := db.DB.WithContext(ctx)
	var members []models.UserTenant
	if err := conn.Where("tenant_id = ?", r.tenantID).Order("user_id").Find(&members).Error; err != nil {
		return nil, err
	}
	if err := r.begin(conn, members, groups); err != nil {
		return nil, err
	}
	var looks []models.WorkSuggestionLook
	if err := conn.Select("audience", "looked_at").Where("tenant_id = ?", r.tenantID).Find(&looks).Error; err != nil {
		return nil, err
	}
	out := []audience{{id: Managers}}
	for _, m := range members {
		if looksAlone(m) {
			out = append(out, audience{id: m.UserID})
		}
	}
	for i := range out {
		if at := slices.IndexFunc(looks, func(l models.WorkSuggestionLook) bool { return l.Audience == out[i].id }); at >= 0 {
			out[i].last = looks[at].LookedAt
		}
	}
	slices.SortStableFunc(out, func(a, b audience) int {
		switch {
		case a.last == nil || b.last == nil:
			return cmp.Compare(boolInt(a.last != nil), boolInt(b.last != nil))
		}
		return a.last.Compare(*b.last)
	})
	return out, nil
}

// looksAlone reports whether the AI looks for the member alone.
func looksAlone(m models.UserTenant) bool {
	return !isManager(m.Role) && models.HasMemberPermission(m.Role, m.Permissions, models.PermWorkSuggestions, "r")
}

// begin notes where members who are new to it begin to read: after what was read
// of the groups before, which was suggested from then. Groups nobody had read
// yet they read from the beginning, as the managers do.
func (r *looker) begin(conn *gorm.DB, members []models.UserTenant, groups []models.WorkSuggestionGroup) error {
	places, rows := map[string]place{}, []models.WorkSuggestionLook{}
	for _, g := range groups {
		if g.ReadTo != nil {
			places[g.GroupID] = place{g.ReadTo, g.ReadToID}
		}
	}
	for _, m := range members {
		if looksAlone(m) {
			rows = append(rows, models.WorkSuggestionLook{TenantID: r.tenantID, Audience: m.UserID, Places: stored(places, len(places) == 0), CreatedAt: r.Now()})
		}
	}
	if len(rows) == 0 {
		return nil
	}
	return conn.Clauses(clause.OnConflict{DoNothing: true}).Create(&rows).Error
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func isManager(role string) bool { return role == "owner" || role == "admin" }

// who is the person an audience is looked for as, with their rights as they are
// now; false when there is nobody any more. The managers' look runs as one of
// them, with the rights that every admin has and no page that only some were let
// into.
func who(ctx context.Context, tenantID, id string) (Person, bool, error) {
	var members []models.UserTenant
	query := db.DB.WithContext(ctx).Where("tenant_id = ?", tenantID)
	if id == Managers {
		query = query.Where("role IN ?", []string{"admin", "owner"})
	} else {
		query = query.Where("user_id = ?", id)
	}
	if err := query.Order("role, user_id").Limit(1).Find(&members).Error; err != nil || len(members) == 0 {
		return Person{}, false, err
	}
	m := members[0]
	if id == Managers {
		return Person{TenantID: tenantID, UserID: m.UserID, Role: "admin", Permissions: "{}"}, true, nil
	}
	p := Person{TenantID: tenantID, UserID: m.UserID, Role: m.Role, Permissions: m.Permissions}
	return p, !isManager(m.Role) && p.May(models.PermWorkSuggestions, "r"), nil
}

// covers reports whether rights has all that were needed.
func covers(rights, needed []string) bool {
	return !slices.ContainsFunc(needed, func(one string) bool { return !slices.Contains(rights, one) })
}

func list(raw []byte) []string {
	out := []string{}
	_ = json.Unmarshal(raw, &out)
	return out
}

// stored is JSON for a column that is NULL while there is nothing.
func stored(v any, empty bool) []byte {
	if empty {
		return nil
	}
	raw, _ := json.Marshal(v)
	return raw
}

// look looks through the app for one audience and returns why it did not get
// through.
func (r *looker) look(ctx context.Context, a audience) string {
	l := &look{looker: r, audience: a.id, behind: map[string]bool{}, trouble: map[string]string{}}
	if spent, _, err := r.spent(ctx); err == nil {
		l.first = spent == 0
	}
	problem, err := l.guarded(ctx)
	switch {
	case ctx.Err() != nil:
		problem = ProblemWaiting
	case err != nil:
		log.Printf("[work-suggestions] %s: look for %s: %v", r.tenantID, a.id, err)
		problem = ProblemApp
	}
	if problem == problemGone {
		return problem
	}
	if err := l.end(context.WithoutCancel(ctx), problem); err != nil {
		log.Printf("[work-suggestions] %s: record the look for %s: %v", r.tenantID, a.id, err)
		return ProblemApp
	}
	return problem
}

// guarded is all, for which nothing it reads can end the server.
func (l *look) guarded(ctx context.Context) (problem string, err error) {
	defer func() {
		if r := recover(); r != nil {
			problem, err = ProblemApp, fmt.Errorf("panic: %v\n%s", r, debug.Stack())
		}
	}()
	return l.all(ctx)
}

func (l *look) all(ctx context.Context) (string, error) {
	rounds := lookRounds
	if err := l.load(ctx); err != nil {
		return "", err
	}
	if last := l.state.LookedAt; last != nil && last.In(l.zone).Format(time.DateOnly) == l.Now().In(l.zone).Format(time.DateOnly) {
		rounds = lookAgain
	}
	more, opened := "", false
	for n := range maxRounds {
		if l.stopped(ctx) {
			return ProblemWaiting, nil
		}
		// A look is long, and rights and groups can go meanwhile.
		if ok, err := l.renew(ctx); err != nil || !ok {
			return problemGone, err
		}
		readings, lines, err := l.messages(ctx)
		if err != nil {
			return "", err
		}
		app := l.settings.App && n < rounds && (!opened || more != "" || len(readings) > 0)
		if !app && len(readings) == 0 {
			break
		}
		got, problem, err := l.round(ctx, ask{app: app, first: !opened, last: n == rounds-1, more: more}, readings, lines)
		if err != nil || problem != problemNone {
			return problem, err
		}
		more, opened = got.more, true
		if n > 0 && len(got.found) == 0 && len(got.settled) == 0 { // it looked again and found nothing new
			more = ""
		}
	}
	if len(l.behind) > 0 {
		return ProblemBehind, nil
	}
	return problemNone, nil
}

// load reads how the looks for the audience stand.
func (l *look) load(ctx context.Context) error {
	conn := db.DB.WithContext(ctx)
	var rows []models.WorkSuggestionLook
	if err := conn.Where("tenant_id = ? AND audience = ?", l.tenantID, l.audience).Limit(1).Find(&rows).Error; err != nil {
		return err
	}
	l.places, l.notes = map[string]place{}, []note{}
	if len(rows) > 0 {
		l.state = rows[0]
		_ = json.Unmarshal(l.state.Notes, &l.notes)
		_ = json.Unmarshal(l.state.Places, &l.places)
	}
	if l.audience != Managers {
		return nil
	}
	chosen, err := Chosen(ctx, l.tenantID)
	if err != nil {
		return err
	}
	began := len(l.notes) > 0 || l.state.LookedAt != nil
	for _, g := range chosen {
		l.places[g.GroupID] = place{g.ReadTo, g.ReadToID}
		if began {
			continue
		}
		// What it wrote down when it read one group at a time goes on here.
		var notes []note
		_ = json.Unmarshal(g.Notes, &notes)
		for _, n := range notes {
			n.Groups = []string{g.GroupID}
			l.notes = append(l.notes, n)
		}
	}
	slices.SortStableFunc(l.notes, func(a, b note) int { return strings.Compare(a.Day, b.Day) })
	return nil
}

// renew reads who is looked for, what they may see and which groups are chosen
// now, and how far the AI may look, and forgets the notes that go beyond it.
func (l *look) renew(ctx context.Context) (bool, error) {
	var ok bool
	var err error
	if l.settings, err = LoadSettings(ctx, db.DB.WithContext(ctx), l.tenantID); err != nil {
		return false, err
	}
	if l.person, ok, err = who(ctx, l.tenantID, l.audience); err != nil || !ok {
		return false, err
	}
	chosen, err := Chosen(ctx, l.tenantID)
	if err != nil {
		return false, err
	}
	chats, err := casework.InternalGroupChatsOf(ctx, l.tenantID, l.person.UserID)
	if err != nil && !errors.Is(err, casework.ErrManagedForbidden) {
		return false, err
	}
	slices.SortStableFunc(chosen, func(a, b models.WorkSuggestionGroup) int {
		if a.ReadAt == nil || b.ReadAt == nil {
			return cmp.Compare(boolInt(a.ReadAt != nil), boolInt(b.ReadAt != nil))
		}
		return a.ReadAt.Compare(*b.ReadAt)
	})
	l.groups = l.groups[:0]
	if !l.person.May(models.PermMessages, "r") {
		chosen = nil
	}
	for _, g := range chosen {
		// The managers are told why one cannot be read; others only have theirs.
		if _, in := chats[g.GroupID]; in || l.audience == Managers {
			l.groups = append(l.groups, g.GroupID)
		}
	}
	if l.audience != Managers && !covers(l.person.rights(), list(l.state.Rights)) {
		l.notes = nil
	}
	l.notes = slices.DeleteFunc(l.notes, func(n note) bool { return !covers(l.groups, n.Groups) })
	return true, nil
}

// messages are the next ones of the groups, and what their codes stand for.
func (l *look) messages(ctx context.Context) ([]reading, map[string]Because, error) {
	g := groupReader{tenantID: l.tenantID, now: l.Now(), zone: l.zone, zalos: l.zalos, lines: map[string]Because{}}
	clear(l.behind)
	var out []reading
	for _, id := range l.groups {
		if l.trouble[id] != "" {
			continue
		}
		r, left, problem, err := g.next(ctx, id, l.places[id])
		if err != nil {
			if ctx.Err() != nil {
				return nil, nil, err
			}
			log.Printf("[work-suggestions] %s: group %s: %v", l.tenantID, id, err)
			problem = ProblemApp
		}
		if problem != "" {
			l.trouble[id] = problem
			continue
		}
		if left {
			l.behind[id] = true
		}
		if r != nil {
			out = append(out, *r)
		}
	}
	return out, g.lines, nil
}

// ask is what a round is for.
type ask struct {
	app         bool // it may look around the app
	first, last bool // of the rounds that do
	more        string
}

// round has the AI look once, and saves what it found with how far it read.
func (l *look) round(ctx context.Context, what ask, readings []reading, lines map[string]Because) (answer, string, error) {
	now, app := l.Now(), what.app
	in := input{Now: now.In(l.zone).Format(whenLayout + " (Monday)"), App: []Page{}, Groups: []groupInput{}, Notes: l.notes, More: what.more, Teachings: l.teachings}
	if in.Notes == nil {
		in.Notes = []note{}
	}
	var read []string
	for _, r := range readings {
		if len(r.lines) > 0 {
			in.Groups, read = append(in.Groups, groupInput{clip(r.group.Name, 160), r.lines}), append(read, r.group.ID)
		}
	}
	if !app && len(in.Groups) == 0 { // nothing in them for anyone to read
		return answer{}, problemNone, l.save(ctx, readings, read, answer{}, 0)
	}
	var err error
	if in.For, err = l.forWhom(ctx); err != nil {
		return answer{}, "", err
	}
	var rows []models.WorkSuggestion
	if in.Suggested, rows, err = l.past(ctx, now); err != nil {
		return answer{}, "", err
	}
	earlier := map[string]string{}
	for i, row := range rows {
		earlier[in.Suggested[i].ID] = row.ID
	}
	in.Tools = l.Tools(ctx, l.person)
	opened := &Trail{}
	if app && what.first && l.Glance != nil {
		in.App = l.Glance(ctx, l.person, opened)
	}
	raw, err := json.Marshal(in)
	if err != nil {
		return answer{}, "", err
	}
	got, problem := l.ask(ctx, app, string(raw), opened, func(t *Trail) *pad {
		return &pad{lines: lines, trail: t, earlier: earlier, tools: in.Tools, zone: l.zone}
	})
	if problem != problemNone { // it was cut off: what it read of the groups is read again
		if readings = nil; !got.said() {
			return got, problem, nil
		}
	}
	if what.last && got.more != "" { // for the next look
		got.note = clip(strings.TrimSpace(got.note+" Còn định xem: "+got.more), noteRunes+moreRunes)
	}
	// What was found is kept, also when the run ends meanwhile.
	if err := lookUp(context.WithoutCancel(ctx), db.DB, l.tenantID, got.found); err != nil {
		return got, "", err
	}
	return got, problem, l.save(ctx, readings, read, got, len(lines))
}

// forWhom says whose work the suggestions are to make easier.
func (l *look) forWhom(ctx context.Context) (string, error) {
	if l.audience == Managers {
		return "Chủ công ty và quản trị viên: nhìn việc chung của cả công ty", nil
	}
	var user models.User
	err := db.DB.WithContext(ctx).Select("name").Where("id = ?", l.person.UserID).Limit(1).Find(&user).Error
	return "Nhân viên " + clip(engine.UntrustedText(user.Name), 80) + ": nhìn việc của riêng người này, trong những gì họ được xem", err
}

// ask has the AI look, and once more when it neither suggested nor said that
// there is nothing. An answer that cannot be used is asked for once more, too.
func (l *look) ask(ctx context.Context, app bool, in string, opened *Trail, fresh func(*Trail) *pad) (answer, string) {
	system := engine.BuildTaskPrompt(l.tenantID, engine.PromptWorkSuggestions, nil)
	var best answer
	used, why := false, ""
	for try := range 2 {
		trail := opened.fork()
		p, text := fresh(trail), system
		if try > 0 {
			text += "\n\nLần trước chưa dùng được: " + why + ". Lần này nhớ gọi suggest_work với đầy đủ các đề xuất, mỗi đề xuất dẫn mã đã được xem."
		}
		closing, problem := l.explore(ctx, app, Round{Person: l.person, App: app, System: text, Input: in, Trail: trail, Suggest: p.Suggest, Budget: l.spent})
		told := p.used
		var unusable error
		if !told && problem == problemNone {
			unusable = p.take(closing)
		}
		l.pages = without(append(l.pages, trail.titles()...))
		for _, title := range trail.titles() {
			l.shown[title] = true
		}
		l.sum.Pages = len(l.shown)
		if got := p.answer; p.used && (!used || len(got.found) >= len(best.found)) {
			best, used = got, true
		}
		if problem != problemNone {
			if used && len(best.found) == 0 && try > 0 { // the first answer stands
				problem = problemNone
			}
			return best, problem
		}
		// It heard what was wrong while it was at work, and had its chance then.
		if told || unusable == nil && len(p.answer.dropped) == 0 {
			break
		}
		if why = strings.Join(p.answer.dropped, "; "); unusable != nil {
			why = unusable.Error()
		}
	}
	if !used {
		log.Printf("[work-suggestions] %s: no usable answer: %s", l.tenantID, why)
		return best, ProblemAI
	}
	if n := len(best.dropped); n > 0 {
		l.sum.Dropped += n
		log.Printf("[work-suggestions] %s: %d suggestions without anything to rest on, or words", l.tenantID, n)
	}
	return best, problemNone
}

// explore runs one round within the day's budget and its time.
func (l *look) explore(ctx context.Context, app bool, round Round) (string, string) {
	limit, share := roundTimeout, Near
	if !app {
		limit, share = askTimeout, 1
	}
	if problem := l.affords(ctx, share); problem != problemNone {
		return "", problem
	}
	asking, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	text, err := l.Explore(asking, round)
	return text, l.problemOf(ctx, err)
}

// past lists the audience's earlier suggestions with what became of them, the
// latest that are open and the latest that are done, or many open ones would hide
// that something is done; and those of their groups from when the AI read one
// group at a time.
func (l *look) past(ctx context.Context, now time.Time) ([]past, []models.WorkSuggestion, error) {
	conn := db.DB.WithContext(ctx)
	query := conn.Where("tenant_id = ? AND seen_at > ?", l.tenantID, now.AddDate(0, 0, -pastDays)).
		Where("audience = ? OR (audience = '' AND group_id IN ?)", l.audience, append([]string{""}, l.groups...)).Session(&gorm.Session{})
	var rows, done []models.WorkSuggestion
	if err := query.Where("done_at IS NULL").Order("seen_at DESC, rank_no, id").Limit(pastOpen).Find(&rows).Error; err != nil {
		return nil, nil, err
	}
	if err := query.Where("done_at IS NOT NULL").Order("done_at DESC, id").Limit(pastDone).Find(&done).Error; err != nil {
		return nil, nil, err
	}
	rows = append(rows, done...)
	rights := l.person.rights()
	rows = slices.DeleteFunc(rows, func(row models.WorkSuggestion) bool {
		return !covers(l.groups, list(row.GroupIDs)) || l.audience != Managers && !covers(rights, list(row.Rights))
	})
	ids := make([]string, len(rows))
	for i, row := range rows {
		ids[i] = row.ID
	}
	var marks []models.WorkSuggestionMark
	if err := conn.Where("suggestion_id IN ?", append(ids, "")).Find(&marks).Error; err != nil {
		return nil, nil, err
	}
	out := make([]past, len(rows))
	for i, row := range rows {
		p := past{ID: fmt.Sprintf("S%d", i+1), Title: row.Title, Todo: clip(row.Todo, 300), Since: row.CreatedAt.In(l.zone).Format(time.DateOnly), State: "open"}
		if row.At != nil {
			p.At = row.At.In(l.zone).Format(whenLayout)
		}
		switch {
		case row.DoneAt != nil:
			p.State = "done"
		case takenNow(row, now):
			p.State = "taken"
		}
		for _, mark := range marks {
			if mark.SuggestionID == row.ID {
				if p.Said == nil {
					p.Said = map[string]int{}
				}
				p.Said[mark.Mark]++
			}
		}
		out[i] = p
	}
	return out, rows, nil
}

// save writes what a round found together with how far it read the groups, so
// that a message is either read and answered for or still to read.
func (l *look) save(ctx context.Context, readings []reading, read []string, got answer, messages int) error {
	now, seen := l.Now(), read
	// What it suggests to go on with is not settled, whatever else it says.
	settled := slices.DeleteFunc(slices.Clone(got.settled), func(id string) bool {
		return slices.ContainsFunc(got.found, func(s suggestion) bool { return s.same == id })
	})
	var fresh []string
	var notes []note
	var places map[string]place
	again := 0
	err := db.TransactionRetryingDeadlock(db.DB.WithContext(context.WithoutCancel(ctx)), func(tx *gorm.DB) error {
		fresh, again = nil, 0
		// The groups first, as Choose does. One that was left out while the AI
		// read it takes what came of it along.
		var chosen []string
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Model(&models.WorkSuggestionGroup{}).Where("tenant_id = ?", l.tenantID).
			Order("group_id").Pluck("group_id", &chosen).Error; err != nil {
			return err
		}
		read := slices.Clone(seen)
		notes = slices.DeleteFunc(slices.Clone(l.notes), func(n note) bool { return !covers(chosen, n.Groups) })
		if got.note != "" && covers(chosen, read) {
			// What it knew from earlier notes may be in this one too.
			for _, n := range notes {
				read = append(read, n.Groups...)
			}
			notes = append(notes, note{now.In(l.zone).Format(whenLayout), got.note, without(read)})
		}
		oldest := now.In(l.zone).AddDate(0, 0, -noteDays).Format(whenLayout)
		notes = slices.DeleteFunc(notes, func(n note) bool { return n.Day < oldest })
		notes = notes[max(0, len(notes)-notesMax):]

		for rank, s := range got.found {
			if !covers(chosen, s.groups()) {
				continue
			}
			if s.same != "" {
				if open, err := l.goOn(tx, s, rank, now); err != nil {
					return err
				} else if open {
					again++
					continue
				}
			}
			row := models.WorkSuggestion{ID: uuid.NewString(), TenantID: l.tenantID, Title: s.title, Reason: s.why, Todo: s.todo, Tool: s.tool, Evidence: stored(s.because, false),
				At: s.at, Unsure: s.unsure, Rank: rank, SeenAt: now, CreatedAt: now}
			l.stamp(&row, s.groups())
			if err := tx.Create(&row).Error; err != nil {
				return err
			}
			fresh = append(fresh, row.ID)
		}
		if len(settled) > 0 {
			if err := tx.Model(&models.WorkSuggestion{}).Where("tenant_id = ? AND id IN ? AND audience IN ? AND done_at IS NULL", l.tenantID, settled, l.own()).
				Updates(map[string]any{"done_at": now, "done_by": ""}).Error; err != nil {
				return err
			}
		}
		places = map[string]place{}
		for id, at := range l.places {
			if slices.Contains(chosen, id) {
				places[id] = at
			}
		}
		for _, r := range readings {
			if !slices.Contains(chosen, r.group.ID) {
				continue
			}
			places[r.group.ID] = place{&r.last.CreatedAt, r.last.ID}
			if l.audience != Managers {
				continue
			}
			if err := tx.Model(&models.WorkSuggestionGroup{}).Where("tenant_id = ? AND group_id = ?", l.tenantID, r.group.ID).
				Updates(map[string]any{"read_to": r.last.CreatedAt, "read_to_id": r.last.ID}).Error; err != nil {
				return err
			}
		}
		return l.record(tx, notes, places)
	})
	if err != nil {
		return err
	}
	l.notes, l.places, l.saved = notes, places, true
	l.fresh = append(l.fresh, fresh...)
	if len(readings) > 0 {
		l.sum.Messages += messages
	}
	l.sum.New += len(fresh)
	l.sum.Again += again
	l.sum.Settled += len(settled)
	return nil
}

// own are the audiences whose suggestions the look may change: its own, and for
// the managers those of one group.
func (l *look) own() []string {
	if l.audience == Managers {
		return []string{Managers, ""}
	}
	return []string{l.audience}
}

// stamp says on a suggestion who it is for and what it rests on.
func (l *look) stamp(row *models.WorkSuggestion, groups []string) {
	row.Audience = l.audience
	row.GroupIDs = stored(groups, len(groups) == 0)
	if l.audience != Managers {
		row.Rights = stored(l.person.rights(), false)
	}
}

// record keeps the notes and places of the audience.
func (l *look) record(tx *gorm.DB, notes []note, places map[string]place) error {
	row := models.WorkSuggestionLook{TenantID: l.tenantID, Audience: l.audience, Notes: stored(notes, len(notes) == 0), CreatedAt: l.Now()}
	if l.audience != Managers {
		row.Rights, row.Places = stored(l.person.rights(), false), stored(places, len(places) == 0)
	}
	l.state.Rights = row.Rights
	return tx.Clauses(clause.OnConflict{DoUpdates: clause.AssignmentColumns([]string{"notes", "rights", "places"})}).Create(&row).Error
}

// end records how the look went, and for the managers how every group did.
func (l *look) end(ctx context.Context, problem string) error {
	conn, now := db.DB.WithContext(ctx), l.Now()
	// Who was not looked for keeps the place in the line that the last look
	// gives, or the same ones would come last every day. Who was looked for in
	// part goes to its end, or others would never have their turn; and so does
	// who had the whole budget of the day, as tomorrow's is no larger.
	waits := !l.saved && !(problem == ProblemBudget && l.first) && slices.Contains([]string{ProblemQuota, ProblemBudget, ProblemWaiting}, problem)
	row := models.WorkSuggestionLook{TenantID: l.tenantID, Audience: l.audience, Pages: stored(l.pages[:min(len(l.pages), pagesMax)], false), Problem: problem, CreatedAt: now}
	columns := []string{"problem", "pages"}
	if !waits {
		row.LookedAt, columns = &now, append(columns, "looked_at")
	}
	if err := conn.Clauses(clause.OnConflict{DoUpdates: clause.AssignmentColumns(columns)}).Create(&row).Error; err != nil {
		return err
	}
	if l.audience != Managers {
		return nil
	}
	for _, id := range l.groups {
		reason := l.trouble[id]
		if reason == "" && (l.behind[id] || problem != problemNone && problem != ProblemBehind) {
			unread, err := l.unreadIn(ctx, id)
			if err != nil {
				return err
			}
			if unread {
				reason = cmp.Or(problem, ProblemBehind)
			}
		}
		changes := map[string]any{"problem": reason}
		if !waits || reason == "" {
			changes["read_at"] = now
		}
		if reason == "" {
			l.sum.Read++
		} else {
			l.sum.Problems[reason]++
		}
		if err := conn.Model(&models.WorkSuggestionGroup{}).Where("tenant_id = ? AND group_id = ?", l.tenantID, id).Updates(changes).Error; err != nil {
			return err
		}
	}
	l.sum.Groups = len(l.groups)
	return nil
}

// unreadIn reports whether a group has messages the look did not get to.
func (l *look) unreadIn(ctx context.Context, groupID string) (bool, error) {
	g := groupReader{tenantID: l.tenantID, now: l.Now(), zone: l.zone, zalos: l.zalos, lines: map[string]Because{}}
	r, left, _, err := g.next(ctx, groupID, l.places[groupID])
	return r != nil || left, err
}

// goOn brings an earlier suggestion up to date with what was seen now. It
// reports false when that one is closed: what comes up after all is a new one,
// or nobody would see it. One from when the AI read a single group becomes the
// managers' own, as its words may now be of more than that group.
func (l *look) goOn(tx *gorm.DB, s suggestion, rank int, now time.Time) (bool, error) {
	var row models.WorkSuggestion
	if err := tx.Where("id = ?", s.same).Take(&row).Error; err != nil || row.DoneAt != nil {
		return false, err
	}
	if !slices.Contains(l.own(), row.Audience) { // the whole group has it, this member too
		return true, nil
	}
	groups := append(list(row.GroupIDs), s.groups()...)
	var because []Because
	_ = json.Unmarshal(row.Evidence, &because)
	if row.Audience == "" {
		groups = append(groups, row.GroupID)
		for i := range because {
			because[i].ConversationID, because[i].GroupID = row.ConversationID, row.GroupID
		}
	}
	for _, b := range s.because {
		if !slices.ContainsFunc(because, b.same) {
			because = append(because, b)
		}
	}
	l.stamp(&row, without(groups))
	changes := map[string]any{"reason": s.why, "todo": s.todo, "evidence": stored(because[max(0, len(because)-maxEvidence):], false), "unsure": s.unsure, "rank_no": rank, "seen_at": now,
		"audience": row.Audience, "rights": row.Rights, "group_ids": row.GroupIDs, "group_id": "", "conversation_id": ""}
	if s.at != nil {
		changes["at"] = s.at
	}
	if s.tool != "" {
		changes["tool"] = s.tool
	}
	return true, tx.Model(&row).Updates(changes).Error
}
