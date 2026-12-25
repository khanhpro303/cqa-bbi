// Package orderactions holds chatbot order drafts (create, edit, cancel a
// Cloudify sales order) and commits them once the customer confirms.
//
// The AI agent never writes to Cloudify. Its MCP tools only store a pending
// draft whose body the backend built from trusted data (the signed permission
// token, the product cache, the live order). The worker commits the draft when
// the same Zalo user answers "1" (or "xác nhận"), before the intent
// classifier runs, and claims it with a conditional UPDATE so a redelivered
// confirmation can never write twice.
package orderactions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/cloudifyorders"
	"github.com/vietbui/chat-quality-agent/crmowners"
	"github.com/vietbui/chat-quality-agent/customerdebt"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
	"golang.org/x/text/unicode/norm"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Draft kinds.
const (
	KindCreate    = "create"
	KindUpdate    = "update"
	KindCancel    = "cancel"
	KindApprove   = "approve"
	KindUnapprove = "unapprove"
)

// IsApprovalKind reports whether a draft changes Cloudify's approval state.
func IsApprovalKind(kind string) bool {
	return kind == KindApprove || kind == KindUnapprove
}

// Cloudify TRANG_THAI_DUYET values returned after an approval action.
const (
	ApprovalStatusPending  = "1"
	ApprovalStatusApproved = "2"
)

// Draft statuses.
const (
	StatusPending        = "pending"
	StatusExecuting      = "executing"
	StatusDone           = "done"
	StatusFailed         = "failed"
	StatusUnknown        = "unknown"
	StatusDeclined       = "declined"
	StatusSuperseded     = "superseded"
	StatusDebtHold       = "debt_hold"
	StatusDebtUnverified = "debt_unverified"
	StatusFamilyChanged  = "family_changed"
	StatusFamilyPending  = "family_pending"
)

// Cloudify TRANG_THAI codes (see cloudifyorders.StatusName and
// api/handlers/erp_orders.go orderStatusName).
const (
	OrderStatusNotStarted      = "0"
	OrderStatusInProgress      = "1"
	OrderStatusCompleted       = "2"
	OrderStatusCancelled       = "3"
	OrderStatusWaitingDelivery = "4"
	OrderStatusDelivering      = "5"
)

// AppChannelID stands where a draft of the app's own chat names its Zalo
// channel. No channel has this ID.
const AppChannelID = "app"

// DraftTTL is how long a draft waits for the customer's confirmation.
const DraftTTL = 10 * time.Minute

// Endpoints of the Cloudify sales-order API.
const (
	createEndpoint    = "saorders/create"
	updateEndpoint    = "saorders/%d/update"
	approveEndpoint   = "saorders/%d/duyet"
	unapproveEndpoint = "saorders/%d/huy_duyet"
)

// Reply is how the customer answered a pending draft.
type Reply int

const (
	ReplyNone Reply = iota
	ReplyConfirm
	ReplyDecline
)

var confirmWords = map[string]bool{
	"1": true, "xac nhan": true, "dong y": true, "ok": true, "oke": true, "okay": true,
	"co": true, "yes": true, "chot": true, "chot don": true, "dat": true, "dung": true, "xn": true,
}

var declineWords = map[string]bool{
	"2": true, "huy": true, "khong": true, "ko": true, "k": true, "thoi": true, "no": true,
	"huy don": true, "khong dat": true, "bo": true,
}

// ParseReply reads a whole message as a confirmation or a refusal. Only short,
// unambiguous answers count: anything longer is a new request and goes to the
// agent as usual, leaving the draft pending.
func ParseReply(text string) Reply {
	normalized := normalize(text)
	switch {
	case confirmWords[normalized]:
		return ReplyConfirm
	case declineWords[normalized]:
		return ReplyDecline
	}
	return ReplyNone
}

