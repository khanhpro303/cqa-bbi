package handlers

import (
	"cmp"
	"context"
	"encoding/json"
	"log"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/customercases"
	"github.com/vietbui/chat-quality-agent/customercode"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/knowledge"
	"github.com/vietbui/chat-quality-agent/opsreport"
	"github.com/vietbui/chat-quality-agent/orderactions"
	"github.com/vietbui/chat-quality-agent/salesmissions"
)

var appReadDays = []string{"period", "from", "to"}

// appReadModules is what the bot can read of the app, in the order it is
// offered. A module needs the permissions of its page, counts what the page
// counts and names things as the page does.
func appReadModules() []appReadModule {
	with := func(params ...string) []string { return append(slices.Clone(appReadDays), params...) }
	return []appReadModule{
		{key: "overview", title: "Trang chủ", answers: "Hội thoại với khách có tin trong kỳ theo loại kênh (không tính chat nội bộ), kênh và tác vụ đang bật, số vi phạm QC",
			needs: []string{"messages:r"}, params: appReadDays, run: readAppOverview},
		{key: "service_quality", page: "service-quality", title: "Chất lượng CSKH", answers: "Fanpage: khách tiềm năng cao, vừa, thấp, đã chuyển đổi, nhu cầu, sản phẩm được hỏi, phản hồi, tốc độ trả lời, hội thoại đang chờ và quá hạn",
			needs: []string{models.PermServiceQuality + ":r"}, params: with("channel"), background: true, run: readServiceQuality},
		{key: "complaints", page: "chat-memory?tab=cases", title: "Khiếu nại", answers: "Số khiếu nại theo trạng thái, mức độ, loại, quá hạn, mở và xử lý trong kỳ, danh sách ngắn",
			needs: []string{"cases:r"}, params: with("status", "search", "limit"), statuses: []string{"active", "overdue", "open", "in_progress", "resolved", "cancelled"}, run: readAppComplaints},
		{key: "internal_work", page: "chat-memory?tab=internal-work", title: "Việc nội bộ", answers: "Việc người đang chat được xem: đang mở, quá hạn, theo người nhận",
			params: []string{"status", "search", "limit"}, statuses: []string{"active", "overdue", "resolved"}, servedBy: agents.ToolInternalWorkFind, run: readAppInternalWork},
		{key: "quality_checks", page: "jobs", title: "Vi phạm QC (Tác vụ AI)", answers: "Số vi phạm AI chấm trong kỳ theo mức độ, quy tắc, kênh",
			needs: []string{"jobs:r", "messages:r"}, params: with("channel"), run: readAppQualityChecks},
		{key: "ops_report", page: "ops-reports", title: "Báo cáo vận hành", answers: "Tổng số của báo cáo một ngày đã lập: Zalo và Fanpage. Ngày truyền ở from, bỏ trống là báo cáo mới nhất",
			needs: []string{"reports:r"}, params: []string{"from"}, servedBy: "cqa_get_ops_report", run: readAppOpsReport},
		{key: "channels", page: "channels", title: "Kênh chat", answers: "Các kênh, đang bật hay tắt, bot tự trả lời, lần đồng bộ cuối, số hội thoại",
			needs: []string{"channels:r"}, params: []string{"search"}, run: readAppChannels},
		{key: "jobs", page: "jobs", title: "Tác vụ AI", answers: "Các tác vụ, đang bật hay tắt, lần chạy cuối, số lần chạy lỗi trong kỳ",
			needs: []string{"jobs:r"}, adds: []string{"crm:r"}, params: with("search", "limit"), run: readAppJobs},
		{key: "crm_customers", page: "crm?tab=customers", title: "CRM, khách hàng Zalo", answers: "Số khách đã duyệt, chờ duyệt mã, chờ quét QR, khách mới trong kỳ",
			needs: []string{"crm:r"}, params: appReadDays, run: readAppCustomers},
		{key: "crm_groups", page: "crm?tab=groups", title: "CRM, nhóm Zalo", answers: "Số nhóm khách hàng, nội bộ, chưa phân loại, danh sách tên nhóm",
			needs: []string{"crm:r"}, params: []string{"status", "search", "limit"}, statuses: []string{"customers", "internal", "other"}, run: readAppGroups},
		{key: "campaigns", page: "crm?tab=campaigns", title: "Chiến dịch", answers: "Chiến dịch theo trạng thái, số tin đã gửi và lỗi trong kỳ, lượt sắp gửi",
			needs: []string{"crm:r"}, params: with("status", "search", "limit"), statuses: []string{"draft", "active", "paused", "done"}, run: readAppCampaigns},
		{key: "sales_missions", page: "sales-missions", title: "Nhiệm vụ bán hàng", answers: "Nhiệm vụ theo trạng thái, đang đàm phán, đã chốt, cần quản lý",
			needs: []string{"sales_missions:r"}, params: []string{"status", "search", "limit"},
			statuses: []string{"active", "scheduled", "paused", "awaiting_confirm", "needs_manager", "won", "lost", "cancelled", "expired"}, run: readAppMissions},
		{key: "order_tracking", page: "crm?tab=order_tracking", title: "Theo dõi đơn hàng", answers: "Tổng đơn đã gửi khách, khách đã xác nhận và chờ xác nhận (từ trước tới nay)",
			needs: []string{"orders:r"}, run: readAppOrderTracking},
		{key: "ai_cost", page: "cost-logs", title: "Nhật ký chi phí", answers: "Chi phí AI trong kỳ, hôm nay, tháng này, theo nhóm việc, tác vụ và kênh (USD và VNĐ)",
			needs: []string{"logs:r"}, params: appReadDays, run: readAppAICost},
		{key: "notifications", page: "notifications", title: "Lịch sử thông báo", answers: "Thông báo đã gửi, lỗi, chưa xác nhận trong kỳ theo nguồn",
			needs: []string{"jobs:r|logs:r"}, params: appReadDays, run: readAppNotifications},
		{key: "knowledge_documents", page: "knowledge", title: "Tài liệu chatbot", answers: "Tài liệu sẵn sàng, đang xử lý, lỗi, đã tắt, danh sách tên",
			needs: []string{"knowledge:r"}, params: []string{"status", "search", "limit"}, statuses: []string{"ready", "processing", "failed", "off"}, run: readAppDocuments},
	}
}

