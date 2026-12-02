package engine

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

func TestInternalWorkAssignsOnlyAGroundedNativeTag(t *testing.T) {
	mentions := []InternalWorkMention{{UserID: "20003", DisplayName: "Bbi - Châu"}}
	for _, tc := range []struct {
		name, message, quote string
		mentions             []InternalWorkMention
		want                 int
	}{
		{"direct request", "@Bbi - Châu\nnhờ kho soạn giúp chị", "@Bbi - Châu nhờ kho soạn giúp chị", mentions, 1},
		{"bare name", "Nhắc @Bbi - Châu, nhờ kho soạn", "Bbi - Châu", mentions, 0},
		{"invented quote", "Nhờ kho soạn áo", "@Bbi - Châu nhờ kho soạn áo", mentions, 0},
		{"typed name without native tag", "@Bbi - Châu nhờ kho soạn áo", "@Bbi - Châu nhờ kho soạn áo", nil, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := `{"action":"create","assignee":1,"assignment_evidence":"` + tc.quote +
				`","title":"Soạn đồ","detail":"Nhờ kho soạn hàng","evidence":"nhờ kho soạn"}`
			if tc.name == "invented quote" {
				raw = `{"action":"create","assignee":1,"assignment_evidence":"` + tc.quote +
					`","title":"Soạn đồ","detail":"Nhờ kho soạn hàng","evidence":"Nhờ kho soạn"}`
			}
			decision, err := parseInternalWorkDecision(raw, tc.message, nil, tc.mentions)
			if err != nil || decision.Assignee != tc.want {
				t.Fatalf("decision = %+v, error = %v, wanted %d", decision, err, tc.want)
			}
		})
	}
}

func TestInternalWorkUpdatesRequireEvidenceFromBothTurns(t *testing.T) {
	open := []models.CustomerCase{{Title: "Nhờ kho soạn hàng", Detail: "Hai áo XL và XXL gửi về CL."}}
	raw := `{"action":"update","existing":1,"assignee":1,"title":"Soạn hàng","detail":"Đổi một áo sang L","evidence":"đổi áo XL sang L","prior_evidence":"áo XL và XXL"}`
	decision, err := parseInternalWorkDecision(raw, "Nhờ đổi áo XL sang L nhé", open, nil)
	if err != nil || decision.Existing != 1 || decision.Assignee != 0 {
		t.Fatalf("update = %+v, error = %v", decision, err)
	}
	if _, err := parseInternalWorkDecision(raw, "Nhờ đổi áo XL sang L nhé", []models.CustomerCase{{Title: "Đổi lốp xe"}}, nil); err == nil {
		t.Fatal("an unrelated open case accepted the update")
	}
	ignored, err := parseInternalWorkDecision(`{"action":"ignore","assignee":1}`, "Hàng của @Bbi - Châu ở đâu?", open, nil)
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
		return parseInternalWorkDecision(`{"action":"create","assignee":1,"assignment_evidence":"@Bbi - Châu nhờ kho soạn","title":"Soạn đồ","detail":"Soạn 1 áo XL","evidence":"nhờ kho soạn"}`, turn.Text, candidates, mentions)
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
				nativeOnly, err := TrackInternalWork(ctx, turn)
				if err != nil || nativeOnly.ID == "" || nativeOnly.AssigneeID != "" ||
					nativeOnly.AssigneeZaloID != "20004" || nativeOnly.AssigneeName != "Bbi - Châu" {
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
				{"existing CQA work link", "20011", "20011", userID, "Châu"},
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
