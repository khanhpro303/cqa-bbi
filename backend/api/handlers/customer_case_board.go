package handlers

import (
	"context"
	"errors"
	"fmt"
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

type complaintBoardItem struct {
	ID              string     `json:"id"`
	Status          string     `json:"status"`
	Title           string     `json:"title"`
	Detail          string     `json:"detail,omitempty"`
	ReceiptCode     *string    `json:"receipt_code,omitempty"`
	AssigneeID      string     `json:"assignee_id,omitempty"`
	AssigneeName    string     `json:"assignee_name,omitempty"`
	AssigneeAvatar  string     `json:"assignee_avatar,omitempty" gorm:"-"`
	CustomerName    string     `json:"customer_name,omitempty"`
	CustomerCode    string     `json:"customer_code,omitempty"`
	Severity        string     `json:"severity,omitempty"`
	Type            string     `json:"type,omitempty"`
	Stream          string     `json:"stream,omitempty"`
	CreatedAt       time.Time  `json:"created_at"`
	ComplaintDueAt  *time.Time `json:"complaint_due_at,omitempty"`
	ResolvedAt      *time.Time `json:"resolved_at,omitempty"`
	AttachmentCount int        `json:"attachment_count"`
}

type complaintBoardRow struct {
	Card                complaintBoardItem `gorm:"embedded"`
	Images              string
	ChannelID           string
	AssigneeWhitelistID string
	AssigneeZaloID      string
}

func ListCustomerCaseBoard(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	conn := db.DB.WithContext(c.Request.Context())
	var rows []complaintBoardRow
	if err := caseAccessQuery(c, conn.Model(&models.CustomerCase{})).
		Select("id, status, title, detail, receipt_code, assignee_id, assignee_name, customer_name, customer_code, severity, type, stream, created_at, complaint_due_at, resolved_at, images, channel_id, assignee_whitelist_id, assignee_zalo_id").
		Where("tenant_id = ? AND case_kind = ?", tenantID, customercases.CaseKindComplaint).
		Order("created_at, id").Find(&rows).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "load_cases_failed"})
		return
	}
	items := make([]complaintBoardItem, 0, len(rows))
	views := make([]customerCaseView, 0, len(rows))
	for _, row := range rows {
		item := row.Card
		item.AttachmentCount = len(customercases.ParseImages(row.Images))
		items = append(items, item)
		views = append(views, customerCaseView{CustomerCase: models.CustomerCase{
			ChannelID: row.ChannelID, AssigneeID: item.AssigneeID,
			AssigneeWhitelistID: row.AssigneeWhitelistID, AssigneeZaloID: row.AssigneeZaloID,
		}})
	}
	resolveBoardAssigneeAvatars(conn, tenantID, views)
	for i := range items {
		items[i].AssigneeAvatar = views[i].AssigneeAvatar
	}
	lists, err := casework.ListBoardListsFor(c.Request.Context(), tenantID, customercases.CaseKindComplaint)
	if err != nil {
		writeComplaintBoardError(c, err)
		return
	}
	visibleCases := caseAccessQuery(c, conn.Model(&models.CustomerCase{})).
		Select("id").Where("tenant_id = ? AND case_kind = ?", tenantID, customercases.CaseKindComplaint)
	placements, err := casework.BoardRanksForVisibleCases(c.Request.Context(), tenantID, customercases.CaseKindComplaint, visibleCases)
	if err != nil {
		writeComplaintBoardError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"data": items, "total": len(items), "lists": lists, "placements": placements,
		"can_edit_lists": middleware.IsTenantManager(c),
	})
}

func CreateCustomerCaseBoardList(c *gin.Context) {
	createBoardList(c, customercases.CaseKindComplaint, writeComplaintBoardError)
}

func UpdateCustomerCaseBoardList(c *gin.Context) {
	updateBoardList(c, customercases.CaseKindComplaint, writeComplaintBoardError)
}

func DeleteCustomerCaseBoardList(c *gin.Context) {
	deleteBoardList(c, customercases.CaseKindComplaint, writeComplaintBoardError)
}

func ReorderCustomerCaseBoardLists(c *gin.Context) {
	reorderBoardLists(c, customercases.CaseKindComplaint, writeComplaintBoardError)
}

func MoveCustomerCaseBoardCard(c *gin.Context) {
	var request struct {
		ListID     string `json:"list_id"`
		BeforeID   string `json:"before_id"`
		FromStatus string `json:"from_status"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4<<10)
	if err := c.ShouldBindJSON(&request); err != nil || len(request.ListID) > 36 || len(request.BeforeID) > 36 || len(request.FromStatus) > 20 {
		writeBoardError(c, casework.ErrManagedInvalid)
		return
	}
	tenantID, actor := middleware.GetTenantID(c), staffName(c)
	visible := func(tx *gorm.DB, caseID string) error {
		var found models.CustomerCase
		return caseAccessQuery(c, tx).Select("id").
			Where("tenant_id = ? AND case_kind = ? AND id = ?", tenantID, customercases.CaseKindComplaint, caseID).Take(&found).Error
	}
	result, err := casework.MoveBoardCard(c.Request.Context(), casework.BoardMoveInput{
		TenantID: tenantID, UserID: middleware.GetUserID(c), CaseID: c.Param("caseId"), CaseKind: customercases.CaseKindComplaint,
		ListID: strings.TrimSpace(request.ListID), BeforeID: strings.TrimSpace(request.BeforeID), FromStatus: strings.TrimSpace(request.FromStatus),
		RequireVisible: visible,
		LoadItem: func(ctx context.Context, caseID string) (casework.ManagedWorkView, error) {
			var item models.CustomerCase
			err := caseAccessQuery(c, db.DB.WithContext(ctx)).Where("tenant_id = ? AND case_kind = ? AND id = ?", tenantID, customercases.CaseKindComplaint, caseID).Take(&item).Error
			return casework.ManagedWorkView{CustomerCase: item, AttachmentCount: len(customercases.ParseImages(item.Images))}, err
		},
		LegacyStatus: func(tx *gorm.DB, work models.CustomerCase, status string, at time.Time) error {
			updates := map[string]any{"status": status, "resolved_at": nil, "updated_at": at}
			if status == customercases.StatusResolved || status == customercases.StatusCancelled {
				updates["resolved_at"] = at
			}
			if err := tx.Model(&models.CustomerCase{}).Where("tenant_id = ? AND case_kind = ? AND id = ?", tenantID, customercases.CaseKindComplaint, work.ID).Updates(updates).Error; err != nil {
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
		if errors.Is(err, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "not_found"})
			return
		}
		writeComplaintBoardError(c, err)
		return
	}
	c.JSON(http.StatusOK, boardMoveWithAssigneeAvatar(c, result))
}

func writeComplaintBoardError(c *gin.Context, err error) {
	if errors.Is(err, casework.ErrManagedInvalid) {
		writeBoardListError(c, err)
		return
	}
	if errors.Is(err, casework.ErrBoardLastList) {
		c.JSON(http.StatusConflict, gin.H{"error": "board_last_list", "message": "Mỗi nhóm trạng thái Mới, Đang xử lý, Đã xử lý cần giữ ít nhất một cột."})
		return
	}
	writeBoardError(c, err)
}
