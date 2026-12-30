package chatmemory

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/gorm"
)

func TestDeleteChatProfileMySQL(t *testing.T) {
	connectTestMySQL(t)
	ctx := context.Background()
	tenant, otherTenant, channel := pkg.NewUUID(), pkg.NewUUID(), pkg.NewUUID()
	cleanDeletionTestTenants(t, tenant, otherTenant)
	now := time.Now().Truncate(time.Millisecond)
	session := deletionTestSession(tenant, channel, "user", "profile-subject", now)
	profile := deletionTestProfile(tenant, channel, "user", session.SubjectID, "KH01")
	other := deletionTestProfile(otherTenant, channel, "user", session.SubjectID, "KH01")
	createDeletionTestRows(t, &session, &profile, &other)

	if err := DeleteProfile(ctx, otherTenant, profile.ID); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("other tenant delete returned %v, want not found", err)
	}
	assertDeletionTestRow(t, profile, profile.ID, true)
	if err := DeleteProfile(ctx, tenant, profile.ID); err != nil {
		t.Fatal(err)
	}
	assertDeletionTestRow(t, profile, profile.ID, false)
	assertDeletionTestRow(t, other, other.ID, true)
	assertDeletionTestRow(t, session, session.ID, true)
}

func TestDeleteChatSessionScopesAndCasesMySQL(t *testing.T) {
	connectTestMySQL(t)
	ctx := context.Background()
	tenant, otherTenant, channel := pkg.NewUUID(), pkg.NewUUID(), pkg.NewUUID()
	cleanDeletionTestTenants(t, tenant, otherTenant)
	now := time.Now().Truncate(time.Millisecond)
	session := deletionTestSession(tenant, channel, "group", "single-code-group", now)
	session.CustomerCode = "KH01"
	open := deletionTestSession(tenant, channel, "group", session.SubjectID, now.Add(time.Minute))
	open.Status = "open"
	prior := deletionTestProfile(tenant, channel, "group", session.SubjectID, "KH01")
	inherited := deletionTestProfile(tenant, pkg.NewUUID(), "group", "recreated-group", "KH01")
	matchingUser := deletionTestProfile(tenant, channel, "user", "user", "KH01")
	unrelated := deletionTestProfile(tenant, channel, "group", "other-code-group", "KH02")
	other := deletionTestProfile(otherTenant, channel, "group", session.SubjectID, "KH01")

	shared := deletionTestSession(tenant, channel, "group", "shared-group", now)
	shared.Source, shared.CustomerCodes = models.ChatSessionSourceInternbot, []string{"KH01", "KH02"}
	sharedPrevious := deletionTestSession(tenant, channel, "group", shared.SubjectID, now.Add(-time.Hour))
	sharedPrevious.Source, sharedPrevious.CustomerCodes = shared.Source, []string{"KH01", "KH03"}
	sharedProfile := deletionTestProfile(tenant, channel, "group", shared.SubjectID, "")
	sharedProfile.CustomerCodes = shared.CustomerCodes
	sharedElsewhere := deletionTestProfile(tenant, channel, "group", "other-shared-group", "")
	sharedElsewhere.CustomerCodes = shared.CustomerCodes

	reportedCase := models.CustomerCase{
		ID: pkg.NewUUID(), TenantID: tenant, OpenedSessionID: session.ID, Source: "summary",
		Detail: session.Summary, Title: "A separate complaint title", Status: "in_progress",
		Images: "[]", CreatedAt: now, UpdatedAt: now,
	}
	event := models.CustomerCaseEvent{
		ID: pkg.NewUUID(), TenantID: tenant, CaseID: reportedCase.ID, SessionID: session.ID, Actor: "summary",
		Text: reportedCase.Title + "\n" + session.Summary + "\nComplaint evidence", Images: "[]", CreatedAt: now,
	}
	staffNote := models.CustomerCaseEvent{
		ID: pkg.NewUUID(), TenantID: tenant, CaseID: reportedCase.ID, Actor: "staff",
		Text: "Staff is handling the case.", Images: "[]", CreatedAt: now,
	}
	createDeletionTestRows(t, &session, &open, &prior, &inherited, &matchingUser, &unrelated, &other,
		&shared, &sharedPrevious, &sharedProfile, &sharedElsewhere, &reportedCase, &event, &staffNote)

	if _, _, err := DeleteClosedSession(ctx, otherTenant, session.ID, false); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("other tenant delete returned %v, want not found", err)
	}
	if _, _, err := DeleteClosedSession(ctx, tenant, open.ID, false); !errors.Is(err, ErrSessionNotDeletable) {
		t.Fatalf("open session delete returned %v, want not deletable", err)
	}
	receipt, pending, err := DeleteClosedSession(ctx, tenant, session.ID, false)
	if err != nil || receipt == "" || pending {
		t.Fatalf("delete result = %q, %t, %v", receipt, pending, err)
	}
	assertDeletionTestRow(t, session, session.ID, false)
	assertDeletionTestRow(t, open, open.ID, true)
	assertDeletionTestRow(t, prior, prior.ID, false)
	assertDeletionTestRow(t, inherited, inherited.ID, false)
	for _, profile := range []models.ChatCustomerProfile{matchingUser, unrelated, other, sharedProfile, sharedElsewhere} {
		assertDeletionTestRow(t, profile, profile.ID, true)
	}

	if err := db.DB.First(&reportedCase, "id = ?", reportedCase.ID).Error; err != nil {
		t.Fatal(err)
	}
	if reportedCase.OpenedSessionID != "" || reportedCase.Detail != "" || reportedCase.Status != "in_progress" {
		t.Fatalf("linked complaint = %+v", reportedCase)
	}
	if err := db.DB.First(&event, "id = ?", event.ID).Error; err != nil {
		t.Fatal(err)
	}
	if event.SessionID != "" || strings.Contains(event.Text, session.Summary) || !strings.Contains(event.Text, "Complaint evidence") {
		t.Fatalf("linked event = %+v", event)
	}
	assertDeletionTestRow(t, staffNote, staffNote.ID, true)

	if _, _, err := DeleteClosedSession(ctx, tenant, sharedPrevious.ID, false); err != nil {
		t.Fatal(err)
	}
	assertDeletionTestRow(t, sharedProfile, sharedProfile.ID, true)
	if _, _, err := DeleteClosedSession(ctx, tenant, shared.ID, false); err != nil {
		t.Fatal(err)
	}
	assertDeletionTestRow(t, sharedProfile, sharedProfile.ID, false)
	assertDeletionTestRow(t, sharedElsewhere, sharedElsewhere.ID, true)
}

