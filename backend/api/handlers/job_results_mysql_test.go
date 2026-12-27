package handlers

import (
	"context"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func TestJobResultsPageMySQL(t *testing.T) {
	dsn := os.Getenv("CQA_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("CQA_TEST_MYSQL_DSN not set")
	}
	database, err := gorm.Open(mysql.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal("connect to test MySQL")
	}
	if err := database.AutoMigrate(&models.Tenant{}, &models.Channel{}, &models.Conversation{}, &models.Message{}, &models.Job{}, &models.JobRun{}, &models.JobResult{}); err != nil {
		t.Fatal(err)
	}
	previousDB := db.DB
	db.DB = database
	tenant, other := pkg.NewUUID(), pkg.NewUUID()
	t.Cleanup(func() {
		for _, table := range []any{&models.JobResult{}, &models.JobRun{}, &models.Job{}, &models.Message{}, &models.Conversation{}, &models.Channel{}} {
			database.Where("tenant_id IN ?", []string{tenant, other}).Delete(table)
		}
		database.Where("id IN ?", []string{tenant, other}).Delete(&models.Tenant{})
		db.DB = previousDB
		if sqlDB, err := database.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	create := func(value any) {
		t.Helper()
		if err := database.Create(value).Error; err != nil {
			t.Fatal(err)
		}
	}

	// 17:30 UTC is already the next day in Vietnam.
	day := time.Date(2026, 12, 1, 17, 30, 0, 0, time.UTC)
	job, oldRun, newRun := pkg.NewUUID(), pkg.NewUUID(), pkg.NewUUID()
	channel := pkg.NewUUID()
	for _, id := range []string{tenant, other} {
		create(&models.Tenant{ID: id, Name: "t", Slug: "jobres-" + id[:8], Settings: "{}", CreatedAt: day, UpdatedAt: day})
	}
	create(&models.Channel{ID: channel, TenantID: tenant, ChannelType: "facebook", Name: "c", ExternalID: channel, CredentialsEncrypted: []byte("x"), Metadata: "{}", CreatedAt: day, UpdatedAt: day})
	create(&models.Job{ID: job, TenantID: tenant, Name: "QC", JobType: "qc_analysis", InputChannelIDs: "[]", RulesConfig: "{}", Outputs: "[]", CreatedAt: day, UpdatedAt: day})
	create(&models.JobRun{ID: oldRun, JobID: job, TenantID: tenant, StartedAt: day, Status: "success", Summary: "{}", CreatedAt: day})
	create(&models.JobRun{ID: newRun, JobID: job, TenantID: tenant, StartedAt: day.Add(time.Hour), Status: "success", Summary: "{}", CreatedAt: day})

	conversations := []string{}
	for i := range 12 {
		id := pkg.NewUUID()
		conversations = append(conversations, id)
		started := day.Add(-time.Duration(i) * time.Minute)
		create(&models.Conversation{ID: id, TenantID: tenant, ChannelID: channel, ExternalConversationID: id, CustomerName: "Khách", Metadata: "{}", CreatedAt: day, UpdatedAt: day})
		for minute := range 2 {
			message := pkg.NewUUID()
			create(&models.Message{ID: message, TenantID: tenant, ConversationID: id, ExternalMessageID: message, SenderType: "customer", Attachments: "[]", RawData: "{}", SentAt: started.Add(time.Duration(minute) * time.Hour), CreatedAt: day})
		}
	}
	add := func(run, conversation, kind, severity, rule, detail string, at time.Time) {
		create(&models.JobResult{ID: pkg.NewUUID(), JobRunID: run, TenantID: tenant, ConversationID: conversation, ResultType: kind,
			Severity: severity, RuleName: rule, Evidence: "text of " + kind, Detail: detail, AIRawResponse: "raw", CreatedAt: at})
	}
	for i, id := range conversations {
		switch i {
		case 0: // failed first, passed when it was read again
			add(oldRun, id, "conversation_evaluation", "FAIL", "", `{"score":20}`, day)
			add(oldRun, id, "qc_violation", "NGHIEM_TRONG", "Trả lời chậm", `{}`, day)
			add(newRun, id, "conversation_evaluation", "PASS", "", `{"score":91}`, day.Add(time.Hour))
		case 1:
			add(oldRun, id, "conversation_evaluation", "SKIP", "", `{"score":0}`, day)
		case 2:
			add(oldRun, id, "conversation_evaluation", "FAIL", "", `{"score":40}`, day)
			add(oldRun, id, "qc_violation", "CAN_CAI_THIEN", "Sai giá", `{}`, day)
			add(oldRun, id, "qc_violation", "CAN_CAI_THIEN", "Trả lời chậm", `{}`, day)
		default: // tags, and an evaluation without a score
			add(oldRun, id, "classification_tag", "", "Hỏi giá", `{"summary":"tóm tắt"}`, day)
			add(oldRun, id, "conversation_insight", "", "", `{"score":1}`, day)
			add(oldRun, id, "conversation_evaluation", "PASS", "", `{"summary":"x","score":null}`, day)
		}
	}
	load := func(tenantID, run, status, tag, page string) jobResultsPage {
		t.Helper()
		result, err := loadJobResultsPage(context.Background(), tenantID, job, run, status, tag, page)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}

	first := load(tenant, "", "", "", "")
	want := jobResultSummary{Conversations: 12, Evaluated: 11, Passed: 10, Failed: 1, Skipped: 1, Issues: 11, AverageScore: 66}
	if first.Summary != want || first.Total != 12 || first.Page != 1 || len(first.Conversations) != jobResultsPageSize {
		t.Fatalf("first page = %+v, total %d, page %d, %d conversations", first.Summary, first.Total, first.Page, len(first.Conversations))
	}
	if !slices.Equal(first.Tags, []string{"Hỏi giá"}) {
		t.Fatalf("tags = %q", first.Tags)
	}
	// A conversation that failed in any run stays a failure in the chart.
	if !slices.Equal(first.Trend, []jobResultDay{{Date: "2026-12-02", Passed: 9, Failed: 2}}) {
		t.Fatalf("trend = %+v", first.Trend)
	}
	newest := first.Conversations[0]
	if newest.ConversationID != conversations[0] || newest.Verdict != "PASS" || newest.Score == nil || *newest.Score != 91 ||
		len(newest.Violations) != 0 || !newest.ConversationDate.Equal(day) || newest.CustomerName != "Khách" || newest.ChannelID != channel {
		t.Fatalf("newest evaluation = %+v", newest)
	}
	if tagged := first.Conversations[3]; tagged.Score != nil || tagged.Review != "text of conversation_evaluation" || len(tagged.Violations) != 1 {
		t.Fatalf("classified conversation = %+v", tagged)
	}

	if last := load(tenant, "", "", "", "99"); last.Page != 2 || len(last.Conversations) != 2 {
		t.Fatalf("page past the end = page %d with %d conversations", last.Page, len(last.Conversations))
	}
	if failed := load(tenant, "", "fail", "", "1"); failed.Total != 1 || failed.Summary != want || len(failed.Conversations[0].Violations) != 2 {
		t.Fatalf("failed = %+v", failed)
	}
	if tagged := load(tenant, "", "classified", "Hỏi giá", "1"); tagged.Total != 9 {
		t.Fatalf("tagged total = %d", tagged.Total)
	}
	if run := load(tenant, oldRun, "fail", "", "1"); run.Total != 2 || run.Conversations[0].ConversationID != conversations[0] || len(run.Conversations[0].Violations) != 1 {
		t.Fatalf("old run = %+v", run)
	}
	if foreign := load(other, "", "", "", "1"); foreign.Summary.Conversations != 0 || foreign.Conversations == nil || len(foreign.Conversations) != 0 || foreign.Tags == nil || foreign.Trend == nil {
		t.Fatalf("another company's page = %+v", foreign)
	}
}
