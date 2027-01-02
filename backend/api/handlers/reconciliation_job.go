package handlers

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/notifications"
	"github.com/vietbui/chat-quality-agent/reconciliation"
	"github.com/vietbui/chat-quality-agent/reconciliationjob"
	"gorm.io/gorm"
)

// "Gửi đối soát định kỳ" jobs (job type reconciliation_send). The job
// itself is saved through the usual /jobs API; these routes help staff fill
// it in (senders, customers and their routes, a preview) and run it.

var reconciliationSendRunner *reconciliationjob.Runner

// SetReconciliationSendRunner wires the runner built in main.
func SetReconciliationSendRunner(r *reconciliationjob.Runner) { reconciliationSendRunner = r }

func recSendRunner(c *gin.Context) *reconciliationjob.Runner {
	if reconciliationSendRunner == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "Máy chủ chưa bật tác vụ gửi đối soát."})
		return nil
	}
	return reconciliationSendRunner
}

// requireReconciliationSendEdit: the job sends files to customers, so its
// editors need CRM write access on top of jobs.
func requireReconciliationSendEdit(c *gin.Context) bool {
	if !middleware.HasTenantPermission(c, "crm", "w") {
		c.JSON(http.StatusForbidden, gin.H{"error": "permission_denied", "details": "Cần quyền sửa CRM để cài tác vụ gửi đối soát cho khách."})
		return false
	}
	return true
}

// normalizeReconciliationSendJob validates the config of a create or update
// and returns the fields derived from it.
func normalizeReconciliationSendJob(ctx context.Context, tenantID string, raw []byte) (reconciliationjob.Config, string, string, error) {
	cfg, err := reconciliationjob.ParseConfig(string(raw))
	if err != nil {
		return cfg, "", "", err
	}
	switch cfg.Sender.Kind {
	case reconciliationjob.SenderEmail:
		if _, err := notifications.EmailRouteSender(ctx, tenantID, cfg.Sender.RouteID); err != nil {
			return cfg, "", "", errors.New("email gửi đi không dùng được: chọn một email đã cấu hình và đang bật trong Cài đặt › Thông báo")
		}
	default:
		var channel models.Channel
		if err := db.DB.WithContext(ctx).Where("id = ? AND tenant_id = ?", cfg.Sender.ChannelID, tenantID).Take(&channel).Error; err != nil {
			return cfg, "", "", errors.New("không tìm thấy kênh Zalo gửi đi")
		}
		want := map[string]string{reconciliationjob.SenderPersonalZalo: "personal_zalo_import", reconciliationjob.SenderZaloOA: "zalo_oa"}[cfg.Sender.Kind]
		if channel.ChannelType != want {
			return cfg, "", "", errors.New("kênh gửi đi không đúng loại Zalo đã chọn")
		}
	}
	channels := []string{}
	if cfg.Sender.ChannelID != "" {
		channels = append(channels, cfg.Sender.ChannelID)
	}
	encoded, _ := json.Marshal(channels)
	return cfg, cfg.Schedule.Cron(), string(encoded), nil
}

type recSendSender struct {
	Kind      string `json:"kind"`
	ChannelID string `json:"channel_id,omitempty"`
	RouteID   string `json:"route_id,omitempty"`
	Name      string `json:"name"`
	Detail    string `json:"detail,omitempty"`
	OK        bool   `json:"ok"`
	Reason    string `json:"reason,omitempty"`
}

