package reconciliation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
)

// oaRecipientPattern matches the OA user and group ids the OA file sender accepts.
var oaRecipientPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

// Scheduled sends are the "Gửi đối soát định kỳ" job: staff choose the
// sending channel, the customers (mã KH) and how each one receives the file.
// Nothing here changes how the chatbot tool authorizes a request. Direct
// (1:1) deliveries go through Authorize unchanged, with the customer's own
// verified Zalo identity standing in for the inbound sender. Group
// deliveries have no sender, so they apply the same channel, approval,
// "cần quản lý" and code rules to the CRM group itself.

// Scheduled delivery routes chosen per customer.
const (
	ViaDirect = "direct"
	ViaGroup  = "group"
)

// ScheduledRecipient is one customer row of a job, as saved by staff.
type ScheduledRecipient struct {
	Via          string
	CustomerID   string // zalo_customers.id, for ViaDirect
	CRMGroupID   string // crm_groups.id, for ViaGroup
	CustomerCode string
}

// ScheduledDestination is where one file may go right now.
type ScheduledDestination struct {
	Channel      models.Channel
	Mode         string // ModeOA, ModeChatbot or ModeInternbot
	ThreadID     string // OA user id, personal Zalo user id, or Zalo group id
	IsGroup      bool
	CustomerCode string
	// SupervisorDraft: ThreadID is the Internbot supervisor group, which
	// gets the file as a draft for staff to pass on. CustomerThreadID and
	// CustomerIsGroup name the customer's chat the draft is for.
	SupervisorDraft  bool
	CustomerThreadID string
	CustomerIsGroup  bool
}

// supervisorDraft turns a customer destination on an Internbot channel into
// the supervisor-group draft that carries it.
func (d ScheduledDestination) supervisorDraft() (ScheduledDestination, error) {
	if d.Mode != ModeInternbot {
		return d, nil
	}
	group := internbotSupervisorGroup(d.Channel)
	if group == "" {
		return ScheduledDestination{}, scheduledErr("internbot_not_ready", "Kênh Internbot chưa cấu hình nhóm giám thị.")
	}
	d.CustomerThreadID, d.CustomerIsGroup = d.ThreadID, d.IsGroup
	d.ThreadID, d.IsGroup, d.SupervisorDraft = group, true, true
	return d, nil
}

// ScheduledError explains in plain Vietnamese why a customer cannot receive
// the file now. Code is stable for the UI and tests.
type ScheduledError struct {
	Code string
	Text string
}

func (e *ScheduledError) Error() string { return e.Text }

func scheduledErr(code, text string) error { return &ScheduledError{Code: code, Text: text} }

// ScheduledReason returns the plain-language reason of err.
func ScheduledReason(err error) (string, string) {
	var se *ScheduledError
	if errors.As(err, &se) {
		return se.Code, se.Text
	}
	return "check_failed", "Không kiểm tra được quyền gửi, thử lại sau."
}

// SourceReady reports whether this deployment reads reconciliation files
// from Google Drive for the tenant.
func SourceReady(tenantID string) bool { return Discoverable(tenantID) }

