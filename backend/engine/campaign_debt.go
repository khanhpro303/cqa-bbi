package engine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	mysql "github.com/go-sql-driver/mysql"
	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/customerdebt"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
	"github.com/vietbui/chat-quality-agent/recommend/offerdata"
)

// Debt notice campaigns ("Nhắc công nợ") reuse the CRM campaign schedule and
// the receivables report of the "Báo cáo công nợ" job. Each run sends at most
// one text notice per customer of the segment's group, picking the most
// urgent kind that is allowed now: overdue, due today, then upcoming.

const personalZaloChannelType = "personal_zalo_import"

// CampaignDebtUnknownCodesPrefix marks a run message with rejected Cloudify codes.
const CampaignDebtUnknownCodesPrefix = "Cloudify báo mã khách hàng không tồn tại: "

// Outcomes of a personal Zalo debt notice.
const (
	CampaignDebtSent    = "sent"
	CampaignDebtSkipped = "skipped" // no allowed destination right now
	CampaignDebtUnknown = "unknown" // the gateway may have sent it
	CampaignDebtFailed  = "failed"  // safe to try again next run
)

// CampaignDebtNotice is one debt notice for a personal Zalo channel. The
// sender posts it to the customer's group (Chatbot mode) or as a draft to the
// supervisor group (Internbot mode), after the channel's own checks.
type CampaignDebtNotice struct {
	TenantID     string
	ChannelID    string
	GroupID      string
	ZaloGroupID  string
	CustomerCode string
	Kind         string
	DeliveryID   string
	Text         string
	At           time.Time
}

var sendCampaignDebtPersonal func(context.Context, CampaignDebtNotice) (string, error)

// RegisterCampaignDebtPersonalSender wires the personal Zalo notice sender
// (implemented next to the gateway client) before the scheduler starts.
func RegisterCampaignDebtPersonalSender(send func(context.Context, CampaignDebtNotice) (string, error)) {
	sendCampaignDebtPersonal = send
}

// loadCampaignDebtReport reads the customers' receivables with the source
// settings of the tenant's debt report job.
var loadCampaignDebtReport = func(ctx context.Context, cfg *config.Config, tenantID string, codes []string, upcomingDays int, now time.Time) (customerdebt.Report, []string, error) {
	source, err := customerdebt.LoadJobConfig(ctx, db.DB, tenantID)
	if err != nil {
		return customerdebt.Report{}, nil, errors.New("debt_report_not_configured")
	}
	source.UpcomingDays = upcomingDays
	key := ""
	if cfg != nil {
		key = cfg.EncryptionKey
	}
	fetch := func(codes []string) (customerdebt.Report, error) {
		return customerdebt.Fetch(ctx, db.DB, tenantID, key, source, codes, now)
	}
	report, rejected, err := fetchCampaignDebtReport(codes, fetch)
	if err != nil {
		return report, rejected, errors.New("debt_report_failed")
	}
	return report, rejected, nil
}

// Cloudify's customer list can include codes the receivables API rejects.
// Retry once with the original scope minus the exact codes it named.
func fetchCampaignDebtReport(codes []string, fetch func([]string) (customerdebt.Report, error)) (customerdebt.Report, []string, error) {
	report, err := fetch(codes)
	var unknown *pkg.CloudifyUnknownDebtCustomerCodesError
	if !errors.As(err, &unknown) || len(unknown.Codes) == 0 {
		return report, nil, err
	}

	rejectedSet := make(map[string]bool, len(unknown.Codes))
	for _, code := range unknown.Codes {
		rejectedSet[strings.ToUpper(code)] = true
	}
	var rejected, remaining []string
	for _, code := range codes {
		key := strings.ToUpper(code)
		if rejectedSet[key] {
			rejected = append(rejected, code)
			delete(rejectedSet, key)
		} else {
			remaining = append(remaining, code)
		}
	}
	if len(rejectedSet) > 0 {
		return report, nil, err
	}
	if len(remaining) == 0 {
		// A nil code filter would ask Cloudify for the entire portfolio.
		return customerdebt.Report{}, rejected, nil
	}
	report, err = fetch(remaining)
	return report, rejected, err
}

// Limits of a debt notice campaign, shared with the form validation.
const (
	CampaignDebtMaxUpcomingDays  = customerdebt.MaxUpcomingDays
	CampaignDebtMaxReminders     = 10
	CampaignDebtMaxWindowDays    = 90
	campaignDebtMaxCodesPerGroup = 50
)

