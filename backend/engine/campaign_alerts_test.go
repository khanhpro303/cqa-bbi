package engine

import (
	"strings"
	"testing"
	"time"
)

// TestFriendlyRunError covers the sentinel→Vietnamese mapping and the image
// partial-failure parse, and raw errors put in words.
func TestFriendlyRunError(t *testing.T) {
	tests := []struct {
		name string
		code string
		want string
	}{
		{"group not found", "group_not_found", "Nhóm không tồn tại"},
		{"group has no zalo group", "group_has_no_zalo_group", "Nhóm chưa liên kết nhóm Zalo"},
		{"channel inactive", "channel_inactive", "Kênh gửi đang tắt"},
		{"image partial failure", "text sent but 2/3 image(s) failed: image 1/3: boom", "Đã gửi tin nhưng 2/3 ảnh chưa gửi được"},
		{"empty", "", "Lỗi không xác định"},
		{"zalo refusal", "zalo api error 213: invalid", "Zalo từ chối gửi tin (mã 213)"},
		{"offer refusal", "offer_zalo_rejected (-213)", "Zalo từ chối gửi tin (mã -213)"},
		{"debt refusal", "debt_zalo_rejected (-213)", "Zalo từ chối gửi tin (mã -213)"},
		{"new code", "debt_something_new", "Lỗi hệ thống (mã debt_something_new)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := friendlyRunError(tt.code); got != tt.want {
				t.Errorf("friendlyRunError(%q) = %q, want %q", tt.code, got, tt.want)
			}
		})
	}
}

// TestBuildCampaignAlertMessage checks the aggregated message includes the
// campaign name, fail count, each group line, the fallback for a blank group
// name, and the timestamp.
func TestBuildCampaignAlertMessage(t *testing.T) {
	at := time.Date(2026, 6, 4, 9, 30, 0, 0, time.UTC)
	fails := []alertFail{
		{GroupName: "Nhóm A", Reason: "Nhóm chưa liên kết nhóm Zalo"},
		{GroupName: "", Reason: "Lỗi không xác định"},
	}
	msg := buildCampaignAlertMessage("Khuyến mãi T6", fails, at)

	for _, want := range []string{
		"Khuyến mãi T6",
		"2 nhóm gửi lỗi",
		"• Nhóm A: Nhóm chưa liên kết nhóm Zalo",
		"• (không rõ nhóm): Lỗi không xác định",
		"09:30 04/06/2026",
	} {
		if !strings.Contains(msg, want) {
			t.Errorf("message missing %q\n---\n%s", want, msg)
		}
	}
}

func TestBuildCampaignAlertMessageBlankCampaignName(t *testing.T) {
	msg := buildCampaignAlertMessage("  ", nil, time.Now())
	if !strings.Contains(msg, "(không tên)") {
		t.Errorf("expected blank campaign name fallback, got: %s", msg)
	}
	if !strings.Contains(msg, "0 nhóm gửi lỗi") {
		t.Errorf("expected zero count for empty fails, got: %s", msg)
	}
}

// TestParseCampaignAlertConfig covers enabled/disabled, missing keys, and
// malformed JSON (all of which must no-op to false/"").
func TestParseCampaignAlertConfig(t *testing.T) {
	tests := []struct {
		name        string
		metadata    string
		wantEnabled bool
		wantGroup   string
	}{
		{"empty", "", false, ""},
		{"malformed", "{not json", false, ""},
		{"enabled with group", `{"campaign_alerts_enabled":true,"campaign_alert_group_id":"g-1"}`, true, "g-1"},
		{"enabled trims group", `{"campaign_alerts_enabled":true,"campaign_alert_group_id":"  g-2 "}`, true, "g-2"},
		{"disabled", `{"campaign_alerts_enabled":false,"campaign_alert_group_id":"g-3"}`, false, "g-3"},
		{"other keys ignored", `{"sync_interval":5}`, false, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotEnabled, gotGroup := parseCampaignAlertConfig(tt.metadata)
			if gotEnabled != tt.wantEnabled || gotGroup != tt.wantGroup {
				t.Errorf("parseCampaignAlertConfig(%q) = (%v,%q), want (%v,%q)",
					tt.metadata, gotEnabled, gotGroup, tt.wantEnabled, tt.wantGroup)
			}
		})
	}
}

// TestParseCampaignAlertOutputs keeps only well-formed telegram/email entries
// and drops malformed/incomplete ones.
func TestParseCampaignAlertOutputs(t *testing.T) {
	t.Run("empty metadata", func(t *testing.T) {
		if got := parseCampaignAlertOutputs(""); got != nil {
			t.Errorf("expected nil, got %v", got)
		}
	})

	t.Run("filters incomplete + unknown types", func(t *testing.T) {
		meta := `{"campaign_alert_outputs":[
			{"type":"telegram","bot_token":"t","chat_id":"-100"},
			{"type":"telegram","bot_token":"","chat_id":"-100"},
			{"type":"email","smtp_host":"smtp.x","from":"a@x.com","to":"b@x.com"},
			{"type":"email","smtp_host":"","from":"a@x.com","to":"b@x.com"},
			{"type":"zalo","channel_id":"c","group_id":"g"}
		]}`
		got := parseCampaignAlertOutputs(meta)
		if len(got) != 2 {
			t.Fatalf("expected 2 valid outputs, got %d: %+v", len(got), got)
		}
		if got[0].Type != "telegram" || got[1].Type != "email" {
			t.Errorf("unexpected kept outputs: %+v", got)
		}
	})

	t.Run("malformed json", func(t *testing.T) {
		if got := parseCampaignAlertOutputs("{not json"); got != nil {
			t.Errorf("expected nil on bad json, got %v", got)
		}
	})
}

func TestParseCampaignAlertOutputsWithTenantRoutes(t *testing.T) {
	metadata := `{"campaign_alert_outputs":[
		{"type":"email","route_id":"email-route"},
		{"type":"telegram","route_id":"telegram-route"},
		{"type":"email","to":"only-a-legacy-recipient@example.com"}
	]}`
	outputs := parseCampaignAlertOutputs(metadata)
	if len(outputs) != 2 || outputs[0].RouteID != "email-route" || outputs[1].RouteID != "telegram-route" {
		t.Fatalf("expected both managed route references, got %+v", outputs)
	}
}

func TestCampaignAlertContentEscapesEmailText(t *testing.T) {
	message := "Cảnh báo\nMã KH <mẫu> & mã khác"
	want := "Cảnh báo<br>Mã KH &lt;mẫu&gt; &amp; mã khác"
	if got := campaignAlertContent("email", message); got != want {
		t.Fatalf("email body = %q, want %q", got, want)
	}
	if got := campaignAlertContent("telegram", message); got != message {
		t.Fatalf("Telegram body = %q, want %q", got, message)
	}
}
