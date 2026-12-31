package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/robfig/cron/v3"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/channels/zalotoken"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
	"github.com/vietbui/chat-quality-agent/recommend/offerdata"
)

// Sentinel errors so HTTP callers can map to the same status codes/payloads the
// old inline SendNow used, and the scheduler can react differently (e.g. log a
// channel_inactive run instead of returning an HTTP error).
var (
	ErrCampaignNotFound        = errors.New("campaign_not_found")
	ErrCampaignChannelNotFound = errors.New("channel_not_found")
	ErrCampaignChannelInactive = errors.New("channel_inactive")
)

// campaignBroadcast bundles everything needed to send a campaign to its groups:
// the loaded campaign (with Segments preloaded), the resolved Zalo OA channel,
// a ready adapter, and the prebuilt message content.
type campaignBroadcast struct {
	campaign *models.Campaign
	channel  *models.Channel
	adapter  *channels.ZaloOAAdapter
	content  string
	// attachmentIDs are Zalo attachment_ids for the campaign's images, uploaded
	// once per broadcast (not per group) so each group send just references them.
	attachmentIDs []string
	// reminderContent is the optional text-only "nhắc lại" message. When non-empty,
	// a segment that already has a successful run sends this instead of the main
	// content (and without images) — see fireSegment.
	reminderContent   string
	tenantID          string
	cfg               *config.Config
	manual            bool
	offerImagesLoaded bool
	// held are the sends the action guard held (CheckAction) and staff were not
	// warned about yet; segmentID is the segment being fired.
	held      []HeldAction
	segmentID string
	// resending: a person chose to send what the guard held (SendHeldCampaign);
	// heldCodes are the customers it held in the segment being fired, delivered
	// those who got their message in it.
	resending bool
	heldCodes []string
	delivered []string
}

var errSendHeld = errors.New("send_held")

// guard asks the action guard about one send of the campaign and returns nil
// when it may go. errSendHeld: it is not sent and not counted as failed, stays
// for the next run or, on a one-time segment, for somebody to send
// (SendHeldCampaign), and staff hear about it (fireSegment).
// errOfferDestinationChanged: the campaign or its channel was deleted, so
// nothing more is sent.
func (b *campaignBroadcast) guard(ctx context.Context, kind string, group models.CRMGroup, codes []string, text string) error {
	var d ActionDecision
	if b.resending {
		// What was held goes: a person decided. The segment's other customers
		// had their turn, or were never asked about.
		if kind != ActionCampaignBroadcast && !slices.ContainsFunc(codes, func(c string) bool { return hasCustomerCode(b.heldCodes, c) }) {
			return errSendHeld
		}
	} else {
		d = CheckAction(ctx, ActionCheck{
			TenantID: b.tenantID, Kind: kind, Label: b.campaign.Name, RefID: b.campaign.ID, ChannelID: b.channel.ID,
			CRMGroupID: group.ID, ZaloGroupID: group.ZaloGroupID, CustomerCodes: codes, At: time.Now(), Text: text,
		})
	}
	// The check can take long. A campaign deleted meanwhile keeps no record of it.
	if campaignDeleted(b.campaign.ID) {
		if d.DecisionID != "" {
			if err := db.DB.Where("id = ? AND tenant_id = ?", d.DecisionID, b.tenantID).Delete(&models.AgentGuardDecision{}).Error; err != nil {
				log.Printf("[campaign] %s: remove AI decision %s: %v", b.campaign.ID, d.DecisionID, err)
			}
		}
		return errOfferDestinationChanged
	}
	if channelDeleted(b.channel.ID) {
		return errOfferDestinationChanged
	}
	if !d.Hold {
		return nil
	}
	log.Printf("[campaign] %s: AI held %s for %v: %s", b.campaign.ID, kind, codes, d.Reason)
	b.held = append(b.held, HeldAction{Check: ActionCheck{
		TenantID: b.tenantID, Kind: kind, Label: b.campaign.Name, RefID: b.campaign.ID, CustomerCodes: codes, At: time.Now(), ZaloGroupID: group.ZaloGroupID,
	}, Decision: d, segmentID: b.segmentID})
	return errSendHeld
}