// NormalizeCampaignDebt trims and checks a debt notice configuration and
// returns an error code for the form, or "".
func NormalizeCampaignDebt(cfg *models.CampaignDebtConfig) string {
	if cfg == nil {
		return ""
	}
	if !cfg.UpcomingEnabled && !cfg.DueEnabled && !cfg.OverdueEnabled {
		return "debt_no_notice_kind"
	}
	if cfg.UpcomingDays == 0 && !cfg.UpcomingEnabled {
		cfg.UpcomingDays = customerdebt.DefaultUpcomingDays
	}
	if cfg.UpcomingDays < 1 || cfg.UpcomingDays > CampaignDebtMaxUpcomingDays {
		return "debt_invalid_upcoming_days"
	}
	if cfg.OverdueEnabled && (cfg.OverdueMaxReminders < 1 || cfg.OverdueMaxReminders > CampaignDebtMaxReminders ||
		cfg.OverdueWindowDays < 1 || cfg.OverdueWindowDays > CampaignDebtMaxWindowDays) {
		return "debt_invalid_overdue_rule"
	}
	for _, template := range []*string{&cfg.UpcomingTemplate, &cfg.DueTemplate, &cfg.OverdueTemplate} {
		*template = strings.TrimSpace(*template)
		if customerdebt.ValidateNoticeTemplate(*template) != nil {
			return "debt_invalid_template"
		}
	}
	return ""
}

// CampaignDebtTemplate is the text used for a notice kind: the campaign's
// own template, or the built-in one.
func CampaignDebtTemplate(cfg models.CampaignDebtConfig, kind string) string {
	var template string
	switch kind {
	case customerdebt.NoticeOverdue:
		template = cfg.OverdueTemplate
	case customerdebt.NoticeDue:
		template = cfg.DueTemplate
	default:
		template = cfg.UpcomingTemplate
	}
	if strings.TrimSpace(template) == "" {
		return customerdebt.NoticeTemplate(kind)
	}
	return template
}

type debtNoticePlan struct {
	Kind   string
	DueKey string
}

// planDebtNotice picks the notice to send now, if any. history holds the
// campaign's earlier notices to this customer since the start of the overdue
// window. today is the report date (tenant time).
func planDebtNotice(cfg models.CampaignDebtConfig, customer customerdebt.Customer, today string, history []models.CampaignDebtDelivery) (debtNoticePlan, bool) {
	sent := func(kind, key string) bool {
		for _, row := range history {
			if row.Kind == kind && row.DueKey == key {
				return true
			}
		}
		return false
	}
	if cfg.OverdueEnabled && customer.Totals.OverdueAmount > 0 && !sent(customerdebt.NoticeOverdue, today) {
		windowStart := addDays(today, -cfg.OverdueWindowDays)
		count, last := 0, ""
		for _, row := range history {
			if row.Kind == customerdebt.NoticeOverdue && row.DueKey > windowStart && row.DueKey <= today {
				count++
				last = max(last, row.DueKey)
			}
		}
		// Spread the reminders evenly over the window.
		gap := max(1, cfg.OverdueWindowDays/max(1, cfg.OverdueMaxReminders))
		if count < cfg.OverdueMaxReminders && (last == "" || last <= addDays(today, -gap)) {
			return debtNoticePlan{Kind: customerdebt.NoticeOverdue, DueKey: today}, true
		}
	}
	if cfg.DueEnabled && customer.Totals.DueTodayAmount > 0 && !sent(customerdebt.NoticeDue, today) {
		return debtNoticePlan{Kind: customerdebt.NoticeDue, DueKey: today}, true
	}
	if cfg.UpcomingEnabled && customer.NextDueDate != "" && customer.DaysUntilNextDue >= 1 &&
		customer.DaysUntilNextDue <= cfg.UpcomingDays && !sent(customerdebt.NoticeUpcoming, customer.NextDueDate) {
		return debtNoticePlan{Kind: customerdebt.NoticeUpcoming, DueKey: customer.NextDueDate}, true
	}
	return debtNoticePlan{}, false
}

func addDays(date string, days int) string {
	day, err := time.Parse(time.DateOnly, date)
	if err != nil {
		return date
	}
	return day.AddDate(0, 0, days).Format(time.DateOnly)
}

