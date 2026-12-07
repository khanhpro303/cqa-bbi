package engine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
)

const (
	zaloWorkTTL       = 6 * time.Hour
	zaloWorkLimit     = 8
	zaloWorkTurnLimit = 32
)

// ZaloHandoverScope fences work to one channel and conversation. Staff routes
// can differ for ordinary and unanswered handoffs within the same OA.
type ZaloHandoverScope struct {
	TenantID, ChannelID, ThreadType, ThreadID, SenderID, TurnID, Route string
}

type ZaloHandoverWork struct {
	Context       ZaloHandoverContext `json:"context"`
	Ref           string              `json:"ref,omitempty"`
	Brief         string              `json:"brief,omitempty"`
	Route         string              `json:"route,omitempty"`
	Matched       bool                `json:"matched,omitempty"`
	NeedsAlert    bool                `json:"needs_alert,omitempty"`
	Confirmed     bool                `json:"confirmed,omitempty"`
	Revision      int                 `json:"revision,omitempty"`
	CustomerReply string              `json:"customer_reply,omitempty"`
	key           string
}

type zaloWorkItem struct {
	Ref, Brief, Route string
	Senders           []string
	At                time.Time
	Revision          int
	Delivered         int
}

type zaloWorkReceipt struct {
	Turn string
	Work ZaloHandoverWork
}

type zaloWorkState struct {
	Revision int64
	Items    []zaloWorkItem
	Receipts []zaloWorkReceipt
}

var runZaloHandoverAssessment = assessZaloHandover

// PrepareZaloHandoverWork matches an ordinary live follow-up or opens a
// reference when a channel has already decided to hand the turn to staff.
// Recorded work and confirmed provider delivery are tracked independently.
func PrepareZaloHandoverWork(ctx context.Context, scope ZaloHandoverScope, text, history, staffAction string, open bool) ZaloHandoverWork {
	base := ZaloHandoverWork{NeedsAlert: open, Route: scope.Route}
	if strings.TrimSpace(text) == "" {
		return base
	}
	budget := zaloHandoverMatchTimeout
	if open {
		budget = zaloHandoverSummaryTimeout
	}
	// Share the model budget with retries after a concurrent work update.
	assessmentCtx, cancelAssessment := context.WithTimeout(ctx, budget)
	defer cancelAssessment()

	key, turn := scope.keys()
	client := db.RedisClient
	if client == nil || key == "" {
		if open {
			base.Context = runZaloHandoverAssessment(assessmentCtx, scope.TenantID, text, history, "").ZaloHandoverContext
		}
		return base
	}
	for attempt := 0; attempt < 3; attempt++ {
		state, err := readZaloWork(ctx, client, key)
		if err != nil {
			log.Printf("[zalo-handover-work] cannot read channel %s: %v", scope.ChannelID, err)
			break
		}
		if work, ok := state.prior(turn); ok {
			work.key = key
			return work
		}
		now := time.Now()
		state.Items = activeZaloWorkItems(state.Items, now)
		if len(state.Items) == 0 && !open {
			return base
		}
		var assessment zaloHandoverAssessment
		if assessmentCtx.Err() == nil {
			assessment = runZaloHandoverAssessment(assessmentCtx, scope.TenantID, text, history, formatConversationWork(state.candidates(), scope.SenderID))
		}
		if action := zaloHandoverPhrase(staffAction, 240); action != "" {
			assessment.StaffAction = action
		}
		base.Context = assessment.ZaloHandoverContext
		work := state.apply(scope, text, turn, now, assessment, base)
		if work.Ref == "" {
			return work
		}
		err = writeZaloWork(ctx, client, key, state)
		if err == nil {
			work.key = key
			return work
		}
		if !errors.Is(err, redis.TxFailedErr) {
			log.Printf("[zalo-handover-work] cannot write channel %s: %v", scope.ChannelID, err)
			break
		}
	}
	if open && base.Context.Topic == "" && assessmentCtx.Err() == nil {
		base.Context = runZaloHandoverAssessment(assessmentCtx, scope.TenantID, text, history, "").ZaloHandoverContext
	}
	return base
}