func normalize(text string) string {
	var b strings.Builder
	for _, r := range norm.NFD.String(strings.ToLower(text)) {
		switch {
		case r == 'đ':
			b.WriteRune('d')
		case unicode.Is(unicode.Mn, r):
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(r)
		default:
			b.WriteRune(' ')
		}
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

// Save stores a new pending draft and supersedes any older pending draft of
// the same chat so only the latest draft stays actionable. It also clears
// the numbered menu used to select products or customers for that draft.
func Save(ctx context.Context, action *models.OrderAction) error {
	if action.ID == "" {
		action.ID = uuid.NewString()
	}
	action.Status = StatusPending
	if action.ExpiresAt.IsZero() {
		action.ExpiresAt = time.Now().Add(DraftTTL)
	}
	err := db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return savePendingDraft(tx, action)
	})
	if err != nil {
		return fmt.Errorf("save order draft: %w", err)
	}
	if db.RedisClient != nil && action.WorkKey != "" {
		db.RedisClient.Del(ctx, action.WorkKey+engine.PendingOptionsSuffix)
	}
	return nil
}

// savePendingDraft supersedes the chat's earlier drafts and stores the new
// one. A draft being committed right now (executing) keeps its status, for
// its commit may still write it, but carries the mark too: if that commit
// hands it back unwritten, unclaim reads the mark and supersedes it. No
// clock decides which draft is newer.
func savePendingDraft(tx *gorm.DB, action *models.OrderAction) error {
	if action.ID == "" {
		action.ID = uuid.NewString()
	}
	if err := tx.Model(&models.OrderAction{}).
		Where("tenant_id = ? AND work_key = ? AND status IN ?", action.TenantID, action.WorkKey, []string{StatusPending, StatusExecuting}).
		Updates(map[string]any{
			"status":        gorm.Expr("CASE WHEN status = ? THEN ? ELSE status END", StatusPending, StatusSuperseded),
			"superseded_by": action.ID,
		}).Error; err != nil {
		return err
	}
	return tx.Create(action).Error
}

// Pending returns the chat's live draft, if any. A database error is
// returned as such, never as "no draft": a caller that can retry does, and
// one that cannot says the check is unavailable instead of acting as if the
// chat had no draft.
func Pending(ctx context.Context, tenantID, workKey string) (*models.OrderAction, bool, error) {
	if workKey == "" {
		return nil, false, nil
	}
	if db.DB == nil {
		return nil, false, errors.New("order drafts database unavailable")
	}
	var action models.OrderAction
	err := db.DB.WithContext(ctx).
		Where("tenant_id = ? AND work_key = ? AND status = ? AND expires_at > ?", tenantID, workKey, StatusPending, time.Now()).
		Order("created_at DESC").First(&action).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("read the chat's pending order draft: %w", err)
	}
	return &action, true, nil
}

// PendingWith reports whether a live draft waits for the "đồng ý" of a Zalo
// user in their own chat on the channel. The work key of that chat is its
// bot's to build, and personal Zalo has one per kind of customer.
func PendingWith(ctx context.Context, tenantID, channelID, zaloUserID string) (bool, error) {
	var n int64
	err := db.DB.WithContext(ctx).Model(&models.OrderAction{}).
		Where("tenant_id = ? AND channel_id = ? AND zalo_user_id = ? AND zalo_group_id = '' AND status = ? AND expires_at > ?",
			tenantID, channelID, zaloUserID, StatusPending, time.Now()).Count(&n).Error
	return n > 0, err
}

// Decline marks the draft as refused by its owner.
func Decline(ctx context.Context, id, zaloUserID string) bool {
	res := db.DB.WithContext(ctx).Model(&models.OrderAction{}).
		Where("id = ? AND zalo_user_id = ? AND status = ?", id, zaloUserID, StatusPending).
		Update("status", StatusDeclined)
	return res.Error == nil && res.RowsAffected == 1
}

// Writer sends the draft body to Cloudify. *pkg.CloudifyClient implements it.
type Writer interface {
	WriteJSON(ctx context.Context, method, endpoint string, body any) (json.RawMessage, error)
}

