package handlers

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/customercases"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"gorm.io/gorm"
)

// personalZaloProductDefectReport builds the report and returns the photos
// attached to it, for finishPersonalZaloCasePhotos once it is saved.
func personalZaloProductDefectReport(ctx context.Context, req personalZaloChatbotRequest, channel models.Channel, identity personalZaloERPIdentity, supervisorOnly bool, chat string) (customercases.Report, []personalZaloCasePhoto) {
	report := customercases.Report{
		TenantID: req.TenantID, ChannelID: channel.ID, SubjectType: "user", SubjectID: req.SenderID,
		ZaloUserID: req.SenderID, ReporterName: req.SenderName, CustomerName: req.SenderName,
		CustomerCode: identity.Customer.CustomerCode, TurnID: personalZaloComplaintTurnID(req), Detail: req.Text,
		SkipStaffAlert: supervisorOnly,
		Mentions:       personalZaloComplaintMentions(req),
		LinkEvidence:   personalZaloCaseEvidence(req),
	}
	if req.ThreadType == personalZaloThreadGroup {
		// Keep the same privacy boundary as the personal Zalo complaint tool.
		// A customer who is not established as a CRM member keeps a user case.
		report.ZaloGroupID, report.ChatGroup = req.ThreadID, req.SourceName
		report.SubjectOnly = true
		if supervisorOnly && identity.CRMGroupID != "" {
			group, err := resolvePersonalZaloIdentityPermissions(ctx, req, identity)
			if err == nil && group.CustomerCode != "" {
				report.SubjectType, report.SubjectID = "group", req.ThreadID
				report.CustomerCode, report.CustomerName = group.CustomerCode, req.SourceName
				report.SubjectOnly, report.MatchCustomerOnly = false, true
			}
		}
	}
	since := time.Now().Add(-complaintImageWindow)
	if last := customercases.LastBotReportAt(ctx, report.TenantID, report.SubjectType, report.SubjectID, report.ZaloUserID); last.After(since) {
		since = last
	}
	// The archive of a personal Zalo chat has no sender ids and lags
	// behind, so the photos come from the live turn (personal_zalo_case_photos.go).
	photos := selectPersonalZaloCasePhotos(ctx, req.TenantID, req.Text, chat, personalZaloCasePhotoCandidates(ctx, req), since)
	report.Images = personalZaloCaseImages(photos)
	return report, photos
}

func handlePersonalZaloProductDefect(c *gin.Context, ctx context.Context, cfg *config.Config, channel models.Channel, req personalZaloChatbotRequest, identity personalZaloERPIdentity, session personalZaloSessionConfig) bool {
	ctx = engine.WithAIUsageScope(ctx, engine.AIUsageScope{ChannelID: req.ChannelID, SenderExternalID: req.SenderID, SenderName: req.SenderName, AgentType: "public"})
	turnID := personalZaloComplaintTurnID(req)
	chat := personalZaloCasePhotoChatText(ctx, req)
	if !customercases.IsZaloProductDefectInContext(ctx, req.TenantID, turnID, req.Text, chat) {
		return false
	}
	latest, enabled, err := personalZaloChatbotChannel(ctx, req)
	if err != nil {
		c.Status(http.StatusServiceUnavailable)
		return true
	}
	if !enabled || latest.ExternalID != channel.ExternalID {
		c.Status(http.StatusNoContent)
		return true
	}
	approved, err := personalZaloThreadApproved(ctx, req)
	if err != nil {
		c.Status(http.StatusServiceUnavailable)
		return true
	}
	if !approved {
		c.Status(http.StatusNoContent)
		return true
	}
	report, photos := personalZaloProductDefectReport(ctx, req, latest, identity, false, chat)
	out, err := customercases.RecordZaloProductDefect(ctx, report)
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "complaint_record_unavailable"})
		return true
	}
	finishPersonalZaloCasePhotos(ctx, personalZaloCasePhotoChatOf(req), turnID, "chatbot", photos, out.Case)
	sent := out.DeliveryStatus == "sent"
	if !out.StaffNotified && personalZaloHasHandoverDestination(latest) {
		sent = customercases.DeliverComplaintFallback(ctx, req.TenantID, turnID, func(deliveryKey string, observe engine.HandoverDeliveryObserver) bool {
			req.ComplaintDeliveryKey = deliveryKey
			handover := sendPersonalZaloComplaintHandover(ctx, cfg, latest, req, "Khách báo lỗi sản phẩm", out.StaffAction(), observe)
			return handover != personalZaloHandoverUnavailable && handover != ""
		})
	}
	reply := personalZaloCaseRecorded
	if sent {
		reply += " Em đã chuyển thông tin cho nhân viên phụ trách ạ."
	}
	if req.ThreadType == personalZaloThreadUser {
		if identity.Customer.ID != "" && out.Case.ReceiptCode != nil && !out.Case.Private {
			reply += " Mã tiếp nhận #" + *out.Case.ReceiptCode + "."
		}
		writePersonalZaloDirectReply(c, cfg.EncryptionKey, req, gin.H{"reply": reply}, identity, personalZaloDirectGrant{})
	} else if session.GroupAssistantMode || personalZaloGroupMessageAddressed(req, session) {
		c.JSON(http.StatusOK, gin.H{"reply": reply})
	} else {
		c.Status(http.StatusNoContent)
	}
	return true
}

func (ai personalZaloAI) handleInternbotProductDefect(c *gin.Context, ctx context.Context, req personalZaloChatbotRequest, mode personalZaloInternbotConfig, identity personalZaloERPIdentity) (bool, int) {
	turnID := personalZaloComplaintTurnID(req)
	chat := personalZaloCasePhotoChatText(ctx, req)
	if !customercases.IsZaloProductDefectInContext(ctx, req.TenantID, turnID, req.Text, chat) {
		return false, 0
	}
	latest, currentMode, err := personalZaloInternbotChannel(ctx, req)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return true, http.StatusNoContent
	}
	if err != nil {
		return true, http.StatusServiceUnavailable
	}
	if currentMode.Version != mode.Version {
		return true, http.StatusNoContent
	}
	eligible, err := personalZaloInternbotEligible(ctx, latest, req, currentMode)
	if err != nil {
		return true, http.StatusServiceUnavailable
	}
	if !eligible {
		return true, http.StatusNoContent
	}
	report, photos := personalZaloProductDefectReport(ctx, req, latest, identity, true, chat)
	out, err := customercases.RecordZaloProductDefect(ctx, report)
	if err != nil {
		return true, http.StatusServiceUnavailable
	}
	movedNote := finishPersonalZaloCasePhotos(ctx, personalZaloCasePhotoChatOf(req), turnID, "internbot", photos, out.Case)
	if out.StaffNotified {
		return true, http.StatusNoContent
	}
	action := out.StaffAction() + " Kiểm tra lỗi sản phẩm và phản hồi khách."
	if movedNote != "" {
		action += " " + movedNote
	}
	text := formatPersonalZaloInternbotDraft(req, personalZaloCaseRecorded, true, "", action)
	delivery, err := buildPersonalZaloInternbotDelivery(ai.cfg.EncryptionKey, req, currentMode, identity, personalZaloDirectGrant{}, text, nil, out.EventID)
	if err != nil {
		return true, http.StatusServiceUnavailable
	}
	c.JSON(http.StatusOK, gin.H{"internbot_delivery": delivery})
	return true, http.StatusOK
}
