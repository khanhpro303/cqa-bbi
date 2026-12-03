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

func (s *Service) Approvals(ctx context.Context, tenantID string) ([]Approval, uint64, error) {
	if !s.matchesTenant(tenantID) {
		return []Approval{}, 0, nil
	}
	var row models.PromotionSync
	err := s.db.WithContext(ctx).Select("approvals_json", "approvals_revision").Take(&row, "tenant_id = ?", tenantID).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return []Approval{}, 0, nil
	}
	if err != nil {
		return nil, 0, err
	}
	approvals, err := decodeApprovals(row.ApprovalsJSON)
	return approvals, row.ApprovalsRevision, err
}

func decodeApprovals(raw string) ([]Approval, error) {
	var approvals []Approval
	if err := json.Unmarshal([]byte(raw), &approvals); err != nil {
		return nil, err
	}
	return normalizeApprovals(approvals)
}

func (s *Service) SaveApprovals(ctx context.Context, tenantID string, proposed []Approval, expectedRevision *uint64) error {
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
		if expectedRevision != nil && row.ApprovalsRevision != *expectedRevision {
			return ErrApprovalRevisionConflict
		}
		stored, err := decodeApprovals(row.ApprovalsJSON)
		if err != nil {
			return err
		}
		now := s.now().UTC()
		if err := validateNewApprovals(row, stored, approvals, now, s.ConfiguredFor(tenantID)); err != nil {
			return err
		}
		// MySQL can reorder keys and add spaces inside JSON columns.
		canonical, err := json.Marshal(stored)
		if err != nil || string(canonical) == string(encoded) {
			return err
		}
		revision := row.ApprovalsRevision + 1
		updates := map[string]any{"approvals_json": string(encoded), "approvals_revision": revision}
		if row.LastSuccessAt != nil && row.SnapshotRevision == row.ApprovalsRevision {
			// Discovery already fetched the whole catalog. Apply the new
			// audience immediately without clearing the source freshness state.
			updates["snapshot_revision"] = revision
		}
		return tx.Model(&row).Updates(updates).Error
	})
}

func validateNewApprovals(row models.PromotionSync, stored, proposed []Approval, now time.Time, configured bool) error {
	existing := make(map[string]bool, len(stored))
	for _, approval := range stored {
		existing[approval.ProgramCode] = true
	}
	var added []string
	for _, approval := range proposed {
		if !existing[approval.ProgramCode] {
			added = append(added, approval.ProgramCode)
		}
	}
	if len(added) == 0 {
		return nil
	}
	if !configured || promotionSnapshotState(row, now) != StateCurrent {
		return ErrProgramNotDiscovered
	}
	var programs []Program
	if err := json.Unmarshal([]byte(row.SnapshotJSON), &programs); err != nil {
		return fmt.Errorf("decode CQA promotion snapshot: %w", err)
	}
	available := make(map[string]bool, len(programs))
	for _, program := range programs {
		if len(program.Conditions) > 0 && !now.After(program.EndsAt) {
			available[program.ProgramCode] = true
		}
	}
	for _, code := range added {
		if !available[code] {
			return ErrProgramNotDiscovered
		}
	}
	return nil
}

func (s *Service) Refresh(ctx context.Context, tenantID string) (int, error) {
	if !s.ConfiguredFor(tenantID) {
		return 0, ErrSourceUnavailable
	}
	workCtx, cancel := context.WithTimeout(ctx, refreshTimeout)
	defer cancel()
	row, err := s.claimRefresh(workCtx, tenantID)
	if err != nil {
		return 0, err
	}
	snapshot, count, refreshErr := s.fetchSnapshot(workCtx, tenantID, nil)
	limited := errors.Is(refreshErr, errSnapshotCapacity)
	if limited && !s.webDealer && workCtx.Err() == nil {
		// Keep the approved catalog available when the source has too many
		// pending programs to publish a complete discovery snapshot.
		approvals, err := decodeApprovals(row.ApprovalsJSON)
		if err != nil {
			return 0, s.finishRefresh(ctx, row, nil, err, false)
		}
		codes := make([]string, 0, len(approvals))
		for _, approval := range approvals {
			codes = append(codes, approval.ProgramCode)
		}
		snapshot, count, refreshErr = s.fetchSnapshot(workCtx, tenantID, codes)
	}
	if err := s.finishRefresh(ctx, row, snapshot, refreshErr, limited); err != nil {
		return 0, err
	}
	return count, nil
}

func (s *Service) fetchSnapshot(ctx context.Context, tenantID string, codes []string) ([]byte, int, error) {
	if codes != nil && len(codes) == 0 {
		return []byte("[]"), 0, nil
	}
	programs, err := s.source.Fetch(ctx, codes)
	if err != nil {
		return nil, 0, err
	}
	if err := s.enrichSKUNames(ctx, tenantID, programs); err != nil {
		return nil, 0, err
	}
	snapshot, err := json.Marshal(programs)
	if err != nil {
		return nil, 0, err
	}
	if len(snapshot) > maxSnapshotBytes {
		return nil, 0, errSnapshotCapacity
	}
	count := len(programs)
	if s.webDealer {
		count -= countIncompleteWebDealerPrograms(programs)
	}
	return snapshot, count, ctx.Err()
}

