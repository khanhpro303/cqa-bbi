package handlers

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/cloudifyorders"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
	"github.com/vietbui/chat-quality-agent/realtime"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// CloudifyOrderWebhookHandler receives a ping from Cloudify (an Odoo
// "Automated Action → Send Webhook Notification" on sale orders, or any HTTP
// caller) and makes CQA look at the order right away.
//
// POST /api/v1/webhooks/cloudify/:tenantId?secret=<secret>
//
// The body is only a hint: CQA never trusts it as order data. When it names an
// order code CQA re-reads that order from Cloudify; otherwise it asks the
// watcher to poll now. Odoo waits about one second for a webhook reply, so
// the work runs after the response.
func CloudifyOrderWebhookHandler(cfg *config.Config) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := strings.TrimSpace(c.Param("tenantId"))
		secret := c.Query("secret")
		if secret == "" {
			secret = c.GetHeader("X-CQA-Webhook-Secret")
		}
		if tenantID == "" || !cloudifyWebhookSecretOK(tenantID, secret) {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
			return
		}
		body, _ := io.ReadAll(io.LimitReader(c.Request.Body, 64<<10))
		code := cloudifyOrderCodeFromBody(body)
		c.JSON(http.StatusAccepted, gin.H{"status": "accepted"})

		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			defer cancel()
			now := time.Now()
			if code != "" {
				fetcher, err := cloudifyorders.NewCloudifyFetcher(db.DB, tenantID, cfg.EncryptionKey)
				if err == nil {
					result, err := cloudifyorders.IngestByCode(ctx, db.DB, fetcher, tenantID, code, time.Now)
					if err == nil && result.Fetched > 0 {
						log.Printf("[cloudify-orders] webhook tenant %s order %s: %d event(s)", tenantID, code, len(result.Events))
						if len(result.Events) > 0 {
							realtime.Publish(ctx, tenantID, realtime.EventCloudifyOrdersUpdated)
						}
						return
					}
				}
			}
			if err := cloudifyorders.Nudge(db.DB, tenantID, now); err != nil {
				log.Printf("[cloudify-orders] webhook nudge failed for tenant %s: %v", tenantID, err)
			}
		}()
	}
}

func cloudifyWebhookSecretOK(tenantID, secret string) bool {
	secret = strings.TrimSpace(secret)
	if secret == "" {
		return false
	}
	var setting models.AppSetting
	if err := db.DB.Where("tenant_id = ? AND setting_key = ?", tenantID, cloudifyorders.KeyWebhookSecret).First(&setting).Error; err != nil {
		return false
	}
	stored := strings.TrimSpace(setting.ValuePlain)
	if stored == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(stored), []byte(hashWebhookSecret(secret))) == 1
}

func hashWebhookSecret(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}

// cloudifyOrderCodeFromBody finds an order code in a webhook body. Odoo's
// webhook sends the record's selected fields at the top level; other callers
// may nest them under "record" or "data".
func cloudifyOrderCodeFromBody(body []byte) string {
	var payload map[string]any
	if len(body) == 0 || json.Unmarshal(body, &payload) != nil {
		return ""
	}
	candidates := []map[string]any{payload}
	for _, key := range []string{"record", "data", "order"} {
		if nested, ok := payload[key].(map[string]any); ok {
			candidates = append(candidates, nested)
		}
	}
	for _, m := range candidates {
		for _, key := range []string{"MA_HOA_DON", "SO_DON_HANG", "order_code", "code", "name"} {
			if v, ok := m[key].(string); ok {
				v = strings.TrimSpace(v)
				if v != "" && len(v) <= 64 {
					return v
				}
			}
		}
	}
	return ""
}

