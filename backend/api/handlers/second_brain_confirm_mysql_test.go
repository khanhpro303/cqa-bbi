package handlers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agents/agentstest"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
	"github.com/vietbui/chat-quality-agent/tenantpath"
)

// An admin writes the staff list, so it does not prove whose a Zalo account
// is: one that they link to the Owner trains the vault only once the Owner,
// signed in on the app, says it is theirs.
func TestSecondBrainWaitsForThePersonToConfirmTheirZaloMySQL(t *testing.T) {
	f := newChatFixture(t)
	t.Setenv("APP_URL", "https://app.test")
	channel, message := personalZaloStaffChat(t, f)
	v := trainedVault(t, f.tenant)
	f.member(t, "user-2", `{"second_brain":"rw"}`)
	const zalo = "99333"
	row := models.ZaloWhitelist{ID: pkg.NewUUID(), TenantID: f.tenant, ChannelID: channel.ID, UserID: "user-2", ZaloUserID: zalo, Name: "Admin", Status: "active", UpdatedAt: time.Now().Add(-time.Hour)}
	if err := db.DB.Create(&row).Error; err != nil {
		t.Fatal(err)
	}
	link := func(user string) {
		t.Helper()
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPut, "/", strings.NewReader(`{"user_id":"`+user+`"}`))
		c.Params = gin.Params{{Key: "id", Value: row.ID}}
		c.Set("tenant_id", f.tenant)
		c.Set("user_id", "user-admin")
		c.Set("tenant_role", "admin")
		if UpdateZaloWhitelistUser(c); w.Code != http.StatusOK {
			t.Fatalf("link the account to %s: %d %s", user, w.Code, w.Body)
		}
	}
	flow := engine.LangflowConfig{APIURL: "https://langflow.test", APIKey: "k", FlowID: "private", PublicFlowID: "public",
		APIKeySource: engine.LangflowSourceTenant, FlowIDSource: engine.LangflowSourceTenant, PublicFlowIDSource: engine.LangflowSourceTenant}
	// turn is a new message from the account, answered as user's.
	turn := func(user, text string) (personalZaloDirectGrant, *engine.GroupPermissionContext, string) {
		t.Helper()
		req := message(zalo)
		req.Text, req.SentAt = text, time.Now().Add(time.Second)
		staff := personalZaloERPIdentity{ID: row.ID, AgentType: agents.TierPrivate, StaffUserID: user}
		staff.SecondBrain = personalZaloSecondBrain(t.Context(), req, staff)
		grant, err := preparePersonalZaloDirectGrant(t.Context(), f.cfg, req, staff, flow, "s", nil, agentstest.Plan("Hỗ trợ nhân viên."), false)
		if err != nil {
			t.Fatal(err)
		}
		p, err := engine.VerifyPermissionToken(grant.permission, stockFixtureSigningKey)
		if err != nil {
			t.Fatal(err)
		}
		if p.SecondBrain == nil || p.SecondBrain.UserID != user || p.SecondBrain.Turn != grant.secondBrain.Turn {
			t.Fatalf("grant = %+v, the reply's %+v", p.SecondBrain, grant.secondBrain)
		}
		return grant, p, personalZaloSenderRule(t.Context(), req, staff)
	}
	call := func(p *engine.GroupPermissionContext, tool string, args map[string]json.RawMessage) (map[string]any, bool) {
		t.Helper()
		result := handleSecondBrainTool(t.Context(), f.tenant, agents.TierPrivate, p, tool, args)
		var body map[string]any
		if err := json.Unmarshal([]byte(result["content"].([]gin.H)[0]["text"].(string)), &body); err != nil {
			t.Fatal(err)
		}
		return body, result["isError"].(bool)
	}
	note := map[string]json.RawMessage{"rules_version": json.RawMessage(`"abc"`), "folder": json.RawMessage(`"quy-trinh"`), "name": json.RawMessage(`"Đổi trả"`), "content": json.RawMessage(`"Đổi trong 7 ngày"`)}
	// asked is what every tool answers before the person confirmed: the link.
	asked := func(user string) string {
		t.Helper()
		grant, p, rule := turn(user, "LƯU 4821")
		id := ""
		for tool, args := range map[string]map[string]json.RawMessage{agents.ToolSecondBrainRead: nil, agents.ToolSecondBrainDraft: note, agents.ToolSecondBrainSave: nil} {
			body, failed := call(p, tool, args)
			said := fmt.Sprint(body["message"])
			_, found, ok := strings.Cut(said, "https://app.test/"+tenantpath.For(f.tenant)+"?confirm_zalo=")
			if !failed || body["error"] != "confirm_zalo" || !ok || len(found) != 36 || (id != "" && id != found) || !strings.Contains(said, "second brain") {
				t.Fatalf("%s before confirming = %v", tool, body)
			}
			id = found
		}
		if len(v.asked) != 0 || len(v.saved) != 0 {
			t.Fatalf("before confirming the vault was asked for %+v, saved %v", v.asked, v.saved)
		}
		// The message still reaches the agent, and its reply takes the link along.
		if !strings.Contains(rule, "second brain") {
			t.Errorf("the classifier reads %q", rule)
		}
		if reply := "Bạn mở liên kết này nhé."; agents.ShowNoteDraft(t.Context(), f.tenant, grant.secondBrain, reply) != reply {
			t.Error("the reply with the link changed")
		}
		return id
	}

	link("user-1")
	id := asked("user-1")
	if again := asked("user-1"); again != id {
		t.Errorf("asked again with another link: %s, %s", id, again)
	}

	// Only the Owner confirms, whatever else an admin may do.
	path := "/my-assistants/chats/" + id
	for _, permissions := range []string{`{"settings":"rw"}`, `{"second_brain":"r"}`} {
		if code, body := f.as("user-admin", "admin", permissions, http.MethodPost, path+"/confirm", nil); code != http.StatusForbidden {
			t.Errorf("an admin with %s confirms: %d %s", permissions, code, body)
		}
	}
	if code, body := f.as("user-admin", "admin", `{"second_brain":"rw"}`, http.MethodPost, path+"/confirm", nil); code != http.StatusNotFound {
		t.Errorf("a trainer confirms for the Owner: %d %s", code, body)
	}
	asked("user-1")
	if code, body := f.as("user-1", "owner", "", http.MethodGet, path, nil); code != http.StatusOK || !strings.Contains(body, `"channel":"Zalo"`) {
		t.Fatalf("the Owner opens the link: %d %s", code, body)
	}
	if code, body := f.as("user-1", "owner", "", http.MethodPost, path+"/confirm", nil); code != http.StatusOK {
		t.Fatalf("the Owner confirms: %d %s", code, body)
	}
	_, p, _ := turn("user-1", "Ghi giúp mình")
	if body, failed := call(p, agents.ToolSecondBrainRead, nil); failed || body["rules_version"] != "abc" {
		t.Errorf("after confirming it reads %v", body)
	}
	if body, failed := call(p, agents.ToolSecondBrainDraft, note); failed || len(v.asked) != 1 {
		t.Errorf("after confirming it drafts %v", body)
	}
	if body, failed := call(p, agents.ToolSecondBrainSave, nil); failed || body["status"] != "nothing_saved" {
		t.Errorf("after confirming it saves %v", body)
	}

	// Someone else's from now on, who confirms for themselves.
	v.asked = nil
	link("user-2")
	if other := asked("user-2"); other == id {
		t.Error("one confirmation serves two people")
	}

	// Without the app's address there is no link to send, and the person is told so.
	t.Setenv("APP_URL", "")
	_, p, _ = turn("user-2", "Ghi giúp mình")
	if body, failed := call(p, agents.ToolSecondBrainRead, nil); !failed || body["error"] != "confirm_zalo" ||
		!strings.Contains(fmt.Sprint(body["message"]), "second brain") || !strings.Contains(fmt.Sprint(body["message"]), "địa chỉ ứng dụng trong Cài đặt") {
		t.Errorf("without the app's address: %v", body)
	}
}

