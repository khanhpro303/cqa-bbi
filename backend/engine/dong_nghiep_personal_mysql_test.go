package engine

import (
	"context"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/vietbui/chat-quality-agent/agentswitch"
	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// replyableOA is an OA sender that reports each message Zalo took: a text goes
// out in two.
type replyableOA struct {
	fakeDongNghiepReminderSender
	observer func(context.Context, channels.SentMessage)
	private  *[]string // the IDs of what each person got
}

func (oa *replyableOA) SetSentObserver(fn func(context.Context, channels.SentMessage)) {
	oa.observer = fn
}

func (oa *replyableOA) SendTextMessage(ctx context.Context, recipient, message string) error {
	for range 2 {
		id := pkg.NewUUID()
		*oa.private = append(*oa.private, recipient+" "+id)
		if oa.observer != nil {
			oa.observer(ctx, channels.SentMessage{UserID: recipient, MessageID: id})
		}
	}
	return oa.fakeDongNghiepReminderSender.SendTextMessage(ctx, recipient, message)
}

func (oa *replyableOA) SendInternalWorkMedia(_ context.Context, recipient string, group bool, _ string, _ []byte, _ func(context.Context) error) (string, error) {
	id := pkg.NewUUID()
	if !group {
		*oa.private = append(*oa.private, recipient+" "+id)
	}
	return id, nil
}

func TestMySQLDongNghiepSourceBotAndSeparateReminder(t *testing.T) {
	tenant := connectAIUsageMySQL(t)
	if err := db.DB.AutoMigrate(&models.InternalWorkAlertMessage{}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	at := time.Now().UTC().Truncate(time.Second)
	due, remind := at.Add(time.Hour), at.Add(20*time.Minute)
	manager, chau := pkg.NewUUID(), pkg.NewUUID()
	personal := models.Channel{
		ID: pkg.NewUUID(), TenantID: tenant, Name: "Bot cá nhân", ChannelType: "personal_zalo_import",
		ExternalID: "1100001", CredentialsEncrypted: []byte("test"), IsActive: true, PersonalZaloAutoReplyEnabled: true, Metadata: `{"chatbot_mode":"chatbot"}`,
	}
	oa := models.Channel{
		ID: pkg.NewUUID(), TenantID: tenant, Name: "OA BBI", ChannelType: "zalo_oa",
		ExternalID: "2100001", CredentialsEncrypted: []byte("test"), IsActive: true, AutoReplyEnabled: true, Metadata: "{}",
	}
	insert := func(row any) {
		t.Helper()
		if err := db.DB.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	insert(&models.Tenant{ID: tenant, Name: "Routing test", Slug: "routing-" + tenant, Settings: "{}"})
	insert(&personal)
	insert(&oa)
	listen := func(on bool) {
		t.Helper()
		if err := agentswitch.Set(db.DB, tenant, on); err != nil {
			t.Fatal(err)
		}
	}
	listen(true)
	linked := map[string]string{}
	for _, staff := range []struct{ user, name, personalUID, oaUID, role string }{
		{manager, "Quản lý", "1100002", "2100002", "owner"},
		{chau, "Châu", "1100003", "2100003", "member"},
	} {
		insert(&models.User{ID: staff.user, Name: staff.name, Email: staff.user + "@example.test"})
		insert(&models.UserTenant{TenantID: tenant, UserID: staff.user, Role: staff.role, Permissions: "{}"})
		whitelistID := pkg.NewUUID()
		linked[staff.user] = whitelistID
		insert(&models.ZaloWhitelist{ID: whitelistID, TenantID: tenant, ChannelID: oa.ID, UserID: staff.user,
			Name: staff.name, ZaloUserID: staff.oaUID, Status: "active"})
		uid := staff.personalUID
		insert(&models.PersonalZaloIdentityLink{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: personal.ID,
			AccountExternalID: personal.ExternalID, Kind: "staff", TargetID: whitelistID, SenderID: &uid, VerifiedAt: &at, ExpiresAt: due})
		insert(&models.PersonalZaloThreadApproval{ChannelID: personal.ID, AccountExternalID: personal.ExternalID,
			ThreadType: "user", ThreadID: staff.personalUID, Status: "approved", Present: true, FirstSeenAt: at})
	}

	type send struct{ via, recipient, filename string }
	var sends []send
	oaSender, personalSender, mediaLoader := dongNghiepReminderSenderFor, sendDongNghiepPersonal, loadDongNghiepMedia
	t.Cleanup(func() {
		dongNghiepReminderSenderFor, sendDongNghiepPersonal, loadDongNghiepMedia = oaSender, personalSender, mediaLoader
		for _, model := range []any{&models.InternalWorkAlertMessage{}, &models.InternalWorkManagerReport{}, &models.CustomerCaseEvent{}, &models.InternalWorkReminderDelivery{},
			&models.InternalWorkReminderSchedule{}, &models.InternalWorkAttachment{}, &models.ManagedInternalWork{}, &models.InternalWorkBatch{},
			&models.CustomerCase{}, &models.PersonalZaloIdentityLink{}, &models.ZaloWhitelist{}, &models.Channel{}, &models.UserTenant{}, &models.AppSetting{}} {
			db.DB.Where("tenant_id = ?", tenant).Delete(model)
		}
		db.DB.Where("id IN ?", []string{manager, chau}).Delete(&models.User{})
		db.DB.Where("id = ?", tenant).Delete(&models.Tenant{})
	})
	var private []string // "<recipient> <message ID>" of every message sent in private
	fakeOA := &replyableOA{private: &private}
	dongNghiepReminderSenderFor = func(ch models.Channel) (dongNghiepReminderSender, error) {
		if ch.ID != oa.ID {
			t.Fatalf("unexpected OA %s", ch.ID)
		}
		fakeOA.observer = nil
		return fakeOA, nil
	}
	sendDongNghiepPersonal = func(_ context.Context, _ *config.Config, ch models.Channel, msg channels.PersonalZaloInternalWorkMessage) (string, error) {
		if ch.ID != personal.ID || msg.DeliveryID == "" || (msg.Text == "") == (len(msg.Data) == 0) {
			t.Fatalf("unexpected personal delivery %+v on %s", msg, ch.ID)
		}
		sends = append(sends, send{ch.ID, msg.RecipientID, msg.Filename})
		id := pkg.NewUUID()
		private = append(private, msg.RecipientID+" "+id)
		return id, nil
	}
	loadDongNghiepMedia = func(context.Context, models.InternalWorkAttachment) ([]byte, error) {
		return []byte("\x89PNG\r\n\x1a\n"), nil
	}
	scheduler := &Scheduler{}
	for _, tc := range []struct {
		name            string
		source          models.Channel
		managerThread   string
		reminderChannel string
		wantPersonal    []send
		wantOA          []string
	}{
		{"personal default", personal, "1100002", "",
			[]send{{personal.ID, "1100003", ""}, {personal.ID, "1100003", "notice.png"}, {personal.ID, "1100003", ""}, {personal.ID, "1100002", ""}}, nil},
		{"personal with OA reminder", personal, "1100002", oa.ID,
			[]send{{personal.ID, "1100003", ""}, {personal.ID, "1100003", "notice.png"}, {personal.ID, "1100002", ""}}, []string{"2100003"}},
		{"OA default", oa, "2100002", "", nil, []string{"2100003", "2100003", "2100002"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fakeOA.recipients, fakeOA.messages, sends, private = nil, nil, nil, nil
			batch, err := casework.CreateManagedBatch(ctx, casework.ManagedCreateInput{
				TenantID: tenant, CreatorUserID: manager, IdempotencyKey: tc.name,
				SourceChannelID: tc.source.ID, SourceThreadType: "user", SourceThreadID: tc.managerThread,
				AssigneeUserIDs: []string{chau}, Title: "Thông báo S056", At: at, DueAt: &due, RemindAt: &remind,
				ReminderChannelID: tc.reminderChannel,
				Attachments:       []models.WorkAttachmentSource{{Type: "image", MessageID: "1", Name: "notice.png", URL: "https://file.zalo.me/notice.png"}},
			})
			if err != nil {
				t.Fatal(err)
			}
			work := batch.Work[0]
			findSchedule := func(kind string) string {
				t.Helper()
				var row models.InternalWorkReminderSchedule
				if err := db.DB.Where("case_id = ? AND kind = ?", work.ID, kind).Take(&row).Error; err != nil {
					t.Fatal(err)
				}
				return row.ID
			}
			scheduler.dispatchDongNghiepReminder(ctx, findSchedule("assigned"), at)
			scheduler.dispatchDongNghiepReminder(ctx, findSchedule("reminder"), remind)
			if _, err := casework.UpdateManagedProgress(ctx, casework.ManagedProgressInput{
				TenantID: tenant, UserID: chau, CaseID: work.ID, Version: work.Version, Status: "resolved", At: remind,
			}); err != nil {
				t.Fatal(err)
			}
			scheduler.dispatchDongNghiepManagerReports(ctx, remind.Add(time.Minute))
			scheduler.dispatchDongNghiepManagerReports(ctx, remind.Add(2*time.Minute))
			if !slices.Equal(sends, tc.wantPersonal) || !slices.Equal(fakeOA.recipients, tc.wantOA) {
				t.Fatalf("personal deliveries: %+v, OA recipients: %v", sends, fakeOA.recipients)
			}
			// Whatever Châu got about the work, text or file, can be quoted to
			// answer it. The report to the manager is no message of theirs to it.
			for _, message := range private {
				recipient, id, _ := strings.Cut(message, " ")
				ch, want := personal.ID, ""
				if strings.HasPrefix(recipient, "21") {
					ch = oa.ID
				}
				if recipient == "1100003" || recipient == "2100003" {
					want = work.ID
				}
				if got, err := casework.AlertedWork(ctx, casework.AlertReply{TenantID: tenant, ChannelID: ch, SenderID: recipient, QuotedID: id}); err != nil || got != want {
					t.Errorf("message %s is about work %q, want %q (%v)", message, got, want, err)
				}
			}
			for _, text := range fakeOA.messages[:min(len(fakeOA.messages), 1)] {
				if !strings.Contains(text, "trích dẫn") || strings.Contains(text, "nhắn riêng chatbot") || strings.Contains(text, "Nhắn riêng chatbot") {
					t.Errorf("the message does not say how to answer it:\n%s", text)
				}
			}
			// With the agents switched off, no one reads such an answer.
			listen(false)
			defer listen(true)
			if (dongNghiepDestination{channel: tc.source}).takesReplies(ctx) {
				t.Error("the message asks for a reply that no agent reads")
			}
		})
	}
	t.Run("web assignment and personal group mention", func(t *testing.T) {
		sends = nil
		input := casework.ManagedCreateInput{TenantID: tenant, CreatorUserID: manager, IdempotencyKey: "personal-web", Title: "Kiểm tra kho", At: at, AssignmentChannelID: personal.ID, AssigneeUserIDs: []string{chau}}
		dispatch := func() {
			batch, err := casework.CreateManagedBatch(ctx, input)
			if err != nil {
				t.Fatal(err)
			}
			var schedule models.InternalWorkReminderSchedule
			if err := db.DB.Where("case_id=? AND kind=?", batch.Work[0].ID, "assigned").Take(&schedule).Error; err != nil {
				t.Fatal(err)
			}
			scheduler.dispatchDongNghiepReminder(ctx, schedule.ID, at)
		}
		dispatch()
		if len(sends) != 1 || sends[0].recipient != "1100003" {
			t.Fatalf("web delivery: %+v", sends)
		}
		group := models.CRMGroup{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: personal.ID, ZaloGroupID: "22001", Name: "Kho"}
		insert(&group)
		// The group's employee is the OA whitelist record linked to this account.
		membership := models.CRMGroupEmployee{GroupID: group.ID, ZaloWhitelistID: linked[chau]}
		insert(&membership)
		insert(&models.PersonalZaloThreadApproval{ChannelID: personal.ID, AccountExternalID: personal.ExternalID, ThreadType: "group", ThreadID: group.ZaloGroupID, Status: "approved", Present: true, FirstSeenAt: at})
		t.Cleanup(func() {
			db.DB.Where("group_id=?", group.ID).Delete(&models.CRMGroupEmployee{})
			db.DB.Where("tenant_id=?", tenant).Unscoped().Delete(&models.CRMGroup{})
		})
		if err := db.DB.Model(&personal).Update("metadata", `{"personal_zalo_alert_confirmed_groups":["22001"]}`).Error; err != nil {
			t.Fatal(err)
		}
		input.AssignmentChannelID, input.DeliveryGroupID, input.IdempotencyKey = "", group.ID, "personal-team"
		input.Attachments = []models.WorkAttachmentSource{{Type: "image", MessageID: "1", Name: "notice.png", URL: "https://file.zalo.me/notice.png"}}
		// The workspace's other bot shares the group: the gateway is told which
		// account that is, on the text and on the media.
		sibling := models.Channel{ID: pkg.NewUUID(), TenantID: tenant, ChannelType: "personal_zalo_import", Name: "Bot B", ExternalID: "1100077", IsActive: true, Metadata: `{"chatbot_mode":"chatbot"}`, CredentialsEncrypted: []byte("test")}
		insert(&sibling)
		var parts int
		sendDongNghiepPersonal = func(_ context.Context, _ *config.Config, ch models.Channel, msg channels.PersonalZaloInternalWorkMessage) (string, error) {
			if ch.ID != personal.ID || msg.RecipientID != group.ZaloGroupID || msg.MentionID != "1100003" || !slices.Equal(msg.MemberIDs, []string{"1100003"}) ||
				!maps.Equal(msg.BotChannels, map[string]string{sibling.ID: sibling.ExternalID}) {
				t.Fatalf("work group lost binding: %+v", msg)
			}
			if parts++; msg.Text != "" && (strings.Contains(msg.Text, "trích dẫn") || !strings.Contains(msg.Text, "nhắn riêng chatbot")) {
				t.Errorf("a group cannot answer by quoting:\n%s", msg.Text)
			}
			return "123456789", nil
		}
		groups, err := casework.ListManagedWorkDeliveryGroups(ctx, tenant, manager)
		if err != nil || len(groups) != 1 || groups[0].ID != group.ID {
			t.Fatalf("group with linked staff is not offered: %+v, %v", groups, err)
		}
		dispatch()
		if parts != 2 {
			t.Fatalf("expected group text and media, got %d", parts)
		}

		// Their second Zalo account, on the channel itself but not in the group,
		// does not take the assignment over.
		second := models.ZaloWhitelist{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: personal.ID, UserID: chau, ZaloUserID: "1100009", Name: "Châu 2", Status: "active"}
		insert(&second)
		input.IdempotencyKey = "personal-team-second-account"
		dispatch()
		if parts != 4 {
			t.Fatalf("expected group text and media beside a second account, got %d", parts)
		}
		if err := db.DB.Delete(&second).Error; err != nil {
			t.Fatal(err)
		}

		// The same employee also recorded on the personal channel itself.
		own := models.ZaloWhitelist{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: personal.ID, UserID: chau, ZaloUserID: "1100003", Name: "Châu", Status: "active"}
		insert(&own)
		if err := db.DB.Delete(&membership).Error; err != nil {
			t.Fatal(err)
		}
		insert(&models.CRMGroupEmployee{GroupID: group.ID, ZaloWhitelistID: own.ID})
		input.IdempotencyKey = "personal-team-own-record"
		dispatch()
		if parts != 6 {
			t.Fatalf("expected group text and media for the channel's own record, got %d", parts)
		}
		var linked []models.InternalWorkAlertMessage
		if err := db.DB.Where("tenant_id = ? AND message_id = ?", tenant, "123456789").Find(&linked).Error; err != nil || len(linked) != 1 || linked[0].RecipientID != group.ZaloGroupID {
			t.Fatalf("a message in a group belongs to the group, not to one person's chat: %+v, %v", linked, err)
		}

		// Where the group takes updates, the text asks for a reply right there.
		asksForReply := func(name string, want bool) {
			t.Helper()
			var text, messageID string
			sendDongNghiepPersonal = func(_ context.Context, _ *config.Config, _ models.Channel, msg channels.PersonalZaloInternalWorkMessage) (string, error) {
				id := pkg.NewUUID()
				if msg.Text != "" {
					text, messageID = msg.Text, id
				}
				return id, nil
			}
			input.IdempotencyKey, input.Title = "personal-team-"+name, "Kiểm tra kho "+name
			dispatch()
			if strings.Contains(text, "trả lời (trích dẫn) ngay tin này") != want || strings.Contains(text, "nhắn riêng chatbot") == want {
				t.Errorf("%s:\n%s", name, text)
			}
			var work models.CustomerCase
			err := db.DB.Joins("JOIN internal_work_alert_messages told ON told.case_id = customer_cases.id").
				Where("customer_cases.tenant_id = ? AND told.message_id = ? AND told.recipient_id = ?", tenant, messageID, group.ZaloGroupID).Take(&work).Error
			if err != nil || work.Title != input.Title {
				t.Errorf("%s: the message is linked to %q: %v", name, work.Title, err)
			}
		}
		serve := func(metadata string, columns map[string]any) {
			t.Helper()
			if err := db.DB.Model(&models.Channel{}).Where("id = ?", personal.ID).Update("metadata", metadata).Error; err != nil {
				t.Fatal(err)
			}
			if err := db.DB.Model(&models.CRMGroup{}).Where("id = ?", group.ID).Updates(columns).Error; err != nil {
				t.Fatal(err)
			}
		}
		const answering = `{"personal_zalo_alert_confirmed_groups":["22001"],"personal_zalo_group_reply_enabled":true}`
		serve(answering, map[string]any{"bot_internal": true, "bot_work_updates": true})
		asksForReply("on", true)
		serve(answering, map[string]any{"bot_work_updates": false})
		asksForReply("off", false)
		serve(`{"personal_zalo_alert_confirmed_groups":["22001"]}`, map[string]any{"bot_work_updates": true})
		asksForReply("bot silent in groups", false)
	})
}

func TestDongNghiepPersonalTextKeepsLongWorkAccessible(t *testing.T) {
	short := "Nhắc Châu đăng ảnh S056"
	if got := boundedDongNghiepPersonalText(short, "tenant", "work"); got != short {
		t.Errorf("short text changed: %q", got)
	}
	long := short + "\n" + strings.Repeat("📌", 2100)
	got := boundedDongNghiepPersonalText(long, "tenant", "work")
	if len(utf16.Encode([]rune(got))) > 2000 || !strings.HasPrefix(got, short) ||
		!strings.Contains(got, "/tenant/chat-memory?case=work&tab=internal-work") {
		t.Errorf("bounded text lost the title, exceeded the limit, or lost the card link: %q", got)
	}
}
