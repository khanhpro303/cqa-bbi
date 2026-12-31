package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/caselink"
	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func TestInternalWorkDecisionKeepsTheModelsStaffChoice(t *testing.T) {
	staff := []InternalWorkMention{{UserID: "20003", DisplayName: "Bbi Mia Huệ"}, {UserID: "20004", DisplayName: "Hue Vi"}}
	for _, tc := range []struct {
		name     string
		assignee int
		mentions []InternalWorkMention
		want     int
	}{
		{"second staff without an exact quote", 2, staff, 2},
		{"first staff", 1, staff, 1},
		{"no choice", 0, staff, 0},
		{"index past the list", 3, staff, 0},
		{"no verified staff", 1, nil, 0},
		{"two staff share a name", 1, []InternalWorkMention{{UserID: "20003", DisplayName: "Vi"}, {UserID: "20004", DisplayName: "Vi"}}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := fmt.Sprintf(`{"action":"create","assignee":%d,"assignment_evidence":"thanh toán giúp","title":"Thanh toán đơn",`+
				`"detail":"Thanh toán đơn và xác nhận cashback","evidence":"tt đơn này"}`, tc.assignee)
			decision, err := parseInternalWorkDecision(raw, InternalWorkTurn{Text: "@Bbi Mia Huệ ơi tt đơn này hộ c nhé, với xác nhận đơn cashback nhé @Hue Vi"}, nil, tc.mentions)
			if err != nil || decision.Assignee != tc.want {
				t.Fatalf("decision = %+v, error = %v, wanted %d", decision, err, tc.want)
			}
		})
	}
}

func TestInternalWorkAssigneeCandidatesPutTheChoiceFirst(t *testing.T) {
	staff := []InternalWorkMention{{UserID: "1", DisplayName: "A"}, {UserID: "2", DisplayName: "B"}, {UserID: "3", DisplayName: "C"}}
	ids := func(chosen int) string {
		var out []string
		for _, candidate := range internalWorkAssigneeCandidates(staff, chosen) {
			out = append(out, candidate.ZaloID)
		}
		return strings.Join(out, ",")
	}
	for chosen, want := range map[int]string{0: "1,2,3", 2: "2,1,3", 3: "3,1,2", 4: "1,2,3"} {
		if got := ids(chosen); got != want {
			t.Fatalf("chosen %d: candidates %s, want %s", chosen, got, want)
		}
	}
}

// Zalo can send Vietnamese with combining marks while the model answers in
// precomposed form; both must still match.
func TestInternalWorkDecisionMatchesDecomposedVietnamese(t *testing.T) {
	name, _ := strconv.Unquote(`"Bbi Mia Hue\u0302\u0323"`)
	rest, _ := strconv.Unquote(`" o\u031bi thanh toa\u0301n đơn"`)
	text := "@" + name + rest
	turn := composedInternalWorkTurn(InternalWorkTurn{Text: text, Mentions: []InternalWorkMention{{UserID: "20003", DisplayName: name}}})
	if len(usableInternalWorkMentions(InternalWorkTurn{Text: turn.Text, Mentions: turn.Mentions})) != 1 {
		t.Fatalf("composed mention not found in %q: %+v", turn.Text, turn.Mentions)
	}
	decision, err := parseInternalWorkDecision(`{"action":"create","title":"Thanh toán đơn","detail":"Thanh toán đơn hàng","evidence":"Huệ ơi thanh toán đơn"}`, InternalWorkTurn{Text: text}, nil, nil)
	if err != nil || decision.Action != "create" {
		t.Fatalf("decision = %+v, error = %v", decision, err)
	}
}

func TestInternalWorkUpdatesRequireEvidenceFromBothTurns(t *testing.T) {
	open := []models.CustomerCase{{Title: "Nhờ kho soạn hàng", Detail: "Hai áo XL và XXL gửi về CL."}}
	raw := `{"action":"update","existing":1,"assignee":1,"title":"Soạn hàng","detail":"Đổi một áo sang L","evidence":"đổi áo XL sang L"}`
	decision, err := parseInternalWorkDecision(raw, InternalWorkTurn{Text: "Nhờ đổi áo XL sang L nhé"}, open, nil)
	if err != nil || decision.Existing != 1 || decision.Assignee != 0 {
		t.Fatalf("update = %+v, error = %v", decision, err)
	}
	if _, err := parseInternalWorkDecision(raw, InternalWorkTurn{Text: "Nhờ đổi áo XL sang L nhé"}, nil, nil); err == nil {
		t.Fatal("an update without an open case was accepted")
	}
	ignored, err := parseInternalWorkDecision(`{"action":"ignore","assignee":1}`, InternalWorkTurn{Text: "Hàng của @Bbi - Châu ở đâu?"}, open, nil)
	if err != nil || ignored.Action != "ignore" || ignored.Assignee != 0 {
		t.Fatalf("ignored = %+v, error = %v", ignored, err)
	}
}

func TestInternalWorkMentionsRequireAVisibleNameAndUniqueIdentity(t *testing.T) {
	turn := InternalWorkTurn{
		SenderID: "10001", ThreadID: "10002", Text: "@Bbi   - Châu nhờ kho soạn đồ",
		Mentions: []InternalWorkMention{
			{UserID: "20003", DisplayName: "Bbi - Châu"},
			{UserID: "20003", DisplayName: "Bbi - Châu"},
			{UserID: "10001", DisplayName: "Bbi - Châu"},
			{UserID: "10002", DisplayName: "Bbi - Châu"},
			{UserID: "30003", DisplayName: "Người khác"},
		},
	}
	mentions := usableInternalWorkMentions(turn)
	if len(mentions) != 1 || mentions[0].UserID != "20003" {
		t.Fatalf("mentions = %+v", mentions)
	}
}

