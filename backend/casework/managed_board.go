package casework

import (
	"context"
	"database/sql"
	"errors"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// The Kanban board groups internal work into lists that the tenant names and
// orders. A list belongs to one work status; the status stays the only thing
// bot tools, reminders and manager reports read. Card placement is a shared
// layout hint: it counts only while the list's status equals the card's.

var (
	ErrBoardStale = errors.New("internal work board changed")
	// ErrBoardLastList protects the last list of a status every card needs.
	ErrBoardLastList = errors.New("internal work board needs a list for this status")
	// ErrBoardStatusMismatch means the card's status differs from the list's.
	ErrBoardStatusMismatch = errors.New("internal work card status differs from its list")
)

const (
	BoardListNameMaxRunes = 60
	BoardMaxLists         = 20
	boardStep             = 1024.0
	boardMinGap           = 1e-6
)

// Statuses every board keeps at least one list for. A "cancelled" list is
// optional: without one, cancelled work stays off the board.
var boardRequiredStatuses = []string{"open", "in_progress", "resolved"}

var boardColors = map[string]bool{
	"slate": true, "blue": true, "teal": true, "green": true, "lime": true,
	"amber": true, "orange": true, "red": true, "pink": true, "purple": true,
}

var boardDefaultLists = []struct{ Name, Status, Color string }{
	{"Cần làm", "open", "slate"},
	{"Đang làm", "in_progress", "amber"},
	{"Đã xong", "resolved", "green"},
}

var complaintBoardDefaultLists = []struct{ Name, Status, Color string }{
	{"Mới", "open", "slate"},
	{"Đang xử lý", "in_progress", "amber"},
	{"Đã xử lý", "resolved", "green"},
}

type BoardListInput struct {
	TenantID, UserID, ListID, CaseKind string
	Name, Status, Color                *string
}

// BoardRank is a card's saved order in one list. Pinned marks the list a
// person put the card in.
type BoardRank struct {
	CaseID   string  `json:"case_id"`
	ListID   string  `json:"list_id"`
	Position float64 `json:"position"`
	Pinned   bool    `json:"pinned"`
}

// BoardMoveInput puts a card into a list, right before BeforeID, or at the end
// when BeforeID is empty. A list of another status changes the work's status
// in the same transaction as the move.
type BoardMoveInput struct {
	TenantID, UserID, CaseID, ListID, BeforeID, CaseKind string
	// FromStatus is the status the person saw. Version is the managed work's
	// version. They keep a status change from overwriting a newer edit.
	FromStatus string
	Version    uint64
	At         time.Time
	// LegacyStatus changes the status of work that has no managed row (older
	// Internbot work), the way the case editor does. Without it such work
	// can only move between lists of its own status.
	LegacyStatus   func(tx *gorm.DB, work models.CustomerCase, status string, at time.Time) error
	RequireVisible func(tx *gorm.DB, caseID string) error
	LoadItem       func(ctx context.Context, caseID string) (ManagedWorkView, error)
}

// BoardMoveResult is the moved work, the card's ranks after the move, and
// whether other cards of the list were spread out to make room.
type BoardMoveResult struct {
	Item          ManagedWorkView `json:"item"`
	Ranks         []BoardRank     `json:"ranks"`
	Renumbered    bool            `json:"renumbered"`
	StatusChanged bool            `json:"status_changed"`
}

// boardTxOptions runs board writes at READ COMMITTED. Every move waits on the
// tenant's list rows; once it holds them it must read the ranks and cards that
// earlier moves committed, which a REPEATABLE READ snapshot taken before the
// wait would hide.
var boardTxOptions = &sql.TxOptions{Isolation: sql.LevelReadCommitted}

func validBoardStatus(status string) bool {
	switch status {
	case "open", "in_progress", "resolved", "cancelled":
		return true
	}
	return false
}

func cleanBoardListName(name string) (string, bool) {
	name = strings.Join(strings.Fields(name), " ")
	count := utf8.RuneCountInString(name)
	return name, count > 0 && count <= BoardListNameMaxRunes
}

func boardCaseKind(caseKind string) string {
	if caseKind == "" {
		return Kind
	}
	return caseKind
}

func boardListOrder(tx *gorm.DB, tenantID, caseKind string) *gorm.DB {
	return tx.Where("tenant_id = ? AND case_kind = ?", tenantID, boardCaseKind(caseKind)).Order("position, created_at, id")
}

// ListBoardLists returns the tenant's lists in order and creates the three
// default lists the first time a tenant opens the board.
func ListBoardLists(ctx context.Context, tenantID string) ([]models.InternalWorkBoardList, error) {
	return ListBoardListsFor(ctx, tenantID, Kind)
}

func ListBoardListsFor(ctx context.Context, tenantID, caseKind string) ([]models.InternalWorkBoardList, error) {
	lists := []models.InternalWorkBoardList{}
	conn := db.DB.WithContext(ctx)
	caseKind = boardCaseKind(caseKind)
	if err := boardListOrder(conn, tenantID, caseKind).Find(&lists).Error; err != nil || len(lists) > 0 {
		return lists, err
	}
	err := conn.Transaction(func(tx *gorm.DB) error {
		var err error
		lists, err = lockBoardLists(tx, tenantID, caseKind)
		return err
	})
	return lists, err
}

// lockBoardLists serializes list changes on the tenant row, seeds the default
// lists when none exist, and returns the lists in order.
func lockBoardLists(tx *gorm.DB, tenantID, caseKind string) ([]models.InternalWorkBoardList, error) {
	caseKind = boardCaseKind(caseKind)
	var tenant models.Tenant
	if err := tx.Select("id").Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", tenantID).Take(&tenant).Error; err != nil {
		return nil, err
	}
	lists := []models.InternalWorkBoardList{}
	if err := boardListOrder(tx, tenantID, caseKind).Find(&lists).Error; err != nil || len(lists) > 0 {
		return lists, err
	}
	now := time.Now().UTC()
	defaults := boardDefaultLists
	if caseKind == "complaint" {
		defaults = complaintBoardDefaultLists
	}
	for i, list := range defaults {
		lists = append(lists, models.InternalWorkBoardList{
			ID: pkg.NewUUID(), TenantID: tenantID, CaseKind: caseKind, Name: list.Name, Status: list.Status, Color: list.Color,
			Position: i, CreatedAt: now, UpdatedAt: now,
		})
	}
	return lists, tx.Create(&lists).Error
}

