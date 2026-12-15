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
	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

func TestComplaintKanbanRoutesMySQL(t *testing.T) {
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

	tenant, otherTenant := pkg.NewUUID(), pkg.NewUUID()
	owner, editor, reader := pkg.NewUUID(), pkg.NewUUID(), pkg.NewUUID()
	complaint, work, foreignCase := pkg.NewUUID(), pkg.NewUUID(), pkg.NewUUID()
	channel, otherChannel, whitelist := pkg.NewUUID(), pkg.NewUUID(), pkg.NewUUID()
	const assigneeAvatar = "https://avatar.example.test/staff.png"
	insert := func(row any) {
		t.Helper()
		if err := db.DB.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		for _, row := range []any{&models.InternalWorkBoardRank{}, &models.InternalWorkBoardList{}, &models.CustomerCaseEvent{}, &models.CustomerCase{}, &models.ZaloWhitelist{}, &models.Channel{}, &models.UserTenant{}} {
			db.DB.Where("tenant_id IN ?", []string{tenant, otherTenant}).Delete(row)
		}
		db.DB.Where("id IN ?", []string{tenant, otherTenant}).Delete(&models.Tenant{})
		db.DB.Where("id IN ?", []string{owner, editor, reader}).Delete(&models.User{})
	})

	insert(&models.Tenant{ID: tenant, Name: "Complaint board", Slug: tenant, Settings: "{}"})
	insert(&models.Tenant{ID: otherTenant, Name: "Other tenant", Slug: otherTenant, Settings: "{}"})
	middleware.SetJWTSecret("complaint-kanban-testing-secret")
	tokens := map[string]string{}
	for _, user := range []struct{ id, name, role, permissions string }{
		{owner, "Chủ sở hữu", "owner", "{}"},
		{editor, "Nhân viên xử lý", "member", `{"cases":"rw"}`},
		{reader, "Nhân viên xem", "member", `{"cases":"r"}`},
	} {
		email := user.id + "@example.test"
		insert(&models.User{ID: user.id, Email: email, PasswordHash: "fixture", Name: user.name})
		insert(&models.UserTenant{UserID: user.id, TenantID: tenant, Role: user.role, Permissions: user.permissions})
		token, err := middleware.GenerateAccessToken(user.id, email, false)
		if err != nil {
			t.Fatal(err)
		}
		tokens[user.id] = token
	}

	now := time.Now().UTC().Truncate(time.Second)
	insert(&models.Channel{ID: channel, TenantID: tenant, Name: "Zalo OA", ChannelType: "zalo_oa", CredentialsEncrypted: []byte("fixture"), Metadata: "{}"})
	insert(&models.Channel{ID: otherChannel, TenantID: otherTenant, Name: "Other OA", ChannelType: "zalo_oa", CredentialsEncrypted: []byte("fixture"), Metadata: "{}"})
	insert(&models.ZaloWhitelist{ID: whitelist, TenantID: tenant, ChannelID: channel, UserID: editor, ZaloUserID: "staff", Avatar: assigneeAvatar, Status: "active"})
	insert(&models.ZaloWhitelist{ID: pkg.NewUUID(), TenantID: otherTenant, ChannelID: otherChannel, UserID: editor, Avatar: "https://avatar.example.test/other.png", Status: "active", UpdatedAt: now.Add(time.Hour)})
	insert(&models.CustomerCase{ID: complaint, TenantID: tenant, CaseKind: "complaint", Status: "open", Title: "Giao thiếu hàng",
		ChannelID: channel, AssigneeWhitelistID: whitelist, AssigneeZaloID: "staff", AssigneeName: "Nhân viên xử lý",
		Images: `[{"image_id":"proof-1","description":"Ảnh kiện hàng"}]`, Evidence: "Bằng chứng chi tiết",
		CustomerUpdate: "Nội dung nhắn khách", CreatedAt: now, UpdatedAt: now})
	insert(&models.CustomerCase{ID: work, TenantID: tenant, CaseKind: "internal_work", Status: "open", Title: "Việc nội bộ",
		Images: "[]", AssigneeID: editor, CreatedAt: now, UpdatedAt: now})
	insert(&models.CustomerCase{ID: foreignCase, TenantID: otherTenant, CaseKind: "complaint", Status: "open", Title: "Khiếu nại ở đơn vị khác",
		Images: "[]", CreatedAt: now, UpdatedAt: now})

	router := SetupRouter(&config.Config{RateLimitPerIP: 100})
	request := func(user, method, path, body string, want int, output any) {
		t.Helper()
		var input io.Reader
		if body != "" {
			input = strings.NewReader(body)
		}
		req := httptest.NewRequest(method, "/api/v1/tenants/"+tenant+path, input)
		req.Header.Set("Authorization", "Bearer "+tokens[user])
		req.Header.Set("Content-Type", "application/json")
		res := httptest.NewRecorder()
		router.ServeHTTP(res, req)
		if res.Code != want {
			t.Fatalf("%s %s: got %d, want %d: %s", method, path, res.Code, want, res.Body.String())
		}
		if output != nil {
			if err := json.Unmarshal(res.Body.Bytes(), output); err != nil {
				t.Fatal(err)
			}
		}
	}

	const base = "/customer-cases/board"
	var board struct {
		Data         []map[string]any
		Lists        []models.InternalWorkBoardList
		Placements   []casework.BoardRank
		CanEditLists bool `json:"can_edit_lists"`
	}
	request(reader, http.MethodGet, base, "", http.StatusOK, &board)
	if board.CanEditLists || len(board.Data) != 1 || board.Data[0]["id"] != complaint ||
		board.Data[0]["attachment_count"] != float64(1) || board.Data[0]["assignee_avatar"] != assigneeAvatar {
		t.Fatalf("complaint board = %+v", board)
	}
	for _, key := range []string{"images", "evidence", "customer_update", "resolution", "assignee_whitelist_id", "assignee_zalo_id"} {
		if _, ok := board.Data[0][key]; ok {
			t.Errorf("complaint card payload includes %q", key)
		}
	}
	if len(board.Lists) != 3 || board.Lists[0].Name != "Mới" || board.Lists[1].Name != "Đang xử lý" || board.Lists[2].Name != "Đã xử lý" {
		t.Fatalf("complaint columns = %+v", board.Lists)
	}
	todo, doing := board.Lists[0].ID, board.Lists[1].ID

	var workBoard struct {
		Lists []models.InternalWorkBoardList
		Items []map[string]any
	}
	request(owner, http.MethodGet, "/managed-internal-work", "", http.StatusOK, &workBoard)
	if len(workBoard.Lists) != 3 || workBoard.Lists[0].ID == todo || workBoard.Lists[0].Name != "Cần làm" {
		t.Fatalf("internal work columns = %+v", workBoard.Lists)
	}
	if len(workBoard.Items) != 1 || workBoard.Items[0]["id"] != work || workBoard.Items[0]["assignee_avatar"] != assigneeAvatar {
		t.Fatalf("internal work cards = %+v", workBoard.Items)
	}

	addList := `{"name":"Chờ khách","status":"open","color":"purple"}`
	request(editor, http.MethodPost, base+"/lists", addList, http.StatusForbidden, nil)
	request(owner, http.MethodPost, base+"/lists", addList, http.StatusCreated, nil)
	request(owner, http.MethodDelete, base+"/lists/"+workBoard.Lists[0].ID, "", http.StatusNotFound, nil)
	drop := `{"list_id":"` + doing + `","before_id":"","from_status":"open"}`
	request(reader, http.MethodPut, base+"/cards/"+complaint, drop, http.StatusForbidden, nil)
	request(editor, http.MethodPut, base+"/cards/"+work, drop, http.StatusNotFound, nil)
	request(editor, http.MethodPut, base+"/cards/"+foreignCase, drop, http.StatusNotFound, nil)
	request(editor, http.MethodPut, base+"/cards/"+complaint, `{"list_id":"`+workBoard.Lists[1].ID+`","from_status":"open"}`, http.StatusConflict, nil)
	request(editor, http.MethodPut, base+"/cards/"+complaint, `{"list_id":"`+doing+`","before_id":"`+work+`","from_status":"open"}`, http.StatusConflict, nil)

	var events int64
	if err := db.DB.Model(&models.CustomerCaseEvent{}).Where("case_id = ? AND kind = ?", complaint, "status").Count(&events).Error; err != nil || events != 0 {
		t.Fatalf("rejected moves wrote %d status events: %v", events, err)
	}
	var moved struct {
		casework.BoardMoveResult
		Item struct {
			casework.ManagedWorkView
			AssigneeAvatar string `json:"assignee_avatar"`
		} `json:"item"`
	}
	request(editor, http.MethodPut, base+"/cards/"+complaint, drop, http.StatusOK, &moved)
	if !moved.StatusChanged || moved.Item.Status != "in_progress" || moved.Item.AttachmentCount != 1 || moved.Item.AssigneeAvatar != assigneeAvatar ||
		len(moved.Ranks) != 1 || moved.Ranks[0].ListID != doing || !moved.Ranks[0].Pinned {
		t.Fatalf("moved complaint = %+v", moved)
	}
	request(reader, http.MethodGet, base, "", http.StatusOK, &board)
	if len(board.Data) != 1 || board.Data[0]["status"] != "in_progress" ||
		len(board.Placements) != 1 || board.Placements[0].CaseID != complaint || board.Placements[0].ListID != doing {
		t.Fatalf("reloaded complaint board = %+v", board)
	}
	var statusEvent models.CustomerCaseEvent
	if err := db.DB.Where("case_id = ? AND kind = ?", complaint, "status").Take(&statusEvent).Error; err != nil ||
		statusEvent.Text != "Mới, chưa xử lý → Đang xử lý" || statusEvent.ActorName != "Nhân viên xử lý" {
		t.Fatalf("complaint status event = %+v, %v", statusEvent, err)
	}

	caseURL := "/customer-cases/" + complaint
	deadline := now.Add(48 * time.Hour)
	deadlineJSON := `{"complaint_due_at":"` + deadline.Format(time.RFC3339) + `"}`
	request(reader, http.MethodPatch, caseURL, deadlineJSON, http.StatusForbidden, nil)
	request(editor, http.MethodPatch, caseURL, `{"complaint_due_at":"invalid"}`, http.StatusBadRequest, nil)
	request(editor, http.MethodPatch, caseURL, deadlineJSON, http.StatusOK, nil)
	var detail struct {
		Case models.CustomerCase
	}
	request(reader, http.MethodGet, caseURL, "", http.StatusOK, &detail)
	if detail.Case.ComplaintDueAt == nil || !detail.Case.ComplaintDueAt.Equal(deadline) {
		t.Fatalf("complaint detail deadline = %v", detail.Case.ComplaintDueAt)
	}
	request(reader, http.MethodGet, base, "", http.StatusOK, &board)
	if board.Data[0]["complaint_due_at"] != deadline.Format(time.RFC3339) {
		t.Fatalf("complaint board deadline = %v", board.Data[0]["complaint_due_at"])
	}
	var cleared struct {
		Case models.CustomerCase
	}
	request(editor, http.MethodPatch, caseURL, `{"complaint_due_at":""}`, http.StatusOK, &cleared)
	if cleared.Case.ID != complaint || cleared.Case.ComplaintDueAt != nil {
		t.Fatalf("cleared deadline response = %+v", cleared.Case)
	}
	board.Data = nil
	request(reader, http.MethodGet, base, "", http.StatusOK, &board)
	if _, exists := board.Data[0]["complaint_due_at"]; exists {
		t.Fatalf("cleared deadline remains on card: %v", board.Data[0])
	}

	retiredCase := pkg.NewUUID()
	insert(&models.CustomerCase{ID: retiredCase, TenantID: tenant, CaseKind: "complaint", Status: "open",
		Title: "Khiếu nại từ kênh đã xóa", Images: "[]", ChannelID: pkg.NewUUID(), AssigneeZaloID: "staff",
		CreatedAt: now.Add(time.Minute), UpdatedAt: now.Add(time.Minute)})
	board.Data = nil
	request(reader, http.MethodGet, base, "", http.StatusOK, &board)
	if len(board.Data) != 2 || board.Data[0]["assignee_avatar"] != assigneeAvatar ||
		board.Data[1]["id"] != retiredCase || board.Data[1]["assignee_avatar"] != nil {
		t.Fatalf("complaint board with a retired source = %+v", board.Data)
	}
}
