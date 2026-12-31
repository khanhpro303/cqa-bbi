// Package opsreport builds the daily operations report for the sales and CS
// heads: one block per Zalo customer chat (summary, open/resolved issues,
// complaints, confirmed orders) and the Messenger pages' volume by lead
// potential, needs and service quality. It reads what other parts already
// store (chat sessions of Insights khách, complaint cases, Cloudify order
// confirmations, bot orders, Messenger insights and QC results); AI is only
// asked to summarize Zalo chats that have no session summary yet and to
// write the two short narrative parts. The report runs as the job type
// JobType and is sent to the job's outputs (Zalo group, Telegram, email).
package opsreport

import "time"

// JobType is the Jobs page type that runs this report.
const JobType = "ops_daily_report"

// Report is one day's report, stored as JSON in ops_reports.data.
type Report struct {
	Date        string    `json:"date"` // local YYYY-MM-DD
	Timezone    string    `json:"timezone"`
	From        time.Time `json:"from"`
	To          time.Time `json:"to"`
	GeneratedAt time.Time `json:"generated_at"`

	Zalo      ZaloSection      `json:"zalo"`
	Messenger MessengerSection `json:"messenger"`
	// Warnings are steps that did not complete (an AI call failed, a page's
	// quality data was too large...). The rest of the report still stands.
	Warnings []string `json:"warnings"`
}

// ZaloSection covers every Zalo chat with activity in the day.
type ZaloSection struct {
	Included bool `json:"included"`
	// CustomersOnly: chats among colleagues are left out. Reports saved before
	// that was so do not say it.
	CustomersOnly bool        `json:"customers_only"`
	Overview      string      `json:"overview"`
	Totals        ZaloTotals  `json:"totals"`
	Chats         []ZaloChat  `json:"chats"`
	Channels      []ChannelID `json:"channels"`
}

// ChannelID names a channel the report read.
type ChannelID struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Type string `json:"type"`
}

type ZaloTotals struct {
	Chats            int `json:"chats"`
	CustomerMessages int `json:"customer_messages"`
	StaffMessages    int `json:"staff_messages"`
	BotMessages      int `json:"bot_messages"`
	OpenIssues       int `json:"open_issues"`
	ResolvedIssues   int `json:"resolved_issues"`
	ComplaintsNew    int `json:"complaints_new"`
	ComplaintsOpen   int `json:"complaints_open"`
	ComplaintsDone   int `json:"complaints_resolved"`
	OrdersConfirmed  int `json:"orders_confirmed"`
	// AISummarized counts chats summarized by the report itself (no session
	// summary existed).
	AISummarized int `json:"ai_summarized"`
}

// ZaloChat is one customer group or 1:1 chat.
type ZaloChat struct {
	ConversationID string `json:"conversation_id"`
	ChannelID      string `json:"channel_id"`
	ChannelName    string `json:"channel_name"`
	Kind           string `json:"kind"` // group | user
	Name           string `json:"name"`
	CustomerCode   string `json:"customer_code,omitempty"`

	CustomerMessages int `json:"customer_messages"`
	StaffMessages    int `json:"staff_messages"`
	BotMessages      int `json:"bot_messages"`

	Summary        string   `json:"summary"`
	SummarySource  string   `json:"summary_source"` // sessions | ai | none
	OpenIssues     []string `json:"open_issues"`
	ResolvedIssues []string `json:"resolved_issues"`
	// Complaints said in chat that are not (yet) complaint cases.
	ChatComplaints []string    `json:"chat_complaints"`
	Cases          []CaseItem  `json:"cases"`
	Orders         []OrderItem `json:"orders"`
	// ChatOrders are orders the chat mentions as confirmed without a Cloudify record.
	ChatOrders []string `json:"chat_orders"`

	externalID string
	outside    int // messages outside any chatbot session
	summarized int // summarized chatbot sessions
	unfinished int // sessions still open or not summarized
}

// CaseItem is a complaint case touched in the day.
type CaseItem struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Type     string `json:"type"`
	Severity string `json:"severity"`
	Status   string `json:"status"`
	Opened   bool   `json:"opened"`   // opened in the day
	Resolved bool   `json:"resolved"` // resolved in the day
}

// OrderItem is an order confirmed in the day.
type OrderItem struct {
	Code        string    `json:"code"`
	Total       float64   `json:"total,omitempty"`
	Source      string    `json:"source"` // cloudify_confirmation | bot_order
	ConfirmedAt time.Time `json:"confirmed_at"`
}

// Lead potential levels of Messenger insights, strongest first.
var LeadLevels = []string{"converted", "high", "medium", "low", "spam", "unknown"}

// LeadLevelNames are the Vietnamese labels used in messages and the chart.
var LeadLevelNames = map[string]string{
	"converted": "Đã chốt", "high": "Tiềm năng cao", "medium": "Trung bình",
	"low": "Thấp", "spam": "Spam", "unknown": "Chưa phân loại",
}

// NeedNames label the need codes of Messenger insights (ai/need.go).
var NeedNames = map[string]string{
	"complaint": "Khiếu nại", "warranty": "Bảo hành/đổi trả", "order": "Đặt hàng/giao hàng",
	"price": "Hỏi giá/khuyến mãi", "stock": "Còn hàng/màu", "advice": "Tư vấn mẫu/size",
	"other": "Khác", "unknown": "Chưa rõ",
}

// MessengerSection covers the Facebook pages.
type MessengerSection struct {
	Included bool         `json:"included"`
	Note     string       `json:"note"`
	Pages    []PageReport `json:"pages"`
}

// PageReport is one Facebook page's day.
type PageReport struct {
	ChannelID        string `json:"channel_id"`
	Name             string `json:"name"`
	Conversations    int    `json:"conversations"`
	CustomerMessages int    `json:"customer_messages"`
	AgentMessages    int    `json:"agent_messages"`
	// By lead level: conversations and customer messages.
	LeadConversations map[string]int `json:"lead_conversations"`
	LeadMessages      map[string]int `json:"lead_messages"`
	Needs             map[string]int `json:"needs"`
	// Unanalyzed counts conversations whose insight is missing or older
	// than their last message.
	Unanalyzed int `json:"unanalyzed"`

	Quality *PageQuality `json:"quality,omitempty"`
	// Samples are a few insight summaries handed to the AI note.
	Samples []string `json:"samples,omitempty"`
}

// PageQuality reuses the Service quality page's numbers for the day.
type PageQuality struct {
	Answered           int            `json:"answered"`
	OnTimePercent      *float64       `json:"on_time_percent"`
	MedianSeconds      *float64       `json:"median_seconds"`
	FirstMedianSeconds *float64       `json:"first_median_seconds"`
	Waiting            int            `json:"waiting"`
	Overdue            int            `json:"overdue"`
	TargetMinutes      int            `json:"target_minutes"`
	QCEvaluated        int            `json:"qc_evaluated"`
	QCAverageScore     *float64       `json:"qc_average_score"`
	QCVerdicts         map[string]int `json:"qc_verdicts"`
	TopViolations      []RuleCount    `json:"top_violations"`
}

type RuleCount struct {
	Rule  string `json:"rule"`
	Count int    `json:"count"`
}
