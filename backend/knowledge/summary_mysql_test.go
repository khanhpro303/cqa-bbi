package knowledge

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func TestAutoDocumentSummariesMySQL(t *testing.T) {
	connectTestMySQL(t)
	ctx := context.Background()
	cfg := &config.Config{}
	tenant := pkg.NewUUID()
	aiServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil || r.URL.Path != "/responses" || !strings.Contains(string(body), "Nội dung bảo hành") {
			t.Errorf("summary model received an unexpected request: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if strings.Contains(string(body), "Nội dung bảo hành bị từ chối") {
			http.Error(w, "provider fixture detail", http.StatusUnauthorized)
			return
		}
		_, _ = io.WriteString(w, `{"model":"gpt-4o-mini","output_text":"Bảo hành 12 tháng.","usage":{"input_tokens":120,"output_tokens":40}}`)
	}))
	defer aiServer.Close()
	settings := []models.AppSetting{
		{ID: pkg.NewUUID(), TenantID: tenant, SettingKey: "ai_provider", ValuePlain: "openai"},
		{ID: pkg.NewUUID(), TenantID: tenant, SettingKey: "ai_api_key", ValuePlain: "test-summary-key"},
		{ID: pkg.NewUUID(), TenantID: tenant, SettingKey: "ai_base_url", ValuePlain: aiServer.URL},
	}
	if err := db.DB.Create(&settings).Error; err != nil {
		t.Fatal(err)
	}

	firecrawl := NewFirecrawlClient("fc-test")
	scrape := make(chan struct{})
	defer func() { close(scrape) }()
	firecrawl.client = &http.Client{Transport: firecrawlTransport(func(req *http.Request) (*http.Response, error) {
		select {
		case <-req.Context().Done():
			return nil, req.Context().Err()
		case <-scrape:
			return firecrawlStub(http.StatusOK, `{"success":true,"data":{"markdown":"Nội dung bảo hành từ link.","metadata":{"title":"Chính sách","statusCode":200}}}`), nil
		}
	})}
	source, err := ParseSourceURL("https://example.com/bao-hanh")
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(nil, nil)
	link, err := svc.CreateFromURL(NewDocumentInput{TenantID: tenant, AutoSummarize: true}, source, firecrawl)
	if err != nil {
		t.Fatal(err)
	}
	processDocumentSummaries(ctx, cfg)
	assertStoredSummary(t, link.ID, DocumentSummary{Status: summaryQueued})

	manual, err := svc.CreateDocument(NewDocumentInput{
		TenantID: tenant, Source: "text", Title: "Nhập tay", Text: "Bản nháp cần sửa.", AutoSummarize: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	waitStatus(t, manual.ID, StatusReady)
	var beforeEdit models.KnowledgeDocument
	if err := db.DB.First(&beforeEdit, "id = ?", manual.ID).Error; err != nil {
		t.Fatal(err)
	}
	editDoc := beforeEdit
	release, ok := LockDocumentIndex(ctx, tenant, manual.ID, true)
	if !ok {
		t.Fatal("manual edit could not acquire the index lock")
	}
	err = svc.ReplaceManualDocumentText(ctx, &editDoc, "Nội dung bảo hành nhập tay.", true, map[string]interface{}{
		"updated_at": beforeEdit.UpdatedAt.Add(time.Millisecond),
	})
	release()
	if err != nil {
		t.Fatal(err)
	}
	if summary, err := claimDocumentSummary(ctx, &beforeEdit, cfg, nil); err != nil || summary.Status != summaryQueued {
		t.Fatalf("stale queue snapshot returned %+v, %v", summary, err)
	}
	brokenVector := NewService(&memIndex{}, func(context.Context, string, string) ([]float32, error) {
		return nil, errors.New("fixture embedding error")
	})
	upload, err := brokenVector.CreateFromFile(NewDocumentInput{
		TenantID: tenant, Source: "upload", FileName: "bao-hanh.txt", AutoSummarize: true,
	}, []byte("Nội dung bảo hành từ tệp."), ParserSettings{})
	if err != nil {
		t.Fatal(err)
	}
	waitStatus(t, upload.ID, StatusFailed) // Saved passages still qualify for a summary.
	select {
	case scrape <- struct{}{}:
	case <-time.After(5 * time.Second):
		t.Fatal("link importer did not call Firecrawl")
	}
	waitStatus(t, link.ID, StatusReady)

	for range cap(summaryWorkers) {
		summaryWorkers <- struct{}{}
	}
	processDocumentSummaries(ctx, cfg)
	for range cap(summaryWorkers) {
		<-summaryWorkers
	}
	for _, doc := range []*models.KnowledgeDocument{manual, upload, link} {
		assertStoredSummary(t, doc.ID, DocumentSummary{Status: summaryQueued})
	}
	processDocumentSummaries(ctx, cfg)
	processDocumentSummaries(ctx, cfg) // A second poll can't bill the same document again.
	for _, doc := range []*models.KnowledgeDocument{manual, upload, link} {
		assertStoredSummary(t, doc.ID, DocumentSummary{Status: StatusReady, Text: "Bảo hành 12 tháng."})
	}

	var charges []models.AIUsageLog
	if err := db.DB.Where("tenant_id = ? AND task = ?", tenant, engine.AITaskKnowledgeSummary).Find(&charges).Error; err != nil {
		t.Fatal(err)
	}
	if len(charges) != 3 {
		t.Fatalf("recorded %d charges for three documents", len(charges))
	}
	for _, charge := range charges {
		if charge.Source != "job" || charge.InputTokens != 120 || charge.OutputTokens != 40 || charge.CostUSD <= 0 {
			t.Fatalf("unexpected summary charge: %+v", charge)
		}
	}

	noAI, err := svc.CreateDocument(NewDocumentInput{
		TenantID: pkg.NewUUID(), Source: "text", Text: "Tài liệu của workspace chưa cấu hình AI.", AutoSummarize: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	noText, err := svc.CreateFromFile(NewDocumentInput{
		TenantID: tenant, Source: "upload", FileName: "empty.txt", AutoSummarize: true,
	}, []byte("  "), ParserSettings{})
	if err != nil {
		t.Fatal(err)
	}
	refused, err := svc.CreateDocument(NewDocumentInput{
		TenantID: tenant, Source: "text", Text: "Nội dung bảo hành bị từ chối.", AutoSummarize: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	waitStatus(t, noAI.ID, StatusReady)
	waitStatus(t, noText.ID, StatusFailed)
	waitStatus(t, refused.ID, StatusReady)
	processDocumentSummaries(ctx, cfg)
	for _, failure := range []struct {
		doc  *models.KnowledgeDocument
		code string
	}{{noAI, "summary_no_ai"}, {noText, "summary_no_text"}, {refused, "summary_failed"}} {
		assertStoredSummary(t, failure.doc.ID, DocumentSummary{Status: StatusFailed, Error: failure.code})
		activity := waitSummaryFailureActivity(t, failure.doc)
		if activity.UserEmail != "system" || activity.ErrorMessage == "" || strings.Contains(activity.ErrorMessage, "provider fixture detail") {
			t.Fatalf("unexpected summary failure activity: %+v", activity)
		}
	}
}

func TestDocumentSummaryOutcomeSurvivesActivityErrorMySQL(t *testing.T) {
	connectTestMySQL(t)
	started := time.Now().UTC().Truncate(time.Millisecond)
	doc := models.KnowledgeDocument{
		ID: pkg.NewUUID(), TenantID: pkg.NewUUID(), Title: "Summary with unavailable audit log",
		SummaryStatus: StatusProcessing, SummaryStartedAt: &started,
	}
	if err := db.DB.Create(&doc).Error; err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB.DB()
	if err != nil {
		t.Fatal(err)
	}
	database, err := gorm.Open(mysql.New(mysql.Config{Conn: pool, SkipInitializeWithVersion: true}), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := database.Callback().Create().Before("gorm:create").Register("test:summary_activity_error", func(tx *gorm.DB) {
		if _, ok := tx.Statement.Dest.(*models.ActivityLog); ok {
			_ = tx.AddError(errors.New("fixture activity log unavailable"))
		}
	}); err != nil {
		t.Fatal(err)
	}

	finishDocumentSummary(database, doc, started, "", context.DeadlineExceeded)
	assertStoredSummary(t, doc.ID, DocumentSummary{Status: StatusFailed, Error: "summary_timeout"})
}

func waitSummaryFailureActivity(t *testing.T, doc *models.KnowledgeDocument) models.ActivityLog {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
		var activity models.ActivityLog
		if err := db.DB.Where("tenant_id = ? AND resource_id = ? AND action = ?", doc.TenantID, doc.ID, "knowledge.document_summary.error").
			Limit(1).Find(&activity).Error; err != nil {
			t.Fatal(err)
		}
		if activity.ID != "" {
			return activity
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("missing summary failure activity for %s", doc.ID)
	return models.ActivityLog{}
}

func assertStoredSummary(t *testing.T, id string, want DocumentSummary) {
	t.Helper()
	var got DocumentSummary
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
		var doc models.KnowledgeDocument
		if err := db.DB.First(&doc, "id = ?", id).Error; err != nil {
			t.Fatal(err)
		}
		got = ReadDocumentSummary(&doc)
		if got == want {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("document %s summary = %+v, want %+v", id, got, want)
}