// GetReconciliationSendSetup lists the channels and email routes a job can
// send through, each with whether it can send now and why not.
func GetReconciliationSendSetup(c *gin.Context) {
	rn := recSendRunner(c)
	if rn == nil {
		return
	}
	ctx := c.Request.Context()
	tenantID := middleware.GetTenantID(c)
	var channels []models.Channel
	if err := db.DB.WithContext(ctx).Where("tenant_id = ? AND channel_type IN ?", tenantID, []string{"personal_zalo_import", "zalo_oa"}).
		Order("name").Find(&channels).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Không đọc được danh sách kênh."})
		return
	}
	senders := []recSendSender{}
	for _, ch := range channels {
		kind := reconciliationjob.SenderZaloOA
		detail := "Zalo OA"
		if ch.ChannelType == "personal_zalo_import" {
			kind, detail = reconciliationjob.SenderPersonalZalo, "Zalo cá nhân"
			if recSendChatbotMode(ch) == personalZaloInternbotMode {
				detail += " · Internbot"
			} else {
				detail += " · Chatbot"
			}
		}
		s := recSendSender{Kind: kind, ChannelID: ch.ID, Name: ch.Name, Detail: detail}
		if _, err := rn.SenderCheck(ctx, tenantID, reconciliationjob.Sender{Kind: kind, ChannelID: ch.ID}); err != nil {
			s.Reason = strings.TrimPrefix(err.Error(), "kênh gửi đi chưa sẵn sàng: ")
		} else {
			s.OK = true
		}
		senders = append(senders, s)
	}
	routes, err := notifications.ListRoutes(ctx, tenantID)
	if err != nil {
		routes = nil
	}
	for _, route := range routes {
		if route.Provider != "smtp" && route.Provider != "resend" {
			continue
		}
		s := recSendSender{Kind: reconciliationjob.SenderEmail, RouteID: route.ID, Name: route.Name, Detail: route.From}
		switch {
		case !route.Enabled:
			s.Reason = "Email này đang tạm dừng trong Cài đặt › Thông báo."
		case !route.Configured:
			s.Reason = "Email này chưa cấu hình đủ trong Cài đặt › Thông báo."
		default:
			s.OK = true
		}
		senders = append(senders, s)
	}
	c.JSON(http.StatusOK, gin.H{
		"senders":        senders,
		"source_ready":   reconciliation.SourceReady(tenantID),
		"max_recipients": reconciliationjob.MaxRecipients,
		"max_months":     reconciliationjob.MaxMonthsBack,
		"timezone":       engine.TenantTimezone(tenantID),
	})
}

func recSendChatbotMode(ch models.Channel) string {
	var meta struct {
		Mode string `json:"chatbot_mode"`
	}
	_ = json.Unmarshal([]byte(ch.Metadata), &meta)
	return meta.Mode
}

type recSendOption struct {
	Via        string `json:"via"`
	CustomerID string `json:"customer_id,omitempty"`
	GroupID    string `json:"group_id,omitempty"`
	Email      string `json:"email,omitempty"`
	Label      string `json:"label"`
	OK         bool   `json:"ok"`
	ReasonCode string `json:"reason_code,omitempty"`
	Reason     string `json:"reason,omitempty"`
}

type recSendCustomer struct {
	Code    string          `json:"code"`
	Name    string          `json:"name"`
	Options []recSendOption `json:"options"`
}

// SearchReconciliationSendCustomers finds customers (mã KH) by code or name
// and lists, for the chosen sender, every place the file could go: a 1:1
// chat with a linked Zalo customer or a CRM group of the code, each checked
// with the same rules as a real send. Without a query it suggests customers
// that carry the "Cần quản lý" label.
func SearchReconciliationSendCustomers(c *gin.Context) {
	rn := recSendRunner(c)
	if rn == nil {
		return
	}
	ctx := c.Request.Context()
	tenantID := middleware.GetTenantID(c)
	sender := reconciliationjob.Sender{Kind: c.Query("kind"), ChannelID: c.Query("channel_id"), RouteID: c.Query("route_id")}
	if sender.Kind != reconciliationjob.SenderEmail && sender.ChannelID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Chọn kênh gửi trước."})
		return
	}
	q := strings.TrimSpace(c.Query("q"))
	if len([]rune(q)) > 80 {
		q = string([]rune(q)[:80])
	}
	tx := db.DB.WithContext(ctx)
	codes, names, err := recSendCandidateCodes(tx, tenantID, sender, q)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Không tìm được khách."})
		return
	}
	out := make([]recSendCustomer, 0, len(codes))
	for _, code := range codes {
		customer := recSendCustomer{Code: code, Name: names[code], Options: []recSendOption{}}
		if sender.Kind == reconciliationjob.SenderEmail {
			var cached models.CachedCustomer
			_ = tx.Select("ho_va_ten", "email").Where("tenant_id = ? AND ma = ?", tenantID, code).Take(&cached).Error
			if customer.Name == "" {
				customer.Name = strings.TrimSpace(cached.HO_VA_TEN)
			}
			opt := recSendOption{Via: reconciliationjob.ViaEmail, Email: strings.TrimSpace(cached.EMAIL), Label: "Email"}
			check := rn.CheckRecipient(ctx, tenantID, sender, reconciliationjob.Recipient{Code: code, Via: reconciliationjob.ViaEmail, Email: opt.Email})
			opt.OK, opt.ReasonCode, opt.Reason = check.OK, check.ReasonCode, check.Reason
			customer.Options = append(customer.Options, opt)
			out = append(out, customer)
			continue
		}
		customers, groups, err := recSendDestinations(tx, tenantID, sender.ChannelID, code)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Không đọc được nơi nhận của khách."})
			return
		}
		for _, zc := range customers {
			opt := recSendOption{Via: reconciliation.ViaDirect, CustomerID: zc.ID, Label: "Nhắn riêng: " + nonEmptyText(zc.Name, "khách Zalo")}
			check := rn.CheckRecipient(ctx, tenantID, sender, reconciliationjob.Recipient{Code: code, Via: opt.Via, CustomerID: zc.ID})
			opt.OK, opt.ReasonCode, opt.Reason = check.OK, check.ReasonCode, check.Reason
			customer.Options = append(customer.Options, opt)
			if customer.Name == "" {
				customer.Name = zc.Name
			}
		}
		for _, g := range groups {
			opt := recSendOption{Via: reconciliation.ViaGroup, GroupID: g.ID, Label: "Nhóm CRM: " + g.Name}
			check := rn.CheckRecipient(ctx, tenantID, sender, reconciliationjob.Recipient{Code: code, Via: opt.Via, GroupID: g.ID})
			opt.OK, opt.ReasonCode, opt.Reason = check.OK, check.ReasonCode, check.Reason
			customer.Options = append(customer.Options, opt)
			if customer.Name == "" {
				customer.Name = g.Name
			}
		}
		// Ready routes first.
		sort.SliceStable(customer.Options, func(i, j int) bool { return customer.Options[i].OK && !customer.Options[j].OK })
		out = append(out, customer)
	}
	c.JSON(http.StatusOK, gin.H{"customers": out})
}

