package casework_test

import (
	"context"
	"errors"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/gorm"
)

func TestInternalWorkBoardListsAndMovesMySQL(t *testing.T) {
	connectMySQL(t)
	if err := db.DB.AutoMigrate(&models.User{}, &models.Tenant{}, &models.UserTenant{}, &models.Channel{}, &models.ZaloWhitelist{},
		&models.InternalWorkStaffProfile{}, &models.InternalWorkAssignmentGrant{}, &models.InternalWorkBatch{},
		&models.ManagedInternalWork{}, &models.InternalWorkDeadline{}, &models.InternalWorkAttachment{}, &models.InternalWorkReminderSchedule{},
		&models.InternalWorkReminderDelivery{}, &models.InternalWorkManagerReport{},
		&models.InternalWorkBoardList{}, &models.InternalWorkBoardRank{}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	tenant, owner, member, second, oa := pkg.NewUUID(), pkg.NewUUID(), pkg.NewUUID(), pkg.NewUUID(), pkg.NewUUID()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		for _, row := range []any{&models.InternalWorkBoardRank{}, &models.InternalWorkBoardList{}, &models.InternalWorkManagerReport{},
			&models.InternalWorkReminderDelivery{}, &models.InternalWorkReminderSchedule{}, &models.ManagedInternalWork{},
			&models.InternalWorkBatch{}, &models.CustomerCaseEvent{}, &models.CustomerCase{}, &models.ZaloWhitelist{},
			&models.Channel{}, &models.UserTenant{}} {
			db.DB.Where("tenant_id = ?", tenant).Delete(row)
		}
		db.DB.Where("id = ?", tenant).Delete(&models.Tenant{})
		db.DB.Where("id IN ?", []string{owner, member, second}).Delete(&models.User{})
	})
	must(db.DB.Create(&models.Tenant{ID: tenant, Name: "Bảng việc", Slug: "board-" + tenant, Settings: "{}"}).Error)
	for id, role := range map[string]string{owner: "owner", member: "member", second: "member"} {
		must(db.DB.Create(&models.User{ID: id, Name: role, Email: id + "@example.test"}).Error)
		must(db.DB.Create(&models.UserTenant{TenantID: tenant, UserID: id, Role: role}).Error)
	}
	must(db.DB.Create(&models.Channel{ID: oa, TenantID: tenant, Name: "OA", ChannelType: "zalo_oa", ExternalID: "board-" + tenant[:8],
		Metadata: "{}", CredentialsEncrypted: []byte("test"), IsActive: true}).Error)
	must(db.DB.Create(&models.ZaloWhitelist{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: oa, UserID: member,
		ZaloUserID: "board-member", Name: "Châu", Status: "active"}).Error)
	must(db.DB.Create(&models.ZaloWhitelist{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: oa, UserID: second,
		ZaloUserID: "board-second", Name: "Mia", Status: "active"}).Error)

	// Work recorded by Internbot (no managed row). Cards that share a
	// creation time, as cards of one batch do, leave no room between them.
	created := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	work := func(prefix, status, assignee string, at time.Time) string {
		id := prefix + pkg.NewUUID()[len(prefix):]
		must(db.DB.Create(&models.CustomerCase{ID: id, TenantID: tenant, CaseKind: casework.Kind, Title: "Việc " + prefix,
			Status: status, Type: "staff_request", Severity: "medium", Source: "internbot", Images: "[]",
			AssigneeID: assignee, Private: true, CreatedAt: at, UpdatedAt: at}).Error)
		return id
	}
	a := work("aaaa", "open", member, created)
	b := work("bbbb", "open", owner, created)
	c := work("cccc", "open", owner, created.Add(time.Hour))
	d := work("dddd", "in_progress", owner, created)
	e := work("eeee", "open", owner, created.Add(2*time.Hour))
	f := work("ffff", "in_progress", owner, created)
	g := work("gggg", "open", owner, created.Add(3*time.Hour))
	setStatus := func(id, status string) {
		must(db.DB.Model(&models.CustomerCase{}).Where("id = ?", id).Update("status", status).Error)
	}
	statusOf := func(id string) string {
		var row models.CustomerCase
		must(db.DB.Select("status").Where("id = ?", id).Take(&row).Error)
		return row.Status
	}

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

	legacy := func(tx *gorm.DB, work models.CustomerCase, status string, at time.Time) error {
		return tx.Model(&models.CustomerCase{}).Where("tenant_id = ? AND id = ?", work.TenantID, work.ID).
			Updates(map[string]any{"status": status, "updated_at": at}).Error
	}
	move := func(user, caseID, listID, before, from string) (casework.BoardMoveResult, error) {
		return casework.MoveBoardCard(ctx, casework.BoardMoveInput{TenantID: tenant, UserID: user, CaseID: caseID,
			ListID: listID, BeforeID: before, FromStatus: from, LegacyStatus: legacy})
	}
	rank := func(caseID, listID string) (float64, bool, bool) {
		t.Helper()
		var rows []models.InternalWorkBoardRank
		must(db.DB.Where("tenant_id = ? AND case_id = ? AND list_id = ?", tenant, caseID, listID).Find(&rows).Error)
		if len(rows) == 0 {
			return 0, false, false
		}
		return rows[0].Position, rows[0].Pinned, true
	}
	wantRank := func(label, caseID, listID string, position float64, pinned bool) {
		t.Helper()
		got, gotPinned, ok := rank(caseID, listID)
		if !ok || got != position || gotPinned != pinned {
			t.Fatalf("%s: rank = %v pinned=%v found=%v, want %v pinned=%v", label, got, gotPinned, ok, position, pinned)
		}
	}

	// The first open list is now "Chờ khách phản hồi", so open work without
	// a pin shows there.
	if _, err := casework.MoveBoardCard(ctx, casework.BoardMoveInput{TenantID: tenant, UserID: owner, CaseID: a,
		ListID: doing.ID, FromStatus: "open"}); !errors.Is(err, casework.ErrBoardStatusMismatch) {
		t.Fatalf("status change without a writer error = %v", err)
	}
	if _, err := move(owner, b, doing.ID, "", "in_progress"); !errors.Is(err, casework.ErrBoardStale) || statusOf(b) != "open" {
		t.Fatalf("stale status error = %v, status %s", err, statusOf(b))
	}
	// A move within the card's status still needs the status the person saw.
	if _, err := move(owner, b, todo.ID, "", "in_progress"); !errors.Is(err, casework.ErrBoardStale) {
		t.Fatalf("stale same-status move error = %v", err)
	}
	if _, err := move(owner, b, todo.ID, "", ""); !errors.Is(err, casework.ErrManagedInvalid) {
		t.Fatalf("move without the seen status error = %v", err)
	}
	if _, err := move(member, b, waiting.ID, "", "open"); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("member moving someone else's work error = %v", err)
	}
	// A card the person cannot see is not an anchor, and answers like a card
	// that moved away.
	if _, err := move(member, a, waiting.ID, b, "open"); !errors.Is(err, casework.ErrBoardStale) {
		t.Fatalf("hidden anchor error = %v", err)
	}
	if _, err := move(owner, c, todo.ID, a, "open"); !errors.Is(err, casework.ErrBoardStale) {
		t.Fatalf("anchor from another list error = %v", err)
	}
	if _, err := move(owner, c, waiting.ID, c, "open"); !errors.Is(err, casework.ErrManagedInvalid) {
		t.Fatalf("card as its own anchor error = %v", err)
	}
	// a and b tie, so c needs the list spread out first. Spreading ranks the
	// other cards without pinning them.
	moved, err := move(owner, c, waiting.ID, b, "open")
	must(err)
	if !moved.Renumbered || moved.StatusChanged || len(moved.Ranks) != 1 || moved.Ranks[0].Position != 1536 || !moved.Ranks[0].Pinned || moved.Item.ID != c {
		t.Fatalf("tie move = %+v", moved)
	}
	wantRank("spread a", a, waiting.ID, 1024, false)
	wantRank("spread b", b, waiting.ID, 2048, false)
	wantRank("spread e", e, waiting.ID, 3072, false)
	wantRank("spread g", g, waiting.ID, 4096, false)
	// The assignee moves their own card to the end of another open list.
	moved, err = move(member, a, todo.ID, "", "open")
	must(err)
	if moved.Renumbered || len(moved.Ranks) != 2 {
		t.Fatalf("member move = %+v", moved)
	}
	wantRank("a pinned to todo", a, todo.ID, 1024, true)
	wantRank("a unpinned from waiting", a, waiting.ID, 1024, false)

	// Older work changes status with its drop, in the same transaction.
	moved, err = move(owner, e, doing.ID, d, "open")
	must(err)
	if !moved.StatusChanged || moved.Item.Status != "in_progress" || statusOf(e) != "in_progress" {
		t.Fatalf("status move = %+v", moved)
	}
	wantRank("e before d", e, doing.ID, float64(created.UnixMilli())-1024, true)

	// A bot status change shows c in the first list of its new status and
	// keeps its pin: spreading "Đang làm" ranks c there without moving the pin.
	setStatus(c, "in_progress")
	moved, err = move(owner, b, doing.ID, f, "open")
	must(err)
	if !moved.Renumbered || !moved.StatusChanged {
		t.Fatalf("move between tied cards = %+v", moved)
	}
	wantRank("spread e", e, doing.ID, 1024, true)
	wantRank("spread d", d, doing.ID, 2048, false)
	wantRank("b between d and f", b, doing.ID, 2560, true)
	wantRank("spread f", f, doing.ID, 3072, false)
	wantRank("c ranked in doing", c, doing.ID, 4096, false)
	wantRank("c keeps its pin", c, waiting.ID, 1536, true)
	setStatus(c, "open")
	moved, err = move(owner, a, waiting.ID, c, "open")
	must(err)
	wantRank("a before c", a, waiting.ID, 512, true)
	wantRank("a unpinned from todo", a, todo.ID, 1024, false)

	// Work created from a list's add button is pinned to its end in the
	// creating transaction; a list of another status refuses it.
	batch := func(key, listID string) (casework.ManagedBatchResult, error) {
		return casework.CreateManagedBatch(ctx, casework.ManagedCreateInput{TenantID: tenant, CreatorUserID: owner,
			IdempotencyKey: key, Title: "Gửi báo giá", AssigneeUserIDs: []string{second, member, second}, BoardListID: listID})
	}
	if _, err := batch("wrong-list", doing.ID); !errors.Is(err, casework.ErrBoardStale) {
		t.Fatalf("create into an in-progress list error = %v", err)
	}
	var managedCount int64
	must(db.DB.Model(&models.ManagedInternalWork{}).Where("tenant_id = ?", tenant).Count(&managedCount).Error)
	if managedCount != 0 {
		t.Fatalf("refused create left %d cards", managedCount)
	}
	createdBatch, err := batch("todo", todo.ID)
	must(err)
	// Cards keep the order the assignees were given in.
	if len(createdBatch.Work) != 2 || createdBatch.Work[0].AssigneeID != second || createdBatch.Work[1].AssigneeID != member {
		t.Fatalf("batch = %+v", createdBatch)
	}
	m2, m := createdBatch.Work[0].ID, createdBatch.Work[1].ID
	wantRank("first new work in todo", m2, todo.ID, 1024, true)
	wantRank("second new work in todo", m, todo.ID, 2048, true)

	// Managed work: a refused placement rolls back its status change, the
	// version bump, the history line and the manager report.
	managedMove := func(listID, before string, version uint64) (casework.BoardMoveResult, error) {
		return casework.MoveBoardCard(ctx, casework.BoardMoveInput{TenantID: tenant, UserID: member, CaseID: m,
			ListID: listID, BeforeID: before, FromStatus: "open", Version: version})
	}
	unchanged := func(label string) {
		t.Helper()
		var managed models.ManagedInternalWork
		must(db.DB.Where("case_id = ?", m).Take(&managed).Error)
		var events, reports int64
		must(db.DB.Model(&models.CustomerCaseEvent{}).Where("case_id = ? AND kind = ?", m, "status").Count(&events).Error)
		must(db.DB.Model(&models.InternalWorkManagerReport{}).Where("tenant_id = ?", tenant).Count(&reports).Error)
		if statusOf(m) != "open" || managed.Version != 1 || events != 0 || reports != 0 {
			t.Fatalf("%s: status %s version %d events %d reports %d", label, statusOf(m), managed.Version, events, reports)
		}
	}
	if _, err := managedMove(doing.ID, a, 1); !errors.Is(err, casework.ErrBoardStale) {
		t.Fatalf("anchor in another list error = %v", err)
	}
	unchanged("anchor in another list")
	if _, err := managedMove(doing.ID, d, 1); !errors.Is(err, casework.ErrBoardStale) {
		t.Fatalf("hidden anchor error = %v", err)
	}
	unchanged("hidden anchor")
	for _, version := range []uint64{0, 7} {
		if _, err := managedMove(doing.ID, "", version); !errors.Is(err, casework.ErrManagedConflict) {
			t.Fatalf("version %d error = %v", version, err)
		}
	}
	unchanged("stale version")
	if _, err := casework.MoveBoardCard(ctx, casework.BoardMoveInput{TenantID: tenant, UserID: member, CaseID: m,
		ListID: doing.ID, FromStatus: "in_progress", Version: 1}); !errors.Is(err, casework.ErrManagedConflict) {
		t.Fatalf("stale seen status error = %v", err)
	}
	unchanged("stale seen status")
	if _, err := managedMove(cancelled.ID, "", 1); !errors.Is(err, casework.ErrManagedForbidden) {
		t.Fatalf("assignee cancelling error = %v", err)
	}
	unchanged("assignee cancelling")
	moved, err = managedMove(doing.ID, "", 1)
	must(err)
	if !moved.StatusChanged || moved.Item.Status != "in_progress" || moved.Item.Version != 2 {
		t.Fatalf("managed move = %+v", moved)
	}
	wantRank("m at the end of doing", m, doing.ID, 4096, true)
	wantRank("m unpinned from todo", m, todo.ID, 2048, false)
	var reports int64
	must(db.DB.Model(&models.InternalWorkManagerReport{}).Where("tenant_id = ?", tenant).Count(&reports).Error)
	if reports != 1 {
		t.Fatalf("manager reports after the move = %d", reports)
	}

	// Moves into one list queue on the board lock: none fails or deadlocks,
	// and every card ends with its own rank.
	var racers []string
	for i := 0; i < 6; i++ {
		racers = append(racers, work("race", "in_progress", owner, created))
	}
	var wg sync.WaitGroup
	failures := make(chan error, len(racers))
	for _, id := range racers {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			if _, err := move(owner, id, doing.ID, f, "in_progress"); err != nil {
				failures <- err
			}
		}(id)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("concurrent move failed: %v", err)
	}
	var doingRanks []float64
	must(db.DB.Model(&models.InternalWorkBoardRank{}).Where("tenant_id = ? AND list_id = ? AND pinned = ?", tenant, doing.ID, true).
		Pluck("position", &doingRanks).Error)
	sort.Float64s(doingRanks)
	for i := 1; i < len(doingRanks); i++ {
		if doingRanks[i] == doingRanks[i-1] {
			t.Fatalf("two cards share rank %v: %v", doingRanks[i], doingRanks)
		}
	}
	if fRank, _, _ := rank(f, doing.ID); len(doingRanks) != 9 || doingRanks[len(doingRanks)-2] >= fRank {
		t.Fatalf("racers should sit before f (%v): %v", fRank, doingRanks)
	}

	// Deleting a list moves its cards, in order, to the end of the first
	// remaining list of the same status.
	// A rank too large to grow by a step spreads the list first.
	setRank := func(caseID, listID string, position float64) {
		must(db.DB.Model(&models.InternalWorkBoardRank{}).Where("tenant_id = ? AND case_id = ? AND list_id = ?", tenant, caseID, listID).
			Update("position", position).Error)
	}
	setRank(m2, todo.ID, 1e20)
	moved, err = move(owner, g, todo.ID, "", "open")
	must(err)
	if !moved.Renumbered {
		t.Fatalf("append after a huge rank = %+v", moved)
	}
	wantRank("m2 spread", m2, todo.ID, 1024, true)
	wantRank("g after m2", g, todo.ID, 2048, true)
	setRank(g, todo.ID, 1e20)
	if err := casework.DeleteBoardList(ctx, tenant, doing.ID); !errors.Is(err, casework.ErrBoardLastList) {
		t.Fatalf("delete last in-progress list error = %v", err)
	}
	must(casework.DeleteBoardList(ctx, tenant, cancelled.ID))
	must(casework.DeleteBoardList(ctx, tenant, waiting.ID))
	wantRank("m2 spread again", m2, todo.ID, 1024, true)
	wantRank("g spread", g, todo.ID, 2048, true)
	wantRank("a after g", a, todo.ID, 3072, false)
	wantRank("c after a", c, todo.ID, 4096, false)
	var left int64
	must(db.DB.Model(&models.InternalWorkBoardRank{}).Where("tenant_id = ? AND list_id IN ?", tenant, []string{waiting.ID, cancelled.ID}).Count(&left).Error)
	final, err := casework.ListBoardLists(ctx, tenant)
	must(err)
	if left != 0 || len(final) != 3 || final[0].ID != todo.ID {
		t.Fatalf("after delete: %d ranks left, lists %+v", left, final)
	}
	if err := casework.DeleteBoardList(ctx, tenant, todo.ID); !errors.Is(err, casework.ErrBoardLastList) {
		t.Fatalf("delete last open list error = %v", err)
	}
	ranks, err := casework.BoardRanks(ctx, tenant, []string{a, g})
	must(err)
	if len(ranks) != 2 || ranks[0].CaseID != a || ranks[1].CaseID != g || !ranks[1].Pinned {
		t.Fatalf("ranks = %+v", ranks)
	}
}