func CreateBoardList(ctx context.Context, input BoardListInput) (models.InternalWorkBoardList, error) {
	var list models.InternalWorkBoardList
	if input.Name == nil || input.Status == nil {
		return list, ErrManagedInvalid
	}
	name, ok := cleanBoardListName(*input.Name)
	if !ok || !validBoardStatus(*input.Status) {
		return list, ErrManagedInvalid
	}
	color := "slate"
	if input.Color != nil {
		if !boardColors[*input.Color] {
			return list, ErrManagedInvalid
		}
		color = *input.Color
	}
	input.CaseKind = boardCaseKind(input.CaseKind)
	err := db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		lists, err := lockBoardLists(tx, input.TenantID, input.CaseKind)
		if err != nil {
			return err
		}
		if len(lists) >= BoardMaxLists {
			return ErrManagedInvalid
		}
		now := time.Now().UTC()
		list = models.InternalWorkBoardList{
			ID: pkg.NewUUID(), TenantID: input.TenantID, CaseKind: input.CaseKind, Name: name, Status: *input.Status, Color: color,
			Position: lists[len(lists)-1].Position + 1, CreatedBy: input.UserID, CreatedAt: now, UpdatedAt: now,
		}
		return tx.Create(&list).Error
	})
	return list, err
}

// UpdateBoardList renames or recolours a list. A list keeps its status: cards
// placed in it would otherwise change meaning without anyone moving them.
func UpdateBoardList(ctx context.Context, input BoardListInput) (models.InternalWorkBoardList, error) {
	var list models.InternalWorkBoardList
	if input.Status != nil || (input.Name == nil && input.Color == nil) {
		return list, ErrManagedInvalid
	}
	updates := map[string]any{"updated_at": time.Now().UTC()}
	if input.Name != nil {
		name, ok := cleanBoardListName(*input.Name)
		if !ok {
			return list, ErrManagedInvalid
		}
		updates["name"] = name
	}
	if input.Color != nil {
		if !boardColors[*input.Color] {
			return list, ErrManagedInvalid
		}
		updates["color"] = *input.Color
	}
	input.CaseKind = boardCaseKind(input.CaseKind)
	err := db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := lockBoardLists(tx, input.TenantID, input.CaseKind); err != nil {
			return err
		}
		if err := tx.Where("tenant_id = ? AND case_kind = ? AND id = ?", input.TenantID, input.CaseKind, input.ListID).Take(&list).Error; err != nil {
			return err
		}
		if err := tx.Model(&list).Updates(updates).Error; err != nil {
			return err
		}
		return tx.Where("tenant_id = ? AND case_kind = ? AND id = ?", input.TenantID, input.CaseKind, input.ListID).Take(&list).Error
	})
	return list, err
}

