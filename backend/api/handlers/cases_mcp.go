package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/vietbui/chat-quality-agent/agentswitch"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/customercases"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"gorm.io/gorm"
)

// complaintsOffMessage is the tool's answer when complaint handling is off.
const complaintsOffMessage = "Kênh này chưa bật ghi nhận khiếu nại. Hãy nói với khách em sẽ chuyển thông tin cho nhân viên phụ trách."

const (
	complaintMCPToolName = "complaint_record"
	resourceComplaints   = "complaints"
)

// complaintMCPTool records a problem the person in the chat reports. The
// backend compares it with their earlier cases (decision model, task prompt
// complaint_case_match) and either opens a case or adds to the old one, and
// tells staff. How the bot talks about it is in the editable task prompt
// complaint_bot_guide.
func complaintMCPTool() erpMCPTool {
	str := func(desc string) gin.H { return gin.H{"type": "string", "description": desc} }
	return worded(toolWords(engine.PromptToolComplaintRecord, nil), erpMCPTool{
		Name: complaintMCPToolName,
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"type":          gin.H{"type": "string", "enum": customercases.Types, "description": "complaint (phàn nàn dịch vụ/thái độ), delivery (giao sai/thiếu/chậm), product_defect (hàng lỗi/hỏng), price, payment (tiền, công nợ, chứng từ), staff_request (cần nhân viên), other."},
				"severity":      gin.H{"type": "string", "enum": []string{"low", "medium", "high"}, "description": "high khi khách bức xúc, sai tiền, có nguy cơ mất đơn hoặc cần xử lý trong ngày."},
				"title":         str("Một câu ngắn nêu vấn đề."),
				"detail":        str("Chi tiết: đơn nào, sản phẩm nào, chuyện gì xảy ra, khách muốn gì, và những gì đọc được trong ảnh khách gửi."),
				"evidence":      str("Nguyên văn lời khách."),
				"customer_code": str("Chỉ dùng khi nhân viên báo vấn đề thay cho một khách: mã khách hàng đó."),
			},
			"required":             []string{"title", "detail"},
			"additionalProperties": false,
		},
		resource: resourceComplaints,
	})
}

// staffComplaintNeedCode answers staff who report a problem without saying whose.
const staffComplaintNeedCode = "Chưa ghi nhận: người nhắn là nhân viên, không phải khách hàng. Hỏi mã khách hàng cần ghi nhận rồi gọi lại với customer_code."

type complaintArgs struct {
	Type         string `json:"type"`
	Severity     string `json:"severity"`
	Title        string `json:"title"`
	Detail       string `json:"detail"`
	Evidence     string `json:"evidence"`
	CustomerCode string `json:"customer_code"`
}

const zaloGroupComplaintAccessChanged = "Nhóm hoặc người gửi không còn quyền ghi nhận khiếu nại."

const complaintUnavailable = "Chưa ghi nhận được lúc này. Hãy xin lỗi khách và nói em sẽ chuyển ngay cho nhân viên."

// recordComplaint is customercases.Record; replaced in tests.
var recordComplaint = customercases.Record

