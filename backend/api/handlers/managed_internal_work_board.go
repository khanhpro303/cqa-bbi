package handlers

import (
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/customercases"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
)

// Kanban lists of the internal work board. Everyone with board access reads
// them; only owners and admins add, rename, reorder or delete lists.

type boardListRequest struct {
	Name   *string `json:"name"`
	Status *string `json:"status"`
	Color  *string `json:"color"`
}

func CreateInternalWorkBoardList(c *gin.Context) {
	createBoardList(c, casework.Kind, writeBoardListError)
}

func createBoardList(c *gin.Context, caseKind string, writeError func(*gin.Context, error)) {
	var request boardListRequest
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4<<10)
	if err := c.ShouldBindJSON(&request); err != nil {
		writeError(c, casework.ErrManagedInvalid)
		return
	}
	list, err := casework.CreateBoardList(c.Request.Context(), casework.BoardListInput{
		TenantID: middleware.GetTenantID(c), UserID: middleware.GetUserID(c),
		CaseKind: caseKind, Name: request.Name, Status: request.Status, Color: request.Color,
	})
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{"list": list})
}

func UpdateInternalWorkBoardList(c *gin.Context) {
	updateBoardList(c, casework.Kind, writeBoardListError)
}

func updateBoardList(c *gin.Context, caseKind string, writeError func(*gin.Context, error)) {
	var request boardListRequest
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4<<10)
	if err := c.ShouldBindJSON(&request); err != nil {
		writeError(c, casework.ErrManagedInvalid)
		return
	}
	list, err := casework.UpdateBoardList(c.Request.Context(), casework.BoardListInput{
		TenantID: middleware.GetTenantID(c), UserID: middleware.GetUserID(c), ListID: c.Param("listId"),
		CaseKind: caseKind, Name: request.Name, Status: request.Status, Color: request.Color,
	})
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"list": list})
}

func DeleteInternalWorkBoardList(c *gin.Context) {
	deleteBoardList(c, casework.Kind, writeBoardListError)
}