// DeleteBoardList removes a list. Its cards move, in order, to the end of the
// first remaining list of the same status; their work is not changed.
func DeleteBoardList(ctx context.Context, tenantID, listID string) error {
	return DeleteBoardListFor(ctx, tenantID, Kind, listID)
}

func DeleteBoardListFor(ctx context.Context, tenantID, caseKind, listID string) error {
	caseKind = boardCaseKind(caseKind)
	return db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		lists, err := lockBoardLists(tx, tenantID, caseKind)
		if err != nil {
			return err
		}
		var target *models.InternalWorkBoardList
		remaining := make([]models.InternalWorkBoardList, 0, len(lists))
		for i := range lists {
			if lists[i].ID == listID {
				target = &lists[i]
			} else {
				remaining = append(remaining, lists[i])
			}
		}
		if target == nil {
			return gorm.ErrRecordNotFound
		}
		layout := newBoardLayout(lists)
		if fallback, ok := newBoardLayout(remaining).firstByStat[target.Status]; ok {
			if err := appendBoardCards(tx, tenantID, layout, *target, layout.byID[fallback], time.Now().UTC()); err != nil {
				return err
			}
		} else if target.Status != "cancelled" {
			return ErrBoardLastList
		}
		if err := tx.Where("tenant_id = ? AND case_kind = ? AND list_id = ?", tenantID, caseKind, listID).Delete(&models.InternalWorkBoardRank{}).Error; err != nil {
			return err
		}
		return tx.Where("tenant_id = ? AND case_kind = ? AND id = ?", tenantID, caseKind, listID).Delete(&models.InternalWorkBoardList{}).Error
	}, boardTxOptions)
}

// appendBoardCards ranks the cards shown in from after the cards shown in to,
// keeping their order. The cards are not pinned to the new list.
func appendBoardCards(tx *gorm.DB, tenantID string, layout boardLayout, from, to models.InternalWorkBoardList, at time.Time) error {
	moving, err := boardListCards(tx, tenantID, layout, from)
	if err != nil || len(moving) == 0 {
		return err
	}
	staying, err := boardListCards(tx, tenantID, layout, to)
	if err != nil {
		return err
	}
	keys, err := appendBoardKeys(tx, tenantID, to, staying, len(moving), at)
	if err != nil {
		return err
	}
	ranks := make([]models.InternalWorkBoardRank, 0, len(moving))
	for i, card := range moving {
		ranks = append(ranks, models.InternalWorkBoardRank{TenantID: tenantID, CaseKind: to.CaseKind, CaseID: card.ID, ListID: to.ID,
			Position: keys[i], UpdatedAt: at})
	}
	return saveBoardRanks(tx, ranks)
}

