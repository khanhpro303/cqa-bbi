package engine

import (
	"context"
	"log"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"golang.org/x/sync/errgroup"
)

const (
	internalWorkRefinementBatch    = 25
	internalWorkRefinementCooldown = 15 * time.Minute
	internalWorkRefinementRecent   = 72 * time.Hour
)

var (
	internalWorkRefinementWake = make(chan struct{}, 1)
	internalWorkCooldownMu     sync.Mutex
	internalWorkCooldowns      = map[string]time.Time{}
)

// TriggerInternalWorkRefinement wakes the background naming worker immediately
// after saving a work item or complaint that still needs AI title/detail cleanup.
func TriggerInternalWorkRefinement() {
	select {
	case internalWorkRefinementWake <- struct{}{}:
	default:
	}
}

// RunInternalWorkRefinement upgrades fallback/raw internal-work titles and
// legacy duplicated details, and raw complaint titles, in the background
// (PromptInternalWorkTitle and PromptComplaintTitle on the AITaskNaming
// model).
func RunInternalWorkRefinement(ctx context.Context) {
	select {
	case <-ctx.Done():
		return
	case <-time.After(3 * time.Second):
	}
	ticker := time.NewTicker(1 * time.Minute)
	defer ticker.Stop()
	for ctx.Err() == nil {
		RefinePendingInternalWork(ctx)
		RefinePendingComplaintTitles(ctx)
		select {
		case <-ctx.Done():
			return
		case <-internalWorkRefinementWake:
		case <-ticker.C:
		}
	}
}

// RefinePendingInternalWork processes one bounded batch of internal work items
// whose title or detail still holds raw fallback chat text.
func RefinePendingInternalWork(ctx context.Context) int {
	if db.DB == nil || ctx.Err() != nil {
		return 0
	}
	var candidates []models.CustomerCase
	cutoff := time.Now().Add(-internalWorkRefinementRecent)
	err := db.DB.WithContext(ctx).
		Where("case_kind = ? AND (status IN ? OR created_at >= ?)",
			casework.Kind, []string{"open", "in_progress"}, cutoff).
		Order("updated_at DESC, id DESC").
		Limit(60).
		Find(&candidates).Error
	if err != nil {
		if ctx.Err() == nil {
			log.Printf("[internal-work] refinement scan failed: %v", err)
		}
		return 0
	}
	now := time.Now()
	var queue []models.CustomerCase
	for _, candidate := range candidates {
		if len(queue) >= internalWorkRefinementBatch {
			break
		}
		if !internalWorkNeedsRefinement(candidate) || internalWorkOnCooldown(candidate.ID, now) {
			continue
		}
		queue = append(queue, candidate)
	}
	if len(queue) == 0 {
		return 0
	}

	var mu sync.Mutex
	updatedCount := 0
	group, groupCtx := errgroup.WithContext(ctx)
	group.SetLimit(3)
	for _, item := range queue {
		group.Go(func() error {
			itemCtx, cancel := context.WithTimeout(groupCtx, 15*time.Second)
			defer cancel()
			updated, refineErr := refineInternalWorkRecord(itemCtx, item)
			if refineErr != nil && ctx.Err() == nil {
				log.Printf("[internal-work] refine %s failed: %v", item.ID, refineErr)
			}
			if updated {
				mu.Lock()
				updatedCount++
				mu.Unlock()
			}
			return nil
		})
	}
	_ = group.Wait()
	return updatedCount
}

type internalWorkRefinementPlan struct {
	relatedLine     string // see withRelatedWork; kept when the detail is rewritten
	rawText         string
	extractedAction string
	turn            InternalWorkTurn
	needsTitle      bool
	needsDetail     bool
}

func extractInternalWorkRefinementTurn(item models.CustomerCase) internalWorkRefinementPlan {
	title := strings.TrimSpace(item.Title)
	relatedLine, detail := splitRelatedWork(strings.TrimSpace(item.Detail))
	evidence := strings.TrimSpace(item.Evidence)

	plan := internalWorkRefinementPlan{relatedLine: relatedLine}
	if evidence == "" && detail != "" {
		if firstLine, rest, ok := strings.Cut(detail, "\n"); ok {
			firstTrim := strings.TrimSpace(firstLine)
			restTrim := strings.TrimSpace(rest)
			if firstTrim != "" && restTrim != "" &&
				normalizeComparableWorkText(firstTrim) == normalizeComparableWorkText(title) &&
				!looksLikeRawInternalWorkText(restTrim, firstTrim) {
				plan.rawText = firstTrim
				plan.extractedAction = restTrim
			}
		}
	}

	if plan.extractedAction != "" {
		plan.needsTitle = looksLikeRawInternalWorkText(title, plan.rawText)
		plan.needsDetail = true // strip duplicated raw line into evidence
		plan.turn = InternalWorkTurn{
			TenantID:    item.TenantID,
			Text:        plan.rawText,
			StaffAction: plan.extractedAction,
		}
		return plan
	}

	var staffAction string
	switch {
	case evidence != "":
		plan.rawText = evidence
		if detail != "" && normalizeComparableWorkText(detail) != normalizeComparableWorkText(evidence) &&
			!looksLikeRawInternalWorkText(detail, evidence) {
			staffAction = detail
		} else {
			plan.needsDetail = detail == "" ||
				normalizeComparableWorkText(detail) == normalizeComparableWorkText(evidence) ||
				looksLikeRawInternalWorkText(detail, evidence)
		}
	case detail != "":
		normDetail := normalizeComparableWorkText(detail)
		normTitle := normalizeComparableWorkText(title)
		isDistinctCleanDetail := normDetail != normTitle &&
			!strings.HasPrefix(normDetail, normTitle) &&
			!strings.HasPrefix(normTitle, normDetail) &&
			!looksLikeRawInternalWorkText(detail, title)
		if isDistinctCleanDetail {
			plan.rawText = title
			staffAction = detail
		} else {
			plan.rawText = detail
			plan.needsDetail = looksLikeRawInternalWorkText(detail, title) || looksLikeRawInternalWorkText(title, detail)
		}
	default:
		plan.rawText = title
		plan.needsDetail = looksLikeRawInternalWorkText(title, "")
	}

	plan.needsTitle = looksLikeRawInternalWorkText(title, plan.rawText)
	plan.turn = InternalWorkTurn{
		TenantID:    item.TenantID,
		Text:        plan.rawText,
		StaffAction: staffAction,
	}
	return plan
}

