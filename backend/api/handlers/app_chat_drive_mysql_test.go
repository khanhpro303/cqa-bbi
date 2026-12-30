package handlers

import (
	"bytes"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// The in-app chat answers from the company's Google Drive notes, with those
// the member may read when they ask.
func TestAppChatSearchesDriveMySQL(t *testing.T) {
	f := newAppChatFixture(t)
	tables := []any{&models.KnowledgeAccessTag{}, &models.DriveKnowledgeSource{}, &models.DriveKnowledgeFile{}, &models.DriveKnowledgeChunk{}, &models.InternalWorkStaffProfile{}}
	if err := db.DB.AutoMigrate(append(tables, &models.GoogleIdentity{})...); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, table := range tables {
			db.DB.Where("tenant_id = ?", f.tenant).Delete(table)
		}
	})
	create := func(row any) {
		t.Helper()
		if err := db.DB.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	offered := func(m *appChatMember) bool {
		return slices.Contains(appChatToolList(m.must(http.MethodGet, "", nil, http.StatusOK)), agents.ToolSearchDrive)
	}
	buyer := f.member(t, "Lan", "member", `{"knowledge":"r"}`)
	other := f.member(t, "Minh", "member", `{}`) // no permission of any page
	create(&models.InternalWorkStaffProfile{TenantID: f.tenant, UserID: buyer.id, Department: "Mua hàng"})
	if offered(buyer) {
		t.Error("offered without a folder")
	}

	create(&models.DriveKnowledgeSource{TenantID: f.tenant, Enabled: true, MaxFileKB: 1024})
	create(&[]models.KnowledgeAccessTag{
		{TenantID: f.tenant, Tag: "noi-bo", Audience: models.AccessInternal},
		{TenantID: f.tenant, Tag: "mua-hang", Audience: models.AccessDepartment, Departments: models.KnowledgeTagList{"mua hàng"}},
	})
	now := time.Now()
	for id, tag := range map[string]string{"qcvn": "noi-bo", "gia": "mua-hang"} {
		title, text := "Quy chuẩn mũ bảo hiểm (QCVN 2-2021)", "Bắt buộc áp dụng từ 01/01/2024"
		if id == "gia" {
			title, text = "Giá nhập", "BH-05 nhập 1 triệu"
		}
		create(&models.DriveKnowledgeFile{TenantID: f.tenant, FileID: id, Name: title + ".md", Title: title, MD5: "a", TagsMD5: "a", LoadedMD5: "a",
			Version: id, ModifiedAt: now, AccessTags: models.KnowledgeTagList{tag}, LiveTags: models.KnowledgeTagList{tag}, LoadedAt: &now, ChunkCount: 1})
		create(&models.DriveKnowledgeChunk{ID: pkg.NewUUID(), TenantID: f.tenant, FileID: id, Version: id, Content: text, CreatedAt: now})
	}
	if !offered(buyer) || !offered(other) {
		t.Error("a member is not offered the notes")
	}

	var got string
	search := func(m *appChatMember, args gin.H) string {
		t.Helper()
		got = ""
		_, answer, _ := m.ask(gin.H{"text": "Quy chuẩn mũ bảo hiểm?"}, toolOnce(&got, agents.ToolSearchDrive, args))
		if answer["status"] != "done" {
			t.Errorf("answer = %v", answer)
		}
		return got
	}
	if text := search(other, gin.H{"query": "quy chuẩn mũ bảo hiểm qcvn 2-2021"}); !strings.Contains(text, "01/01/2024") || !strings.Contains(text, "/d/qcvn/") || strings.Contains(text, "chỉ một số người") {
		t.Errorf("a note for all staff = %s", text)
	}
	// The other store sends the model here when it does not have the answer.
	buyer.ask(gin.H{"text": "Quy chuẩn?"}, toolOnce(&got, agents.ToolSearchDrive, gin.H{"query": "quy chuẩn"}))
	told := ""
	for _, spec := range f.seen[0].Tools {
		if spec.Name == knowledgeMCPToolName {
			told = spec.Description
		}
	}
	if strings.Count(told, agents.ToolSearchDrive) != 1 {
		t.Errorf("search_knowledge says %q", told)
	}
	buyer.ask(gin.H{"text": "Quy chuẩn?"}, toolOnce(&got, knowledgeMCPToolName, gin.H{"query": "quy chuẩn"}))
	if !strings.Contains(got, `"passages"`) || !strings.HasSuffix(got, strings.TrimSpace(appChatDriveToo(nil))) {
		t.Errorf("search_knowledge answers %s", got)
	}

	if text := search(buyer, gin.H{"query": "giá nhập", "exact": "BH-05"}); !strings.Contains(text, "1 triệu") || !strings.Contains(text, "chỉ một số người") {
		t.Errorf("a note of the member's department = %s", text)
	}
	for _, args := range []gin.H{{"query": "giá nhập BH-05"}, {"note_id": "gia"}} {
		if text := search(other, args); strings.Contains(text, "triệu") || strings.Contains(text, "/d/gia/") || strings.Contains(text, "người giao việc") {
			t.Errorf("%v of another department = %s", args, text)
		}
	}
	if chat := f.seen; strings.Contains(fmt.Sprint(chat), "1 triệu") {
		t.Error("the model reads another department's note")
	}
	// Company documents, as those of search_knowledge: the web stays open.
	if !agents.AppChatKeepsWeb(agents.ToolSearchDrive) {
		t.Error("reading a note closes the web")
	}

	// The vault's own files are read with the tool of whoever may train it.
	trainer := f.member(t, "Hoa", "member", `{"second_brain":"rw"}`)
	for id, path := range map[string]string{"memory0001": "MEMORY.md", "memory0002": "001-Kho/MEMORY.md"} {
		create(&models.DriveKnowledgeFile{TenantID: f.tenant, FileID: id, Name: "MEMORY.md", Path: path, MD5: "a", ModifiedAt: now})
	}
	var logged bytes.Buffer
	was := log.Writer()
	log.SetOutput(&logged)
	defer log.SetOutput(was)
	for _, id := range []string{"MEMORY.md", "memory0001", "https://drive.google.com/file/d/memory0001/view"} {
		if text := search(trainer, gin.H{"note_id": id}); !strings.Contains(text, `"rule_file"`) || !strings.Contains(text, "file=MEMORY") {
			t.Errorf("a trainer opens %s: %s", id, text)
		}
		if text := search(other, gin.H{"note_id": id}); !strings.Contains(text, `"not_found"`) || strings.Contains(text, agents.ToolSecondBrainRead) {
			t.Errorf("someone else opens %s: %s", id, text)
		}
	}
	if text := search(trainer, gin.H{"note_id": "memory0002"}); !strings.Contains(text, `"not_found"`) {
		t.Errorf("a note of that name in another folder: %s", text)
	}
	log.SetOutput(was)
	if text := logged.String(); strings.Count(text, "search_drive failed: rule_file") != 3 || strings.Count(text, "search_drive failed: not_found") != 4 {
		t.Errorf("logged %s", text)
	}

	// Someone who changed departments, or a folder that was disconnected.
	if err := db.DB.Model(&models.InternalWorkStaffProfile{}).Where("tenant_id = ? AND user_id = ?", f.tenant, buyer.id).Update("department", "Kho").Error; err != nil {
		t.Fatal(err)
	}
	if text := search(buyer, gin.H{"note_id": "gia"}); strings.Contains(text, "triệu") {
		t.Errorf("after leaving the department = %s", text)
	}
	if err := db.DB.Model(&models.DriveKnowledgeSource{}).Where("tenant_id = ?", f.tenant).Update("enabled", false).Error; err != nil {
		t.Fatal(err)
	}
	if offered(buyer) {
		t.Error("offered after the folder was disconnected")
	}
}