var (
	channelTypeNames = labels(map[string]string{"facebook": "Facebook Fanpage", "instagram": "Instagram", "shopee": "Shopee", "zalo_oa": "Zalo OA", "personal_zalo_import": "Zalo cá nhân"})
	severityNames    = labels(map[string]string{"high": "Cao", "medium": "Trung bình", "low": "Thấp"})
)

func readAppOverview(ctx context.Context, in appReadInput) (gin.H, error) {
	window, err := in.window(dashboardLocation(in.db(ctx), in.tenantID), appReadMaxDays)
	if err != nil {
		return nil, err
	}
	internal, err := db.InternalConversations(in.db(ctx), in.tenantID)
	if err != nil {
		return nil, err
	}
	byChannel, err := countAppRead(db.WithCustomers(in.db(ctx).Table("conversations"), "conversations.id", internal).Joins("JOIN channels ON channels.id = conversations.channel_id").
		Where("conversations.tenant_id = ? AND conversations.last_message_at >= ? AND conversations.last_message_at < ?", in.tenantID, window.from, window.to),
		"channels.channel_type", channelTypeNames)
	if err != nil {
		return nil, err
	}
	var channels, jobs, violations int64
	if err := in.db(ctx).Model(&models.Channel{}).Where("tenant_id = ? AND is_active = true", in.tenantID).Count(&channels).Error; err != nil {
		return nil, err
	}
	if err := in.db(ctx).Model(&models.Job{}).Where("tenant_id = ? AND is_active = true", in.tenantID).Count(&jobs).Error; err != nil {
		return nil, err
	}
	if err := dashboardQCResults(in.db(ctx), in.tenantID, window.from, window.to).Count(&violations).Error; err != nil {
		return nil, err
	}
	return gin.H{"period": window.describe(in), "conversations": totalAppRead(byChannel), "conversations_by_channel_type": byChannel,
		"conversations_note": "Hội thoại với khách có tin nhắn mới nhất nằm trong kỳ, không tính chat của nhân viên và nhóm nội bộ.",
		"active_channels":    channels, "active_jobs": jobs, "quality_violations": violations}, nil
}