type cloudifyOrderSettingsBody struct {
	WatchEnabled            *bool                           `json:"watch_enabled"`
	NotifyEnabled           *bool                           `json:"notify_enabled"`
	NotifyKinds             []string                        `json:"notify_kinds"`
	WindowDays              *int                            `json:"window_days"`
	PollSeconds             *int                            `json:"poll_seconds"`
	TplCreated              *string                         `json:"template_created"`
	TplStatus               *string                         `json:"template_status_changed"`
	TplUpdated              *string                         `json:"template_updated"`
	TplOrderApproved        *string                         `json:"template_order_approved"`
	TplOrderPacked          *string                         `json:"template_order_packed"`
	PaymentBankBIN          *string                         `json:"payment_bank_bin"`
	PaymentAccountNo        *string                         `json:"payment_account_no"`
	PaymentAccountName      *string                         `json:"payment_account_name"`
	PaymentProfiles         []cloudifyorders.PaymentProfile `json:"payment_profiles"`
	ReceiptPaymentProfileID *string                         `json:"receipt_payment_profile_id"`
	// DropshipPaymentProfileID: the account dropship fees are collected on.
	// Older clients omit it; the saved choice then stays.
	DropshipPaymentProfileID *string `json:"dropship_payment_profile_id"`
	PaymentProfilesRevision  *string `json:"payment_profiles_revision"`
	// Delivery lists (bảng kê giao hàng).
	DeliveryWatchEnabled  *bool    `json:"delivery_watch_enabled"`
	DeliveryNotifyEnabled *bool    `json:"delivery_notify_enabled"`
	DeliveryNotifyKinds   []string `json:"delivery_notify_kinds"`
	TplDeliveryStarted    *string  `json:"template_delivery_started"`
	TplDeliveryCompleted  *string  `json:"template_delivery_completed"`
	TplDeliveryStatus     *string  `json:"template_delivery_status"`
	TplDeliveryCarrier    *string  `json:"template_delivery_carrier"`
	DeliveryEndpoint      *string  `json:"delivery_endpoint"`
	// Groups with an owner (CRM › Nhóm › Chủ nhóm).
	OwnerNotifyEnabled *bool   `json:"owner_notify_enabled"`
	TplOwnerCreated    *string `json:"template_owner_created"`
	TplOwnerUpdated    *string `json:"template_owner_updated"`
	TplGroupCreated    *string `json:"template_group_created"`
	TplGroupUpdated    *string `json:"template_group_updated"`
}

