package casework_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/gorm"
)

func TestInternalWorkBoardListsAndPlacementMySQL(t *testing.T) {
	connectMySQL(t)
	if err := db.DB.AutoMigrate(&models.User{}, &models.Tenant{}, &models.UserTenant{}, &models.ManagedInternalWork{},
		&models.InternalWorkStaffProfile{}, &models.InternalWorkBoardList{}, &models.InternalWorkBoardCard{}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	tenant, owner, member := pkg.NewUUID(), pkg.NewUUID(), pkg.NewUUID()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		for _, row := range []any{&models.InternalWorkBoardCard{}, &models.InternalWorkBoardList{}, &models.CustomerCase{}, &models.UserTenant{}} {
			db.DB.Where("tenant_id = ?", tenant).Delete(row)
		}
		db.DB.Where("id = ?", tenant).Delete(&models.Tenant{})
		db.DB.Where("id IN ?", []string{owner, member}).Delete(&models.User{})
	})
	must(db.DB.Create(&models.Tenant{ID: tenant, Name: "Bảng việc", Slug: "board-" + tenant, Settings: "{}"}).Error)
	for id, role := range map[string]string{owner: "owner", member: "member"} {
		must(db.DB.Create(&models.User{ID: id, Name: role, Email: id + "@example.test"}).Error)
		must(db.DB.Create(&models.UserTenant{TenantID: tenant, UserID: id, Role: role}).Error)
	}
	// Work recorded by Internbot (no managed row). Two cards share a creation
	// time, as cards of one batch do, so the first drop between them must
	// spread the list.
	created := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	work := func(id, status, assignee string, at time.Time) {
		must(db.DB.Create(&models.CustomerCase{ID: id, TenantID: tenant, CaseKind: casework.Kind, Title: "Việc " + id[:4],
			Status: status, Type: "staff_request", Severity: "medium", Source: "internbot", Images: "[]",
			AssigneeID: assignee, Private: true, CreatedAt: at, UpdatedAt: at}).Error)
	}
	a, b, c, d := "aaaa"+pkg.NewUUID()[4:], "bbbb"+pkg.NewUUID()[4:], "cccc"+pkg.NewUUID()[4:], "dddd"+pkg.NewUUID()[4:]
	work(a, "open", member, created)
	work(b, "open", owner, created)
	work(c, "open", owner, created.Add(time.Hour))
	work(d, "in_progress", owner, created)

	lists, err := casework.ListBoardLists(ctx, tenant)
	must(err)
	again, err := casework.ListBoardLists(ctx, tenant)
	must(err)
	if len(lists) != 3 || len(again) != 3 || lists[0].Status != "open" || lists[1].Status != "in_progress" || lists[2].Status != "resolved" || lists[0].ID != again[0].ID {
		t.Fatalf("default lists = %+v / %+v", lists, again)
	}
	todo, doing, done := lists[0], lists[1], lists[2]

	str := func(s string) *string { return &s }
	if _, err := casework.CreateBoardList(ctx, casework.BoardListInput{TenantID: tenant, UserID: owner, Name: str("   "), Status: str("open")}); !errors.Is(err, casework.ErrManagedInvalid) {
		t.Fatalf("blank name error = %v", err)
	}
	if _, err := casework.CreateBoardList(ctx, casework.BoardListInput{TenantID: tenant, UserID: owner, Name: str("Chờ"), Status: str("waiting")}); !errors.Is(err, casework.ErrManagedInvalid) {
		t.Fatalf("unknown status error = %v", err)
	}
	waiting, err := casework.CreateBoardList(ctx, casework.BoardListInput{TenantID: tenant, UserID: owner, Name: str("  Chờ   khách  "), Status: str("open"), Color: str("blue")})
	must(err)
	cancelled, err := casework.CreateBoardList(ctx, casework.BoardListInput{TenantID: tenant, UserID: owner, Name: str("Đã huỷ"), Status: str("cancelled")})
	must(err)
	if waiting.Name != "Chờ khách" || waiting.Color != "blue" || waiting.Position != 3 || cancelled.Color != "slate" {
		t.Fatalf("created lists = %+v %+v", waiting, cancelled)
	}
	if _, err := casework.UpdateBoardList(ctx, casework.BoardListInput{TenantID: tenant, ListID: waiting.ID, Status: str("in_progress")}); !errors.Is(err, casework.ErrManagedInvalid) {
		t.Fatalf("status change error = %v", err)
	}
	renamed, err := casework.UpdateBoardList(ctx, casework.BoardListInput{TenantID: tenant, ListID: waiting.ID, Name: str("Chờ khách phản hồi"), Color: str("purple")})
	must(err)
	if renamed.Name != "Chờ khách phản hồi" || renamed.Color != "purple" || renamed.Status != "open" {
		t.Fatalf("renamed list = %+v", renamed)
	}
	if _, err := casework.ReorderBoardLists(ctx, tenant, []string{todo.ID, doing.ID}); !errors.Is(err, casework.ErrBoardStale) {
		t.Fatalf("partial reorder error = %v", err)
	}
	ordered, err := casework.ReorderBoardLists(ctx, tenant, []string{waiting.ID, todo.ID, doing.ID, done.ID, cancelled.ID})
	must(err)
	if ordered[0].ID != waiting.ID || ordered[1].ID != todo.ID {
		t.Fatalf("reordered lists = %+v", ordered)
	}

	place := func(user, caseID, listID, prev, next string) (casework.BoardPlacement, bool, error) {
		return casework.PlaceBoardCard(ctx, casework.BoardPlaceInput{TenantID: tenant, UserID: user, CaseID: caseID, ListID: listID, PrevID: prev, NextID: next})
	}
	// The first open list is now "Chờ khách phản hồi", so unplaced open work shows there.
	if _, _, err := place(owner, a, doing.ID, "", ""); !errors.Is(err, casework.ErrBoardStatusMismatch) {
		t.Fatalf("status mismatch error = %v", err)
	}
	if _, _, err := place(member, b, waiting.ID, "", ""); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("member placing someone else's work error = %v", err)
	}
	if _, _, err := place(owner, c, todo.ID, a, ""); !errors.Is(err, casework.ErrBoardStale) {
		t.Fatalf("neighbour from another list error = %v", err)
	}
	placed, renumbered, err := place(owner, c, waiting.ID, a, b)
	must(err)
	if !renumbered || placed.ListID != waiting.ID || placed.Position != 1536 {
		t.Fatalf("tie placement = %+v renumbered=%v", placed, renumbered)
	}
	var rows []models.InternalWorkBoardCard
	must(db.DB.Where("tenant_id = ?", tenant).Order("position").Find(&rows).Error)
	if len(rows) != 3 || rows[0].CaseID != a || rows[1].CaseID != c || rows[2].CaseID != b {
		t.Fatalf("placements after spread = %+v", rows)
	}
	// The assignee may move their own card; placing it at the top needs no spread.
	top, renumbered, err := place(member, a, todo.ID, "", "")
	must(err)
	if renumbered || top.ListID != todo.ID {
		t.Fatalf("member placement = %+v renumbered=%v", top, renumbered)
	}

	// A bot status change moves the card to the first list of its new status
	// without touching the placement; neighbours are judged by that rule.
	must(db.DB.Model(&models.CustomerCase{}).Where("id = ?", c).Update("status", "in_progress").Error)
	below, _, err := place(owner, b, waiting.ID, "", "")
	must(err)
	must(db.DB.Model(&models.CustomerCase{}).Where("id = ?", b).Update("status", "in_progress").Error)
	if _, _, err := place(owner, d, doing.ID, c, b); !errors.Is(err, casework.ErrBoardStale) {
		t.Fatalf("neighbours in the wrong order error = %v", err)
	}
	between, renumbered, err := place(owner, d, doing.ID, b, c)
	must(err)
	if renumbered || between.ListID != doing.ID {
		t.Fatalf("placing between cards that moved by status = %+v renumbered=%v", between, renumbered)
	}
	if below.ListID != waiting.ID {
		t.Fatalf("placement = %+v", below)
	}

	if err := casework.DeleteBoardList(ctx, tenant, doing.ID); !errors.Is(err, casework.ErrBoardLastList) {
		t.Fatalf("delete last in-progress list error = %v", err)
	}
	must(casework.DeleteBoardList(ctx, tenant, cancelled.ID))
	must(casework.DeleteBoardList(ctx, tenant, todo.ID))
	var left int64
	must(db.DB.Model(&models.InternalWorkBoardCard{}).Where("tenant_id = ? AND list_id = ?", tenant, todo.ID).Count(&left).Error)
	final, err := casework.ListBoardLists(ctx, tenant)
	must(err)
	if left != 0 || len(final) != 3 || final[0].ID != waiting.ID {
		t.Fatalf("after delete: %d placements left, lists %+v", left, final)
	}
	if err := casework.DeleteBoardList(ctx, tenant, waiting.ID); !errors.Is(err, casework.ErrBoardLastList) {
		t.Fatalf("delete last open list error = %v", err)
	}
}