func (s *Service) claimRefresh(ctx context.Context, tenantID string) (row models.PromotionSync, err error) {
	now, token := s.now().UTC(), uuid.NewString()
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		seed := models.PromotionSync{TenantID: tenantID, ApprovalsJSON: "[]", SnapshotJSON: "[]"}
		if err := s.snapshotQuery(tx).Clauses(clause.OnConflict{DoNothing: true}).Create(&seed).Error; err != nil {
			return err
		}
		result := s.snapshotQuery(tx).Model(&models.PromotionSync{}).Where("tenant_id = ? AND (refresh_lease_until IS NULL OR refresh_lease_until <= ?)", tenantID, now).
			Updates(map[string]any{"refresh_token": token, "refresh_lease_until": now.Add(refreshLease), "last_attempt_at": now})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return ErrRunning
		}
		return s.snapshotQuery(tx).Take(&row, "tenant_id = ?", tenantID).Error
	})
	return row, err
}

func (s *Service) finishRefresh(ctx context.Context, row models.PromotionSync, snapshot []byte, syncErr error, discoveryLimited bool) error {
	// Publish or release the lease even when the source timed out or the caller left.
	finishCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	match := s.snapshotQuery(s.db.WithContext(finishCtx)).Model(&models.PromotionSync{}).Where("tenant_id = ? AND refresh_token = ?", row.TenantID, row.RefreshToken)
	updates := map[string]any{"refresh_token": "", "refresh_lease_until": nil, "last_sync_failed": syncErr != nil}
	if s.webDealer {
		updates["source_not_ready"] = errors.Is(syncErr, ErrWebDealerNotReady)
	}
	if syncErr == nil {
		updates["snapshot_json"] = string(snapshot)
		updates["snapshot_revision"] = row.ApprovalsRevision
		updates["discovery_limited"] = discoveryLimited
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
	if s.webDealer && errors.Is(syncErr, ErrWebDealerNotReady) {
		return ErrWebDealerNotReady
	}
	if syncErr != nil {
		return ErrSourceUnavailable
	}
	return nil
}

func promotionSnapshotState(row models.PromotionSync, now time.Time) string {
	matched := row.LastSuccessAt != nil && row.ApprovalsRevision == row.SnapshotRevision
	if !matched {
		return catalogState(0, false, row.LastSyncFailed)
	}
	return catalogState(now.Sub(*row.LastSuccessAt), true, row.LastSyncFailed)
}

func (s *Service) Lookup(ctx context.Context, tenantID string, request LookupRequest) (Catalog, error) {
	catalog := Catalog{State: StateUnconfigured, Source: SourceMiniApp, Programs: []Program{}}
	if s != nil && s.webDealer {
		catalog.Source = SourceWebDealer
	}
	if !s.ConfiguredFor(tenantID) {
		return catalog, nil
	}
	catalog.State = StatePending
	var row models.PromotionSync
	err := s.snapshotQuery(s.db.WithContext(ctx)).Take(&row, "tenant_id = ?", tenantID).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return catalog, nil
	}
	if err != nil {
		return catalog, err
	}
	catalog.LastAttemptAt = row.LastAttemptAt
	catalog.DiscoveryLimited = request.IncludePending && row.DiscoveryLimited
	now := s.now().UTC()
	catalog.State = promotionSnapshotState(row, now)
	if s.webDealer && row.SourceNotReady {
		catalog.State = StateNotReady
	}
	if row.ApprovalsRevision == row.SnapshotRevision {
		catalog.LastSuccessAt = row.LastSuccessAt
	}
	if catalog.State != StateCurrent && !(catalog.LastSuccessAt != nil && request.IncludeStale && (catalog.State == StateStale || catalog.State == StateNotReady)) {
		return catalog, nil
	}
	var programs []Program
	if err := json.Unmarshal([]byte(row.SnapshotJSON), &programs); err != nil {
		return catalog, fmt.Errorf("decode CQA promotion snapshot: %w", err)
	}
	if s.webDealer {
		catalog.Programs = selectWebDealerPrograms(programs, request, now, catalog.State == StateCurrent)
		if request.IncludeUpcoming {
			catalog.IncompleteCount = countIncompleteWebDealerPrograms(programs)
		}
		return catalog, nil
	}
	approvals, err := decodeApprovals(row.ApprovalsJSON)
	if err != nil {
		return catalog, err
	}
	for i := range programs {
		programs[i].Source = SourceMiniApp
	}
	catalog.Programs = selectPrograms(programs, approvals, request, now, catalog.State == StateCurrent)
	if request.IncludePending {
		catalog.PendingPrograms = selectPendingPrograms(programs, approvals, request.Search, now)
	}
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
		return errSnapshotCapacity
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
					} else if name := programs[index].SKUNames[sku]; name != "" && s.webDealer {
						names[sku] = name
					}
				}
			}
		}
		programs[index].SKUNames = names
	}
	return nil
}
