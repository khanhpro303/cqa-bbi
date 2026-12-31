package cloudifyorders

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	followUpPending  = "pending"
	followUpSending  = "sending"
	followUpSent     = "sent"
	followUpDrafted  = "drafted"
	followUpSkipped  = "skipped"
	followUpUnknown  = "unknown"
	followUpBatch    = 40
	followUpRetry    = 5 * time.Minute
	followUpGrace    = 24 * time.Hour
	followUpClaimTTL = 10 * time.Minute
)

var errFollowUpDestination = errors.New("follow-up destination no longer eligible")

// ErrInternalDeliveryDestination marks a channel or group that no longer qualifies.
var ErrInternalDeliveryDestination = errors.New("internal delivery destination no longer eligible")

// FollowUpRunner advances CRM campaigns from Cloudify events and claims due
// messages in MySQL. Customer campaigns retain the same routing as order notices.
type FollowUpRunner struct {
	SendInternalDelivery func(context.Context, models.Channel, string, string, string) (string, error)
	wake                 chan struct{}
	// held are the messages of one campaign the action guard held in this
	// cycle, for one warning on heldChannel.
	held        []engine.HeldAction
	heldChannel models.Channel
	db          *gorm.DB
	newFetcher  func(string) (*cloudifyFetcher, error)
	personal    interface {
		InternbotDraftSender
		PersonalNoticeSender
	}
	checkOrder func(context.Context, models.CampaignFollowUpDelivery, models.CloudifyOrderEvent, time.Time) (int64, string, error)
	send       func(context.Context, models.Channel, models.CampaignFollowUpDelivery, string, time.Time) (string, string, error)
	// deliveryListLines and orderValues read what is on a new delivery list
	// for the internal notice.
	deliveryListLines func(context.Context, string, int64) ([]DeliveryLine, error)
	orderValues       func(context.Context, string, []string) (map[string]float64, error)
}

func NewFollowUpRunner(database *gorm.DB, encryptionKey string, personal InternbotDraftSender) *FollowUpRunner {
	r := &FollowUpRunner{db: database, wake: make(chan struct{}, 1), newFetcher: func(tenantID string) (*cloudifyFetcher, error) {
		return newCloudifyFetcher(database, tenantID, encryptionKey)
	}}
	if sender, ok := personal.(interface {
		InternbotDraftSender
		PersonalNoticeSender
	}); ok {
		r.personal = sender
	}
	r.checkOrder, r.send = r.verifyOrder, r.sendNotice
	r.deliveryListLines, r.orderValues = r.cloudifyDeliveryListLines, r.cloudifyOrderValues
	return r
}

// Wake checks for due jobs after the watcher commits a new delivery list.
func (r *FollowUpRunner) Wake() {
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

func (r *FollowUpRunner) Run(ctx context.Context) {
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for ctx.Err() == nil {
		cycle, stop := context.WithTimeout(ctx, 2*time.Minute)
		if err := r.tick(cycle, time.Now().UTC()); err != nil && ctx.Err() == nil {
			log.Printf("[crm-follow-up] cycle: %v", err)
		}
		stop()
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-r.wake:
		}
	}
}

func (r *FollowUpRunner) tick(ctx context.Context, now time.Time) error {
	var campaigns []models.Campaign
	err := r.db.WithContext(ctx).Preload("Segments").
		Where("status = ? AND follow_up IS NOT NULL", "active").Order("id").Find(&campaigns).Error
	if err != nil {
		return err
	}
	var cycleErr error
	for _, campaign := range campaigns {
		if campaign.FollowUp == nil || campaign.FollowUp.ActiveSince == nil {
			continue
		}
		settings, err := LoadSettings(r.db.WithContext(ctx), campaign.TenantID)
		if err == nil {
			watching := settings.WatchEnabled
			if IsDeliveryKind(campaign.FollowUp.Trigger) || campaign.FollowUp.Trigger == KindDeliveryListCreated {
				watching = settings.Delivery.WatchEnabled
			}
			if watching {
				err = r.enqueue(ctx, campaign, now)
				// Due messages should still progress if discovery has a recoverable error.
				err = errors.Join(err, r.processDue(ctx, campaign, now))
			}
		}
		if err != nil {
			cycleErr = errors.Join(cycleErr, fmt.Errorf("campaign %s: %w", campaign.ID, err))
		}
	}
	return cycleErr
}

