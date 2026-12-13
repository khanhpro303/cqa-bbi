package casework

import (
	"context"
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

type BoardListInput struct {
	TenantID, UserID, ListID string
	Name, Status, Color      *string
}

// BoardPlacement is where a card sits in a list.
type BoardPlacement struct {
	ListID   string  `json:"list_id"`
	Position float64 `json:"position"`
}

// BoardPlaceInput puts a card between two neighbours of the target list as the
// person saw them. PrevID is the card above, NextID the card below; either may
// be empty at the start or end of the list.
type BoardPlaceInput struct {
	TenantID, UserID, CaseID, ListID string
	PrevID, NextID                   string
	At                               time.Time
}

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

func boardListOrder(tx *gorm.DB, tenantID string) *gorm.DB {
	return tx.Where("tenant_id = ?", tenantID).Order("position, created_at, id")
}

// ListBoardLists returns the tenant's lists in order and creates the three
// default lists the first time a tenant opens the board.
func ListBoardLists(ctx context.Context, tenantID string) ([]models.InternalWorkBoardList, error) {
	lists := []models.InternalWorkBoardList{}
	conn := db.DB.WithContext(ctx)
	if err := boardListOrder(conn, tenantID).Find(&lists).Error; err != nil || len(lists) > 0 {
		return lists, err
	}
	err := conn.Transaction(func(tx *gorm.DB) error {
		var err error
		lists, err = lockBoardLists(tx, tenantID)
		return err
	})
	return lists, err
}

// lockBoardLists serializes list changes on the tenant row, seeds the default
// lists when none exist, and returns the lists in order.
func lockBoardLists(tx *gorm.DB, tenantID string) ([]models.InternalWorkBoardList, error) {
	var tenant models.Tenant
	if err := tx.Select("id").Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", tenantID).Take(&tenant).Error; err != nil {
		return nil, err
	}
	lists := []models.InternalWorkBoardList{}
	if err := boardListOrder(tx, tenantID).Find(&lists).Error; err != nil || len(lists) > 0 {
		return lists, err
	}
	now := time.Now().UTC()
	for i, list := range boardDefaultLists {
		lists = append(lists, models.InternalWorkBoardList{
			ID: pkg.NewUUID(), TenantID: tenantID, Name: list.Name, Status: list.Status, Color: list.Color,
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
	err := db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		lists, err := lockBoardLists(tx, input.TenantID)
		if err != nil {
			return err
		}
		if len(lists) >= BoardMaxLists {
			return ErrManagedInvalid
		}
		now := time.Now().UTC()
		list = models.InternalWorkBoardList{
			ID: pkg.NewUUID(), TenantID: input.TenantID, Name: name, Status: *input.Status, Color: color,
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
	err := db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := lockBoardLists(tx, input.TenantID); err != nil {
			return err
		}
		if err := tx.Where("tenant_id = ? AND id = ?", input.TenantID, input.ListID).Take(&list).Error; err != nil {
			return err
		}
		if err := tx.Model(&list).Updates(updates).Error; err != nil {
			return err
		}
		return tx.Where("tenant_id = ? AND id = ?", input.TenantID, input.ListID).Take(&list).Error
	})
	return list, err
}

// DeleteBoardList removes a list. Its cards fall back to the first remaining
// list of the same status; their work is not changed.
func DeleteBoardList(ctx context.Context, tenantID, listID string) error {
	return db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		lists, err := lockBoardLists(tx, tenantID)
		if err != nil {
			return err
		}
		var target *models.InternalWorkBoardList
		same := 0
		for i := range lists {
			if lists[i].ID == listID {
				target = &lists[i]
			}
		}
		if target == nil {
			return gorm.ErrRecordNotFound
		}
		for _, list := range lists {
			if list.Status == target.Status {
				same++
			}
		}
		if same == 1 && target.Status != "cancelled" {
			return ErrBoardLastList
		}
		if err := tx.Where("tenant_id = ? AND list_id = ?", tenantID, listID).Delete(&models.InternalWorkBoardCard{}).Error; err != nil {
			return err
		}
		return tx.Where("tenant_id = ? AND id = ?", tenantID, listID).Delete(&models.InternalWorkBoardList{}).Error
	})
}

