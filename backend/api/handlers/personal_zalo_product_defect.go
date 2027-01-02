package handlers

import (
	"context"
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/customercases"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/workers"
	"gorm.io/gorm"
)

// personalZaloProductDefectReport builds the report and returns the photos
// attached to it, for finishPersonalZaloCasePhotos once it is saved. source
// is the bot that took the turn ("personal_zalo" Chatbot or "internbot", of
// that Internbot version); Internbot reports go to its supervisor only. In a
// group with no customer to file under (any more) it returns
// customercases.ErrGroupScopeChanged before any photo is chosen.
func personalZaloProductDefectReport(ctx context.Context, req personalZaloChatbotRequest, channel models.Channel, identity personalZaloERPIdentity, source, version, chat string) (customercases.Report, []personalZaloCasePhoto, error) {
	report := customercases.Report{
		TenantID: req.TenantID, ChannelID: channel.ID, SubjectType: "user", SubjectID: req.SenderID,
		ZaloUserID: req.SenderID, ReporterName: req.SenderName, CustomerName: req.SenderName,
		CustomerCode: identity.Customer.CustomerCode, TurnID: personalZaloComplaintTurnID(req), Detail: req.Text,
		SkipStaffAlert: source == "internbot",
		Mentions:       personalZaloComplaintMentions(req),
		LinkEvidence:   personalZaloCaseEvidence(req),
	}
	if req.ThreadType == personalZaloThreadGroup {
		// A group's defect is the group's case, under the group's mã KH from
		// the sender's shared group access, as on the OA. Without that pin
		// nothing is filed; a database error retries the turn.
		report.ZaloGroupID, report.ChatGroup = req.ThreadID, req.SourceName
		a := req.groupAccess
		if a == nil || identity.CRMGroupID == "" || a.CRMGroupID != identity.CRMGroupID {
			return customercases.Report{}, nil, customercases.ErrGroupScopeChanged
		}
		serving := func(ctx context.Context) (bool, error) {
			_, ok, err := personalGroupDefectChannel(ctx, source, version, channel, req)
			return ok, err
		}
		if err := report.FileUnderGroup(ctx, *a, req.ThreadID, serving); err != nil {
			return customercases.Report{}, nil, err
		}
	}
	// The archive of a personal Zalo chat has no sender ids and lags
	// behind, so the candidates come from the live turn
	// (personal_zalo_case_photos.go); the choice is the shared core's.
	photos := customercases.ReportPhotos(ctx, report, chat, personalZaloCasePhotoCandidates(ctx, req))
	report.Images = customercases.ComplaintPhotoImages(photos)
	return report, photos, nil
}

// canFilePersonalGroupDefect: a database error is returned as such, for the
// gateway to retry the turn, never as "no".
func canFilePersonalGroupDefect(ctx context.Context, source, version string, cfg *config.Config, ch models.Channel, req personalZaloChatbotRequest, identity personalZaloERPIdentity, report customercases.Report) (bool, error) {
	if req.ThreadType != personalZaloThreadGroup {
		return true, nil
	}
	allowed, err := workers.ZaloGroupDefectAllowed(ctx, cfg, ch, req.Text)
	if err != nil || !allowed {
		return false, err
	}
	return currentPersonalGroupDefectAllowed(ctx, source, version, ch, req, identity, report)
}

// personalGroupDefectChannel reloads the channel while the bot that took the
// turn (the Chatbot, or Internbot of the same version) still serves the group.
func personalGroupDefectChannel(ctx context.Context, source, version string, ch models.Channel, req personalZaloChatbotRequest) (models.Channel, bool, error) {
	latest, enabled, err := personalZaloInternalWorkChannel(ctx, ch, req, source)
	if err != nil || !enabled {
		return latest, false, err
	}
	if source == "internbot" {
		mode, err := decodePersonalZaloInternbotConfig(latest.Metadata)
		return latest, err == nil && mode.Version == version, nil
	}
	return latest, true, nil
}