func (r *FollowUpRunner) enqueue(ctx context.Context, campaign models.Campaign, now time.Time) error {
	followUp := campaign.FollowUp
	processed := r.db.Model(&models.CampaignFollowUpEvent{}).Select("1").
		Where("campaign_follow_up_events.tenant_id = cloudify_order_events.tenant_id AND campaign_id = ? AND event_id = cloudify_order_events.id AND (retry_at IS NULL OR retry_at > ?)", campaign.ID, now)
	var events []models.CloudifyOrderEvent
	err := r.db.WithContext(ctx).
		Where("tenant_id = ? AND kind = ? AND created_at >= ? AND created_at <= ?", campaign.TenantID, followUp.Trigger, *followUp.ActiveSince, now).
		Where("NOT EXISTS (?)", processed).Order("created_at, id").Limit(followUpBatch).Find(&events).Error
	if err != nil {
		return err
	}
	var failures error
	for _, event := range events {
		if err := r.enqueueEvent(ctx, campaign, event, now); err != nil {
			failures = errors.Join(failures, err)
		}
	}
	if followUp.Trigger == KindDeliveryListCreated && len(events) == followUpBatch && failures == nil {
		r.Wake()
	}
	return failures
}

func (r *FollowUpRunner) enqueueEvent(ctx context.Context, campaign models.Campaign, event models.CloudifyOrderEvent, now time.Time) error {
	var jobs []models.CampaignFollowUpDelivery
	var retryAt *time.Time
	due := followUpDueAt(*campaign.FollowUp, event.CreatedAt)
	if followUpMatches(*campaign.FollowUp, event) && now.Before(due.Add(followUpGrace)) &&
		(event.Kind != KindDeliveryListCreated || deliveryListCreatedDuringCampaign(*campaign.FollowUp, event)) {
		var err error
		jobs, err = r.eventJobs(ctx, campaign, event, due)
		if err != nil {
			retry := now.Add(followUpRetry)
			retryAt = &retry
			log.Printf("[crm-follow-up] campaign %s event %s discovery pending: %v", campaign.ID, event.ID, err)
		}
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// A concurrent activation/edit may have replaced the rules or audience.
		var current models.Campaign
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("tenant_id = ? AND id = ? AND status = ? AND updated_at = ?", campaign.TenantID, campaign.ID, "active", campaign.UpdatedAt).
			Take(&current).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		var marker models.CampaignFollowUpEvent
		key := tx.Where("tenant_id = ? AND campaign_id = ? AND event_id = ?", campaign.TenantID, campaign.ID, event.ID)
		err = key.Take(&marker).Error
		switch {
		case errors.Is(err, gorm.ErrRecordNotFound):
			marker = models.CampaignFollowUpEvent{TenantID: campaign.TenantID, CampaignID: campaign.ID, EventID: event.ID, RetryAt: retryAt}
			err = tx.Create(&marker).Error
		case err == nil && marker.RetryAt != nil && !marker.RetryAt.After(now):
			err = key.Model(&models.CampaignFollowUpEvent{}).Update("retry_at", retryAt).Error
		case err == nil:
			return nil
		}
		if err != nil || len(jobs) == 0 {
			return err
		}
		if event.Kind == KindDeliveryCompleted {
			if err := advanceFollowUpCompletions(tx, jobs, event); err != nil {
				return err
			}
		}
		return tx.Clauses(clause.OnConflict{DoNothing: true}).CreateInBatches(&jobs, 100).Error
	})
}