func readAppComplaints(ctx context.Context, in appReadInput) (gin.H, error) {
	loc := tenantLocation(in.tenantID)
	window, err := in.window(loc, appReadMaxDays)
	if err != nil {
		return nil, err
	}
	complaints := func() *gorm.DB {
		return in.matching(in.db(ctx).Model(&models.CustomerCase{}).Where("tenant_id = ? AND case_kind = ?", in.tenantID, customercases.CaseKindComplaint),
			"title", "customer_name", "customer_code", "reporter_name", "receipt_code", "work_ref")
	}
	unresolved := []string{customercases.StatusOpen, customercases.StatusInProgress}
	// Late as on the page: past the set time, or a day after it was opened.
	late := func(query *gorm.DB) *gorm.DB {
		return query.Where("status IN ? AND COALESCE(complaint_due_at, DATE_ADD(created_at, INTERVAL 24 HOUR)) < ?", unresolved, in.now)
	}
	byStatus, err := countAppRead(complaints(), "status", caseStatusName)
	if err != nil {
		return nil, err
	}
	bySeverity, err := countAppRead(complaints().Where("status IN ?", unresolved), "severity", severityNames)
	if err != nil {
		return nil, err
	}
	byType, err := countAppRead(complaints().Where("created_at >= ? AND created_at < ?", window.from, window.to), "type", customercases.TypeLabel)
	if err != nil {
		return nil, err
	}
	var overdue, resolved int64
	if err := late(complaints()).Count(&overdue).Error; err != nil {
		return nil, err
	}
	if err := complaints().Where("status = ? AND resolved_at >= ? AND resolved_at < ?", customercases.StatusResolved, window.from, window.to).Count(&resolved).Error; err != nil {
		return nil, err
	}

	query, order := complaints(), "updated_at DESC, id"
	switch status := cmp.Or(in.args["status"], "active"); status {
	case "active":
		query, order = query.Where("status IN ?", unresolved), "FIELD(severity, 'high', 'medium', 'low'), created_at, id"
	case "overdue":
		query, order = late(query), "created_at, id"
	default:
		query = query.Where("status = ?", status)
	}
	var rows []models.CustomerCase
	if err := query.Select("id, receipt_code, title, customer_name, severity, status, assignee_name, created_at").Order(order).Limit(in.limit).Find(&rows).Error; err != nil {
		return nil, err
	}
	list := []gin.H{}
	for _, row := range rows {
		list = append(list, gin.H{"ref": row.DisplayRef(), "title": row.Title, "customer": row.CustomerName, "severity": severityNames(row.Severity),
			"status": caseStatusName(row.Status), "assignee": row.AssigneeName, "opened": localTime(&row.CreatedAt, loc)})
	}
	return gin.H{"all_time_by_status": byStatus, "unresolved_by_severity": bySeverity, "overdue_now": overdue,
		"period": window.describe(in), "opened_in_period": totalAppRead(byType), "opened_in_period_by_type": byType, "resolved_in_period": resolved, "list": list}, nil
}

var caseStatusName = labels(map[string]string{customercases.StatusOpen: "Mới", customercases.StatusInProgress: "Đang xử lý",
	customercases.StatusResolved: "Đã xử lý", customercases.StatusCancelled: "Đã đóng"})

func readAppInternalWork(ctx context.Context, in appReadInput) (gin.H, error) {
	// The board as this person sees it: their own work, what they gave, their staff's.
	items, err := casework.ListManagedWork(ctx, casework.ManagedWorkScope{TenantID: in.tenantID, UserID: in.userID})
	if err != nil {
		return nil, err
	}
	loc, search := tenantLocation(in.tenantID), customercode.Fold(in.args["search"])
	status := cmp.Or(in.args["status"], "active")
	counts, overdueNow, byAssignee, list := map[string]int{}, 0, map[string]*appReadCount{}, []gin.H{}
	for _, item := range items {
		if !strings.Contains(customercode.Fold(item.DisplayRef()+" "+item.Title+" "+item.AssigneeName), search) {
			continue
		}
		active := customercases.IsOpen(item.Status)
		overdue := active && item.DueAt != nil && item.DueAt.Before(in.now)
		counts[workStatusName(item.Status)]++
		if overdue {
			overdueNow++
		}
		if active {
			// Two people can have one name.
			who := cmp.Or(item.AssigneeID, item.AssigneeWhitelistID, item.AssigneeZaloID, item.AssigneeName)
			if byAssignee[who] == nil {
				byAssignee[who] = &appReadCount{Name: cmp.Or(item.AssigneeName, "Chưa có người nhận")}
			}
			byAssignee[who].Count++
		}
		if (status == "active" && active) || (status == "overdue" && overdue) || status == item.Status {
			if len(list) < in.limit {
				row := gin.H{"ref": item.DisplayRef(), "title": item.Title, "assignee": item.AssigneeName, "status": workStatusName(item.Status),
					"due": localTime(item.DueAt, loc), "overdue": overdue}
				if dueSuggestedByAI(item) {
					row["due_suggested_by_ai"] = true
				}
				list = append(list, row)
			}
		}
	}
	people := []appReadCount{}
	for _, person := range byAssignee {
		people = append(people, *person)
	}
	slices.SortFunc(people, func(a, b appReadCount) int { return cmp.Or(cmp.Compare(b.Count, a.Count), cmp.Compare(a.Name, b.Name)) })
	out := gin.H{"by_status": counts, "overdue_now": overdueNow, "active_by_assignee": people[:min(appReadMaxLimit, len(people))], "list": list}
	if len(items) == 500 {
		out["note"] = "Chỉ tính 500 việc cập nhật gần nhất."
	}
	return out, nil
}

var workStatusName = labels(map[string]string{customercases.StatusOpen: "Cần làm", customercases.StatusInProgress: "Đang làm",
	customercases.StatusResolved: "Đã xong", customercases.StatusCancelled: "Đã hủy"})