// hasCustomerCode compares codes as the CRM links them, with or without a name
// ("S084 - Chợ Bảo Hộ").
func hasCustomerCode(codes []string, code string) bool {
	code = offerdata.NormalizeCustomerCode(code)
	return slices.ContainsFunc(codes, func(c string) bool { return offerdata.NormalizeCustomerCode(c) == code })
}

// warnHeld tells staff about the sends the guard held, in one message.
func (b *campaignBroadcast) warnHeld(ctx context.Context) {
	if len(b.held) == 0 {
		return
	}
	held := b.held
	b.held = nil
	if campaignDeleted(b.campaign.ID) {
		return
	}
	NotifyActionsHeld(context.WithoutCancel(ctx), *b.channel, held)
}

// heldWarnings collects what the segments of one campaign hold: the scheduler
// fires each as a job of its own, and staff get one warning for all of them.
var heldWarnings = struct {
	sync.Mutex
	waiting map[string]*campaignBroadcast // by campaign
}{waiting: map[string]*campaignBroadcast{}}

// heldWarningWait is how long the first segment that holds something waits for
// the others of the same tick (a variable for tests). A restart in that time
// loses the warning, not the decisions: the "AI đã chặn" tab has them.
var heldWarningWait = time.Minute

// warnHeldTogether is warnHeld for one of several segments that fire at once.
func (b *campaignBroadcast) warnHeldTogether() {
	if len(b.held) == 0 {
		return
	}
	id, held := b.campaign.ID, b.held
	b.held = nil
	heldWarnings.Lock()
	defer heldWarnings.Unlock()
	if w := heldWarnings.waiting[id]; w != nil {
		w.held = append(w.held, held...)
		return
	}
	heldWarnings.waiting[id] = &campaignBroadcast{campaign: b.campaign, channel: b.channel, tenantID: b.tenantID, held: held}
	time.AfterFunc(heldWarningWait, func() { flushHeldWarning(id) })
}

func flushHeldWarning(campaignID string) {
	heldWarnings.Lock()
	w := heldWarnings.waiting[campaignID]
	delete(heldWarnings.waiting, campaignID)
	heldWarnings.Unlock()
	if w == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	w.warnHeld(ctx)
}

// prepareCampaignBroadcast loads the campaign + segments, runs the channel guard
// (must exist + be an active zalo_oa channel), decrypts credentials, builds the
// Zalo adapter (with the same token-refresh persistence callback the handler
// used), and builds the broadcast content.
func prepareCampaignBroadcast(ctx context.Context, campaignID, tenantID string) (*campaignBroadcast, error) {
	var campaign models.Campaign
	if err := db.DB.Preload("Segments").Where("id = ? AND tenant_id = ?", campaignID, tenantID).First(&campaign).Error; err != nil {
		return nil, ErrCampaignNotFound
	}

	// Guard: the channel must exist and be active, otherwise webhook/automation is off.
	// Debt notices and product offers may also go out through a personal
	// Zalo channel.
	// Every campaign kind may also go out through a personal Zalo channel.
	channelTypes := []string{"zalo_oa", personalZaloChannelType}
	var channel models.Channel
	if err := db.DB.Where("id = ? AND tenant_id = ? AND channel_type IN ?", campaign.ChannelID, tenantID, channelTypes).First(&channel).Error; err != nil {
		return nil, ErrCampaignChannelNotFound
	}
	if !channel.IsActive {
		return nil, ErrCampaignChannelInactive
	}

	cfg, err := config.Load()
	if err != nil {
		return nil, errors.New("campaign_config_unavailable")
	}
	if channel.ChannelType == personalZaloChannelType {
		// The personal Zalo gateway sends; there is no OA adapter.
		return &campaignBroadcast{campaign: &campaign, channel: &channel, tenantID: tenantID, cfg: cfg,
			content: buildBroadcastContent(&campaign), reminderContent: strings.TrimSpace(campaign.MessageReminderText)}, nil
	}
	credBytes, err := pkg.Decrypt(channel.CredentialsEncrypted, cfg.EncryptionKey)
	if err != nil {
		return nil, errors.New("failed_to_decrypt_channel_credentials")
	}
	var zaloCreds channels.ZaloOACredentials
	if err := json.Unmarshal(credBytes, &zaloCreds); err != nil {
		return nil, errors.New("failed_to_parse_channel_credentials")
	}
	adapter := zalotoken.NewAdapter(channel.ID, zaloCreds, cfg.EncryptionKey)
	var attachmentIDs []string
	if !campaign.Personalized() {
		attachmentIDs = uploadCampaignImages(ctx, adapter, tenantID, campaign.Images())
	}

	return &campaignBroadcast{
		campaign:        &campaign,
		channel:         &channel,
		adapter:         adapter,
		content:         buildBroadcastContent(&campaign),
		attachmentIDs:   attachmentIDs,
		reminderContent: strings.TrimSpace(campaign.MessageReminderText),
		tenantID:        tenantID,
		cfg:             cfg,
	}, nil
}

