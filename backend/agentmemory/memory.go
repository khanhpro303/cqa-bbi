// Package agentmemory is the AI's long-term memory: what staff teach it
// ("Em nhớ giúp anh là chị Thuần S084 không thích bị đòi nợ lúc 9h sáng").
//
// It is a capability of the harness, not of one agent. Every verified staff
// turn gets the memory tools (agents.Selection.ApplyTo), and each memory is
// placed where the AI works with it:
//   - with customers (CustomerCodes): it rides along whenever a tool reads
//     one of them, in any agent, on any channel;
//   - with guide topics (Topics): it is read with that guide of the agents;
//   - with neither: it is in every chat with the person who taught it.
//
// Memories are personal (the AI works that way only with the person who
// taught it, like their own assistant) or company-wide (only an owner or
// admin may teach those). Automated jobs ask the action guard (Guard) before
// they reach a customer, so a job never does what the AI was told not to.
package agentmemory

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

// Limits of one memory and of what is kept.
const (
	MaxContentRunes   = 600
	MaxSourceRunes    = 1500
	MaxCustomerCodes  = 20
	MaxTopics         = 8
	maxCodeRunes      = 50
	maxPersonalActive = 500
	maxCompanyActive  = 1000
	// maxLoaded bounds the memories read for one person.
	maxLoaded = 2000
)

// Errors a caller turns into an answer.
var (
	ErrInvalid       = errors.New("agentmemory: invalid memory")
	ErrNotFound      = errors.New("agentmemory: memory not found")
	ErrCompanyScope  = errors.New("agentmemory: company memories need the AI configuration grant")
	ErrForbidden     = errors.New("agentmemory: not allowed")
	ErrTooMany       = errors.New("agentmemory: too many memories")
	ErrNoIdentity    = errors.New("agentmemory: no staff identity")
	errNoDB          = errors.New("agentmemory: no database")
	customerCodeForm = regexp.MustCompile(`^[A-Z0-9][A-Z0-9_.\-/]*$`)
)

// Viewer is the person memories are read for and written as.
type Viewer struct {
	TenantID string
	// UserID is the app user; StaffIDs their Zalo staff records. Either can
	// own a personal memory.
	UserID   string
	StaffIDs []string
	// Name is how the AI and the app name the author.
	Name string
	// Manager: the viewer may teach and edit company memories, which shape
	// every agent: the workspace owner, or an admin or member with the AI
	// configuration write grant (CanTeachCompany). Resolved from the
	// database, never trusted from a client.
	Manager bool
	// Customers are the customers whose memories the viewer reads besides
	// their own: a memory about customers is company knowledge about them,
	// so it follows who may see those customers.
	Customers CustomerReach
}

// CustomerReach is which customers a viewer may see.
type CustomerReach struct {
	// All: every customer (CRM read in the app, or a staff turn whose ERP
	// customer scope is "all").
	All bool
	// Codes are the customers of the CRM groups the person looks after.
	Codes []string
}

// Allows reports whether the reach covers every customer in the memory.
func (r CustomerReach) Allows(codes []string) bool {
	if r.All {
		return true
	}
	if len(codes) == 0 {
		return false
	}
	for _, c := range codes {
		if !slices.Contains(r.Codes, c) {
			return false
		}
	}
	return true
}

// CanTeachCompany is who may teach, edit and archive company memories:
// they reach every agent's prompt, so they take the AI configuration write
// grant (the Owner always has it; an Admin needs it explicitly).
func CanTeachCompany(role, permissions string) bool {
	return models.HasMemberPermission(role, permissions, models.PermAIConfiguration, "w")
}

// ReadsAllCustomers is whether a workspace member sees every customer in
// the app (CRM read).
func ReadsAllCustomers(role, permissions string) bool {
	return models.HasMemberPermission(role, permissions, models.PermCRM, "r")
}

// Valid reports whether v names someone.
func (v Viewer) Valid() bool {
	return v.TenantID != "" && (v.UserID != "" || len(v.StaffIDs) > 0)
}