func handleComplaintTool(ctx context.Context, tenantID, agentType, permissionToken string, rawArgs map[string]json.RawMessage) gin.H {
	result := func(body any, failed bool) gin.H {
		data, _ := json.Marshal(body)
		return erpMCPResult(data, failed)
	}
	if permissionToken == "" {
		return result(gin.H{"error": "forbidden_token"}, true)
	}
	cfg, _ := config.Load()
	permissions, err := engine.VerifyPermissionToken(permissionToken, cfg.EncryptionKey)
	if err != nil || permissions.TenantID != tenantID || permissions.AgentType != agentType {
		return result(gin.H{"error": "forbidden_token"}, true)
	}
	var args complaintArgs
	if data, err := json.Marshal(rawArgs); err != nil || json.Unmarshal(data, &args) != nil {
		return result(gin.H{"error": "invalid_arguments", "message": "Tham số không hợp lệ."}, true)
	}
	report, refusal, err := complaintReport(ctx, permissions, args)
	if err != nil {
		// A database error is not a refusal: the model apologises and hands
		// the turn to staff, as when the write itself fails.
		log.Printf("[cases] complaint_record: %v", err)
		auditComplaint(tenantID, permissions, 500, 0)
		return result(gin.H{"error": "complaint_unavailable", "message": complaintUnavailable}, true)
	}
	if refusal == "" && permissions.Simulate {
		return result(simulateComplaint(ctx, permissions, report))
	}
	if refusal != "" {
		if !permissions.Simulate && permissions.PersonalZalo && permissions.ZaloGroupID == "" && permissions.AgentType == "private" &&
			permissions.Complaints && permissions.ComplaintTurnID != "" && db.RedisClient != nil {
			_ = db.RedisClient.Set(ctx, personalZaloComplaintRefusalKey(permissions.ComplaintTurnID), refusal, time.Minute).Err()
		}
		return result(gin.H{"status": "error", "message": refusal}, true)
	}
	// Photo evidence: the same choice on every surface and runtime
	// (customercases/complaint_photos.go); only where the candidates come
	// from differs.
	photoChat := complaintPhotoChatOfPermission(permissions)
	candidates, chatText := complaintToolPhotoCandidates(ctx, permissions, photoChat, report.TurnID)
	casePhotos := customercases.ReportPhotos(ctx, report, chatText, candidates)
	report.Images = customercases.ComplaintPhotoImages(casePhotos)
	out, err := recordComplaint(ctx, report)
	if errors.Is(err, customercases.ErrGroupScopeChanged) {
		// As when the live grant refuses the turn up front.
		return result(gin.H{"status": "error", "message": zaloGroupComplaintAccessChanged}, true)
	}
	if err != nil {
		log.Printf("[cases] complaint_record failed for %s/%s: %v", report.SubjectType, report.SubjectID, err)
		auditComplaint(tenantID, permissions, 500, 0)
		return result(gin.H{"error": "complaint_unavailable", "message": complaintUnavailable}, true)
	}
	auditComplaint(tenantID, permissions, 200, 1)
	if len(casePhotos) > 0 {
		source := "zalo_oa"
		if permissions.PersonalZalo {
			source = "chatbot"
		}
		customercases.FinishComplaintPhotos(ctx, photoChat, report.TurnID, source, casePhotos, out.Case)
	}
	log.Printf("[cases] %s case %s for %s/%s (staff_notified=%t, %s)", out.Action, out.Case.ID, report.SubjectType, report.SubjectID, out.StaffNotified, out.Reason)
	// A group's case is the group's own, and its open cases are already in
	// the group's prompt: the view is the same in a group and in a 1:1 chat.
	body := gin.H{"status": "success", "action": out.Action, "staff_notified": out.StaffNotified,
		"case": customercases.ViewForBot(out.Case)}
	if out.DeliveryStatus != "" {
		body["delivery_status"] = out.DeliveryStatus
	}
	if !out.StaffNotified {
		body["note"] = "Đã lưu vấn đề nhưng chưa báo trực tiếp được nhân viên. Chỉ nói với khách là em đã ghi nhận; không hứa nhân viên sẽ liên hệ ngay."
	}
	return result(body, false)
}