// ReorderBoardLists saves the column order. ids must name every list once.
func ReorderBoardLists(ctx context.Context, tenantID string, ids []string) ([]models.InternalWorkBoardList, error) {
	return ReorderBoardListsFor(ctx, tenantID, Kind, ids)
}

func ReorderBoardListsFor(ctx context.Context, tenantID, caseKind string, ids []string) ([]models.InternalWorkBoardList, error) {
	caseKind = boardCaseKind(caseKind)
	var result []models.InternalWorkBoardList
	err := db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		lists, err := lockBoardLists(tx, tenantID, caseKind)
		if err != nil {
			return err
		}
		if len(ids) != len(lists) {
			return ErrBoardStale
		}
		known := make(map[string]bool, len(lists))
		for _, list := range lists {
			known[list.ID] = true
		}
		now := time.Now().UTC()
		for i, id := range ids {
			if !known[id] {
				return ErrBoardStale
			}
			delete(known, id)
			if err := tx.Model(&models.InternalWorkBoardList{}).Where("tenant_id = ? AND case_kind = ? AND id = ?", tenantID, caseKind, id).
				Updates(map[string]any{"position": i, "updated_at": now}).Error; err != nil {
				return err
			}
		}
		return boardListOrder(tx, tenantID, caseKind).Find(&result).Error
	})
	return result, err
}

// BoardRanks returns the saved ranks of the listed cards.
func BoardRanks(ctx context.Context, tenantID string, caseIDs []string) ([]BoardRank, error) {
	return BoardRanksFor(ctx, tenantID, Kind, caseIDs)
}

func BoardRanksFor(ctx context.Context, tenantID, caseKind string, caseIDs []string) ([]BoardRank, error) {
	ranks := []BoardRank{}
	if len(caseIDs) == 0 {
		return ranks, nil
	}
	err := db.DB.WithContext(ctx).Model(&models.InternalWorkBoardRank{}).
		Select("case_id, list_id, position, pinned").
		Where("tenant_id = ? AND case_kind = ? AND case_id IN ?", tenantID, boardCaseKind(caseKind), caseIDs).
		Order("case_id, list_id").Scan(&ranks).Error
	return ranks, err
}

// BoardRanksForVisibleCases avoids a large IN list while preserving the
// caller's visibility query as a database subquery.
func BoardRanksForVisibleCases(ctx context.Context, tenantID, caseKind string, visibleCases *gorm.DB) ([]BoardRank, error) {
	ranks := []BoardRank{}
	err := db.DB.WithContext(ctx).Model(&models.InternalWorkBoardRank{}).
		Select("case_id, list_id, position, pinned").
		Where("tenant_id = ? AND case_kind = ? AND case_id IN (?)", tenantID, boardCaseKind(caseKind), visibleCases).
		Order("case_id, list_id").Scan(&ranks).Error
	return ranks, err
}

type boardCardRow struct {
	ID           string
	Status       string
	CreatedAt    time.Time
	WorkPosition int64
	key          float64
}

type boardRankKey struct{ caseID, listID string }

// boardLayout answers which list a card shows in and where.
type boardLayout struct {
	byID        map[string]models.InternalWorkBoardList
	firstByStat map[string]string
}

func newBoardLayout(lists []models.InternalWorkBoardList) boardLayout {
	layout := boardLayout{byID: map[string]models.InternalWorkBoardList{}, firstByStat: map[string]string{}}
	for _, list := range lists {
		layout.byID[list.ID] = list
		if _, ok := layout.firstByStat[list.Status]; !ok {
			layout.firstByStat[list.Status] = list.ID
		}
	}
	return layout
}

func defaultBoardKey(row boardCardRow) float64 {
	if row.WorkPosition > 0 {
		return float64(row.WorkPosition)
	}
	return float64(row.CreatedAt.UnixMilli())
}