func currentPersonalGroupDefectAllowed(ctx context.Context, source, version string, ch models.Channel, req personalZaloChatbotRequest, identity personalZaloERPIdentity, report customercases.Report) (bool, error) {
	a := req.groupAccess
	if a == nil || !a.Allowed || a.Internal || a.Staff || a.CRMGroupID != identity.CRMGroupID ||
		report.SubjectType != "group" || len(a.CustomerCodes) == 0 || a.CustomerCodes[0] != report.CustomerCode {
		return false, nil
	}
	latest, ok, err := personalGroupDefectChannel(ctx, source, version, ch, req)
	if err != nil || !ok || !customercases.EnabledFor(latest.Metadata) {
		return false, err
	}
	current, err := engine.ResolveZaloGroupAccess(ctx, latest, req.ThreadID, req.SenderID)
	if err != nil {
		return false, err
	}
	return a.Matches(current), nil
}

// personalZaloReportsDefect reports whether the turn of a 1:1 chat is a
// complaint about a product. Nothing is recorded yet.
func personalZaloReportsDefect(ctx context.Context, req personalZaloChatbotRequest) bool {
	ctx = engine.WithAIUsageScope(ctx, engine.AIUsageScope{ChannelID: req.ChannelID, SenderExternalID: req.SenderID, SenderName: req.SenderName, AgentType: "public"})
	defect, err := customercases.IsZaloProductDefectInContext(ctx, req.TenantID, personalZaloComplaintTurnID(req), req.Text, personalZaloCasePhotoChatText(ctx, req))
	return err == nil && defect
}

func handlePersonalZaloProductDefect(c *gin.Context, ctx context.Context, cfg *config.Config, channel models.Channel, req personalZaloChatbotRequest, identity personalZaloERPIdentity, session personalZaloSessionConfig) bool {
	ctx = engine.WithAIUsageScope(ctx, engine.AIUsageScope{ChannelID: req.ChannelID, SenderExternalID: req.SenderID, SenderName: req.SenderName, AgentType: "public"})
	latest := channel
	if req.ThreadType == personalZaloThreadGroup {
		var enabled bool
		var err error
		latest, enabled, err = personalZaloChatbotChannel(ctx, req)
		if err != nil {
			c.Status(http.StatusServiceUnavailable)
			return true
		}
		if !enabled || latest.ExternalID != channel.ExternalID {
			c.Status(http.StatusNoContent)
			return true
		}
		allowed, accessErr := personalZaloGroupAccessForSideEffect(ctx, latest, req)
		if accessErr != nil {
			c.Status(http.StatusServiceUnavailable)
			return true
		}
		if !allowed {
			c.Status(http.StatusNoContent)
			return true
		}
		if !customercases.EnabledFor(latest.Metadata) {
			return false
		}
	}
	turnID := personalZaloComplaintTurnID(req)
	chat := personalZaloCasePhotoChatText(ctx, req)
	isDefect, err := customercases.IsZaloProductDefectInContext(ctx, req.TenantID, turnID, req.Text, chat)
	if err != nil {
		// Nothing is written yet: the gateway asks again.
		personalZaloRetryTurn(c, "defect_check_unavailable")
		return true
	}
	if !isDefect {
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
	report, photos, err := personalZaloProductDefectReport(ctx, req, latest, identity, "personal_zalo", "", chat)
	if errors.Is(err, customercases.ErrGroupScopeChanged) {
		c.Status(http.StatusNoContent)
		return true
	}
	if err != nil {
		c.Status(http.StatusServiceUnavailable)
		return true
	}
	canFile, err := canFilePersonalGroupDefect(ctx, "personal_zalo", "", cfg, latest, req, identity, report)
	if err != nil {
		c.Status(http.StatusServiceUnavailable)
		return true
	}
	if !canFile {
		c.Status(http.StatusNoContent)
		return true
	}
	out, err := customercases.RecordZaloProductDefect(ctx, report)
	if errors.Is(err, customercases.ErrGroupScopeChanged) {
		// The group, the sender's access or the channel changed while the
		// models ran: nothing was saved and the turn stays quiet.
		c.Status(http.StatusNoContent)
		return true
	}
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "complaint_record_unavailable"})
		return true
	}
	customercases.FinishComplaintPhotos(ctx, personalZaloCasePhotoChatOf(req), turnID, "chatbot", photos, out.Case)
	if req.colleague(session).Answered() {
		// Staff who have answered the customer by hand say what comes next.
		c.Status(http.StatusNoContent)
		return true
	}
	sent := out.DeliveryStatus == "sent"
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
		writePersonalZaloGroupReply(c, ctx, cfg.EncryptionKey, req, gin.H{"reply": reply}, identity, personalZaloDirectGrant{})
	} else {
		c.Status(http.StatusNoContent)
	}
	return true
}