// campaignFilesBase is the on-disk root where campaign images are stored
// (mirrors handlers.campaignFilesBase / the /api/v1/files file server; tests
// point it at a temporary folder).
var campaignFilesBase = "/var/lib/cqa/files"

// uploadCampaignImages reads each stored campaign image and uploads it to Zalo,
// returning the resulting attachment_ids. A single image that can't be read or
// uploaded is logged and skipped so it never blocks the whole broadcast.
func uploadCampaignImages(ctx context.Context, adapter *channels.ZaloOAAdapter, tenantID string, paths []string) []string {
	if len(paths) == 0 {
		return nil
	}
	ids := make([]string, 0, len(paths))
	for _, rel := range paths {
		if !ValidCampaignImage(tenantID, rel) {
			log.Printf("[campaign] skip image %q: not a campaign image of tenant %s", rel, tenantID)
			continue
		}
		fullPath := filepath.Join(campaignFilesBase, rel)
		data, err := os.ReadFile(fullPath)
		if err != nil {
			log.Printf("[campaign] skip image %q: read failed: %v", rel, err)
			continue
		}
		id, err := adapter.UploadGroupImage(ctx, data, filepath.Base(rel))
		if err != nil {
			log.Printf("[campaign] skip image %q: zalo upload failed: %v", rel, err)
			continue
		}
		ids = append(ids, id)
	}
	return ids
}