func TestTrackInternalWorkUsesLinkedCQAUserMySQL(t *testing.T) {
	dsn := os.Getenv("CQA_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("CQA_TEST_MYSQL_DSN not set")
	}
	if db.DB == nil {
		if err := db.Connect(dsn, false); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.DB.AutoMigrate(&models.Channel{}, &models.Tenant{}, &models.User{}, &models.UserTenant{},
		&models.CustomerCase{}, &models.CustomerCaseEvent{}, &models.ZaloWhitelist{}, &models.PersonalZaloIdentityLink{}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	tenantID, userID := pkg.NewUUID(), pkg.NewUUID()
	oaID := pkg.NewUUID()
	oaStaffID, inactiveStaffID, unverifiedStaffID := pkg.NewUUID(), pkg.NewUUID(), pkg.NewUUID()
	for _, row := range []any{
		&models.Tenant{ID: tenantID, Name: tenantID, Slug: tenantID, Settings: "{}"},
		&models.User{ID: userID, Email: userID + "@example.test", Name: "Châu"},
		&models.UserTenant{UserID: userID, TenantID: tenantID, Role: "member"},
		&models.Channel{ID: oaID, TenantID: tenantID, Name: "OA whitelist", ChannelType: "zalo_oa", Metadata: "{}", CredentialsEncrypted: []byte("test")},
		&models.ZaloWhitelist{ID: oaStaffID, TenantID: tenantID, ChannelID: oaID, ZaloUserID: "20008", Name: "Châu", Status: "active"},
		&models.ZaloWhitelist{ID: inactiveStaffID, TenantID: tenantID, ChannelID: oaID, ZaloUserID: "20009", Name: "Châu", Status: "pending"},
		&models.ZaloWhitelist{ID: unverifiedStaffID, TenantID: tenantID, ChannelID: oaID, ZaloUserID: "20015", Name: "Châu", Status: "active"},
	} {
		if err := db.DB.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		for _, row := range []any{&models.CustomerCaseEvent{}, &models.CustomerCase{}, &models.PersonalZaloIdentityLink{}, &models.ZaloWhitelist{}, &models.Channel{}, &models.UserTenant{}} {
			db.DB.Where("tenant_id = ?", tenantID).Delete(row)
		}
		db.DB.Where("id = ?", userID).Delete(&models.User{})
		db.DB.Where("id = ?", tenantID).Delete(&models.Tenant{})
	})
	previous := classifyInternalWork
	t.Cleanup(func() { classifyInternalWork = previous })
	classifyInternalWork = func(_ context.Context, turn InternalWorkTurn, candidates []models.CustomerCase, mentions []InternalWorkMention) (internalWorkDecision, error) {
		return parseInternalWorkDecision(`{"action":"create","assignee":1,"assignment_evidence":"@Bbi - Châu nhờ kho soạn","title":"Soạn đồ","detail":"Soạn 1 áo XL","evidence":"nhờ kho soạn"}`, turn, candidates, mentions)
	}

	for _, source := range []string{"internbot", "personal_zalo", "zalo_oa"} {
		t.Run(source, func(t *testing.T) {
			channelID := pkg.NewUUID()
			channelType := "personal_zalo_import"
			metadata := fmt.Sprintf(`{"account_owners":[{"account_external_id":"20003","user_id":%q}],"internal_work_assignees":[{"zalo_user_id":"20011","user_id":%q}]}`, userID, userID)
			if source == "zalo_oa" {
				channelType = "zalo_oa"
				metadata = fmt.Sprintf(`{"internal_work_assignees":[{"zalo_user_id":"20003","user_id":%q}]}`, userID)
			}
			if err := db.DB.Create(&models.Channel{ID: channelID, TenantID: tenantID, Name: source, ExternalID: "10003",
				ChannelType: channelType, Metadata: metadata, CredentialsEncrypted: []byte("test")}).Error; err != nil {
				t.Fatal(err)
			}
			if source == "zalo_oa" {
				// The admin mapping only names the CQA user of whitelisted staff.
				if err := db.DB.Create(&models.ZaloWhitelist{ID: pkg.NewUUID(), TenantID: tenantID, ChannelID: channelID,
					ZaloUserID: "20003", Name: "Bbi - Châu", Status: "active"}).Error; err != nil {
					t.Fatal(err)
				}
			}
			// One tenant holds one channel per account (uq_channel_tenant_type_ext),
			// so the next source's channel for account 10003 needs this one gone.
			t.Cleanup(func() {
				for _, row := range []any{&models.PersonalZaloIdentityLink{}, &models.ZaloWhitelist{}} {
					db.DB.Where("channel_id = ?", channelID).Delete(row)
				}
				if err := db.DB.Where("id = ?", channelID).Delete(&models.Channel{}).Error; err != nil {
					t.Errorf("remove %s channel: %v", source, err)
				}
			})
			turn := InternalWorkTurn{
				TenantID: tenantID, ChannelID: channelID, ThreadType: "group", ThreadID: "10002",
				SenderID: "10001", TurnID: "first", Source: source, Ref: "test-ref",
				Text: "@Bbi - Châu nhờ kho soạn", Mentions: []InternalWorkMention{{UserID: "20003", DisplayName: "Bbi - Châu"}},
			}
			assigned, err := TrackInternalWork(ctx, turn)
			if err != nil || assigned.AssigneeID != userID || assigned.AssigneeName != "Châu" || assigned.WorkSource != source {
				t.Fatalf("assigned = %+v, error = %v", assigned, err)
			}
			turn.Ref, turn.TurnID, turn.Mentions, turn.EvaluateNew = "", "second", nil, true
			manual, err := TrackInternalWork(ctx, turn)
			if err != nil || manual.ID == "" || manual.ID == assigned.ID || manual.WorkRef == "" || manual.AssigneeID != "" {
				t.Fatalf("manual = %+v, error = %v", manual, err)
			}
			if source == "zalo_oa" {
				turn.TurnID = "oa-native-only"
				turn.Mentions = []InternalWorkMention{{UserID: "20004", DisplayName: "Bbi - Châu"}}
				// A tag of someone the OA does not whitelist is not staff evidence.
				nativeOnly, err := TrackInternalWork(ctx, turn)
				if err != nil || nativeOnly.ID == "" || nativeOnly.AssigneeID != "" ||
					nativeOnly.AssigneeZaloID != "" || nativeOnly.AssigneeName != "" {
					t.Fatalf("native-only = %+v, error = %v", nativeOnly, err)
				}
				return
			}

			now := time.Now()
			linkedSender, inactiveSender, wrongAccountSender := "20005", "20006", "20007"
			unverifiedSender, customerSender := "20012", "20013"
			for _, row := range []any{
				&models.ZaloWhitelist{ID: pkg.NewUUID(), TenantID: tenantID, ChannelID: channelID, ZaloUserID: "20004", Name: "Châu", Status: "active"},
				&models.ZaloWhitelist{ID: pkg.NewUUID(), TenantID: tenantID, ChannelID: channelID, ZaloUserID: "20014", Name: "Châu", Status: "pending"},
				&models.PersonalZaloIdentityLink{ID: pkg.NewUUID(), TenantID: tenantID, ChannelID: channelID, AccountExternalID: "10003",
					Kind: "staff", TargetID: oaStaffID, SenderID: &linkedSender, VerifiedAt: &now, ExpiresAt: now},
				&models.PersonalZaloIdentityLink{ID: pkg.NewUUID(), TenantID: tenantID, ChannelID: channelID, AccountExternalID: "10003",
					Kind: "staff", TargetID: inactiveStaffID, SenderID: &inactiveSender, VerifiedAt: &now, ExpiresAt: now},
				&models.PersonalZaloIdentityLink{ID: pkg.NewUUID(), TenantID: tenantID, ChannelID: channelID, AccountExternalID: "10004",
					Kind: "staff", TargetID: oaStaffID, SenderID: &wrongAccountSender, VerifiedAt: &now, ExpiresAt: now},
				&models.PersonalZaloIdentityLink{ID: pkg.NewUUID(), TenantID: tenantID, ChannelID: channelID, AccountExternalID: "10003",
					Kind: "staff", TargetID: unverifiedStaffID, SenderID: &unverifiedSender, ExpiresAt: now},
				&models.PersonalZaloIdentityLink{ID: pkg.NewUUID(), TenantID: tenantID, ChannelID: channelID, AccountExternalID: "10003",
					Kind: "customer", TargetID: oaStaffID, SenderID: &customerSender, VerifiedAt: &now, ExpiresAt: now},
			} {
				if err := db.DB.Create(row).Error; err != nil {
					t.Fatal(err)
				}
			}
			for _, tc := range []struct {
				name, taggedID, wantZaloID, wantUserID, wantName string
			}{
				{"active personal whitelist", "20004", "20004", "", "Bbi - Châu"},
				{"verified staff link", linkedSender, linkedSender, "", "Bbi - Châu"},
				{"inactive linked staff", inactiveSender, "", "", ""},
				{"wrong account link", wrongAccountSender, "", "", ""},
				{"OA ID without personal link", "20008", "", "", ""},
				{"unknown UID with same display name", "20010", "", "", ""},
				// The admin mapping names a CQA user; it does not make the tag staff.
				{"CQA user mapping without verified staff", "20011", "", "", ""},
				{"unverified link", unverifiedSender, "", "", ""},
				{"customer link", customerSender, "", "", ""},
				{"pending personal whitelist", "20014", "", "", ""},
			} {
				t.Run(tc.name, func(t *testing.T) {
					turn.TurnID = tc.taggedID
					turn.Mentions = []InternalWorkMention{{UserID: tc.taggedID, DisplayName: "Bbi - Châu"}}
					work, err := TrackInternalWork(ctx, turn)
					if err != nil || work.ID == "" || work.AssigneeZaloID != tc.wantZaloID ||
						work.AssigneeID != tc.wantUserID || work.AssigneeName != tc.wantName {
						t.Fatalf("work = %+v, error = %v", work, err)
					}
				})
			}
		})
	}
}

// Thanh toán đơn và xác nhận trừ cashback (12/12/2026): the customer tagged two
// staff and the work stayed unassigned. A verified staff tag must always put
// someone in charge, even when the model picks nobody or fails.
func TestInternalWorkAssignsTaggedStaffWithoutModelChoiceMySQL(t *testing.T) {
	dsn := os.Getenv("CQA_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("CQA_TEST_MYSQL_DSN not set")
	}
	if db.DB == nil {
		if err := db.Connect(dsn, false); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.DB.AutoMigrate(&models.Channel{}, &models.Tenant{}, &models.User{}, &models.UserTenant{},
		&models.CustomerCase{}, &models.CustomerCaseEvent{}, &models.InternalWorkMessageLink{},
		&models.ZaloWhitelist{}, &models.PersonalZaloIdentityLink{}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	tenantID, channelID := pkg.NewUUID(), pkg.NewUUID()
	cleanup := func() {
		for _, row := range []any{&models.InternalWorkMessageLink{}, &models.CustomerCaseEvent{}, &models.CustomerCase{},
			&models.PersonalZaloIdentityLink{}, &models.ZaloWhitelist{}, &models.Channel{}} {
			db.DB.Where("tenant_id = ?", tenantID).Delete(row)
		}
		db.DB.Where("id = ?", tenantID).Delete(&models.Tenant{})
	}
	t.Cleanup(cleanup)
	now := time.Now()
	linkedVi := "21002"
	oaID, viStaffID := pkg.NewUUID(), pkg.NewUUID()
	for _, row := range []any{
		&models.Tenant{ID: tenantID, Name: tenantID, Slug: tenantID, Settings: "{}"},
		&models.Channel{ID: oaID, TenantID: tenantID, Name: "OA", ChannelType: "zalo_oa", Metadata: "{}", CredentialsEncrypted: []byte("test")},
		&models.Channel{ID: channelID, TenantID: tenantID, Name: "karien đoàn", ExternalID: "10003",
			ChannelType: "personal_zalo_import", Metadata: "{}", CredentialsEncrypted: []byte("test")},
		&models.ZaloWhitelist{ID: pkg.NewUUID(), TenantID: tenantID, ChannelID: channelID, ZaloUserID: "21001", Name: "Mia Huệ", Status: "active"},
		// Hue Vi is OA staff linked to this personal Zalo account.
		&models.ZaloWhitelist{ID: viStaffID, TenantID: tenantID, ChannelID: oaID, ZaloUserID: "oa-vi", Name: "Hue Vi", Status: "active"},
		&models.PersonalZaloIdentityLink{ID: pkg.NewUUID(), TenantID: tenantID, ChannelID: channelID, AccountExternalID: "10003",
			Kind: "staff", TargetID: viStaffID, SenderID: &linkedVi, VerifiedAt: &now, ExpiresAt: now},
	} {
		if err := db.DB.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	previousClassify, previousTitle, previousCopy := classifyInternalWork, nameInternalWorkTitle, summarizeInternalWorkCopy
	t.Cleanup(func() {
		classifyInternalWork, nameInternalWorkTitle, summarizeInternalWorkCopy = previousClassify, previousTitle, previousCopy
	})
	nameInternalWorkTitle = func(context.Context, InternalWorkTurn) string { return "Thanh toán đơn và xác nhận cashback" }
	summarizeInternalWorkCopy = func(context.Context, InternalWorkTurn, bool) internalWorkCopySummary {
		return internalWorkCopySummary{Title: "Thanh toán đơn và xác nhận cashback", Detail: "Thanh toán đơn, xác nhận trừ cashback."}
	}
	text := "@Khách Lan xem nhé. @Bbi Mia Huệ ơi tt đơn này hộ c nhé, với xác nhận đơn cashback để trừ trong đơn order chuẩn bị gửi nhé @Hue Vi"
	mentions := []InternalWorkMention{{UserID: "21009", DisplayName: "Khách Lan"}, {UserID: "21001", DisplayName: "Bbi Mia Huệ"}, {UserID: "21002", DisplayName: "Hue Vi"}}
	for _, tc := range []struct {
		name, answer string
		fail         bool
		want         string
	}{
		{name: "model picks nobody", answer: `{"action":"create","assignee":0,"title":"Thanh toán đơn","detail":"Thanh toán đơn và xác nhận cashback","evidence":"tt đơn này hộ c"}`, want: "21001"},
		{name: "model picks the second staff", answer: `{"action":"create","assignee":2,"assignment_evidence":"xác nhận đơn cashback","title":"Xác nhận cashback","detail":"Xác nhận đơn cashback","evidence":"xác nhận đơn cashback"}`, want: "21002"},
		{name: "model fails on a handover", fail: true, want: "21001"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var seen []InternalWorkMention
			classifyInternalWork = func(_ context.Context, turn InternalWorkTurn, candidates []models.CustomerCase, staff []InternalWorkMention) (internalWorkDecision, error) {
				seen = staff
				if tc.fail {
					return internalWorkDecision{}, context.DeadlineExceeded
				}
				return parseInternalWorkDecision(tc.answer, turn, candidates, staff)
			}
			work, err := TrackInternalWork(ctx, InternalWorkTurn{
				TenantID: tenantID, ChannelID: channelID, ThreadType: "group", ThreadID: "s062",
				SenderID: "customer", TurnID: pkg.NewUUID(), Source: "internbot", Text: text, Mentions: mentions,
				EvaluateNew: true, Handover: tc.fail, At: now,
			})
			if err != nil || work.ID == "" || work.AssigneeZaloID != tc.want {
				t.Fatalf("work = %+v, error = %v, want assignee %s", work, err, tc.want)
			}
			if len(seen) != 2 || seen[0].UserID != "21001" || seen[1].UserID != "21002" {
				t.Fatalf("the model saw tags that are not verified staff: %+v", seen)
			}
		})
	}

	t.Run("staff tagged after twelve other people", func(t *testing.T) {
		var crowd []InternalWorkMention
		for i := range 12 {
			crowd = append(crowd, InternalWorkMention{UserID: strconv.Itoa(22001 + i), DisplayName: "Khách " + strconv.Itoa(i)})
		}
		crowd = append(crowd, InternalWorkMention{UserID: "21002", DisplayName: "Hue Vi"})
		classifyInternalWork = func(_ context.Context, turn InternalWorkTurn, candidates []models.CustomerCase, staff []InternalWorkMention) (internalWorkDecision, error) {
			return parseInternalWorkDecision(`{"action":"create","assignee":0,"title":"Thanh toán đơn","detail":"Thanh toán đơn","evidence":"tt đơn này"}`, turn, candidates, staff)
		}
		work, err := TrackInternalWork(ctx, InternalWorkTurn{
			TenantID: tenantID, ChannelID: channelID, ThreadType: "group", ThreadID: "s062",
			SenderID: "customer", TurnID: pkg.NewUUID(), Source: "internbot", Text: "cả nhà ơi tt đơn này giúp em @Hue Vi",
			Mentions: crowd, EvaluateNew: true, At: now,
		})
		if err != nil || work.ID == "" || work.AssigneeZaloID != "21002" {
			t.Fatalf("work = %+v, error = %v", work, err)
		}
	})

	t.Run("tag-only message on verified work", func(t *testing.T) {
		open, err := casework.Save(ctx, casework.Input{
			TenantID: tenantID, ChannelID: channelID, ThreadType: "group", ThreadID: "s062", SenderID: "customer",
			TurnID: pkg.NewUUID(), Source: "internbot", Title: "Xác nhận cashback", Detail: "Xác nhận đơn cashback", At: now,
		})
		if err != nil || open.AssigneeZaloID != "" {
			t.Fatalf("open work = %+v, %v", open, err)
		}
		classifyInternalWork = func(context.Context, InternalWorkTurn, []models.CustomerCase, []InternalWorkMention) (internalWorkDecision, error) {
			return internalWorkDecision{Action: "ignore"}, nil
		}
		content := "@Hue Vi xử lý giúp chị #" + open.DisplayRef()
		turn := InternalWorkTurn{
			TenantID: tenantID, ChannelID: channelID, ThreadType: "group", ThreadID: "s062",
			SenderID: "customer", TurnID: "tag-only", Source: "internbot", Text: content, At: now.Add(time.Minute),
			Mentions: []InternalWorkMention{{UserID: "21002", DisplayName: "Hue Vi"}}, MessageIDs: []string{"tag-only"},
			LinkEvidence: caselink.Evidence{Messages: []caselink.Message{{ID: "tag-only", Text: content}}},
		}
		assigned, err := TrackInternalWorkOutcome(ctx, turn)
		if err != nil || assigned.Event.Kind != "assign" || assigned.Work.ID != open.ID || assigned.Work.AssigneeZaloID != "21002" {
			t.Fatalf("tag-only = %+v, error = %v", assigned, err)
		}
		if notice := InternalWorkNotice(assigned); notice != "" {
			t.Fatalf("an automatic assignment was announced as new work: %q", notice)
		}
		replay, err := TrackInternalWorkOutcome(ctx, turn)
		if err != nil || !replay.Repeated || replay.Event.ID != assigned.Event.ID {
			t.Fatalf("replay = %+v, error = %v", replay, err)
		}

		turn.TurnID = "tag-required"
		turn.Text = "@Bbi Mia Huệ xem giúp chị #" + open.DisplayRef()
		turn.Mentions = []InternalWorkMention{{UserID: "21001", DisplayName: "Bbi Mia Huệ"}}
		turn.MessageIDs = []string{turn.TurnID}
		turn.LinkEvidence = caselink.Evidence{Messages: []caselink.Message{{ID: turn.TurnID, Text: turn.Text}}}
		turn.Handover, turn.RequireWork = true, true
		addition, err := TrackInternalWorkOutcome(ctx, turn)
		if err != nil || addition.Work.ID != open.ID || addition.Work.AssigneeZaloID != "21002" || addition.Event.ID != "" {
			t.Fatalf("required handover for assigned work = %+v, error = %v", addition, err)
		}
	})
}

// Work saved before text was composed keeps combining marks; a reply to it is
// still matched.
func TestInternalWorkUpdateMatchesDecomposedSavedWork(t *testing.T) {
	decomposed, err := strconv.Unquote(`"Xa\u0301c nhâ\u0323n cashback cho đơn Mia Hue\u0302\u0323"`)
	if err != nil {
		t.Fatal(err)
	}
	candidates := []models.CustomerCase{{ID: "old", Title: decomposed, Detail: decomposed}}
	for name, raw := range map[string]string{
		"precomposed quote":   `{"action":"update","existing":1,"title":"Xác nhận cashback","detail":"Thêm mã đơn","evidence":"mã đơn 123"}`,
		"escaped marks quote": `{"action":"update","existing":1,"title":"Xác nhận cashback","detail":"Thêm mã đơn","evidence":"ma\u0303 đơn 123"}`,
	} {
		t.Run(name, func(t *testing.T) {
			decision, err := parseInternalWorkDecision(raw, InternalWorkTurn{Text: "thêm mã đơn 123 nhé"}, candidates, nil)
			if err != nil || decision.Action != "update" || decision.Existing != 1 {
				t.Fatalf("decision = %+v, error = %v", decision, err)
			}
		})
	}
}

func TestParseInternalWorkDecisionHandlesFencedProseAndNormalizedEvidence(t *testing.T) {
	raw := "Kết quả phân loại:\n```\n" +
		`{"action":"create","title":"Thêm 1 quần vào đơn CTKM 2 món","detail":"Bổ sung 1 quần vào đơn để đủ điều kiện CTKM 2 món","evidence":"Cho anh lấy thêm   cái quần nữa"}` +
		"\n```\n"
	decision, err := parseInternalWorkDecision(raw, InternalWorkTurn{Text: "cho anh lấy thêm cái quần nữa dc 2 km dc hen bé"}, nil, nil)
	if err != nil {
		t.Fatalf("unexpected parse error: %v", err)
	}
	if decision.Title != "Thêm 1 quần vào đơn CTKM 2 món" || decision.Action != "create" {
		t.Fatalf("decision = %+v", decision)
	}
	turn := InternalWorkTurn{Text: "cho anh lấy thêm cái quần nữa", History: "Khách: nhờ đổi mũ size L", ReplyContext: "Nhờ soạn 2 áo"}
	// New work is not lost over a loose quote; the message itself is the evidence.
	loose, err := parseInternalWorkDecision(`{"action":"create","title":"Thêm quần","detail":"Thêm 1 quần","evidence":"anh muốn lấy thêm quần"}`, turn, nil, nil)
	if err != nil || loose.Evidence != turn.Text {
		t.Fatalf("loose quote = %+v, %v", loose, err)
	}
	if _, err := parseInternalWorkDecision(`{"action":"create","title":"Đổi mũ","detail":"Đổi mũ","evidence":"nhờ đổi mũ size L"}`, turn, nil, nil); err == nil {
		t.Fatal("work of an earlier message should be rejected")
	}
	if _, err := parseInternalWorkDecision(`{"action":"create","title":"Soạn 2 áo","detail":"Soạn 2 áo","evidence":"soạn 2 áo"}`, turn, nil, nil); err != nil {
		t.Fatalf("work of the quoted message was lost: %v", err)
	}
}

func TestFallbackInternalWorkDecisionUsesSmallNamingFlowAndAvoidsDuplication(t *testing.T) {
	previous := nameInternalWorkTitle
	t.Cleanup(func() { nameInternalWorkTitle = previous })
	nameInternalWorkTitle = func(_ context.Context, turn InternalWorkTurn) string {
		if turn.Text == "" {
			t.Fatal("expected turn text for naming")
		}
		return "Thêm 1 quần vào đơn CTKM 2 món"
	}

	turn := InternalWorkTurn{
		Text:        "cho anh lấy thêm cái quần nữa dc 2 km dc hen bé",
		StaffAction: "Nhân viên tiếp nhận yêu cầu thêm 1 quần vào đơn/CTKM 2 món và chốt mẫu quần khách chọn.",
		Handover:    true,
	}
	decision := fallbackInternalWorkDecision(context.Background(), turn)
	if decision.Title != "Thêm 1 quần vào đơn CTKM 2 món" {
		t.Fatalf("title = %q", decision.Title)
	}
	if decision.Detail != turn.StaffAction || decision.Evidence != turn.Text {
		t.Fatalf("detail/evidence duplicated or dropped: %+v", decision)
	}
	noAction := fallbackInternalWorkDecision(context.Background(), InternalWorkTurn{Text: turn.Text, Handover: true})
	if noAction.Detail != turn.Text || noAction.Evidence != "" {
		t.Fatalf("without staff action, evidence should stay empty to avoid duplicating detail: %+v", noAction)
	}
	if !shouldRenameInternalWorkTitle("cho anh lấy thêm cái quần nữa dc 2 km dc hen bé", turn.Text) {
		t.Fatal("verbatim raw conversational title should trigger renaming")
	}
	if shouldRenameInternalWorkTitle("Thêm 1 quần vào đơn CTKM 2 món", turn.Text) {
		t.Fatal("concise task title should not be renamed")
	}
	if got := sanitizeInternalWorkTitle("Tên việc: \"Chốt đơn bao tay đủ 20tr\""); got != "Chốt đơn bao tay đủ 20tr" {
		t.Fatalf("sanitized title = %q", got)
	}
}

func TestTrackInternalWorkSavesBlockedERPReadMySQL(t *testing.T) {
	dsn := os.Getenv("CQA_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("CQA_TEST_MYSQL_DSN not set")
	}
	if db.DB == nil {
		if err := db.Connect(dsn, false); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.DB.AutoMigrate(&models.CustomerCase{}, &models.CustomerCaseEvent{}, &models.InternalWorkMessageLink{}); err != nil {
		t.Fatal(err)
	}

	tenant := pkg.NewUUID()
	t.Cleanup(func() {
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.InternalWorkMessageLink{})
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.CustomerCaseEvent{})
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.CustomerCase{})
	})
	oldClassifier, oldName, oldAnnounce := classifyInternalWork, nameInternalWorkTitle, announceNewInternalWork
	t.Cleanup(func() {
		classifyInternalWork, nameInternalWorkTitle, announceNewInternalWork = oldClassifier, oldName, oldAnnounce
	})
	classifyInternalWork = func(context.Context, InternalWorkTurn, []models.CustomerCase, []InternalWorkMention) (internalWorkDecision, error) {
		return internalWorkDecision{Action: "ignore"}, nil
	}
	nameInternalWorkTitle = func(context.Context, InternalWorkTurn) string {
		t.Fatal("a required permission handoff must be saved without another model call")
		return ""
	}
	announceNewInternalWork = func(context.Context, models.CustomerCase, bool) {}

	turn := InternalWorkTurn{
		TenantID: tenant, ChannelID: "permission-test", ThreadType: "group", ThreadID: "dealer-group",
		SenderID: "customer", TurnID: "price-question-one", Source: "internbot", Handover: true,
		Text: "Kính âm MX702 giá bán lẻ bao nhiêu ạ?", StaffAction: "Kiểm tra quyền tra cứu ERP và báo giá cho khách.",
	}
	if saved, err := TrackInternalWork(t.Context(), turn); err != nil || saved.ID != "" {
		t.Fatalf("ordinary price question should be ignored: %+v, %v", saved, err)
	}
	turn.PermissionFollowUp = true
	saved, err := TrackInternalWork(t.Context(), turn)
	if err != nil || saved.WorkRef == "" || saved.Title != "Kiểm tra quyền tra cứu ERP" ||
		saved.Status != "open" || saved.Evidence != turn.Text || saved.Detail != turn.StaffAction {
		t.Fatalf("blocked price lookup was not saved with evidence: %+v, %v", saved, err)
	}

	classifyInternalWork = func(context.Context, InternalWorkTurn, []models.CustomerCase, []InternalWorkMention) (internalWorkDecision, error) {
		return internalWorkDecision{}, context.DeadlineExceeded
	}
	retried, err := TrackInternalWork(t.Context(), turn)
	if err != nil || retried.ID != saved.ID || retried.WorkRef != saved.WorkRef {
		t.Fatalf("retry after a classifier timeout should return the same work: %+v, %v", retried, err)
	}
	var link models.InternalWorkMessageLink
	if err := db.DB.Where("tenant_id = ? AND message_id = ?", tenant, turn.TurnID).Take(&link).Error; err != nil || link.CaseID != saved.ID {
		t.Fatalf("saved work is missing the link to the Zalo message: %+v, %v", link, err)
	}

	for _, source := range []string{"zalo_oa", "personal_zalo"} {
		live := turn
		live.Source, live.TurnID = source, "price-question-"+source
		work, err := TrackInternalWork(t.Context(), live)
		if err != nil || work.WorkRef == "" || work.WorkSource != source || work.Evidence != live.Text {
			t.Fatalf("permission handoff from %s was not saved: %+v, %v", source, work, err)
		}
	}
}

func TestTrackInternalWorkSuppliesAllOpenGroupCandidates(t *testing.T) {
	database, err := gorm.Open(mysql.New(mysql.Config{
		DSN: "fixture@tcp(127.0.0.1:1)/fixture", SkipInitializeWithVersion: true,
	}), &gorm.Config{DryRun: true, DisableAutomaticPing: true})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := database.DB()
	if err != nil {
		t.Fatal(err)
	}
	previousDB, previousClassifier := db.DB, classifyInternalWork
	db.DB = database
	t.Cleanup(func() {
		db.DB, classifyInternalWork = previousDB, previousClassifier
		_ = pool.Close()
	})

	fixtures := make([]models.CustomerCase, 10)
	for i := range fixtures {
		fixtures[i].ID = fmt.Sprintf("work-%d", i+1)
	}
	if err := database.Callback().Query().After("gorm:query").Register("fixture:open-work-candidates", func(tx *gorm.DB) {
		if dest, ok := tx.Statement.Dest.(*[]models.CustomerCase); ok {
			count := len(fixtures)
			if limit, ok := tx.Statement.Clauses["LIMIT"].Expression.(clause.Limit); ok && limit.Limit != nil {
				count = min(count, *limit.Limit)
			}
			*dest = fixtures[:count]
		}
	}); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		threadType string
		want       int
	}{
		{threadType: "group", want: 10},
		{threadType: "user", want: 8},
	} {
		t.Run(tc.threadType, func(t *testing.T) {
			var got []models.CustomerCase
			classifyInternalWork = func(_ context.Context, _ InternalWorkTurn, candidates []models.CustomerCase, _ []InternalWorkMention) (internalWorkDecision, error) {
				got = candidates
				return internalWorkDecision{Action: "ignore"}, nil
			}
			_, err := TrackInternalWork(t.Context(), InternalWorkTurn{
				TenantID: "tenant-1", ChannelID: "channel-1", ThreadType: tc.threadType,
				ThreadID: "thread-1", SenderID: "sender-1", TurnID: "turn-1", Text: "Dạ em hỏi thêm về việc hôm trước.",
			})
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != tc.want || got[tc.want-1].ID != fixtures[tc.want-1].ID {
				t.Fatalf("classifier got %d work items, want the first %d", len(got), tc.want)
			}
		})
	}
}