// Outcome is what happened when a confirmed draft was committed.
type Outcome struct {
	Status    string
	OrderCode string
	Message   string // Vietnamese text for the customer
}

// ErrNotClaimable means the draft expired, was already handled, or belongs to
// another user.
var ErrNotClaimable = errors.New("order draft is not pending")

// ErrNoLongerAllowed means the chat lost its right to write the draft while
// Commit read Cloudify. Nothing was written and the draft is declined.
var ErrNoLongerAllowed = errors.New("order draft no longer allowed")

// ErrHandedBack means the chat's right to write the draft could not be read
// (a database error) before anything was written: the draft is pending
// again, exactly as it was, and the next confirmation tries it again. A
// draft that a newer draft of the chat replaced in the meantime is
// superseded instead, and Commit returns a plain error.
var ErrHandedBack = errors.New("order draft handed back: the chat's authority could not be read")

// Commit claims the draft (pending → executing, exactly once) and writes it to
// Cloudify. A write Cloudify refused is "failed"; a write whose outcome is
// unknown (timeout, dropped connection) is "unknown" and is never retried
// automatically, because the order may already exist.
//
// allowed is the caller's live authority check for the chat: the same check
// that admitted the confirmation. Commit runs it after its own Cloudify reads
// (debt, order family), before showing anything they returned and
// immediately before the write, so neither rests on authority read before a
// slow round trip.
func Commit(ctx context.Context, id, zaloUserID string, writer Writer, allowed func(context.Context) (bool, error)) (Outcome, error) {
	if allowed == nil {
		return Outcome{}, errors.New("commit needs a live authority check")
	}
	now := time.Now()
	notClaimable := Outcome{Status: "", Message: "Đơn nháp này đã hết hạn hoặc đã được xử lý. Bạn gửi lại yêu cầu giúp mình nhé."}
	// Read the draft before claiming it: once claimed, nothing but a
	// recorded outcome (or handing it back) may leave it "executing".
	var action models.OrderAction
	err := db.DB.WithContext(ctx).
		Where("id = ? AND zalo_user_id = ? AND status = ? AND expires_at > ?", id, zaloUserID, StatusPending, now).
		Take(&action).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return notClaimable, ErrNotClaimable
	}
	if err != nil {
		return Outcome{}, fmt.Errorf("load order draft: %w", err)
	}
	// Claimed exactly once. A pending draft's order code and payload change
	// only while it is claimed, and a hand-back restores them, so the copy
	// read above is the one being claimed.
	claim := db.DB.WithContext(ctx).Model(&models.OrderAction{}).
		Where("id = ? AND zalo_user_id = ? AND status = ? AND expires_at > ?", id, zaloUserID, StatusPending, now).
		Updates(map[string]any{"status": StatusExecuting, "confirmed_at": now})
	if claim.Error != nil {
		return Outcome{}, fmt.Errorf("claim order draft: %w", claim.Error)
	}
	if claim.RowsAffected != 1 {
		return notClaimable, ErrNotClaimable
	}
	action.Status, action.ConfirmedAt = StatusExecuting, &now

	var body map[string]any
	if err := json.Unmarshal([]byte(action.Payload), &body); err != nil {
		finish(ctx, action, StatusFailed, "", "", "invalid stored payload: "+err.Error())
		return Outcome{Status: StatusFailed, Message: failedText(action)}, nil
	}

	// The chat may lose its authority while Cloudify is read: nothing read
	// is shown, and nothing is written, after that. An authority that could
	// not be read hands the draft back as it was loaded, for the next
	// confirmation: nothing was written.
	loaded := action
	stopped := func(err error) (Outcome, error) {
		if err != nil {
			pending, released := unclaim(context.WithoutCancel(ctx), loaded)
			switch {
			case released != nil:
				return Outcome{}, fmt.Errorf("recheck the chat's authority: %w (hand the draft back: %v)", err, released)
			case pending:
				return Outcome{}, fmt.Errorf("%w: %w", ErrHandedBack, err)
			default:
				return Outcome{}, fmt.Errorf("recheck the chat's authority: %w (a newer draft of the chat replaced it)", err)
			}
		}
		finish(context.WithoutCancel(ctx), action, StatusDeclined, "", "", "chat authority changed before the write")
		return Outcome{Status: StatusDeclined, OrderCode: action.OrderCode}, ErrNoLongerAllowed
	}
	if action.Kind == KindApprove {
		status, message := verifyApprovalDebt(ctx, action)
		if status != "" {
			if ok, err := allowed(ctx); err != nil || !ok {
				return stopped(err)
			}
			finish(context.WithoutCancel(ctx), action, status, action.OrderCode, "", status)
			return Outcome{Status: status, OrderCode: action.OrderCode, Message: message}, nil
		}
	}

	delete(body, ZaloOrderNoteRevisionField)
	// Detach from the turn's context: once the request is sent, the result
	// must be recorded even if the worker's own deadline fires.
	writeCtx := context.WithoutCancel(ctx)
	parent, numbered := body[SupplementOrderParentField]
	delete(body, SupplementOrderParentField)
	if action.Kind == KindCreate {
		if err := refreshCreateDebtHold(ctx, &action, body); errors.Is(err, customerdebt.ErrHoldSettingsUnavailable) {
			// Unknown whether the debt rule applies: hand the draft back
			// as loaded, as when the chat's authority could not be read.
			return stopped(err)
		} else if err != nil {
			finish(writeCtx, action, StatusFailed, "", "", err.Error())
			return Outcome{}, fmt.Errorf("refresh order debt hold: %w", err)
		}
	}
	if numbered {
		parentCode, ok := parent.(string)
		if !ok {
			finish(writeCtx, action, StatusFamilyChanged, "", "", "invalid stored order parent")
			return Outcome{Status: StatusFamilyChanged, Message: supplementOrderChangedText}, nil
		}
		release, err := allocateSupplementOrder(ctx, &action, body, parentCode, writer, now)
		if err != nil {
			if ok, checkErr := allowed(ctx); checkErr != nil || !ok {
				return stopped(checkErr)
			}
			status, message := StatusFamilyChanged, supplementOrderChangedText
			if errors.Is(err, cloudifyorders.ErrOrderFamilyPending) {
				status, message = StatusFamilyPending, supplementOrderPendingText
			}
			finish(writeCtx, action, status, "", "", err.Error())
			return Outcome{Status: status, OrderCode: action.OrderCode, Message: message}, nil
		}
		defer release()
	}
	if ok, err := allowed(ctx); err != nil || !ok {
		return stopped(err)
	}
	// The claim is still this Commit's: renew it, so the stale-commit sweep
	// cannot close a draft whose write is about to go out, and never write a
	// draft the sweep already closed.
	renewed := db.DB.WithContext(ctx).Model(&models.OrderAction{}).
		Where("id = ? AND status = ?", action.ID, StatusExecuting).
		Update("updated_at", time.Now())
	if renewed.Error != nil {
		return stopped(fmt.Errorf("renew the order draft claim: %w", renewed.Error))
	}
	if renewed.RowsAffected != 1 {
		// MySQL counts changed rows: a renewal in the claim's own
		// millisecond changes nothing. Only a draft no longer executing
		// (closed by the sweep) stops the write.
		var current models.OrderAction
		if err := db.DB.WithContext(ctx).Select("status").Take(&current, "id = ?", action.ID).Error; err != nil {
			return stopped(fmt.Errorf("read the order draft claim: %w", err))
		}
		if current.Status != StatusExecuting {
			return notClaimable, ErrNotClaimable
		}
	}
	endpoint, body := orderWriteRequest(action, body)
	raw, err := writer.WriteJSON(writeCtx, "POST", endpoint, body)
	if err != nil {
		if errors.Is(err, pkg.ErrCloudifyRejected) {
			finish(writeCtx, action, StatusFailed, "", "", err.Error())
			return Outcome{Status: StatusFailed, Message: failedText(action)}, nil
		}
		finish(writeCtx, action, StatusUnknown, "", "", err.Error())
		return Outcome{Status: StatusUnknown, OrderCode: action.OrderCode, Message: unknownText(action)}, nil
	}

	code := action.OrderCode
	if IsApprovalKind(action.Kind) {
		if !validApprovalResponse(raw, action) {
			errText := "Cloudify returned an unverified approval response"
			finish(writeCtx, action, StatusUnknown, "", string(raw), errText)
			return Outcome{Status: StatusUnknown, OrderCode: code, Message: unknownText(action)}, nil
		}
	} else if action.Kind == KindCreate {
		created, ok := CreatedOrderCode(raw)
		if numbered && (!ok || !strings.EqualFold(created, code)) {
			finish(writeCtx, action, StatusUnknown, "", string(raw), "Cloudify returned an unverified supplemental order code")
			return Outcome{Status: StatusUnknown, OrderCode: code, Message: unknownText(action)}, nil
		}
		if ok {
			code = created
		}
	}
	finish(writeCtx, action, StatusDone, code, string(raw), "")
	closeOrderedCart(writeCtx, action.CartID, code)
	action.OrderCode = code
	if action.Kind == KindCreate {
		notifyOrderDebtHold(writeCtx, action)
	}
	return Outcome{Status: StatusDone, OrderCode: code, Message: doneText(action, code, hidesPrices(writeCtx, action))}, nil
}