// ScheduledSenderMode is the reconciliation mode a sending channel uses, or
// a reason it cannot send. A personal Zalo channel running the chatbot needs
// auto-reply on, like the chatbot tool; one running Internbot sends each
// file as a draft to its supervisor group, as Internbot does with replies.
func ScheduledSenderMode(ctx context.Context, database *gorm.DB, channel models.Channel) (string, error) {
	if !channel.IsActive {
		return "", scheduledErr("channel_inactive", "Kênh đang tắt.")
	}
	mode := ""
	switch channel.ChannelType {
	case "zalo_oa":
		mode = ModeOA
		if !channel.AutoReplyEnabled {
			return "", scheduledErr("oa_bot_off", "Kênh Zalo OA đang tắt chatbot (tự động trả lời).")
		}
	case "personal_zalo_import":
		mode = ModeChatbot
		var metadata struct {
			Mode string `json:"chatbot_mode"`
		}
		if channel.Metadata != "" && json.Unmarshal([]byte(channel.Metadata), &metadata) != nil {
			return "", scheduledErr("channel_config", "Cấu hình kênh bị lỗi.")
		}
		if metadata.Mode == "internbot" {
			if !personalIDPattern.MatchString(channel.ExternalID) {
				return "", scheduledErr("not_connected", "Kênh Zalo cá nhân chưa đăng nhập tài khoản.")
			}
			if !internbotDraftReady(channel) {
				return "", scheduledErr("internbot_not_ready", "Kênh Internbot chưa bật hoặc chưa cấu hình nhóm giám thị.")
			}
			mode = ModeInternbot
			break
		}
		if metadata.Mode != "" && metadata.Mode != "chatbot" {
			return "", scheduledErr("channel_config", "Kênh không ở chế độ Chatbot.")
		}
		if !channel.PersonalZaloAutoReplyEnabled {
			return "", scheduledErr("personal_bot_off", "Kênh Zalo cá nhân đang tắt chatbot (tự động trả lời).")
		}
		if !personalIDPattern.MatchString(channel.ExternalID) {
			return "", scheduledErr("not_connected", "Kênh Zalo cá nhân chưa đăng nhập tài khoản.")
		}
	default:
		return "", scheduledErr("channel_type", "Chỉ gửi được qua Zalo cá nhân hoặc Zalo OA.")
	}
	if err := checkReconciliationBotEnabled(database.WithContext(ctx), channel.TenantID); err != nil {
		if errors.Is(err, ErrAccessDenied) {
			return "", scheduledErr("tenant_bot_off", "Agents AI đang tắt nên bot không gửi tin.")
		}
		return "", err
	}
	return mode, nil
}

// AuthorizeScheduled checks one recipient against the current CRM data and
// returns where its file may go. Call it again right before sending.
func AuthorizeScheduled(ctx context.Context, database *gorm.DB, tenantID, channelID string, r ScheduledRecipient) (ScheduledDestination, error) {
	if database == nil || tenantID == "" || channelID == "" {
		return ScheduledDestination{}, scheduledErr("check_failed", "Thiếu thông tin kênh gửi.")
	}
	code := strings.ToUpper(strings.TrimSpace(r.CustomerCode))
	if !customerCodePattern.MatchString(code) {
		return ScheduledDestination{}, scheduledErr("invalid_code", "Mã KH không hợp lệ.")
	}
	tx := database.WithContext(ctx)
	var channel models.Channel
	if err := tx.Where("id = ? AND tenant_id = ?", channelID, tenantID).Take(&channel).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ScheduledDestination{}, scheduledErr("channel_missing", "Kênh gửi không còn tồn tại.")
		}
		return ScheduledDestination{}, fmt.Errorf("read sending channel: %w", err)
	}
	mode, err := ScheduledSenderMode(ctx, database, channel)
	if err != nil {
		return ScheduledDestination{}, err
	}
	switch r.Via {
	case ViaDirect:
		return authorizeScheduledDirect(ctx, database, channel, mode, r.CustomerID, code)
	case ViaGroup:
		return authorizeScheduledGroup(tx, channel, mode, r.CRMGroupID, code, false)
	default:
		return ScheduledDestination{}, scheduledErr("invalid_route", "Chưa chọn cách nhận cho khách này.")
	}
}