func readAppQualityChecks(ctx context.Context, in appReadInput) (gin.H, error) {
	window, err := in.window(dashboardLocation(in.db(ctx), in.tenantID), appReadMaxDays)
	if err != nil {
		return nil, err
	}
	channel, err := in.channel(ctx, "")
	if err != nil {
		return nil, err
	}
	violations := func() *gorm.DB {
		query := dashboardQCResults(in.db(ctx), in.tenantID, window.from, window.to)
		if channel != nil {
			query = query.Where("conversation_id IN (?)", in.db(ctx).Model(&models.Conversation{}).Select("id").Where("tenant_id = ? AND channel_id = ?", in.tenantID, channel.ID))
		}
		return query
	}
	bySeverity, err := countAppRead(violations(), "severity", labels(map[string]string{"NGHIEM_TRONG": "Nghiêm trọng", "CAN_CAI_THIEN": "Cần cải thiện"}))
	if err != nil {
		return nil, err
	}
	byRule, err := countAppRead(violations(), "rule_name", nil)
	if err != nil {
		return nil, err
	}
	out := gin.H{"period": window.describe(in), "violations": totalAppRead(bySeverity), "by_severity": bySeverity, "top_rules": byRule[:min(10, len(byRule))]}
	if channel != nil {
		out["channel"] = channel.Name
		return out, nil
	}
	byChannel := []appReadCount{}
	err = in.db(ctx).Table("job_results").Select("channels.name AS name, COUNT(*) AS count").
		Joins("JOIN conversations ON conversations.id = job_results.conversation_id").Joins("JOIN channels ON channels.id = conversations.channel_id").
		Where("job_results.tenant_id = ? AND job_results.result_type = 'qc_violation' AND job_results.created_at >= ? AND job_results.created_at < ?", in.tenantID, window.from, window.to).
		Group("channels.id, channels.name").Order("count DESC, name").Limit(20).Scan(&byChannel).Error
	out["by_channel"] = byChannel
	return out, err
}

func readAppOpsReport(ctx context.Context, in appReadInput) (gin.H, error) {
	reports := func() *gorm.DB { return in.db(ctx).Model(&models.OpsReport{}).Where("tenant_id = ?", in.tenantID) }
	var dates []string
	if err := reports().Distinct("report_date").Order("report_date DESC").Limit(31).Pluck("report_date", &dates).Error; err != nil {
		return nil, err
	}
	if len(dates) == 0 {
		return nil, refuseAppRead("no_report", "Công ty chưa có Báo cáo vận hành nào.")
	}
	date := cmp.Or(in.args["from"], dates[0])
	// A day can have several reports, made again or Zalo and Messenger apart:
	// each part comes from the newest one that has it.
	var stored []string
	if err := reports().Where("report_date = ?", date).Order("created_at DESC").Limit(10).Pluck("data", &stored).Error; err != nil {
		return nil, err
	}
	if len(stored) == 0 {
		return nil, refuseAppRead("no_report", "Chưa có báo cáo ngày này. Các ngày gần nhất có báo cáo: %s.", strings.Join(dates[:min(7, len(dates))], ", "))
	}
	out := gin.H{"date": date, "latest_dates": dates[:min(7, len(dates))]}
	for _, data := range stored {
		var report opsreport.Report
		if err := json.Unmarshal([]byte(data), &report); err != nil {
			log.Printf("[app-read] tenant %s: report of %s: %v", in.tenantID, date, err)
			continue
		}
		used := false
		if out["zalo"] == nil && report.Zalo.Included {
			used, out["zalo"] = true, report.Zalo.Totals
		}
		if out["fanpages"] == nil && report.Messenger.Included {
			used = true
			pages := []gin.H{}
			for _, page := range report.Messenger.Pages[:min(20, len(report.Messenger.Pages))] {
				leads := []appReadCount{}
				for _, level := range opsreport.LeadLevels {
					if n := page.LeadConversations[level]; n > 0 {
						leads = append(leads, appReadCount{opsreport.LeadLevelNames[level], int64(n)})
					}
				}
				pages = append(pages, gin.H{"name": page.Name, "conversations": page.Conversations, "customer_messages": page.CustomerMessages,
					"staff_messages": page.AgentMessages, "customer_potential_conversations": leads, "conversations_not_analysed": page.Unanalyzed})
			}
			out["fanpages"] = pages
		}
		if used && len(report.Warnings) > 0 {
			out["note"] = "Báo cáo ngày này có phần lập chưa đủ."
		}
	}
	if out["zalo"] == nil && out["fanpages"] == nil {
		return nil, refuseAppRead("no_report", "Báo cáo ngày này không có số liệu Zalo hay Fanpage.")
	}
	return out, nil
}