func orderWriteRequest(action models.OrderAction, body map[string]any) (string, map[string]any) {
	switch action.Kind {
	case KindApprove:
		return fmt.Sprintf(approveEndpoint, action.OrderID), map[string]any{}
	case KindUnapprove:
		return fmt.Sprintf(unapproveEndpoint, action.OrderID), map[string]any{}
	case KindCreate:
		return createEndpoint, body
	default:
		return fmt.Sprintf(updateEndpoint, action.OrderID), body
	}
}

func validApprovalResponse(raw []byte, action models.OrderAction) bool {
	var response struct {
		Code int `json:"code"`
		Data struct {
			ID             int64  `json:"id"`
			OrderCode      string `json:"MA_HOA_DON"`
			ApprovalStatus string `json:"TRANG_THAI_DUYET"`
		} `json:"data"`
	}
	if json.Unmarshal(raw, &response) != nil || response.Code != 200 ||
		response.Data.ID != action.OrderID || strings.TrimSpace(response.Data.OrderCode) != strings.TrimSpace(action.OrderCode) {
		return false
	}
	want := ApprovalStatusApproved
	if action.Kind == KindUnapprove {
		want = ApprovalStatusPending
	}
	return response.Data.ApprovalStatus == want
}

// unclaim hands a claimed draft back exactly as Commit loaded it
// (unconfirmed, with its own order code and payload), before anything was
// written to Cloudify. It is pending again unless a newer draft of the chat
// was saved meanwhile (savePendingDraft marked it); then it is superseded.
// It reads the mark under the row's lock, which Save's update also takes.
func unclaim(ctx context.Context, loaded models.OrderAction) (bool, error) {
	pending := false
	err := db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var current models.OrderAction
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id", "status", "superseded_by").
			Take(&current, "id = ?", loaded.ID).Error; err != nil {
			return err
		}
		if current.Status != StatusExecuting {
			return nil
		}
		status := StatusPending
		if current.SupersededBy != "" {
			status = StatusSuperseded
		}
		if err := tx.Model(&models.OrderAction{}).Where("id = ? AND status = ?", loaded.ID, StatusExecuting).
			Updates(map[string]any{"status": status, "confirmed_at": nil, "order_code": loaded.OrderCode, "payload": loaded.Payload}).Error; err != nil {
			return err
		}
		pending = status == StatusPending
		return nil
	})
	return pending && err == nil, err
}

