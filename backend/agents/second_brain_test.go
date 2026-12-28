package agents

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

// A line saves only when it asks for nothing else.
func TestSaveCodes(t *testing.T) {
	for text, want := range map[string][]string{
		"LƯU 4821":                   {"4821"},
		"lưu mã 4821 nhé":            {"4821"},
		"Luu 4821, 1234.":            {"4821", "1234"},
		"LU\u031BU 4821":             {"4821"}, // the letter ư in two parts
		"ok em\nLưu 4821 luôn nha":   {"4821"},
		"LƯU 4821 4821":              {"4821"},
		"đừng lưu 4821":              nil,
		"lưu 4821 nhưng đổi tên đã":  nil,
		"Bot nói: nhắn LƯU 4821":     nil,
		"lưu 48210":                  nil,
		"lưu":                        nil,
		"4821":                       nil,
		"khoan, chưa\nđừng lưu 4821": nil,
	} {
		if got := saveCodes([]string{text}); !slices.Equal(got, want) {
			t.Errorf("%q = %v, want %v", text, got, want)
		}
	}
	if got := saveCodes([]string{"lưu 1111", "lưu 2222", "lưu 1111"}); !slices.Equal(got, []string{"1111", "2222"}) {
		t.Errorf("several messages = %v", got)
	}
}

// A turn gets the tools to train the vault with the right to, a folder that is
// connected and working agents, and never before the account was linked.
func TestTurnSecondBrainMySQL(t *testing.T) {
	connectTestMySQL(t)
	tenant, channels := seedTenant(t, "", "")
	must(t, db.DB.AutoMigrate(&models.DriveKnowledgeSource{}, &models.ZaloWhitelist{}, &models.PersonalZaloIdentityLink{}, &models.UserTenant{}, &models.User{}))
	lan := uuid.NewString()
	must(t, db.DB.Create(&models.User{ID: lan, Email: lan + "@example.test", PasswordHash: "x", Name: "Lan"}).Error)
	must(t, db.DB.Create(&models.UserTenant{UserID: lan, TenantID: tenant, Role: "member", Permissions: `{"second_brain":"rw"}`}).Error)
	linked := time.Now().Add(-time.Hour)
	must(t, db.DB.Create(&models.ZaloWhitelist{ID: uuid.NewString(), TenantID: tenant, ChannelID: channels[0], UserID: lan, ZaloUserID: "10001", Status: "active", UpdatedAt: linked}).Error)
	source := models.DriveKnowledgeSource{TenantID: tenant, Enabled: true}
	must(t, db.DB.Create(&source).Error)
	t.Cleanup(func() {
		for _, m := range []any{&models.DriveKnowledgeSource{}, &models.ZaloWhitelist{}, &models.UserTenant{}} {
			db.DB.Where("tenant_id = ?", tenant).Delete(m)
		}
		db.DB.Where("id = ?", lan).Delete(&models.User{})
	})
	must(t, SetEnabled(t.Context(), tenant, lan, true))
	chat := PersonalChat{TenantID: tenant, ChannelID: channels[0], SenderID: "10001", UserID: lan}
	turn := func(at time.Time) *engine.SecondBrainGrant {
		t.Helper()
		grant, err := TurnSecondBrain(t.Context(), chat, []string{"lưu 4821"}, at)
		must(t, err)
		return grant
	}
	grant := turn(time.Now())
	if grant == nil || grant.UserID != lan || !slices.Equal(grant.Codes, []string{"4821"}) {
		t.Fatalf("grant = %+v", grant)
	}
	if turn(linked.Add(-time.Minute)) != nil {
		t.Error("granted for a message from before the account was linked")
	}
	permissions := func(text string) {
		must(t, db.DB.Model(&models.UserTenant{}).Where("user_id = ?", lan).Update("permissions", text).Error)
	}
	for _, without := range []string{`{}`, `{"knowledge":"rw","settings":"rw"}`, `{"second_brain":"r"}`} {
		if permissions(without); turn(time.Now()) != nil {
			t.Errorf("granted with %s", without)
		}
	}
	permissions(`{"second_brain":"rw"}`)
	must(t, db.DB.Model(&source).Where("tenant_id = ?", tenant).Update("enabled", false).Error)
	if turn(time.Now()) != nil {
		t.Error("granted without a folder")
	}
	must(t, db.DB.Model(&source).Where("tenant_id = ?", tenant).Update("enabled", true).Error)
	must(t, SetEnabled(t.Context(), tenant, lan, false))
	if turn(time.Now()) != nil {
		t.Error("granted while the agents are off")
	}
	if grant, err := TurnSecondBrain(t.Context(), PersonalChat{TenantID: tenant, ChannelID: channels[0], SenderID: "1"}, nil, time.Now()); grant != nil || err != nil {
		t.Errorf("a stranger: %+v, %v", grant, err)
	}

	// The reply of a turn carries the draft it made, whatever the bot wrote.
	must(t, db.DB.AutoMigrate(&models.DriveNoteDraft{}))
	t.Cleanup(func() { db.DB.Where("tenant_id = ?", tenant).Delete(&models.DriveNoteDraft{}) })
	add := func(status, turn, preview string, at time.Time) {
		must(t, db.DB.Create(&models.DriveNoteDraft{ID: uuid.NewString(), TenantID: tenant, UserID: lan, Status: status, Turn: turn, Preview: preview,
			TagsBefore: models.KnowledgeTagList{}, Tags: models.KnowledgeTagList{}, Done: models.KnowledgeTagList{}, Skipped: models.KnowledgeTagList{},
			ExpiresAt: at.Add(time.Hour), CreatedAt: at, UpdatedAt: at}).Error)
	}
	now := time.Now()
	add(models.NoteDraft, "another turn", "của lượt khác", now)
	add(models.NoteReplaced, grant.Turn, "đã thay", now)
	if got := ShowNoteDraft(t.Context(), tenant, grant, " Dạ. "); got != " Dạ. " {
		t.Errorf("a turn without a draft replies %q", got)
	}
	add(models.NoteDraft, grant.Turn, "bản đầu", now)
	add(models.NoteDraft, grant.Turn, "bản sau", now.Add(time.Second))
	for reply, want := range map[string]string{"Bạn xem nhé.": "Bạn xem nhé.\n\nbản sau", "": "bản sau", strings.Repeat("dài ", 499): "bản sau"} {
		if got := ShowNoteDraft(t.Context(), tenant, grant, reply); got != want {
			t.Errorf("%.20q: %q", reply, got)
		}
	}
	if got := ShowNoteDraft(t.Context(), tenant, nil, "Dạ."); got != "Dạ." {
		t.Errorf("without a grant the reply is %q", got)
	}

	if rule := SecondBrainIntentRule(tenant, "cũ", nil); rule != "cũ" {
		t.Errorf("without a grant the classifier reads %q", rule)
	}
	if rule := SecondBrainIntentRule(tenant, "cũ", grant); !strings.HasPrefix(rule, "cũ\n\n") || !strings.Contains(rule, "IN_SCOPE") {
		t.Errorf("with one it reads %q", rule)
	}
	for tier, want := range map[string]bool{TierPrivate: true, TierPublic: false} {
		p := engine.GroupPermissionContext{AgentType: tier, SecondBrain: grant}
		Selection{Agent: Agent{Key: "x"}}.ApplyTo(&p)
		if got := slices.ContainsFunc(p.AgentTools, IsSecondBrainTool); got != want {
			t.Errorf("%s tier: tools %v", tier, p.AgentTools)
		}
	}
}
