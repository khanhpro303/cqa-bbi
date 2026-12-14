package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/gorm"
)

func TestPermanentCaseDeletionMySQL(t *testing.T) {
	dsn := os.Getenv("CQA_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("CQA_TEST_MYSQL_DSN not set")
	}
	previousDB := db.DB
	t.Cleanup(func() { db.DB = previousDB })
	if err := db.Connect(dsn, true); err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(); err != nil {
		t.Fatal(err)
	}
	tenant, otherTenant, owner, reader, deleter := pkg.NewUUID(), pkg.NewUUID(), pkg.NewUUID(), pkg.NewUUID(), pkg.NewUUID()
	complaint, otherComplaint, work, sibling := pkg.NewUUID(), pkg.NewUUID(), pkg.NewUUID(), pkg.NewUUID()
	deletedWhileEditing, deletedAfterMove, legacyWork := pkg.NewUUID(), pkg.NewUUID(), pkg.NewUUID()
	complaintList, workList := pkg.NewUUID(), pkg.NewUUID()
	exclusive, shared, batch, schedule := pkg.NewUUID(), pkg.NewUUID(), pkg.NewUUID(), pkg.NewUUID()
	group, siblingSchedule, sharedDelivery := pkg.NewUUID(), pkg.NewUUID(), pkg.NewUUID()
	file := tenant + "/" + pkg.NewUUID() + "/document.pdf"
	now := time.Now().UTC()

	insert := func(row any) {
		t.Helper()
		if err := db.DB.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	count := func(row any, want int64, query string, args ...any) {
		t.Helper()
		var got int64
		if err := db.DB.Model(row).Where(query, args...).Count(&got).Error; err != nil || want != got {
			t.Fatalf("%T %s: got %d, want %d, error %v", row, query, got, want, err)
		}
	}
	t.Cleanup(func() {
		for _, model := range []any{&models.InternalWorkBoardRank{}, &models.InternalWorkBoardList{}, &models.InternalWorkReminderDelivery{},
			&models.InternalWorkReminderSchedule{}, &models.InternalWorkAttachment{}, &models.InternalWorkAttachmentDeletion{},
			&models.ManagedInternalWork{}, &models.InternalWorkManagerReport{}, &models.InternalWorkBatch{},
			&models.CustomerCaseEvent{}, &models.CustomerCase{}, &models.ActivityLog{}, &models.UserTenant{}} {
			db.DB.Where("tenant_id IN ?", []string{tenant, otherTenant}).Delete(model)
		}
		db.DB.Where("id IN ?", []string{tenant, otherTenant}).Delete(&models.Tenant{})
		db.DB.Where("id IN ?", []string{owner, reader, deleter}).Delete(&models.User{})
	})
	for _, id := range []string{tenant, otherTenant} {
		insert(&models.Tenant{ID: id, Name: "Deletion test", Slug: id, Settings: "{}"})
	}
	insert(&models.User{ID: owner, Email: owner + "@example.test", PasswordHash: "fixture", Name: "Owner"})
	insert(&models.User{ID: reader, Email: reader + "@example.test", PasswordHash: "fixture", Name: "Editor"})
	insert(&models.User{ID: deleter, Email: deleter + "@example.test", PasswordHash: "fixture", Name: "Deleter"})
	insert(&models.UserTenant{UserID: owner, TenantID: tenant, Role: "owner"})
	insert(&models.UserTenant{UserID: owner, TenantID: otherTenant, Role: "admin"})
	insert(&models.UserTenant{UserID: reader, TenantID: tenant, Role: "member", Permissions: `{"cases":"rw"}`})
	insert(&models.UserTenant{UserID: deleter, TenantID: tenant, Role: "member", Permissions: `{"cases":"rd"}`})
	for _, id := range []string{complaint, otherComplaint, deletedWhileEditing} {
		insert(&models.CustomerCase{ID: id, TenantID: tenant, CaseKind: "complaint", Title: "Complaint", Status: "resolved", Images: "[]"})
	}
	insert(&models.CustomerCase{ID: deletedAfterMove, TenantID: tenant, CaseKind: "complaint", Title: "Moving complaint", Status: "open", Images: "[]"})
	insert(&models.CustomerCase{ID: legacyWork, TenantID: tenant, CaseKind: "internal_work", WorkSource: "internbot",
		Title: "Moving legacy work", AssigneeID: reader, Status: "open", Images: "[]"})
	for id, kind := range map[string]string{complaintList: "complaint", workList: "internal_work"} {
		insert(&models.InternalWorkBoardList{ID: id, TenantID: tenant, CaseKind: kind, Name: "In progress", Status: "in_progress", Color: "blue"})
	}
	for _, id := range []string{work, sibling} {
		insert(&models.CustomerCase{ID: id, TenantID: tenant, CaseKind: "internal_work", WorkSource: "dong_nghiep",
			Title: "Work", AssigneeID: reader, Status: "open", Images: "[]"})
	}
	for id, kind := range map[string]string{complaint: "complaint", work: "internal_work", sibling: "internal_work"} {
		insert(&models.CustomerCaseEvent{ID: pkg.NewUUID(), TenantID: tenant, CaseID: id, Kind: "opened", Actor: "staff", Images: "[]"})
		insert(&models.InternalWorkBoardRank{TenantID: tenant, CaseKind: kind, CaseID: id, ListID: pkg.NewUUID()})
	}
	insert(&models.CustomerCaseAlert{ID: pkg.NewUUID(), TenantID: tenant, CaseID: complaint, Kind: "created", Status: "sent"})
	insert(&models.CaseMessageLink{ID: pkg.NewUUID(), ScopeKey: pkg.NewUUID(), CaseID: complaint})
	for _, id := range []string{shared, exclusive} {
		insert(&models.CustomerImageFile{ID: id, TenantID: tenant, ChannelID: pkg.NewUUID(), SenderID: "customer", MediaType: "image/jpeg", Data: []byte("fixture")})
		insert(&models.CustomerCaseImageLink{CaseID: complaint, ImageID: id})
	}
	insert(&models.CustomerCaseImageLink{CaseID: otherComplaint, ImageID: shared})
	insert(&models.InternalWorkBatch{ID: batch, TenantID: tenant, CreatorUserID: owner, IdempotencyKey: batch, Title: "Work batch"})
	for _, id := range []string{work, sibling} {
		insert(&models.ManagedInternalWork{CaseID: id, TenantID: tenant, BatchID: batch, CreatorUserID: owner, DeliveryGroupID: group})
		insert(&models.InternalWorkAttachment{ID: pkg.NewUUID()[:32], TenantID: tenant, CaseID: id, LocalPath: file, Type: "file"})
	}
	insert(&models.InternalWorkMessageLink{ID: pkg.NewUUID(), TenantID: tenant, CaseID: work, ChannelID: pkg.NewUUID(), ThreadType: "user", ThreadID: "staff", MessageID: "test"})
	insert(&models.InternalWorkReminderSchedule{ID: schedule, TenantID: tenant, CaseID: work, Kind: "reminder", NextRunAt: &now})
	insert(&models.InternalWorkReminderDelivery{ID: pkg.NewUUID(), TenantID: tenant, CaseID: work, ScheduleID: schedule, OccurrenceKey: "fixture:" + work, Status: "pending"})
	insert(&models.InternalWorkReminderSchedule{ID: siblingSchedule, TenantID: tenant, CaseID: sibling, Kind: "assigned", NextRunAt: &now})
	insert(&models.InternalWorkReminderDelivery{ID: sharedDelivery, TenantID: tenant, CaseID: work, ScheduleID: schedule,
		OccurrenceKey: batch + ":group-media:fixture", Status: "sent"})
	report := &models.InternalWorkManagerReport{ID: pkg.NewUUID(), TenantID: tenant, BatchID: batch, Kind: "progress",
		CreatorUserID: owner, Changes: `[{"case_id":"` + work + `","note":"delete this"},{"case_id":"` + sibling + `","note":"keep this"}]`,
		NextRunAt: &now}
	insert(report)

	middleware.SetJWTSecret("permanent-case-deletion-testing-secret")
	router := SetupRouter(&config.Config{RateLimitPerIP: 100})
	request := func(user, scope, method, path string, want int, bodies ...string) {
		t.Helper()
		token, err := middleware.GenerateAccessToken(user, user+"@example.test", false)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(method, "/api/v1/tenants/"+scope+path, strings.NewReader(strings.Join(bodies, "")))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		res := httptest.NewRecorder()
		router.ServeHTTP(res, req)
		if res.Code != want {
			t.Fatalf("%s %s: got %d, want %d: %s", method, path, res.Code, want, res.Body.String())
		}
	}

	request(reader, tenant, http.MethodDelete, "/customer-cases/"+complaint, http.StatusForbidden)
	request(reader, tenant, http.MethodDelete, "/internal-work/"+work, http.StatusForbidden)
	request(deleter, tenant, http.MethodDelete, "/customer-cases/"+work, http.StatusNotFound)
	request(owner, tenant, http.MethodDelete, "/internal-work/"+complaint, http.StatusNotFound)
	request(owner, otherTenant, http.MethodDelete, "/customer-cases/"+complaint, http.StatusNotFound)

	request(reader, tenant, http.MethodPatch, "/customer-cases/"+complaint, http.StatusOK, `{"title":"Edited complaint"}`)
	count(&models.ActivityLog{}, 1, "tenant_id = ? AND resource_id = ? AND detail = ?", tenant, complaint, "Edited complaint")
	request(deleter, tenant, http.MethodDelete, "/customer-cases/"+complaint, http.StatusNoContent)
	count(&models.ActivityLog{}, 1, "tenant_id = ? AND resource_id = ? AND detail = ?", tenant, complaint, "")
	request(owner, tenant, http.MethodGet, "/customer-cases/"+complaint, http.StatusNotFound)
	request(owner, tenant, http.MethodDelete, "/customer-cases/"+complaint, http.StatusNotFound)
	count(&models.CustomerCase{}, 0, "id = ?", complaint)
	count(&models.CustomerCaseEvent{}, 0, "case_id = ?", complaint)
	count(&models.CustomerCaseAlert{}, 0, "case_id = ?", complaint)
	count(&models.CaseMessageLink{}, 0, "case_id = ?", complaint)
	count(&models.CustomerCaseImageLink{}, 0, "case_id = ?", complaint)
	count(&models.CustomerImageFile{}, 0, "id = ?", exclusive)
	count(&models.CustomerImageFile{}, 1, "id = ?", shared)
	count(&models.CustomerCaseImageLink{}, 1, "case_id = ? AND image_id = ?", otherComplaint, shared)
	count(&models.InternalWorkBoardRank{}, 0, "case_id = ?", complaint)

	request(owner, tenant, http.MethodDelete, "/internal-work/"+work, http.StatusNoContent)
	request(owner, tenant, http.MethodGet, "/internal-work/"+work, http.StatusNotFound)
	for _, model := range []any{&models.CustomerCaseEvent{}, &models.InternalWorkBoardRank{}, &models.ManagedInternalWork{},
		&models.InternalWorkReminderDelivery{}, &models.InternalWorkReminderSchedule{}, &models.InternalWorkAttachment{},
		&models.InternalWorkMessageLink{}} {
		count(model, 0, "case_id = ?", work)
	}
	count(&models.CustomerCase{}, 1, "id = ?", sibling)
	count(&models.InternalWorkReminderDelivery{}, 1, "id = ? AND case_id = ? AND schedule_id = ?", sharedDelivery, sibling, siblingSchedule)
	count(&models.InternalWorkAttachment{}, 1, "case_id = ?", sibling)
	count(&models.InternalWorkAttachmentDeletion{}, 0, "local_path = ?", file)
	count(&models.InternalWorkBatch{}, 1, "id = ?", batch)
	count(&models.InternalWorkManagerReport{}, 1, "batch_id = ? AND changes LIKE ? AND changes NOT LIKE ?", batch, "%keep this%", "%delete this%")

	request(owner, tenant, http.MethodDelete, "/internal-work/"+sibling, http.StatusNoContent)
	count(&models.InternalWorkAttachmentDeletion{}, 1, "local_path = ?", file)
	count(&models.InternalWorkReminderDelivery{}, 0, "id = ?", sharedDelivery)
	count(&models.InternalWorkBatch{}, 0, "id = ?", batch)
	count(&models.InternalWorkManagerReport{}, 0, "batch_id = ?", batch)

	// Interrupt PATCH after its initial snapshot and the board move after
	// it commits but before its handler responds.
	const callback = "test:delete-during-case-requests"
	deleted := make(map[string]bool)
	if err := db.DB.Callback().Query().After("gorm:query").Register(callback, func(query *gorm.DB) {
		record, ok := query.Statement.Dest.(*models.CustomerCase)
		if !ok || deleted[record.ID] {
			return
		}
		if record.ID == deletedWhileEditing || (record.ID == deletedAfterMove && record.Status == "in_progress") {
			deleted[record.ID] = true
			if err := casework.DeleteCase(context.Background(), tenant, record.ID, "complaint"); err != nil {
				t.Errorf("delete during request: %v", err)
			}
		}
	}); err != nil {
		t.Fatal(err)
	}
	defer db.DB.Callback().Query().Remove(callback)
	request(reader, tenant, http.MethodPatch, "/customer-cases/"+deletedWhileEditing, http.StatusNotFound, `{"note":"must not be saved"}`)
	if !deleted[deletedWhileEditing] {
		t.Fatal("did not exercise delete before edit")
	}
	count(&models.CustomerCaseEvent{}, 0, "case_id = ?", deletedWhileEditing)
	count(&models.ActivityLog{}, 0, "tenant_id = ? AND resource_id = ?", tenant, deletedWhileEditing)

	moveTo := func(list string) string { return `{"list_id":"` + list + `","from_status":"open"}` }
	request(reader, tenant, http.MethodPut, "/customer-cases/board/cards/"+deletedAfterMove, http.StatusOK, moveTo(complaintList))
	if !deleted[deletedAfterMove] {
		t.Fatal("did not exercise delete after a committed board move")
	}
	count(&models.CustomerCase{}, 0, "id = ?", deletedAfterMove)
	count(&models.ActivityLog{}, 1, "tenant_id = ? AND resource_id = ? AND detail = ?", tenant, deletedAfterMove, "")

	request(reader, tenant, http.MethodPut, "/internal-work-board/cards/"+legacyWork, http.StatusOK, moveTo(workList))
	count(&models.ActivityLog{}, 1, "tenant_id = ? AND resource_id = ? AND detail = ?", tenant, legacyWork, "Moving legacy work")
	request(owner, tenant, http.MethodDelete, "/internal-work/"+legacyWork, http.StatusNoContent)
	count(&models.ActivityLog{}, 1, "tenant_id = ? AND resource_id = ? AND detail = ?", tenant, legacyWork, "")
}
