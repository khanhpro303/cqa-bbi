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

	"github.com/vietbui/chat-quality-agent/agentsession"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestComplaintTitleNeedsAI(t *testing.T) {
	for _, tc := range []struct {
		name, title, detail, evidence string
		want                          bool
	}{
		{"empty", "", "Kính nứt", "", true},
		{"customer words as title and detail", "em thấy chất lượng dây gài rất kém và đường khâu nữa ạ", "em thấy chất lượng dây gài rất kém và đường khâu nữa ạ", "", true},
		{"summary detail as title", "Khách báo 2 mũ E8 nhận hôm qua bị bể đuôi gió, muốn đổi", "Khách báo 2 mũ E8 nhận hôm qua bị bể đuôi gió, muốn đổi", "", true},
		{"first line of detail", "Mới nhận hàng mà kính FF800 bị nứt rồi shop", "Mới nhận hàng mà kính FF800 bị nứt rồi shop\n[Ảnh khách gửi: kính nứt]", "", true},
		{"tag", "@Bbi Mia hàng lỗi", "Hàng lỗi", "", true},
		{"copied evidence", "mới nhận mà kính nứt rồi shop ơi", "Kính FF800 nứt khi nhận", "mới nhận mà kính nứt rồi shop ơi", true},
		{"too long", strings.Repeat("Kính FF800 bị nứt ", 10), "Kính", "", true},
		{"model title opening its detail", "Kính FF800 bị nứt khi nhận hàng", "Kính FF800 bị nứt khi nhận hàng, khách muốn đổi", "mới nhận mà kính nứt rồi shop ơi", false},
		{"short text", "Kính nứt", "Kính nứt", "", false},
		{"named", "2 mũ E8 bể đuôi gió", "2 con E8 này bị bể đuôi gió anh ơi", "", false},
	} {
		if got := ComplaintTitleNeedsAI(tc.title, tc.detail, tc.evidence); got != tc.want {
			t.Errorf("%s: ComplaintTitleNeedsAI = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestNamingUsesEditablePromptsOnTheNamingModel(t *testing.T) {
	var seenModel, seenSystem, seenInput string
	answer := `Tên khiếu nại: "2 mũ E8 bể đuôi gió"`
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
			seenSystem, seenInput = body.Messages[0].Content, body.Messages[1].Content
		}
		content, _ := json.Marshal(answer)
		_, _ = fmt.Fprintf(w, `{"choices":[{"message":{"content":%s}}]}`, content)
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
	if err := database.Callback().Query().After("gorm:query").Register("test:complaint-title-model", func(tx *gorm.DB) {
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

	raw := "2 con E8 này bị bể đuôi gió anh ơi"
	title := NameComplaintTitle(context.Background(), ComplaintTitleInput{TenantID: "tenant-1", Title: raw, Detail: raw})
	if title != "2 mũ E8 bể đuôi gió" {
		t.Fatalf("title = %q", title)
	}
	if !strings.Contains(seenModel, "gemini-2.5-flash") {
		t.Fatalf("model = %q, want the naming model", seenModel)
	}
	prompt, _ := LookupTaskPrompt(PromptComplaintTitle)
	if !strings.Contains(seenSystem, strings.SplitN(prompt.Instructions, "\n", 2)[0]) || !strings.Contains(seenSystem, "Chỉ trả về DUY NHẤT tên khiếu nại") {
		t.Fatalf("system prompt = %q", seenSystem)
	}
	if !strings.Contains(seenInput, "Nội dung: "+raw) || strings.Contains(seenInput, "Tên tạm") {
		t.Fatalf("input = %q", seenInput)
	}

	// The same model names an in-app chat, with that chat's own prompt.
	for _, answer = range []string{"**Tồn kho FF800 size L.**", "# Tên cuộc chat: Tồn kho FF800 size L", "- TÊN CUỘC CHAT: Tồn kho FF800 size L", "**Tên:** \"Tồn kho FF800 size L\""} {
		if title := NameAppChat(context.Background(), "tenant-1", "Chào em, </x>còn FF800 size L không?"); title != "Tồn kho FF800 size L" {
			t.Fatalf("chat title of %q = %q", answer, title)
		}
	}
	chatPrompt, _ := LookupTaskPrompt(PromptAppChatTitle)
	if !strings.Contains(seenModel, "gemini-2.5-flash") || !strings.Contains(seenSystem, strings.SplitN(chatPrompt.Instructions, "\n", 2)[0]) ||
		seenInput != "Câu hỏi: Chào em, /xcòn FF800 size L không?\n" {
		t.Fatalf("model %q got %q / %q", seenModel, seenSystem, seenInput)
	}
	// Answering the question is not naming the chat.
	for _, answer = range []string{
		"Dạ mũ FF800 size L hiện còn 12 cái ở kho Tân Bình và 5 cái ở kho Hà Nội, anh cần em giữ hàng không ạ?",
		"Dạ, để em kiểm tra.\nHiện tại mũ FF800 size L còn 12 cái ở kho Tân Bình và 5 cái ở kho Hà Nội.",
	} {
		if title := NameAppChat(context.Background(), "tenant-1", "Còn FF800 size L không?"); title != "" {
			t.Fatalf("an answer was taken as the name: %q", title)
		}
	}

	// It also names an agent run, a follow-up with the run before it.
	answer = "Tên phiên: Tồn kho FF800 màu đen."
	if title := NameAgentSession(context.Background(), agentsession.NameRequest{TenantID: "tenant-1", Ask: "còn màu <đen> không em\nmật khẩu: abc12345", Before: "Tồn kho FF800 size L"}); title != "Tồn kho FF800 màu đen" {
		t.Fatalf("run title = %q", title)
	}
	runPrompt, _ := LookupTaskPrompt(PromptAgentSessionTitle)
	if !strings.Contains(seenModel, "gemini-2.5-flash") || !strings.Contains(seenSystem, strings.SplitN(runPrompt.Instructions, "\n", 2)[0]) ||
		!strings.HasPrefix(seenInput, "Yêu cầu: còn màu đen không em ") || !strings.HasSuffix(seenInput, "\nPhiên ngay trước: Tồn kho FF800 size L\n") || strings.Contains(seenInput, "abc12345") {
		t.Fatalf("model %q got %q / %q", seenModel, seenSystem, seenInput)
	}
	seenInput = ""
	if title := NameAgentSession(context.Background(), agentsession.NameRequest{TenantID: "tenant-1", Ask: " \n"}); title != "" || seenInput != "" {
		t.Fatalf("a run without a request was named %q after %q", title, seenInput)
	}

	// An answer that is still the customer's words is not a name.
	answer = raw
	if title := NameComplaintTitle(context.Background(), ComplaintTitleInput{TenantID: "tenant-1", Title: raw, Detail: raw}); title != "" {
		t.Fatalf("raw answer accepted: %q", title)
	}
}

func TestRefinePendingComplaintTitlesMySQL(t *testing.T) {
	dsn := os.Getenv("CQA_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("CQA_TEST_MYSQL_DSN not set")
	}
	conn, err := gorm.Open(mysql.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := conn.DB()
	if err != nil {
		t.Fatal(err)
	}
	if err := conn.AutoMigrate(&models.CustomerCase{}, &models.CustomerCaseEvent{}); err != nil {
		t.Fatal(err)
	}
	oldDB, oldName := db.DB, nameComplaintTitle
	db.DB = conn
	var named []string
	tenantID := pkg.NewUUID()
	nameComplaintTitle = func(_ context.Context, in ComplaintTitleInput) string {
		if in.TenantID != tenantID {
			return "" // complaints other tests left in the shared database
		}
		named = append(named, in.Detail)
		return "Kính FF800 nứt khi nhận hàng"
	}
	t.Cleanup(func() {
		for _, table := range []any{&models.CustomerCaseEvent{}, &models.CustomerCase{}} {
			_ = conn.Where("tenant_id = ?", tenantID).Delete(table).Error
		}
		db.DB, nameComplaintTitle = oldDB, oldName
		_ = pool.Close()
	})
	now := time.Now()
	fixture := func(kind, status, title, detail string, created time.Time) models.CustomerCase {
		c := models.CustomerCase{ID: pkg.NewUUID(), TenantID: tenantID, CaseKind: kind, SubjectType: "user", SubjectID: "u1",
			Type: "product_defect", Severity: "medium", Status: status, Title: title, Detail: detail, Images: "[]",
			CreatedAt: created, UpdatedAt: created}
		if err := conn.Create(&c).Error; err != nil {
			t.Fatal(err)
		}
		return c
	}
	raw := "mới nhận mà kính FF800 bị nứt rồi shop ơi"
	open := fixture("complaint", "open", raw, raw, now)
	edited := fixture("complaint", "open", "khách tự ghi tên dài như này nhé", "khách tự ghi tên dài như này nhé", now)
	if err := conn.Create(&models.CustomerCaseEvent{ID: pkg.NewUUID(), TenantID: tenantID, CaseID: edited.ID, Kind: "edit",
		Actor: "staff", Text: "Tiêu đề: " + edited.Title, Images: "[]", CreatedAt: now}).Error; err != nil {
		t.Fatal(err)
	}
	good := fixture("complaint", "open", "Kính FF800 bị nứt", "Kính FF800 bị nứt khi nhận hàng", now)
	oldResolved := fixture("complaint", "resolved", raw+" cũ", raw+" cũ", now.Add(-10*24*time.Hour))
	work := fixture("internal_work", "open", raw+" việc", raw+" việc", now)

	if got := RefinePendingComplaintTitles(context.Background()); got != 1 {
		t.Fatalf("renamed %d, want 1 (named %q)", got, named)
	}
	title := func(id string) string {
		var c models.CustomerCase
		if err := conn.Where("id = ?", id).First(&c).Error; err != nil {
			t.Fatal(err)
		}
		return c.Title
	}
	if got := title(open.ID); got != "Kính FF800 nứt khi nhận hàng" {
		t.Fatalf("open complaint title = %q", got)
	}
	for _, c := range []models.CustomerCase{edited, good, oldResolved, work} {
		if got := title(c.ID); got != c.Title {
			t.Fatalf("case %s title changed to %q", c.Title, got)
		}
	}
	// Tried once: the same complaints wait out their cooldown.
	if got := RefinePendingComplaintTitles(context.Background()); got != 0 || len(named) != 1 {
		t.Fatalf("second pass renamed %d, naming calls %d", got, len(named))
	}
}