// AuthorizeScheduledCustomerDebtGroup uses the complete Cloudify account code
// and requires the group to serve only that account. Reconciliation PDFs have a
// separate normalized code convention that cannot identify every ERP account.
func AuthorizeScheduledCustomerDebtGroup(ctx context.Context, database *gorm.DB, tenantID, channelID, groupID, code string) (ScheduledDestination, error) {
	code = strings.TrimSpace(code)
	if database == nil || tenantID == "" || channelID == "" || code == "" || strings.ContainsAny(code, ",\r\n") {
		return ScheduledDestination{}, scheduledErr("check_failed", "Thiếu thông tin nhóm nhận công nợ.")
	}
	tx := database.WithContext(ctx)
	var channel models.Channel
	if err := tx.Where("id = ? AND tenant_id = ? AND channel_type = ?", channelID, tenantID, "personal_zalo_import").Take(&channel).Error; err != nil {
		return ScheduledDestination{}, scheduledErr("channel_missing", "Cần kênh Zalo cá nhân của nhóm nhận công nợ.")
	}
	mode, err := ScheduledSenderMode(ctx, database, channel)
	if err != nil {
		return ScheduledDestination{}, err
	}
	dest, err := authorizeScheduledGroup(tx, channel, mode, groupID, code, true)
	if err == nil && dest.SupervisorDraft {
		// Staff pick the customer's group for a debt workbook by hand: it
		// is never redirected to the supervisors.
		return ScheduledDestination{}, scheduledErr("internbot_mode", "Kênh đang chạy Internbot: file công nợ chỉ gửi thẳng vào nhóm khách qua kênh chạy Chatbot.")
	}
	return dest, err
}

func authorizeScheduledDirect(ctx context.Context, database *gorm.DB, channel models.Channel, mode, customerID, code string) (ScheduledDestination, error) {
	tx := database.WithContext(ctx)
	if customerID == "" {
		return ScheduledDestination{}, scheduledErr("no_customer", "Chưa chọn khách Zalo nhận tin riêng.")
	}
	var customer models.ZaloCustomer
	err := tx.Where("id = ? AND tenant_id = ?", customerID, channel.TenantID).Take(&customer).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ScheduledDestination{}, scheduledErr("no_customer", "Khách Zalo này không còn trong CRM.")
	}
	if err != nil {
		return ScheduledDestination{}, fmt.Errorf("read customer: %w", err)
	}
	if customer.Status != "approved" {
		return ScheduledDestination{}, scheduledErr("customer_not_approved", "Khách chưa được duyệt trong CRM.")
	}
	senderID := ""
	if mode == ModeOA {
		senderID = strings.TrimSpace(customer.ZaloUserID)
		if senderID == "" {
			return ScheduledDestination{}, scheduledErr("no_oa_identity", "Khách chưa từng nhắn Zalo OA nên OA chưa gửi riêng được.")
		}
	} else {
		var link models.PersonalZaloIdentityLink
		err := tx.Where("tenant_id = ? AND channel_id = ? AND account_external_id = ? AND kind = ? AND target_id = ? AND verified_at IS NOT NULL AND sender_id IS NOT NULL",
			channel.TenantID, channel.ID, channel.ExternalID, "customer", customer.ID).Take(&link).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ScheduledDestination{}, scheduledErr("no_personal_link", "Khách chưa liên kết (xác thực) với tài khoản Zalo cá nhân này.")
		}
		if err != nil {
			return ScheduledDestination{}, fmt.Errorf("read personal Zalo link: %w", err)
		}
		senderID = *link.SenderID
	}
	target := Target{
		TenantID: channel.TenantID, ChannelID: channel.ID, AccountExternalID: channel.ExternalID,
		SenderID: senderID, Mode: mode, RequestedCode: code, SupervisorDraft: mode == ModeInternbot,
	}
	// Specific reasons first, then the chatbot tool's own check decides.
	if mode == ModeChatbot {
		if !channelAllowsReconciliation(channel, target) {
			return ScheduledDestination{}, scheduledErr("direct_scope_off", "Kênh chỉ đồng bộ nhóm, không nhắn riêng cho khách.")
		}
		if err := checkChatbotApproval(tx, target); err != nil {
			if errors.Is(err, ErrAccessDenied) {
				return ScheduledDestination{}, scheduledErr("thread_not_approved", "Cuộc chat riêng với khách chưa được duyệt cho chatbot trong kênh.")
			}
			return ScheduledDestination{}, err
		}
	}
	if !customer.NeedsManagement {
		managed, err := managedViaGroup(tx, channel.TenantID, customer.ID)
		if err != nil {
			return ScheduledDestination{}, err
		}
		if !managed {
			return ScheduledDestination{}, scheduledErr("not_managed", "Khách chưa có nhãn \"Cần quản lý\" (trên khách hoặc nhóm CRM của khách).")
		}
	}
	codes, err := readCurrentCodes(tx.Model(&models.ZaloCustomerCode{}).Where("tenant_id = ? AND zalo_customer_id = ?", channel.TenantID, customer.ID), customer.CustomerCode)
	if err != nil {
		return ScheduledDestination{}, err
	}
	if _, ok := codes[code]; !ok {
		return ScheduledDestination{}, scheduledErr("code_not_linked", "Mã KH "+code+" không còn gắn với khách này.")
	}
	access, err := Authorize(ctx, database, target)
	if err != nil || access.CustomerCode != code || access.CustomerID != customer.ID {
		if err != nil && !errors.Is(err, ErrAccessDenied) && !errors.Is(err, ErrCustomerCodeRequired) {
			return ScheduledDestination{}, err
		}
		return ScheduledDestination{}, scheduledErr("access_denied", "Không đủ điều kiện gửi đối soát cho khách này (kiểm tra nhãn Cần quản lý, mã KH và liên kết Zalo).")
	}
	return ScheduledDestination{Channel: access.Channel, Mode: mode, ThreadID: senderID, CustomerCode: code}.supervisorDraft()
}