// owns reports whether m is v's personal memory.
func (v Viewer) owns(m models.AgentMemory) bool {
	if m.Scope != models.AgentMemoryPersonal {
		return false
	}
	return (v.UserID != "" && m.OwnerUserID == v.UserID) || (m.OwnerStaffID != "" && slices.Contains(v.StaffIDs, m.OwnerStaffID))
}

// sees reports whether v reads m with their work: their own memories, and
// company memories about no customer or about a customer they may see. A
// manager sees every company memory: they are the ones who keep them right.
func (v Viewer) sees(m models.AgentMemory) bool {
	if m.TenantID != v.TenantID {
		return false
	}
	if v.owns(m) {
		return true
	}
	return m.Scope == models.AgentMemoryCompany && (len(m.CustomerCodes) == 0 || v.Manager || v.Customers.Allows(m.CustomerCodes))
}

// ViewerForTurn is the staff member of a signed private turn. ok is false
// for a turn with no such staff member; err is a database error reading the
// customers they look after, never a "no".
func ViewerForTurn(ctx context.Context, p *engine.GroupPermissionContext) (Viewer, bool, error) {
	if p == nil || !p.HasStaffIdentity() || p.TenantID == "" {
		return Viewer{}, false, nil
	}
	if p.AppChatTurnID != "" {
		// Signed in on the app: what the app shows them, never the wider
		// customer scope of the staff bot.
		v, err := ViewerForUser(ctx, p.TenantID, p.StaffUserID)
		return v, err == nil, err
	}
	v := Viewer{TenantID: p.TenantID, UserID: p.StaffUserID}
	if p.StaffID != "" {
		v.StaffIDs = []string{p.StaffID}
	}
	who, err := describeStaff(ctx, p.TenantID, p.StaffUserID, p.StaffID)
	if err != nil {
		return Viewer{}, false, err
	}
	if p.StaffID != "" && !who.activeStaff || who.userID != "" && !who.member {
		return Viewer{}, false, nil
	}
	v.UserID, v.Name, v.Manager = who.userID, who.name, who.teachesCompany
	// A turn sees the customers its person sees in the app, or the turn's
	// ERP customer scope when it is wider. The test console has no ERP
	// grant (no groups): the app grant alone decides there.
	v.Customers.All = who.readsAllCustomers
	if !v.Customers.All && len(p.Groups) > 0 {
		allowed, scope, _ := p.IsResourceAllowed("customers")
		v.Customers.All = allowed && scope == "all"
	}
	if !v.Customers.All {
		staffIDs, err := staffIDsOf(ctx, p.TenantID, who.userID, v.StaffIDs)
		if err != nil {
			return Viewer{}, false, err
		}
		codes, err := lookedAfterCodes(ctx, p.TenantID, staffIDs)
		if err != nil {
			return Viewer{}, false, err
		}
		v.Customers.Codes = codes
	}
	return v, true, nil
}

// ViewerForUser is an app user: their memories with every Zalo staff record
// linked to their account.
func ViewerForUser(ctx context.Context, tenantID, userID string) (Viewer, error) {
	if db.DB == nil {
		return Viewer{}, errNoDB
	}
	v := Viewer{TenantID: tenantID, UserID: userID}
	var staff []models.ZaloWhitelist
	if err := db.DB.WithContext(ctx).Select("id").Where("tenant_id = ? AND user_id = ? AND user_id <> ''", tenantID, userID).
		Find(&staff).Error; err != nil {
		return v, err
	}
	for _, s := range staff {
		v.StaffIDs = append(v.StaffIDs, s.ID)
	}
	who, err := describeStaff(ctx, tenantID, userID, "")
	if err != nil {
		return v, err
	}
	v.Name, v.Manager, v.Customers.All = who.name, who.teachesCompany, who.readsAllCustomers
	if !v.Customers.All {
		codes, err := lookedAfterCodes(ctx, tenantID, v.StaffIDs)
		if err != nil {
			return v, err
		}
		v.Customers.Codes = codes
	}
	return v, nil
}