const recSendSearchLimit = 20

// recSendCandidateCodes returns up to 20 codes matching q, with names from
// the ERP customer cache where known.
func recSendCandidateCodes(tx *gorm.DB, tenantID string, sender reconciliationjob.Sender, q string) ([]string, map[string]string, error) {
	names := map[string]string{}
	seen := map[string]bool{}
	codes := []string{}
	add := func(list ...string) {
		for _, code := range list {
			code = strings.ToUpper(strings.TrimSpace(code))
			if code == "" || seen[code] || len(codes) >= recSendSearchLimit {
				continue
			}
			seen[code] = true
			codes = append(codes, code)
		}
	}
	var cached []models.CachedCustomer
	if q != "" {
		like := "%" + escapeLike(q) + "%"
		if err := tx.Select("ma", "ho_va_ten").Where("tenant_id = ? AND (ma LIKE ? ESCAPE '!' OR ho_va_ten LIKE ? ESCAPE '!')", tenantID, like, like).
			Order("ma").Limit(recSendSearchLimit).Find(&cached).Error; err != nil {
			return nil, nil, err
		}
		for _, cc := range cached {
			names[strings.ToUpper(cc.MA)] = strings.TrimSpace(cc.HO_VA_TEN)
			add(cc.MA)
		}
		var linked []string
		if err := tx.Model(&models.ZaloCustomerCode{}).Where("tenant_id = ? AND customer_code LIKE ? ESCAPE '!'", tenantID, like).
			Limit(recSendSearchLimit).Pluck("customer_code", &linked).Error; err != nil {
			return nil, nil, err
		}
		add(linked...)
		var byName []models.ZaloCustomer
		if err := tx.Select("id", "customer_code").Where("tenant_id = ? AND (name LIKE ? ESCAPE '!' OR customer_code LIKE ? ESCAPE '!')", tenantID, like, like).
			Limit(recSendSearchLimit).Find(&byName).Error; err != nil {
			return nil, nil, err
		}
		if err := addCustomerCodes(tx, tenantID, byName, add); err != nil {
			return nil, nil, err
		}
		groupQuery := tx.Select("id", "customer_code").Where("tenant_id = ? AND (name LIKE ? ESCAPE '!' OR customer_code LIKE ? ESCAPE '!')", tenantID, like, like)
		if sender.ChannelID != "" {
			groupQuery = groupQuery.Where("channel_id = ?", sender.ChannelID)
		}
		var groups []models.CRMGroup
		if err := groupQuery.Limit(recSendSearchLimit).Find(&groups).Error; err != nil {
			return nil, nil, err
		}
		if err := addGroupCodes(tx, tenantID, groups, add); err != nil {
			return nil, nil, err
		}
		var groupCodes []string
		if err := tx.Model(&models.CRMGroupCustomerCode{}).Where("tenant_id = ? AND customer_code LIKE ? ESCAPE '!'", tenantID, like).
			Limit(recSendSearchLimit).Pluck("customer_code", &groupCodes).Error; err != nil {
			return nil, nil, err
		}
		add(groupCodes...)
	} else {
		// Suggestions: codes that carry the "Cần quản lý" label.
		groupQuery := tx.Select("id", "customer_code").Where("tenant_id = ? AND needs_management = ?", tenantID, true)
		if sender.ChannelID != "" {
			groupQuery = groupQuery.Where("channel_id = ?", sender.ChannelID)
		}
		var groups []models.CRMGroup
		if err := groupQuery.Order("name").Limit(recSendSearchLimit).Find(&groups).Error; err != nil {
			return nil, nil, err
		}
		if err := addGroupCodes(tx, tenantID, groups, add); err != nil {
			return nil, nil, err
		}
		var managed []models.ZaloCustomer
		if err := tx.Select("id", "customer_code").Where("tenant_id = ? AND status = ? AND needs_management = ?", tenantID, "approved", true).
			Order("name").Limit(recSendSearchLimit).Find(&managed).Error; err != nil {
			return nil, nil, err
		}
		if err := addCustomerCodes(tx, tenantID, managed, add); err != nil {
			return nil, nil, err
		}
	}
	missing := []string{}
	for _, code := range codes {
		if names[code] == "" {
			missing = append(missing, code)
		}
	}
	if len(missing) > 0 {
		cached = nil
		if err := tx.Select("ma", "ho_va_ten").Where("tenant_id = ? AND ma IN ?", tenantID, missing).Find(&cached).Error; err != nil {
			return nil, nil, err
		}
		for _, cc := range cached {
			names[strings.ToUpper(cc.MA)] = strings.TrimSpace(cc.HO_VA_TEN)
		}
	}
	return codes, names, nil
}