func TestRunInternalWorkClassifierUsesTaskModelOrTenantDefault(t *testing.T) {
	type modelRequest struct {
		model string
		auth  string
	}
	requests := make(chan modelRequest, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Model string `json:"model"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, "invalid request", http.StatusBadRequest)
			return
		}
		requests <- modelRequest{model: body.Model, auth: r.Header.Get("Authorization")}
		if r.URL.Path == "/v1/responses" {
			_, _ = fmt.Fprint(w, `{"output_text":"{\"action\":\"ignore\"}"}`)
			return
		}
		_, _ = fmt.Fprint(w, `{"choices":[{"message":{"content":"{\"action\":\"ignore\"}"}}]}`)
	}))
	t.Cleanup(server.Close)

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

	var internalOverride string
	if err := database.Callback().Query().After("gorm:query").Register("test:iw-model", func(tx *gorm.DB) {
		if dest, ok := tx.Statement.Dest.(*[]models.AppSetting); ok {
			rows := []models.AppSetting{
				{SettingKey: "ai_provider", ValuePlain: "openai"},
				{SettingKey: "ai_model", ValuePlain: "gpt-5-mini"},
				{SettingKey: "ai_api_key_openai", ValuePlain: "sk-openai"},
				{SettingKey: "ai_base_url_openai", ValuePlain: server.URL + "/v1"},
				{SettingKey: "ai_api_key_9router", ValuePlain: "sk-router"},
				{SettingKey: "ai_base_url_9router", ValuePlain: server.URL + "/v1"},
				{SettingKey: AITaskModelSettingPrefix + PromptGroupClassifier, ValuePlain: `{"provider":"9router","model":"cx/gpt-6-luna"}`},
			}
			if internalOverride != "" {
				rows = append(rows, models.AppSetting{SettingKey: AITaskModelSettingPrefix + PromptInternalWork, ValuePlain: internalOverride})
			}
			*dest = rows
		}
	}); err != nil {
		t.Fatal(err)
	}
	t.Setenv("JWT_SECRET", "0123456789abcdef0123456789abcdef")
	t.Setenv("ENCRYPTION_KEY", "0123456789abcdef0123456789abcdef")
	t.Setenv("DB_PASSWORD", "test-db-password")
	t.Setenv("OPENAI_API_KEY", "")

	for _, tc := range []struct {
		name, setting, wantModel string
	}{
		{name: "unset", wantModel: "gpt-5-mini"},
		{name: "saved default", setting: `{"provider":"","model":"","fallbacks":[]}`, wantModel: "gpt-5-mini"},
		{name: "default first with provider fallback", setting: `{"fallbacks":[{"provider":"9router","model":"cx/gpt-6-luna"}]}`, wantModel: "gpt-5-mini"},
		{name: "explicit override", setting: `{"provider":"openai","model":"gpt-4o-mini"}`, wantModel: "gpt-4o-mini"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			internalOverride = tc.setting
			decision, err := runInternalWorkClassifier(context.Background(), InternalWorkTurn{
				TenantID: "tenant-1",
				Text:     "Dạ em cảm ơn.",
			}, nil, nil)
			if err != nil || decision.Action != "ignore" {
				t.Fatalf("decision = %+v, err = %v", decision, err)
			}
			want := modelRequest{model: tc.wantModel, auth: "Bearer sk-openai"}
			select {
			case got := <-requests:
				if got != want {
					t.Fatalf("model request = %+v, want %+v", got, want)
				}
			default:
				t.Fatal("classifier sent no model request")
			}
		})
	}
}

func TestRunInternalWorkTitleSummarizerUsesNamingModel(t *testing.T) {
	var seenModel, seenInput string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Model    string `json:"model"`
			Messages []struct {
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		seenModel = body.Model
		if len(body.Messages) > 1 {
			seenInput = body.Messages[1].Content
		}
		_, _ = fmt.Fprint(w, `{"choices":[{"message":{"content":"Tên việc: \"Thêm 1 quần vào đơn CTKM 2 món\""}}]}`)
	}))
	t.Cleanup(server.Close)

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

	if err := database.Callback().Query().After("gorm:query").Register("test:iw-title-model", func(tx *gorm.DB) {
		if dest, ok := tx.Statement.Dest.(*[]models.AppSetting); ok {
			*dest = []models.AppSetting{
				{SettingKey: "ai_provider", ValuePlain: "openai"},
				{SettingKey: "ai_model", ValuePlain: "gpt-5"},
				{SettingKey: "ai_api_key_openrouter", ValuePlain: "sk-or"},
				{SettingKey: "ai_base_url_openrouter", ValuePlain: server.URL},
				{SettingKey: AITaskModelSettingPrefix + AITaskNaming, ValuePlain: `{"provider":"openrouter","model":"google/gemini-2.5-flash"}`},
			}
		}
	}); err != nil {
		t.Fatal(err)
	}
	t.Setenv("JWT_SECRET", "0123456789abcdef0123456789abcdef")
	t.Setenv("ENCRYPTION_KEY", "0123456789abcdef0123456789abcdef")
	t.Setenv("DB_PASSWORD", "test-db-password")

	title := runInternalWorkTitleSummarizer(context.Background(), InternalWorkTurn{
		TenantID:    "tenant-1",
		Text:        "cho anh lấy thêm cái quần nữa dc 2 km dc hen bé",
		StaffAction: "Nhân viên tiếp nhận yêu cầu thêm 1 quần vào đơn/CTKM 2 món.",
		History:     strings.Repeat("Tin cũ không liên quan. ", 60) + "phần vượt quá giới hạn",
		ReplyContext: FormatZaloReplyContext(ZaloReply{
			MessageID: "old-order-note", ReplyMessageID: "new-order-note", Text: "Chương trình áp dụng cho đơn 2 món",
		}),
	})
	if !strings.Contains(seenInput, `Tin "new-order-note" trả lời tin gốc "old-order-note"`) ||
		!strings.Contains(seenInput, "Chương trình áp dụng cho đơn 2 món") || strings.Contains(seenInput, "phần vượt quá giới hạn") {
		t.Fatalf("title summarizer lost the exact reply or did not bound recent history: %q", seenInput)
	}
	if !strings.Contains(seenModel, "gemini-2.5-flash") {
		t.Fatalf("expected the naming model, got %q", seenModel)
	}
	if title != "Thêm 1 quần vào đơn CTKM 2 món" {
		t.Fatalf("title = %q", title)
	}
}

func TestLooksLikeRawInternalWorkTextCatchesChatOpeningsMentionsAndClippedPrefixes(t *testing.T) {
	rawSamples := []struct {
		title string
		raw   string
	}{
		{"cho anh lấy thêm cái quần nữa dc 2 km dc hen bé", "cho anh lấy thêm cái quần nữa dc 2 km dc hen bé"},
		{"cho anh chọn con này 3x nha", "cho anh chọn con này 3x nha"},
		{"@Bbi Mia c mới đặt thêm bao tay đủ 20tr chốt đơn đi e nhé", "@Bbi Mia c mới đặt thêm bao tay đủ 20tr chốt đơn đi e nhé"},
		{
			"Em xem có hỗ trợ được chị không @Bbi Mia Chờ từ tháng 3 tới hết năm rồi Găng rust man bị mất 1 chiếc bên phải, chỉ còn 1",
			"Em xem có hỗ trợ được chị không @Bbi Mia\nChờ từ tháng 3 tới hết năm rồi\nGăng rust man bị mất 1 chiếc bên phải, chỉ còn 1 chiếc bên trái",
		},
		{"E xem mua được 1 chiếc bên phải k đặt giúp c với, nó là...", "E xem mua được 1 chiếc bên phải k đặt giúp c với, nó là size L"},
		{"@Bbi Mia hỏi lại giúp m hóa đơn 6675 là gộp những đơ...", "@Bbi Mia hỏi lại giúp m hóa đơn 6675 là gộp những đơn nào"},
		{"mình kèm vào đơn mới 1 đuôi gió carbon LS2 ff805 được...", "mình kèm vào đơn mới 1 đuôi gió carbon LS2 ff805 được không"},
	}
	for _, sample := range rawSamples {
		if !looksLikeRawInternalWorkText(sample.title, sample.raw) {
			t.Fatalf("expected raw/fallback title detection for %q", sample.title)
		}
	}

	cleanTitles := []string{
		"Thêm 1 quần vào đơn CTKM 2 món",
		"Chốt đơn đặt thêm bao tay đủ 20tr",
		"Kiểm tra hỗ trợ găng Rust Man mất 1 chiếc",
		"Kiểm tra hóa đơn 6675 gồm các đơn nào",
		"Kèm đuôi gió carbon LS2 FF805 vào đơn mới",
		"Soạn hàng",
	}
	for _, clean := range cleanTitles {
		if looksLikeRawInternalWorkText(clean, "cho anh lấy thêm cái quần nữa") {
			t.Fatalf("clean title %q should not be flagged as raw", clean)
		}
	}
}

func TestParseInternalWorkCopySummaryAndRefinementPlan(t *testing.T) {
	parsed := parseInternalWorkCopySummary("```json\n{\"title\":\"Kiểm tra găng Rust Man mất 1 chiếc\",\"detail\":\"Kiểm tra đơn chờ từ tháng 3 và phương án hỗ trợ 1 chiếc găng bên phải.\"}\n```", true)
	if parsed.Title != "Kiểm tra găng Rust Man mất 1 chiếc" ||
		parsed.Detail != "Kiểm tra đơn chờ từ tháng 3 và phương án hỗ trợ 1 chiếc găng bên phải." {
		t.Fatalf("parsed summary = %+v", parsed)
	}
	plain := parseInternalWorkCopySummary("Chốt đơn bao tay đủ 20tr", true)
	if plain.Title != "Chốt đơn bao tay đủ 20tr" || plain.Detail != "" {
		t.Fatalf("plain fallback summary = %+v", plain)
	}

	// Shape 1: legacy combined detail (raw line + staff action)
	combined := models.CustomerCase{
		CaseKind: "internal_work",
		Title:    "cho anh lấy thêm cái quần nữa dc 2 km dc hen bé",
		Detail:   "cho anh lấy thêm cái quần nữa dc 2 km dc hen bé\nNhân viên tiếp nhận yêu cầu thêm 1 quần vào đơn/CTKM 2 món.",
	}
	plan1 := extractInternalWorkRefinementTurn(combined)
	if !plan1.needsTitle || !plan1.needsDetail || plan1.extractedAction == "" ||
		plan1.turn.StaffAction != "Nhân viên tiếp nhận yêu cầu thêm 1 quần vào đơn/CTKM 2 món." {
		t.Fatalf("combined plan = %+v", plan1)
	}

	// Shape 3: title holds raw customer message while detail holds handover StaffAction
	handoffOnly := models.CustomerCase{
		CaseKind: "internal_work",
		Title:    "@Bbi Mia c mới đặt thêm bao tay đủ 20tr chốt đơn đi e nhé",
		Detail:   "Kiểm tra đơn hiện tại, thêm dòng bao tay đủ giá trị 20 triệu và gửi xác nhận chốt đơn cho khách.",
	}
	plan2 := extractInternalWorkRefinementTurn(handoffOnly)
	if !plan2.needsTitle || plan2.needsDetail || plan2.rawText != handoffOnly.Title || plan2.turn.StaffAction != handoffOnly.Detail {
		t.Fatalf("handoff plan = %+v", plan2)
	}

	// Clean already-refined item should not re-trigger refinement
	clean := models.CustomerCase{
		CaseKind: "internal_work",
		Title:    "Thêm 1 quần vào đơn CTKM 2 món",
		Detail:   "Nhân viên tiếp nhận yêu cầu thêm 1 quần vào đơn/CTKM 2 món.",
		Evidence: "cho anh lấy thêm cái quần nữa dc 2 km dc hen bé",
	}
	if internalWorkNeedsRefinement(clean) {
		t.Fatalf("clean item should not trigger refinement")
	}
}

func TestRefineInternalWorkRecordUpdatesDatabaseAndSkipsManualEdits(t *testing.T) {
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
	previousDB := db.DB
	db.DB = database
	t.Cleanup(func() { db.DB = previousDB; _ = pool.Close() })

	var manualEditCount int64
	if err := database.Callback().Query().After("gorm:query").Register("test:iw-refine-count", func(tx *gorm.DB) {
		if dest, ok := tx.Statement.Dest.(*int64); ok {
			*dest = manualEditCount
		}
	}); err != nil {
		t.Fatal(err)
	}
	var recordedUpdates []map[string]any
	if err := database.Callback().Update().Before("gorm:update").Register("test:iw-refine-update", func(tx *gorm.DB) {
		if updates, ok := tx.Statement.Dest.(map[string]any); ok {
			recordedUpdates = append(recordedUpdates, updates)
		}
		tx.RowsAffected = 1
	}); err != nil {
		t.Fatal(err)
	}

	previousSummarizer := summarizeInternalWorkCopy
	summarizeInternalWorkCopy = func(_ context.Context, turn InternalWorkTurn, includeDetail bool) internalWorkCopySummary {
		if !includeDetail || !strings.Contains(turn.Text, "Găng rust man") {
			return internalWorkCopySummary{Title: "Chốt đơn bao tay đủ 20tr"}
		}
		return internalWorkCopySummary{
			Title:  "Hỗ trợ găng Rust Man mất 1 chiếc",
			Detail: "Kiểm tra đơn chờ từ tháng 3 và phương án hỗ trợ 1 chiếc găng Rust Man bên phải.",
		}
	}
	t.Cleanup(func() { summarizeInternalWorkCopy = previousSummarizer })

	multiLineRaw := models.CustomerCase{
		ID:       "iw-1",
		TenantID: "t1",
		CaseKind: "internal_work",
		Title:    "Em xem có hỗ trợ được chị không @Bbi Mia Chờ từ tháng 3 tới hết năm rồi Găng rust man bị mất 1 chiếc bên phải, chỉ còn 1",
		Detail:   "Em xem có hỗ trợ được chị không @Bbi Mia\nChờ từ tháng 3 tới hết năm rồi\nGăng rust man bị mất 1 chiếc bên phải, chỉ còn 1 chiếc bên trái",
	}
	updated, err := refineInternalWorkRecord(context.Background(), multiLineRaw)
	if err != nil || !updated || len(recordedUpdates) != 1 {
		t.Fatalf("updated = %t, err = %v, updates = %+v", updated, err, recordedUpdates)
	}
	u := recordedUpdates[0]
	if u["title"] != "Hỗ trợ găng Rust Man mất 1 chiếc" ||
		u["detail"] != "Kiểm tra đơn chờ từ tháng 3 và phương án hỗ trợ 1 chiếc găng Rust Man bên phải." ||
		u["evidence"] != multiLineRaw.Detail {
		t.Fatalf("unexpected updates = %+v", u)
	}

	// When staff manually edited the title ("Tiêu đề: ..."), do not overwrite title!
	recordedUpdates = nil
	manualEditCount = 1
	handoffRaw := models.CustomerCase{
		ID:       "iw-2",
		TenantID: "t1",
		CaseKind: "internal_work",
		Title:    "@Bbi Mia c mới đặt thêm bao tay đủ 20tr chốt đơn đi e nhé",
		Detail:   "Kiểm tra đơn hiện tại, thêm dòng bao tay đủ giá trị 20 triệu.",
	}
	updated, err = refineInternalWorkRecord(context.Background(), handoffRaw)
	if err != nil || updated || len(recordedUpdates) != 0 {
		t.Fatalf("manual title edit should protect item from rename: updated=%t updates=%+v err=%v", updated, recordedUpdates, err)
	}
}

func TestZaloWorkRevalidatesBeforePersistence(t *testing.T) {
	for _, source := range []string{"zalo_oa", "personal_zalo", "internbot"} {
		allowed := true
		var checkErr error
		ctx := WithZaloGroupWorkCheck(context.Background(), func(_ context.Context, got string) (bool, error) {
			if got != source {
				t.Fatalf("wrong source %q", got)
			}
			return allowed, checkErr
		})
		if ok, err := currentWorkAccess(ctx, source); err != nil || !ok {
			t.Fatalf("valid source denied: %v", err)
		}
		allowed = false
		result, err := saveInternalWorkOutcome(ctx, InternalWorkTurn{Source: source}, casework.Input{})
		if err != nil || result.Work.ID != "" || result.Event.Kind != "" {
			t.Fatalf("revoked %s wrote work: %+v, %v", source, result, err)
		}
		// A check that cannot tell (a database error) is a storage fault the
		// surface retries, never "no work".
		checkErr = errors.New("database is down")
		result, err = saveInternalWorkOutcome(ctx, InternalWorkTurn{Source: source}, casework.Input{})
		if !errors.Is(err, ErrInternalWorkPersistence) || !errors.Is(err, checkErr) || result.Work.ID != "" {
			t.Fatalf("%s check error = %+v, %v; want ErrInternalWorkPersistence", source, result, err)
		}
	}
}
