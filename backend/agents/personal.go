package agents

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/agentswitch"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// A personal assistant is an agent of one staff member. It is an ordinary
// native staff agent that only works on tasks its owner gives (package
// agenttask): it answers no chat, joins no coordinator, and the company's
// agent screens do not list it (ListAgents and GetAgent leave it out).

// WorksFor reports whether the agent may work for userID: the company's
// agents work for whoever may give them tasks, a personal one for its owner.
func (a Agent) WorksFor(userID string) bool {
	return a.OwnerUserID == "" || a.OwnerUserID == userID
}

// TaskPermission is the workspace permission a person needs to give the
// agent tasks.
func (a Agent) TaskPermission() string { return TaskPermission(a.OwnerUserID) }

// TaskPermission is the workspace permission that governs the tasks of the
// agents owned by ownerUserID ("" = the company's).
func TaskPermission(ownerUserID string) string {
	if ownerUserID != "" {
		return models.PermPersonalAssistants
	}
	return models.PermAIAgentManagement
}

// PersonalChat is the own chat of the Zalo account SenderID with the bot of a
// channel; the company's staff list says the account is UserID's.
type PersonalChat struct{ TenantID, ChannelID, SenderID, UserID string }

// OwnAssistants is the grant of a turn in chat to run its user's personal
// assistants; nil without the right to have them, while the company has its
// agents switched off, or without the staff tier's ERP credential, which
// serves a chat its tools. The caller has proven that the message turnID names
// comes from chat, and that its user is a current member.
func OwnAssistants(ctx context.Context, chat PersonalChat, turnID string) (*engine.AssistantsGrant, error) {
	if chat.UserID == "" || turnID == "" {
		return nil, nil
	}
	d, err := database(ctx)
	if err != nil {
		return nil, err
	}
	if on, err := agentswitch.Enabled(d, chat.TenantID); err != nil || !on {
		return nil, err
	}
	var credentials int64
	if err := d.Model(&models.AppSetting{}).Where("tenant_id = ? AND setting_key IN ? AND TRIM(value_plain) <> ''", chat.TenantID,
		[]string{"ai_agent_erp_token_private", "ai_agent_erp_token"}).Count(&credentials).Error; err != nil || credentials == 0 {
		return nil, err
	}
	may, err := MemberRights(ctx, chat.TenantID, chat.UserID)
	if err != nil || !may(models.PermPersonalAssistants, "w") {
		return nil, err
	}
	chatID, err := chat.Confirmed(ctx)
	if err != nil {
		return nil, err
	}
	return &engine.AssistantsGrant{UserID: chat.UserID, TurnID: turnID, ChatID: chatID}, nil
}

// TurnAssistants is OwnAssistants for a turn that was written from first to
// last; nil too when the company has said since whose the account is
// (linkedSince): the words may be of whoever had it then.
func TurnAssistants(ctx context.Context, chat PersonalChat, turnID string, first, last time.Time) (*engine.AssistantsGrant, error) {
	grant, err := OwnAssistants(ctx, chat, turnID)
	if err != nil || grant == nil {
		return nil, err
	}
	since, err := chat.linkedSince(ctx)
	if err != nil || first.Before(since) {
		return nil, err
	}
	grant.SentAt = last
	return grant, nil
}

// linkedSince is when the company last said whose the account is. Its staff
// record holds the Zalo account itself, a verified link names the record, or the
// account is the person's own Zalo, whose link is as old as its owner. A
// record that is deleted leaves no time behind: an older link that then counts
// is as old as it says.
func (c PersonalChat) linkedSince(ctx context.Context) (time.Time, error) {
	d, err := database(ctx)
	if err != nil {
		return time.Time{}, err
	}
	var said []time.Time
	err = d.Raw(`SELECT updated_at FROM zalo_whitelist WHERE tenant_id = ? AND channel_id = ? AND zalo_user_id = ?
		UNION ALL
		SELECT GREATEST(link.verified_at, staff.updated_at) FROM personal_zalo_identity_links AS link
		JOIN zalo_whitelist AS staff ON staff.id = link.target_id AND staff.tenant_id = link.tenant_id
		WHERE link.tenant_id = ? AND link.channel_id = ? AND link.sender_id = ? AND link.kind = 'staff' AND link.verified_at IS NOT NULL
		UNION ALL
		SELECT verified_at FROM personal_zalo_identity_links
		WHERE tenant_id = ? AND channel_id = ? AND sender_id = ? AND kind = 'bot' AND verified_at IS NOT NULL`,
		c.TenantID, c.ChannelID, c.SenderID, c.TenantID, c.ChannelID, c.SenderID, c.TenantID, c.ChannelID, c.SenderID).Scan(&said).Error
	if err != nil || len(said) == 0 {
		return time.Now(), err // unlinked just now
	}
	return slices.MaxFunc(said, time.Time.Compare), nil
}