func (ai personalZaloAI) handleInternbotProductDefect(c *gin.Context, ctx context.Context, req personalZaloChatbotRequest, mode personalZaloInternbotConfig, identity personalZaloERPIdentity) (bool, int) {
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
	if req.ThreadType == personalZaloThreadGroup {
		allowed, accessErr := personalZaloGroupAccessForSideEffect(ctx, latest, req)
		if accessErr != nil {
			return true, http.StatusServiceUnavailable
		}
		if !allowed {
			return true, http.StatusNoContent
		}
		if !customercases.EnabledFor(latest.Metadata) {
			return false, 0
		}
	}
	turnID := personalZaloComplaintTurnID(req)
	chat := personalZaloCasePhotoChatText(ctx, req)
	isDefect, err := customercases.IsZaloProductDefectInContext(ctx, req.TenantID, turnID, req.Text, chat)
	if err != nil {
		return true, http.StatusServiceUnavailable
	}
	if !isDefect {
		return false, 0
	}
	// Classification can take several seconds. Reload the channel, mode and
	// source-group access immediately before the real case write so a paused
	// Internbot or revoked CRM membership cannot use the earlier snapshot.
	latest, currentMode, err = personalZaloInternbotChannel(ctx, req)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return true, http.StatusNoContent
	}
	if err != nil {
		return true, http.StatusServiceUnavailable
	}
	if currentMode.Version != mode.Version {
		return true, http.StatusNoContent
	}
	if req.ThreadType == personalZaloThreadGroup {
		allowed, accessErr := personalZaloGroupAccessForSideEffect(ctx, latest, req)
		if accessErr != nil {
			return true, http.StatusServiceUnavailable
		}
		if !allowed || !customercases.EnabledFor(latest.Metadata) {
			return true, http.StatusNoContent
		}
	}
	eligible, err := personalZaloInternbotEligible(ctx, latest, req, currentMode)
	if err != nil {
		return true, http.StatusServiceUnavailable
	}
	if !eligible {
		return true, http.StatusNoContent
	}
	report, photos, err := personalZaloProductDefectReport(ctx, req, latest, identity, "internbot", mode.Version, chat)
	if errors.Is(err, customercases.ErrGroupScopeChanged) {
		return true, http.StatusNoContent
	}
	if err != nil {
		return true, http.StatusServiceUnavailable
	}
	canFile, err := canFilePersonalGroupDefect(ctx, "internbot", mode.Version, ai.cfg, latest, req, identity, report)
	if err != nil {
		return true, http.StatusServiceUnavailable
	}
	if !canFile {
		return true, http.StatusNoContent
	}
	out, err := customercases.RecordZaloProductDefect(ctx, report)
	if errors.Is(err, customercases.ErrGroupScopeChanged) {
		return true, http.StatusNoContent
	}
	if err != nil {
		return true, http.StatusServiceUnavailable
	}
	movedNote := customercases.FinishComplaintPhotos(ctx, personalZaloCasePhotoChatOf(req), turnID, "internbot", photos, out.Case)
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