// ReorderBoardLists saves the column order. ids must name every list once.
func ReorderBoardLists(ctx context.Context, tenantID string, ids []string) ([]models.InternalWorkBoardList, error) {
	var result []models.InternalWorkBoardList
	err := db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		lists, err := lockBoardLists(tx, tenantID)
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
			if err := tx.Model(&models.InternalWorkBoardList{}).Where("tenant_id = ? AND id = ?", tenantID, id).
				Updates(map[string]any{"position": i, "updated_at": now}).Error; err != nil {
				return err
			}
		}
		return boardListOrder(tx, tenantID).Find(&result).Error
	})
	return result, err
}

// BoardPlacements returns the saved placement of each listed card.
func BoardPlacements(ctx context.Context, tenantID string, caseIDs []string) (map[string]BoardPlacement, error) {
	placements := make(map[string]BoardPlacement, len(caseIDs))
	if len(caseIDs) == 0 {
		return placements, nil
	}
	var rows []models.InternalWorkBoardCard
	if err := db.DB.WithContext(ctx).Where("tenant_id = ? AND case_id IN ?", tenantID, caseIDs).Find(&rows).Error; err != nil {
		return nil, err
	}
	for _, row := range rows {
		placements[row.CaseID] = BoardPlacement{ListID: row.ListID, Position: row.Position}
	}
	return placements, nil
}

type boardCardRow struct {
	ID            string
	Status        string
	CreatedAt     time.Time
	WorkPosition  int64
	PlacedList    *string
	PlacedAt      *float64
	effectiveList string
	key           float64
}

func boardCardRows(tx *gorm.DB, tenantID string) *gorm.DB {
	return tx.Table("customer_cases AS cc").
		Select("cc.id, cc.status, cc.created_at, COALESCE(m.position, 0) AS work_position, p.list_id AS placed_list, p.position AS placed_at").
		Joins("LEFT JOIN managed_internal_works m ON m.tenant_id = cc.tenant_id AND m.case_id = cc.id").
		Joins("LEFT JOIN internal_work_board_cards p ON p.tenant_id = cc.tenant_id AND p.case_id = cc.id").
		Where("cc.tenant_id = ? AND cc.case_kind = ?", tenantID, Kind)
}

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

// place fills the card's effective list and sort key. The frontend sorts the
// same way: the saved position while the placement still counts, otherwise
// the work's own position (creation time), then the card id.
func (l boardLayout) place(row *boardCardRow) {
	row.effectiveList = l.firstByStat[row.Status]
	row.key = float64(row.WorkPosition)
	if row.WorkPosition <= 0 {
		row.key = float64(row.CreatedAt.UnixMilli())
	}
	if row.PlacedList != nil && row.PlacedAt != nil {
		if list, ok := l.byID[*row.PlacedList]; ok && list.Status == row.Status {
			row.effectiveList, row.key = list.ID, *row.PlacedAt
		}
	}
}

func boardBefore(a, b boardCardRow) bool {
	return a.key < b.key || a.key == b.key && a.ID < b.ID
}

