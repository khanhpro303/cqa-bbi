package models

import (
	"encoding/json"
	"strings"
)

// Member permission groups (user_tenants.permissions JSON keys). Each value is
// a subset of "rwd". Owner has full access; Admin needs explicit AI grants.
const (
	PermChannels  = "channels"  // Kênh chat
	PermMessages  = "messages"  // Hội thoại: tin nhắn, hồ sơ và phiên chat
	PermCases     = "cases"     // Khiếu nại (Quản trị)
	PermReports   = "reports"   // Báo cáo vận hành
	PermJobs      = "jobs"      // Công việc phân tích
	PermCRM       = "crm"       // CRM: nhóm, khách, chiến dịch
	PermOrders    = "orders"    // Theo dõi đơn hàng
	PermDropship  = "dropship"  // Giao hàng Dropship: vận đơn (r = theo dõi, w = tạo, gán khách)
	PermKnowledge = "knowledge" // Knowledge, tư vấn sản phẩm
	PermAIAgents  = "ai_agents" // Legacy key for product recommendation operations
	PermLogs      = "logs"      // Nhật ký hoạt động, chi phí
	PermSettings  = "settings"  // Cấu hình hệ thống
	// PermCompanyZalo: type messages to customers as the company's Zalo, that is
	// a Zalo OA or a personal account that is not a staff member's own (w), on the
	// Messages page and through the app's own chat. It adds to messages:w, which
	// is enough for one's own Zalo and the other channels. Campaigns and sales
	// missions, which also reach customers from there, have rights of their own.
	PermCompanyZalo = "company_zalo"
	// PermServiceQuality: báo cáo, đánh giá và hàng chờ Messenger.
	PermServiceQuality = "service_quality"
	// PermSalesAgents: create and edit Sales agents and the sales
	// coordinator (r = see them, w = change them).
	PermSalesAgents          = "sales_agents" // Legacy key accepted in older permission payloads.
	PermAIEngines            = "ai_engines"
	PermAIAgentManagement    = "ai_agent_management"
	PermAIConfiguration      = "ai_configuration"
	PermSalesAgentManagement = "sales_agent_management"
	// PermSalesMissions: sales missions (r = see them, w = assign, edit,
	// pause, cancel).
	PermSalesMissions = "sales_missions"
	// PermPersonalAssistants: a staff member's own AI assistants (r = open
	// the page, w = create them and give them work). They spend on AI and work
	// with their owner's rights, so the workspace Owner grants it to each
	// person, admins included.
	PermPersonalAssistants = "personal_assistants"
	// PermAppChatTelegram: use the in-app chat from Telegram, through a bot of
	// one's own (w). What the assistant answers then leaves the company for
	// Telegram, so the Owner grants it to each person, admins included.
	PermAppChatTelegram = "app_chat_telegram"
	// PermSecondBrain: train the company's vault of notes on Google Drive by
	// chat (w). It changes files that everyone's answers come from, and shows
	// the vault's own rules, so the Owner grants it to each person, admins
	// included.
	PermSecondBrain = "second_brain"
	// PermWorkSuggestions: what the AI suggests when it looks through the app
	// (r = have it look for oneself and see what came of it, w = have that done or
	// put aside). It opens nothing else: the AI looks with the rights the person
	// has.
	PermWorkSuggestions = "work_suggestions"
)

// MemberPermissionGroups lists every group in display order.
var MemberPermissionGroups = []string{
	PermChannels, PermMessages, PermCompanyZalo, PermServiceQuality, PermCases, PermReports, PermJobs, PermCRM,
	PermOrders, PermDropship, PermKnowledge, PermAIAgents, PermSalesAgents, PermSalesMissions, PermWorkSuggestions, PermLogs, PermSettings,
	PermAIEngines, PermAIAgentManagement, PermAIConfiguration, PermSalesAgentManagement, PermPersonalAssistants,
	PermAppChatTelegram, PermSecondBrain,
}

// ProtectedAIPermissionGroups must be explicitly granted by the workspace Owner.
var ProtectedAIPermissionGroups = []string{
	PermAIEngines, PermAIAgentManagement, PermAIConfiguration, PermSalesAgentManagement, PermPersonalAssistants,
	PermAppChatTelegram, PermSecondBrain,
}

func IsProtectedAIPermission(resource string) bool {
	for _, group := range ProtectedAIPermissionGroups {
		if group == resource {
			return true
		}
	}
	return false
}