// complaintReport builds the report for the chat the token pins. It returns
// a refusal message when the report may not be recorded, and an error when
// that could not be checked (a database error).
func complaintReport(ctx context.Context, p *engine.GroupPermissionContext, args complaintArgs) (customercases.Report, string, error) {
	if p.ChannelID == "" || p.ZaloUserID == "" {
		return customercases.Report{}, "Không xác định được cuộc trò chuyện để ghi nhận.", nil
	}
	// The worker signs Complaints only when the channel switch is on and the
	// complaint guide rides on the system prompt; a flow calling the tool
	// outside that cannot write cases.
	if !p.Complaints || p.DryRun || !p.ToolAllowed(complaintMCPToolName) {
		return customercases.Report{}, complaintsOffMessage, nil
	}
	if strings.TrimSpace(args.Title) == "" && strings.TrimSpace(args.Detail) == "" {
		return customercases.Report{}, "Cần title hoặc detail mô tả vấn đề.", nil
	}
	r := customercases.Report{
		TenantID: p.TenantID, ChannelID: p.ChannelID, ZaloUserID: p.ZaloUserID, ZaloGroupID: p.ZaloGroupID,
		SubjectType: "user", SubjectID: p.ZaloUserID, CustomerCode: p.CustomerCode,
		Source: customercases.SourceBot, TurnID: p.TurnID, Retry: p.Retry, Type: args.Type, Severity: args.Severity,
		Title: args.Title, Detail: args.Detail, Evidence: args.Evidence,
		Mentions: p.ComplaintMentions,
	}
	if p.ComplaintEvidence != nil {
		r.LinkEvidence = *p.ComplaintEvidence
	}
	personalDirectStaff := p.PersonalZalo && p.ZaloGroupID == "" && p.AgentType == "private"
	if p.PersonalZalo {
		if p.ComplaintTurnID == "" {
			return customercases.Report{}, "Không xác định được tin nhắn để ghi nhận.", nil
		}
		r.TurnID, r.Retry = p.ComplaintTurnID, true
	}
	if personalDirectStaff && (p.ComplaintCustomerCode == "" || p.ComplaintStaffID == "" || db.DB == nil) {
		return customercases.Report{}, personalZaloComplaintNeedCode, nil
	}
	if p.ZaloGroupID == "" && p.AgentType == "private" && !personalDirectStaff && strings.TrimSpace(args.CustomerCode) == "" {
		// The case is a customer's: staff who report it in their own chat say
		// whose, on the OA as on personal Zalo. They are never that customer.
		return customercases.Report{}, staffComplaintNeedCode, nil
	}
	// A group's cases belong to the group, whoever reports them in it.
	if p.ZaloGroupID != "" {
		r.SubjectType, r.SubjectID = "group", p.ZaloGroupID
	}
	if db.DB != nil {
		var ch models.Channel
		err := db.DB.WithContext(ctx).Select("id, tenant_id, external_id, metadata, channel_type, is_active, personal_zalo_auto_reply_enabled").Where("id = ? AND tenant_id = ?", p.ChannelID, p.TenantID).First(&ch).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return customercases.Report{}, complaintsOffMessage, nil
		}
		if err != nil {
			return customercases.Report{}, "", fmt.Errorf("load the complaint's channel: %w", err)
		}
		if !customercases.EnabledFor(ch.Metadata) {
			return customercases.Report{}, complaintsOffMessage, nil
		}
		// The sender's role and the group's customer come from the live
		// shared policy, never from the token.
		var access engine.ZaloGroupAccess
		if p.ZaloGroupID != "" {
			var ok bool
			var err error
			access, ok, err = liveZaloGroupGrant(ctx, p, true)
			if err != nil {
				return customercases.Report{}, "", fmt.Errorf("check the group grant for group %s: %w", p.ZaloGroupID, err)
			}
			if !ok {
				return customercases.Report{}, zaloGroupComplaintAccessChanged, nil
			}
		}
		if p.PersonalZalo {
			meta, _ := decodeMetadataObject(ch.Metadata)
			scope, _ := meta["sync_scope"].(string)
			groups, _ := meta["personal_zalo_group_reply_enabled"].(bool)
			if p.Simulate {
				// Internbot drafts: the channel's own Internbot switch, not
				// the auto-reply and group-reply settings, decides.
				if ch.ChannelType != "personal_zalo_import" || !ch.IsActive || ch.PersonalZaloAutoReplyEnabled {
					return customercases.Report{}, complaintsOffMessage, nil
				}
				if mode, err := decodePersonalZaloInternbotConfig(ch.Metadata); err != nil || mode.Mode != "internbot" || !mode.Enabled {
					return customercases.Report{}, complaintsOffMessage, nil
				}
			} else if ch.ChannelType != "personal_zalo_import" || !ch.IsActive || !ch.PersonalZaloAutoReplyEnabled ||
				(p.ZaloGroupID == "" && scope == "group") || (p.ZaloGroupID != "" && (!groups || scope == "direct")) {
				return customercases.Report{}, complaintsOffMessage, nil
			}
			settings, err := loadPersonalZaloChatbotSettings(ctx, p.TenantID, agentswitch.SettingKey)
			if err != nil {
				return customercases.Report{}, "", fmt.Errorf("load the chatbot switch: %w", err)
			}
			if !personalZaloChatbotMasterEnabled(settings) {
				return customercases.Report{}, complaintsOffMessage, nil
			}
		}
		switch {
		case p.ZaloGroupID != "":
			// The grant check is this tool's own: it covers the bot that
			// took the turn (Chatbot or Internbot) on either surface.
			serving := func(ctx context.Context) (bool, error) {
				_, ok, err := liveZaloGroupGrant(ctx, p, true)
				return ok, err
			}
			if refusal, err := applyZaloGroupComplaintSource(ctx, ch, access, serving, &r); err != nil || refusal != "" {
				return customercases.Report{}, refusal, err
			}
		case personalDirectStaff:
			if refusal, err := applyPersonalZaloDirectComplaintSource(ctx, ch, p, &r); err != nil || refusal != "" {
				return customercases.Report{}, refusal, err
			}
		default:
			r.ReporterName = zaloPersonName(p.TenantID, p.ZaloUserID, p.AgentType == "private")
			r.CustomerName = r.ReporterName
		}
	}
	if code := strings.TrimSpace(args.CustomerCode); code != "" && p.AgentType == "private" && !personalDirectStaff {
		// Staff reporting for a customer: the case belongs to that customer.
		name, ok := cachedCustomer(p.TenantID, code)
		if !ok {
			return customercases.Report{}, "Không tìm thấy mã khách hàng " + code + ".", nil
		}
		r.CustomerCode, r.CustomerName = code, name
	}
	if !p.PersonalZalo {
		r.SessionID = engine.ResolveActiveSessionID(ctx, p.ChannelID, p.ZaloUserID, p.ZaloGroupID)
	}
	return r, "", nil
}