// GetCloudifyOrderWatch returns settings, watcher status and recent events.
func GetCloudifyOrderWatch(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	settings, err := cloudifyorders.LoadSettings(db.DB, tenantID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "cannot load settings"})
		return
	}
	var watch models.CloudifyOrderWatch
	db.DB.Where("tenant_id = ?", tenantID).First(&watch)
	var events []models.CloudifyOrderEvent
	db.DB.Omit("receipt_data").Where("tenant_id = ? AND kind <> ?", tenantID, cloudifyorders.KindDeliveryListCreated).
		Order("created_at DESC").Limit(50).Find(&events)
	type historyEvent struct {
		models.CloudifyOrderEvent
		OrderCodes             []string                              `json:"OrderCodes,omitempty"`
		PersonalZaloDeliveries []cloudifyorders.PersonalZaloDelivery `json:"PersonalZaloDeliveries,omitempty"`
	}
	history := make([]historyEvent, 0, len(events))
	for _, event := range events {
		history = append(history, historyEvent{
			CloudifyOrderEvent:     event,
			OrderCodes:             cloudifyorders.DeliveryEventOrderCodes(event),
			PersonalZaloDeliveries: cloudifyorders.PersonalZaloDeliverySummary(event),
		})
	}
	kinds := []string{}
	for _, k := range []string{
		cloudifyorders.KindCreated, cloudifyorders.KindStatusChanged, cloudifyorders.KindUpdated,
		cloudifyorders.KindOrderApproved, cloudifyorders.KindOrderPacked,
	} {
		if settings.NotifyKinds[k] {
			kinds = append(kinds, k)
		}
	}
	deliveryKinds := []string{}
	for _, k := range cloudifyorders.DeliveryKinds {
		if settings.Delivery.NotifyKinds[k] {
			deliveryKinds = append(deliveryKinds, k)
		}
	}
	var secret models.AppSetting
	hasSecret := db.DB.Where("tenant_id = ? AND setting_key = ?", tenantID, cloudifyorders.KeyWebhookSecret).First(&secret).Error == nil && secret.ValuePlain != ""
	c.JSON(http.StatusOK, gin.H{
		"settings": gin.H{
			"watch_enabled":               settings.WatchEnabled,
			"notify_enabled":              settings.NotifyEnabled,
			"notify_kinds":                kinds,
			"window_days":                 settings.WindowDays,
			"poll_seconds":                int(settings.PollInterval / time.Second),
			"template_created":            settings.Templates[cloudifyorders.KindCreated],
			"template_status_changed":     settings.Templates[cloudifyorders.KindStatusChanged],
			"template_updated":            settings.Templates[cloudifyorders.KindUpdated],
			"template_order_approved":     settings.Templates[cloudifyorders.KindOrderApproved],
			"template_order_packed":       settings.Templates[cloudifyorders.KindOrderPacked],
			"payment_bank_bin":            settings.PaymentAccount.BankBIN,
			"payment_account_no":          settings.PaymentAccount.AccountNo,
			"payment_account_name":        settings.PaymentAccount.AccountName,
			"payment_profiles":            settings.PaymentProfileConfig.Profiles,
			"receipt_payment_profile_id":  settings.PaymentProfileConfig.ReceiptProfileID,
			"dropship_payment_profile_id": settings.PaymentProfileConfig.DropshipProfileID,
			"payment_profiles_revision":   settings.PaymentProfilesRevision,
			"delivery_watch_enabled":      settings.Delivery.WatchEnabled,
			"delivery_notify_enabled":     settings.Delivery.NotifyEnabled,
			"delivery_notify_kinds":       deliveryKinds,
			"template_delivery_started":   settings.Templates[cloudifyorders.KindDeliveryStarted],
			"template_delivery_completed": settings.Templates[cloudifyorders.KindDeliveryCompleted],
			"template_delivery_status":    settings.Templates[cloudifyorders.KindDeliveryStatus],
			"template_delivery_carrier":   settings.Templates[cloudifyorders.KindDeliveryCarrier],
			"delivery_endpoint":           settings.Delivery.Endpoint,
			"owner_notify_enabled":        settings.OwnerNotifyEnabled,
			"template_owner_created":      settings.OwnerTemplates[cloudifyorders.KindCreated],
			"template_owner_updated":      settings.OwnerTemplates[cloudifyorders.KindUpdated],
			"template_group_created":      settings.GroupTemplates[cloudifyorders.KindCreated],
			"template_group_updated":      settings.GroupTemplates[cloudifyorders.KindUpdated],
			"owner_notice_prefix":         cloudifyorders.OwnerNoticePrefix,
		},
		"status": gin.H{
			"seeded_at":    watch.SeededAt,
			"last_poll_at": watch.LastPollAt,
			"last_ok_at":   watch.LastOKAt,
			"last_error":   watch.LastError,
			"last_count":   watch.LastCount,
		},
		"delivery_status": gin.H{
			"seeded_at":    watch.DeliverySeededAt,
			"last_poll_at": watch.DeliveryLastPollAt,
			"last_ok_at":   watch.DeliveryLastOKAt,
			"last_error":   watch.DeliveryLastError,
			"last_count":   watch.DeliveryLastCount,
		},
		"webhook": gin.H{
			"has_secret": hasSecret,
			"path":       "/api/v1/webhooks/cloudify/" + tenantID,
		},
		"events": history,
		// For the approval rows: province names and the allowance added when
		// no province was found.
		"delivery_provinces":          deliveryProvinceNames(),
		"delivery_unknown_extra_days": settings.DeliveryGeography.MaxExtraDays(),
	})
}