func TestDeleteUnpublishedChatSessionPreservesProfileMySQL(t *testing.T) {
	connectTestMySQL(t)
	ctx := context.Background()
	tenant, channel := pkg.NewUUID(), pkg.NewUUID()
	cleanDeletionTestTenants(t, tenant)
	now := time.Now().Truncate(time.Millisecond)
	profile := deletionTestProfile(tenant, channel, "user", "existing-customer", "KH01")
	createDeletionTestRows(t, &profile)

	for _, status := range []string{"failed", "skipped"} {
		t.Run(status, func(t *testing.T) {
			session := deletionTestSession(tenant, channel, "user", profile.SubjectID, now)
			session.Status, session.Summary, session.SummarizedAt = status, "", nil
			createDeletionTestRows(t, &session)
			receipt, pending, err := DeleteClosedSession(ctx, tenant, session.ID, true)
			if err != nil || receipt == "" || pending {
				t.Fatalf("delete result = %q, %t, %v", receipt, pending, err)
			}
			assertDeletionTestRow(t, session, session.ID, false)
			assertDeletionTestRow(t, profile, profile.ID, true)
			if revision, err := profileRevision(db.DB, tenant); err != nil || revision != 0 {
				t.Fatalf("profile revision = %d, %v; want 0", revision, err)
			}
		})
	}
}