// staffIDsOf adds the Zalo staff records linked to userID to ids. A database
// error is returned as such: unread links are not "no other records".
func staffIDsOf(ctx context.Context, tenantID, userID string, ids []string) ([]string, error) {
	out := slices.Clone(ids)
	if userID == "" {
		return out, nil
	}
	if db.DB == nil {
		return nil, errNoDB
	}
	var linked []string
	if err := db.DB.WithContext(ctx).Model(&models.ZaloWhitelist{}).Where("tenant_id = ? AND user_id = ? AND user_id <> ''", tenantID, userID).
		Pluck("id", &linked).Error; err != nil {
		return nil, fmt.Errorf("read the staff records linked to the user: %w", err)
	}
	for _, id := range linked {
		if !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out, nil
}

// lookedAfterCodes are the customers of the CRM groups these staff records
// look after. A database error is returned as such: an unread list is not
// "looks after no one".
func lookedAfterCodes(ctx context.Context, tenantID string, staffIDs []string) ([]string, error) {
	if len(staffIDs) == 0 {
		return nil, nil
	}
	if db.DB == nil {
		return nil, errNoDB
	}
	var groups []string
	if err := db.DB.WithContext(ctx).Table("crm_group_employees AS membership").
		Joins("JOIN crm_groups AS crm ON crm.id = membership.group_id AND crm.tenant_id = ? AND crm.archived_at IS NULL", tenantID).
		Joins("JOIN zalo_whitelist AS staff ON staff.id = membership.zalo_whitelist_id AND staff.tenant_id = ? AND staff.status = ?", tenantID, "active").
		Where("membership.zalo_whitelist_id IN ?", staffIDs).
		Distinct().Pluck("membership.group_id", &groups).Error; err != nil {
		return nil, fmt.Errorf("read the CRM groups staff look after: %w", err)
	}
	if len(groups) == 0 {
		return nil, nil
	}
	codes, err := db.ReadGroupCustomerCodes(ctx, tenantID, groups)
	if err != nil {
		return nil, fmt.Errorf("read the looked-after groups' customer codes: %w", err)
	}
	return NormalizeCodes(codes), nil
}

// staffGrant is who a memory viewer is and what the workspace lets them do.
type staffGrant struct {
	name, userID        string
	activeStaff, member bool
	// teachesCompany: CanTeachCompany; readsAllCustomers: ReadsAllCustomers.
	teachesCompany, readsAllCustomers bool
}

// describeStaff names the person and reads their workspace grants. Someone
// who is not a member of the tenant (or no longer is) gets none. A database
// error is returned as such, never as "not staff" or "not a member".
func describeStaff(ctx context.Context, tenantID, userID, staffID string) (staffGrant, error) {
	g := staffGrant{userID: userID}
	if db.DB == nil {
		return g, errNoDB
	}
	if staffID != "" {
		// The staff record the signed turn already names: read by id only.
		var staff struct{ Name, UserID string }
		err := db.DB.WithContext(ctx).Model(&models.ZaloWhitelist{}).Select("name", "user_id").
			Where("id = ? AND tenant_id = ? AND status = ?", staffID, tenantID, "active").Take(&staff).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return g, fmt.Errorf("read the staff record: %w", err)
		}
		if err != nil || (userID != "" && userID != strings.TrimSpace(staff.UserID)) {
			return g, nil
		}
		g.activeStaff = true
		g.name = strings.TrimSpace(staff.Name)
		if userID == "" {
			userID = strings.TrimSpace(staff.UserID)
		}
	}
	if userID == "" {
		return g, nil
	}
	g.userID = userID
	var user models.User
	err := db.DB.WithContext(ctx).Select("id", "name", "email").Where("id = ?", userID).Take(&user).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return g, fmt.Errorf("read the user: %w", err)
	}
	if err == nil && g.name == "" {
		g.name = strings.TrimSpace(firstNonBlank(user.Name, user.Email))
	}
	var member models.UserTenant
	err = db.DB.WithContext(ctx).Where("tenant_id = ? AND user_id = ?", tenantID, userID).Take(&member).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return g, fmt.Errorf("read the workspace membership: %w", err)
	}
	if err == nil {
		g.member = true
		g.teachesCompany = CanTeachCompany(member.Role, member.Permissions)
		g.readsAllCustomers = ReadsAllCustomers(member.Role, member.Permissions)
	}
	return g, nil
}