// ExpandLegacyMemberPermissions adds the groups split out of the original
// four (channels, messages, jobs, settings) so nobody loses access when the
// finer groups start being enforced. Only groups missing from the JSON are
// filled; a group already present (even empty) is left alone. It returns the
// new JSON and whether anything changed.
//
//	settings  → crm (read only), orders, knowledge, ai_agents, logs
//	messages  → cases (same letters)
//	jobs r + messages r → reports r
func ExpandLegacyMemberPermissions(permissions string) (string, bool) {
	if permissions == "" {
		return permissions, false
	}
	perms := map[string]string{}
	if err := json.Unmarshal([]byte(permissions), &perms); err != nil || perms == nil {
		return permissions, false
	}
	changed := false
	fill := func(key, value string) {
		if _, ok := perms[key]; ok {
			return
		}
		perms[key] = value
		changed = true
	}
	settings := readWrite(perms[PermSettings])
	// Existing settings write access did not allow editing groups or sending campaigns.
	fill(PermCRM, strings.Trim(settings, "w"))
	for _, key := range []string{PermOrders, PermKnowledge, PermAIAgents, PermLogs} {
		fill(key, settings)
	}
	fill(PermCases, readWrite(perms[PermMessages]))
	reports := ""
	if hasLetter(perms[PermJobs], 'r') && hasLetter(perms[PermMessages], 'r') {
		reports = "r"
	}
	fill(PermReports, reports)
	if !changed {
		return permissions, false
	}
	out, err := json.Marshal(perms)
	if err != nil {
		return permissions, false
	}
	return string(out), true
}

// ExpandServiceQualityPermission preserves the previous Messages grant for
// legacy members. An explicit Service Quality value, including "", takes precedence.
func ExpandServiceQualityPermission(permissions string) (string, bool) {
	var perms map[string]string
	if err := json.Unmarshal([]byte(permissions), &perms); err != nil || perms == nil {
		return permissions, false
	}
	if _, ok := perms[PermServiceQuality]; ok {
		return permissions, false
	}
	perms[PermServiceQuality] = readWrite(perms[PermMessages])
	out, err := json.Marshal(perms)
	if err != nil {
		return permissions, false
	}
	return string(out), true
}

// ExpandCompanyZaloPermission lets the members who answer customers go on
// writing as the company's Zalo. An explicit value, including "", takes
// precedence.
func ExpandCompanyZaloPermission(permissions string) (string, bool) {
	var perms map[string]string
	if err := json.Unmarshal([]byte(permissions), &perms); err != nil || perms == nil {
		return permissions, false
	}
	if _, ok := perms[PermCompanyZalo]; ok {
		return permissions, false
	}
	perms[PermCompanyZalo] = ""
	if hasLetter(perms[PermMessages], 'w') {
		perms[PermCompanyZalo] = "rw"
	}
	out, err := json.Marshal(perms)
	if err != nil {
		return permissions, false
	}
	return string(out), true
}

// ExpandDropshipPermission gives whoever worked with shipments, when they were
// part of Orders, the same grant on their own right. An explicit value,
// including "", takes precedence.
func ExpandDropshipPermission(permissions string) (string, bool) {
	var perms map[string]string
	if err := json.Unmarshal([]byte(permissions), &perms); err != nil || perms == nil {
		return permissions, false
	}
	if _, ok := perms[PermDropship]; ok {
		return permissions, false
	}
	perms[PermDropship] = readWrite(perms[PermOrders])
	out, err := json.Marshal(perms)
	if err != nil {
		return permissions, false
	}
	return string(out), true
}

// readWrite keeps only r and w; delete rights are never inherited.
func readWrite(value string) string {
	out := ""
	if hasLetter(value, 'r') {
		out += "r"
	}
	if hasLetter(value, 'w') {
		out += "w"
	}
	return out
}

func hasLetter(value string, letter rune) bool {
	for _, r := range value {
		if r == letter {
			return true
		}
	}
	return false
}

// HasMemberPermission is the workspace permission policy: the Owner has every
// grant; an Admin has every grant except the protected AI groups, which it
// needs explicitly like a Member. middleware.HasPermission and domain
// packages that check a person's grants outside a request use this.
func HasMemberPermission(role, permissions, resource, action string) bool {
	protected := IsProtectedAIPermission(resource)
	if role == "owner" || (role == "admin" && !protected) {
		return true
	}
	if (role != "member" && role != "admin") || permissions == "" {
		return false
	}
	var permMap map[string]string
	if err := json.Unmarshal([]byte(permissions), &permMap); err != nil {
		return false
	}
	resourcePerms, ok := permMap[resource]
	if protected {
		return (action == "r" && resourcePerms == "r") ||
			((action == "r" || action == "w") && resourcePerms == "rw")
	}
	return ok && action != "" && strings.Contains(resourcePerms, action)
}
