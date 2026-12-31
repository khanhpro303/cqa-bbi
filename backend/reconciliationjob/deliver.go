package reconciliationjob

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"strings"

	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/channels/zalotoken"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/notifications"
	"github.com/vietbui/chat-quality-agent/pkg"
	"github.com/vietbui/chat-quality-agent/plainerr"
	"github.com/vietbui/chat-quality-agent/reconciliation"
)

// Outcome of one send.
const (
	OutcomeSent        = "sent"
	OutcomeUnconfirmed = "unconfirmed"
	OutcomeFailed      = "failed"
)

// ZaloDelivery is one file (and its message) for one Zalo chat.
type ZaloDelivery struct {
	TenantID    string
	Destination reconciliation.ScheduledDestination
	DeliveryID  string // 64 hex chars, the same for every retry of the row
	Filename    string
	PDF         []byte
	Message     string
	// Recheck authorizes the destination again right before the file goes
	// out (OA only; the gateway checks its own account binding).
	Recheck func(context.Context) error
}

// SendResult is what a transport reports.
type SendResult struct {
	Outcome string
	Reason  string
}

// PersonalSender posts a delivery to the personal Zalo gateway. Set by
// package handlers, which owns the gateway client.
type PersonalSender func(ctx context.Context, d ZaloDelivery) SendResult

// sendOA sends the message, then the file, through the channel's OA. Once
// anything may have reached the customer the row is never sent again.
func sendOA(ctx context.Context, cfg *config.Config, d ZaloDelivery) SendResult {
	if cfg == nil {
		return SendResult{Outcome: OutcomeFailed, Reason: "Máy chủ chưa sẵn sàng gửi Zalo OA."}
	}
	data, err := pkg.Decrypt(d.Destination.Channel.CredentialsEncrypted, cfg.EncryptionKey)
	var creds channels.ZaloOACredentials
	if err != nil || json.Unmarshal(data, &creds) != nil || creds.OAId == "" {
		return SendResult{Outcome: OutcomeFailed, Reason: "Không đọc được thông tin đăng nhập Zalo OA của kênh."}
	}
	adapter := zalotoken.NewAdapter(d.Destination.Channel.ID, creds, cfg.EncryptionKey)
	textSent := false
	if d.Message != "" {
		if err := d.Recheck(ctx); err != nil {
			_, reason := reconciliation.ScheduledReason(err)
			return SendResult{Outcome: OutcomeFailed, Reason: reason}
		}
		text := d.Message
		if d.Destination.IsGroup {
			// A message starting with "{" would be read as a rich payload.
			if strings.HasPrefix(text, "{") {
				text = "Đối soát: " + text
			}
			err = adapter.SendGroupMessage(ctx, d.Destination.ThreadID, text)
		} else {
			err = adapter.SendTextMessage(ctx, d.Destination.ThreadID, text)
		}
		if err != nil {
			log.Printf("[reconciliation-send] Zalo OA message failed: %v", err)
			return SendResult{Outcome: OutcomeFailed, Reason: "Zalo OA không nhận lời nhắn: " + plainerr.Reason(err.Error())}
		}
		textSent = true
	}
	_, err = adapter.SendReconciliationPDF(ctx, d.Destination.ThreadID, d.Destination.IsGroup, d.Filename, d.PDF, d.Recheck)
	switch {
	case err == nil:
		return SendResult{Outcome: OutcomeSent}
	case textSent:
		return SendResult{Outcome: OutcomeUnconfirmed, Reason: "Đã gửi lời nhắn nhưng chưa gửi được file. Kiểm tra trên Zalo rồi gửi tay nếu cần."}
	case errors.Is(err, channels.ErrZaloReconciliationNotConfirmed):
		return SendResult{Outcome: OutcomeUnconfirmed, Reason: "Zalo không xác nhận đã nhận file. Kiểm tra trên Zalo trước khi gửi lại."}
	default:
		var se *reconciliation.ScheduledError
		if errors.As(err, &se) {
			return SendResult{Outcome: OutcomeFailed, Reason: se.Text}
		}
		return SendResult{Outcome: OutcomeFailed, Reason: "Zalo OA không nhận file."}
	}
}

// EmailSender sends one email with the PDF attached.
type EmailSender func(ctx context.Context, tenantID, routeID string, to []string, subject, html string, attachment notifications.EmailAttachment) error

func emailResult(err error) SendResult {
	switch {
	case err == nil:
		return SendResult{Outcome: OutcomeSent}
	case errors.Is(err, notifications.ErrEmailRouteUnusable):
		return SendResult{Outcome: OutcomeFailed, Reason: "Email gửi đi chưa cấu hình đủ (Cài đặt › Thông báo)."}
	default:
		log.Printf("[reconciliation-send] email failed: %v", err)
		return SendResult{Outcome: OutcomeFailed, Reason: "Chưa gửi được email: " + plainerr.Reason(err.Error())}
	}
}