func addCustomerCodes(tx *gorm.DB, tenantID string, customers []models.ZaloCustomer, add func(...string)) error {
	if len(customers) == 0 {
		return nil
	}
	ids := make([]string, 0, len(customers))
	for _, zc := range customers {
		ids = append(ids, zc.ID)
		add(zc.CustomerCode)
	}
	var linked []string
	if err := tx.Model(&models.ZaloCustomerCode{}).Where("tenant_id = ? AND zalo_customer_id IN ?", tenantID, ids).
		Order("customer_code").Pluck("customer_code", &linked).Error; err != nil {
		return err
	}
	add(linked...)
	return nil
}

func addGroupCodes(tx *gorm.DB, tenantID string, groups []models.CRMGroup, add func(...string)) error {
	if len(groups) == 0 {
		return nil
	}
	ids := make([]string, 0, len(groups))
	for _, g := range groups {
		ids = append(ids, g.ID)
		add(g.CustomerCode)
	}
	var linked []string
	if err := tx.Model(&models.CRMGroupCustomerCode{}).Where("tenant_id = ? AND group_id IN ?", tenantID, ids).
		Order("customer_code").Pluck("customer_code", &linked).Error; err != nil {
		return err
	}
	add(linked...)
	return nil
}

// recSendDestinations lists the Zalo customers that own code and the CRM
// groups of the sending channel that serve it (5 of each at most).
func recSendDestinations(tx *gorm.DB, tenantID, channelID, code string) ([]models.ZaloCustomer, []models.CRMGroup, error) {
	linked := tx.Model(&models.ZaloCustomerCode{}).Select("zalo_customer_id").Where("tenant_id = ? AND customer_code = ?", tenantID, code)
	var customers []models.ZaloCustomer
	if err := tx.Select("id", "name", "status").Where("tenant_id = ? AND status <> ? AND (customer_code = ? OR id IN (?))", tenantID, "rejected", code, linked).
		Order("name").Limit(5).Find(&customers).Error; err != nil {
		return nil, nil, err
	}
	groupLinked := tx.Model(&models.CRMGroupCustomerCode{}).Select("group_id").Where("tenant_id = ? AND customer_code = ?", tenantID, code)
	var groups []models.CRMGroup
	if err := tx.Select("id", "name").Where("tenant_id = ? AND channel_id = ? AND (customer_code = ? OR id IN (?))", tenantID, channelID, code, groupLinked).
		Order("name").Limit(5).Find(&groups).Error; err != nil {
		return nil, nil, err
	}
	return customers, groups, nil
}

func nonEmptyText(v, fallback string) string {
	if strings.TrimSpace(v) == "" {
		return fallback
	}
	return v
}