func (scope ZaloHandoverScope) keys() (key, turn string) {
	if scope.TenantID == "" || scope.ChannelID == "" || scope.ThreadID == "" || scope.SenderID == "" || scope.TurnID == "" ||
		(scope.ThreadType != "group" && (scope.ThreadType != "user" || scope.ThreadID != scope.SenderID)) {
		return "", ""
	}
	key = "zalo_handover_work:" + zaloWorkDigest(scope.TenantID, scope.ChannelID, scope.ThreadType, scope.ThreadID)
	return key, zaloWorkDigest(key, scope.SenderID, scope.TurnID)
}

func zaloWorkDigest(parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(sum[:])
}

func readZaloWork(ctx context.Context, reader redis.Cmdable, key string) (zaloWorkState, error) {
	var state zaloWorkState
	data, err := reader.Get(ctx, key).Bytes()
	if errors.Is(err, redis.Nil) {
		return state, nil
	}
	if err == nil {
		err = json.Unmarshal(data, &state)
	}
	return state, err
}

func writeZaloWork(ctx context.Context, client *redis.Client, key string, next zaloWorkState) error {
	return client.Watch(ctx, func(tx *redis.Tx) error {
		current, err := readZaloWork(ctx, tx, key)
		if err != nil {
			return err
		}
		if current.Revision != next.Revision {
			return redis.TxFailedErr
		}
		next.Revision++
		data, err := json.Marshal(next)
		if err != nil {
			return err
		}
		_, err = tx.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
			pipe.Set(ctx, key, data, zaloWorkTTL)
			return nil
		})
		return err
	}, key)
}

func activeZaloWorkItems(items []zaloWorkItem, now time.Time) []zaloWorkItem {
	active := items[:0]
	for _, item := range items {
		if now.Sub(item.At) < zaloWorkTTL {
			active = append(active, item)
		}
	}
	return active
}

func (state zaloWorkState) prior(turn string) (ZaloHandoverWork, bool) {
	for _, receipt := range state.Receipts {
		if receipt.Turn != turn {
			continue
		}
		work := receipt.Work
		for _, item := range state.Items {
			if item.Ref == work.Ref && (item.Delivered >= work.Revision || item.Revision > work.Revision) {
				work.NeedsAlert = false
				work.Confirmed = item.Delivered >= work.Revision
				if item.Revision > work.Revision {
					work.CustomerReply = ""
				}
			}
		}
		return work, true
	}
	return ZaloHandoverWork{}, false
}

func (state zaloWorkState) candidates() []ConversationWorkItem {
	items := make([]ConversationWorkItem, 0, len(state.Items))
	for _, item := range state.Items {
		items = append(items, ConversationWorkItem{Ref: item.Ref, Brief: item.Brief, Senders: item.Senders})
	}
	return items
}

func (state *zaloWorkState) apply(scope ZaloHandoverScope, text, turn string, now time.Time, assessment zaloHandoverAssessment, work ZaloHandoverWork) ZaloHandoverWork {
	match := ValidateConversationWorkMatch(assessment.ConversationWorkMatch, text, state.candidates(), scope.SenderID)
	for i, item := range state.Items {
		if item.Ref != match.Ref {
			continue
		}
		work.Matched = true
		work.CustomerReply = match.CustomerReply
		if match.Brief != "" && match.Brief != item.Brief {
			item.Brief, item.At = match.Brief, now
			item.Revision++
			if len(item.Senders) < zaloWorkLimit && !slices.Contains(item.Senders, scope.SenderID) {
				item.Senders = append(item.Senders, scope.SenderID)
			}
			state.Items = append(state.Items[:i], state.Items[i+1:]...)
			state.Items = append(state.Items, item)
		}
		return state.record(turn, item, work)
	}
	if !work.NeedsAlert {
		return work
	}
	brief := zaloHandoverPhrase(text, 440)
	if assessment.StaffAction != "" {
		brief = zaloHandoverPhrase(brief+". Việc cần làm: "+assessment.StaffAction, 600)
	}
	item := zaloWorkItem{Ref: turn[:12], Brief: brief, Route: scope.Route, Senders: []string{scope.SenderID}, At: now, Revision: 1}
	state.Items = append(state.Items, item)
	if len(state.Items) > zaloWorkLimit {
		state.Items = state.Items[len(state.Items)-zaloWorkLimit:]
	}
	return state.record(turn, item, work)
}