// fireSegment sends the campaign content to one segment's GMF group and writes a
// CampaignRun row. Mirrors the inner loop of the original SendNow handler. It
// returns the run for failure alerts and whether it completed with only rejected debt codes.
// What the guard held is left in b.held for the caller to warn about.
func (b *campaignBroadcast) fireSegment(ctx context.Context, seg models.CampaignSegment, claimed *models.CampaignRun) (models.CampaignRun, bool) {
	completedWithRejectedCodes := false
	b.segmentID, b.heldCodes, b.delivered = seg.ID, seg.HeldCodes, nil
	run := models.CampaignRun{
		ID:         uuid.New().String(),
		TenantID:   b.tenantID,
		CampaignID: b.campaign.ID,
		SegmentID:  seg.ID,
		StartedAt:  time.Now(),
		Status:     "running",
	}
	if claimed != nil {
		run = *claimed
	}

	var group models.CRMGroup
	gErr := db.DB.Where("id = ? AND tenant_id = ?", seg.GroupID, b.tenantID).First(&group).Error
	switch {
	case gErr != nil && crmGroupIsArchived(b.tenantID, seg.GroupID):
		run.Status, run.FailCount, run.ErrorMessage = "error", 1, "group_archived"
	case gErr != nil:
		run.Status, run.FailCount, run.ErrorMessage = "error", 1, "group_not_found"
	case group.ZaloGroupID == "":
		run.Status, run.FailCount, run.ErrorMessage = "error", 1, "group_has_no_zalo_group"
	case b.campaign.Debt != nil:
		completedWithRejectedCodes = b.fireDebt(ctx, group, seg, &run)
	case b.campaign.Offer != nil:
		b.fireOffer(ctx, group, seg, &run)
	case b.channel.ChannelType == personalZaloChannelType:
		b.fireBroadcastPersonal(ctx, group, seg, &run)
	default:
		content, attachmentIDs := pickContent(b.content, b.attachmentIDs, b.reminderContent,
			segmentHasSuccessfulRun(b.tenantID, seg.ID))
		codes, codesErr := db.ReadGroupCustomerCodes(ctx, b.tenantID, []string{group.ID})
		if codesErr != nil {
			// The guard must see the group's real codes: nothing is sent.
			run.Status, run.FailCount, run.ErrorMessage = "error", 1, "group_customer_code_unavailable"
			break
		}
		// Tag (mention) members in this segment's group. WHO is per-segment
		// (seg.MentionMode/MentionUserIDs); WHERE is per-message (campaign
		// MentionPlacement/MentionGreeting). Applied to whichever text we send
		// (main or reminder) — see applyMentions.
		tags := b.buildMentionTags(ctx, group, seg)
		// Last, so that nothing slow stands between it and the send.
		if err := b.guard(ctx, ActionCampaignBroadcast, group, codes, content); err != nil {
			skipBroadcast(&run, err)
			break
		}
		content = applyMentions(content, tags, b.campaign.MentionPlacement, b.campaign.MentionGreeting)
		if sErr := b.sendToGroup(ctx, group.ZaloGroupID, content, attachmentIDs); sErr != nil {
			run.Status, run.FailCount, run.ErrorMessage = "error", 1, sErr.Error()
		} else {
			run.Status, run.SentCount = "success", 1
		}
	}
	var heldCodes []string
	for _, h := range b.held {
		if h.segmentID == seg.ID {
			run.HeldCount++
			heldCodes = append(heldCodes, h.Check.CustomerCodes...)
		}
	}
	b.recordHeld(seg, run, heldCodes, (run.Status == "error" && !completedWithRejectedCodes) || run.ErrorMessage == errOfferDestinationChanged.Error())
	finished := time.Now()
	run.FinishedAt = &finished
	if claimed == nil {
		if err := createCampaignRow(db.DB, run.CampaignID, &run); err != nil {
			log.Printf("[campaign] save run %s: %v", run.ID, err)
		}
	} else if err := db.DB.Model(&run).Updates(map[string]any{
		"status": run.Status, "sent_count": run.SentCount, "fail_count": run.FailCount,
		"error_message": run.ErrorMessage, "finished_at": finished,
	}).Error; err != nil {
		log.Printf("[campaign] finalize offer run %s: %v", run.ID, err)
	}
	return run, completedWithRejectedCodes
}

// skipBroadcast ends the run of a message the guard did not let go.
func skipBroadcast(run *models.CampaignRun, err error) {
	run.Status = "skipped"
	if !errors.Is(err, errSendHeld) {
		run.ErrorMessage = err.Error()
	}
}

// recordHeld keeps on the segment which of its sends wait for somebody: those
// this run held (codes) and, when it was cut short, those of an earlier run it
// did not get to.
func (b *campaignBroadcast) recordHeld(seg models.CampaignSegment, run models.CampaignRun, codes []string, cutShort bool) {
	count, codes := b.stillHeld(seg, run, codes, cutShort)
	if count == seg.HeldCount && slices.Equal(codes, []string(seg.HeldCodes)) {
		return
	}
	held := map[string]any{"held_count": count, "held_codes": models.JSONStringSlice(codes)}
	result := db.DB.Model(&models.CampaignSegment{}).Where("id = ?", seg.ID).UpdateColumns(held)
	if result.Error == nil && result.RowsAffected == 0 && seg.RunAt != nil {
		// Edited during the send: the segment has a new id.
		result = db.DB.Model(&models.CampaignSegment{}).Where("campaign_id = ? AND group_id = ? AND run_at = ?", seg.CampaignID, seg.GroupID, *seg.RunAt).
			UpdateColumns(held)
	}
	if result.Error != nil {
		log.Printf("[campaign] %s: record held sends of segment %s: %v", b.campaign.ID, seg.ID, result.Error)
	}
}