func managedViaGroup(tx *gorm.DB, tenantID, customerID string) (bool, error) {
	managed, err := db.ManagedViaGroupCustomerIDs(tx, tenantID, []string{customerID})
	if err != nil {
		return false, accessReadError("customer management label", err)
	}
	return managed[customerID], nil
}

func authorizeScheduledGroup(tx *gorm.DB, channel models.Channel, mode, groupID, code string, exactAccount bool) (ScheduledDestination, error) {
	if groupID == "" {
		return ScheduledDestination{}, scheduledErr("no_group", "Chưa chọn nhóm CRM nhận file.")
	}
	var group models.CRMGroup
	err := tx.Where("id = ? AND tenant_id = ?", groupID, channel.TenantID).Take(&group).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ScheduledDestination{}, scheduledErr("group_missing", "Nhóm CRM không còn (đã xoá hoặc lưu trữ).")
	}
	if err != nil {
		return ScheduledDestination{}, fmt.Errorf("read CRM group: %w", err)
	}
	if group.ChannelID != channel.ID {
		return ScheduledDestination{}, scheduledErr("group_other_channel", "Nhóm CRM thuộc kênh khác, không phải kênh gửi đã chọn.")
	}
	zaloGroupID := strings.TrimSpace(group.ZaloGroupID)
	if zaloGroupID == "" || zaloGroupID != group.ZaloGroupID {
		return ScheduledDestination{}, scheduledErr("group_not_linked", "Nhóm CRM chưa gắn với nhóm Zalo thật.")
	}
	if (mode == ModeChatbot || mode == ModeInternbot) && (!personalIDPattern.MatchString(zaloGroupID) || zaloGroupID == channel.ExternalID) {
		return ScheduledDestination{}, scheduledErr("group_not_linked", "Nhóm CRM chưa gắn với nhóm Zalo thật.")
	}
	if mode == ModeOA && !oaRecipientPattern.MatchString(zaloGroupID) {
		return ScheduledDestination{}, scheduledErr("group_not_linked", "Nhóm CRM chưa gắn với nhóm Zalo thật.")
	}
	// Same rule as the chatbot tool: one native group, one CRM group.
	var count int64
	if err := tx.Model(&models.CRMGroup{}).Where("tenant_id = ? AND zalo_group_id = ?", channel.TenantID, zaloGroupID).Count(&count).Error; err != nil {
		return ScheduledDestination{}, fmt.Errorf("count CRM groups: %w", err)
	}
	if count != 1 {
		return ScheduledDestination{}, scheduledErr("group_ambiguous", "Nhóm Zalo này đang gắn với nhiều nhóm CRM, cần gỡ bớt trước.")
	}
	if !group.NeedsManagementExplicit {
		return ScheduledDestination{}, scheduledErr("group_not_managed", "Nhóm CRM chưa bật nhãn \"Cần quản lý\".")
	}
	target := Target{TenantID: channel.TenantID, ChannelID: channel.ID, AccountExternalID: channel.ExternalID, GroupID: zaloGroupID, Mode: mode,
		SupervisorDraft: mode == ModeInternbot}
	if !channelAllowsReconciliation(channel, target) {
		if mode == ModeOA {
			return ScheduledDestination{}, scheduledErr("oa_bot_off", "Kênh Zalo OA đang tắt chatbot (tự động trả lời).")
		}
		return ScheduledDestination{}, scheduledErr("group_reply_off", "Kênh chưa bật trả lời trong nhóm Zalo (hoặc chỉ đồng bộ chat riêng).")
	}
	if mode == ModeChatbot {
		if err := checkChatbotApproval(tx, target); err != nil {
			if errors.Is(err, ErrAccessDenied) {
				return ScheduledDestination{}, scheduledErr("thread_not_approved", "Nhóm Zalo chưa được duyệt cho chatbot trong kênh.")
			}
			return ScheduledDestination{}, err
		}
	}
	codesQuery := tx.Model(&models.CRMGroupCustomerCode{}).Where("tenant_id = ? AND group_id = ?", channel.TenantID, group.ID)
	if exactAccount {
		var codes []string
		if err := codesQuery.Pluck("customer_code", &codes).Error; err != nil {
			return ScheduledDestination{}, accessReadError("customer codes", err)
		}
		if len(codes) == 0 {
			codes = []string{group.CustomerCode}
		}
		for _, candidate := range codes {
			if !strings.EqualFold(strings.TrimSpace(candidate), code) {
				return ScheduledDestination{}, scheduledErr("code_not_linked", "Nhóm nhận phải được gắn riêng với đúng mã Cloudify của khách.")
			}
		}
	} else {
		codes, err := readCurrentCodes(codesQuery, group.CustomerCode)
		if err != nil {
			return ScheduledDestination{}, err
		}
		if _, ok := codes[code]; !ok {
			return ScheduledDestination{}, scheduledErr("code_not_linked", "Mã KH "+code+" không còn gắn với nhóm này.")
		}
	}
	return ScheduledDestination{Channel: channel, Mode: mode, ThreadID: zaloGroupID, IsGroup: true, CustomerCode: code}.supervisorDraft()
}

