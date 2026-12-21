package salesmissions

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/orderactions"
)

// The sales test console (Agents AI › Thử Sales agent) runs a sales agent on
// a sandbox mission: a mission row with Sandbox set, for a customer code the
// tester role-plays. The negotiation logic is the real one (offers, floor,
// questions, approved prices), but nothing leaves the console: real chats,
// the missions list, reports and the person in charge never see a sandbox
// mission, and the order confirmation is only shown.

// SandboxTTL is how long an unused sandbox mission is kept.
const SandboxTTL = 24 * time.Hour

// CreateSandbox saves a sandbox mission for the tester userID, who is also
// its person in charge, and removes the tenant's stale sandboxes.
func CreateSandbox(ctx context.Context, tenantID, userID string, in Input) (*models.SalesMission, error) {
	if in.AgentKey == "" {
		return nil, fieldErr("agent_key", "chọn Sales agent để thử")
	}
	PruneSandboxes(ctx, tenantID)
	in, err := Normalize(in)
	if err != nil {
		return nil, err
	}
	m := &models.SalesMission{ID: uuid.NewString(), TenantID: tenantID, Status: StatusActive, Sandbox: true,
		CreatedBy: userID, UpdatedBy: userID}
	in.OwnerUserID, in.AlertGroupID = userID, ""
	facts, err := prepareLot(ctx, tenantID, &in, "")
	if err != nil {
		return nil, err
	}
	if err := apply(ctx, tenantID, m, in, facts); err != nil {
		return nil, err
	}
	m.CurrentOffer = m.OpeningPrice
	err = conn(ctx).Transaction(func(tx *gorm.DB) error {
		whole := m.WholeLot
		if err := tx.Create(m).Error; err != nil {
			return err
		}
		if err := keepPartialLot(tx, m, whole); err != nil {
			return err
		}
		return addEvent(tx, m, models.SalesMissionEvent{Kind: EventCreated, Actor: ActorManager, UserID: userID, Price: m.OpeningPrice, Quantity: m.Quantity})
	})
	if err != nil {
		return nil, fmt.Errorf("create sandbox mission: %w", err)
	}
	notifyCreated(*m)
	return m, nil
}

// Sandbox returns a sandbox mission with its events (oldest first) and its
// questions (newest first).
func Sandbox(ctx context.Context, tenantID, id string) (*models.SalesMission, []models.SalesMissionEvent, []models.SalesMissionQuestion, error) {
	var m models.SalesMission
	if err := conn(ctx).Where("id = ? AND tenant_id = ? AND sandbox = ?", id, tenantID, true).First(&m).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil, nil, ErrNotFound
		}
		return nil, nil, nil, err
	}
	Refresh(ctx, &m)
	var events []models.SalesMissionEvent
	if err := conn(ctx).Where("mission_id = ? AND tenant_id = ?", id, tenantID).Order("created_at, id").Limit(500).Find(&events).Error; err != nil {
		return nil, nil, nil, err
	}
	var questions []models.SalesMissionQuestion
	if err := conn(ctx).Where("mission_id = ? AND tenant_id = ?", id, tenantID).Order("asked_at DESC").Limit(50).Find(&questions).Error; err != nil {
		return nil, nil, nil, err
	}
	return &m, events, questions, nil
}

// DeleteSandbox removes a sandbox mission and everything it recorded.
func DeleteSandbox(ctx context.Context, tenantID, id string) error {
	return conn(ctx).Transaction(func(tx *gorm.DB) error {
		res := tx.Where("id = ? AND tenant_id = ? AND sandbox = ?", id, tenantID, true).Delete(&models.SalesMission{})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return ErrNotFound
		}
		if err := tx.Where("mission_id = ? AND tenant_id = ?", id, tenantID).Delete(&models.SalesMissionEvent{}).Error; err != nil {
			return err
		}
		return tx.Where("mission_id = ? AND tenant_id = ?", id, tenantID).Delete(&models.SalesMissionQuestion{}).Error
	})
}

// PruneSandboxes removes the tenant's sandbox missions untouched for
// SandboxTTL.
func PruneSandboxes(ctx context.Context, tenantID string) {
	var ids []string
	if err := conn(ctx).Model(&models.SalesMission{}).Where("tenant_id = ? AND sandbox = ? AND updated_at < ?", tenantID, true, now().Add(-SandboxTTL)).
		Limit(100).Pluck("id", &ids).Error; err != nil {
		log.Printf("[sales-missions] list stale sandboxes: %v", err)
		return
	}
	for _, id := range ids {
		if err := DeleteSandbox(ctx, tenantID, id); err != nil && !errors.Is(err, ErrNotFound) {
			log.Printf("[sales-missions] remove sandbox %s: %v", id, err)
		}
	}
}

// Touch keeps a sandbox in use from being pruned.
func Touch(ctx context.Context, m models.SalesMission) {
	conn(ctx).Model(&models.SalesMission{}).Where("id = ? AND sandbox = ?", m.ID, true).Update("updated_at", now())
}

