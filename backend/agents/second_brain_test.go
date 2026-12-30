package agents

import (
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf16"
	"unicode/utf8"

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

		// As people type it.
		"Ok lưu 4821":              {"4821"},
		"ok, đồng ý lưu 4821":      {"4821"},
		"LƯU4821":                  {"4821"},
		"Lưu: 4821":                {"4821"},
		"Lưu mã số 4821":           {"4821"},
		"Lưu mã: 4821":             {"4821"},
		"lưu 4821 giúp mình":       {"4821"},
		"lưu giúp anh 4821 nhé em": {"4821"},
		"lưu 4821 nhá":             {"4821"},
		"Lưu bản 4821":             {"4821"},
		"Lưu 4821 và 5932":         {"4821", "5932"},
		"LƯU 4821 👍":               {"4821"},
		"Lưu 4821 nhé 🙏🏻❤️":        {"4821"},
		"chưa lưu 4821":            nil,
		"lưu 4821 không?":          nil,
		"lưu 4821 nhé?":            nil,
		"lưu 4821 nhưng sửa giá":   nil,
		"không lưu 4821":           nil,
		"lưu 4821 rồi à":           nil,
		"LƯU 4821 👎":               nil,
		"lưu 48215932":             nil,
		"lưu 4821 giá 5932":        nil,
	} {
		if got := saveCodes([]string{text}); !slices.Equal(got, want) {
			t.Errorf("%q = %v, want %v", text, got, want)
		}
	}
	if got := saveCodes([]string{"lưu 1111", "lưu 2222", "lưu 1111"}); !slices.Equal(got, []string{"1111", "2222"}) {
		t.Errorf("several messages = %v", got)
	}
}

// A message about nothing but the drafts, a bare yes beside it aside.
func TestOnlyNotes(t *testing.T) {
	for text, want := range map[string]bool{
		"Ok lưu 4821": true, "lưu 4821\n\nLƯU 5932 nhé": true, "Ok rồi lưu 4821": true, "Duyệt, LƯU 4821": true, "ok\nLƯU 4821": true, "LƯU 4821\nok em": true,
		"lưu 4821\nvà gửi mail luôn": false, "ok": false, "": false, "ok gửi đi": false, "lưu ý khách 4821 nhé": false,
	} {
		if got := onlyNotes(text); got != want {
			t.Errorf("%q: %v", text, got)
		}
	}
}

// Whoever takes it back in the same turn has nothing saved, whether they send
// one message or several. What they agree to after that counts.
func TestSaveCodesTakenBack(t *testing.T) {
	for text, want := range map[string][]string{
		"LƯU 4821\nkhoan, đừng lưu":                         nil,
		"LƯU 4821\nĐỪNG":                                    nil,
		"LƯU 4821\nchờ anh xem lại":                         nil,
		"LƯU 4821\nđợi chút":                                nil,
		"LƯU 4821\nà thôi":                                  nil,
		"LƯU 4821\nhủy nhé":                                 nil,
		"LƯU 4821\nhuỷ nhé":                                 nil,
		"LƯU 4821\nu\u031B\u0300m, su\u031B\u0309a lại giá": nil, // letters in parts
		"LƯU 4821\nkhông lưu nữa":                           nil,
		"LUU 4821\nkhoan dung luu":                          nil,
		"LUU 4821\nkhong luu nua":                           nil,
		"LUU 4821\nthoi":                                    nil,
		"LUU 4821\nsua lai gia":                             nil,
		"LƯU 4821\nđừng lưu 5932":                           nil,
		"khoan\nLƯU 4821":                                   {"4821"},
		"LƯU 4821\nkhoan\nLƯU 5932":                         {"5932"},
		"LƯU 4821\nkhoan\nà LƯU 4821 đi":                    {"4821"},
		"LƯU 4821\nkhoan\nLƯU 4821 đi":                      {"4821"},
		"LƯU 4821\ncho anh xem tồn kho mũ size L":           {"4821"},
		"LƯU 4821\nthời gian giao hàng là bao lâu":          {"4821"},
		"LƯU 4821\nkhoản nợ của S084 là bao nhiêu":          {"4821"},
		"LƯU 4821\nanh Huy có đơn mới không":                {"4821"},
		"LƯU 4821\nkhách đổi trả thì sao em":                {"4821"},
		"LƯU 4821\ncảm ơn em":                               {"4821"},
		"LƯU 4821\nà không":                                 nil,
		"LƯU 4821\nko":                                      nil,
		"LƯU 4821\nà chưa được":                             nil,
		"LƯU 4821\nkhông phải bản này":                      nil,
		"LƯU 4821\nnhầm rồi":                                nil,
		"LƯU 4821\nsai rồi em":                              nil,
		"LƯU 4821\nbỏ đi":                                   nil,
		"LƯU 4821\ntừ từ đã":                                nil,
		"LƯU 4821\nko lưu nữa":                              nil,
		"LƯU 4821\nk lưu nha":                               nil,
		"LƯU 4821\nđược không?":                             nil,
		"LƯU 4821\nđổi giá thành 600k nhé":                  nil,
		"LƯU 4821\nanh không muốn lưu nữa":                  nil,
		"LƯU 4821\nmình chưa muốn lưu":                      nil,
		"LƯU 4821\nanh không đồng ý":                        nil,
		"LƯU 4821\nanh đổi ý rồi":                           nil,
		"LƯU 4821\nlộn rồi":                                 nil,
		"LƯU 4821\nkhỏi lưu nha":                            nil,
		"LƯU 4821\nanh cảm ơn":                              {"4821"},
		"đừng\nlưu 4821":                                    nil,
		"LƯU 4821\nkhông\nlưu 4821":                         nil,
		"đừng\nà mà\nlưu 4821":                              {"4821"},
	} {
		for name, texts := range map[string][]string{"one message": {text}, "several": strings.Split(text, "\n")} {
			if got := saveCodes(texts); !slices.Equal(got, want) {
				t.Errorf("%s, %q = %v, want %v", name, text, got, want)
			}
		}
	}
}