// MemberRights is what userID may do in the workspace now; nothing when they
// are not a member.
func MemberRights(ctx context.Context, tenantID, userID string) (func(permission, action string) bool, error) {
	d, err := database(ctx)
	if err != nil {
		return nil, err
	}
	var member models.UserTenant
	err = d.Select("role", "permissions").Where("tenant_id = ? AND user_id = ?", tenantID, userID).Limit(1).Find(&member).Error
	return func(permission, action string) bool {
		return models.HasMemberPermission(member.Role, member.Permissions, permission, action)
	}, err
}

func (c PersonalChat) row(d *gorm.DB) *gorm.DB {
	return d.Model(&models.AssistantChat{}).Where("tenant_id = ? AND user_id = ? AND channel_id = ? AND sender_id = ?", c.TenantID, c.UserID, c.ChannelID, c.SenderID)
}

// Confirmed is the ID of the chat (models.AssistantChat) once the user said on
// the app that it is theirs, else "". Another account, or another user of this
// one, is another chat.
func (c PersonalChat) Confirmed(ctx context.Context) (string, error) {
	d, err := database(ctx)
	if err != nil {
		return "", err
	}
	var row models.AssistantChat
	err = c.row(d).Select("id").Where("confirmed_at IS NOT NULL").Limit(1).Find(&row).Error
	return row.ID, err
}

// ConfirmedChat is the chat Confirmed named id; false once it is gone.
func ConfirmedChat(ctx context.Context, tenantID, id string) (PersonalChat, bool, error) {
	d, err := database(ctx)
	if err != nil {
		return PersonalChat{}, false, err
	}
	var row models.AssistantChat
	res := d.Where("tenant_id = ? AND id = ? AND confirmed_at IS NOT NULL", tenantID, id).Limit(1).Find(&row)
	return PersonalChat{TenantID: row.TenantID, ChannelID: row.ChannelID, SenderID: row.SenderID, UserID: row.UserID}, res.RowsAffected == 1, res.Error
}

// AskToConfirm returns the ID under which the user confirms the chat on the
// app. Only this chat is told the ID, so whoever confirms it reads the chat
// and holds the user's account.
func (c PersonalChat) AskToConfirm(ctx context.Context) (string, error) {
	d, err := database(ctx)
	if err != nil {
		return "", err
	}
	if err := d.Clauses(clause.OnConflict{DoNothing: true}).Create(&models.AssistantChat{ID: uuid.NewString(), TenantID: c.TenantID,
		UserID: c.UserID, ChannelID: c.ChannelID, SenderID: c.SenderID, CreatedAt: time.Now()}).Error; err != nil {
		return "", err
	}
	var row models.AssistantChat
	err = c.row(d).Select("id").Take(&row).Error
	return row.ID, err
}

// StillGranted reports whether a reply made under grant may still go to chat,
// whose user is read again by the caller: what the assistants told the turn is
// for the person who confirmed the chat, while they are that person.
func (c PersonalChat) StillGranted(ctx context.Context, grant *engine.AssistantsGrant) (bool, error) {
	if grant == nil || grant.ChatID == "" {
		return true, nil // the turn learned nothing of the assistants
	}
	if c.UserID != grant.UserID {
		return false, nil
	}
	now, err := OwnAssistants(ctx, c, grant.TurnID)
	return now != nil && now.ChatID != "", err
}

// ErrTooManyPersonal: the person already has as many assistants as allowed.
var ErrTooManyPersonal = errors.New("too many personal assistants")

// ListAgentsOf returns the agents that belong to ownerUserID ("" = the
// company's), without their prompts.
func ListAgentsOf(ctx context.Context, tenantID, ownerUserID string) ([]Agent, error) {
	d, err := database(ctx)
	if err != nil {
		return nil, err
	}
	var rows []models.AIAgent
	if err := d.Omit("system_prompt").Where("tenant_id = ? AND owner_user_id = ?", tenantID, ownerUserID).
		Order("created_at, `key`").Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]Agent, len(rows))
	for i, r := range rows {
		out[i] = FromModel(r)
		out[i].Options.Playbooks = nil
	}
	return out, nil
}