// A later completed shipment replaces an unsent order's earlier schedule.
// An expired eligibility window can reopen after a new completion; a send
// that started or reached any destination remains reserved.
func advanceFollowUpCompletions(tx *gorm.DB, jobs []models.CampaignFollowUpDelivery, event models.CloudifyOrderEvent) error {
	prior := tx.Model(&models.CloudifyOrderEvent{}).Select("id").Where("tenant_id = ? AND created_at < ?", event.TenantID, event.CreatedAt)
	for _, next := range jobs {
		err := tx.Model(&models.CampaignFollowUpDelivery{}).
			Where("tenant_id = ? AND campaign_id = ? AND order_code = ? AND group_id = ?", next.TenantID, next.CampaignID, next.OrderCode, next.GroupID).
			Where("(status = ? OR (status = ? AND reason = ?)) AND transport_key IS NULL", followUpPending, followUpSkipped, "send_window_expired").
			Where("event_id IN (?)", prior).
			Updates(map[string]any{"event_id": next.EventID, "due_at": next.DueAt, "status": followUpPending, "reason": "", "next_attempt_at": nil}).Error
		if err != nil {
			return err
		}
	}
	return nil
}

func (r *FollowUpRunner) eventJobs(ctx context.Context, campaign models.Campaign, event models.CloudifyOrderEvent, due time.Time) ([]models.CampaignFollowUpDelivery, error) {
	if event.Kind == KindDeliveryListCreated {
		groupID := campaign.FollowUp.InternalGroupID
		if groupID == "" || event.OrderID <= 0 {
			return nil, nil
		}
		return []models.CampaignFollowUpDelivery{{
			ID: uuid.NewString(), TenantID: campaign.TenantID, CampaignID: campaign.ID, EventID: event.ID,
			Trigger: event.Kind, OrderID: event.OrderID, OrderCode: strconv.FormatInt(event.OrderID, 10),
			DeliveryListCode: event.DeliveryListCode, GroupID: uuid.NewSHA1(uuid.NameSpaceOID, []byte(groupID)).String(), ZaloGroupID: groupID,
			ChannelID: campaign.ChannelID, DueAt: due, Status: followUpPending,
		}}, nil
	}
	ma, err := exactOrderCustomerMA(ctx, r.db, event)
	if err != nil {
		return nil, err
	}
	// Delivery adapters can supply a direct code without a relational customer.
	// verifyOrder will compare this code to the authoritative order MA before sending.
	if ma == "" && IsDeliveryKind(event.Kind) {
		if lines := DeliveryEventLines(event); len(lines) > 0 {
			ma = strings.TrimSpace(lines[0].CustomerMA)
		}
		if ma == "" {
			ma = strings.TrimSpace(event.CustomerCode)
		}
	}
	if ma == "" {
		return nil, nil
	}
	codes, referenceErr := r.eventOrderCodes(ctx, *campaign.FollowUp, event)
	if len(codes) == 0 {
		return nil, referenceErr
	}
	query := OrderCustomerGroups(r.db.WithContext(ctx), campaign.TenantID, ma).
		Where("channel_id = ?", campaign.ChannelID)
	if len(campaign.Segments) > 0 {
		groups := make([]string, 0, len(campaign.Segments))
		for _, segment := range campaign.Segments {
			groups = append(groups, segment.GroupID)
		}
		query = query.Where("id IN ?", groups)
	}
	var groups []models.CRMGroup
	if err := query.Select("id", "zalo_group_id").Order("id").Find(&groups).Error; err != nil {
		return nil, err
	}
	var jobs []models.CampaignFollowUpDelivery
	for _, group := range groups {
		for _, code := range codes {
			orderID := event.OrderID
			if IsDeliveryKind(event.Kind) {
				orderID = 0 // the delivery event stores the list ID in OrderID
			}
			jobs = append(jobs, models.CampaignFollowUpDelivery{
				ID: uuid.NewString(), TenantID: campaign.TenantID, CampaignID: campaign.ID, EventID: event.ID,
				Trigger: event.Kind, OrderID: orderID, OrderCode: code, CustomerMA: ma, CustomerERPID: event.CustomerERPID,
				GroupID: group.ID, ChannelID: campaign.ChannelID, ZaloGroupID: group.ZaloGroupID, DueAt: due, Status: followUpPending,
			})
		}
	}
	return jobs, referenceErr
}

