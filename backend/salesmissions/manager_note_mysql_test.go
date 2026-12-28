package salesmissions

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// "Ok lưu 4821" answers a note draft, however it is worded and whatever became
// of the draft: it never allows a price. Every other answer does as before.
func TestAnswerToANoteDraftAllowsNoPriceMySQL(t *testing.T) {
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
	tenant, channel, person := pkg.NewUUID(), pkg.NewUUID(), pkg.NewUUID()
	t.Cleanup(func() {
		for _, m := range []any{&models.SalesMissionQuestion{}, &models.SalesMissionEvent{}, &models.SalesMission{}, &models.ZaloWhitelist{}, &models.Channel{}, &models.DriveNoteDraft{}} {
			db.DB.Unscoped().Where("tenant_id = ?", tenant).Delete(m)
		}
		db.DB.Where("id = ?", tenant).Delete(&models.Tenant{})
	})
	must(db.DB.Create(&models.Tenant{ID: tenant, Name: "t", Slug: "nd-" + tenant[:8], Settings: "{}", CreatedAt: at, UpdatedAt: at}).Error)
	must(db.DB.Create(&models.Channel{ID: channel, TenantID: tenant, ChannelType: "zalo_oa", Name: "BBI", ExternalID: "oa-" + tenant[:8], CredentialsEncrypted: []byte("x"),
		Metadata: "{}", IsActive: true, CreatedAt: at, UpdatedAt: at}).Error)
	must(db.DB.Create(&models.ZaloWhitelist{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: channel, UserID: person, ZaloUserID: "10001", Status: "active", CreatedAt: at, UpdatedAt: at}).Error)
	mission := models.SalesMission{ID: pkg.NewUUID(), TenantID: tenant, Title: "Xả FF800", CustomerCode: "S084", SKU: "FF800", Unit: "Cái", Quantity: 10, WholeLot: true, LotMode: LotSKU,
		OpeningPrice: 1_700_000, FloorPrice: 1_500_000, CurrentOffer: 1_700_000, Status: StatusActive, CloseMode: CloseCustomerConfirm, CreatedBy: person, CreatedAt: at, UpdatedAt: at}
	must(db.DB.Create(&mission).Error)
	sendOAText = func(context.Context, models.Channel, string, string, string) error { return nil }
	if asked, err := Ask(t.Context(), tenant, mission.ID, AskInput{Question: "Bán không?", Price: 1_450_000}); err != nil || asked.Code != "asked" {
		t.Fatalf("ask = %+v, %v", asked, err)
	}
	var q models.SalesMissionQuestion
	must(db.DB.Take(&q, "mission_id = ?", mission.ID).Error)
	none := models.KnowledgeTagList{}
	draft := models.DriveNoteDraft{ID: pkg.NewUUID(), TenantID: tenant, UserID: person, Code: "4821", TagsBefore: none, Tags: none, Done: none, Skipped: none,
		ExpiresAt: at.Add(time.Hour), CreatedAt: at, UpdatedAt: at}
	must(db.DB.Create(&draft).Error)

	// say answers with text while the draft is in status, and puts all back.
	say := func(status, text string) (reply ManagerReply, allowed bool) {
		t.Helper()
		must(db.DB.Model(&draft).Update("status", status).Error)
		reply = HandleManagerReply(t.Context(), tenant, person, text)
		now := q
		must(db.DB.Take(&now, "id = ?", q.ID).Error)
		must(db.DB.Save(&q).Error)
		must(db.DB.Save(&mission).Error)
		return reply, now.ApprovedPrice > 0
	}
	for _, status := range []string{models.NoteDraft, models.NoteSaving, models.NoteSaved, models.NoteReplaced, models.NoteExpired, models.NoteFailed} {
		for _, text := range []string{"Ok lưu 4821", "Ok rồi lưu 4821", "Được rồi, lưu lại 4821 nhé", "Duyệt, LƯU4821", "ok lưu 4821 rồi báo anh", "Ok lưu 4821\nkhoan đã", "đồng ý giá đó\nLƯU 4821"} {
			if reply, allowed := say(status, text); allowed || reply.Handled {
				t.Errorf("%q while the draft is %s: allowed %v, %+v", text, status, allowed, reply)
			}
		}
	}
	// The "ok" after the note was saved does not either, and is told why.
	must(db.DB.Model(&draft).Update("status", models.NoteDraft).Error)
	HandleManagerReply(t.Context(), tenant, person, "LƯU 4821")
	after := q
	reply := HandleManagerReply(t.Context(), tenant, person, "ok cảm ơn em")
	must(db.DB.Take(&after, "id = ?", q.ID).Error)
	if after.ApprovedPrice > 0 || !strings.Contains(reply.Ack, "Nhắn lại kèm mã") {
		t.Errorf("a later ok: %v, %+v", after.ApprovedPrice, reply)
	}
	must(db.DB.Save(&q).Error)
	// A mistyped code, while a draft waits.
	if reply, allowed := say(models.NoteDraft, "Ok lưu 4812"); allowed || reply.Handled {
		t.Errorf("a mistyped code: allowed %v, %+v", allowed, reply)
	}
	for _, text := range []string{"ok", "ok 4821", "ok, lưu ý giao trước 2027", q.Code + " ok"} {
		if reply, allowed := say(models.NoteDraft, text); !allowed || strings.Contains(reply.Ack, noteNotSaved) {
			t.Errorf("%q: allowed %v, %+v", text, allowed, reply)
		}
	}
	// Both in one message: the price has its code, the note is still to be saved.
	if reply, allowed := say(models.NoteDraft, q.Code+" đồng ý\nLƯU 4821"); !allowed || !strings.Contains(reply.Ack, noteNotSaved) {
		t.Errorf("both answers: allowed %v, %+v", allowed, reply)
	}
	// Somebody else's draft, or none, changes nothing.
	must(db.DB.Model(&draft).Update("user_id", "someone").Error)
	if _, allowed := say(models.NoteDraft, "Ok lưu 4821"); !allowed {
		t.Error("the draft of someone else holds back an answer")
	}
}