func readAppChannels(ctx context.Context, in appReadInput) (gin.H, error) {
	matching := func() *gorm.DB {
		return in.matching(in.db(ctx).Model(&models.Channel{}).Where("tenant_id = ?", in.tenantID), "name")
	}
	var total, active int64
	if err := matching().Count(&total).Error; err != nil {
		return nil, err
	}
	if err := matching().Where("is_active = true").Count(&active).Error; err != nil {
		return nil, err
	}
	var channels []models.Channel
	if err := matching().
		Select("id, name, channel_type, is_active, auto_reply_enabled, last_sync_at, last_sync_status").
		Order("is_active DESC, created_at DESC").Limit(50).Find(&channels).Error; err != nil {
		return nil, err
	}
	conversations := map[string]int64{}
	counts, err := countAppRead(in.db(ctx).Model(&models.Conversation{}).Where("tenant_id = ?", in.tenantID), "channel_id", nil)
	if err != nil {
		return nil, err
	}
	for _, row := range counts {
		conversations[row.Name] = row.Count
	}
	loc, list := tenantLocation(in.tenantID), []gin.H{}
	for _, channel := range channels {
		row := gin.H{"name": channel.Name, "type": channelTypeNames(channel.ChannelType), "active": channel.IsActive, "conversations": conversations[channel.ID],
			"last_sync": localTime(channel.LastSyncAt, loc), "sync_status": runStatusNames(channel.LastSyncStatus)}
		if channel.ChannelType == "zalo_oa" {
			row["bot_auto_reply"] = channel.AutoReplyEnabled
		}
		list = append(list, row)
	}
	return gin.H{"channels": total, "active": active, "list": list}, nil
}

var runStatusNames = labels(map[string]string{"success": "Thành công", "running": "Đang chạy", "syncing": "Đang đồng bộ", "cancelled": "Đã hủy",
	"partial": "Hoàn thành một phần", "error": "Lỗi", "pending": "Chờ đồng bộ"})

func readAppJobs(ctx context.Context, in appReadInput) (gin.H, error) {
	loc := tenantLocation(in.tenantID)
	window, err := in.window(loc, appReadMaxDays)
	if err != nil {
		return nil, err
	}
	jobs := func() *gorm.DB {
		return in.matching(in.db(ctx).Model(&models.Job{}).Where("tenant_id = ?", in.tenantID), "name")
	}
	var total, active int64
	if err := jobs().Count(&total).Error; err != nil {
		return nil, err
	}
	if err := jobs().Where("is_active = true").Count(&active).Error; err != nil {
		return nil, err
	}
	// The runs of the customers' debt job are for people who may read the CRM
	// (ListJobRuns).
	shown := jobs().Select("id")
	if !in.may("crm", "r") {
		shown = shown.Where("job_type <> ?", CustomerDebtJobType)
	}
	runs, err := countAppRead(in.db(ctx).Model(&models.JobRun{}).
		Where("tenant_id = ? AND started_at >= ? AND started_at < ? AND job_id IN (?)", in.tenantID, window.from, window.to, shown), "status", runStatusNames)
	if err != nil {
		return nil, err
	}
	var rows []models.Job
	if err := jobs().Select("name, is_active, last_run_at, last_run_status").Order("is_active DESC, last_run_at DESC, id").Limit(in.limit).Find(&rows).Error; err != nil {
		return nil, err
	}
	list := []gin.H{}
	for _, job := range rows {
		list = append(list, gin.H{"name": job.Name, "active": job.IsActive, "last_run": localTime(job.LastRunAt, loc), "last_run_status": runStatusNames(job.LastRunStatus)})
	}
	return gin.H{"jobs": total, "active": active, "period": window.describe(in), "runs_in_period": runs, "list": list}, nil
}

func readAppCustomers(ctx context.Context, in appReadInput) (gin.H, error) {
	window, err := in.window(tenantLocation(in.tenantID), appReadMaxDays)
	if err != nil {
		return nil, err
	}
	customers := func() *gorm.DB { return in.db(ctx).Model(&models.ZaloCustomer{}).Where("tenant_id = ?", in.tenantID) }
	names := labels(map[string]string{"approved": "Khách hàng Zalo", "pending_approval": "Chờ duyệt mã", "pending_verify": "Chờ quét QR"})
	byStatus, err := countAppRead(customers(), "status", names)
	if err != nil {
		return nil, err
	}
	created, err := countAppRead(customers().Where("created_at >= ? AND created_at < ?", window.from, window.to), "status", names)
	return gin.H{"by_status": byStatus, "period": window.describe(in), "created_in_period_by_status": created}, err
}