func (r *FollowUpRunner) eventOrderCodes(ctx context.Context, cfg models.CampaignFollowUpConfig, event models.CloudifyOrderEvent) ([]string, error) {
	if !IsDeliveryKind(event.Kind) {
		if code := strings.TrimSpace(event.OrderCode); code != "" && event.OrderID > 0 {
			return []string{code}, nil
		}
		return nil, nil
	}
	lines, lookupErr := r.resolveFollowUpDeliveryLines(ctx, cfg, event)
	var codes []string
	for _, line := range lines {
		if line.OrderCode != "" && utf8.RuneCountInString(line.OrderCode) <= 64 {
			codes = append(codes, line.OrderCode)
		}
	}
	slices.Sort(codes)
	return slices.Compact(codes), lookupErr
}

func (r *FollowUpRunner) resolveFollowUpDeliveryLines(ctx context.Context, cfg models.CampaignFollowUpConfig, event models.CloudifyOrderEvent) ([]DeliveryLine, error) {
	lines := followUpDeliveryLines(cfg, event)
	var missing []int64
	for _, line := range lines {
		if line.OrderCode == "" && line.SlipID > 0 {
			missing = append(missing, line.SlipID)
		}
	}
	if len(missing) == 0 {
		return lines, nil
	}
	fetcher, err := r.newFetcher(event.TenantID)
	if err != nil {
		return lines, err
	}
	bySlip := fetcher.client.ExportSlipOrders(ctx, missing)
	for i := range lines {
		line := &lines[i]
		if line.OrderCode == "" && line.SlipID > 0 {
			line.OrderCode = strings.TrimSpace(bySlip[line.SlipID])
			if line.OrderCode == "" {
				err = errors.New("delivery order lookup returned incomplete references")
			}
		}
	}
	return lines, err
}

func (r *FollowUpRunner) processDue(ctx context.Context, campaign models.Campaign, now time.Time) error {
	var jobs []models.CampaignFollowUpDelivery
	err := r.db.WithContext(ctx).Where("tenant_id = ? AND campaign_id = ?", campaign.TenantID, campaign.ID).
		Where("(status = ? AND due_at <= ? AND (next_attempt_at IS NULL OR next_attempt_at <= ?)) OR (status = ? AND claimed_at < ?)",
			followUpPending, now, now, followUpSending, now.Add(-followUpClaimTTL)).
		Order("due_at, id").Limit(followUpBatch).Find(&jobs).Error
	if err != nil {
		return err
	}
	var failures error
	for _, job := range jobs {
		if ctx.Err() != nil {
			break
		}
		if err := r.sendDue(ctx, campaign, job, now); err != nil {
			failures = errors.Join(failures, err)
		}
	}
	r.warnHeld(ctx)
	return failures
}

// guard asks the action guard (engine.CheckAction) about a customer message,
// so what staff taught the AI can stop it. A held message is not sent later:
// staff hear about it (warnHeld) and decide.
func (r *FollowUpRunner) guard(ctx context.Context, campaign models.Campaign, channel models.Channel, job models.CampaignFollowUpDelivery, body string) (held bool) {
	check := engine.ActionCheck{
		TenantID: job.TenantID, Kind: engine.ActionFollowUp, Label: campaign.Name, RefID: campaign.ID, ChannelID: job.ChannelID,
		CRMGroupID: job.GroupID, ZaloGroupID: job.ZaloGroupID, CustomerCodes: []string{job.CustomerMA}, At: time.Now(), Text: body,
	}
	// The end of a cycle must not read as "could not check": that holds.
	decision := engine.CheckAction(context.WithoutCancel(ctx), check)
	if !decision.Hold {
		return false
	}
	r.held, r.heldChannel = append(r.held, engine.HeldAction{Check: check, Decision: decision}), channel
	return true
}

// warnHeld tells staff, in one message, what the guard held of a campaign.
func (r *FollowUpRunner) warnHeld(ctx context.Context) {
	if len(r.held) == 0 {
		return
	}
	held, channel := r.held, r.heldChannel
	r.held = nil
	warnCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	engine.NotifyActionsHeld(warnCtx, channel, held)
}