// PlaceBoardCard saves where a card was dropped. The card must already have
// the list's status: a move across statuses first changes the work through its
// usual, versioned update, then places the card.
func PlaceBoardCard(ctx context.Context, input BoardPlaceInput) (BoardPlacement, bool, error) {
	var placement BoardPlacement
	renumbered := false
	if input.CaseID == "" || input.ListID == "" || input.PrevID == input.CaseID || input.NextID == input.CaseID ||
		(input.PrevID != "" && input.PrevID == input.NextID) {
		return placement, false, ErrManagedInvalid
	}
	at := input.At
	if at.IsZero() {
		at = time.Now()
	}
	err := db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// List changes lock the tenant row exclusively; placements share it
		// and queue on the target list, so a renumber never runs twice at once.
		var tenant models.Tenant
		if err := tx.Select("id").Clauses(clause.Locking{Strength: "SHARE"}).Where("id = ?", input.TenantID).Take(&tenant).Error; err != nil {
			return err
		}
		var list models.InternalWorkBoardList
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("tenant_id = ? AND id = ?", input.TenantID, input.ListID).Take(&list).Error; err != nil {
			return err
		}
		lists := []models.InternalWorkBoardList{}
		if err := boardListOrder(tx, input.TenantID).Find(&lists).Error; err != nil {
			return err
		}
		layout := newBoardLayout(lists)
		// The board only shows work this person can see.
		visible, _, err := scopedManagedBoard(tx, ManagedWorkScope{TenantID: input.TenantID, UserID: input.UserID}, true)
		if err != nil {
			return err
		}
		var statuses []string
		if err := visible.Select("customer_cases.status").Where("customer_cases.id = ?", input.CaseID).Limit(1).Pluck("customer_cases.status", &statuses).Error; err != nil {
			return err
		}
		if len(statuses) == 0 {
			return gorm.ErrRecordNotFound
		}
		if statuses[0] != list.Status {
			return ErrBoardStatusMismatch
		}
		var neighbours []boardCardRow
		ids := []string{}
		for _, id := range []string{input.PrevID, input.NextID} {
			if id != "" {
				ids = append(ids, id)
			}
		}
		if len(ids) > 0 {
			if err := boardCardRows(tx, input.TenantID).Where("cc.id IN ?", ids).Scan(&neighbours).Error; err != nil {
				return err
			}
		}
		find := func(id string) (*boardCardRow, error) {
			if id == "" {
				return nil, nil
			}
			for i := range neighbours {
				if neighbours[i].ID == id {
					layout.place(&neighbours[i])
					if neighbours[i].effectiveList != list.ID {
						return nil, ErrBoardStale
					}
					return &neighbours[i], nil
				}
			}
			return nil, ErrBoardStale
		}
		prev, err := find(input.PrevID)
		if err != nil {
			return err
		}
		next, err := find(input.NextID)
		if err != nil {
			return err
		}
		if prev != nil && next != nil && (next.key-prev.key < boardMinGap || !boardBefore(*prev, *next)) {
			keys, err := renumberBoardList(tx, input.TenantID, layout, list, at)
			if err != nil {
				return err
			}
			renumbered = true
			prev.key, next.key = keys[prev.ID], keys[next.ID]
			if next.key-prev.key < boardMinGap {
				return ErrBoardStale
			}
		}
		position := float64(at.UnixMilli())
		switch {
		case prev != nil && next != nil:
			position = prev.key + (next.key-prev.key)/2
		case prev != nil:
			position = prev.key + boardStep
		case next != nil:
			position = next.key - boardStep
		}
		placement = BoardPlacement{ListID: list.ID, Position: position}
		row := models.InternalWorkBoardCard{TenantID: input.TenantID, CaseID: input.CaseID, ListID: list.ID,
			Position: position, UpdatedBy: input.UserID, UpdatedAt: at.UTC()}
		return tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "tenant_id"}, {Name: "case_id"}},
			DoUpdates: clause.AssignmentColumns([]string{"list_id", "position", "updated_by", "updated_at"}),
		}).Create(&row).Error
	})
	return placement, renumbered, err
}

// renumberBoardList spreads every card of a list evenly, keeping their order,
// when two neighbours have no room left between them.
func renumberBoardList(tx *gorm.DB, tenantID string, layout boardLayout, list models.InternalWorkBoardList, at time.Time) (map[string]float64, error) {
	var rows []boardCardRow
	if err := boardCardRows(tx, tenantID).Where("cc.status = ?", list.Status).Scan(&rows).Error; err != nil {
		return nil, err
	}
	cards := rows[:0]
	for i := range rows {
		layout.place(&rows[i])
		if rows[i].effectiveList == list.ID {
			cards = append(cards, rows[i])
		}
	}
	sort.Slice(cards, func(i, j int) bool { return boardBefore(cards[i], cards[j]) })
	keys := make(map[string]float64, len(cards))
	placed := make([]models.InternalWorkBoardCard, 0, len(cards))
	for i, card := range cards {
		key := float64(i+1) * boardStep
		keys[card.ID] = key
		placed = append(placed, models.InternalWorkBoardCard{TenantID: tenantID, CaseID: card.ID, ListID: list.ID,
			Position: key, UpdatedAt: at.UTC()})
	}
	if len(placed) == 0 {
		return keys, nil
	}
	return keys, tx.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "tenant_id"}, {Name: "case_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"list_id", "position", "updated_at"}),
	}).CreateInBatches(&placed, 200).Error
}