// finish records a claimed draft's outcome. A failed update is tried again
// a few times; a draft whose outcome still could not be recorded stays
// "executing" until SweepStaleCommits marks it unknown.
func finish(ctx context.Context, action models.OrderAction, status, code, result, errText string) {
	updates := map[string]any{"status": status, "result": truncate(result, 60000), "error": truncate(errText, 1000)}
	if code != "" {
		updates["order_code"] = code
	}
	if action.Kind == KindCreate && action.DebtHold != nil {
		updates["debt_hold"] = action.DebtHold
		updates["payload"] = action.Payload
	}
	var err error
	for attempt, wait := range finishRetryWaits {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				log.Printf("[order_action] record outcome %s of draft %s: %v (last error %v)", status, action.ID, ctx.Err(), err)
				return
			case <-time.After(wait):
			}
		}
		// Only this Commit's claim is replaced: still executing, or closed by
		// the sweep while the outcome was on its way.
		if err = db.DB.WithContext(ctx).Model(&models.OrderAction{}).
			Where("id = ? AND (status = ? OR (status = ? AND error = ?))", action.ID, StatusExecuting, StatusUnknown, staleCommitError).
			Updates(updates).Error; err == nil {
			return
		}
	}
	log.Printf("[order_action] record outcome %s of draft %s: %v", status, action.ID, err)
}