func (b *campaignBroadcast) stillHeld(seg models.CampaignSegment, run models.CampaignRun, codes []string, cutShort bool) (int, []string) {
	if !cutShort || seg.HeldCount == 0 {
		return run.HeldCount, codes
	}
	if !b.campaign.Personalized() { // one message for the group
		if run.HeldCount > 0 || strings.HasPrefix(run.ErrorMessage, textSentPrefix) {
			return run.HeldCount, codes
		}
		return seg.HeldCount, seg.HeldCodes
	}
	for _, c := range seg.HeldCodes {
		if !hasCustomerCode(b.delivered, c) && !hasCustomerCode(codes, c) {
			codes = append(codes, c)
		}
	}
	return len(codes), codes
}

// textSentPrefix starts the error of a broadcast whose text went out without
// all of its images.
const textSentPrefix = "text sent but "

// createCampaignRow inserts a row that belongs to a campaign. It returns
// gorm.ErrRecordNotFound when the campaign was deleted meanwhile, for example
// during a send; the shared lock makes a delete in progress finish first.
func createCampaignRow(database *gorm.DB, campaignID string, row any) error {
	return db.TransactionRetryingDeadlock(database, func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.Locking{Strength: "SHARE"}).Select("id").
			Where("id = ?", campaignID).Take(&models.Campaign{}).Error; err != nil {
			return err
		}
		return tx.Create(row).Error
	})
}

func campaignDeleted(campaignID string) bool {
	err := db.DB.Select("id").Where("id = ?", campaignID).Take(&models.Campaign{}).Error
	return errors.Is(err, gorm.ErrRecordNotFound)
}

func channelDeleted(channelID string) bool {
	err := db.DB.Select("id").Where("id = ?", channelID).Take(&models.Channel{}).Error
	return errors.Is(err, gorm.ErrRecordNotFound)
}

// sendToGroup sends the campaign's text (if any) then each uploaded image in
// order to one GMF group. A failed text send aborts immediately. Image sends
// continue past a single failure so one bad image never drops the rest; any
// image errors are aggregated into a single descriptive error so the caller
// records the run as failed with an actionable message ("text sent but N image(s)
// failed: ..."). A fully successful send returns nil.
func (b *campaignBroadcast) sendToGroup(ctx context.Context, zaloGroupID, content string, attachmentIDs []string) error {
	if strings.TrimSpace(content) != "" {
		if err := b.adapter.SendGroupMessage(ctx, zaloGroupID, content); err != nil {
			return err
		}
	}
	var imgErrs []string
	for i, attachmentID := range attachmentIDs {
		if err := b.adapter.SendGroupImage(ctx, zaloGroupID, attachmentID); err != nil {
			imgErrs = append(imgErrs, fmt.Sprintf("image %d/%d: %v", i+1, len(attachmentIDs), err))
		}
	}
	if len(imgErrs) > 0 {
		return fmt.Errorf(textSentPrefix+"%d/%d image(s) failed: %s",
			len(imgErrs), len(attachmentIDs), strings.Join(imgErrs, "; "))
	}
	return nil
}

// pickContent chooses the message + images for a single send. The text-only
// reminder is used only when it is non-empty AND the segment already delivered
// successfully at least once; otherwise the main content (with its images) is
// used. Reminders never carry images. Kept pure (no DB) so it is unit-testable.
func pickContent(mainContent string, mainAttachments []string, reminderContent string, hasPriorSuccess bool) (content string, attachmentIDs []string) {
	if reminderContent != "" && hasPriorSuccess {
		return reminderContent, nil
	}
	return mainContent, mainAttachments
}

