package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agenttask"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/fileread"
)

// Who trains the vault on Zalo has the bot read a file they sent there to its
// end, with that right alone.
func TestSecondBrainReadsSentFilesOnZaloMySQL(t *testing.T) {
	f := newChatFixture(t)
	testRedis(t)
	channel, message := personalZaloStaffChat(t, f)
	trainedVault(t, f.tenant)
	t.Setenv("ENCRYPTION_KEY", f.cfg.EncryptionKey)
	const host = "https://f1-zpc.zdn.vn/"
	var long strings.Builder
	for i := range 900 {
		fmt.Fprintf(&long, "Điều %d. Khách đổi hàng trong vòng %d ngày kể từ ngày nhận.\n", i+1, i+1)
	}
	contents := map[string][]byte{host + "dai": []byte(long.String()), host + "anh": knowledgeTestPNG(t), host + "la": []byte("MZ")}
	oldRead, oldLook := readSentFile, lookAtVaultPage
	t.Cleanup(func() { readSentFile, lookAtVaultPage = oldRead, oldLook })
	readSentFile = func(ctx context.Context, url string, most int64) ([]byte, error) {
		if data, ok := contents[url]; ok && int64(len(data)) <= most {
			return data, ctx.Err()
		}
		return nil, errors.New("gone")
	}
	var looks atomic.Int32
	lookAtVaultPage = func(_ context.Context, _ *config.Config, tenantID string, usage engine.AIUsageScope, p fileread.Picture, _ string) (agenttask.Seen, float64, error) {
		if looks.Add(1); tenantID != f.tenant || usage.ChannelID != channel.ID || usage.SenderExternalID != "99112" || len(p.JPEG) == 0 {
			t.Errorf("looked for %s, %+v", tenantID, usage)
		}
		return agenttask.Seen{Text: "Bảng giá trên ảnh"}, 0, nil
	}
	staff := personalZaloERPIdentity{ID: "staff-2", AgentType: agents.TierPrivate, StaffUserID: "user-2"}
	send := func(name string, at time.Time) personalZaloChatbotRequest {
		t.Helper()
		req := message("99112")
		req.SentAt = at
		kind := "file"
		if name == "anh" {
			kind = "image"
		}
		req.SourceAttachments = []models.WorkAttachmentSource{{MessageID: req.MessageID, Type: kind, Name: name + ".txt", URL: host + name}}
		if err := notePersonalZaloSentFiles(t.Context(), req); err != nil {
			t.Fatal(err)
		}
		return req
	}
	chat := agents.PersonalChat{TenantID: f.tenant, ChannelID: channel.ID, SenderID: "99112", UserID: "user-2"}
	f.member(t, "user-2", `{}`)
	send("dai", time.Now().Add(-time.Hour))
	if kept, err := chat.SentFiles(t.Context()); err != nil || len(kept) != 0 {
		t.Fatalf("kept without the right: %v, %v", kept, err)
	}

	f.member(t, "user-2", `{"second_brain":"rw"}`)
	send("la", time.Now().Add(-4*time.Minute))
	send("mat", time.Now().Add(-3*time.Minute))
	send("anh", time.Now().Add(-2*time.Minute))
	turn := send("dai", time.Now().Add(-time.Minute))
	send("sau", time.Now())
	sign := func() *engine.GroupPermissionContext {
		t.Helper()
		grant := personalZaloSecondBrain(t.Context(), turn, staff)
		if grant == nil || !grant.Last.Equal(turn.SentAt) {
			t.Fatalf("grant = %+v", grant)
		}
		return &engine.GroupPermissionContext{TenantID: f.tenant, ChannelID: channel.ID, ZaloUserID: "99112", AgentType: agents.TierPrivate, PersonalZalo: true, StaffUserID: "user-2", SecondBrain: grant,
			AgentTools: slices.Clone(agents.SecondBrainTools)}
	}
	call := func(ctx context.Context, p *engine.GroupPermissionContext, args map[string]any) (map[string]any, bool) {
		t.Helper()
		raw := map[string]json.RawMessage{}
		for key, value := range args {
			raw[key], _ = json.Marshal(value)
		}
		result := handleSecondBrainTool(ctx, f.tenant, agents.TierPrivate, p, agents.ToolSecondBrainRead, raw)
		var body map[string]any
		if err := json.Unmarshal([]byte(result["content"].([]gin.H)[0]["text"].(string)), &body); err != nil {
			t.Fatal(err)
		}
		return body, result["isError"].(bool)
	}
	p := sign()
	opened, failed := call(t.Context(), p, nil)
	ids := map[string]string{}
	var names []string
	listed, _ := opened["sent_files"].([]any)
	for _, item := range listed {
		file := item.(map[string]any)
		names = append(names, file["name"].(string))
		ids[file["name"].(string)] = file["file_id"].(string)
	}
	if failed || !slices.Equal(names, []string{"dai.txt", "Ảnh 1", "mat.txt", "la.txt"}) || !strings.Contains(fmt.Sprint(opened["next"]), "sent_files") {
		t.Fatalf("sent files %v, next = %v", names, opened["next"])
	}

	// To the end, every line once.
	var lines int
	for from, calls := 0, 0; ; calls++ {
		page, failed := call(t.Context(), p, map[string]any{"file_id": ids["dai.txt"], "from": from})
		if failed || calls > 9 {
			t.Fatalf("from %d: %v", from, page)
		}
		lines += len(page["rows"].([]any))
		next, more := page["next_from"].(float64)
		if !more {
			if calls == 0 || lines != 900 || !strings.Contains(fmt.Sprint(page["rows"]), "Điều 900.") {
				t.Errorf("read %d lines in %d calls", lines, calls+1)
			}
			break
		}
		from = int(next)
	}

	// A photo is looked at once, also by a later turn; a turn looks at a few.
	for range 2 {
		page, failed := call(t.Context(), sign(), map[string]any{"file_id": ids["Ảnh 1"]})
		if failed || !strings.Contains(fmt.Sprint(page["pages"]), "Bảng giá trên ảnh") || looks.Load() != 1 {
			t.Errorf("after %d looks: %v", looks.Load(), page)
		}
	}
	agents.ForgetTold(t.Context(), f.tenant, "user-2")
	if kept, err := agents.KeptFilePages(t.Context(), f.tenant, "user-2", ids["Ảnh 1"]); err != nil || len(kept) != 0 {
		t.Errorf("kept of someone who left: %v, %v", kept, err)
	}
	tired := sign()
	for range appChatMaxLooks {
		if _, err := agents.CountLook(t.Context(), tired.SecondBrain); err != nil {
			t.Fatal(err)
		}
	}
	if page, failed := call(t.Context(), tired, map[string]any{"file_id": ids["Ảnh 1"]}); !failed || looks.Load() != 1 || !strings.Contains(fmt.Sprint(page["message"]), "hết số trang ảnh") {
		t.Errorf("past what a turn may look at: %v", page)
	}

	short, cancel := context.WithTimeout(t.Context(), sentFilesReserve-time.Second)
	defer cancel()
	for name, c := range map[string]struct {
		ctx  context.Context
		args map[string]any
		code string
	}{
		"an unknown file":         {t.Context(), map[string]any{"file_id": "zkhac"}, "file_not_found"},
		"one Zalo no longer has":  {t.Context(), map[string]any{"file_id": ids["mat.txt"]}, "file_unavailable"},
		"no time left":            {short, map[string]any{"file_id": ids["dai.txt"]}, "file_too_slow"},
		"a page before the first": {t.Context(), map[string]any{"file_id": ids["dai.txt"], "page": -1}, "invalid_arguments"},
	} {
		if body, failed := call(c.ctx, p, c.args); !failed || body["error"] != c.code || body["message"] == "" {
			t.Errorf("%s: %v", name, body)
		}
	}
	f.member(t, "user-2", `{}`)
	if body, failed := call(t.Context(), p, map[string]any{"file_id": ids["dai.txt"]}); !failed || body["error"] != "permission_denied" {
		t.Errorf("after the right was taken away: %v", body)
	}
	if _, err := (secondBrain{}).read(t.Context(), map[string]json.RawMessage{"file_id": json.RawMessage(`"z1"`)}); err == nil {
		t.Error("the app reads files of Zalo")
	}
}