func boardBefore(a, b boardCardRow) bool {
	return a.key < b.key || a.key == b.key && a.ID < b.ID
}

// boardListCards returns every card the list shows, for the whole tenant, in
// board order. The frontend (internal-work-board.ts) arranges cards the same
// way: a card shows in its pinned list while that list has the work's status,
// otherwise in the first list of the status; inside a list it sorts by its
// rank there, else the work's own position (creation time), then by id.
func boardListCards(tx *gorm.DB, tenantID string, layout boardLayout, list models.InternalWorkBoardList) ([]boardCardRow, error) {
	sameStatus := []string{}
	for id, other := range layout.byID {
		if other.Status == list.Status {
			sameStatus = append(sameStatus, id)
		}
	}
	// One statement reads the cards and their ranks, so a status change that
	// commits meanwhile cannot pair one with the other's older state.
	var rows []struct {
		ID           string
		Status       string
		CreatedAt    time.Time
		WorkPosition int64
		RankList     *string
		RankPosition *float64
		RankPinned   *bool
	}
	if err := tx.Table("customer_cases AS cc").
		Select(`cc.id, cc.status, cc.created_at, COALESCE(m.position, 0) AS work_position,
			r.list_id AS rank_list, r.position AS rank_position, r.pinned AS rank_pinned`).
		Joins("LEFT JOIN managed_internal_works m ON m.tenant_id = cc.tenant_id AND m.case_id = cc.id").
		Joins("LEFT JOIN internal_work_board_ranks r ON r.tenant_id = cc.tenant_id AND r.case_id = cc.id AND r.list_id IN ?", sameStatus).
		Where("cc.tenant_id = ? AND cc.case_kind = ? AND cc.status = ?", tenantID, list.CaseKind, list.Status).
		Scan(&rows).Error; err != nil {
		return nil, err
	}
	ranks := map[boardRankKey]float64{}
	pins := map[string]string{}
	seen := map[string]bool{}
	cards := []boardCardRow{}
	for _, row := range rows {
		if row.RankList != nil && row.RankPosition != nil {
			ranks[boardRankKey{row.ID, *row.RankList}] = *row.RankPosition
			if row.RankPinned != nil && *row.RankPinned {
				pins[row.ID] = *row.RankList
			}
		}
		if !seen[row.ID] {
			seen[row.ID] = true
			cards = append(cards, boardCardRow{ID: row.ID, Status: row.Status, CreatedAt: row.CreatedAt, WorkPosition: row.WorkPosition})
		}
	}
	shown := cards[:0]
	for _, card := range cards {
		in := layout.firstByStat[card.Status]
		if pin, ok := pins[card.ID]; ok {
			in = pin
		}
		if in != list.ID {
			continue
		}
		card.key = defaultBoardKey(card)
		if rank, ok := ranks[boardRankKey{card.ID, list.ID}]; ok {
			card.key = rank
		}
		shown = append(shown, card)
	}
	sort.Slice(shown, func(i, j int) bool { return boardBefore(shown[i], shown[j]) })
	return shown, nil
}

// appendBoardKeys returns n ranks after the cards of a list. When a rank can
// no longer grow (a very large position), it first spreads the list's cards
// to steps of 1024 and saves them.
func appendBoardKeys(tx *gorm.DB, tenantID string, list models.InternalWorkBoardList, cards []boardCardRow, n int, at time.Time) ([]float64, error) {
	keys := func() []float64 {
		last := 0.0
		if len(cards) > 0 {
			last = cards[len(cards)-1].key
		}
		out := make([]float64, 0, n)
		for i := 0; i < n; i++ {
			next := last + boardStep
			if !(next > last) {
				return nil
			}
			out, last = append(out, next), next
		}
		return out
	}
	if out := keys(); out != nil {
		return out, nil
	}
	if err := spreadBoardCards(tx, tenantID, list, cards, at); err != nil {
		return nil, err
	}
	return keys(), nil
}