// segmentHasSuccessfulRun reports whether a segment already has at least one
// successful broadcast (sent_count > 0). Used to decide between the main message
// (first delivery) and the reminder message (every later send).
func segmentHasSuccessfulRun(tenantID, segmentID string) bool {
	var n int64
	db.DB.Model(&models.CampaignRun{}).
		Where("tenant_id = ? AND segment_id = ? AND sent_count > 0", tenantID, segmentID).
		Limit(1).Count(&n)
	return n > 0
}

// SendCampaignNow fires every segment of a campaign immediately. Used by the
// "Gửi ngay" HTTP handler. A sent campaign becomes active (unchanged behavior).
func SendCampaignNow(ctx context.Context, campaignID, tenantID string) (sent, fail int, err error) {
	result, err := sendCampaignNow(ctx, campaignID, tenantID, false)
	return result.Sent, result.Fail, err
}

// CampaignSendResult counts the sends of a manual broadcast. Held are those the
// AI held because of what it was taught.
type CampaignSendResult struct{ Sent, Fail, Held int }

// SendCampaign is SendCampaignNow with what the AI held.
func SendCampaign(ctx context.Context, campaignID, tenantID string) (CampaignSendResult, error) {
	return sendCampaignNow(ctx, campaignID, tenantID, false)
}

// SendHeldCampaign sends the one-time segments' messages to the customers the
// last run held back, and to no other. A person decided: the guard is not
// asked again.
func SendHeldCampaign(ctx context.Context, campaignID, tenantID string) (CampaignSendResult, error) {
	return sendCampaignNow(ctx, campaignID, tenantID, true)
}

// awaitsSomeone reports whether the segment holds customers no run will ask
// about again.
func awaitsSomeone(seg models.CampaignSegment) bool {
	return seg.ScheduleKind == "once" && seg.HeldCount > 0
}

// customersHeld reports whether one-time segments of the campaign hold
// customers. When it cannot tell, the campaign stays open.
func customersHeld(campaignID string) bool {
	var n int64
	err := db.DB.Model(&models.CampaignSegment{}).Where("campaign_id = ? AND schedule_kind = ? AND held_count > 0", campaignID, "once").Count(&n).Error
	return err != nil || n > 0
}

