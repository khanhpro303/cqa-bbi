package handlers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

func TestInternalWorkAttachmentsKeepExistingWorkPermissionsMySQL(t *testing.T) {
	database := facebookOAuthTestDatabase(t)
	if err := database.AutoMigrate(&models.CustomerCase{}, &models.InternalWorkAttachment{}); err != nil {
		t.Fatal(err)
	}
	tenant, otherTenant := pkg.NewUUID(), pkg.NewUUID()
	mine, unassigned := pkg.NewUUID(), pkg.NewUUID()
	rows := []models.CustomerCase{
		{ID: mine, TenantID: tenant, AssigneeID: "chau", CaseKind: casework.Kind, Images: "[]"},
		{ID: unassigned, TenantID: tenant, CaseKind: casework.Kind, Images: "[]"},
	}
	if err := database.Create(&rows).Error; err != nil {
		t.Fatal(err)
	}
	item := models.InternalWorkAttachment{
		ID: "0123456789abcdef0123456789abcdef", TenantID: tenant, CaseID: mine, Type: "file", Name: "Bảng giá.xlsx",
		SourceURL: "https://do55.dlfl.me/files/private.xlsx", LocalPath: "private-path.xlsx",
	}
	if err := database.Create(&item).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		database.Where("tenant_id = ?", tenant).Delete(&models.InternalWorkAttachment{})
		database.Where("tenant_id = ?", tenant).Delete(&models.CustomerCase{})
	})

	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set("tenant_id", c.GetHeader("X-Test-Tenant"))
		c.Set("tenant_role", c.GetHeader("X-Test-Role"))
		c.Set("user_id", "chau")
	})
	router.GET("/internal-work/:caseId/attachments", InternalWorkOnly, ListInternalWorkAttachments)
	router.GET("/internal-work/:caseId/attachments/:attachmentId", InternalWorkOnly, GetInternalWorkAttachment)
	request := func(tenantID, role, query string, wantStatus int) string {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/internal-work/"+query, nil)
		req.Header.Set("X-Test-Tenant", tenantID)
		req.Header.Set("X-Test-Role", role)
		res := httptest.NewRecorder()
		router.ServeHTTP(res, req)
		if res.Code != wantStatus {
			t.Fatalf("GET %s as %s = %d, want %d (%s)", query, role, res.Code, wantStatus, res.Body.String())
		}
		return res.Body.String()
	}
	response := request(tenant, "member", mine+"/attachments", http.StatusOK)
	if !strings.Contains(response, item.Name) || !strings.Contains(response, item.ID) || strings.Contains(response, "private") {
		t.Fatalf("unexpected work attachment list: %s", response)
	}
	request(tenant, "member", unassigned+"/attachments", http.StatusNotFound)
	request(otherTenant, "admin", mine+"/attachments/"+item.ID, http.StatusNotFound)
	request(tenant, "admin", unassigned+"/attachments/"+item.ID, http.StatusNotFound)
}

func TestInternalWorkVideoDownloadKeepsPlayableExtension(t *testing.T) {
	video := models.InternalWorkAttachment{Type: "video", Name: "Video khách gửi"}
	if got := workAttachmentDownloadName(video, "tenant/work/hash.mp4"); got != "Video khách gửi.mp4" {
		t.Fatalf("video download name = %q", got)
	}
	video.Name = "clip.webm"
	if got := workAttachmentDownloadName(video, "tenant/work/hash.mp4"); got != "clip.mp4" {
		t.Fatalf("named video download = %q", got)
	}
	file := models.InternalWorkAttachment{Type: "file", Name: "Bảng giá"}
	if got := workAttachmentDownloadName(file, "tenant/work/hash.bin"); got != file.Name {
		t.Fatalf("file download name = %q", got)
	}
}