// spreadBoardCards gives the cards of a list ranks 1024, 2048, … in their
// order, without touching pins.
func spreadBoardCards(tx *gorm.DB, tenantID string, list models.InternalWorkBoardList, cards []boardCardRow, at time.Time) error {
	spread := make([]models.InternalWorkBoardRank, 0, len(cards))
	for i := range cards {
		cards[i].key = float64(i+1) * boardStep
		spread = append(spread, models.InternalWorkBoardRank{TenantID: tenantID, CaseKind: list.CaseKind, CaseID: cards[i].ID,
			ListID: list.ID, Position: cards[i].key, UpdatedAt: at})
	}
	return saveBoardRanks(tx, spread)
}

// lockBoardListRows locks every list of the tenant, in one order, for a card
// move. Callers already hold the tenant row in share mode and the moved
// work's row; list changes hold the tenant row exclusively instead, so moves
// and list changes never interleave and two moves queue here.
func lockBoardListRows(tx *gorm.DB, tenantID, caseKind string) (boardLayout, error) {
	lists := []models.InternalWorkBoardList{}
	if err := boardListOrder(tx.Clauses(clause.Locking{Strength: "UPDATE"}), tenantID, caseKind).Find(&lists).Error; err != nil {
		return boardLayout{}, err
	}
	return newBoardLayout(lists), nil
}

func saveBoardRanks(tx *gorm.DB, ranks []models.InternalWorkBoardRank) error {
	if len(ranks) == 0 {
		return nil
	}
	return tx.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "tenant_id"}, {Name: "case_id"}, {Name: "list_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"position", "updated_at"}),
	}).CreateInBatches(&ranks, 200).Error
}

// boardSlot is the rank that puts a card at index i of cards. It reports false
// when the neighbours have no room left between them.
func boardSlot(cards []boardCardRow, i int) (float64, bool) {
	switch {
	case len(cards) == 0:
		return boardStep, true
	case i == 0:
		key := cards[0].key - boardStep
		return key, key < cards[0].key
	case i == len(cards):
		key := cards[i-1].key + boardStep
		return key, key > cards[i-1].key
	}
	prev, next := cards[i-1].key, cards[i].key
	key := prev + (next-prev)/2
	return key, prev < key && key < next
}

