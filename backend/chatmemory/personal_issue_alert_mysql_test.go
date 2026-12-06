package chatmemory

import (
	"context"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// Personal Zalo and Internbot sessions alert staff too, through the channel's
// handover recipient, and respect the channel's issue alert switch.
func TestMySQLPersonalSessionIssuesAreAlerted(t *testing.T) {
	connectTestMySQL(t)
	tenant := pkg.NewUUID()
	now := time.Now()
	on := models.Channel{ID: pkg.NewUUID(), TenantID: tenant, ChannelType: "personal_zalo_import", Name: "Zalo Lan", ExternalID: "pz-on-" + tenant[:8],
		IsActive: true, CredentialsEncrypted: []byte("x"), Metadata: "{}", CreatedAt: now, UpdatedAt: now}
	off := on
	off.ID, off.ExternalID, off.Metadata = pkg.NewUUID(), "pz-off-"+tenant[:8], `{"chat_memory_issue_alerts":false}`
	for _, row := range []interface{}{&models.Tenant{ID: tenant, Name: "T", Slug: tenant, Settings: "{}"}, &on, &off} {
		if err := db.DB.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	var got []engine.SessionIssueAlert
	saved := notifyPersonalSessionIssues
	notifyPersonalSessionIssues = func(_ context.Context, a engine.SessionIssueAlert) bool {
		got = append(got, a)
		return true
	}
	t.Cleanup(func() {
		notifyPersonalSessionIssues = saved
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.ChatSession{})
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.Channel{})
		db.DB.Where("id = ?", tenant).Delete(&models.Tenant{})
	})

	result := SummaryResult{Summary: "Khách phàn nàn giao trễ", Issues: []SummaryIssue{{Type: "delivery", Severity: "high", Detail: "giao trễ 3 ngày"}}}
	s := &Service{}
	for _, source := range []string{models.ChatSessionSourcePersonalZalo, models.ChatSessionSourceInternbot} {
		sess := models.ChatSession{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: on.ID, Source: source, SubjectType: "group", SubjectID: "zg-1",
			CustomerName: "Nhóm Đại lý", Status: "summarized", Intents: "[]", Products: "[]", Issues: "[]",
			StartedAt: now, LastActivityAt: now, CreatedAt: now, UpdatedAt: now}
		if err := db.DB.Create(&sess).Error; err != nil {
			t.Fatal(err)
		}
		s.alertIssues(context.Background(), sess, result, map[int]bool{})
		var reloaded models.ChatSession
		db.DB.Where("id = ?", sess.ID).Take(&reloaded)
		if reloaded.AlertedAt == nil {
			t.Fatalf("%s session not marked alerted", source)
		}
	}
	if len(got) != 2 || got[0].ChatGroup != "Nhóm Đại lý" || got[0].SubjectID != "zg-1" || len(got[0].Issues) != 1 {
		t.Fatalf("alerts = %+v", got)
	}

	sess := models.ChatSession{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: off.ID, Source: models.ChatSessionSourcePersonalZalo,
		SubjectType: "user", SubjectID: "u1", Status: "summarized", Intents: "[]", Products: "[]", Issues: "[]",
		StartedAt: now, LastActivityAt: now, CreatedAt: now, UpdatedAt: now}
	if err := db.DB.Create(&sess).Error; err != nil {
		t.Fatal(err)
	}
	s.alertIssues(context.Background(), sess, result, map[int]bool{})
	if len(got) != 2 {
		t.Fatal("a channel with issue alerts off was alerted")
	}
}