func sendCampaignNow(ctx context.Context, campaignID, tenantID string, onlyHeld bool) (result CampaignSendResult, err error) {
	b, err := prepareCampaignBroadcast(ctx, campaignID, tenantID)
	if err != nil {
		return result, err
	}
	b.manual, b.resending = true, onlyHeld
	// One warning for the whole broadcast, also when it is cut short.
	defer func() { b.warnHeld(ctx) }()

	consumedOnce := false
	hasFutureRun := false
	keptHour := false
	var failedRuns []models.CampaignRun
	for i := range b.campaign.Segments {
		seg := b.campaign.Segments[i]
		if onlyHeld && !awaitsSomeone(seg) {
			if seg.ScheduleKind == "once" {
				hasFutureRun = hasFutureRun || (seg.NextRunAt != nil && seg.NextRunAt.After(time.Now()))
			} else {
				hasFutureRun = hasFutureRun || strings.TrimSpace(seg.Cron) != ""
			}
			continue
		}
		if b.campaign.Personalized() && ctx.Err() != nil {
			return result, ctx.Err()
		}
		if campaignDeleted(campaignID) || channelDeleted(b.channel.ID) {
			break // the remaining groups get nothing
		}
		run, completedWithRejectedCodes := b.fireSegment(ctx, seg, nil)
		result.Sent += run.SentCount
		result.Fail += run.FailCount
		result.Held += run.HeldCount
		if run.Status == "error" {
			failedRuns = append(failedRuns, run)
		}

		if seg.ScheduleKind == "once" {
			incomplete := run.FailCount > 0 && !completedWithRejectedCodes
			if b.campaign.Personalized() && (incomplete || ctx.Err() != nil || run.ErrorMessage == "offer_destination_changed") {
				hasFutureRun = hasFutureRun || (seg.NextRunAt != nil && seg.NextRunAt.After(time.Now()))
				continue
			}
			if run.HeldCount > 0 && seg.NextRunAt != nil && seg.NextRunAt.After(time.Now()) {
				// Its own hour asks again. After it, or without one, the
				// customers wait for SendHeldCampaign.
				hasFutureRun, keptHour = true, true
				continue
			}
			// Sending manually completes the one-time job: mark it consumed so the
			// scheduler won't fire it again at its RunAt (mirrors fireCampaignSegment).
			db.DB.Model(&models.CampaignSegment{}).Where("id = ?", seg.ID).Update("next_run_at", nil)
			consumedOnce = true
		} else if strings.TrimSpace(seg.Cron) != "" {
			hasFutureRun = true
		}
	}
	if b.campaign.Personalized() && ctx.Err() != nil {
		return result, ctx.Err()
	}

	// A campaign whose only schedule was a one-time send is finished once that send
	// is consumed; one that still has recurring segments, or customers the AI
	// held, keeps running.
	status := "active"
	previousStatus := b.campaign.Status
	if consumedOnce && !hasFutureRun && !customersHeld(campaignID) {
		status = "done"
	} else if onlyHeld {
		status = previousStatus // its other segments are as they were
	}
	// Not the segments read before the send: an edit may have replaced them.
	statusUpdate := db.DB.Model(b.campaign).Omit(clause.Associations)
	if b.campaign.Personalized() {
		statusUpdate = statusUpdate.Where("status = ? AND updated_at = ?", previousStatus, b.campaign.UpdatedAt)
		if status == "done" {
			statusUpdate = statusUpdate.Where("NOT EXISTS (?)", db.DB.Model(&models.CampaignRun{}).Select("1").
				Where("tenant_id = ? AND campaign_id = ? AND status = ?", tenantID, campaignID, "running"))
		}
	}
	// A pause made during the send stays, and no campaign turns active on a
	// channel that was deleted meanwhile.
	statusUpdate = statusUpdate.Where("status = ?", previousStatus).
		Where("EXISTS (?)", db.DB.Model(&models.Channel{}).Select("1").Where("id = ? AND tenant_id = ?", b.channel.ID, tenantID))
	statusChanged := false
	if (!b.campaign.Personalized() && !onlyHeld) || previousStatus != status {
		updated := statusUpdate.Updates(map[string]interface{}{"status": status, "updated_at": time.Now()})
		statusChanged = updated.RowsAffected > 0 && previousStatus != status
	}

	// Drop any pending OneTimeJob for the once-segments we just consumed, and
	// register those that ask again at their hour if the campaign had none.
	if consumedOnce || ((b.campaign.Personalized() || keptHour) && statusChanged) {
		if sched := GetDefaultScheduler(); sched != nil {
			sched.ReloadCampaignJobs()
		}
	}

	// One aggregated alert per "Gửi ngay" broadcast (no dedupe needed — this path
	// already fires all segments in a single pass).
	b.notifyFailures(ctx, failedRuns)
	return result, nil
}

// buildBroadcastContent joins the campaign's message text and optional link.
func buildBroadcastContent(c *models.Campaign) string {
	parts := []string{strings.TrimSpace(c.MessageText)}
	if link := strings.TrimSpace(c.MessageLink); link != "" {
		parts = append(parts, link)
	}
	return strings.TrimSpace(strings.Join(parts, "\n"))
}

const (
	// mentionPlaceholder is the literal token a setup person drops into the
	// message body to control where the @mention list expands (inline placement).
	mentionPlaceholder = "{tag}"
	// maxMentionsPerMessage caps how many members a single send tags. It keeps the
	// mention list inside the first 1800-rune chunk (so chunkMessageText can't cut
	// it in half) and matches Zalo's max members-per-page (50) for the "all" mode.
	maxMentionsPerMessage = 50
	// defaultMentionGreeting leads a prefix-placed mention line when the campaign
	// has no custom greeting set.
	defaultMentionGreeting = "Xin chào"
)