func (r *FollowUpRunner) sendDue(ctx context.Context, campaign models.Campaign, job models.CampaignFollowUpDelivery, now time.Time) error {
	if job.Status == followUpSending {
		if job.TransportKey == nil {
			return r.retry(ctx, job, "previous_send_not_started", now)
		}
		return r.finish(ctx, job, followUpUnknown, "previous_send_unconfirmed", "", now)
	}
	if !now.Before(job.DueAt.Add(followUpGrace)) {
		return r.finish(ctx, job, followUpSkipped, "send_window_expired", "", now)
	}
	var event models.CloudifyOrderEvent
	if err := r.db.WithContext(ctx).Where("tenant_id = ? AND id = ?", job.TenantID, job.EventID).Take(&event).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return r.finish(ctx, job, followUpSkipped, "source_event_missing", "", now)
		}
		return err
	}
	if campaign.ChannelID != job.ChannelID || !followUpMatches(*campaign.FollowUp, event) ||
		(len(campaign.Segments) > 0 && !slices.ContainsFunc(campaign.Segments, func(seg models.CampaignSegment) bool { return seg.GroupID == job.GroupID })) {
		return r.finish(ctx, job, followUpSkipped, "campaign_scope_changed", "", now)
	}
	if job.Trigger == KindDeliveryListCreated {
		if campaign.FollowUp.InternalGroupID != job.ZaloGroupID || event.OrderID != job.OrderID ||
			!deliveryListCreatedDuringCampaign(*campaign.FollowUp, event) {
			return r.finish(ctx, job, followUpSkipped, "campaign_scope_changed", "", now)
		}
		var summary *deliveryListSummary
		if needsDeliveryListContent(campaign.MessageText) {
			read, err := r.deliveryListSummary(ctx, event)
			switch {
			case errors.Is(err, errDeliveryListEmpty):
				return r.retry(ctx, job, "delivery_list_empty", now)
			case err != nil:
				return r.retry(ctx, job, "cloudify_check_pending", now)
			case read.Unread > 0 && now.Before(job.DueAt.Add(internalDeliveryValueWait)):
				return r.retry(ctx, job, "order_value_pending", now)
			}
			summary = read
		}
		return r.dispatchDue(ctx, campaign, job, renderInternalDelivery(campaign.MessageText, event, summary), event.CreatedAt, now)
	}
	lines, lookupErr := r.resolveFollowUpDeliveryLines(ctx, *campaign.FollowUp, event)
	slips := slices.DeleteFunc(lines, func(line DeliveryLine) bool { return !strings.EqualFold(line.OrderCode, job.OrderCode) })
	if IsDeliveryKind(event.Kind) && len(slips) == 0 {
		if lookupErr != nil {
			return r.retry(ctx, job, "cloudify_check_pending", now)
		}
		return r.finish(ctx, job, followUpSkipped, "campaign_scope_changed", "", now)
	}
	eligible, err := r.checkGroup(ctx, job)
	if err != nil {
		return err
	}
	if !eligible {
		return r.finish(ctx, job, followUpSkipped, "customer_group_changed", "", now)
	}
	orderID, reason, err := r.checkOrder(ctx, job, event, now)
	if err != nil {
		return r.retry(ctx, job, "cloudify_check_pending", now)
	}
	if reason == "delivery_unverified" {
		return r.retry(ctx, job, reason, now)
	}
	if reason != "" {
		return r.finish(ctx, job, followUpSkipped, reason, "", now)
	}
	job.OrderID = orderID
	return r.dispatchDue(ctx, campaign, job, renderFollowUp(campaign.MessageText, event, job.OrderCode, slips), event.CreatedAt, now)
}