func internalWorkNeedsRefinement(item models.CustomerCase) bool {
	if item.CaseKind != casework.Kind || strings.TrimSpace(item.Title) == "" {
		return false
	}
	plan := extractInternalWorkRefinementTurn(item)
	return plan.needsTitle || plan.needsDetail
}

func refineInternalWorkRecord(ctx context.Context, item models.CustomerCase) (bool, error) {
	plan := extractInternalWorkRefinementTurn(item)
	if !plan.needsTitle && !plan.needsDetail {
		return false, nil
	}
	if plan.needsTitle && internalWorkHasManualTitleEdit(ctx, item.TenantID, item.ID) {
		plan.needsTitle = false
	}
	if !plan.needsTitle && !plan.needsDetail {
		return false, nil
	}

	_, detail := splitRelatedWork(strings.TrimSpace(item.Detail))
	needDetailFromAI := plan.needsDetail && plan.extractedAction == ""
	var summary internalWorkCopySummary
	if ctx.Err() == nil && (plan.needsTitle || needDetailFromAI) {
		if needDetailFromAI {
			summary = summarizeInternalWorkCopy(ctx, plan.turn, true)
		} else {
			summary.Title = strings.TrimSpace(nameInternalWorkTitle(ctx, plan.turn))
		}
	}

	updates := map[string]any{}
	if plan.needsTitle && summary.Title != "" &&
		!looksLikeRawInternalWorkText(summary.Title, plan.rawText) &&
		summary.Title != item.Title {
		updates["title"] = clipInternalWorkRunes(summary.Title, 250)
	}

	switch {
	case plan.extractedAction != "":
		updates["detail"] = clipInternalWorkRunes(plan.relatedLine+"\n"+plan.extractedAction, 4000)
		if strings.TrimSpace(item.Evidence) == "" {
			updates["evidence"] = clipInternalWorkRunes(plan.rawText, 1000)
		}
	case needDetailFromAI && summary.Detail != "" &&
		normalizeComparableWorkText(summary.Detail) != normalizeComparableWorkText(plan.rawText) &&
		!looksLikeRawInternalWorkText(summary.Detail, plan.rawText):
		updates["detail"] = clipInternalWorkRunes(plan.relatedLine+"\n"+summary.Detail, 4000)
		if strings.TrimSpace(item.Evidence) == "" {
			updates["evidence"] = clipInternalWorkRunes(plan.rawText, 1000)
		}
	case updates["title"] != nil && strings.TrimSpace(item.Evidence) == "" &&
		plan.rawText != "" && normalizeComparableWorkText(detail) != normalizeComparableWorkText(plan.rawText):
		updates["evidence"] = clipInternalWorkRunes(plan.rawText, 1000)
	}

	if len(updates) == 0 {
		setInternalWorkCooldown(item.ID, time.Now().Add(internalWorkRefinementCooldown))
		return false, nil
	}
	if db.DB == nil {
		return false, nil
	}
	res := db.DB.WithContext(ctx).Model(&models.CustomerCase{}).
		Where("tenant_id = ? AND id = ? AND case_kind = ? AND title = ?",
			item.TenantID, item.ID, casework.Kind, item.Title).
		Updates(updates)
	if res.Error != nil {
		setInternalWorkCooldown(item.ID, time.Now().Add(internalWorkRefinementCooldown))
		return false, res.Error
	}
	return res.RowsAffected > 0, nil
}

func internalWorkHasManualTitleEdit(ctx context.Context, tenantID, caseID string) bool {
	if db.DB == nil {
		return false
	}
	var count int64
	err := db.DB.WithContext(ctx).Model(&models.CustomerCaseEvent{}).
		Where("tenant_id = ? AND case_id = ? AND kind = ? AND text LIKE ?",
			tenantID, caseID, "edit", "Tiêu đề:%").
		Limit(1).Count(&count).Error
	return err == nil && count > 0
}

func internalWorkOnCooldown(caseID string, now time.Time) bool {
	internalWorkCooldownMu.Lock()
	defer internalWorkCooldownMu.Unlock()
	until, ok := internalWorkCooldowns[caseID]
	if !ok {
		return false
	}
	if now.After(until) {
		delete(internalWorkCooldowns, caseID)
		return false
	}
	return true
}

func setInternalWorkCooldown(caseID string, until time.Time) {
	internalWorkCooldownMu.Lock()
	defer internalWorkCooldownMu.Unlock()
	if len(internalWorkCooldowns) > 512 {
		now := time.Now()
		for id, exp := range internalWorkCooldowns {
			if now.After(exp) {
				delete(internalWorkCooldowns, id)
			}
		}
	}
	internalWorkCooldowns[caseID] = until
}

func clipInternalWorkRunes(value string, limit int) string {
	value = strings.TrimSpace(value)
	if limit <= 0 || utf8.RuneCountInString(value) <= limit {
		return value
	}
	runes := []rune(value)
	return string(runes[:limit])
}