func TestDeleteChatSessionPersonalBoundaryMySQL(t *testing.T) {
	connectTestMySQL(t)
	ctx := context.Background()
	tenant, channel := pkg.NewUUID(), pkg.NewUUID()
	cleanDeletionTestTenants(t, tenant)
	start := time.Now().Add(-3 * time.Hour).Truncate(time.Millisecond)
	previous := deletionTestSession(tenant, channel, "user", "personal-subject", start)
	previous.Source = models.ChatSessionSourcePersonalZalo
	previous.Status = "open"
	removed := deletionTestSession(tenant, channel, "user", previous.SubjectID, start.Add(5*time.Minute))
	removed.Source = previous.Source
	removed.Status, removed.Summary, removed.SummarizedAt = "skipped", "", nil
	createDeletionTestRows(t, &previous, &removed)

	_, beforeEnd, err := personalTranscriptWindow(ctx, &previous)
	if err != nil || !beforeEnd.Equal(removed.StartedAt.Add(-time.Millisecond)) {
		t.Fatalf("original transcript end = %v, %v", beforeEnd, err)
	}
	if _, _, err := DeleteClosedSession(ctx, tenant, removed.ID, false); err != nil {
		t.Fatal(err)
	}
	_, afterEnd, err := personalTranscriptWindow(ctx, &previous)
	if err != nil || !afterEnd.Equal(beforeEnd) {
		t.Fatalf("transcript end after delete = %v, %v; want %v", afterEnd, err, beforeEnd)
	}

	turn := PersonalTurn{TenantID: tenant, ChannelID: channel, Source: previous.Source,
		ThreadType: "user", ThreadID: previous.SubjectID, AgentType: "public", At: removed.LastActivityAt}
	if err := touchPersonalSession(ctx, turn); err != nil {
		t.Fatal(err)
	}
	var count int64
	if err := db.DB.Model(&models.ChatSession{}).Where("tenant_id = ?", tenant).Count(&count).Error; err != nil || count != 1 {
		t.Fatalf("personal replay left %d sessions, error %v", count, err)
	}
	// This turn is within the open session's usual inactivity window, but
	// cannot be appended across the deleted session boundary.
	turn.At = removed.LastActivityAt.Add(time.Minute)
	if err := touchPersonalSession(ctx, turn); err != nil {
		t.Fatal(err)
	}
	if err := db.DB.Model(&models.ChatSession{}).Where("tenant_id = ?", tenant).Count(&count).Error; err != nil || count != 2 {
		t.Fatalf("new turn left %d sessions, error %v", count, err)
	}
}

func TestDeleteChatSessionOAReplayAndVectorRetryMySQL(t *testing.T) {
	connectTestMySQL(t)
	ctx := context.Background()
	tenant, channel := pkg.NewUUID(), pkg.NewUUID()
	cleanDeletionTestTenants(t, tenant)
	start := time.Now().Add(-3 * time.Hour).Truncate(time.Millisecond)
	createDeletionTestRows(t,
		&models.Tenant{ID: tenant, Name: "Deletion test", Slug: "deletion-" + tenant[:8], Settings: "{}"},
		&models.Channel{ID: channel, TenantID: tenant, ChannelType: "zalo_oa", Name: "OA", CredentialsEncrypted: []byte("unused"), Metadata: "{}"},
	)
	turn := Turn{TenantID: tenant, ChannelID: channel, SessionID: pkg.NewUUID(), ZaloUserID: "oa-deleted-user"}
	msg := recordedMessage{ExternalID: "original", SenderType: "customer", Content: "Raw conversation evidence.", SentAt: start}
	if err := record(ctx, turn, msg, true); err != nil {
		t.Fatal(err)
	}
	var original models.Message
	if err := db.DB.First(&original, "tenant_id = ? AND external_message_id = ?", tenant, msg.ExternalID).Error; err != nil {
		t.Fatal(err)
	}
	// A failed rerun retains the previous publication and any indexed copy.
	profile := deletionTestProfile(tenant, channel, "user", turn.ZaloUserID, "KH01")
	createDeletionTestRows(t, &profile)
	if err := db.DB.Model(&models.ChatSession{}).Where("id = ?", turn.SessionID).
		UpdateColumns(map[string]any{"status": "failed", "summary": "Deleted session summary", "summarized_at": start}).Error; err != nil {
		t.Fatal(err)
	}
	receipt, pending, err := DeleteClosedSession(ctx, tenant, turn.SessionID, true)
	if err != nil || !pending {
		t.Fatalf("delete pending = %t, %v", pending, err)
	}
	assertDeletionTestRow(t, models.ChatSession{}, turn.SessionID, false)
	assertDeletionTestRow(t, original, original.ID, true)
	assertDeletionTestRow(t, profile, profile.ID, false)

	if err := record(ctx, turn, msg, true); err != nil {
		t.Fatal(err)
	}
	assertDeletionTestRow(t, models.ChatSession{}, turn.SessionID, false)
	var messages int64
	if err := db.DB.Model(&models.Message{}).Where("tenant_id = ? AND external_message_id = ?", tenant, msg.ExternalID).
		Count(&messages).Error; err != nil || messages != 1 {
		t.Fatalf("raw message count after replay = %d, %v", messages, err)
	}

	index := &deletionTestIndex{fail: true}
	svc := &Service{index: index}
	svc.deletePendingVectors(ctx)
	var queued models.ChatSessionDeletion
	if err := db.DB.First(&queued, "deletion_key = ?", receipt).Error; err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(index.deleted, []string{turn.SessionID}) || queued.VectorRetryAt == nil ||
		!queued.VectorRetryAt.After(time.Now()) || queued.VectorID != turn.SessionID {
		t.Fatalf("first delete calls = %v, receipt = %+v", index.deleted, queued)
	}
	if err := db.DB.Model(&queued).UpdateColumn("vector_retry_at", start).Error; err != nil {
		t.Fatal(err)
	}
	index.fail = false
	svc.deletePendingVectors(ctx)
	queued = models.ChatSessionDeletion{}
	if err := db.DB.First(&queued, "deletion_key = ?", receipt).Error; err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(index.deleted, []string{turn.SessionID, turn.SessionID}) ||
		queued.Key != receipt || queued.VectorRetryAt != nil || queued.VectorID != "" {
		t.Fatalf("retried delete calls = %v, receipt = %+v", index.deleted, queued)
	}
}