// SaveCloudifyOrderWatch updates the watcher settings. Omitted fields keep
// their value; an empty template resets it to the default.
func SaveCloudifyOrderWatch(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	var body cloudifyOrderSettingsBody
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 64<<10)
	if c.ShouldBindJSON(&body) != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "dữ liệu không hợp lệ"})
		return
	}
	values := map[string]string{}
	if body.WatchEnabled != nil {
		values[cloudifyorders.KeyWatchEnabled] = strconv.FormatBool(*body.WatchEnabled)
	}
	if body.NotifyEnabled != nil {
		values[cloudifyorders.KeyNotifyEnabled] = strconv.FormatBool(*body.NotifyEnabled)
	}
	if body.NotifyKinds != nil {
		kinds := []string{}
		for _, k := range body.NotifyKinds {
			switch k {
			case cloudifyorders.KindCreated, cloudifyorders.KindStatusChanged, cloudifyorders.KindUpdated,
				cloudifyorders.KindOrderApproved, cloudifyorders.KindOrderPacked:
				kinds = append(kinds, k)
			default:
				c.JSON(http.StatusBadRequest, gin.H{"error": "loại sự kiện không hợp lệ: " + k})
				return
			}
		}
		if len(kinds) == 0 {
			// An empty list would fall back to the default; store a marker
			// that matches no kind so "notify nothing" sticks.
			kinds = []string{"none"}
		}
		values[cloudifyorders.KeyNotifyKinds] = strings.Join(kinds, ",")
	}
	if body.WindowDays != nil {
		if *body.WindowDays < 1 || *body.WindowDays > cloudifyorders.MaxWindowDays {
			c.JSON(http.StatusBadRequest, gin.H{"error": "số ngày quét phải từ 1 đến 60"})
			return
		}
		values[cloudifyorders.KeyWindowDays] = strconv.Itoa(*body.WindowDays)
	}
	if body.PollSeconds != nil {
		if *body.PollSeconds < cloudifyorders.MinPollSeconds || *body.PollSeconds > cloudifyorders.MaxPollSeconds {
			c.JSON(http.StatusBadRequest, gin.H{"error": "chu kỳ quét phải từ 15 đến 3600 giây"})
			return
		}
		values[cloudifyorders.KeyPollSeconds] = strconv.Itoa(*body.PollSeconds)
	}
	if body.OwnerNotifyEnabled != nil {
		values[cloudifyorders.KeyOwnerNotifyEnabled] = strconv.FormatBool(*body.OwnerNotifyEnabled)
	}
	if err := applyCloudifyDeliverySettings(body, values); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	for key, tpl := range map[string]*string{
		cloudifyorders.KeyTplCreated:           body.TplCreated,
		cloudifyorders.KeyTplStatus:            body.TplStatus,
		cloudifyorders.KeyTplUpdated:           body.TplUpdated,
		cloudifyorders.KeyTplOrderApproved:     body.TplOrderApproved,
		cloudifyorders.KeyTplOrderPacked:       body.TplOrderPacked,
		cloudifyorders.KeyDeliveryTplStarted:   body.TplDeliveryStarted,
		cloudifyorders.KeyDeliveryTplCompleted: body.TplDeliveryCompleted,
		cloudifyorders.KeyDeliveryTplStatus:    body.TplDeliveryStatus,
		cloudifyorders.KeyDeliveryTplCarrier:   body.TplDeliveryCarrier,
		cloudifyorders.KeyTplOwnerCreated:      body.TplOwnerCreated,
		cloudifyorders.KeyTplOwnerUpdated:      body.TplOwnerUpdated,
		cloudifyorders.KeyTplGroupCreated:      body.TplGroupCreated,
		cloudifyorders.KeyTplGroupUpdated:      body.TplGroupUpdated,
	} {
		if tpl != nil {
			if len([]rune(*tpl)) > 1000 {
				c.JSON(http.StatusBadRequest, gin.H{"error": "mẫu tin quá dài (tối đa 1000 ký tự)"})
				return
			}
			text, hasOffset := cloudifyorders.NormalizeNoticeTemplate(strings.TrimSpace(*tpl), key == cloudifyorders.KeyTplOrderApproved)
			if hasOffset {
				// The editor resubmits all templates when saving other settings.
				// Allow an existing offset to stay until its template is edited.
				var saved models.AppSetting
				err := db.DB.WithContext(c.Request.Context()).Select("value_plain").
					Take(&saved, "tenant_id = ? AND setting_key = ?", tenantID, key).Error
				if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
					c.JSON(http.StatusInternalServerError, gin.H{"error": "không tải được mẫu tin đã lưu"})
					return
				}
				prior, _ := cloudifyorders.NormalizeNoticeTemplate(strings.TrimSpace(saved.ValuePlain), false)
				if prior != text {
					c.JSON(http.StatusBadRequest, gin.H{"error": "mẫu tin chỉ dùng biến ngày đơn giản. Dùng {ngay_gui} cho ngày gửi hoặc {ngay_giao_du_kien} trong mẫu báo đơn đã duyệt"})
					return
				}
				continue
			}
			values[key] = text
		}
	}
	if body.PaymentProfiles != nil && body.DropshipPaymentProfileID == nil {
		// A client from before the dropship purpose keeps the saved choice.
		saved, err := cloudifyorders.LoadSettings(db.DB.WithContext(c.Request.Context()), tenantID)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "không tải được cấu hình VietQR đã lưu"})
			return
		}
		for _, profile := range body.PaymentProfiles {
			if id := saved.PaymentProfileConfig.DropshipProfileID; id != "" && profile.ID == id {
				body.DropshipPaymentProfileID = &id
			}
		}
	}
	if err := applyCloudifyPaymentProfileSettings(body, values); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if err := saveCloudifyWatchSettings(c.Request.Context(), tenantID, values, body.PaymentProfilesRevision); err != nil {
		if errors.Is(err, errCloudifyPaymentProfilesConflict) {
			c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "không lưu được cài đặt"})
		return
	}
	db.LogActivity(tenantID, middleware.GetUserID(c), middleware.GetUserEmail(c), "cloudify_orders.settings_saved", "tenant", tenantID, "", "", c.ClientIP())
	GetCloudifyOrderWatch(c)
}

