package promotions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	refreshTimeout   = 12 * time.Second
	refreshLease     = 45 * time.Second
	maxSnapshotBytes = 1 << 20
	maxSnapshotSKUs  = 5000
)

// WithDB uses the same source with a caller's CQA transaction.
func (s *Service) WithDB(store *gorm.DB) *Service {
	copy := *s
	copy.db = store
	return &copy
}

func (s *Service) Approvals(ctx context.Context, tenantID string) ([]Approval, error) {
	if !s.matchesTenant(tenantID) {
		return []Approval{}, nil
	}
	var row models.PromotionSync
	err := s.db.WithContext(ctx).Select("approvals_json").Take(&row, "tenant_id = ?", tenantID).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return []Approval{}, nil
	}
	if err != nil {
		return nil, err
	}
	return decodeApprovals(row.ApprovalsJSON)
}

func decodeApprovals(raw string) ([]Approval, error) {
	var approvals []Approval
	if err := json.Unmarshal([]byte(raw), &approvals); err != nil {
		return nil, err
	}
	return normalizeApprovals(approvals)
}

func (s *Service) SaveApprovals(ctx context.Context, tenantID string, proposed []Approval) error {
	if !s.matchesTenant(tenantID) {
		return ErrSourceUnavailable
	}
	approvals, err := normalizeApprovals(proposed)
	if err != nil {
		return err
	}
	encoded, err := json.Marshal(approvals)
	if err != nil {
		return err
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		seed := models.PromotionSync{TenantID: tenantID, ApprovalsJSON: "[]", SnapshotJSON: "[]"}
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&seed).Error; err != nil {
			return err
		}
		var row models.PromotionSync
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Take(&row, "tenant_id = ?", tenantID).Error; err != nil {
			return err
		}
		// MySQL can reorder keys and add spaces inside JSON columns.
		stored, err := decodeApprovals(row.ApprovalsJSON)
		if err != nil {
			return err
		}
		canonical, err := json.Marshal(stored)
		if err != nil || string(canonical) == string(encoded) {
			return err
		}
		return tx.Model(&row).Updates(map[string]any{
			"approvals_json": string(encoded), "approvals_revision": row.ApprovalsRevision + 1,
			"last_sync_failed": false,
		}).Error
	})
}

func (s *Service) Refresh(ctx context.Context, tenantID string) (int, error) {
	if !s.ConfiguredFor(tenantID) {
		return 0, ErrSourceUnavailable
	}
	workCtx, cancel := context.WithTimeout(ctx, refreshTimeout)
	defer cancel()
	row, approvals, err := s.claimRefresh(workCtx, tenantID)
	if err != nil {
		return 0, err
	}
	codes := make([]string, 0, len(approvals))
	for _, approval := range approvals {
		codes = append(codes, approval.ProgramCode)
	}
	programs, refreshErr := s.source.Fetch(workCtx, codes)
	var snapshot []byte
	if refreshErr == nil {
		if err := s.enrichSKUNames(workCtx, tenantID, programs); err != nil {
			return 0, s.finishRefresh(ctx, row, nil, err)
		}
		snapshot, refreshErr = json.Marshal(programs)
		if len(snapshot) > maxSnapshotBytes || workCtx.Err() != nil {
			refreshErr = ErrSourceUnavailable
		}
	}
	if err := s.finishRefresh(ctx, row, snapshot, refreshErr); err != nil {
		return 0, err
	}
	return len(programs), nil
}

func (s *Service) claimRefresh(ctx context.Context, tenantID string) (row models.PromotionSync, approvals []Approval, err error) {
	now, token := s.now().UTC(), uuid.NewString()
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		result := tx.Model(&models.PromotionSync{}).Where("tenant_id = ? AND (refresh_lease_until IS NULL OR refresh_lease_until <= ?)", tenantID, now).
			Updates(map[string]any{"refresh_token": token, "refresh_lease_until": now.Add(refreshLease), "last_attempt_at": now})
		if result.Error != nil {
			return result.Error
		}
		if err := tx.Take(&row, "tenant_id = ?", tenantID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrNoApprovals
			}
			return err
		}
		if result.RowsAffected == 0 {
			return ErrRunning
		}
		stored, err := decodeApprovals(row.ApprovalsJSON)
		if err != nil {
			return err
		}
		if len(stored) == 0 {
			return ErrNoApprovals
		}
		approvals = stored
		return nil
	})
	return row, approvals, err
}