// buildMentionTags returns the Zalo mention tokens ("[@<userID>]") for one
// segment, according to its MentionMode:
//   - none     → nil
//   - selected → the segment's stored Zalo user IDs (capped)
//   - all      → every current group member, fetched live (capped). A fetch error
//     is logged and treated as "no tags" so a transient Zalo hiccup never blocks
//     the broadcast.
func (b *campaignBroadcast) buildMentionTags(ctx context.Context, group models.CRMGroup, seg models.CampaignSegment) []string {
	switch seg.MentionMode {
	case "selected":
		return mentionTokens(seg.MentionUserIDs, maxMentionsPerMessage)
	case "all":
		members, err := b.adapter.GetGMFGroupMembers(ctx, group.ZaloGroupID, 0, maxMentionsPerMessage)
		if err != nil {
			log.Printf("[campaign] mention 'all' skipped for group %q: list members failed: %v", group.ZaloGroupID, err)
			return nil
		}
		ids := make([]string, 0, len(members))
		for _, m := range members {
			if uid := strings.TrimSpace(m.UserID); uid != "" {
				ids = append(ids, uid)
			}
		}
		return mentionTokens(ids, maxMentionsPerMessage)
	default:
		return nil
	}
}

// mentionTokens converts up to `cap` Zalo user IDs into "[@id]" tokens, skipping
// blanks. Kept pure for unit testing.
func mentionTokens(userIDs []string, cap int) []string {
	out := make([]string, 0, len(userIDs))
	for _, id := range userIDs {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		out = append(out, fmt.Sprintf("[@%s]", id))
		if cap > 0 && len(out) >= cap {
			break
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// applyMentions weaves the mention tokens into the message content. WHERE they
// land is driven by placement:
//   - "inline": the literal {tag} token in the body is replaced with the tag list.
//   - "prefix" (or "inline" when the body has no {tag}): a "<greeting> <tags>,"
//     line is prepended.
//
// When there are no tags, any stray {tag} token is stripped and the content is
// returned otherwise unchanged. Pure (no I/O) so it is fully unit-testable.
func applyMentions(content string, tags []string, placement, greeting string) string {
	if len(tags) == 0 {
		// No one to tag: remove an unfilled placeholder so it never ships literally.
		return strings.TrimSpace(strings.ReplaceAll(content, mentionPlaceholder, ""))
	}

	tagStr := strings.Join(tags, " ")

	if placement == "inline" && strings.Contains(content, mentionPlaceholder) {
		return strings.ReplaceAll(content, mentionPlaceholder, tagStr)
	}

	// Prefix placement (or inline fallback when the body lacks {tag}).
	greeting = strings.TrimSpace(greeting)
	if greeting == "" {
		greeting = defaultMentionGreeting
	}
	prefix := fmt.Sprintf("%s %s,", greeting, tagStr)
	if strings.TrimSpace(content) == "" {
		return prefix
	}
	return prefix + "\n" + content
}

// nextCampaignRun computes the next fire time for a 5-field cron expression in
// loc. Mirrors handlers.nextCronRun (engine cannot import handlers).
func nextCampaignRun(expr string, loc *time.Location) *time.Time {
	expr = strings.TrimSpace(expr)
	if expr == "" {
		return nil
	}
	parser := cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow)
	sched, err := parser.Parse(expr)
	if err != nil {
		return nil
	}
	next := sched.Next(time.Now().In(loc))
	if next.IsZero() {
		return nil
	}
	return &next
}

// crmGroupIsArchived reports whether the CRM group exists but is archived
// (soft-deleted). Normal lookups do not see archived groups.
func crmGroupIsArchived(tenantID, groupID string) bool {
	if groupID == "" {
		return false
	}
	var n int64
	db.DB.Unscoped().Model(&models.CRMGroup{}).
		Where("id = ? AND tenant_id = ? AND archived_at IS NOT NULL", groupID, tenantID).Count(&n)
	return n > 0
}