// renderDebtNotice fills the kind's template for one customer.
func renderDebtNotice(report customerdebt.Report, customer customerdebt.Customer, cfg models.CampaignDebtConfig, kind string) (string, error) {
	text, err := customerdebt.Render(report, customer, CampaignDebtTemplate(cfg, kind))
	text = strings.TrimSpace(text)
	// Zalo treats JSON-looking bodies as API payloads and "[@id]" as a mention.
	if err != nil || text == "" || utf8.RuneCountInString(text) > 2000 || strings.ContainsRune(text, 0) ||
		strings.HasPrefix(text, "{") || strings.Contains(text, "[@") {
		return "", errors.New("debt_invalid_message")
	}
	return text, nil
}

// campaignDebtGroupCodes returns the Cloudify codes linked to the group, as
// stored, so they can be sent to Cloudify and matched exactly.
func campaignDebtGroupCodes(query *gorm.DB, group models.CRMGroup) ([]string, error) {
	var links []models.CRMGroupCustomerCode
	if err := query.Where("tenant_id = ? AND group_id = ?", group.TenantID, group.ID).
		Order("is_primary DESC, customer_code ASC").Find(&links).Error; err != nil {
		return nil, err
	}
	raw := make([]string, 0, len(links)+1)
	for _, link := range links {
		raw = append(raw, link.CustomerCode)
	}
	if len(raw) == 0 {
		raw = append(raw, group.CustomerCode)
	}
	codes := make([]string, 0, len(raw))
	seen := map[string]bool{}
	for _, code := range raw {
		code = strings.TrimSpace(code)
		key := strings.ToUpper(code)
		if code == "" || seen[key] || strings.ContainsAny(code, ",\r\n") || utf8.RuneCountInString(code) > 100 {
			continue
		}
		seen[key] = true
		codes = append(codes, code)
		if len(codes) == campaignDebtMaxCodesPerGroup {
			break
		}
	}
	return codes, nil
}

func (b *campaignBroadcast) personalChannel() bool {
	return b.channel.ChannelType == personalZaloChannelType
}

// fireDebt reports whether the run completed with only unknown-code rejections.
func (b *campaignBroadcast) fireDebt(ctx context.Context, group models.CRMGroup, seg models.CampaignSegment, run *models.CampaignRun) bool {
	if (group.ChannelID != "" && group.ChannelID != b.channel.ID) || (b.personalChannel() && group.ChannelID != b.channel.ID) {
		run.Status, run.FailCount, run.ErrorMessage = "error", 1, "debt_group_unavailable"
		return false
	}
	cfg := *b.campaign.Debt
	query := db.DB.WithContext(ctx)
	codes, err := campaignDebtGroupCodes(query, group)
	if err != nil {
		run.Status, run.FailCount, run.ErrorMessage = "error", 1, "debt_delivery_state_failed"
		return false
	}
	if len(codes) == 0 {
		run.Status, run.FailCount, run.ErrorMessage = "error", 1, "debt_group_no_customer_code"
		return false
	}
	report, rejected, err := loadCampaignDebtReport(ctx, b.cfg, b.tenantID, codes, cfg.UpcomingDays, time.Now())
	if len(rejected) > 0 {
		run.FailCount += len(rejected)
		defer func() {
			message := CampaignDebtUnknownCodesPrefix + strings.Join(rejected, ", ")
			if run.ErrorMessage != "" {
				message += " | " + run.ErrorMessage
			}
			run.ErrorMessage = message
		}()
	}
	if err != nil {
		run.Status, run.ErrorMessage = "error", err.Error()
		run.FailCount++
		return false
	}
	if len(rejected) == len(codes) {
		run.Status = "error"
		return false
	}
	since := addDays(report.AsOf, -max(cfg.OverdueWindowDays, 1))
	for _, code := range codes {
		if ctx.Err() != nil {
			run.FailCount++
			run.ErrorMessage = "debt_send_interrupted"
			break
		}
		if campaignDeleted(b.campaign.ID) {
			run.ErrorMessage = errOfferDestinationChanged.Error()
			break
		}
		customer, found := report.Customer(code)
		if !found {
			continue
		}
		var history []models.CampaignDebtDelivery
		if err := query.Where("tenant_id = ? AND campaign_id = ? AND customer_code = ? AND due_key > ?",
			b.tenantID, b.campaign.ID, code, since).Find(&history).Error; err != nil {
			run.FailCount++
			run.ErrorMessage = "debt_delivery_state_failed"
			continue
		}
		plan, ok := planDebtNotice(cfg, customer, report.AsOf, history)
		if !ok {
			continue
		}
		text, err := renderDebtNotice(report, customer, cfg, plan.Kind)
		if err != nil {
			run.FailCount++
			run.ErrorMessage = err.Error()
			continue
		}
		err = b.guard(ctx, ActionCampaignDebt, group, []string{code}, text)
		if errors.Is(err, errSendHeld) {
			continue // not claimed: the next run asks again
		}
		var delivered bool
		if err == nil {
			delivered, err = b.sendDebt(ctx, group, seg, code, plan, text)
		}
		if delivered {
			run.SentCount++
			b.delivered = append(b.delivered, code)
		}
		if err != nil {
			if errors.Is(err, errOfferDestinationChanged) {
				run.ErrorMessage = errOfferDestinationChanged.Error()
				break
			}
			if !delivered {
				run.FailCount++
			}
			run.ErrorMessage = err.Error()
		}
	}
	switch {
	case run.ErrorMessage == errOfferDestinationChanged.Error() && run.FailCount == 0:
		run.Status = "skipped"
	case run.ErrorMessage != "" || len(rejected) > 0:
		run.Status = "error"
	case run.SentCount == 0:
		run.Status = "skipped"
	default:
		run.Status = "success"
	}
	// A partial report can complete a one-time send when every remaining
	// customer was processed without a report, delivery or destination error.
	return len(rejected) > 0 && run.ErrorMessage == ""
}