type deletionTestIndex struct {
	fakeIndex
	fail bool
}

func (i *deletionTestIndex) Delete(ctx context.Context, ids []string) error {
	if err := i.fakeIndex.Delete(ctx, ids); err != nil {
		return err
	}
	if i.fail {
		return errors.New("vector index temporarily unavailable")
	}
	return nil
}

func deletionTestSession(tenant, channel, subjectType, subjectID string, start time.Time) models.ChatSession {
	return models.ChatSession{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: channel, SubjectType: subjectType,
		SubjectID: subjectID, StartedAt: start, LastActivityAt: start.Add(time.Minute), Status: "summarized",
		AgentType: "public", Summary: "A summary that should be removed.", SummarizedAt: &start,
		Intents: "[]", Issues: "[]", Products: "[]", CreatedAt: start, UpdatedAt: start}
}

func deletionTestProfile(tenant, channel, subjectType, subjectID, code string) models.ChatCustomerProfile {
	return models.ChatCustomerProfile{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: channel, SubjectType: subjectType,
		SubjectID: subjectID, CustomerCode: code, Profile: "{}", Card: "Learned from the chat."}
}

func createDeletionTestRows(t *testing.T, rows ...any) {
	t.Helper()
	for _, row := range rows {
		if err := db.DB.Create(row).Error; err != nil {
			t.Fatalf("create %T: %v", row, err)
		}
	}
}

func assertDeletionTestRow(t *testing.T, model any, id string, exists bool) {
	t.Helper()
	var count int64
	if err := db.DB.Model(model).Where("id = ?", id).Count(&count).Error; err != nil {
		t.Fatal(err)
	}
	want := int64(0)
	if exists {
		want = 1
	}
	if count != want {
		t.Fatalf("row %T %s count = %d, want %d", model, id, count, want)
	}
}

func cleanDeletionTestTenants(t *testing.T, tenants ...string) {
	t.Helper()
	database := db.DB
	t.Cleanup(func() {
		for _, model := range []any{
			&models.ChatCustomerProfile{}, &models.ChatSession{}, &models.ChatMemoryRevision{},
			&models.ChatSessionDeletion{}, &models.CustomerCaseEvent{}, &models.CustomerCase{},
			&models.Message{}, &models.Conversation{}, &models.Channel{},
		} {
			if err := database.Where("tenant_id IN ?", tenants).Delete(model).Error; err != nil {
				t.Errorf("cleanup %T: %v", model, err)
			}
		}
		if err := database.Where("id IN ?", tenants).Delete(&models.Tenant{}).Error; err != nil {
			t.Errorf("cleanup test tenant: %v", err)
		}
	})
}