// CheckReconciliationSendRecipients checks the saved routes of a draft
// config (rights only, no Drive) and returns the next send days.
func CheckReconciliationSendRecipients(c *gin.Context) {
	rn := recSendRunner(c)
	if rn == nil {
		return
	}
	var req struct {
		Config json.RawMessage `json:"config"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request"})
		return
	}
	ctx := c.Request.Context()
	tenantID := middleware.GetTenantID(c)
	var draft reconciliationjob.Config
	if err := json.Unmarshal(req.Config, &draft); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Cấu hình không đọc được."})
		return
	}
	resp := gin.H{}
	if cfg, err := draft.Normalize(); err != nil {
		resp["config_error"] = err.Error()
	} else {
		draft = cfg
		resp["next_runs"] = reconciliationjob.Plan(cfg, rn.Today(tenantID), 4)
	}
	if len(draft.Recipients) > reconciliationjob.MaxRecipients {
		draft.Recipients = draft.Recipients[:reconciliationjob.MaxRecipients]
	}
	senderErr := ""
	if _, err := rn.SenderCheck(ctx, tenantID, draft.Sender); err != nil {
		senderErr = err.Error()
	}
	checks := make([]reconciliationjob.RecipientCheck, 0, len(draft.Recipients))
	for _, rc := range draft.Recipients {
		rc.Code = strings.ToUpper(strings.TrimSpace(rc.Code))
		if draft.Sender.Kind == reconciliationjob.SenderEmail {
			rc.Via = reconciliationjob.ViaEmail
		}
		checks = append(checks, rn.CheckRecipient(ctx, tenantID, draft.Sender, rc))
	}
	resp["sender_error"] = senderErr
	resp["recipients"] = checks
	resp["source_ready"] = reconciliation.SourceReady(tenantID)
	c.JSON(http.StatusOK, resp)
}

// PlanReconciliationSendSchedule returns the next send days of a schedule.
func PlanReconciliationSendSchedule(c *gin.Context) {
	rn := recSendRunner(c)
	if rn == nil {
		return
	}
	var req struct {
		Schedule reconciliationjob.Schedule `json:"schedule"`
		Period   reconciliationjob.Period   `json:"period"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request"})
		return
	}
	// Normalize the schedule alone with a placeholder sender and customer.
	probe := reconciliationjob.Config{
		Sender:     reconciliationjob.Sender{Kind: reconciliationjob.SenderEmail, RouteID: "00000000-0000-0000-0000-000000000000"},
		Recipients: []reconciliationjob.Recipient{{Code: "KH00", Email: "x@example.com"}},
		Schedule:   req.Schedule, Period: req.Period,
	}
	cfg, err := probe.Normalize()
	if err != nil {
		c.JSON(http.StatusOK, gin.H{"error": err.Error(), "next_runs": []any{}})
		return
	}
	c.JSON(http.StatusOK, gin.H{"next_runs": reconciliationjob.Plan(cfg, rn.Today(middleware.GetTenantID(c)), 5)})
}

