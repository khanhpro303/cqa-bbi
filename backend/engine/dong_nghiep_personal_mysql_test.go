package engine

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

func TestMySQLDongNghiepSourceBotAndSeparateReminder(t *testing.T) {
	tenant := connectAIUsageMySQL(t)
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
	for _, staff := range []struct{ user, name, personalUID, oaUID, role string }{
		{manager, "Quản lý", "1100002", "2100002", "owner"},
		{chau, "Châu", "1100003", "2100003", "member"},
	} {
		insert(&models.User{ID: staff.user, Name: staff.name, Email: staff.user + "@example.test"})
		insert(&models.UserTenant{TenantID: tenant, UserID: staff.user, Role: staff.role, Permissions: "{}"})
		whitelistID := pkg.NewUUID()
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
		for _, model := range []any{&models.InternalWorkManagerReport{}, &models.CustomerCaseEvent{}, &models.InternalWorkReminderDelivery{},
			&models.InternalWorkReminderSchedule{}, &models.InternalWorkAttachment{}, &models.ManagedInternalWork{}, &models.InternalWorkBatch{},
			&models.CustomerCase{}, &models.PersonalZaloIdentityLink{}, &models.ZaloWhitelist{}, &models.Channel{}, &models.UserTenant{}} {
			db.DB.Where("tenant_id = ?", tenant).Delete(model)
		}
		db.DB.Where("id IN ?", []string{manager, chau}).Delete(&models.User{})
		db.DB.Where("id = ?", tenant).Delete(&models.Tenant{})
	})
	fakeOA := &fakeDongNghiepReminderSender{}
	dongNghiepReminderSenderFor = func(ch models.Channel) (dongNghiepReminderSender, error) {
		if ch.ID != oa.ID {
			t.Fatalf("unexpected OA %s", ch.ID)
		}
		return fakeOA, nil
	}
	sendDongNghiepPersonal = func(_ context.Context, _ *config.Config, ch models.Channel, msg channels.PersonalZaloInternalWorkMessage) (string, error) {
		if ch.ID != personal.ID || msg.DeliveryID == "" || (msg.Text == "") == (len(msg.Data) == 0) {
			t.Fatalf("unexpected personal delivery %+v on %s", msg, ch.ID)
		}
		sends = append(sends, send{ch.ID, msg.RecipientID, msg.Filename})
		return "123456789", nil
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
			fakeOA.recipients, sends = nil, nil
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
		})
	}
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