func (r *FollowUpRunner) dispatchDue(ctx context.Context, campaign models.Campaign, job models.CampaignFollowUpDelivery, body string, observedAt, now time.Time) error {
	var channel models.Channel
	err := r.db.WithContext(ctx).Where("tenant_id = ? AND id = ? AND is_active = ?", job.TenantID, job.ChannelID, true).Take(&channel).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return r.retry(ctx, job, "channel_unavailable", now)
	}
	if err != nil {
		return err
	}
	if job.Trigger == KindDeliveryListCreated && channel.ChannelType == "personal_zalo_import" && !campaign.FollowUp.InternalGroupConfirmed {
		return r.finish(ctx, job, followUpSkipped, "internal_group_unconfirmed", "", now)
	}
	if body == "" || utf8.RuneCountInString(body) > 1800 {
		return r.finish(ctx, job, followUpSkipped, "invalid_rendered_message", "", now)
	}
	if job.Trigger != KindDeliveryListCreated && r.guard(ctx, campaign, channel, job, body) {
		return r.finish(ctx, job, followUpSkipped, engine.HeldReasonCode, "", now)
	}
	active := r.db.Model(&models.Campaign{}).Select("1").
		Where("id = ? AND tenant_id = ? AND status = ? AND updated_at = ?", job.CampaignID, job.TenantID, "active", campaign.UpdatedAt)
	claimedAt := now.Truncate(time.Second)
	result := followUpJobVersion(r.db.WithContext(ctx), job).
		Where("EXISTS (?) AND (next_attempt_at IS NULL OR next_attempt_at <= ?)", active, now).
		Updates(map[string]any{"status": followUpSending, "claimed_at": claimedAt, "order_id": job.OrderID, "message_text": body})
	if result.Error != nil || result.RowsAffected == 0 {
		return result.Error
	}
	job.Status = followUpSending
	job.ClaimedAt = &claimedAt
	outcome, id, sendErr := r.sendJob(ctx, channel, job, body, observedAt)
	switch {
	case outcome == followUpUnknown:
		return r.finish(ctx, job, outcome, "zalo_outcome_unknown", "", time.Now().UTC())
	case errors.Is(sendErr, errFollowUpAlreadyDelivered):
		return r.finish(ctx, job, followUpSkipped, "duplicate_destination", "", time.Now().UTC())
	case errors.Is(sendErr, errFollowUpTransportBusy):
		return r.retry(ctx, job, "destination_send_pending", time.Now().UTC())
	case errors.Is(sendErr, ErrInternalDeliveryDestination):
		return r.finish(ctx, job, followUpSkipped, "internal_group_changed", "", time.Now().UTC())
	case errors.Is(sendErr, errFollowUpDestination):
		return r.finish(ctx, job, followUpSkipped, "customer_group_changed", "", time.Now().UTC())
	case sendErr != nil:
		return r.retry(ctx, job, "zalo_retry", time.Now().UTC())
	default:
		return r.finish(ctx, job, outcome, "", id, time.Now().UTC())
	}
}

func deliveryListCreatedDuringCampaign(cfg models.CampaignFollowUpConfig, event models.CloudifyOrderEvent) bool {
	if cfg.ActiveSince == nil || event.CreatedAt.Before(*cfg.ActiveSince) {
		return false
	}
	created, ok := ListTime(event.OrderDate)
	// Cloudify exposes create_date with second precision.
	return ok && !created.Before(cfg.ActiveSince.Truncate(time.Second))
}

func (r *FollowUpRunner) sendJob(ctx context.Context, channel models.Channel, job models.CampaignFollowUpDelivery, body string, observedAt time.Time) (string, string, error) {
	if job.Trigger != KindDeliveryListCreated {
		return r.send(ctx, channel, job, body, observedAt)
	}
	if r.SendInternalDelivery == nil {
		return "", "", errors.New("internal delivery sender unavailable")
	}
	id, err := r.reserveFollowUpTransport(ctx, job, job.ZaloGroupID)
	if err != nil {
		return "", "", err
	}
	messageID, err := r.SendInternalDelivery(ctx, channel, job.ZaloGroupID, id, body)
	var uncertain *PersonalNoticeDeliveryUncertain
	switch {
	case errors.Is(err, ErrInternbotDraftDeliveryUnknown), errors.As(err, &uncertain):
		return followUpUnknown, "", err
	case err != nil:
		return "", "", err
	default:
		return followUpSent, messageID, nil
	}
}

func (r *FollowUpRunner) retry(ctx context.Context, job models.CampaignFollowUpDelivery, reason string, now time.Time) error {
	finish, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	return followUpJobVersion(r.db.WithContext(finish), job).
		Updates(map[string]any{"status": followUpPending, "claimed_at": nil, "transport_key": nil, "next_attempt_at": now.Add(followUpRetry), "reason": reason}).Error
}