// PreviewReconciliationSend shows what one customer would get on the next
// send day: the file found on Drive and the message (AI or template).
func PreviewReconciliationSend(c *gin.Context) {
	rn := recSendRunner(c)
	if rn == nil {
		return
	}
	var req struct {
		Config json.RawMessage `json:"config"`
		Index  int             `json:"index"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request"})
		return
	}
	tenantID := middleware.GetTenantID(c)
	cfg, err := reconciliationjob.ParseConfig(string(req.Config))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	sendDate := rn.Today(tenantID)
	if next := cfg.Schedule.NextRuns(sendDate, 1); len(next) == 1 {
		sendDate = next[0]
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 90*time.Second)
	defer cancel()
	preview, err := rn.PreviewRecipient(engine.WithAIUsageScope(ctx, engine.AIUsageScope{Source: "job"}), tenantID, cfg, req.Index, sendDate)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, preview)
}

// GetReconciliationSendOverview is the job page: next sends, the recent
// rounds with their counts, and the latest check.
func GetReconciliationSendOverview(c *gin.Context) {
	rn := recSendRunner(c)
	if rn == nil {
		return
	}
	job, ok := loadReconciliationSendJob(c)
	if !ok {
		return
	}
	tenantID := job.TenantID
	resp := gin.H{"running": rn.Running(job.ID), "source_ready": reconciliation.SourceReady(tenantID), "timezone": engine.TenantTimezone(tenantID)}
	cfg, err := reconciliationjob.ParseConfig(job.RulesConfig)
	if err != nil {
		resp["config_error"] = err.Error()
	} else {
		resp["config"] = cfg
		if job.IsActive {
			resp["next_runs"] = reconciliationjob.Plan(cfg, rn.Today(tenantID), 3)
		} else {
			resp["next_runs"] = []any{}
		}
	}
	type roundRow struct {
		Occurrence string     `json:"occurrence"`
		Period     string     `json:"period"`
		Status     string     `json:"status"`
		Count      int        `json:"count"`
		Held       int        `json:"held"`
		LastAt     *time.Time `json:"last_at"`
	}
	var rows []roundRow
	if err := db.DB.WithContext(c.Request.Context()).Model(&models.ReconciliationSend{}).
		Select("occurrence, MAX(period) AS period, status, COUNT(*) AS count, SUM(CASE WHEN reason_code = ? THEN 1 ELSE 0 END) AS held, MAX(updated_at) AS last_at", engine.HeldReasonCode).
		Where("tenant_id = ? AND job_id = ?", tenantID, job.ID).
		Group("occurrence, status").Order("occurrence DESC").Limit(400).Scan(&rows).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Không đọc được lịch sử gửi."})
		return
	}
	type round struct {
		Occurrence string         `json:"occurrence"`
		Check      bool           `json:"check"`
		Period     string         `json:"period"`
		Counts     map[string]int `json:"counts"`
		// Held are those of the skipped that the AI held (HeldReasonCode).
		Held   int        `json:"held"`
		LastAt *time.Time `json:"last_at"`
	}
	byOcc := map[string]*round{}
	order := []string{}
	for _, row := range rows {
		r := byOcc[row.Occurrence]
		if r == nil {
			r = &round{Occurrence: row.Occurrence, Check: strings.HasPrefix(row.Occurrence, "check:"), Period: row.Period, Counts: map[string]int{}}
			byOcc[row.Occurrence] = r
			order = append(order, row.Occurrence)
		}
		r.Counts[row.Status] += row.Count
		r.Held += row.Held
		if row.LastAt != nil && (r.LastAt == nil || row.LastAt.After(*r.LastAt)) {
			r.LastAt = row.LastAt
		}
	}
	rounds := []round{}
	var latestCheck *round
	for _, occ := range order {
		r := byOcc[occ]
		if r.Check {
			if latestCheck == nil || (r.LastAt != nil && latestCheck.LastAt != nil && r.LastAt.After(*latestCheck.LastAt)) {
				latestCheck = r
			}
			continue
		}
		if len(rounds) < 24 {
			rounds = append(rounds, *r)
		}
	}
	resp["rounds"] = rounds
	resp["latest_check"] = latestCheck
	c.JSON(http.StatusOK, resp)
}

// ListReconciliationSends lists the customers of one round (occurrence).
func ListReconciliationSends(c *gin.Context) {
	job, ok := loadReconciliationSendJob(c)
	if !ok {
		return
	}
	occurrence := strings.TrimSpace(c.Query("occurrence"))
	if occurrence == "" || len(occurrence) > 48 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Chọn lượt gửi."})
		return
	}
	var rows []models.ReconciliationSend
	if err := db.DB.WithContext(c.Request.Context()).Where("tenant_id = ? AND job_id = ? AND occurrence = ?", job.TenantID, job.ID, occurrence).
		Order("customer_code, via").Limit(reconciliationjob.MaxRecipients * 3).Find(&rows).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Không đọc được danh sách gửi."})
		return
	}
	c.JSON(http.StatusOK, gin.H{"sends": rows})
}

// RunReconciliationSend starts a run in the background: "now" (Gửi ngay),
// "check" (Kiểm tra, không gửi) or "retry" (Gửi lại khách lỗi của một lượt).
func RunReconciliationSend(c *gin.Context) {
	rn := recSendRunner(c)
	if rn == nil || !requireReconciliationSendEdit(c) {
		return
	}
	job, ok := loadReconciliationSendJob(c)
	if !ok {
		return
	}
	var req struct {
		Mode       string   `json:"mode" binding:"required,oneof=now check retry"`
		Occurrence string   `json:"occurrence"`
		Codes      []string `json:"codes"`
		// Held, with mode retry: send what the AI held back in that round.
		Held bool `json:"held"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request"})
		return
	}
	if len(req.Codes) > reconciliationjob.MaxRecipients {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Quá nhiều khách."})
		return
	}
	if rn.Running(job.ID) {
		c.JSON(http.StatusConflict, gin.H{"error": "Tác vụ đang chạy, đợi lượt này xong rồi thử lại."})
		return
	}
	actor := middleware.GetUserEmail(c)
	db.LogActivity(job.TenantID, middleware.GetUserID(c), actor, "job.trigger", "job", job.ID,
		fmt.Sprintf("Chạy tác vụ gửi đối soát '%s' (%s)", job.Name, req.Mode), "", c.ClientIP())
	go func() {
		defer func() {
			if r := recover(); r != nil {
				log.Printf("[reconciliation-send] panic in run of job %s: %v", job.ID, r)
			}
		}()
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		defer cancel()
		jobCancelFuncs.Store(job.ID, cancel)
		defer jobCancelFuncs.Delete(job.ID)
		ctx = engine.WithAIUsageScope(ctx, engine.AIUsageScope{Source: "job"})
		if _, err := rn.Run(ctx, job, reconciliationjob.RunOptions{Mode: req.Mode, Occurrence: req.Occurrence, Codes: req.Codes, Held: req.Held, Actor: actor}); err != nil {
			log.Printf("[reconciliation-send] run %s of job %s: %v", req.Mode, job.ID, err)
		}
	}()
	c.JSON(http.StatusAccepted, gin.H{"message": "started"})
}

