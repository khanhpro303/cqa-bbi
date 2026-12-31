package workers

import (
	"context"
	"github.com/vietbui/chat-quality-agent/caselink"
	"github.com/vietbui/chat-quality-agent/casework"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func TestZaloOAHandoverScopeKeepsS062FollowupsInOneBusinessThread(t *testing.T) {
	channel := models.Channel{ID: "oa-channel", TenantID: "tenant"}
	messages := []string{
		"Kích thước 64,55,51 ạ",
		"Em đóng thành 1 kiện to rồi",
		"Tất cả sản phẩm đều mới chưa qua sử dụng ạ",
		"Và 1 đôi snow man sz 2xl lỗi trả hãng ạ",
	}
	var threadID string
	for i, message := range messages {
		payload := ZaloWebhookPayload{EventName: "user_send_group_text", Timestamp: "fixture"}
		payload.Sender.ID = "s062-sender"
		payload.Recipient.ID = "ls22-group"
		payload.Message.MsgID = "msg-" + string(rune('a'+i))
		payload.Message.Text = message
		scope := zaloOAHandoverScope(channel, payload.Recipient.ID, payload.Sender.ID,
			complaintTurnID(channel.ID, payload), "normal")
		if scope.ThreadType != "group" || scope.ThreadID != "ls22-group" || scope.SenderID != "s062-sender" {
			t.Fatalf("message %q scope = %+v", message, scope)
		}
		if scope.Route != "normal" || scope.TurnID == "" {
			t.Fatalf("message %q route/turn = %+v", message, scope)
		}
		if threadID == "" {
			threadID = scope.ThreadID
		} else if scope.ThreadID != threadID {
			t.Fatalf("message %q moved from thread %q to %q", message, threadID, scope.ThreadID)
		}
	}
}

func TestZaloOANativeMentionsRequiresLinkedStaff(t *testing.T) {
	raw := zaloOARawMentions("[@10001] nhờ [@20003] xử lý với [@99999] và [@20003]", "10001")
	if len(raw) != 2 || raw[0].UserID != "20003" || raw[1].UserID != "99999" {
		t.Fatalf("raw mentions = %+v, want native employee IDs in first-seen order", raw)
	}
	if raw := zaloOARawMentions("@Bbi - Châu xử lý giúp"); len(raw) != 0 {
		t.Fatalf("typed display name must not establish a native OA tag: %+v", raw)
	}

	database, err := gorm.Open(mysql.New(mysql.Config{
		DSN: "fixture@tcp(127.0.0.1:3306)/fixture", SkipInitializeWithVersion: true,
	}), &gorm.Config{DryRun: true, DisableAutomaticPing: true, SkipDefaultTransaction: true})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := database.DB()
	if err != nil {
		t.Fatal(err)
	}
	previous := db.DB
	db.DB = database
	t.Cleanup(func() { db.DB = previous; _ = pool.Close() })
	if err := database.Callback().Query().After("gorm:query").Register("test:oa-mentions", func(tx *gorm.DB) {
		if rows, ok := tx.Statement.Dest.(*[]models.ZaloWhitelist); ok {
			*rows = []models.ZaloWhitelist{{ZaloUserID: "20003", Name: "Bbi - Châu", Status: "active"}}
		}
	}); err != nil {
		t.Fatal(err)
	}

	got := zaloOANativeMentions(context.Background(), "tenant", "channel",
		"[@10001] nhờ [@20003] xử lý với [@99999]", "10001")
	if len(got) != 1 || got[0].UserID != "20003" || got[0].DisplayName != "Bbi - Châu" {
		t.Fatalf("mentions = %+v, want the single linked employee", got)
	}
	if got := zaloOANativeMentions(context.Background(), "tenant", "channel", "@Bbi - Châu xử lý giúp"); len(got) != 0 {
		t.Fatalf("typed display name must not establish identity: %+v", got)
	}
}

func TestTrackZaloOAInternalWorkUsesStableInboundIdentity(t *testing.T) {
	previous := trackZaloOAWork
	defer func() { trackZaloOAWork = previous }()
	var got engine.InternalWorkTurn
	trackZaloOAWork = func(_ context.Context, turn engine.InternalWorkTurn) (casework.Result, error) {
		got = turn
		return casework.Result{Work: models.CustomerCase{ID: "work", TenantID: "tenant", Status: "open", WorkRef: "saved-work"}, Event: models.CustomerCaseEvent{ID: "saved-event", CaseID: "work", Kind: "opened"}}, nil
	}
	at := time.Date(2026, 12, 2, 9, 30, 0, 0, time.FixedZone("ICT", 7*60*60))
	file := models.WorkAttachmentSource{MessageID: "original-message", Type: "file", URL: "https://do55.dlfl.me/conversation/file.xlsx", Name: "Bảng giá.xlsx"}
	replyContext := engine.FormatZaloReplyContext(engine.ZaloReply{
		MessageID: "original-quote", ReplyMessageID: "turn", Text: "Kiểm tra part OF600 size M-XXL",
	})
	saved, saveErr := trackZaloOAInternalWork(context.Background(), models.Channel{ID: "channel", TenantID: "tenant"},
		"group", "customer", "turn", "Khách A", "8231461891e0", "[@20003] nhờ xử lý", "lịch sử"+replyContext, replyContext, "soạn hàng",
		[]engine.InternalWorkMention{{UserID: "20003", DisplayName: "Bbi - Châu"}}, []models.WorkAttachmentSource{file}, []string{"turn"}, at, zaloOAInternalWorkOptions{permissionFollowUp: true}, caselink.Evidence{})
	if saveErr != nil {
		t.Fatal(saveErr)
	}
	if got.TenantID != "tenant" || got.ChannelID != "channel" || got.ThreadType != "group" || got.ThreadID != "group" ||
		got.SenderID != "customer" || got.TurnID != "turn" || got.Source != "zalo_oa" || got.Ref != "8231461891e0" ||
		got.ReporterName != "Khách A" || got.Text != `[tag Zalo: "Bbi - Châu"] nhờ xử lý` || !got.Handover || !got.PermissionFollowUp || !got.At.Equal(at) ||
		got.History != "lịch sử" || got.ReplyContext != replyContext || len(got.MessageIDs) != 1 || got.MessageIDs[0] != "turn" ||
		len(got.Mentions) != 1 || got.Mentions[0].UserID != "20003" {
		t.Fatalf("tracked turn = %+v", got)
	}
	if len(got.Attachments) != 1 || got.Attachments[0] != file || saved.Work.ID != "work" || saved.Work.WorkRef != "saved-work" {
		t.Fatalf("original source file or saved work reference missing: %+v, %+v", got.Attachments, saved)
	}
}

func TestZaloOAWorkAttachmentsKeepNativeAndFileVideos(t *testing.T) {
	payload := zaloTurnTestPayload("user_send_group_video", "customer", "message-video", "", true)
	native := ZaloWebhookAttachment{Type: "video"}
	native.Payload.URL = "https://f4-zvc.zdn.vn/source/video-id"
	native.Payload.Thumbnail = "https://photo.zdn.vn/thumb.jpg"
	file := ZaloWebhookAttachment{Type: "file"}
	file.Payload.URL, file.Payload.Name, file.Payload.Type = "https://do55.dlfl.me/source/file-id", "khach-quay.mp4", "mp4"
	payload.Message.Attachments = []ZaloWebhookAttachment{native, file}

	got := zaloOAWorkAttachments(payload)
	if len(got) != 2 || got[0].MessageID != "message-video" || got[0].Type != "video" || got[0].URL != native.Payload.URL ||
		got[0].Name != "Video khách gửi" || got[1].Type != "video" || got[1].URL != file.Payload.URL || got[1].Name != "khach-quay.mp4" {
		t.Fatalf("video work attachments = %+v", got)
	}
}

func TestRecordZaloOADurableReplyWorkKeepsCollectedRepliesSeparate(t *testing.T) {
	previous := recordZaloOAReplyWork
	defer func() { recordZaloOAReplyWork = previous }()
	type call struct {
		turn         engine.InternalWorkTurn
		originalID   string
		originalTurn string
	}
	previousLookup := lookupZaloOAReplyWork
	t.Cleanup(func() { lookupZaloOAReplyWork = previousLookup })
	missingQuote := ""
	lookupZaloOAReplyWork = func(_ context.Context, input casework.ReplyInput) (models.CustomerCase, error) {
		if input.OriginalMessageID == missingQuote {
			return models.CustomerCase{}, nil
		}
		return models.CustomerCase{ID: input.OriginalMessageID}, nil
	}
	var calls []call
	recordZaloOAReplyWork = func(_ context.Context, turn engine.InternalWorkTurn, originalID, originalTurn string) (casework.ReplyResult, error) {
		calls = append(calls, call{turn: turn, originalID: originalID, originalTurn: originalTurn})
		return casework.ReplyResult{Matched: true}, nil
	}
	at := time.Now().Add(-5 * 24 * time.Hour).UTC().Truncate(time.Millisecond)
	payload := zaloTurnTestPayload("user_send_group_text", "customer", "turn-anchor", "Dạ\nxử lý tiếp giúp em", true)
	payload.CollectedTurn = true
	payload.CollectedMsgIDs = []string{"reply-a", "reply-b"}
	payload.CollectedReplyRefs = []zaloOAReplyReference{
		{OriginalMessageID: "original-a", ReplyMessageID: "reply-a", ReplyTimestamp: strconv.FormatInt(at.UnixMilli(), 10), ReplyText: "Dạ"},
		{OriginalMessageID: "original-b", ReplyMessageID: "reply-b", ReplyTimestamp: strconv.FormatInt(at.Add(time.Second).UnixMilli(), 10), ReplyText: "xử lý tiếp giúp em"},
	}
	payload.ResolvedReplies = []engine.ZaloReply{
		{MessageID: "original-a", ReplyMessageID: "reply-a", Text: "Việc A"},
		{MessageID: "original-b", ReplyMessageID: "reply-b", Text: "Việc B"},
	}

	matched, _, err := recordZaloOADurableReplyWork(t.Context(), models.Channel{ID: "channel", TenantID: "tenant"},
		"group", "Khách A", false, payload, nil, nil, nil)
	if err != nil || !matched || len(calls) != 2 {
		t.Fatalf("matched=%t calls=%d err=%v", matched, len(calls), err)
	}
	missingQuote = "original-b"
	before := len(calls)
	matchedAgain, partial, err := recordZaloOADurableReplyWork(t.Context(), models.Channel{ID: "channel", TenantID: "tenant"},
		"group", "Khách A", false, payload, nil, nil, nil)
	if err != nil || matchedAgain || len(partial) != 0 || len(calls) != before {
		t.Fatalf("mixed reply batch partially wrote: matched=%t outcomes=%+v calls=%d err=%v", matchedAgain, partial, len(calls), err)
	}
	missingQuote = ""
	for index, want := range []struct{ original, reply, text string }{
		{"original-a", "reply-a", "Dạ"}, {"original-b", "reply-b", "xử lý tiếp giúp em"},
	} {
		got := calls[index]
		if got.originalID != want.original || got.turn.Text != want.text || got.turn.ThreadID != "group" ||
			!slices.Equal(got.turn.MessageIDs, []string{want.reply}) || got.turn.TurnID == "" || got.originalTurn == "" ||
			!strings.Contains(got.turn.ReplyContext, want.original) {
			t.Fatalf("call %d = %+v", index, got)
		}
	}
	if calls[0].turn.TurnID == calls[1].turn.TurnID || calls[0].originalTurn == calls[1].originalTurn {
		t.Fatalf("distinct native messages shared identities: %+v", calls)
	}
	calls = nil
	payload.CollectedMsgIDs = append(payload.CollectedMsgIDs, "unquoted-request")
	matched, _, err = recordZaloOADurableReplyWork(t.Context(), models.Channel{ID: "channel", TenantID: "tenant"},
		"group", "Khách A", false, payload, nil, nil, nil)
	if err != nil || matched || len(calls) != 0 {
		t.Fatalf("legacy mixed batch was partially consumed: matched=%t calls=%d err=%v", matched, len(calls), err)
	}

	// Staff answering a work with a photo alone are not a customer sending one;
	// a customer's turn keeps the wording the work adds itself.
	photo := zaloTurnTestPayload("user_send_group_image", "staff", "reply-c", "", true)
	photo.Message.QuoteMsgID = "original-c"
	photo.ResolvedReplies = []engine.ZaloReply{{MessageID: "original-c", ReplyMessageID: "reply-c", Text: "Việc C"}}
	files := []models.WorkAttachmentSource{{MessageID: "reply-c", Type: "image", URL: "https://f21-zpc.zdn.vn/jpg/c.jpg"}}
	for _, tc := range []struct {
		staff bool
		want  string
	}{{true, "Nhân viên gửi ảnh hoặc tệp đính kèm."}, {false, ""}} {
		calls = nil
		if _, _, err := recordZaloOADurableReplyWork(t.Context(), models.Channel{ID: "channel", TenantID: "tenant"},
			"group", "Lan", tc.staff, photo, nil, files, nil); err != nil || len(calls) != 1 || calls[0].turn.Text != tc.want {
			t.Fatalf("photo reply, staff=%t: %+v, %v", tc.staff, calls, err)
		}
	}
}

func TestZaloOAWorkMessageIDsKeepsNativeCollectedIDs(t *testing.T) {
	payload := zaloTurnTestPayload("user_send_group_text", "customer", "turn-anchor", "xử lý", true)
	payload.CollectedTurn = true
	payload.CollectedMsgIDs = []string{"m1", "m2", "m1"}
	if got := zaloOAWorkMessageIDs(payload); !slices.Equal(got, []string{"m1", "m2"}) {
		t.Fatalf("message IDs = %v", got)
	}
	payload.CollectedTurn = false
	payload.Message.MsgID, payload.Message.AlternateID = "", "alternate"
	if got := zaloOAWorkMessageIDs(payload); !slices.Equal(got, []string{"alternate"}) {
		t.Fatalf("alternate message ID = %v", got)
	}
}

func TestZaloOAHandoverScopeSeparatesDirectCustomers(t *testing.T) {
	channel := models.Channel{ID: "oa-channel", TenantID: "tenant"}
	first := zaloOAHandoverScope(channel, "", "customer-a", "turn-a", "unanswered")
	second := zaloOAHandoverScope(channel, "", "customer-b", "turn-b", "unanswered")
	if first.ThreadType != "user" || first.ThreadID != "customer-a" || first.Route != "unanswered" {
		t.Fatalf("first direct scope = %+v", first)
	}
	if first.ThreadID == second.ThreadID {
		t.Fatalf("direct customers shared thread %q", first.ThreadID)
	}
}

func TestZaloOALiveWorkEligibilityProtectsGroupAndStaffTraffic(t *testing.T) {
	tests := []struct {
		name                                       string
		signed, customer, staff, groupMember, want bool
		groupID                                    string
	}{
		{"verified direct customer", true, true, false, false, true, ""},
		{"verified customer in own group", true, true, false, true, true, "ls22-group"},
		{"customer in another group", true, true, false, false, false, "other-group"},
		{"staff message", true, true, true, true, false, "ls22-group"},
		{"unsigned customer", false, true, false, true, false, "ls22-group"},
		{"unknown sender", true, false, false, true, false, "ls22-group"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := zaloOALiveWorkEligible(tt.signed, tt.customer, tt.staff, tt.groupID, tt.groupMember); got != tt.want {
				t.Fatalf("eligible = %t, want %t", got, tt.want)
			}
		})
	}
}

func TestZaloOAStaffHandoverEligibilityRequiresAddressedTrustedGroup(t *testing.T) {
	tests := []struct {
		name                           string
		signed, staff, addressed, want bool
		groupID                        string
	}{
		{"addressed staff in linked group", true, true, true, true, "customer-group"},
		{"unrelated staff chatter", true, true, false, false, "customer-group"},
		{"unsigned staff event", false, true, true, false, "customer-group"},
		{"customer event", true, false, true, false, "customer-group"},
		{"direct staff chat", true, true, true, false, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := zaloOAStaffHandoverEligible(tt.signed, tt.staff, tt.groupID, tt.addressed); got != tt.want {
				t.Fatalf("eligible = %t, want %t", got, tt.want)
			}
		})
	}
}
