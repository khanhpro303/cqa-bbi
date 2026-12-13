package handlers

import (
	"errors"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/casework"
)

// Kanban lists of the internal work board. Everyone with board access reads
// them; only owners and admins add, rename, reorder or delete lists.

type boardListRequest struct {
	Name   *string `json:"name"`
	Status *string `json:"status"`
	Color  *string `json:"color"`
}

func CreateInternalWorkBoardList(c *gin.Context) {
	var request boardListRequest
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4<<10)
	if err := c.ShouldBindJSON(&request); err != nil {
		writeBoardError(c, casework.ErrManagedInvalid)
		return
	}
	list, err := casework.CreateBoardList(c.Request.Context(), casework.BoardListInput{
		TenantID: middleware.GetTenantID(c), UserID: middleware.GetUserID(c),
		Name: request.Name, Status: request.Status, Color: request.Color,
	})
	if err != nil {
		writeBoardError(c, err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{"list": list})
}

func UpdateInternalWorkBoardList(c *gin.Context) {
	var request boardListRequest
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4<<10)
	if err := c.ShouldBindJSON(&request); err != nil {
		writeBoardError(c, casework.ErrManagedInvalid)
		return
	}
	list, err := casework.UpdateBoardList(c.Request.Context(), casework.BoardListInput{
		TenantID: middleware.GetTenantID(c), UserID: middleware.GetUserID(c), ListID: c.Param("listId"),
		Name: request.Name, Status: request.Status, Color: request.Color,
	})
	if err != nil {
		writeBoardError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"list": list})
}

func DeleteInternalWorkBoardList(c *gin.Context) {
	if err := casework.DeleteBoardList(c.Request.Context(), middleware.GetTenantID(c), c.Param("listId")); err != nil {
		writeBoardError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func ReorderInternalWorkBoardLists(c *gin.Context) {
	var request struct {
		ListIDs []string `json:"list_ids"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4<<10)
	if err := c.ShouldBindJSON(&request); err != nil || len(request.ListIDs) == 0 || len(request.ListIDs) > casework.BoardMaxLists {
		writeBoardError(c, casework.ErrManagedInvalid)
		return
	}
	lists, err := casework.ReorderBoardLists(c.Request.Context(), middleware.GetTenantID(c), request.ListIDs)
	if err != nil {
		writeBoardError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"lists": lists})
}

// PlaceInternalWorkBoardCard saves where a card was dropped inside a list.
func PlaceInternalWorkBoardCard(c *gin.Context) {
	var request struct {
		ListID string `json:"list_id"`
		PrevID string `json:"prev_id"`
		NextID string `json:"next_id"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4<<10)
	if err := c.ShouldBindJSON(&request); err != nil || len(request.ListID) > 36 || len(request.PrevID) > 36 || len(request.NextID) > 36 {
		writeBoardError(c, casework.ErrManagedInvalid)
		return
	}
	placement, renumbered, err := casework.PlaceBoardCard(c.Request.Context(), casework.BoardPlaceInput{
		TenantID: middleware.GetTenantID(c), UserID: middleware.GetUserID(c), CaseID: c.Param("caseId"),
		ListID: strings.TrimSpace(request.ListID), PrevID: strings.TrimSpace(request.PrevID), NextID: strings.TrimSpace(request.NextID),
	})
	if err != nil {
		writeBoardError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"placement": placement, "renumbered": renumbered})
}

func writeBoardError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, casework.ErrBoardLastList):
		c.JSON(http.StatusConflict, gin.H{"error": "board_last_list", "message": "Mỗi nhóm trạng thái Cần làm, Đang làm, Đã xong cần giữ ít nhất một cột."})
	case errors.Is(err, casework.ErrBoardStatusMismatch):
		c.JSON(http.StatusConflict, gin.H{"error": "board_status_mismatch", "message": "Trạng thái việc vừa thay đổi. Bảng đã được tải lại."})
	case errors.Is(err, casework.ErrBoardStale):
		c.JSON(http.StatusConflict, gin.H{"error": "board_stale", "message": "Bảng vừa được người khác sắp xếp lại. Bảng đã được tải lại."})
	case errors.Is(err, casework.ErrManagedInvalid):
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_board_list", "message": "Tên cột cần từ 1 đến 60 ký tự, tối đa 20 cột."})
	default:
		writeManagedWorkError(c, err)
	}
}