// Someone who trains the vault and has no assistants confirms their Zalo on
// the app, and opens nothing else of the assistants.
func TestTrainersOnlyConfirmTheirZaloMySQL(t *testing.T) {
	f := newChatFixture(t)
	f.link(t, "zalo-new", "user-2")
	id, err := agents.PersonalChat{TenantID: f.tenant, ChannelID: f.channel, SenderID: "zalo-new", UserID: "user-2"}.AskToConfirm(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	const trainer = `{"second_brain":"rw"}`
	for _, c := range []struct{ method, path string }{
		{http.MethodGet, ""}, {http.MethodPost, ""}, {http.MethodPut, "/a1"}, {http.MethodDelete, "/a1"}, {http.MethodGet, "/options"}, {http.MethodGet, "/chats"},
		{http.MethodGet, "/schedules"}, {http.MethodPost, "/schedules"}, {http.MethodPut, "/schedules/s1"}, {http.MethodDelete, "/schedules/s1"},
	} {
		if code, body := f.as("user-2", "member", trainer, c.method, "/my-assistants"+c.path, map[string]any{}); code != http.StatusForbidden {
			t.Errorf("%s %s = %d %s", c.method, c.path, code, body)
		}
	}
	path := "/my-assistants/chats/" + id
	for _, permissions := range []string{`{}`, `{"second_brain":"r"}`} {
		if code, _ := f.as("user-2", "member", permissions, http.MethodGet, path, nil); code != http.StatusForbidden {
			t.Errorf("%s opens the link: %d", permissions, code)
		}
	}
	if code, body := f.as("user-2", "member", trainer, http.MethodGet, path, nil); code != http.StatusOK || !strings.Contains(body, `"confirmed_at":null`) {
		t.Errorf("the link opens %d %s", code, body)
	}
	if code, body := f.as("user-2", "member", trainer, http.MethodPost, path+"/confirm", nil); code != http.StatusOK || strings.Contains(body, `"confirmed_at":null`) {
		t.Errorf("confirming = %d %s", code, body)
	}
	if _, ok, err := agents.ConfirmedChat(t.Context(), f.tenant, id); err != nil || !ok {
		t.Errorf("confirmed %v, %v", ok, err)
	}
	var logged int64
	if err := db.DB.Model(&models.ActivityLog{}).Where("tenant_id = ? AND user_id = ? AND action = ?", f.tenant, "user-2", "my_assistants.confirm_zalo").Count(&logged).Error; err != nil || logged != 1 {
		t.Errorf("logged %d times, %v", logged, err)
	}
}

// A reply waits its turn at the gateway. One of a turn that could train the
// vault may show a draft with its code: it goes out only while the account is
// still that person's.
func TestPersonalZaloSecondBrainReplyRecheckMySQL(t *testing.T) {
	f := newChatFixture(t)
	channel, message := personalZaloStaffChat(t, f)
	trainedVault(t, f.tenant)
	f.member(t, "user-2", `{"second_brain":"rw"}`)
	req := message("99112")
	const reply = "Ghi chú mới: a.md\n\nNhắn LƯU 4821 trước 10:00 để lưu."
	send := func(grant *engine.SecondBrainGrant) int {
		t.Helper()
		written := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(written)
		writePersonalZaloDirectReply(c, f.cfg.EncryptionKey, req, gin.H{"reply": reply}, personalZaloERPIdentity{}, personalZaloDirectGrant{secondBrain: grant})
		var out struct {
			Token string `json:"delivery_token"`
		}
		if err := json.Unmarshal(written.Body.Bytes(), &out); err != nil || out.Token == "" {
			t.Fatalf("reply = %s, %v", written.Body, err)
		}
		check := req
		check.DeliveryToken, check.DeliveryPart, check.DeliveryDigest = out.Token, "text", personalZaloIdentityDigest(reply)
		c, _ = gin.CreateTestContext(httptest.NewRecorder())
		checkPersonalZaloDelivery(c, t.Context(), f.cfg.EncryptionKey, channel, check, nil)
		return c.Writer.Status()
	}
	grant := personalZaloSecondBrain(t.Context(), req, personalZaloERPIdentity{ID: "staff-2", AgentType: agents.TierPrivate})
	if grant == nil {
		t.Fatal("no grant")
	}
	if code := send(grant); code != http.StatusOK {
		t.Errorf("reply to the person themselves = %d", code)
	}
	for _, user := range []string{"user-1", ""} {
		if err := db.DB.Model(&models.ZaloWhitelist{}).Where("channel_id = ? AND zalo_user_id = ?", channel.ID, "99112").Update("user_id", user).Error; err != nil {
			t.Fatal(err)
		}
		if code := send(grant); code != http.StatusNoContent {
			t.Errorf("after the account was linked to %q = %d", user, code)
		}
		if code := send(nil); code != http.StatusOK {
			t.Errorf("any other reply, linked to %q = %d", user, code)
		}
	}
}