// finishRetryWaits are the pauses before each attempt to record an outcome.
var finishRetryWaits = []time.Duration{0, 200 * time.Millisecond, time.Second}

// staleCommitAfter is far longer than a write takes once Commit renewed its
// claim (the Cloudify write is bounded by pkg.CloudifyWriteTimeout): a draft
// still "executing" after it was interrupted before recording what happened.
const staleCommitAfter = 15 * time.Minute

// staleCommitError is the error stored on a draft the sweep closed.
const staleCommitError = "commit interrupted: the write's outcome was never recorded"

// SweepStaleCommits marks drafts left "executing" by an interrupted Commit
// (a crash, or a database that refused every attempt to record the outcome)
// as unknown: the write may have reached Cloudify, so the chat is told to
// check there instead of "still processing" until the draft expires. The
// draft's open cart is closed as uncertain in the same step: it is never
// checked out a second time, and the chat may start a new cart.
func SweepStaleCommits(ctx context.Context) (int64, error) {
	cutoff := time.Now().Add(-staleCommitAfter)
	var stale []models.OrderAction
	if err := db.DB.WithContext(ctx).Select("id", "cart_id").
		Where("status = ? AND updated_at < ?", StatusExecuting, cutoff).Limit(100).Find(&stale).Error; err != nil {
		return 0, err
	}
	var swept int64
	for _, draft := range stale {
		err := db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			// The cart row first, then the draft: the order cart code locks in.
			if draft.CartID != "" {
				var cart models.OrderCart
				err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id").Take(&cart, "id = ?", draft.CartID).Error
				if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
					return err
				}
			}
			closed := tx.Model(&models.OrderAction{}).
				Where("id = ? AND status = ? AND updated_at < ?", draft.ID, StatusExecuting, cutoff).
				Updates(map[string]any{"status": StatusUnknown, "error": staleCommitError})
			if closed.Error != nil || closed.RowsAffected != 1 {
				return closed.Error
			}
			swept++
			if draft.CartID == "" {
				return nil
			}
			return tx.Model(&models.OrderCart{}).Where("id = ? AND status = ?", draft.CartID, CartOpen).
				Updates(map[string]any{"status": CartUncertain, "open_key": nil}).Error
		})
		if err != nil {
			return swept, err
		}
	}
	return swept, nil
}