// DocumentInfo describes the file that would be sent, without its content.
type DocumentInfo struct {
	Filename   string
	Period     string
	ExportedAt time.Time
}

// LookupScheduledDocument finds the newest file for the code and month with
// the same rules as the chatbot tool, without exporting it.
func LookupScheduledDocument(ctx context.Context, code string, year, month int) (DocumentInfo, error) {
	source, err := authenticatedSource()
	if err != nil {
		return DocumentInfo{}, err
	}
	_, selection, err := source.selectSpreadsheet(ctx, code, year, month)
	if err != nil {
		return DocumentInfo{}, err
	}
	return DocumentInfo{Filename: selection.file.Name + ".pdf", Period: selection.period, ExportedAt: selection.exportedAt}, nil
}

// FetchScheduledDocument exports the file the chatbot tool would send.
func FetchScheduledDocument(ctx context.Context, code string, year, month int) (Document, error) {
	source, err := authenticatedSource()
	if err != nil {
		return Document{}, err
	}
	return source.Fetch(ctx, code, year, month)
}

// ScheduledSummaryLines reads the deployment's summary cells (the ones the
// chatbot can quote) for the file, one "- Nhãn: giá trị" line each.
func ScheduledSummaryLines(ctx context.Context, code string, year, month int) (string, error) {
	fields, err := summaryFieldsFromEnv()
	if err != nil {
		return "", err
	}
	source, err := authenticatedSource()
	if err != nil {
		return "", err
	}
	summary, err := source.Summary(ctx, code, year, month, fields)
	if err != nil {
		return "", err
	}
	lines := make([]string, 0, len(summary.Fields))
	for _, field := range summary.Fields {
		line := "- " + field.Label + ": " + formatSkillAmount(field.Value.String())
		if field.Unit != "" {
			line += " " + field.Unit
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n"), nil
}

// MissingDocument reports whether err means Drive has no matching file.
func MissingDocument(err error) bool {
	return err != nil && strings.Contains(err.Error(), "no reconciliation file matches") ||
		err != nil && strings.Contains(err.Error(), "customer folder is missing")
}

// GoogleUnavailable reports whether err means the Google credentials file is unusable.
func GoogleUnavailable(err error) bool { return errors.Is(err, errGoogleAuthorization) }

// ScheduledCodeManaged checks a code for email delivery, which has no Zalo
// identity to check: the code must belong to an approved CRM customer or a
// CRM group that carries the "Cần quản lý" label, as for Zalo sends.
func ScheduledCodeManaged(ctx context.Context, database *gorm.DB, tenantID, code string) error {
	code = strings.ToUpper(strings.TrimSpace(code))
	if database == nil || tenantID == "" || !customerCodePattern.MatchString(code) {
		return scheduledErr("invalid_code", "Mã KH không hợp lệ.")
	}
	tx := database.WithContext(ctx)
	var ids []string
	if err := tx.Model(&models.ZaloCustomerCode{}).Where("tenant_id = ? AND customer_code = ?", tenantID, code).
		Distinct().Pluck("zalo_customer_id", &ids).Error; err != nil {
		return accessReadError("customer codes", err)
	}
	var legacy []string
	if err := tx.Model(&models.ZaloCustomer{}).Where("tenant_id = ? AND customer_code = ?", tenantID, code).Pluck("id", &legacy).Error; err != nil {
		return accessReadError("customers", err)
	}
	ids = append(ids, legacy...)
	var customers []models.ZaloCustomer
	if len(ids) > 0 {
		if err := tx.Where("tenant_id = ? AND id IN ? AND status = ?", tenantID, ids, "approved").Find(&customers).Error; err != nil {
			return accessReadError("customers", err)
		}
	}
	unlabelled := []string{}
	for _, customer := range customers {
		codes, err := readCurrentCodes(tx.Model(&models.ZaloCustomerCode{}).Where("tenant_id = ? AND zalo_customer_id = ?", tenantID, customer.ID), customer.CustomerCode)
		if err != nil {
			return err
		}
		if _, ok := codes[code]; !ok {
			continue
		}
		if customer.NeedsManagement {
			return nil
		}
		unlabelled = append(unlabelled, customer.ID)
	}
	if len(unlabelled) > 0 {
		managed, err := db.ManagedViaGroupCustomerIDs(tx, tenantID, unlabelled)
		if err != nil {
			return accessReadError("customer management label", err)
		}
		for _, id := range unlabelled {
			if managed[id] {
				return nil
			}
		}
	}
	var groups []models.CRMGroup
	linked := tx.Model(&models.CRMGroupCustomerCode{}).Select("group_id").Where("tenant_id = ? AND customer_code = ?", tenantID, code)
	if err := tx.Where("tenant_id = ? AND (customer_code = ? OR id IN (?))", tenantID, code, linked).Find(&groups).Error; err != nil {
		return accessReadError("CRM groups", err)
	}
	for _, group := range groups {
		if !group.NeedsManagementExplicit {
			continue
		}
		codes, err := readCurrentCodes(tx.Model(&models.CRMGroupCustomerCode{}).Where("tenant_id = ? AND group_id = ?", tenantID, group.ID), group.CustomerCode)
		if err != nil {
			return err
		}
		if _, ok := codes[code]; ok {
			return nil
		}
	}
	if len(customers) == 0 && len(groups) == 0 {
		return scheduledErr("code_not_in_crm", "Mã KH chưa gắn với khách hoặc nhóm nào trong CRM.")
	}
	return scheduledErr("not_managed", "Mã KH chưa có nhãn \"Cần quản lý\" (trên khách hoặc nhóm CRM).")
}
