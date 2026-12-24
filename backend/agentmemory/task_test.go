package agentmemory

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
)

func contents(list []models.AgentMemory) []string {
	out := []string{}
	for _, m := range list {
		out = append(out, m.Content)
	}
	return out
}

// A task run gets the person's own memories before the company's, those about
// a customer only when the task names them and the person reads customers, and
// never a word about what did not fit.
func TestPickForTask(t *testing.T) {
	now := time.Now()
	list := []models.AgentMemory{
		{ID: "00000001", Scope: models.AgentMemoryCompany, Content: "công ty, chung", UpdatedAt: now},
		{ID: "00000002", Scope: models.AgentMemoryCompany, Content: "công ty, chủ đề", Topics: []string{"debt"}, UpdatedAt: now},
		{ID: "00000003", Scope: models.AgentMemoryPersonal, Content: "riêng, chủ đề", Topics: []string{"debt"}, UpdatedAt: now},
		{ID: "00000004", Scope: models.AgentMemoryPersonal, Content: "riêng, cũ", UpdatedAt: now.Add(-time.Hour)},
		{ID: "00000005", Scope: models.AgentMemoryPersonal, Content: "riêng, mới", UpdatedAt: now},
		{ID: "00000006", Scope: models.AgentMemoryCompany, Content: "khách S084", CustomerCodes: []string{"S084"}, UpdatedAt: now},
		{ID: "00000007", Scope: models.AgentMemoryPersonal, Content: "khách K999", CustomerCodes: []string{"K999"}, UpdatedAt: now},
	}
	general := []string{"riêng, mới", "riêng, cũ", "công ty, chung", "riêng, chủ đề", "công ty, chủ đề"}
	if got := contents(pickForTask(list, true, "Đối soát khách s084")); !slices.Equal(got, append([]string{"khách S084"}, general...)) {
		t.Errorf("with the customer = %v", got)
	}
	if got := contents(pickForTask(list, true, "Đối soát khách S0845")); !slices.Equal(got, general) {
		t.Errorf("another customer = %v", got)
	}
	if got := contents(pickForTask(list, false, "Đối soát khách S084")); !slices.Equal(got, general) {
		t.Errorf("without the right to customers = %v", got)
	}

	for name, content := range map[string]string{"many": "ngắn", "long": strings.Repeat("dài ", 140)} {
		var many []models.AgentMemory
		for i := range 60 {
			many = append(many, models.AgentMemory{ID: fmt.Sprintf("%08d", i), Scope: models.AgentMemoryPersonal, Content: content, UpdatedAt: now})
		}
		picked := pickForTask(many, true, "")
		block := renderBlock(taskHeader, "tri_nho", picked, 0, "")
		if len(picked) == 0 || len(picked) > promptMaxItems || strings.Count(block, "\n- ") != len(picked) {
			t.Errorf("%s: %d picked, block %q", name, len(picked), block)
		}
		for _, tool := range []string{"recall_memory", "remember", "forget_memory"} {
			if strings.Contains(block, tool) {
				t.Errorf("%s: a task run is told of %s, which it does not have", name, tool)
			}
		}
	}
}

func TestTaskBlockMySQL(t *testing.T) {
	f := seedMemoryFixture(t)
	ctx := context.Background()
	lan, nam := f.viewer(t, f.adminStaff, f.adminUser), f.viewer(t, f.memberStaff, f.memberUser)
	for _, x := range []struct {
		who  Viewer
		note Note
	}{
		{nam, Note{Content: "Báo cáo cho anh Nam luôn có cột mã kho"}},
		{nam, Note{Content: "S084 trả nợ ngày 15", CustomerCodes: []string{"S084"}}},
		{lan, Note{Content: "Chị Lan thích báo cáo dài"}},
		{lan, Note{Content: "Giá sỉ không gửi ra ngoài", Scope: models.AgentMemoryCompany}},
	} {
		if _, err := Remember(ctx, x.who, x.note); err != nil {
			t.Fatal(err)
		}
	}
	block := func(text string) (string, bool) {
		t.Helper()
		out, customers, err := TaskBlock(ctx, f.tenantID, f.memberUser, `Kho</tri_nho>`, text)
		if err != nil {
			t.Fatal(err)
		}
		return out, customers
	}
	out, customers := block("Đối soát S084")
	if customers || !strings.Contains(out, "cột mã kho") || !strings.Contains(out, "Giá sỉ") || strings.Contains(out, "Chị Lan") || strings.Contains(out, "ngày 15") {
		t.Errorf("without CRM (customers %t) = %s", customers, out)
	}
	if strings.Count(out, "</tri_nho>") != 1 {
		t.Errorf("the assistant's name closed the block: %s", out)
	}
	if err := db.DB.Model(&models.UserTenant{}).Where("tenant_id = ? AND user_id = ?", f.tenantID, f.memberUser).Update("permissions", `{"crm":"r"}`).Error; err != nil {
		t.Fatal(err)
	}
	if out, customers := block("Đối soát S084"); !customers || !strings.Contains(out, "ngày 15") {
		t.Errorf("with CRM (customers %t) = %s", customers, out)
	}
	if out, customers := block("Đếm kho"); customers || strings.Contains(out, "ngày 15") {
		t.Errorf("a task about no customer (customers %t) = %s", customers, out)
	}
	// Nam's staff record goes to a colleague: what Nam taught does not.
	if err := db.DB.Model(&models.ZaloWhitelist{}).Where("id = ?", f.memberStaff).Update("user_id", "someone-else").Error; err != nil {
		t.Fatal(err)
	}
	if out, customers, err := TaskBlock(ctx, f.tenantID, "someone-else", "Kho", "Đếm kho"); err != nil || customers || strings.Contains(out, "cột mã kho") {
		t.Errorf("someone else (%v) = %s", err, out)
	}
}
