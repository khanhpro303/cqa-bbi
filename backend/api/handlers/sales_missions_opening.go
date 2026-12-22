package handlers

import (
	"context"
	"errors"
	"log"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"

	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/salesmissions"
)

// The bot writes to the customer first ("Bot nhắn chào hàng trước"): the
// mission form shows where it can (SalesMissionContacts), a saved mission
// with open_first sends its opening in the background (startOpening), and a
// manager can draft or send it by hand (SalesMissionOpening). The sales test
// console has its own, which sends nothing (SalesConsoleOpening).

// runOpening runs a background opening; tests run it inline.
var runOpening = func(fn func()) { go fn() }

// startOpening sends a saved mission's opening when the manager asked the
// bot to write first and it has not tried yet.
func startOpening(tenantID string, m *models.SalesMission) {
	if m == nil || !m.OpenFirst || m.Sandbox || m.Status != salesmissions.StatusActive || m.OpeningStatus != "" {
		return
	}
	m.OpeningStatus = salesmissions.OpeningSending
	id := m.ID
	runOpening(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		salesmissions.StartOpening(ctx, tenantID, id)
	})
}

// SalesMissionContacts lists the chats where the bot can write to a
// customer first.
//
// GET /tenants/:tenantId/sales-missions/contacts?customer=S062[&alert_group_id=][&scope=all|private|group]
func SalesMissionContacts(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	list, err := salesmissions.Contacts(c.Request.Context(), tenantID, c.Query("customer"), strings.TrimSpace(c.Query("alert_group_id")), strings.TrimSpace(c.Query("scope")))
	if err != nil {
		agentServerError(c, "sales mission contacts", err)
		return
	}
	if list == nil {
		list = []salesmissions.Contact{}
	}
	c.JSON(http.StatusOK, gin.H{"contacts": list})
}

// SalesMissionOpening drafts ({"draft":true}) or sends the mission's
// opening message now: the text given, or one the AI writes, in the chat
// given or the best reachable one.
//
// POST /tenants/:tenantId/sales-missions/:missionId/opening
func SalesMissionOpening(c *gin.Context) {
	var req struct {
		Contact string `json:"contact"`
		Text    string `json:"text"`
		Draft   bool   `json:"draft"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || utf8.RuneCountInString(req.Text) > 2000 || len(req.Contact) > 80 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request"})
		return
	}
	tenantID, userID := middleware.GetTenantID(c), middleware.GetUserID(c)
	id := c.Param("missionId")
	ctx, cancel := context.WithTimeout(c.Request.Context(), 90*time.Second)
	defer cancel()
	if req.Draft {
		text, err := salesmissions.DraftOpening(ctx, tenantID, id, req.Contact)
		if err != nil {
			salesOpeningError(c, err, nil)
			return
		}
		c.JSON(http.StatusOK, gin.H{"text": text})
		return
	}
	if _, _, err := salesmissions.Get(ctx, tenantID, id); err != nil {
		salesMissionError(c, err)
		return
	}
	if refuseWhileAgentsOff(c) {
		return
	}
	if !salesmissions.MarkOpening(ctx, tenantID, id) {
		c.JSON(http.StatusConflict, gin.H{"error": "opening_busy", "message": "Bot đang gửi lời chào cho nhiệm vụ này, chờ một chút."})
		return
	}
	m, err := salesmissions.SendOpening(ctx, tenantID, id, salesmissions.OpeningRequest{Contact: req.Contact, Text: req.Text, UserID: userID})
	if err != nil {
		salesOpeningError(c, err, &m)
		return
	}
	db.LogActivity(tenantID, userID, middleware.GetUserEmail(c), "sales_mission.opening", "sales_mission", m.ID, m.Title+" → "+m.OpeningVia, "", c.ClientIP())
	c.JSON(http.StatusOK, gin.H{"mission": salesMissionView{SalesMission: m, StatusLabel: salesmissions.StatusLabel(m.Status)}})
}

func salesOpeningError(c *gin.Context, err error, m *models.SalesMission) {
	var field *salesmissions.FieldError
	view := func() any {
		if m == nil || m.ID == "" {
			return nil
		}
		return salesMissionView{SalesMission: *m, StatusLabel: salesmissions.StatusLabel(m.Status)}
	}
	switch {
	case errors.As(err, &field), errors.Is(err, salesmissions.ErrNotFound):
		salesMissionError(c, err)
	case errors.Is(err, salesmissions.ErrNoContact):
		c.JSON(http.StatusUnprocessableEntity, gin.H{"error": "no_contact", "message": "Khách này chưa có chat nào bot nhắn được.", "mission": view()})
	default:
		message := "Bot chưa nhắn được cho khách."
		if m != nil && m.OpeningError != "" {
			message = "Bot chưa nhắn được cho khách: " + m.OpeningError + "."
		}
		log.Printf("[sales-missions] opening: %v", err)
		c.JSON(http.StatusBadGateway, gin.H{"error": "opening_failed", "message": message, "mission": view()})
	}
}

// SalesConsoleOpening has the bot open a test chat: the AI writes the
// first message as for a real mission; nothing is sent.
//
// POST /tenants/:tenantId/sales-console/sessions/:missionId/opening
func SalesConsoleOpening(c *gin.Context) {
	// group_id: the CRM group the tester plays the customer in ("" = 1:1).
	var req struct {
		GroupID string `json:"group_id"`
	}
	if c.Request.ContentLength != 0 {
		if err := c.ShouldBindJSON(&req); err != nil || len(req.GroupID) > 64 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request"})
			return
		}
	}
	state, ok := salesConsoleMission(c)
	if !ok {
		return
	}
	tenantID := middleware.GetTenantID(c)
	ctx, cancel := context.WithTimeout(c.Request.Context(), 90*time.Second)
	defer cancel()
	groupID := strings.TrimSpace(req.GroupID)
	text, err := salesmissions.SandboxOpening(ctx, tenantID, state.Mission.ID, groupID)
	if err != nil {
		var field *salesmissions.FieldError
		if errors.As(err, &field) || errors.Is(err, salesmissions.ErrNotFound) {
			salesMissionError(c, err)
			return
		}
		log.Printf("[sales-console] opening: %v", err)
		c.JSON(http.StatusBadGateway, gin.H{"error": "console_reply_failed"})
		return
	}
	next, err := loadSalesConsoleState(ctx, tenantID, state.Mission.ID)
	if err != nil {
		salesMissionError(c, err)
		return
	}
	// What the opening was written with (same cache as the opening itself).
	preloaded := openingCustomerContext(ctx, state.Mission.SalesMission, groupID).Tools
	c.JSON(http.StatusOK, gin.H{"reply": text, "state": next, "preloaded": preloaded})
}
