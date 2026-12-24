package agents

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

func personalDraft(name string) Agent {
	return Agent{Name: name, Provider: "openai", Model: "gpt-5-mini", SystemPrompt: "Bạn là trợ lý.", IsActive: true, Tools: []string{ToolCreateFile}}
}

// A personal assistant belongs to one person: the company's screens, teams
// and saves never touch it, and neither does a colleague.
func TestPersonalAssistantsStayWithTheirOwnerMySQL(t *testing.T) {
	connectTestMySQL(t)
	tenant, _ := seedTenant(t, "", "")
	ctx := t.Context()
	an, binh := uuid.NewString(), uuid.NewString()

	company, err := SaveAgent(ctx, tenant, an, Agent{Key: "ke-toan", Name: "Kế toán", Audience: AudienceStaff, Runtime: RuntimeNative,
		Provider: "openai", Model: "gpt-5-mini", SystemPrompt: "x", IsActive: true})
	must(t, err)
	draft := personalDraft("Trợ lý đơn hàng")
	draft.Audience, draft.Runtime = AudienceCustomer, RuntimeLangflow // not the person's to choose
	draft.Options.TaskBudgetUSD = 1.5
	own, err := SavePersonalAgent(ctx, tenant, an, draft, 2)
	must(t, err)
	if own.Kind != KindPersonal || own.OwnerUserID != an || own.Audience != AudienceStaff || own.Runtime != RuntimeNative || own.Options.TaskBudgetUSD != 1.5 || !own.CanRunTasks() {
		t.Fatalf("assistant = %+v", own)
	}

	list, err := ListAgents(ctx, tenant)
	must(t, err)
	if len(list) != 1 || list[0].ID != company.ID {
		t.Errorf("company agents = %+v", list)
	}
	if list, err = ListAgentsOf(ctx, tenant, an); err != nil || len(list) != 1 || list[0].ID != own.ID {
		t.Errorf("own assistants = %+v, %v", list, err)
	}
	if _, err := GetAgent(ctx, tenant, own.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("a company screen opened a personal assistant: %v", err)
	}
	if _, err := GetPersonalAgent(ctx, tenant, binh, own.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("a colleague opened it: %v", err)
	}
	if _, err := GetPersonalAgent(ctx, tenant, an, company.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("a company agent read as personal: %v", err)
	}

	stolen := own
	if _, err := SaveAgent(ctx, tenant, binh, stolen); err == nil {
		t.Error("the company's editor saved a personal assistant")
	}
	stolen.Kind = ""
	if _, err := SaveAgent(ctx, tenant, binh, stolen); !errors.Is(err, ErrNotFound) {
		t.Errorf("the company's editor took a personal assistant: %v", err)
	}
	if _, err := SavePersonalAgent(ctx, tenant, binh, own, 2); !errors.Is(err, ErrNotFound) {
		t.Errorf("a colleague saved it: %v", err)
	}
	takeover := personalDraft("Chiếm")
	takeover.ID = company.ID
	if _, err := SavePersonalAgent(ctx, tenant, an, takeover, 2); !errors.Is(err, ErrNotFound) {
		t.Errorf("a company agent became personal: %v", err)
	}
	if _, err := SaveTeam(ctx, tenant, an, TeamInput{Name: "Nhóm", Members: []MemberInput{{AgentID: own.ID}}}); err == nil {
		t.Error("a personal assistant joined a coordinator")
	}
	for name, err := range map[string]error{"company": DeleteAgent(ctx, tenant, own.ID), "colleague": DeletePersonalAgent(ctx, tenant, binh, own.ID),
		"company agent": DeletePersonalAgent(ctx, tenant, an, company.ID)} {
		if !errors.Is(err, ErrNotFound) {
			t.Errorf("delete through %s = %v", name, err)
		}
	}

	// The limit counts one person's own; changing one needs no free place.
	if _, err := SavePersonalAgent(ctx, tenant, an, personalDraft("Trợ lý kho"), 2); err != nil {
		t.Fatal(err)
	}
	if _, err := SavePersonalAgent(ctx, tenant, an, personalDraft("Thứ ba"), 2); !errors.Is(err, ErrTooManyPersonal) {
		t.Errorf("a third of two assistants: %v", err)
	}
	own.Name = "Trợ lý đơn"
	if own, err = SavePersonalAgent(ctx, tenant, an, own, 1); err != nil || own.Name != "Trợ lý đơn" {
		t.Errorf("rename at the limit = %q, %v", own.Name, err)
	}
	other, err := SavePersonalAgent(ctx, tenant, binh, personalDraft("Của Bình"), 2)
	must(t, err)

	names, err := AgentNames(ctx, tenant)
	if err != nil || names[own.ID] != "Trợ lý đơn" || names[company.ID] != "Kế toán" {
		t.Errorf("names = %v, %v", names, err)
	}

	// Leaving the company takes the person's assistants, and only theirs.
	must(t, DeletePersonalAgentsOf(db.DB, tenant, an))
	must(t, DeletePersonalAgentsOf(db.DB, tenant, ""))
	var left []string
	must(t, db.DB.Model(&models.AIAgent{}).Where("tenant_id = ?", tenant).Order("created_at").Pluck("id", &left).Error)
	if !slices.Equal(left, []string{company.ID, other.ID}) {
		t.Errorf("agents left = %v", left)
	}
	var revisions int64
	must(t, db.DB.Model(&models.AIAgentRevision{}).Where("agent_id = ?", own.ID).Count(&revisions).Error)
	if revisions != 0 {
		t.Errorf("%d revisions of a removed assistant", revisions)
	}
}