// SandboxConfirmation records the order confirmation the customer would have
// received when a sandbox deal closes.
func SandboxConfirmation(ctx context.Context, m models.SalesMission, text string) {
	if !m.Sandbox {
		return
	}
	if err := addEvent(conn(ctx), &m, models.SalesMissionEvent{Kind: EventConfirmPreview, Actor: ActorSystem,
		Price: m.AgreedPrice, Quantity: m.AgreedQuantity, Text: text}); err != nil {
		log.Printf("[sales-missions] sandbox %s confirmation preview: %v", m.ID, err)
	}
	notify(ctx, m, "Chốt được, chờ khách XÁC NHẬN đơn", m.Outcome)
}

// SandboxConfirmed plays the customer answering XÁC NHẬN to the sandbox
// confirmation: the mission is won as if the order were written, but nothing
// goes to Cloudify. ok is false when no confirmation is waiting.
func SandboxConfirmed(ctx context.Context, m models.SalesMission) (models.SalesMission, bool) {
	if !m.Sandbox || m.Status != StatusAwaitingConfirm {
		return m, false
	}
	t := now()
	if !transition(ctx, &m, map[string]any{"status": StatusWon, "closed_at": t},
		models.SalesMissionEvent{Kind: EventOrderWritten, Actor: ActorSystem, Text: "Chạy thử: không ghi đơn lên Cloudify",
			Price: m.AgreedPrice, Quantity: m.AgreedQuantity}) {
		return m, false
	}
	m.Status, m.ClosedAt = StatusWon, &t
	notify(ctx, m, "Đã lên đơn trên Cloudify", "")
	return m, true
}

// SandboxAnswer is the person in charge's answer given in the test console.
type SandboxAnswer struct {
	// Ack is what the person in charge would get back in Zalo.
	Ack string `json:"ack"`
	// FollowUp is the bot's next message to the customer ("" when it was not
	// written; FollowUpError says why).
	FollowUp      string `json:"follow_up"`
	FollowUpError string `json:"follow_up_error,omitempty"`
}

// AnswerSandbox answers the sandbox mission's waiting question as the person
// in charge would in Zalo (userID is the tester), then writes the bot's
// follow-up to the customer, without sending anything. ok is false when no
// question is waiting.
func AnswerSandbox(ctx context.Context, tenantID, missionID, userID, text string) (SandboxAnswer, bool, error) {
	var waiting models.SalesMissionQuestion
	err := conn(ctx).Where("tenant_id = ? AND mission_id = ? AND sandbox = ? AND status = ? AND expires_at > ?",
		tenantID, missionID, true, QuestionPending, now()).Order("asked_at DESC").Take(&waiting).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return SandboxAnswer{}, false, nil
	}
	if err != nil {
		return SandboxAnswer{}, false, err
	}
	q, m, ok := answer(ctx, waiting, userID, text)
	if !ok {
		return SandboxAnswer{}, false, errors.New("answer not recorded")
	}
	vars := map[string]string{"ma": q.Code, "nhiem_vu": oneLine(m.Title), "khach": customerText(m.CustomerCode, m.CustomerName),
		"gia_duyet": orderactions.FormatVND(q.ApprovedPrice)}
	reachable := Open(m.Status)
	show := map[string]bool{"neu_gia": q.ApprovedPrice > 0, "neu_nhan_khach": reachable, "neu_cho_khach": !reachable}
	out := SandboxAnswer{Ack: engine.FillMessageTemplate(engine.TaskPromptInstructions(tenantID, engine.PromptSalesMissionAck), vars, show)}
	status := "skipped"
	if reachable {
		status = "failed"
		followUp, err := writeFollowUp(ctx, m, q)
		if err != nil {
			log.Printf("[sales-missions] sandbox %s: follow-up not written: %v", m.ID, err)
			out.FollowUpError = "Bot chưa viết được tin nhắn tiếp cho khách (lỗi AI). Xem Model tác vụ › Bán hàng."
		} else {
			status, out.FollowUp = "sent", followUp
			_ = addEvent(conn(ctx), &m, models.SalesMissionEvent{Kind: EventFollowUp, Actor: ActorBot, AgentKey: q.AgentKey, Text: followUp})
		}
	}
	conn(ctx).Model(&models.SalesMissionQuestion{}).Where("id = ?", q.ID).Update("follow_up", status)
	return out, true, nil
}

// sandboxForTurn is the sandbox mission of a test-console turn, when it is
// still open, for the role-played customer and the console's agent.
func sandboxForTurn(ctx context.Context, tenantID string, codes []string, p *engine.GroupPermissionContext) ([]models.SalesMission, error) {
	var m models.SalesMission
	if err := conn(ctx).Where("id = ? AND tenant_id = ? AND sandbox = ? AND customer_code IN ?", p.SalesSandboxMissionID, tenantID, true, codes).
		First(&m).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, fmt.Errorf("load the sandbox mission: %w", err)
	}
	if m.AgentKey != "" && m.AgentKey != p.AgentKey {
		return nil, nil
	}
	Refresh(ctx, &m)
	if m.Status != StatusActive && m.Status != StatusAwaitingConfirm && m.Status != StatusNeedsManager {
		return nil, nil
	}
	return []models.SalesMission{m}, nil
}