func (s *Service) finishRefresh(ctx context.Context, row models.PromotionSync, snapshot []byte, syncErr error) error {
	// Publish or release the lease even when the source timed out or the caller left.
	finishCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	match := s.db.WithContext(finishCtx).Model(&models.PromotionSync{}).Where("tenant_id = ? AND refresh_token = ?", row.TenantID, row.RefreshToken)
	updates := map[string]any{"refresh_token": "", "refresh_lease_until": nil, "last_sync_failed": syncErr != nil}
	if syncErr == nil {
		updates["snapshot_json"] = string(snapshot)
		updates["snapshot_revision"] = row.ApprovalsRevision
		updates["last_success_at"] = s.now().UTC()
	}
	result := match.Session(&gorm.Session{}).Where("approvals_revision = ?", row.ApprovalsRevision).Updates(updates)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		if err := match.Updates(map[string]any{"refresh_token": "", "refresh_lease_until": nil}).Error; err != nil {
			return err
		}
		return ErrApprovalsChanged
	}
	if syncErr != nil {
		return ErrSourceUnavailable
	}
	return nil
}

func (s *Service) Lookup(ctx context.Context, tenantID string, request LookupRequest) (Catalog, error) {
	catalog := Catalog{State: StateUnconfigured, Programs: []Program{}}
	if !s.ConfiguredFor(tenantID) {
		return catalog, nil
	}
	var row models.PromotionSync
	err := s.db.WithContext(ctx).Take(&row, "tenant_id = ?", tenantID).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return catalog, nil
	}
	if err != nil {
		return catalog, err
	}
	approvals, err := decodeApprovals(row.ApprovalsJSON)
	if err != nil || len(approvals) == 0 {
		return catalog, err
	}
	catalog.LastAttemptAt = row.LastAttemptAt
	now := s.now().UTC()
	var age time.Duration
	matched := row.LastSuccessAt != nil && row.ApprovalsRevision == row.SnapshotRevision
	if matched {
		catalog.LastSuccessAt = row.LastSuccessAt
		age = now.Sub(*row.LastSuccessAt)
	}
	catalog.State = catalogState(age, matched, row.LastSyncFailed)
	if catalog.State != StateCurrent && !(catalog.State == StateStale && request.IncludeStale) {
		return catalog, nil
	}
	var programs []Program
	if err := json.Unmarshal([]byte(row.SnapshotJSON), &programs); err != nil {
		return catalog, fmt.Errorf("decode CQA promotion snapshot: %w", err)
	}
	catalog.Programs = selectPrograms(programs, approvals, request, now, catalog.State == StateCurrent)
	return catalog, nil
}

func (s *Service) enrichSKUNames(ctx context.Context, tenantID string, programs []Program) error {
	seen := map[string]bool{}
	var skus []string
	for _, program := range programs {
		for _, condition := range program.Conditions {
			for _, group := range [][]string{condition.BuySKUs, condition.GiftSKUs, condition.DiscountSKUs} {
				for _, sku := range group {
					if !seen[sku] {
						seen[sku] = true
						skus = append(skus, sku)
					}
				}
			}
		}
	}
	if len(skus) > maxSnapshotSKUs {
		return ErrSourceUnavailable
	}
	productNames := make(map[string]string, len(skus))
	for start := 0; start < len(skus); start += 200 {
		var rows []models.CachedProduct
		if err := s.db.WithContext(ctx).Select("ma", "ten", "ten_dong_bo_web").Where("tenant_id = ? AND ma IN ?", tenantID, skus[start:min(start+200, len(skus))]).
			Order("ma, ten_dong_bo_web DESC, ten").Find(&rows).Error; err != nil {
			return err
		}
		for _, row := range rows {
			sku := normalizedCode(row.MA)
			if productNames[sku] == "" {
				name := strings.TrimSpace(row.TEN)
				line := strings.TrimSpace(row.TEN_DONG_BO_WEB)
				if line != "" && !strings.Contains(searchText(name), searchText(line)) {
					name = strings.TrimSpace(line + " " + name)
				}
				productNames[sku] = name
			}
		}
	}
	for index := range programs {
		names := map[string]string{}
		for _, condition := range programs[index].Conditions {
			for _, group := range [][]string{condition.BuySKUs, condition.GiftSKUs, condition.DiscountSKUs} {
				for _, sku := range group {
					if name := productNames[sku]; name != "" {
						names[sku] = name
					}
				}
			}
		}
		programs[index].SKUNames = names
	}
	return nil
}