// appGroupKind sorts a group as the CRM directory does: a customer code makes
// it a customers' group, whatever the internal switch says.
const appGroupKind = `CASE WHEN TRIM(crm_groups.customer_code) <> '' OR EXISTS (SELECT 1 FROM crm_group_customer_codes AS code
	WHERE code.tenant_id = crm_groups.tenant_id AND code.group_id = crm_groups.id AND TRIM(code.customer_code) <> '') THEN 'customers'
	WHEN crm_groups.bot_internal THEN 'internal' ELSE 'other' END`

func readAppGroups(ctx context.Context, in appReadInput) (gin.H, error) {
	groups := func() *gorm.DB {
		return in.matching(in.db(ctx).Model(&models.CRMGroup{}).Where("crm_groups.tenant_id = ?", in.tenantID), "crm_groups.name")
	}
	names := labels(map[string]string{"customers": "Nhóm khách hàng", "internal": "Nội bộ", "other": "Chưa phân loại · Bot tắt"})
	byKind, err := countAppRead(groups(), appGroupKind, names)
	if err != nil {
		return nil, err
	}
	query := groups()
	if status := in.args["status"]; status != "" {
		query = query.Where(appGroupKind+" = ?", status)
	}
	var rows []struct{ Name, Kind string }
	if err := query.Select("crm_groups.name AS name, " + appGroupKind + " AS kind").Order("crm_groups.name, crm_groups.id").Limit(in.limit).Scan(&rows).Error; err != nil {
		return nil, err
	}
	list := []gin.H{}
	for _, row := range rows {
		list = append(list, gin.H{"name": row.Name, "kind": names(row.Kind)})
	}
	return gin.H{"groups": totalAppRead(byKind), "by_kind": byKind, "list": list, "note": "Không tính nhóm đã lưu trữ."}, nil
}

func readAppCampaigns(ctx context.Context, in appReadInput) (gin.H, error) {
	window, err := in.window(tenantLocation(in.tenantID), appReadMaxDays)
	if err != nil {
		return nil, err
	}
	var campaigns []models.Campaign
	if err := in.matching(in.db(ctx).Select("id, name, status").Preload("Segments", func(q *gorm.DB) *gorm.DB { return q.Select("id, campaign_id, next_run_at") }).
		Where("tenant_id = ?", in.tenantID), "name").Order("created_at DESC").Find(&campaigns).Error; err != nil {
		return nil, err
	}
	var runs []struct {
		CampaignID string
		Sent, Fail int64
	}
	if err := in.db(ctx).Model(&models.CampaignRun{}).Select("campaign_id, SUM(sent_count) AS sent, SUM(fail_count) AS fail").
		Where("tenant_id = ? AND started_at >= ? AND started_at < ?", in.tenantID, window.from, window.to).Group("campaign_id").Scan(&runs).Error; err != nil {
		return nil, err
	}
	var followUps []appReadCount
	if err := in.db(ctx).Model(&models.CampaignFollowUpDelivery{}).Select("campaign_id AS name, COUNT(*) AS count").
		Where("tenant_id = ? AND status = ?", in.tenantID, "pending").Group("campaign_id").Scan(&followUps).Error; err != nil {
		return nil, err
	}
	sent, failed, pending := map[string]int64{}, map[string]int64{}, map[string]int64{}
	for _, run := range runs {
		sent[run.CampaignID], failed[run.CampaignID] = run.Sent, run.Fail
	}
	for _, row := range followUps {
		pending[row.Name] = row.Count
	}
	names := labels(map[string]string{"draft": "Nháp", "active": "Đang chạy", "paused": "Tạm dừng", "done": "Hoàn tất"})
	byStatus, list := map[string]int{}, []gin.H{}
	var totalSent, totalFailed, upcoming int64
	for _, campaign := range campaigns {
		byStatus[names(campaign.Status)]++
		totalSent, totalFailed, upcoming = totalSent+sent[campaign.ID], totalFailed+failed[campaign.ID], upcoming+pending[campaign.ID]
		if status := in.args["status"]; (status == "" || status == campaign.Status) && len(list) < in.limit {
			list = append(list, gin.H{"name": campaign.Name, "status": names(campaign.Status), "sent_in_period": sent[campaign.ID], "failed_in_period": failed[campaign.ID],
				"upcoming": int64(countUpcomingRuns([]models.Campaign{campaign})) + pending[campaign.ID]})
		}
	}
	out := gin.H{"campaigns": len(campaigns), "by_status": byStatus, "period": window.describe(in), "messages_sent_in_period": totalSent, "messages_failed_in_period": totalFailed,
		"upcoming_sends": upcoming + int64(countUpcomingRuns(campaigns)), "list": list}
	if total := totalSent + totalFailed; total > 0 {
		out["success_percent"] = math.Round(float64(totalSent)*1000/float64(total)) / 10
	}
	return out, nil
}