func campaignDebtDeliveryID(tenantID, campaignID, code string, plan debtNoticePlan) string {
	data, _ := json.Marshal([]string{"campaign-debt", tenantID, campaignID, strings.ToUpper(code), plan.Kind, plan.DueKey})
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func (b *campaignBroadcast) sendDebt(ctx context.Context, group models.CRMGroup, seg models.CampaignSegment, code string, plan debtNoticePlan, text string) (bool, error) {
	if err := b.checkOfferDestination(ctx, group, seg.ID, offerdata.NormalizeCustomerCode(code)); err != nil {
		return false, err
	}
	claim := models.CampaignDebtDelivery{ID: uuid.New().String(), TenantID: b.tenantID, CampaignID: b.campaign.ID,
		CustomerCode: code, Kind: plan.Kind, DueKey: plan.DueKey, GroupID: group.ID, ZaloGroupID: group.ZaloGroupID}
	if err := createCampaignRow(db.DB.WithContext(ctx), claim.CampaignID, &claim); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return false, errOfferDestinationChanged
		}
		var duplicate *mysql.MySQLError
		if errors.Is(err, gorm.ErrDuplicatedKey) || (errors.As(err, &duplicate) && duplicate.Number == 1062) {
			return false, nil
		}
		return false, errors.New("debt_delivery_state_failed")
	}
	release := func() error {
		finishCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if err := db.DB.WithContext(finishCtx).Delete(&claim).Error; err != nil {
			return errors.New("debt_delivery_state_failed")
		}
		return nil
	}
	if b.personalChannel() {
		if sendCampaignDebtPersonal == nil {
			if err := release(); err != nil {
				return false, err
			}
			return false, errors.New("debt_personal_sender_unavailable")
		}
		outcome, err := sendCampaignDebtPersonal(ctx, CampaignDebtNotice{
			TenantID: b.tenantID, ChannelID: b.channel.ID, GroupID: group.ID, ZaloGroupID: group.ZaloGroupID,
			CustomerCode: code, Kind: plan.Kind, Text: text, At: time.Now(),
			DeliveryID: campaignDebtDeliveryID(b.tenantID, b.campaign.ID, code, plan),
		})
		switch outcome {
		case CampaignDebtSent:
		case CampaignDebtUnknown:
			return false, errors.New("debt_zalo_outcome_unknown")
		case CampaignDebtSkipped:
			if err := release(); err != nil {
				return false, err
			}
			return false, errors.New("debt_personal_target_unavailable")
		default:
			if rErr := release(); rErr != nil {
				return false, rErr
			}
			if err == nil {
				err = errors.New("debt_personal_send_failed")
			}
			return false, err
		}
	} else if id, err := b.adapter.SendTrackedGroupMessage(ctx, group.ZaloGroupID, text); err != nil || id == "" {
		// Zalo's explicit API rejection is safe to retry. A transport error may
		// mean Zalo accepted the message, so keep its reservation.
		var rejection *channels.ZaloAPIError
		if errors.As(err, &rejection) {
			if err := release(); err != nil {
				return false, err
			}
			return false, fmt.Errorf("debt_zalo_rejected (%d)", rejection.Code)
		}
		return false, errors.New("debt_zalo_outcome_unknown")
	}
	finishCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := db.DB.WithContext(finishCtx).Model(&claim).Update("delivered_at", time.Now()).Error; err != nil {
		return true, errors.New("debt_delivery_state_failed")
	}
	return true, nil
}