// A chat turn runs a person's assistants only with the right to have them,
// and while the company's agents work.
func TestOwnAssistantsMySQL(t *testing.T) {
	connectTestMySQL(t)
	tenant, _ := seedTenant(t, "", "")
	ctx := t.Context()
	member := func(role, permissions string) string {
		id := uuid.NewString()
		must(t, db.DB.Create(&models.User{ID: id, Email: id + "@example.test", PasswordHash: "x", Name: role}).Error)
		must(t, db.DB.Create(&models.UserTenant{UserID: id, TenantID: tenant, Role: role, Permissions: permissions}).Error)
		t.Cleanup(func() {
			db.DB.Where("tenant_id = ? AND user_id = ?", tenant, id).Delete(&models.UserTenant{})
			db.DB.Where("id = ?", id).Delete(&models.User{})
		})
		return id
	}
	owner, staff := member("owner", ""), member("member", `{"personal_assistants":"rw"}`)
	reader, other := member("member", `{"personal_assistants":"r"}`), member("member", `{"ai_agents":"w"}`)
	granted := func(user, turn string) bool {
		t.Helper()
		grant, err := OwnAssistants(ctx, PersonalChat{TenantID: tenant, ChannelID: "oa", SenderID: "z1", UserID: user}, turn)
		must(t, err)
		if grant != nil && (grant.UserID != user || grant.TurnID != turn || grant.ChatID != "") {
			t.Errorf("grant = %+v", grant)
		}
		return grant != nil
	}
	must(t, SetEnabled(ctx, tenant, owner, true))
	if granted(owner, "t1") {
		t.Error("granted without the ERP credential that serves a chat its tools")
	}
	must(t, db.DB.Create(&models.AppSetting{ID: uuid.NewString(), TenantID: tenant, SettingKey: "ai_agent_erp_token_private", ValuePlain: "fixture"}).Error)
	t.Cleanup(func() { db.DB.Where("tenant_id = ?", tenant).Delete(&models.AppSetting{}) })
	for name, c := range map[string]struct {
		user, turn string
		want       bool
	}{
		"owner": {owner, "t1", true}, "staff with the right": {staff, "t1", true},
		"read only": {reader, "t1", false}, "another right": {other, "t1", false},
		"not a member": {uuid.NewString(), "t1", false}, "nobody": {"", "t1", false}, "no message": {staff, "", false},
	} {
		if got := granted(c.user, c.turn); got != c.want {
			t.Errorf("%s: granted = %v", name, got)
		}
	}
	must(t, SetEnabled(ctx, tenant, owner, false))
	if granted(owner, "t1") || granted(staff, "t1") {
		t.Error("granted while the company's agents are off")
	}
}