// SetReconciliationSendActive pauses or resumes the schedule.
func SetReconciliationSendActive(c *gin.Context) {
	if !requireReconciliationSendEdit(c) {
		return
	}
	job, ok := loadReconciliationSendJob(c)
	if !ok {
		return
	}
	var req struct {
		Active *bool `json:"active" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request"})
		return
	}
	if err := db.DB.Model(&models.Job{}).Where("id = ? AND tenant_id = ?", job.ID, job.TenantID).
		Updates(map[string]any{"is_active": *req.Active, "updated_at": time.Now()}).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Không lưu được."})
		return
	}
	if sched := engine.GetDefaultScheduler(); sched != nil {
		sched.ReloadJobs()
	}
	action := "Tạm dừng"
	if *req.Active {
		action = "Bật lại"
	}
	db.LogActivity(job.TenantID, middleware.GetUserID(c), middleware.GetUserEmail(c), "job.update", "job", job.ID,
		action+" lịch gửi đối soát '"+job.Name+"'", "", c.ClientIP())
	c.JSON(http.StatusOK, gin.H{"is_active": *req.Active})
}

func loadReconciliationSendJob(c *gin.Context) (models.Job, bool) {
	var job models.Job
	err := db.DB.WithContext(c.Request.Context()).Where("id = ? AND tenant_id = ?", c.Param("jobId"), middleware.GetTenantID(c)).Take(&job).Error
	if err != nil || job.JobType != reconciliationjob.JobType {
		c.JSON(http.StatusNotFound, gin.H{"error": "job_not_found"})
		return job, false
	}
	return job, true
}

var personalZaloScheduledHTTPClient = &http.Client{
	Timeout:       150 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

type personalZaloScheduledFile struct {
	destination reconciliation.ScheduledDestination
	deliveryID  string
	filename    string
	message     string
	field       string
	data        []byte
}

// NewPersonalZaloReconciliationSender sends scheduled reconciliation files
// through the personal Zalo gateway.
func NewPersonalZaloReconciliationSender(cfg *config.Config) reconciliationjob.PersonalSender {
	return func(ctx context.Context, d reconciliationjob.ZaloDelivery) reconciliationjob.SendResult {
		return sendPersonalZaloScheduledFile(ctx, cfg, personalZaloScheduledFile{
			destination: d.Destination,
			deliveryID:  d.DeliveryID, filename: d.Filename, message: d.Message,
			field: "pdfBase64", data: d.PDF,
		})
	}
}

func sendPersonalZaloCustomerDebt(ctx context.Context, cfg *config.Config, dest reconciliation.ScheduledDestination, deliveryID, filename, message string, data []byte) reconciliationjob.SendResult {
	if !dest.IsGroup {
		return reconciliationjob.SendResult{Outcome: reconciliationjob.OutcomeFailed, Reason: "File công nợ chỉ gửi được tới nhóm Zalo đã xác minh."}
	}
	return sendPersonalZaloScheduledFile(ctx, cfg, personalZaloScheduledFile{
		destination: dest,
		deliveryID:  deliveryID, filename: filename, message: message,
		field: "xlsxBase64", data: data,
	})
}

func sendPersonalZaloScheduledFile(ctx context.Context, cfg *config.Config, d personalZaloScheduledFile) reconciliationjob.SendResult {
	failed := func(reason string) reconciliationjob.SendResult {
		return reconciliationjob.SendResult{Outcome: reconciliationjob.OutcomeFailed, Reason: reason}
	}
	if cfg == nil || cfg.PersonalZaloGatewayBaseURL == "" {
		return failed("Máy chủ chưa nối cổng Zalo cá nhân.")
	}
	channel := d.destination.Channel
	listCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	accounts, err := listPersonalZaloGatewayAccountsContext(listCtx, cfg.PersonalZaloGatewayBaseURL)
	cancel()
	if err != nil {
		return failed("Không kết nối được cổng Zalo cá nhân.")
	}
	account := findPersonalZaloGatewayAccount(accounts, channel.TenantID, channel.ID)
	if account == nil || account.AccountExternalID != channel.ExternalID {
		return failed("Tài khoản Zalo cá nhân của kênh chưa kết nối cổng gửi.")
	}
	threadType := "user"
	if d.destination.IsGroup {
		threadType = "group"
	}
	message := strings.TrimFunc(d.message, func(r rune) bool { return unicode.IsSpace(r) || r == 0xFEFF })
	body, err := json.Marshal(map[string]any{
		"tenantId": channel.TenantID, "channelId": channel.ID, "accountExternalId": channel.ExternalID,
		"threadType": threadType, "threadId": d.destination.ThreadID, "deliveryId": d.deliveryID,
		"filename": d.filename, d.field: base64.StdEncoding.EncodeToString(d.data),
		"message": message, "issuedAt": time.Now().Unix(),
	})
	if err != nil {
		return failed("Không đóng gói được file.")
	}
	adminSecret := strings.TrimSpace(os.Getenv("PERSONAL_ZALO_GATEWAY_ADMIN_SECRET"))
	if len(adminSecret) < 32 {
		return failed("Máy chủ chưa cấu hình khoá quản trị cổng Zalo cá nhân.")
	}
	endpoint := strings.TrimRight(cfg.PersonalZaloGatewayBaseURL, "/") + "/api/v1/accounts/" + url.PathEscape(account.ID) + "/reconciliation/scheduled"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return failed("Không tạo được yêu cầu gửi.")
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+adminSecret)
	rememberPersonalZaloSaid(ctx, channel, threadType, d.destination.ThreadID, message)
	resp, err := personalZaloScheduledHTTPClient.Do(req)
	if err != nil {
		// The gateway may have sent it before the connection dropped.
		return reconciliationjob.SendResult{Outcome: reconciliationjob.OutcomeUnconfirmed, Reason: "Mất kết nối với cổng Zalo khi đang gửi. Kiểm tra trên Zalo trước khi gửi lại."}
	}
	defer resp.Body.Close()
	var answer struct {
		Error string `json:"error"`
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 16<<10))
	_ = json.Unmarshal(raw, &answer)
	return personalScheduledResult(resp.StatusCode, answer.Error)
}

func personalScheduledResult(status int, code string) reconciliationjob.SendResult {
	unconfirmed := func(reason string) reconciliationjob.SendResult {
		return reconciliationjob.SendResult{Outcome: reconciliationjob.OutcomeUnconfirmed, Reason: reason}
	}
	failed := func(reason string) reconciliationjob.SendResult {
		return reconciliationjob.SendResult{Outcome: reconciliationjob.OutcomeFailed, Reason: reason}
	}
	switch {
	case status == http.StatusOK:
		return reconciliationjob.SendResult{Outcome: reconciliationjob.OutcomeSent}
	case status == http.StatusAccepted:
		return unconfirmed("Lượt gửi này đang được gửi ở nơi khác.")
	case status == http.StatusConflict && code == "group_unavailable":
		return failed("Tài khoản Zalo không còn trong nhóm này.")
	case status == http.StatusConflict && code == "delivery_id_conflict":
		return unconfirmed("Lượt này đã gửi trước đó với file khác. Kiểm tra trên Zalo.")
	case status == http.StatusConflict:
		return failed("Tài khoản Zalo cá nhân của kênh đã đổi, hãy kiểm tra kết nối kênh.")
	case status == http.StatusUnprocessableEntity:
		return unconfirmed("Zalo không xác nhận đã nhận. Kiểm tra trên Zalo trước khi gửi lại.")
	case status == http.StatusServiceUnavailable:
		return failed("Tài khoản Zalo cá nhân đang mất kết nối hoặc không đọc được danh sách nhóm.")
	case status == http.StatusBadRequest:
		return failed("Cổng Zalo từ chối dữ liệu gửi (file hoặc lời nhắn không hợp lệ).")
	case status == http.StatusNotFound:
		return failed("Cổng Zalo không có tài khoản này.")
	case status >= 500:
		return unconfirmed("Cổng Zalo lỗi khi đang gửi. Kiểm tra trên Zalo trước khi gửi lại.")
	default:
		return failed(fmt.Sprintf("Cổng Zalo trả lỗi %d.", status))
	}
}