func firstNonBlank(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// Note is a memory to write.
type Note struct {
	Content       string
	SourceText    string
	CustomerCodes []string
	Topics        []string
	// Scope: personal (default) or company.
	Scope         string
	GuardsActions bool
	// Replaces are memories (ids or their first 8 characters) this one
	// supersedes: they are archived.
	Replaces []string
	Origin   string
	Channel  string
}

// Saved is the outcome of Remember.
type Saved struct {
	Memory models.AgentMemory
	// Existing: the same memory was already there; nothing was written.
	Existing bool
	Replaced []models.AgentMemory
	// IgnoredTopics are topics no guide of the tenant has.
	IgnoredTopics []string
	// Related are other memories of the viewer about the same customers or
	// topics, so the AI can spot a contradiction.
	Related []models.AgentMemory
}

// NormalizeCodes upper-cases, trims and dedupes customer codes, dropping
// those that cannot be a code.
func NormalizeCodes(codes []string) []string {
	var out []string
	for _, c := range codes {
		c = strings.ToUpper(strings.TrimSpace(c))
		if c == "" || utf8.RuneCountInString(c) > maxCodeRunes || !customerCodeForm.MatchString(c) || slices.Contains(out, c) {
			continue
		}
		out = append(out, c)
	}
	return out
}

// normalizeTopics keeps the topics the tenant's guides have.
func normalizeTopics(ctx context.Context, tenantID string, topics []string) (kept, ignored []string) {
	if len(topics) == 0 {
		return nil, nil
	}
	known := map[string]bool{}
	if list, err := agents.TenantGuideTopics(ctx, tenantID); err == nil {
		for _, t := range list {
			known[t.Key] = true
		}
	}
	for _, t := range topics {
		t = strings.ToLower(strings.TrimSpace(t))
		if t == "" || slices.Contains(kept, t) || slices.Contains(ignored, t) {
			continue
		}
		if known[t] {
			kept = append(kept, t)
		} else {
			ignored = append(ignored, t)
		}
	}
	return kept, ignored
}

func clean(s string, max int) string {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\r", ""))
	if utf8.RuneCountInString(s) > max {
		s = string([]rune(s)[:max])
	}
	return s
}

func sameContent(a, b string) bool {
	norm := func(s string) string { return strings.ToLower(strings.Join(strings.Fields(s), " ")) }
	return norm(a) == norm(b)
}

// Remember writes n as v's memory.
func Remember(ctx context.Context, v Viewer, n Note) (Saved, error) {
	if db.DB == nil {
		return Saved{}, errNoDB
	}
	if !v.Valid() {
		return Saved{}, ErrNoIdentity
	}
	content := clean(n.Content, MaxContentRunes+1)
	if content == "" || utf8.RuneCountInString(content) > MaxContentRunes {
		return Saved{}, ErrInvalid
	}
	scope := strings.TrimSpace(n.Scope)
	if scope == "" {
		scope = models.AgentMemoryPersonal
	}
	if scope != models.AgentMemoryPersonal && scope != models.AgentMemoryCompany {
		return Saved{}, ErrInvalid
	}
	if scope == models.AgentMemoryCompany && !v.Manager {
		return Saved{}, ErrCompanyScope
	}
	codes := NormalizeCodes(n.CustomerCodes)
	if len(codes) > MaxCustomerCodes {
		codes = codes[:MaxCustomerCodes]
	}
	topics, ignored := normalizeTopics(ctx, v.TenantID, n.Topics)
	if len(topics) > MaxTopics {
		topics = topics[:MaxTopics]
	}
	origin := n.Origin
	if origin != models.AgentMemoryOriginManual {
		origin = models.AgentMemoryOriginAI
	}
	visible, err := Visible(ctx, v)
	if err != nil {
		return Saved{}, err
	}
	out := Saved{IgnoredTopics: ignored}
	// The replaced memories must be the viewer's to change.
	var replaced []models.AgentMemory
	for _, ref := range n.Replaces {
		m, ok := find(visible, ref)
		if !ok {
			return Saved{}, ErrNotFound
		}
		if !v.mayChange(m) {
			return Saved{}, ErrForbidden
		}
		replaced = append(replaced, m)
	}
	for _, m := range visible {
		if m.Scope == scope && (scope == models.AgentMemoryCompany || v.owns(m)) && sameContent(m.Content, content) &&
			slices.Equal(m.CustomerCodes, codes) && len(replaced) == 0 {
			out.Memory, out.Existing = m, true
			out.Related = related(visible, m)
			return out, nil
		}
	}
	now := time.Now()
	m := models.AgentMemory{
		ID: uuid.NewString(), TenantID: v.TenantID, Scope: scope, Status: models.AgentMemoryActive,
		Content: content, SourceText: clean(n.SourceText, MaxSourceRunes),
		CustomerCodes: emptyIfNil(codes), Topics: emptyIfNil(topics), GuardsActions: n.GuardsActions,
		Origin: origin, Channel: clean(n.Channel, 32), AuthorUserID: v.UserID, AuthorName: clean(v.Name, 255),
		CreatedAt: now, UpdatedAt: now,
	}
	if scope == models.AgentMemoryPersonal {
		m.OwnerUserID = v.UserID
		if len(v.StaffIDs) > 0 {
			m.OwnerStaffID = v.StaffIDs[0]
		}
	}
	err = db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var count int64
		q := tx.Model(&models.AgentMemory{}).Where("tenant_id = ? AND status = ? AND scope = ?", v.TenantID, models.AgentMemoryActive, scope)
		limit := maxCompanyActive
		if scope == models.AgentMemoryPersonal {
			q, limit = ownerFilter(q, v), maxPersonalActive
		}
		if err := q.Count(&count).Error; err != nil {
			return err
		}
		if int(count)-len(replaced) >= limit {
			return ErrTooMany
		}
		if err := tx.Create(&m).Error; err != nil {
			return err
		}
		for _, r := range replaced {
			if err := tx.Model(&models.AgentMemory{}).Where("id = ? AND tenant_id = ?", r.ID, v.TenantID).
				Updates(map[string]any{"status": models.AgentMemoryArchived, "replaced_by": m.ID, "updated_at": now}).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return Saved{}, err
	}
	invalidate(v.TenantID)
	out.Memory, out.Replaced = m, replaced
	out.Related = related(slices.DeleteFunc(slices.Clone(visible), func(x models.AgentMemory) bool {
		return slices.ContainsFunc(replaced, func(r models.AgentMemory) bool { return r.ID == x.ID })
	}), m)
	return out, nil
}

// Update changes a memory from the app. The viewer must be allowed to change
// it; moving a memory to company scope needs a manager. The edit makes it a
// person's memory (Origin manual), so the app stops marking it as AI-written.
func Update(ctx context.Context, v Viewer, id string, n Note) (models.AgentMemory, error) {
	if db.DB == nil {
		return models.AgentMemory{}, errNoDB
	}
	var m models.AgentMemory
	if err := db.DB.WithContext(ctx).Where("id = ? AND tenant_id = ? AND status = ?", id, v.TenantID, models.AgentMemoryActive).
		Take(&m).Error; err != nil {
		return m, ErrNotFound
	}
	if !v.mayEdit(m) {
		return m, ErrForbidden
	}
	content := clean(n.Content, MaxContentRunes+1)
	if content == "" || utf8.RuneCountInString(content) > MaxContentRunes {
		return m, ErrInvalid
	}
	scope := n.Scope
	if scope == "" {
		scope = m.Scope
	}
	if scope != models.AgentMemoryPersonal && scope != models.AgentMemoryCompany {
		return m, ErrInvalid
	}
	if scope == models.AgentMemoryCompany && !v.Manager {
		return m, ErrCompanyScope
	}
	topics, _ := normalizeTopics(ctx, v.TenantID, n.Topics)
	codes := NormalizeCodes(n.CustomerCodes)
	if len(codes) > MaxCustomerCodes {
		codes = codes[:MaxCustomerCodes]
	}
	if len(topics) > MaxTopics {
		topics = topics[:MaxTopics]
	}
	m.Content, m.CustomerCodes, m.Topics, m.GuardsActions = content, emptyIfNil(codes), emptyIfNil(topics), n.GuardsActions
	m.Origin, m.UpdatedAt = models.AgentMemoryOriginManual, time.Now()
	if scope == models.AgentMemoryCompany {
		m.OwnerUserID, m.OwnerStaffID = "", ""
	} else if m.Scope == models.AgentMemoryCompany {
		// A company memory made personal becomes the editor's own.
		m.OwnerUserID, m.OwnerStaffID = v.UserID, ""
		if len(v.StaffIDs) > 0 {
			m.OwnerStaffID = v.StaffIDs[0]
		}
	}
	m.Scope = scope
	if err := db.DB.WithContext(ctx).Model(&m).
		Select("content", "customer_codes", "topics", "guards_actions", "origin", "scope", "updated_at", "owner_user_id", "owner_staff_id").
		Updates(&m).Error; err != nil {
		return m, err
	}
	invalidate(v.TenantID)
	return m, nil
}

// Forget archives the memory ref (an id or its first 8 characters).
func Forget(ctx context.Context, v Viewer, ref string) (models.AgentMemory, error) {
	if db.DB == nil {
		return models.AgentMemory{}, errNoDB
	}
	visible, err := Visible(ctx, v)
	if err != nil {
		return models.AgentMemory{}, err
	}
	m, ok := find(visible, ref)
	if !ok && v.Manager {
		// A manager may archive anyone's memory from the app.
		var row models.AgentMemory
		if db.DB.WithContext(ctx).Where("id = ? AND tenant_id = ? AND status = ?", strings.TrimSpace(ref), v.TenantID, models.AgentMemoryActive).
			Take(&row).Error == nil {
			m, ok = row, true
		}
	}
	if !ok {
		return m, ErrNotFound
	}
	if !v.mayChange(m) {
		return m, ErrForbidden
	}
	if err := db.DB.WithContext(ctx).Model(&models.AgentMemory{}).Where("id = ? AND tenant_id = ?", m.ID, v.TenantID).
		Updates(map[string]any{"status": models.AgentMemoryArchived, "updated_at": time.Now()}).Error; err != nil {
		return m, err
	}
	invalidate(v.TenantID)
	m.Status = models.AgentMemoryArchived
	return m, nil
}

// mayChange: a person archives their own memories; a manager archives
// company memories and anyone's (to take a wrong one out of use).
func (v Viewer) mayChange(m models.AgentMemory) bool {
	if m.TenantID != v.TenantID {
		return false
	}
	return v.owns(m) || v.Manager
}

// mayEdit: a person rewrites their own memories; a manager rewrites company
// memories. Nobody rewrites another person's personal memory: it speaks
// in that person's chats as what they taught.
func (v Viewer) mayEdit(m models.AgentMemory) bool {
	if m.TenantID != v.TenantID {
		return false
	}
	return v.owns(m) || (v.Manager && m.Scope == models.AgentMemoryCompany)
}

// MayChange is mayChange for the app.
func (v Viewer) MayChange(m models.AgentMemory) bool { return v.mayChange(m) }

// MayEdit is mayEdit for the app.
func (v Viewer) MayEdit(m models.AgentMemory) bool { return v.mayEdit(m) }

// ShortID is how the AI names a memory.
func ShortID(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

func find(list []models.AgentMemory, ref string) (models.AgentMemory, bool) {
	ref = strings.ToLower(strings.TrimSpace(ref))
	if ref == "" {
		return models.AgentMemory{}, false
	}
	var found []models.AgentMemory
	for _, m := range list {
		if m.ID == ref || (len(ref) >= 6 && strings.HasPrefix(m.ID, ref)) {
			found = append(found, m)
		}
	}
	if len(found) != 1 {
		return models.AgentMemory{}, false
	}
	return found[0], true
}

// related are the memories that share a customer or a topic with m.
func related(list []models.AgentMemory, m models.AgentMemory) []models.AgentMemory {
	var out []models.AgentMemory
	for _, x := range list {
		if x.ID == m.ID {
			continue
		}
		shares := false
		for _, c := range m.CustomerCodes {
			shares = shares || slices.Contains(x.CustomerCodes, c)
		}
		if len(m.CustomerCodes) == 0 {
			for _, t := range m.Topics {
				shares = shares || (len(x.CustomerCodes) == 0 && slices.Contains(x.Topics, t))
			}
		}
		if shares {
			out = append(out, x)
		}
		if len(out) == 10 {
			break
		}
	}
	return out
}

func emptyIfNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// ownerSQL is the condition "v owns the row" and its arguments.
func ownerSQL(v Viewer) (string, []any) {
	switch {
	case v.UserID != "" && len(v.StaffIDs) > 0:
		return "(owner_user_id = ? OR owner_staff_id IN ?)", []any{v.UserID, v.StaffIDs}
	case v.UserID != "":
		return "owner_user_id = ?", []any{v.UserID}
	default:
		return "owner_staff_id IN ?", []any{v.StaffIDs}
	}
}

func ownerFilter(q *gorm.DB, v Viewer) *gorm.DB {
	cond, args := ownerSQL(v)
	return q.Where(cond, args...)
}

// Visible lists the active memories v works with: the company's and their
// own, newest first. It is cached for a short while; writes clear it.
func Visible(ctx context.Context, v Viewer) ([]models.AgentMemory, error) {
	if db.DB == nil {
		return nil, errNoDB
	}
	if !v.Valid() {
		return nil, nil
	}
	// The cache holds what the viewer owns plus company memories; what they
	// may see of it (their customer reach) is applied on every read.
	key := v.TenantID + "\x00" + v.UserID + "\x00" + strings.Join(v.StaffIDs, ",")
	if list, ok := cache.get(v.TenantID, key); ok {
		return slices.DeleteFunc(slices.Clone(list), func(m models.AgentMemory) bool { return !v.sees(m) }), nil
	}
	gen := cache.generation(v.TenantID)
	cond, args := ownerSQL(v)
	var list []models.AgentMemory
	err := db.DB.WithContext(ctx).Where("tenant_id = ? AND status = ?", v.TenantID, models.AgentMemoryActive).
		Where("(scope = ? OR (scope = ? AND "+cond+"))", append([]any{models.AgentMemoryCompany, models.AgentMemoryPersonal}, args...)...).
		Order("updated_at DESC").Limit(maxLoaded).Find(&list).Error
	if err != nil {
		return nil, err
	}
	cache.put(v.TenantID, key, gen, list)
	return slices.DeleteFunc(slices.Clone(list), func(m models.AgentMemory) bool { return !v.sees(m) }), nil
}

// cache keeps Visible for a short while per viewer; a write in the tenant
// bumps its generation so no stale list is served after it.
var cache = &memoryCache{entries: map[string]cacheEntry{}, gens: map[string]uint64{}}

const cacheTTL = 30 * time.Second

type cacheEntry struct {
	at   time.Time
	gen  uint64
	list []models.AgentMemory
}

type memoryCache struct {
	mu      sync.Mutex
	entries map[string]cacheEntry
	gens    map[string]uint64
}

func (c *memoryCache) generation(tenantID string) uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.gens[tenantID]
}

func (c *memoryCache) get(tenantID, key string) ([]models.AgentMemory, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[key]
	if !ok || e.gen != c.gens[tenantID] || time.Since(e.at) > cacheTTL {
		return nil, false
	}
	return e.list, true
}

func (c *memoryCache) put(tenantID, key string, gen uint64, list []models.AgentMemory) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if gen != c.gens[tenantID] {
		return
	}
	if len(c.entries) > 2000 {
		c.entries = map[string]cacheEntry{}
	}
	c.entries[key] = cacheEntry{at: time.Now(), gen: gen, list: list}
}

func invalidate(tenantID string) {
	cache.mu.Lock()
	defer cache.mu.Unlock()
	cache.gens[tenantID]++
}

// All lists every active memory of the tenant, newest first: a manager's
// view in the app.
func All(ctx context.Context, tenantID string) ([]models.AgentMemory, error) {
	if db.DB == nil {
		return nil, errNoDB
	}
	var list []models.AgentMemory
	err := db.DB.WithContext(ctx).Where("tenant_id = ? AND status = ?", tenantID, models.AgentMemoryActive).
		Order("updated_at DESC").Limit(maxLoaded).Find(&list).Error
	return list, err
}
