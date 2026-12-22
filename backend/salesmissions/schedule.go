package salesmissions

import (
	"context"
	"log"
	"time"

	"github.com/vietbui/chat-quality-agent/agentswitch"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/realtime"
)

// The schedule loop starts missions at their start time and sends the
// openings that wait: on a quiet chat, or after a restart cut a send short.
// The missions of a tenant whose AI Agents switch is off wait until it is on.

// scheduleEvery is how often the loop looks.
const scheduleEvery = 30 * time.Second

// RunScheduler runs the loop until ctx ends.
func RunScheduler(ctx context.Context) {
	ticker := time.NewTicker(scheduleEvery)
	defer ticker.Stop()
	for ctx.Err() == nil {
		runCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
		Tick(runCtx)
		cancel()
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// Tick does one round: due missions start (and open, if asked), then due
// openings are sent.
func Tick(ctx context.Context) {
	if db.DB == nil {
		return
	}
	at := now()
	var due []models.SalesMission
	if err := conn(ctx).Where("status = ? AND sandbox = ? AND start_at IS NOT NULL AND start_at <= ?", StatusScheduled, false, at).
		Where("tenant_id IN (?)", agentswitch.Tenants(conn(ctx))).
		Order("start_at").Limit(20).Find(&due).Error; err != nil {
		log.Printf("[sales-missions] schedule: %v", err)
		return
	}
	for i := range due {
		m := due[i]
		if m.Deadline != nil && at.After(*m.Deadline) {
			Refresh(ctx, &m)
			continue
		}
		if !transition(ctx, &m, map[string]any{"status": StatusActive}, models.SalesMissionEvent{Kind: EventStarted, Actor: ActorSystem}) {
			continue
		}
		m.Status = StatusActive
		realtime.Publish(ctx, m.TenantID, realtime.EventSalesMissionsUpdated)
		if m.OpenFirst && m.OpeningStatus == "" {
			StartOpening(ctx, m.TenantID, m.ID)
		}
	}
	var waiting []models.SalesMission
	if err := conn(ctx).Select("id", "tenant_id").
		Where("status = ? AND sandbox = ? AND ((opening_status = ? AND opening_next_at <= ?) OR (opening_status = ? AND open_first = ? AND updated_at < ?))",
			StatusActive, false, OpeningWaiting, at, OpeningSending, true, at.Add(-openingStale)).
		Where("tenant_id IN (?)", agentswitch.Tenants(conn(ctx))).
		Limit(20).Find(&waiting).Error; err != nil {
		log.Printf("[sales-missions] schedule openings: %v", err)
		return
	}
	for _, m := range waiting {
		StartOpening(ctx, m.TenantID, m.ID)
	}
}