// applyZaloGroupComplaintSource files a group's report the same way on every
// surface: the group is the customer, under its live primary mã KH, and the
// sender (staff or a member writing as the customer) stays the reporter.
// liveZaloGroupGrant already refused a turn signed for another CRM group or
// another primary, so the live primary is the one the turn was answered for.
func applyZaloGroupComplaintSource(ctx context.Context, ch models.Channel, access engine.ZaloGroupAccess, serving func(context.Context) (bool, error), r *customercases.Report) (string, error) {
	err := r.FileUnderGroup(ctx, access, r.ZaloGroupID, serving)
	if errors.Is(err, customercases.ErrGroupScopeChanged) {
		return "Chưa xác định được đúng nhóm trong CRM để ghi nhận khiếu nại.", nil
	}
	if err != nil {
		return "", err
	}
	if !access.Staff {
		r.ReporterName = zaloPersonName(ch.TenantID, r.ZaloUserID, false)
		return "", nil
	}
	// Staff on any surface: the profile the shared policy matched.
	var name []string
	if userID, owner := strings.CutPrefix(access.StaffID, engine.ZaloOwnerStaffPrefix); owner {
		err = db.DB.WithContext(ctx).Model(&models.User{}).Where("id = ?", userID).Pluck("name", &name).Error
	} else {
		err = db.DB.WithContext(ctx).Model(&models.ZaloWhitelist{}).Where("id = ?", access.StaffID).Pluck("name", &name).Error
	}
	if err != nil {
		return "", fmt.Errorf("read the reporting staff member's name: %w", err)
	}
	if len(name) != 1 {
		return "Chưa xác định được nhân viên đã liên kết với kênh này.", nil
	}
	r.ReporterName = strings.TrimSpace(name[0])
	return "", nil
}

// complaintPhotoChatOfPermission is the chat a complaint_record token pins:
// the group, or the 1:1 chat with the sender.
func complaintPhotoChatOfPermission(p *engine.GroupPermissionContext) customercases.PhotoChat {
	if p.ZaloGroupID != "" {
		return customercases.PhotoChat{TenantID: p.TenantID, ChannelID: p.ChannelID, ThreadType: "group", ThreadID: p.ZaloGroupID}
	}
	return customercases.PhotoChat{TenantID: p.TenantID, ChannelID: p.ChannelID, ThreadType: "user", ThreadID: p.ZaloUserID}
}

// complaintToolPhotoCandidates lists the photos a complaint_record call may
// attach and the recent chat the picker reads. Personal Zalo turns stash
// them when the token is signed (their archive lags and has no sender ids);
// Zalo OA reads them from the message archive.
func complaintToolPhotoCandidates(ctx context.Context, p *engine.GroupPermissionContext, chat customercases.PhotoChat, turnID string) ([]customercases.ComplaintPhoto, string) {
	if p.PersonalZalo {
		stash, _ := customercases.ReadComplaintPhotoStash(ctx, p.TenantID, p.ComplaintTurnID)
		// Another complaint may have claimed a photo since the stash.
		return customercases.UnclaimedPhotos(ctx, chat, turnID, stash.Photos), stash.Chat
	}
	photos := customercases.ArchivedPhotoCandidates(ctx, chat, p.ZaloUserID, turnID)
	if len(photos) == 0 {
		return nil, ""
	}
	return photos, customercases.ArchivedChatText(ctx, chat)
}

// zaloPersonName is the CRM name of a Zalo user: an approved customer or a
// whitelisted staff member.
func zaloPersonName(tenantID, zaloUserID string, staff bool) string {
	records := []any{&models.ZaloCustomer{}, &models.ZaloWhitelist{}}
	if staff {
		slices.Reverse(records)
	}
	for _, record := range records {
		var name []string
		if err := db.DB.Model(record).Where("tenant_id = ? AND zalo_user_id = ?", tenantID, zaloUserID).Order("id").Limit(1).Pluck("name", &name).Error; err == nil && len(name) == 1 && name[0] != "" {
			return name[0]
		}
	}
	return ""
}

func auditComplaint(tenantID string, p *engine.GroupPermissionContext, status, count int) {
	if db.DB != nil {
		writeAuditLog(tenantID, p, resourceComplaints, "", nil, complaintMCPToolName, status, count, "")
	}
}