// RunStaleCommitSweeper runs SweepStaleCommits every minute until ctx ends.
func RunStaleCommitSweeper(ctx context.Context) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		if db.DB != nil {
			if n, err := SweepStaleCommits(ctx); err != nil {
				log.Printf("[order_action] sweep stale commits: %v", err)
			} else if n > 0 {
				log.Printf("[order_action] marked %d interrupted order commit(s) unknown", n)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// ConfirmedDraftReply replays an already recorded write outcome. The caller
// must check who is allowed to see the draft and validate the confirmation.
func ConfirmedDraftReply(action models.OrderAction) string {
	switch action.Status {
	case StatusDone:
		return doneText(action, action.OrderCode, hidesPrices(context.Background(), action))
	case StatusDebtHold:
		return ApprovalDebtHoldMessage
	case StatusDebtUnverified:
		return ApprovalDebtUnavailableMessage
	case StatusFamilyChanged:
		return supplementOrderChangedText
	case StatusFamilyPending:
		return supplementOrderPendingText
	case StatusFailed:
		if IsApprovalKind(action.Kind) {
			return fmt.Sprintf("Dạ ERP đã từ chối yêu cầu %s. Trạng thái duyệt của đơn %s chưa thay đổi.", kindLabel(action.Kind), action.OrderCode)
		}
		return "Dạ ERP đã từ chối yêu cầu. Đơn chưa được ghi."
	case StatusUnknown:
		if IsApprovalKind(action.Kind) {
			return fmt.Sprintf("Dạ chưa xác định được ERP đã %s %s hay chưa. Cần đối chiếu trên Cloudify trước khi gửi yêu cầu mới.", kindLabel(action.Kind), action.OrderCode)
		}
		if _, _, numbered := cloudifyorders.SplitOrderCode(action.OrderCode); action.Kind == KindCreate && numbered {
			return unknownText(action)
		}
		return "Dạ chưa xác định được ERP đã ghi đơn hay chưa. Cần đối chiếu trên Cloudify trước khi gửi yêu cầu mới."
	case StatusExecuting:
		return "Đơn đang được xử lý. Anh/chị có thể thử gửi lại câu xác nhận để nhận kết quả."
	default:
		return ""
	}
}

// CreatedOrderCode finds the order code Cloudify assigned in a create
// response. The response shape is not documented, so look in the common
// places: the top level, "data"/"result"/"record", or the first list item.
func CreatedOrderCode(raw []byte) (string, bool) {
	var decoded any
	if json.Unmarshal(raw, &decoded) != nil {
		return "", false
	}
	return findCode(decoded, 0)
}

func findCode(v any, depth int) (string, bool) {
	if depth > 3 {
		return "", false
	}
	switch t := v.(type) {
	case map[string]any:
		for _, key := range []string{"SO_DON_HANG", "MA_HOA_DON", "so_don_hang", "name", "code"} {
			if s, ok := t[key].(string); ok && strings.TrimSpace(s) != "" {
				return strings.TrimSpace(s), true
			}
		}
		for _, key := range []string{"data", "result", "record", "records"} {
			if inner, ok := t[key]; ok {
				if code, ok := findCode(inner, depth+1); ok {
					return code, true
				}
			}
		}
	case []any:
		if len(t) > 0 {
			return findCode(t[0], depth+1)
		}
	}
	return "", false
}

func kindLabel(kind string) string {
	switch kind {
	case KindCreate:
		return "tạo đơn"
	case KindUpdate:
		return "sửa đơn"
	case KindCancel:
		return "huỷ đơn"
	case KindApprove:
		return "duyệt đơn"
	case KindUnapprove:
		return "huỷ duyệt đơn"
	}
	return kind
}

// hidesPrices reports whether the draft's chat is a group whose owner keeps
// prices private: its closing message then leaves the amount out.
func hidesPrices(ctx context.Context, action models.OrderAction) bool {
	return crmowners.ChatHidesPrices(ctx, db.DB, action.TenantID, action.ChannelID, action.ZaloGroupID)
}

func doneText(action models.OrderAction, code string, hidePrices bool) string {
	switch action.Kind {
	case KindCreate:
		if action.CartID != "" {
			return cartClosingText(action, code, hidePrices)
		}
		text := fmt.Sprintf("✅ Đã tạo đơn cho %s.", customerLabel(action))
		if code != "" {
			text = fmt.Sprintf("✅ Đã tạo đơn %s cho %s.", code, customerLabel(action))
		}
		if warning := debtHoldClosing(action, code, hidePrices); warning != "" {
			text += "\n" + warning
		}
		return text
	case KindCancel:
		return fmt.Sprintf("✅ Đã huỷ đơn %s.", code)
	case KindApprove:
		return fmt.Sprintf("✅ Đã duyệt đơn %s.", code)
	case KindUnapprove:
		return fmt.Sprintf("✅ Đã huỷ duyệt đơn %s.", code)
	}
	return fmt.Sprintf("✅ Đã cập nhật đơn %s.", code)
}

// cartClosingText is the last message of a chat order: what was ordered and
// what happens next. The order watcher reports later status changes.
func cartClosingText(action models.OrderAction, code string, hidePrices bool) string {
	lines, pieces, amount := payloadTotals(action.Payload)
	var b strings.Builder
	if code != "" {
		fmt.Fprintf(&b, "✅ Đã lên đơn %s cho %s.\n", code, customerLabel(action))
	} else {
		fmt.Fprintf(&b, "✅ Đã lên đơn cho %s.\n", customerLabel(action))
	}
	switch {
	case lines > 0 && hidePrices:
		fmt.Fprintf(&b, "Đơn gồm %d sản phẩm (%s món).\n", lines, strconv.FormatFloat(pieces, 'f', -1, 64))
	case lines > 0:
		fmt.Fprintf(&b, "Đơn gồm %d sản phẩm (%s món), tạm tính %s.\n", lines, strconv.FormatFloat(pieces, 'f', -1, 64), FormatVND(amount))
	}
	closing := debtHoldClosing(action, code, hidePrices)
	if closing == "" {
		closing = engine.TaskPromptText(action.TenantID, engine.PromptOrderClosing)
	}
	b.WriteString(closing)
	return b.String()
}

func failedText(action models.OrderAction) string {
	if action.CartID != "" {
		return "❌ Chưa lên đơn được: hệ thống ERP từ chối yêu cầu. Giỏ hàng vẫn được giữ nguyên, nhân viên sẽ kiểm tra lại giúp anh/chị."
	}
	return fmt.Sprintf("❌ Chưa %s được: hệ thống ERP từ chối yêu cầu. Nhân viên sẽ kiểm tra lại giúp bạn.", kindLabel(action.Kind))
}

func unknownText(action models.OrderAction) string {
	ref := ""
	if action.OrderCode != "" {
		ref = " (mã " + action.OrderCode + ")"
	}
	return fmt.Sprintf("⚠️ Hệ thống ERP phản hồi chậm nên chưa chắc đã %s%s xong. Bạn đừng gửi lại nhé, nhân viên sẽ kiểm tra và báo lại.", kindLabel(action.Kind), ref)
}

func customerLabel(action models.OrderAction) string {
	if action.CustomerName != "" {
		return action.CustomerCode + " - " + action.CustomerName
	}
	return action.CustomerCode
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// FormatVND renders 1250000 as "1.250.000đ".
func FormatVND(amount float64) string {
	n := int64(amount + 0.5)
	if amount < 0 {
		n = int64(amount - 0.5)
	}
	negative := n < 0
	if negative {
		n = -n
	}
	digits := strconv.FormatInt(n, 10)
	var b strings.Builder
	for i, r := range digits {
		if i > 0 && (len(digits)-i)%3 == 0 {
			b.WriteByte('.')
		}
		b.WriteRune(r)
	}
	if negative {
		return "-" + b.String() + "đ"
	}
	return b.String() + "đ"
}