func (r *FollowUpRunner) finish(ctx context.Context, job models.CampaignFollowUpDelivery, status, reason, messageID string, now time.Time) error {
	finish, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	return r.db.WithContext(finish).Transaction(func(tx *gorm.DB) error {
		values := map[string]any{"status": status, "reason": reason, "next_attempt_at": nil}
		run := models.CampaignRun{ID: job.ID, TenantID: job.TenantID, CampaignID: job.CampaignID, StartedAt: now, FinishedAt: &now, Status: "success"}
		switch status {
		case followUpSent, followUpDrafted:
			values["delivered_at"], values["outbound_message_id"] = now, messageID
			if status == followUpSent {
				run.SentCount = 1
			}
		case followUpUnknown:
			run.Status, run.FailCount, run.ErrorMessage = "error", 1, reason
		case followUpSkipped:
			values["transport_key"] = nil
		}
		update := followUpJobVersion(tx, job).Updates(values)
		if update.Error != nil || update.RowsAffected == 0 {
			return update.Error
		}
		return tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "id"}},
			DoUpdates: clause.AssignmentColumns([]string{"started_at", "finished_at", "sent_count", "fail_count", "status", "error_message"}),
		}).Create(&run).Error
	})
}

func (r *FollowUpRunner) checkGroup(ctx context.Context, job models.CampaignFollowUpDelivery) (bool, error) {
	var group models.CRMGroup
	err := OrderCustomerGroups(r.db.WithContext(ctx), job.TenantID, job.CustomerMA).
		Where("id = ? AND channel_id = ? AND CAST(zalo_group_id AS BINARY) = CAST(? AS BINARY)", job.GroupID, job.ChannelID, job.ZaloGroupID).
		Select("id").Take(&group).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false, nil
	}
	return err == nil, err
}

func (r *FollowUpRunner) sendNotice(ctx context.Context, channel models.Channel, job models.CampaignFollowUpDelivery, body string, observedAt time.Time) (string, string, error) {
	switch channel.ChannelType {
	case "zalo_oa":
		sender := ZaloGroupSender{DB: r.db}
		to := Recipient{GroupID: job.GroupID, ChannelID: job.ChannelID, zaloGroupID: job.ZaloGroupID, customerMA: job.CustomerMA}
		notifier, err := sender.trackedNotifier(ctx, job.TenantID, to)
		if err != nil {
			return "", "", err
		}
		if _, err := r.reserveFollowUpTransport(ctx, job, to.zaloGroupID); err != nil {
			return "", "", err
		}
		id, err := notifier.SendTrackedText(ctx, body)
		if err == nil && id != "" {
			return followUpSent, id, nil
		}
		var rejection *channels.ZaloAPIError
		if errors.As(err, &rejection) {
			return "", "", err
		}
		return followUpUnknown, "", err
	case "personal_zalo_import":
		if r.personal == nil {
			return "", "", errors.New("personal Zalo sender unavailable")
		}
		recipients, err := r.personal.Recipients(ctx, job.TenantID, job.CustomerMA, observedAt)
		if err != nil {
			return "", "", err
		}
		for _, to := range recipients {
			if to.ChannelID != job.ChannelID || (to.CustomerDelivery && to.GroupID != job.ZaloGroupID) {
				continue
			}
			state, text := followUpSent, body
			if !to.CustomerDelivery {
				state = followUpDrafted
				text = fmt.Sprintf("[Internbot] BẢN NHÁP CHĂM SÓC · KH %s · Đơn %s\n%s", job.CustomerMA, job.OrderCode, body)
			}
			id, err := r.reserveFollowUpTransport(ctx, job, to.GroupID)
			if err != nil {
				return "", "", err
			}
			err = r.personal.SendNotice(ctx, job.TenantID, job.CustomerMA, observedAt, to, id, text)
			var deliveryUnknown *PersonalNoticeDeliveryUncertain
			switch {
			case errors.Is(err, ErrInternbotDraftDeliveryUnknown), errors.As(err, &deliveryUnknown):
				return followUpUnknown, "", err
			case errors.Is(err, ErrInternbotDraftTargetChanged):
				return "", "", errFollowUpDestination
			case err != nil:
				return "", "", err
			default:
				return state, "", nil
			}
		}
	}
	return "", "", errFollowUpDestination
}