func deleteBoardList(c *gin.Context, caseKind string, writeError func(*gin.Context, error)) {
	if err := casework.DeleteBoardListFor(c.Request.Context(), middleware.GetTenantID(c), caseKind, c.Param("listId")); err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func ReorderInternalWorkBoardLists(c *gin.Context) {
	reorderBoardLists(c, casework.Kind, writeBoardListError)
}

func reorderBoardLists(c *gin.Context, caseKind string, writeError func(*gin.Context, error)) {
	var request struct {
		ListIDs []string `json:"list_ids"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4<<10)
	if err := c.ShouldBindJSON(&request); err != nil || len(request.ListIDs) == 0 || len(request.ListIDs) > casework.BoardMaxLists {
		writeError(c, casework.ErrManagedInvalid)
		return
	}
	lists, err := casework.ReorderBoardListsFor(c.Request.Context(), middleware.GetTenantID(c), caseKind, request.ListIDs)
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"lists": lists})
}

// MoveInternalWorkBoardCard puts a card where it was dropped: before
// before_id, or at the end of the list. A list of another status changes the
// work's status in the same transaction.
func MoveInternalWorkBoardCard(c *gin.Context) {
	var request struct {
		ListID     string `json:"list_id"`
		BeforeID   string `json:"before_id"`
		FromStatus string `json:"from_status"`
		Version    uint64 `json:"version"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4<<10)
	if err := c.ShouldBindJSON(&request); err != nil || len(request.ListID) > 36 || len(request.BeforeID) > 36 || len(request.FromStatus) > 20 {
		writeBoardError(c, casework.ErrManagedInvalid)
		return
	}
	actor := staffName(c)
	result, err := casework.MoveBoardCard(c.Request.Context(), casework.BoardMoveInput{
		TenantID: middleware.GetTenantID(c), UserID: middleware.GetUserID(c), CaseID: c.Param("caseId"),
		ListID: strings.TrimSpace(request.ListID), BeforeID: strings.TrimSpace(request.BeforeID),
		FromStatus: strings.TrimSpace(request.FromStatus), Version: request.Version,
		LegacyStatus: func(tx *gorm.DB, work models.CustomerCase, status string, at time.Time) error {
			// Same change and history line as the case editor's status field.
			updates := map[string]any{"status": status, "resolved_at": nil, "updated_at": at}
			if status == customercases.StatusResolved || status == customercases.StatusCancelled {
				updates["resolved_at"] = at
			}
			if err := tx.Model(&models.CustomerCase{}).Where("tenant_id = ? AND id = ?", work.TenantID, work.ID).Updates(updates).Error; err != nil {
				return err
			}
			if err := customercases.AddEventTx(tx, work, "status", actor,
				fmt.Sprintf("%s → %s", customercases.StatusLabel(work.Status), customercases.StatusLabel(status))); err != nil {
				return err
			}
			return appendCustomerCaseAudit(tx, c, work.ID, work.Title, at)
		},
	})
	if err != nil {
		writeBoardError(c, err)
		return
	}
	c.JSON(http.StatusOK, boardMoveWithAssigneeAvatar(c, result))
}

type managedWorkBoardItem struct {
	casework.ManagedWorkView
	AssigneeAvatar string `json:"assignee_avatar"`
}

type boardMoveResponse struct {
	casework.BoardMoveResult
	Item managedWorkBoardItem `json:"item"`
}

func boardMoveWithAssigneeAvatar(c *gin.Context, result casework.BoardMoveResult) boardMoveResponse {
	views := []customerCaseView{{CustomerCase: result.Item.CustomerCase}}
	resolveBoardAssigneeAvatars(db.DB.WithContext(c.Request.Context()), middleware.GetTenantID(c), views)
	return boardMoveResponse{
		BoardMoveResult: result,
		Item:            managedWorkBoardItem{ManagedWorkView: result.Item, AssigneeAvatar: views[0].AssigneeAvatar},
	}
}

func resolveBoardAssigneeAvatars(conn *gorm.DB, tenantID string, views []customerCaseView) {
	channelIDs := make(map[string]struct{})
	for _, view := range views {
		if view.AssigneeZaloID != "" && view.ChannelID != "" {
			channelIDs[view.ChannelID] = struct{}{}
		}
	}
	channelsByID := make(map[string]complaintChannel, len(channelIDs))
	if len(channelIDs) > 0 {
		ids := make([]string, 0, len(channelIDs))
		for id := range channelIDs {
			ids = append(ids, id)
		}
		var channels []complaintChannel
		if err := conn.Model(&models.Channel{}).Select("id", "channel_type", "external_id").
			Where("tenant_id = ? AND id IN ?", tenantID, ids).Find(&channels).Error; err != nil {
			log.Printf("[Board] load assignee channels: %v", err)
			return
		}
		for _, channel := range channels {
			channelsByID[channel.ID] = channel
		}
		for i := range views {
			channelID := views[i].ChannelID
			// A retained case can have a sender ID scoped to a deleted channel.
			if channelID != "" && channelsByID[channelID].ID == "" {
				views[i].AssigneeZaloID = ""
			}
		}
	}
	if err := resolveCaseAssigneeAvatars(conn, tenantID, views, channelsByID); err != nil {
		log.Printf("[Board] load assignee avatars: %v", err)
	}
}

func writeBoardError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, casework.ErrBoardLastList):
		c.JSON(http.StatusConflict, gin.H{"error": "board_last_list", "message": "Mỗi nhóm trạng thái Cần làm, Đang làm, Đã xong cần giữ ít nhất một cột."})
	case errors.Is(err, casework.ErrBoardStatusMismatch):
		c.JSON(http.StatusConflict, gin.H{"error": "board_status_mismatch", "message": "Trạng thái việc vừa thay đổi. Bảng đã được tải lại."})
	case errors.Is(err, casework.ErrBoardStale):
		c.JSON(http.StatusConflict, gin.H{"error": "board_stale", "message": "Bảng vừa được người khác sắp xếp lại. Bảng đã được tải lại."})
	default:
		writeManagedWorkError(c, err)
	}
}

func writeBoardListError(c *gin.Context, err error) {
	if errors.Is(err, casework.ErrManagedInvalid) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_board_list", "message": "Tên cột cần từ 1 đến 60 ký tự, tối đa 20 cột."})
		return
	}
	writeBoardError(c, err)
}