// The draft stays whole under any reply: a long one is cut and says so.
func TestAddNoteDraftKeepsTheDraftWhole(t *testing.T) {
	units := func(text string) int { return len(utf16.Encode([]rune(text))) }
	draft := strings.Repeat("ghi 👍 ", 250) + "Nhắn LƯU 4821"
	for _, reply := range []string{"Tồn kho: " + strings.Repeat("mũ 😀 ", 400), strings.Repeat("dài ", 499)} {
		got := AddNoteDraft(reply, draft)
		if units(got) > maxZaloReply || !strings.HasSuffix(got, replyWasCut+"\n\n"+draft) || !strings.HasPrefix(got, reply[:20]) || !utf8.ValidString(got) {
			t.Errorf("%d units: %q", units(got), got)
		}
	}
	if full := strings.Repeat("x", maxZaloReply-10); AddNoteDraft("Dạ, bạn xem nhé.", full) != full {
		t.Error("a draft that fills the message shares it")
	}
	if got := AddNoteDraft(" Dạ. ", ""); got != " Dạ. " {
		t.Errorf("without a draft the reply is %q", got)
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
		grant, err := TurnSecondBrain(t.Context(), chat, []string{"lưu 4821"}, at, at)
		must(t, err)
		return grant
	}
	grant := turn(time.Now())
	if grant == nil || grant.UserID != lan || !slices.Equal(grant.Codes, []string{"4821"}) || !grant.Answered || !grant.Last.Equal(grant.At) {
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
	if grant, err := TurnSecondBrain(t.Context(), PersonalChat{TenantID: tenant, ChannelID: channels[0], SenderID: "1"}, nil, time.Now(), time.Now()); grant != nil || err != nil {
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
	for reply, want := range map[string]string{"Bạn xem nhé.": "Bạn xem nhé.\n\nbản sau", "": "bản sau"} {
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
	if rule := SecondBrainIntentRule(tenant, "cũ", grant); !strings.HasPrefix(rule, "cũ\n\n") || !strings.Contains(rule, "IN_SCOPE") || !strings.Contains(rule, "Nhờ ghi nhớ, lưu lại một quy định") {
		t.Errorf("with one it reads %q", rule)
	}
	// A company that wrote its own text keeps it.
	prompt, _ := engine.LookupTaskPrompt(engine.PromptSecondBrainIntent)
	must(t, db.DB.Create(&models.AppSetting{ID: uuid.NewString(), TenantID: tenant, SettingKey: prompt.SettingKey(), ValuePlain: "Theo cách của công ty."}).Error)
	if rule := SecondBrainIntentRule(tenant, "cũ", grant); rule != "cũ\n\nTheo cách của công ty." {
		t.Errorf("with the company's own text it reads %q", rule)
	}
	for tier, want := range map[string]bool{TierPrivate: true, TierPublic: false} {
		p := engine.GroupPermissionContext{AgentType: tier, SecondBrain: grant}
		Selection{Agent: Agent{Key: "x"}}.ApplyTo(&p)
		if got := slices.ContainsFunc(p.AgentTools, IsSecondBrainTool); got != want {
			t.Errorf("%s tier: tools %v", tier, p.AgentTools)
		}
	}
}