var missionStatusName = labels(map[string]string{salesmissions.StatusActive: "Đang đàm phán", salesmissions.StatusScheduled: "Chờ tới giờ bắt đầu",
	salesmissions.StatusPaused: "Tạm dừng", salesmissions.StatusAwaitingConfirm: "Chờ khách XÁC NHẬN đơn", salesmissions.StatusNeedsManager: "Cần quản lý",
	salesmissions.StatusWon: "Đã chốt", salesmissions.StatusLost: "Khách từ chối", salesmissions.StatusCancelled: "Đã huỷ", salesmissions.StatusExpired: "Hết hạn"})

// readAppMissions reads the missions without salesmissions.List: that one
// brings them up to date on the way, which writes and may message staff. The
// status they would get is worked out here (see salesmissions.Refresh).
func readAppMissions(ctx context.Context, in appReadInput) (gin.H, error) {
	loc := tenantLocation(in.tenantID)
	missions := in.matching(in.db(ctx).Table("sales_missions AS m").
		Joins("LEFT JOIN order_actions AS a ON a.id = m.order_action_id AND a.tenant_id = m.tenant_id AND m.order_action_id <> ''").
		Where("m.tenant_id = ? AND m.sandbox = ?", in.tenantID, false), "m.title", "m.customer_name", "m.customer_code", "m.product_name")
	var rows []struct {
		Title, CustomerName, ProductName, Status string
		Deadline, ActionExpiresAt                *time.Time
		ActionStatus                             string
		Quantity                                 int
	}
	if err := missions.Select(`m.title, m.customer_name, m.product_name, m.status, m.deadline, m.quantity,
		COALESCE(a.status, '') AS action_status, a.expires_at AS action_expires_at`).Order("m.created_at DESC, m.id").Limit(500).Scan(&rows).Error; err != nil {
		return nil, err
	}
	byStatus, list := map[string]int{}, []gin.H{}
	for _, row := range rows {
		status := row.Status
		switch status {
		case salesmissions.StatusActive, salesmissions.StatusPaused, salesmissions.StatusScheduled:
			if row.Deadline != nil && in.now.After(*row.Deadline) {
				status = salesmissions.StatusExpired
			}
		case salesmissions.StatusAwaitingConfirm:
			switch row.ActionStatus {
			case orderactions.StatusDone:
				status = salesmissions.StatusWon
			case orderactions.StatusFailed, orderactions.StatusUnknown, orderactions.StatusFamilyChanged:
				status = salesmissions.StatusNeedsManager
			case orderactions.StatusDeclined, orderactions.StatusSuperseded:
				status = salesmissions.StatusActive
			case orderactions.StatusPending:
				if row.ActionExpiresAt != nil && in.now.After(*row.ActionExpiresAt) {
					status = salesmissions.StatusActive
				}
			}
		}
		byStatus[missionStatusName(status)]++
		if want := in.args["status"]; (want == "" || want == status) && len(list) < in.limit {
			list = append(list, gin.H{"title": row.Title, "customer": row.CustomerName, "product": row.ProductName, "quantity": row.Quantity,
				"status": missionStatusName(status), "deadline": localTime(row.Deadline, loc)})
		}
	}
	out := gin.H{"missions": len(rows), "by_status": byStatus, "list": list}
	if len(rows) == 500 {
		out["note"] = "Chỉ tính 500 nhiệm vụ mới nhất."
	}
	return out, nil
}

func readAppOrderTracking(ctx context.Context, in appReadInput) (gin.H, error) {
	var found struct{ Total, Confirmed int64 }
	if err := crmOrderTrackingSource(in.db(ctx), in.tenantID).
		Select("/*+ MAX_EXECUTION_TIME(8000) */ COUNT(*) AS total, COUNT(tracking.confirmed_at) AS confirmed").Scan(&found).Error; err != nil {
		return nil, err
	}
	return gin.H{"scope": "Từ trước tới nay, không lọc theo ngày", "orders": found.Total, "confirmed_by_customer": found.Confirmed,
		"waiting_for_customer": found.Total - found.Confirmed}, nil
}

