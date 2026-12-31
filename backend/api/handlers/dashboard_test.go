package handlers

import (
	"fmt"
	"maps"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func TestDashboardDateRangeVietnam(t *testing.T) {
	now := time.Date(2026, 9, 16, 3, 0, 0, 0, pkg.VNLocation)
	for _, dates := range [][2]string{{"", ""}, {"2026-09-16", "2026-09-16"}} {
		from, to, err := dashboardDateRange(now, dates[0], dates[1], pkg.VNLocation)
		if err != nil {
			t.Fatal(err)
		}
		if from.Format(time.RFC3339) != "2026-09-15T17:00:00Z" || to.Format(time.RFC3339) != "2026-09-16T17:00:00Z" {
			t.Fatalf("unexpected boundaries: %s to %s", from, to)
		}
	}
	for _, dates := range [][2]string{{"bad", "2026-09-16"}, {"2026-09-16", "bad"}, {"2026-09-17", "2026-09-16"}} {
		if _, _, err := dashboardDateRange(now, dates[0], dates[1], pkg.VNLocation); err == nil {
			t.Fatalf("accepted invalid dates: %v", dates)
		}
	}
}

func TestDashboardAICostsMySQL(t *testing.T) {
	dsn := os.Getenv("CQA_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("CQA_TEST_MYSQL_DSN not set")
	}
	database, err := gorm.Open(mysql.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := database.AutoMigrate(&models.AIUsageLog{}); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct{ timezone, date string }{
		{"Asia/Ho_Chi_Minh", "2026-12-14"},
		{"America/New_York", "2026-03-08"}, // 23-hour day
	} {
		t.Run(tc.timezone, func(t *testing.T) {
			loc, err := time.LoadLocation(tc.timezone)
			if err != nil {
				t.Fatal(err)
			}
			today, err := time.ParseInLocation(time.DateOnly, tc.date, loc)
			if err != nil {
				t.Fatal(err)
			}
			monthStart := time.Date(today.Year(), today.Month(), 1, 0, 0, 0, 0, loc)
			tomorrow := today.AddDate(0, 0, 1)
			tenant, otherTenant := pkg.NewUUID(), pkg.NewUUID()
			rows := []models.AIUsageLog{
				{TenantID: tenant, CreatedAt: today.AddDate(0, 0, -30).Add(-time.Millisecond), CostUSD: 64},
				{TenantID: tenant, CreatedAt: monthStart.Add(-time.Millisecond), CostUSD: 16},
				{TenantID: tenant, CreatedAt: monthStart, CostUSD: 8.2},
				{TenantID: tenant, CreatedAt: today.Add(-time.Millisecond), CostUSD: 4.1},
				{TenantID: tenant, CreatedAt: today, CostUSD: 1},
				{TenantID: tenant, CreatedAt: tomorrow.Add(-time.Millisecond), CostUSD: 2},
				{TenantID: tenant, CreatedAt: tomorrow, CostUSD: 32},
				{TenantID: otherTenant, CreatedAt: today, CostUSD: 64},
			}
			for i := range rows {
				rows[i].ID = pkg.NewUUID()
				rows[i].InputTokens, rows[i].OutputTokens = 10, 5
			}
			t.Cleanup(func() {
				if err := database.Where("tenant_id IN ?", []string{tenant, otherTenant}).Delete(&models.AIUsageLog{}).Error; err != nil {
					t.Error(err)
				}
			})
			if err := database.Create(&rows).Error; err != nil {
				t.Fatal(err)
			}

			// A historical filter stops before today. The day and month totals still include it.
			got, err := dashboardAICosts(database, tenant, today, today.AddDate(0, 0, -27).UTC(), today.UTC())
			if err != nil {
				t.Fatal(err)
			}
			if got.Period != 28.3 || got.Today != 3 || got.Month != 15.3 {
				t.Fatalf("unexpected totals: %+v", got)
			}
			want := []dashboardDayCost{
				{Date: tc.date, TotalCost: 3, InputTokens: 20, OutputTokens: 10, CallCount: 2},
				{Date: today.AddDate(0, 0, -1).Format(time.DateOnly), TotalCost: 4.1, InputTokens: 10, OutputTokens: 5, CallCount: 1},
				{Date: monthStart.Format(time.DateOnly), TotalCost: 8.2, InputTokens: 10, OutputTokens: 5, CallCount: 1},
				{Date: monthStart.AddDate(0, 0, -1).Format(time.DateOnly), TotalCost: 16, InputTokens: 10, OutputTokens: 5, CallCount: 1},
			}
			if !slices.Equal(got.ByDay, want) {
				t.Fatalf("daily rows: got %+v, want %+v", got.ByDay, want)
			}
		})
	}
}

func TestDashboardDateRangeRespectsTenantDST(t *testing.T) {
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	from, to, err := dashboardDateRange(time.Now(), "2026-03-08", "2026-03-08", loc)
	if err != nil {
		t.Fatal(err)
	}
	if to.Sub(from) != 23*time.Hour {
		t.Fatalf("DST day should be 23h: %v", to.Sub(from))
	}
}

func TestDashboardQCCountScope(t *testing.T) {
	database, err := gorm.Open(mysql.New(mysql.Config{DSN: "test:test@tcp(localhost:1)/test", SkipInitializeWithVersion: true}), &gorm.Config{DryRun: true, DisableAutomaticPing: true})
	if err != nil {
		t.Fatal(err)
	}
	from := time.Date(2026, 9, 15, 17, 0, 0, 0, time.UTC)
	to := from.Add(24 * time.Hour)
	var count int64
	stmt := dashboardQCResults(database, "tenant-a", from, to).Count(&count).Statement
	query := stmt.SQL.String()
	if !strings.Contains(query, "count(*)") || !strings.Contains(query, "tenant_id = ? AND result_type = ? AND created_at >= ? AND created_at < ?") {
		t.Fatalf("count must isolate QC violations and use exclusive upper bound: %s", query)
	}
	if len(stmt.Vars) != 4 || stmt.Vars[0] != "tenant-a" || stmt.Vars[1] != "qc_violation" || stmt.Vars[2] != from || stmt.Vars[3] != to {
		t.Fatalf("wrong QC scope: %v", stmt.Vars)
	}
}

func TestDashboardRecentActivityLimits(t *testing.T) {
	database, err := gorm.Open(mysql.New(mysql.Config{DSN: "test:test@tcp(localhost:1)/test", SkipInitializeWithVersion: true}), &gorm.Config{DryRun: true, DisableAutomaticPing: true})
	if err != nil {
		t.Fatal(err)
	}
	from := time.Date(2026, 9, 15, 17, 0, 0, 0, time.UTC)
	to := from.Add(24 * time.Hour)

	var qcAlerts []models.JobResult
	qcStmt := dashboardRecentQCQuery(database, "tenant-a", from, to).Find(&qcAlerts).Statement
	if !strings.Contains(qcStmt.SQL.String(), "LIMIT ?") || len(qcStmt.Vars) == 0 || qcStmt.Vars[len(qcStmt.Vars)-1] != dashboardRecentActivityLimit {
		t.Fatalf("expected QC recent query limit %d, got sql=%s vars=%v", dashboardRecentActivityLimit, qcStmt.SQL.String(), qcStmt.Vars)
	}

	var classRecent []models.JobResult
	classStmt := dashboardRecentClassificationQuery(database, "tenant-a", from, to).Find(&classRecent).Statement
	if !strings.Contains(classStmt.SQL.String(), "LIMIT ?") || len(classStmt.Vars) == 0 || classStmt.Vars[len(classStmt.Vars)-1] != dashboardRecentActivityLimit {
		t.Fatalf("expected classification recent query limit %d, got sql=%s vars=%v", dashboardRecentActivityLimit, classStmt.SQL.String(), classStmt.Vars)
	}
}

func TestOnboardingCountsASavedAIKeyMySQL(t *testing.T) {
	dsn := os.Getenv("CQA_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("CQA_TEST_MYSQL_DSN not set")
	}
	database, err := gorm.Open(mysql.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := database.AutoMigrate(&models.AppSetting{}); err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		rows []models.AppSetting
		want bool
	}{
		"nothing saved":     {},
		"provider chosen":   {[]models.AppSetting{{SettingKey: "ai_provider", ValuePlain: "gemini"}}, true},
		"provider emptied":  {[]models.AppSetting{{SettingKey: "ai_provider"}}, false},
		"claude key only":   {[]models.AppSetting{{SettingKey: "ai_api_key_claude", ValueEncrypted: []byte("x")}}, true},
		"router key only":   {[]models.AppSetting{{SettingKey: "ai_api_key_9router", ValueEncrypted: []byte("x")}}, true},
		"legacy key only":   {[]models.AppSetting{{SettingKey: "ai_api_key", ValueEncrypted: []byte("x")}}, true},
		"empty key":         {[]models.AppSetting{{SettingKey: "ai_api_key_claude"}}, false},
		"unrelated setting": {[]models.AppSetting{{SettingKey: "timezone", ValuePlain: "UTC"}}, false},
	} {
		t.Run(name, func(t *testing.T) {
			tenant := pkg.NewUUID()
			t.Cleanup(func() { database.Where("tenant_id = ?", tenant).Delete(&models.AppSetting{}) })
			for _, row := range append(tc.rows, models.AppSetting{SettingKey: "timezone_other", ValuePlain: "UTC"}) {
				row.ID, row.TenantID = pkg.NewUUID(), tenant
				if err := database.Create(&row).Error; err != nil {
					t.Fatal(err)
				}
			}
			if got := aiKeySaved(database, tenant); got != tc.want {
				t.Fatalf("aiKeySaved = %v, want %v", got, tc.want)
			}
			if aiKeySaved(database, pkg.NewUUID()) {
				t.Fatal("another company counts this key")
			}
		})
	}
}

// The overview counts chats with customers. What colleagues write to the bots
// and among themselves is in none of its numbers, on the page or for the
// assistant that reads it out.
func TestOverviewLeavesColleaguesOutMySQL(t *testing.T) {
	tenant := connectAgentsConsoleMySQL(t)
	now := time.Now()
	save := func(rows ...any) {
		t.Helper()
		for _, row := range rows {
			if err := db.DB.Create(row).Error; err != nil {
				t.Fatal(err)
			}
		}
	}
	t.Cleanup(func() {
		for _, model := range []any{&models.Message{}, &models.Conversation{}, &models.CRMGroup{}, &models.ZaloWhitelist{}, &models.Channel{}} {
			db.DB.Unscoped().Where("tenant_id = ?", tenant).Delete(model)
		}
	})
	channel := func(kind string) string {
		id := pkg.NewUUID()
		save(&models.Channel{ID: id, TenantID: tenant, Name: kind, ChannelType: kind, ExternalID: id, CredentialsEncrypted: []byte("x"), Metadata: "{}", IsActive: true})
		return id
	}
	oa, bot, page := channel("zalo_oa"), channel("personal_zalo_import"), channel("facebook")
	save(&models.ZaloWhitelist{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: oa, ZaloUserID: "staff", Name: "Hòa", Status: "active"},
		&models.CRMGroup{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: bot, Name: "Kho", ZaloGroupID: "room", BotInternal: true})
	for _, chat := range [][2]string{{oa, "staff"}, {bot, "group:room"}, {oa, "customer"}, {bot, "user:7"}, {page, "staff"}} {
		id := pkg.NewUUID()
		save(&models.Conversation{ID: id, TenantID: tenant, ChannelID: chat[0], ExternalConversationID: chat[1], ExternalUserID: chat[1], LastMessageAt: &now, Metadata: "{}"})
		for _, sender := range []string{"customer", "agent"} {
			save(&models.Message{ID: pkg.NewUUID(), TenantID: tenant, ConversationID: id, ExternalMessageID: pkg.NewUUID(), SenderType: sender, Content: "x", Attachments: "[]", RawData: "{}", SentAt: now})
		}
	}

	w, home := agentsTestRequest(t, GetDashboard, http.MethodGet, "", tenant, "owner", nil)
	if w.Code != http.StatusOK || home["total_conversations"] != 3.0 {
		t.Fatalf("overview = %d %v", w.Code, home["total_conversations"])
	}
	channels := map[string]any{}
	for _, row := range home["conversations_by_channel"].([]any) {
		channels[row.(map[string]any)["channel_type"].(string)] = row.(map[string]any)["count"]
	}
	if want := map[string]any{"zalo_oa": 1.0, "personal_zalo_import": 1.0, "facebook": 1.0}; !maps.Equal(channels, want) {
		t.Errorf("by channel = %v, want %v", channels, want)
	}
	days := home["messages_by_day"].([]any)
	if day := days[len(days)-1].(map[string]any); len(days) != 1 || day["count"] != 6.0 || day["chat_count"] != 3.0 || fmt.Sprint(day["reply_count"]) != "3" {
		t.Errorf("messages by day = %v", days)
	}
	read, err := readAppOverview(t.Context(), appReadInput{appReadPerson: appReadPerson{tenantID: tenant}, args: map[string]string{}, now: now})
	if err != nil || fmt.Sprint(read["conversations"]) != "3" {
		t.Errorf("read by the assistant = %v, error %v", read, err)
	}
}