// MoveBoardCard puts a card where it was dropped. Moving into a list of the
// card's status only changes the board; moving into a list of another status
// also changes the work's status, through the same versioned update the work
// dialog uses, and both commit together or not at all.
func MoveBoardCard(ctx context.Context, input BoardMoveInput) (BoardMoveResult, error) {
	var result BoardMoveResult
	if input.CaseID == "" || input.ListID == "" || input.BeforeID == input.CaseID || !validBoardStatus(input.FromStatus) {
		return result, ErrManagedInvalid
	}
	if input.At.IsZero() {
		input.At = time.Now()
	}
	input.At = input.At.UTC()
	input.CaseKind = boardCaseKind(input.CaseKind)
	conn := db.DB.WithContext(ctx)
	scope := ManagedWorkScope{TenantID: input.TenantID, UserID: input.UserID}
	if input.RequireVisible == nil {
		if input.CaseKind != Kind {
			return result, ErrManagedInvalid
		}
		input.RequireVisible = func(tx *gorm.DB, caseID string) error { return requireVisibleWork(tx, scope, caseID) }
	}
	if input.LoadItem == nil {
		if input.CaseKind != Kind {
			return result, ErrManagedInvalid
		}
		input.LoadItem = func(ctx context.Context, caseID string) (ManagedWorkView, error) {
			return getScopedWork(ctx, scope, caseID, true)
		}
	}
	// Hidden work answers "not found" before anything else can tell it apart.
	if err := input.RequireVisible(conn, input.CaseID); err != nil {
		return result, err
	}
	var work models.CustomerCase
	if err := conn.Select("id", "status", "work_source").
		Where("tenant_id = ? AND id = ? AND case_kind = ?", input.TenantID, input.CaseID, input.CaseKind).Take(&work).Error; err != nil {
		return result, err
	}
	var list models.InternalWorkBoardList
	if err := conn.Where("tenant_id = ? AND case_kind = ? AND id = ?", input.TenantID, input.CaseKind, input.ListID).Take(&list).Error; errors.Is(err, gorm.ErrRecordNotFound) {
		return result, ErrBoardStale
	} else if err != nil {
		return result, err
	}
	place := func(tx *gorm.DB, status string) error {
		ranks, renumbered, err := placeBoardCard(tx, scope, input, status)
		result.Ranks, result.Renumbered = ranks, renumbered
		return err
	}
	if input.CaseKind == Kind && work.WorkSource == ManagedWorkSource && work.Status != list.Status {
		if input.Version == 0 || work.Status != input.FromStatus {
			return BoardMoveResult{}, ErrManagedConflict
		}
		item, err := updateManagedProgress(ctx, ManagedProgressInput{
			TenantID: input.TenantID, UserID: input.UserID, CaseID: input.CaseID,
			Status: list.Status, Version: input.Version, At: input.At,
			Confirm: func(tx *gorm.DB, status string, _ *time.Time) error { return place(tx, status) },
		}, boardTxOptions)
		if err != nil {
			return BoardMoveResult{}, err
		}
		result.Item, result.StatusChanged = item, true
		return result, nil
	}
	err := conn.Transaction(func(tx *gorm.DB) error {
		var tenant models.Tenant
		if err := tx.Select("id").Clauses(clause.Locking{Strength: "SHARE"}).Where("id = ?", input.TenantID).Take(&tenant).Error; err != nil {
			return err
		}
		var locked models.CustomerCase
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id", "tenant_id", "status", "work_source", "title").
			Where("tenant_id = ? AND id = ? AND case_kind = ?", input.TenantID, input.CaseID, input.CaseKind).Take(&locked).Error; err != nil {
			return err
		}
		if err := input.RequireVisible(tx, input.CaseID); err != nil {
			return err
		}
		// The person moved the card as they saw it; a newer status wins.
		if locked.Status != input.FromStatus {
			return ErrBoardStale
		}
		if locked.Status != list.Status {
			// Managed work changes status only through the versioned update.
			if locked.WorkSource == ManagedWorkSource {
				return ErrBoardStale
			}
			if input.LegacyStatus == nil {
				return ErrBoardStatusMismatch
			}
			if err := input.LegacyStatus(tx, locked, list.Status, input.At); err != nil {
				return err
			}
			result.StatusChanged = true
		}
		return place(tx, list.Status)
	}, boardTxOptions)
	if err != nil {
		return BoardMoveResult{}, err
	}
	item, err := input.LoadItem(ctx, input.CaseID)
	result.Item = item
	return result, err
}

