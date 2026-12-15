package api

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

func TestInternalWorkBoardRoutesMySQL(t *testing.T) {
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
	tenant, owner, member := pkg.NewUUID(), pkg.NewUUID(), pkg.NewUUID()
	mine, theirs := pkg.NewUUID(), pkg.NewUUID()
	insert := func(row any) {
		t.Helper()
		if err := db.DB.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		for _, row := range []any{&models.InternalWorkBoardRank{}, &models.InternalWorkBoardList{}, &models.ManagedInternalWork{}, &models.CustomerCaseEvent{}, &models.CustomerCase{}, &models.UserTenant{}} {
			db.DB.Where("tenant_id = ?", tenant).Delete(row)
		}
		db.DB.Where("id = ?", tenant).Delete(&models.Tenant{})
		db.DB.Where("id IN ?", []string{owner, member}).Delete(&models.User{})
	})
	insert(&models.Tenant{ID: tenant, Name: "Board routes", Slug: tenant, Settings: "{}"})
	for id, role := range map[string]string{owner: "owner", member: "member"} {
		insert(&models.User{ID: id, Email: id + "@example.test", PasswordHash: "fixture", Name: role})
		insert(&models.UserTenant{UserID: id, TenantID: tenant, Role: role})
	}
	now := time.Now().UTC().Truncate(time.Second)
	for id, assignee := range map[string]string{mine: member, theirs: owner} {
		insert(&models.CustomerCase{ID: id, TenantID: tenant, CaseKind: "internal_work", Source: "internbot", Status: "open",
			Title: "Việc nội bộ", Images: "[]", Type: "staff_request", Severity: "medium", AssigneeID: assignee, Private: true,
			CreatedAt: now, UpdatedAt: now})
	}

	middleware.SetJWTSecret("internal-work-board-testing-secret")
	tokens := map[string]string{}
	for _, id := range []string{owner, member} {
		token, err := middleware.GenerateAccessToken(id, id+"@example.test", false)
		if err != nil {
			t.Fatal(err)
		}
		tokens[id] = token
	}
	router := SetupRouter(&config.Config{RateLimitPerIP: 100})
	request := func(user, method, path, body string, want int) map[string]any {
		t.Helper()
		var reader io.Reader
		if body != "" {
			reader = strings.NewReader(body)
		}
		req := httptest.NewRequest(method, "/api/v1/tenants/"+tenant+path, reader)
		req.Header.Set("Authorization", "Bearer "+tokens[user])
		req.Header.Set("Content-Type", "application/json")
		res := httptest.NewRecorder()
		router.ServeHTTP(res, req)
		if res.Code != want {
			t.Fatalf("%s %s: got %d, want %d: %s", method, path, res.Code, want, res.Body.String())
		}
		var out map[string]any
		_ = json.Unmarshal(res.Body.Bytes(), &out)
		return out
	}

	board := request(member, http.MethodGet, "/managed-internal-work", "", http.StatusOK)
	lists, _ := board["lists"].([]any)
	if len(lists) != 3 || board["can_edit_lists"] != false {
		t.Fatalf("member board = %v", board)
	}
	if items, _ := board["items"].([]any); len(items) != 1 {
		t.Fatalf("member sees %d cards, want only their own", len(items))
	}
	todo := lists[0].(map[string]any)["id"].(string)
	doing := lists[1].(map[string]any)["id"].(string)

	request(member, http.MethodPost, "/internal-work-board/lists", `{"name":"Chờ khách","status":"open"}`, http.StatusForbidden)
	request(member, http.MethodPut, "/internal-work-board/lists/order", `{"list_ids":["`+doing+`","`+todo+`"]}`, http.StatusForbidden)
	created := request(owner, http.MethodPost, "/internal-work-board/lists", `{"name":"Chờ khách","status":"open","color":"purple"}`, http.StatusCreated)
	waiting := created["list"].(map[string]any)["id"].(string)
	request(owner, http.MethodPost, "/internal-work-board/lists", `{"name":"","status":"open"}`, http.StatusBadRequest)
	request(owner, http.MethodPatch, "/internal-work-board/lists/"+waiting, `{"status":"resolved"}`, http.StatusBadRequest)
	request(owner, http.MethodPut, "/internal-work-board/lists/order", `{"list_ids":["`+waiting+`"]}`, http.StatusConflict)
	last := request(owner, http.MethodDelete, "/internal-work-board/lists/"+doing, "", http.StatusConflict)
	if msg, _ := last["message"].(string); !strings.Contains(msg, "ít nhất một cột") {
		t.Fatalf("last list message = %v", last)
	}

	placed := request(member, http.MethodPut, "/internal-work-board/cards/"+mine, `{"list_id":"`+waiting+`","from_status":"open"}`, http.StatusOK)
	ranks, _ := placed["ranks"].([]any)
	if len(ranks) != 1 || ranks[0].(map[string]any)["list_id"] != waiting || ranks[0].(map[string]any)["pinned"] != true || placed["status_changed"] != false {
		t.Fatalf("placement = %v", placed)
	}
	request(member, http.MethodPut, "/internal-work-board/cards/"+theirs, `{"list_id":"`+waiting+`","from_status":"open"}`, http.StatusNotFound)
	request(owner, http.MethodPut, "/internal-work-board/cards/"+theirs, `{"list_id":"`+waiting+`","from_status":"open"}`, http.StatusOK)
	// Another person's card is no anchor for this member.
	request(member, http.MethodPut, "/internal-work-board/cards/"+mine, `{"list_id":"`+waiting+`","before_id":"`+theirs+`","from_status":"open"}`, http.StatusConflict)

	// Older work changes status with the drop, written like the case editor.
	moved := request(member, http.MethodPut, "/internal-work-board/cards/"+mine, `{"list_id":"`+doing+`","from_status":"open"}`, http.StatusOK)
	if moved["status_changed"] != true || moved["item"].(map[string]any)["status"] != "in_progress" {
		t.Fatalf("status move = %v", moved)
	}
	var event models.CustomerCaseEvent
	if err := db.DB.Where("case_id = ? AND kind = ?", mine, "status").Take(&event).Error; err != nil ||
		event.Text != "Mới, chưa xử lý → Đang xử lý" || event.ActorName != "member" {
		t.Fatalf("status event = %+v, %v", event, err)
	}
	stale := request(member, http.MethodPut, "/internal-work-board/cards/"+mine, `{"list_id":"`+todo+`","from_status":"open"}`, http.StatusConflict)
	if stale["error"] != "board_stale" {
		t.Fatalf("stale status move = %v", stale)
	}

	memberBoard := request(member, http.MethodGet, "/managed-internal-work", "", http.StatusOK)
	for _, raw := range memberBoard["placements"].([]any) {
		if raw.(map[string]any)["case_id"] != mine {
			t.Fatalf("member sees ranks of hidden work: %v", memberBoard["placements"])
		}
	}
	ownerBoard := request(owner, http.MethodGet, "/managed-internal-work", "", http.StatusOK)
	seen := map[string]int{}
	for _, raw := range ownerBoard["placements"].([]any) {
		seen[raw.(map[string]any)["case_id"].(string)]++
	}
	if ownerBoard["can_edit_lists"] != true || len(ownerBoard["lists"].([]any)) != 4 || seen[mine] != 2 || seen[theirs] != 1 {
		t.Fatalf("owner board = %v", ownerBoard)
	}

	due := now.Add(24 * time.Hour)
	insert(&models.ManagedInternalWork{CaseID: mine, TenantID: tenant, BatchID: pkg.NewUUID(), CreatorUserID: owner, DueAt: &due})
	workList := request(owner, http.MethodGet, "/internal-work", "", http.StatusOK)
	if items, _ := workList["data"].([]any); len(items) != 2 {
		t.Fatalf("expected two visible work items: %v", workList)
	} else {
		for _, raw := range items {
			work := raw.(map[string]any)
			if got := work["due_at"]; (work["id"] == mine && got != due.Format(time.RFC3339)) ||
				(work["id"] == theirs && got != nil) {
				t.Errorf("wrong list deadline: %v", work)
			}
		}
	}
}