func (state *zaloWorkState) record(turn string, item zaloWorkItem, work ZaloHandoverWork) ZaloHandoverWork {
	work.Ref, work.Brief, work.Route, work.Revision = item.Ref, item.Brief, item.Route, item.Revision
	work.Confirmed = item.Delivered >= item.Revision
	work.NeedsAlert = !work.Confirmed
	state.Receipts = append(state.Receipts, zaloWorkReceipt{turn, work})
	if len(state.Receipts) > zaloWorkTurnLimit {
		state.Receipts = state.Receipts[len(state.Receipts)-zaloWorkTurnLimit:]
	}
	return work
}

// Apply uses the saved case for the visible reference and the handover state
// for delivery tracking, even when no case was saved.
func (w ZaloHandoverWork) Apply(alert HandoverAlert, saved models.CustomerCase) HandoverAlert {
	if alert.StaffAction == "" {
		alert.StaffAction = w.Context.StaffAction
	}
	alert.WorkRef, alert.WorkSummary, alert.WorkUpdate = "", w.Brief, w.Matched
	if w.Ref != "" {
		alert.trackWorkDelivery = true
		alert.DedupeKey = w.DeliveryID(alert.DedupeKey)
	}
	if saved.ID != "" && saved.WorkRef != "" {
		alert.WorkRef = saved.WorkRef
		alert.WorkUpdate = saved.CreatedAt.Before(saved.UpdatedAt)
		if detail := zaloHandoverPhrase(saved.Detail, 600); detail != "" {
			alert.WorkSummary = detail
		}
	}
	return alert
}

// DeliveryID identifies one revision of a work item, even if two messages
// attempted to notify staff about the same revision.
func (w ZaloHandoverWork) DeliveryID(fallback string) string {
	if w.Ref == "" || w.key == "" {
		return fallback
	}
	return "zalo-work:" + zaloWorkDigest(w.key, w.Ref, fmt.Sprint(w.Revision))
}

// Complete acknowledges only confirmed staff delivery, leaving the latest
// brief in place if a concurrent turn has already added to the work.
func (w ZaloHandoverWork) Complete(ctx context.Context, confirmed bool) {
	client := db.RedisClient
	if !confirmed || w.key == "" || client == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	for attempt := 0; attempt < 3; attempt++ {
		state, err := readZaloWork(ctx, client, w.key)
		if err != nil {
			break
		}
		changed := false
		for i := range state.Items {
			item := &state.Items[i]
			if item.Ref == w.Ref && item.Delivered < w.Revision {
				item.Delivered = w.Revision
				changed = true
			}
		}
		if !changed {
			return
		}
		if err := writeZaloWork(ctx, client, w.key, state); !errors.Is(err, redis.TxFailedErr) {
			if err == nil {
				return
			}
			break
		}
	}
	log.Printf("[zalo-handover-work] could not record staff delivery for work %s", w.Ref)
}

func (w ZaloHandoverWork) Reply(confirmed bool, fallback string) string {
	if w.Matched && w.CustomerReply != "" && (confirmed || !w.NeedsAlert) {
		return w.CustomerReply
	}
	if w.Context.Topic == "" {
		return fallback
	}
	if !confirmed {
		return "Dạ, em chưa xác nhận chuyển được yêu cầu về " + w.Context.Topic + ". Mình nhắn trực tiếp cho nhân viên phụ trách giúp em ạ."
	}
	if w.Matched {
		return "Dạ, em đã gửi thêm thông tin về " + w.Context.Topic + " cho nhân viên đang hỗ trợ mình ạ."
	}
	return w.Context.ConfirmedReply(fallback)
}