func requireVisibleWork(tx *gorm.DB, scope ManagedWorkScope, caseID string) error {
	visible, _, err := scopedManagedBoard(tx, scope, true)
	if err != nil {
		return err
	}
	var ids []string
	if err := visible.Select("customer_cases.id").Where("customer_cases.id = ?", caseID).Limit(1).
		Pluck("customer_cases.id", &ids).Error; err != nil {
		return err
	}
	if len(ids) == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// placeBoardCard pins the card to the target list and ranks it before
// BeforeID or at the end. The card already has status; the caller holds the
// tenant row (share) and the card's row.
func placeBoardCard(tx *gorm.DB, scope ManagedWorkScope, input BoardMoveInput, status string) ([]BoardRank, bool, error) {
	layout, err := lockBoardListRows(tx, input.TenantID, input.CaseKind)
	if err != nil {
		return nil, false, err
	}
	list, ok := layout.byID[input.ListID]
	if !ok {
		return nil, false, ErrBoardStale
	}
	if list.Status != status {
		return nil, false, ErrBoardStatusMismatch
	}
	// The anchor is a card this person can see; hidden work answers the same
	// as a card that has moved away, so its existence does not leak.
	if input.BeforeID != "" {
		if err := input.RequireVisible(tx, input.BeforeID); errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, false, ErrBoardStale
		} else if err != nil {
			return nil, false, err
		}
	}
	cards, err := boardListCards(tx, input.TenantID, layout, list)
	if err != nil {
		return nil, false, err
	}
	others := cards[:0]
	for _, card := range cards {
		if card.ID != input.CaseID {
			others = append(others, card)
		}
	}
	slot := len(others)
	if input.BeforeID != "" {
		slot = -1
		for i, card := range others {
			if card.ID == input.BeforeID {
				slot = i
				break
			}
		}
		if slot < 0 {
			return nil, false, ErrBoardStale
		}
	}
	key, ok := boardSlot(others, slot)
	renumbered := false
	if !ok {
		if err := spreadBoardCards(tx, input.TenantID, list, others, input.At); err != nil {
			return nil, false, err
		}
		renumbered = true
		if key, ok = boardSlot(others, slot); !ok {
			return nil, false, ErrBoardStale
		}
	}
	if err := tx.Model(&models.InternalWorkBoardRank{}).
		Where("tenant_id = ? AND case_kind = ? AND case_id = ? AND list_id <> ? AND pinned = ?", input.TenantID, input.CaseKind, input.CaseID, list.ID, true).
		Update("pinned", false).Error; err != nil {
		return nil, false, err
	}
	pinned := models.InternalWorkBoardRank{TenantID: input.TenantID, CaseKind: input.CaseKind, CaseID: input.CaseID, ListID: list.ID,
		Position: key, Pinned: true, UpdatedBy: input.UserID, UpdatedAt: input.At}
	if err := tx.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "tenant_id"}, {Name: "case_id"}, {Name: "list_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"position", "pinned", "updated_by", "updated_at"}),
	}).Create(&pinned).Error; err != nil {
		return nil, false, err
	}
	ranks := []BoardRank{}
	err = tx.Model(&models.InternalWorkBoardRank{}).Select("case_id, list_id, position, pinned").
		Where("tenant_id = ? AND case_kind = ? AND case_id = ?", input.TenantID, input.CaseKind, input.CaseID).Order("list_id").Scan(&ranks).Error
	return ranks, renumbered, err
}

// placeNewBoardCards pins work created from a list's "add" button to the end
// of that list, in creation order, inside the creating transaction.
func placeNewBoardCards(tx *gorm.DB, tenantID, listID string, caseIDs []string, at time.Time) error {
	layout, err := lockBoardListRows(tx, tenantID, Kind)
	if err != nil {
		return err
	}
	list, ok := layout.byID[listID]
	if !ok || list.Status != "open" {
		return ErrBoardStale
	}
	cards, err := boardListCards(tx, tenantID, layout, list)
	if err != nil {
		return err
	}
	fresh := make(map[string]bool, len(caseIDs))
	for _, id := range caseIDs {
		fresh[id] = true
	}
	staying := cards[:0]
	for _, card := range cards {
		if !fresh[card.ID] {
			staying = append(staying, card)
		}
	}
	if len(caseIDs) == 0 {
		return nil
	}
	keys, err := appendBoardKeys(tx, tenantID, list, staying, len(caseIDs), at)
	if err != nil {
		return err
	}
	ranks := make([]models.InternalWorkBoardRank, 0, len(caseIDs))
	for i, id := range caseIDs {
		ranks = append(ranks, models.InternalWorkBoardRank{TenantID: tenantID, CaseKind: Kind, CaseID: id, ListID: list.ID,
			Position: keys[i], Pinned: true, UpdatedAt: at})
	}
	return tx.Create(&ranks).Error
}
