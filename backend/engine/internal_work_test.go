package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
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

func TestParseInternalWorkDecisionHandlesFencedProseAndNormalizedEvidence(t *testing.T) {
	raw := "Kết quả phân loại:\n```\n" +
		`{"action":"create","title":"Thêm 1 quần vào đơn CTKM 2 món","detail":"Bổ sung 1 quần vào đơn để đủ điều kiện CTKM 2 món","evidence":"Cho anh lấy thêm   cái quần nữa"}` +
		"\n```\n"
	decision, err := parseInternalWorkDecision(raw, "cho anh lấy thêm cái quần nữa dc 2 km dc hen bé", nil, nil)
	if err != nil {
		t.Fatalf("unexpected parse error: %v", err)
	}
	if decision.Title != "Thêm 1 quần vào đơn CTKM 2 món" || decision.Action != "create" {
		t.Fatalf("decision = %+v", decision)
	}
	if _, err := parseInternalWorkDecision(`{"action":"create","title":"Đổi mũ","detail":"Đổi mũ","evidence":"hoàn toàn không có trong tin"}`,
		"cho anh lấy thêm cái quần nữa", nil, nil); err == nil {
		t.Fatal("ungrounded evidence should be rejected")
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
	decision := fallbackInternalWorkDecision(context.Background(), turn, nil)
	if decision.Title != "Thêm 1 quần vào đơn CTKM 2 món" {
		t.Fatalf("title = %q", decision.Title)
	}
	if decision.Detail != turn.StaffAction || decision.Evidence != turn.Text {
		t.Fatalf("detail/evidence duplicated or dropped: %+v", decision)
	}
	noAction := fallbackInternalWorkDecision(context.Background(), InternalWorkTurn{Text: turn.Text, Handover: true}, nil)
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

func TestRunInternalWorkTitleSummarizerUsesGroupClassifierModel(t *testing.T) {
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
				{SettingKey: AITaskModelSettingPrefix + PromptGroupClassifier, ValuePlain: `{"provider":"openrouter","model":"google/gemini-2.5-flash"}`},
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
		t.Fatalf("expected group classifier model, got %q", seenModel)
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