// AgentNames maps every agent of the tenant, personal ones too, to its name.
func AgentNames(ctx context.Context, tenantID string) (map[string]string, error) {
	d, err := database(ctx)
	if err != nil {
		return nil, err
	}
	var rows []models.AIAgent
	if err := d.Select("id", "name").Where("tenant_id = ?", tenantID).Find(&rows).Error; err != nil {
		return nil, err
	}
	names := make(map[string]string, len(rows))
	for _, r := range rows {
		names[r.ID] = r.Name
	}
	return names, nil
}

// GetPersonalAgent returns one of userID's own assistants with its prompt.
func GetPersonalAgent(ctx context.Context, tenantID, userID, id string) (Agent, error) {
	if userID == "" {
		return Agent{}, ErrNotFound
	}
	a, err := GetAnyAgent(ctx, tenantID, id)
	if err == nil && a.OwnerUserID != userID {
		return Agent{}, ErrNotFound
	}
	return a, err
}

// SavePersonalAgent creates (empty ID) or updates one of userID's own
// assistants. A person keeps at most limit of them.
func SavePersonalAgent(ctx context.Context, tenantID, userID string, in Agent, limit int) (Agent, error) {
	if userID == "" {
		return Agent{}, ErrNotFound
	}
	in.Kind, in.OwnerUserID = KindPersonal, userID
	if in.ID == "" {
		in.Key = "rieng-" + uuid.NewString()[:13]
	}
	return saveAgent(ctx, tenantID, userID, in, func(tx *gorm.DB) error {
		var count int64
		if err := tx.Model(&models.AIAgent{}).Where("tenant_id = ? AND owner_user_id = ?", tenantID, userID).Count(&count).Error; err != nil {
			return err
		}
		if count >= int64(limit) {
			return ErrTooManyPersonal
		}
		return nil
	})
}

// DeletePersonalAgent removes one of userID's own assistants.
func DeletePersonalAgent(ctx context.Context, tenantID, userID, id string) error {
	if userID == "" {
		return ErrNotFound
	}
	return deleteAgent(ctx, tenantID, userID, id)
}

// DeletePersonalAgentsOf removes every assistant of a person who leaves the
// tenant, their schedules, and the chats they ran them from, in the caller's
// transaction.
func DeletePersonalAgentsOf(tx *gorm.DB, tenantID, userID string) error {
	if userID == "" {
		return nil
	}
	own := tx.Model(&models.AIAgent{}).Select("id").Where("tenant_id = ? AND owner_user_id = ?", tenantID, userID)
	if err := tx.Where("tenant_id = ? AND agent_id IN (?)", tenantID, own).Delete(&models.AIAgentRevision{}).Error; err != nil {
		return err
	}
	for _, model := range []any{&models.AssistantSchedule{}, &models.AssistantChat{}} {
		if err := tx.Where("tenant_id = ? AND user_id = ?", tenantID, userID).Delete(model).Error; err != nil {
			return err
		}
	}
	return tx.Where("tenant_id = ? AND owner_user_id = ?", tenantID, userID).Delete(&models.AIAgent{}).Error
}

// PersonalTool is a tool a person may tick on their assistant.
type PersonalTool struct {
	Name   string `json:"name"`
	Group  string `json:"group"`
	Writes bool   `json:"writes"`
	// Needs lists the workspace permissions the person lacks to have the
	// tool used for them; empty when it works.
	Needs []string `json:"needs"`
	// Edit is the permission they must hold to change things, not only to read.
	Edit string `json:"edit,omitempty"`
}

// PersonalTools lists what a personal assistant can be given: the tools that
// work on a task, each with what the person still lacks (has reports whether
// they hold a workspace permission).
func PersonalTools(has func(permission, action string) bool) []PersonalTool {
	out := []PersonalTool{}
	for _, t := range Catalog() {
		if !t.Tasks || t.Hidden {
			continue
		}
		needs, known := toolMissing(t, has)
		if !known {
			continue
		}
		out = append(out, PersonalTool{Name: t.Name, Group: t.Group, Writes: t.Writes, Needs: needs, Edit: ToolEditPermission[t.Name]})
	}
	return out
}