// deliveryEndpointPattern is a REST path under /rest_api/private/, such as
// "giao_hang_bang_ke/search".
var deliveryEndpointPattern = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]*(/[A-Za-z0-9_][A-Za-z0-9_.-]*)*$`)

func applyCloudifyDeliverySettings(body cloudifyOrderSettingsBody, values map[string]string) error {
	if body.DeliveryWatchEnabled != nil {
		values[cloudifyorders.KeyDeliveryWatchEnabled] = strconv.FormatBool(*body.DeliveryWatchEnabled)
	}
	if body.DeliveryNotifyEnabled != nil {
		values[cloudifyorders.KeyDeliveryNotifyEnabled] = strconv.FormatBool(*body.DeliveryNotifyEnabled)
	}
	if body.DeliveryNotifyKinds != nil {
		kinds := []string{}
		for _, k := range body.DeliveryNotifyKinds {
			if !cloudifyorders.IsDeliveryKind(k) {
				return errors.New("loại sự kiện giao hàng không hợp lệ: " + k)
			}
			if !slices.Contains(kinds, k) {
				kinds = append(kinds, k)
			}
		}
		if len(kinds) == 0 {
			// As for orders: an empty list would fall back to the default.
			kinds = []string{"none"}
		}
		values[cloudifyorders.KeyDeliveryNotifyKinds] = strings.Join(kinds, ",")
	}
	if body.DeliveryEndpoint != nil {
		endpoint := strings.Trim(strings.TrimSpace(*body.DeliveryEndpoint), "/")
		if endpoint != "" && (len(endpoint) > 128 || strings.Contains(endpoint, "..") || !deliveryEndpointPattern.MatchString(endpoint)) {
			return errors.New("đường dẫn API bảng kê không hợp lệ (ví dụ: giao_hang_bang_ke/search)")
		}
		values[cloudifyorders.KeyDeliveryEndpoint] = endpoint
	}
	return nil
}

func applyCloudifyPaymentSettings(body cloudifyOrderSettingsBody, values map[string]string) error {
	if body.PaymentBankBIN == nil && body.PaymentAccountNo == nil && body.PaymentAccountName == nil {
		return nil
	}
	if body.PaymentBankBIN == nil || body.PaymentAccountNo == nil || body.PaymentAccountName == nil {
		return errors.New("cần gửi đủ mã BIN, số tài khoản và tên chủ tài khoản")
	}
	account := cloudifyorders.PaymentAccount{
		BankBIN:     strings.TrimSpace(*body.PaymentBankBIN),
		AccountNo:   strings.TrimSpace(*body.PaymentAccountNo),
		AccountName: strings.TrimSpace(*body.PaymentAccountName),
	}
	if !account.IsEmpty() {
		if err := account.Validate(); err != nil {
			return err
		}
	}
	values[cloudifyorders.KeyPaymentBankBIN] = account.BankBIN
	values[cloudifyorders.KeyPaymentAccountNo] = account.AccountNo
	values[cloudifyorders.KeyPaymentAccountName] = account.AccountName
	return nil
}

func saveCloudifyWatchValues(database *gorm.DB, tenantID string, values map[string]string) error {
	if len(values) == 0 {
		return nil
	}
	now := time.Now()
	rows := make([]models.AppSetting, 0, len(values))
	for key, value := range values {
		rows = append(rows, models.AppSetting{ID: pkg.NewUUID(), TenantID: tenantID, SettingKey: key, ValuePlain: value, CreatedAt: now, UpdatedAt: now})
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].SettingKey < rows[j].SettingKey })
	return database.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "tenant_id"}, {Name: "setting_key"}},
		DoUpdates: clause.AssignmentColumns([]string{"value_plain", "value_encrypted", "updated_at"}),
	}).Create(&rows).Error
}

// RotateCloudifyOrderWebhookSecret creates a new webhook secret and returns it
// once, inside the full webhook URL path. Only its hash is stored.
func RotateCloudifyOrderWebhookSecret(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "cannot generate secret"})
		return
	}
	secret := hex.EncodeToString(buf)
	if err := upsertPlainSetting(tenantID, cloudifyorders.KeyWebhookSecret, hashWebhookSecret(secret)); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "không lưu được secret"})
		return
	}
	db.LogActivity(tenantID, middleware.GetUserID(c), middleware.GetUserEmail(c), "cloudify_orders.webhook_secret_rotated", "tenant", tenantID, "", "", c.ClientIP())
	c.JSON(http.StatusOK, gin.H{
		"secret": secret,
		"path":   "/api/v1/webhooks/cloudify/" + tenantID + "?secret=" + secret,
	})
}

// PollCloudifyOrdersNow asks the watcher to poll on its next tick.
func PollCloudifyOrdersNow(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	if err := cloudifyorders.Nudge(db.DB, tenantID, time.Now()); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "không gửi được yêu cầu quét"})
		return
	}
	c.JSON(http.StatusAccepted, gin.H{"status": "queued"})
}

// upsertPlainSetting writes a plain setting, including empty values (the
// shared upsertSetting ignores empty strings).
func upsertPlainSetting(tenantID, key, value string) error {
	now := time.Now()
	row := models.AppSetting{ID: pkg.NewUUID(), TenantID: tenantID, SettingKey: key, ValuePlain: value, CreatedAt: now, UpdatedAt: now}
	return db.DB.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "tenant_id"}, {Name: "setting_key"}},
		DoUpdates: clause.Assignments(map[string]any{"value_plain": value, "value_encrypted": nil, "updated_at": now}),
	}).Create(&row).Error
}

func deliveryProvinceNames() map[string]string {
	names := map[string]string{}
	for _, province := range cloudifyorders.DeliveryProvinces() {
		names[province.Code] = province.Name
	}
	return names
}