// A Zalo account runs someone's assistants once they confirmed it is theirs:
// that account, on that channel, for that person.
func TestPersonalChatConfirmedMySQL(t *testing.T) {
	connectTestMySQL(t)
	tenant, _ := seedTenant(t, "", "")
	ctx, user := t.Context(), uuid.NewString()
	must(t, db.DB.Create(&models.User{ID: user, Email: user + "@example.test", PasswordHash: "x", Name: "x"}).Error)
	must(t, db.DB.Create(&models.UserTenant{UserID: user, TenantID: tenant, Role: "member", Permissions: `{"personal_assistants":"rw"}`}).Error)
	must(t, db.DB.Create(&models.AppSetting{ID: uuid.NewString(), TenantID: tenant, SettingKey: "ai_agent_erp_token", ValuePlain: "legacy"}).Error)
	t.Cleanup(func() {
		for _, m := range []any{&models.AssistantChat{}, &models.UserTenant{}, &models.AppSetting{}} {
			db.DB.Where("tenant_id = ?", tenant).Delete(m)
		}
		db.DB.Where("id = ?", user).Delete(&models.User{})
	})
	must(t, SetEnabled(ctx, tenant, user, true))
	chat := PersonalChat{TenantID: tenant, ChannelID: "oa", SenderID: "z1", UserID: user}
	id, err := chat.AskToConfirm(ctx)
	must(t, err)
	if again, err := chat.AskToConfirm(ctx); err != nil || again != id || id == "" {
		t.Errorf("asked again = %q (%v), want the first link %q", again, err, id)
	}
	asked, err := OwnAssistants(ctx, chat, "t1")
	must(t, err)
	if asked == nil || asked.ChatID != "" {
		t.Fatalf("grant before confirming = %+v", asked)
	}
	must(t, db.DB.Model(&models.AssistantChat{}).Where("id = ?", id).Update("confirmed_at", time.Now()).Error)
	grant, err := OwnAssistants(ctx, chat, "t1")
	must(t, err)
	if grant == nil || grant.ChatID != id {
		t.Fatalf("grant after confirming = %+v", grant)
	}
	still := func(c PersonalChat, g *engine.AssistantsGrant) bool {
		t.Helper()
		ok, err := c.StillGranted(ctx, g)
		must(t, err)
		return ok
	}
	if !still(chat, grant) || !still(chat, asked) || !still(chat, nil) {
		t.Error("a reply to the person themselves was held back")
	}
	for name, other := range map[string]PersonalChat{
		"another account": {tenant, "oa", "z2", user}, "another channel": {tenant, "zalo", "z1", user},
		"another person": {tenant, "oa", "z1", uuid.NewString()}, "nobody": {tenant, "oa", "z1", ""},
	} {
		if got, err := other.Confirmed(ctx); err != nil || got != "" {
			t.Errorf("%s: confirmed = %q (%v)", name, got, err)
		}
		if still(other, grant) {
			t.Errorf("%s: may still get the reply", name)
		}
	}
	if got, ok, err := ConfirmedChat(ctx, tenant, id); err != nil || !ok || got != chat {
		t.Errorf("chat %s = %+v, %v (%v)", id, got, ok, err)
	}
	must(t, db.DB.Model(&models.UserTenant{}).Where("tenant_id = ?", tenant).Update("permissions", "{}").Error)
	if still(chat, grant) {
		t.Error("a reply goes out after the right was taken away")
	}
	// Leaving the company takes the confirmations along.
	must(t, DeletePersonalAgentsOf(db.DB, tenant, user))
	if _, ok, _ := ConfirmedChat(ctx, tenant, id); ok {
		t.Error("still confirmed after leaving")
	}
}
