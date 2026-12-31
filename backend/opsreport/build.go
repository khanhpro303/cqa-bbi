package opsreport

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/plainerr"
	"gorm.io/gorm"
)

// Options are the report settings kept in the job's rules_config.
type Options struct {
	// Day: "previous" (default) reports yesterday, for a morning run;
	// "current" reports today so far, for an evening run.
	Day string `json:"day"`
	// Sections to include: "zalo", "messenger". Empty means both.
	Sections []string `json:"sections"`
	// ZaloChatsInMessage caps the chats listed one by one in the Zalo
	// message (the full list is on the report page). Default 15.
	ZaloChatsInMessage int `json:"zalo_chats_in_message"`
	// ChartImage sends the Messenger chart as an image to Zalo groups
	// (default on).
	ChartImage *bool `json:"chart_image"`
}

const defaultChatsInMessage = 15

// ParseOptions reads rules_config; bad or empty JSON gives the defaults.
func ParseOptions(raw string) Options {
	var o Options
	_ = json.Unmarshal([]byte(strings.TrimSpace(raw)), &o)
	if o.Day != "current" {
		o.Day = "previous"
	}
	if o.ZaloChatsInMessage <= 0 || o.ZaloChatsInMessage > 100 {
		o.ZaloChatsInMessage = defaultChatsInMessage
	}
	return o
}

func (o Options) wants(section string) bool {
	if len(o.Sections) == 0 {
		return true
	}
	for _, s := range o.Sections {
		if s == section {
			return true
		}
	}
	return false
}

func (o Options) chartImage() bool { return o.ChartImage == nil || *o.ChartImage }

// Window returns the local day the report covers: [from, to) and its date.
// date (YYYY-MM-DD) overrides the option when set.
func Window(now time.Time, loc *time.Location, day, date string) (time.Time, time.Time, string, error) {
	local := now.In(loc)
	start := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, loc)
	if day != "current" {
		start = start.AddDate(0, 0, -1)
	}
	if strings.TrimSpace(date) != "" {
		d, err := time.ParseInLocation("2006-01-02", strings.TrimSpace(date), loc)
		if err != nil {
			return time.Time{}, time.Time{}, "", fmt.Errorf("ngày không hợp lệ")
		}
		if d.After(local) {
			return time.Time{}, time.Time{}, "", fmt.Errorf("không báo cáo ngày trong tương lai")
		}
		start = d
	}
	end := start.AddDate(0, 0, 1)
	if end.After(now) {
		end = now
	}
	return start, end, start.Format("2006-01-02"), nil
}

// Build collects the day's data and asks the AI for the missing summaries and
// the two narrative parts. Data errors fail the report; AI errors become
// warnings so the numbers are still sent.
func Build(ctx context.Context, database *gorm.DB, ask AskFunc, tenantID string, channelIDs []string, opts Options, now time.Time, date string) (*Report, error) {
	tz := engine.TenantTimezone(tenantID)
	loc, err := time.LoadLocation(tz)
	if err != nil {
		loc, tz = time.FixedZone("ICT", 7*3600), "Asia/Ho_Chi_Minh"
	}
	from, to, day, err := Window(now, loc, opts.Day, date)
	if err != nil {
		return nil, err
	}
	r := &Report{Date: day, Timezone: tz, From: from, To: to, GeneratedAt: now, Warnings: []string{},
		Zalo: ZaloSection{Chats: []ZaloChat{}, Channels: []ChannelID{}}, Messenger: MessengerSection{Pages: []PageReport{}}}

	if opts.wants("zalo") {
		section, err := collectZalo(ctx, database, tenantID, channelIDs, from, to)
		if err != nil {
			return nil, fmt.Errorf("dữ liệu Zalo: %w", err)
		}
		r.Zalo = section
		summarized := 0
		if ask != nil && len(r.Zalo.Chats) > 0 {
			var warnings []string
			summarized, warnings = digestChats(ctx, database, tenantID, r.Zalo.Chats, from, to, loc, ask)
			r.Warnings = append(r.Warnings, warnings...)
		}
		sortChats(r.Zalo.Chats)
		r.Zalo.Totals = totalsOf(r.Zalo.Chats, summarized)
		if ask != nil && len(r.Zalo.Chats) > 0 {
			if input, err := zaloOverviewInput(r); err == nil {
				system := engine.BuildTaskPrompt(tenantID, engine.PromptOpsReportZaloOverview, nil)
				if text, err := ask(ctx, tenantID, engine.PromptOpsReportZaloOverview, system, input); err != nil {
					r.Warnings = append(r.Warnings, "AI không viết được phần tổng quan Zalo: "+plainerr.Reason(err.Error()))
				} else {
					r.Zalo.Overview = clip(text, maxNoteRunes)
				}
			}
		}
	}

	if opts.wants("messenger") {
		section, warnings, err := collectMessenger(ctx, database, tenantID, channelIDs, now, from, to)
		if err != nil {
			return nil, fmt.Errorf("dữ liệu Messenger: %w", err)
		}
		r.Messenger = section
		r.Warnings = append(r.Warnings, warnings...)
		if ask != nil {
			if input, err := messengerNoteInput(r); err == nil && input != "" {
				system := engine.BuildTaskPrompt(tenantID, engine.PromptOpsReportMessengerNote, nil)
				if text, err := ask(ctx, tenantID, engine.PromptOpsReportMessengerNote, system, input); err != nil {
					r.Warnings = append(r.Warnings, "AI không viết được nhận xét Messenger: "+plainerr.Reason(err.Error()))
				} else {
					r.Messenger.Note = clip(text, maxNoteRunes)
				}
			}
		}
	}
	return r, nil
}
