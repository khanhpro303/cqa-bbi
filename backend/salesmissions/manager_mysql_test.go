package salesmissions

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/agenttask"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// A person in charge who has assistants of their own gets both in one chat. An
// "ok" that may be for an assistant never allows a price: the question then
// says that the answer needs its code. Everyone else answers as before.
func TestQuestionNeedsTheCodeAfterAnAssistantWroteMySQL(t *testing.T) {
	dsn := os.Getenv("CQA_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("CQA_TEST_MYSQL_DSN not set")
	}
	saved, savedOA := db.DB, sendOAText
	if err := db.Connect(dsn, false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.DB, sendOAText = saved, savedOA })
	if err := db.AutoMigrate(); err != nil {
		t.Fatal(err)
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	at := time.Now().UTC()
	ago := func(d time.Duration) *time.Time { past := at.Add(-d); return &past }
	soon := at.Add(time.Minute)
	for name, c := range map[string]struct {
		wrote  *models.AgentTaskNotice // what the assistant told them
		status string                  // the task of it, at its run 1
		code   bool                    // the answer needs the code
		theirs bool                    // without it, the answer is the assistant's
	}{
		"no assistant":                        {},
		"it waits for an answer":              {&models.AgentTaskNotice{Status: agenttask.WaitingHuman, SentAt: ago(30 * time.Hour)}, agenttask.WaitingHuman, true, true},
		"it was answered on the page":         {&models.AgentTaskNotice{Status: agenttask.WaitingHuman, SentAt: ago(time.Hour)}, agenttask.Queued, true, false},
		"it asked, but not by message":        {&models.AgentTaskNotice{Status: agenttask.WaitingHuman}, agenttask.WaitingHuman, true, false},
		"its held question is no more":        {&models.AgentTaskNotice{Status: agenttask.WaitingHuman, NextAt: ago(time.Minute)}, agenttask.Queued, false, false},
		"its question is on the way":          {&models.AgentTaskNotice{Status: agenttask.WaitingHuman, NextAt: &soon}, agenttask.WaitingHuman, true, false},
		"its work ended just now":             {&models.AgentTaskNotice{Status: agenttask.Succeeded, SentAt: ago(time.Hour)}, agenttask.Succeeded, true, false},
		"its work ended yesterday":            {&models.AgentTaskNotice{Status: agenttask.Succeeded, SentAt: ago(30 * time.Hour)}, agenttask.Succeeded, false, false},
		"it asked yesterday, answered by now": {&models.AgentTaskNotice{Status: agenttask.WaitingHuman, SentAt: ago(30 * time.Hour)}, agenttask.Queued, false, false},
	} {
		t.Run(name, func(t *testing.T) {
			tenant, channel, person := pkg.NewUUID(), pkg.NewUUID(), pkg.NewUUID()
			t.Cleanup(func() {
				for _, m := range []any{&models.SalesMissionQuestion{}, &models.SalesMissionEvent{}, &models.SalesMission{}, &models.ZaloWhitelist{}, &models.Channel{},
					&models.AssistantChat{}, &models.AgentTaskNotice{}, &models.AgentTask{}} {
					db.DB.Unscoped().Where("tenant_id = ?", tenant).Delete(m)
				}
				db.DB.Where("id = ?", tenant).Delete(&models.Tenant{})
			})
			must(db.DB.Create(&models.Tenant{ID: tenant, Name: "t", Slug: "nv-" + tenant[:8], Settings: "{}", CreatedAt: at, UpdatedAt: at}).Error)
			must(db.DB.Create(&models.Channel{ID: channel, TenantID: tenant, ChannelType: "zalo_oa", Name: "BBI", ExternalID: "oa-" + tenant[:8], CredentialsEncrypted: []byte("x"),
				Metadata: "{}", IsActive: true, CreatedAt: at, UpdatedAt: at}).Error)
			must(db.DB.Create(&models.ZaloWhitelist{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: channel, UserID: person, ZaloUserID: "10001", Status: "active", CreatedAt: at, UpdatedAt: at}).Error)
			m := models.SalesMission{ID: pkg.NewUUID(), TenantID: tenant, Title: "Xả FF800", CustomerCode: "S084", SKU: "FF800", Unit: "Cái", Quantity: 10, WholeLot: true, LotMode: LotSKU,
				OpeningPrice: 1_700_000, FloorPrice: 1_500_000, CurrentOffer: 1_700_000, Status: StatusActive, CloseMode: CloseCustomerConfirm, CreatedBy: person, CreatedAt: at, UpdatedAt: at}
			must(db.DB.Create(&m).Error)
			if c.wrote != nil {
				chat := models.AssistantChat{ID: pkg.NewUUID(), TenantID: tenant, UserID: person, ChannelID: channel, SenderID: "10001", ConfirmedAt: &at, CreatedAt: at}
				must(db.DB.Create(&chat).Error)
				task := models.AgentTask{ID: pkg.NewUUID(), TenantID: tenant, AssignerKind: "user", AssignerID: person, CreatedBy: person, OwnerUserID: person, AgentID: "a", Title: "Đếm kho", Goal: "x",
					Status: c.status, Runs: 1, CreatedAt: at, UpdatedAt: at}
				task.RootID = task.ID
				must(db.DB.Create(&task).Error)
				c.wrote.TaskID, c.wrote.Runs, c.wrote.TenantID, c.wrote.ChatID, c.wrote.CreatedAt = task.ID, 1, tenant, chat.ID, at
				must(db.DB.Create(c.wrote).Error)
			}

			var text string
			sendOAText = func(_ context.Context, _ models.Channel, _, _, sent string) error { text = sent; return nil }
			if asked, err := Ask(t.Context(), tenant, m.ID, AskInput{Question: "**Bán** không?", Price: 1_450_000}); err != nil || asked.Code != "asked" {
				t.Fatalf("ask = %+v, %v", asked, err)
			}
			var q models.SalesMissionQuestion
			must(db.DB.Take(&q, "mission_id = ?", m.ID).Error)
			if !strings.Contains(text, "Bán không?") || strings.Contains(text, "ghi mã "+q.Code) != c.code || q.NeedsCode != c.code {
				t.Errorf("needs the code: %v; the question reads %q", q.NeedsCode, text)
			}
			status := func() string {
				t.Helper()
				must(db.DB.Take(&q, "id = ?", q.ID).Error)
				return q.Status
			}
			r := HandleManagerReply(t.Context(), tenant, person, "ok", Chat{})
			if !c.code {
				if !r.Handled || status() != QuestionAnswered || q.ApprovedPrice != q.Price {
					t.Errorf("a plain ok = %+v, question %s at %v", r, q.Status, q.ApprovedPrice)
				}
				return
			}
			if r.Handled == c.theirs || r.Handled && !strings.Contains(r.Ack, q.Code) || status() != QuestionPending {
				t.Errorf("an ok without the code = %+v, question %s", r, q.Status)
			}
			if r := HandleManagerReply(t.Context(), tenant, person, q.Code+" ok", Chat{}); !r.Handled || status() != QuestionAnswered || q.ApprovedPrice != q.Price {
				t.Errorf("an ok with the code = %+v, question %s at %v", r, q.Status, q.ApprovedPrice)
			}
		})
	}
}
