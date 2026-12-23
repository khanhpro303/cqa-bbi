package agents

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/agentswitch"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"gorm.io/gorm"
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

// OwnAssistants is the grant of a chat turn to run userID's personal
// assistants; nil without the right to have them, or while the company has
// its agents switched off. The caller has proven that userID, a current
// member, wrote the message turnID names in their own chat with the bot.
func OwnAssistants(ctx context.Context, tenantID, userID, turnID string) (*engine.AssistantsGrant, error) {
	if userID == "" || turnID == "" {
		return nil, nil
	}
	d, err := database(ctx)
	if err != nil {
		return nil, err
	}
	if on, err := agentswitch.Enabled(d, tenantID); err != nil || !on {
		return nil, err
	}
	var member models.UserTenant
	if err := d.Select("role", "permissions").Where("tenant_id = ? AND user_id = ?", tenantID, userID).Limit(1).Find(&member).Error; err != nil {
		return nil, err
	}
	if !models.HasMemberPermission(member.Role, member.Permissions, models.PermPersonalAssistants, "w") {
		return nil, nil
	}
	return &engine.AssistantsGrant{UserID: userID, TurnID: turnID}, nil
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
// tenant, in the caller's transaction.
func DeletePersonalAgentsOf(tx *gorm.DB, tenantID, userID string) error {
	if userID == "" {
		return nil
	}
	own := tx.Model(&models.AIAgent{}).Select("id").Where("tenant_id = ? AND owner_user_id = ?", tenantID, userID)
	if err := tx.Where("tenant_id = ? AND agent_id IN (?)", tenantID, own).Delete(&models.AIAgentRevision{}).Error; err != nil {
		return err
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
}

// PersonalTools lists what a personal assistant can be given: the tools that
// work on a task, each with what the person still lacks (has reports whether
// they hold a workspace permission, read).
func PersonalTools(has func(permission string) bool) []PersonalTool {
	out := []PersonalTool{}
	for _, t := range Catalog() {
		if !t.Tasks || t.Hidden {
			continue
		}
		perms, known := toolPermissions(t)
		if !known {
			continue
		}
		needs := []string{}
		for _, perm := range perms {
			if !has(perm) {
				needs = append(needs, perm)
			}
		}
		out = append(out, PersonalTool{Name: t.Name, Group: t.Group, Writes: t.Writes, Needs: needs})
	}
	return out
}