func readAppAICost(ctx context.Context, in appReadInput) (gin.H, error) {
	loc := dashboardLocation(in.db(ctx), in.tenantID)
	window, err := in.window(loc, appReadMaxDays)
	if err != nil {
		return nil, err
	}
	now := in.now.In(loc)
	costs, err := dashboardAICosts(in.db(ctx), in.tenantID, time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc), window.from, window.to)
	if err != nil {
		return nil, err
	}
	rate, err := appExchangeRate(in.db(ctx), in.tenantID)
	if err != nil {
		return nil, err
	}
	money := func(usd float64) gin.H {
		return gin.H{"usd": math.Round(usd*10000) / 10000, "vnd": math.Round(usd * rate)}
	}
	// Split and named as on the page.
	period := aiCostPeriod{from: window.from, to: window.to, previousFrom: window.from, previousTo: window.from}
	reading, err := readAICost(in.db(ctx), aiCostFilter{tenantID: in.tenantID}, period, nil)
	if err != nil {
		return nil, err
	}
	top := func(by string) ([]gin.H, error) {
		rows := reading.rows(by)
		rows = rows[:min(len(rows), 10)]
		out := []gin.H{}
		if err := nameAICostRows(ctx, in.db(ctx), in.tenantID, by, rows); err != nil {
			return nil, err
		}
		for _, row := range rows {
			line := money(row.TotalCost)
			line["name"] = row.Label
			out = append(out, line)
		}
		return out, nil
	}
	byArea, err := top("area")
	if err != nil {
		return nil, err
	}
	byTask, err := top("task")
	if err != nil {
		return nil, err
	}
	byChannel, err := top("channel")
	if err != nil {
		return nil, err
	}
	return gin.H{"period": window.describe(in), "cost_in_period": money(costs.Period), "cost_today": money(costs.Today), "cost_this_month": money(costs.Month),
		"top_areas": byArea, "top_tasks": byTask, "top_channels": byChannel, "exchange_rate_vnd": rate}, nil
}

// appExchangeRate is the company's USD rate, as the dashboard uses it.
func appExchangeRate(database *gorm.DB, tenantID string) (float64, error) {
	var values []string
	err := database.Model(&models.AppSetting{}).Where("tenant_id = ? AND setting_key = ?", tenantID, "exchange_rate_vnd").Limit(1).Pluck("value_plain", &values).Error
	if len(values) > 0 {
		if rate, parseErr := strconv.ParseFloat(values[0], 64); parseErr == nil && rate > 0 {
			return rate, err
		}
	}
	return 26000, err
}

func readAppNotifications(ctx context.Context, in appReadInput) (gin.H, error) {
	window, err := in.window(tenantLocation(in.tenantID), appReadMaxDays)
	if err != nil {
		return nil, err
	}
	logs := func() *gorm.DB {
		return in.db(ctx).Model(&models.NotificationLog{}).Where("tenant_id = ? AND sent_at >= ? AND sent_at < ?", in.tenantID, window.from, window.to)
	}
	byStatus, err := countAppRead(logs(), "status", labels(map[string]string{"sent": "Đã gửi", "failed": "Lỗi", "unconfirmed": "Chưa xác nhận"}))
	if err != nil {
		return nil, err
	}
	sources := labels(map[string]string{"": "Tác vụ AI", "job": "Tác vụ AI", "campaign": "Chiến dịch", "handover": "Chuyển nhân viên", "ai_failure": "AI lỗi", "internal_work": "Việc nội bộ",
		"agent_memory_guard": "AI dừng tác vụ", "order_confirm_debt": "Xác nhận đơn công nợ", "order_debt_hold": "Đơn giữ do công nợ"})
	bySource, err := countAppRead(logs(), "source", sources)
	if err != nil {
		return nil, err
	}
	failed, err := countAppRead(logs().Where("status = ?", "failed"), "source", sources)
	return gin.H{"period": window.describe(in), "notifications": totalAppRead(byStatus), "by_status": byStatus, "by_source": bySource, "failed_by_source": failed}, err
}

// appDocumentState is a document's state as its page shows it: switched off
// comes before how its indexing went.
const appDocumentState = `CASE WHEN enabled = 0 THEN 'off' ELSE status END`

func readAppDocuments(ctx context.Context, in appReadInput) (gin.H, error) {
	documents := func() *gorm.DB {
		return in.matching(in.db(ctx).Model(&models.KnowledgeDocument{}).Where("tenant_id = ? AND status <> ?", in.tenantID, knowledge.StatusArchived), "title")
	}
	names := labels(map[string]string{"off": "Đã tắt", knowledge.StatusReady: "Sẵn sàng", knowledge.StatusProcessing: "Đang xử lý", knowledge.StatusFailed: "Lỗi"})
	byState, err := countAppRead(documents(), appDocumentState, names)
	if err != nil {
		return nil, err
	}
	query := documents()
	if status := in.args["status"]; status != "" {
		query = query.Where(appDocumentState+" = ?", status)
	}
	var rows []struct{ Title, State string }
	if err := query.Select("title, " + appDocumentState + " AS state").Order("created_at DESC, id").Limit(in.limit).Scan(&rows).Error; err != nil {
		return nil, err
	}
	list := []gin.H{}
	for _, row := range rows {
		list = append(list, gin.H{"title": row.Title, "status": names(row.State)})
	}
	return gin.H{"documents": totalAppRead(byState), "by_status": byState, "list": list, "note": "Không tính tài liệu đã lưu trữ."}, nil
}
