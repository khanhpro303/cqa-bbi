// Package drivekb keeps a searchable copy of the Markdown notes in one Google
// Drive folder per tenant, together with who may read each note.
//
// MySQL is the source of truth: a ledger of files, their access tags and
// their passages. The vector index only holds embeddings and can be rebuilt.
// Work is split so that a large Drive never floods the app:
//
//   - every hour a light check asks Google what changed since the last
//     bookmark (or, with the Google guard on, lists the whole folder) and
//     reads the tags of the changed notes;
//   - at night (or on request) the changed notes that someone may read are
//     downloaded, split and embedded, one at a time and for a limited time.
//
// Access comes from the note itself: a "quyen/..." tag, which an admin maps
// to departments, to all staff or to customers (models.KnowledgeAccessTag).
// Anything unclear is readable by nobody. An admin can add a second check,
// whom the note is shared with on Google Drive (Rules, sharing.go).
package drivekb

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/vietbui/chat-quality-agent/chatmemory"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/knowledge"
	"github.com/vietbui/chat-quality-agent/pkg"
)

const (
	checkEvery     = time.Hour
	reconcileEvery = 20 * time.Hour
	loadRunLimit   = 20 * time.Minute
	purgeAfter     = 7 * 24 * time.Hour
	leaseFor       = 5 * time.Minute
	// noteFormat names how parseNote spells a note. A new name loads every note
	// again; passages that stay the same keep their embeddings.
	noteFormat = "nfc"
	// tenantsAtOnce bounds how many tenants sync at the same time.
	tenantsAtOnce = 2
)

// errLeaseLost stops a worker whose source was reconfigured or taken over.
var errLeaseLost = errors.New("drive sync lease lost")

// Service syncs the Drive folders of every tenant.
type Service struct {
	index         chatmemory.VectorIndex
	embed         knowledge.EmbedFunc
	embedModel    string
	indexKey      string
	encryptionKey string
	// oauth is the app's registration with Google, the one people sign in with.
	oauth     OAuthApp
	revokeURL string // empty in tests
	newClient func(credentials []byte) (*driveClient, error)
	now       func() time.Time
	location  func(tenantID string) *time.Location
}

// New builds the service on the configured vector store and embedding model.
// Without a vector store notes are still loaded, for keyword search.
func New(cfg *config.Config) *Service {
	mc := cfg.ChatMemory
	index := chatmemory.NewNamedVectorIndex(cfg, mc.DriveKBAstraCollection, mc.DriveKBVectorizeIndex)
	// The store is named by where it is, so that moving to another database
	// loads the notes again even if the collection keeps its name.
	store := "none"
	switch x := index.(type) {
	case *chatmemory.AstraIndex:
		store = strings.Join([]string{x.Name(), x.Endpoint, x.Keyspace, x.Collection}, "|")
	case *chatmemory.VectorizeIndex:
		store = strings.Join([]string{x.Name(), x.AccountID, x.Index}, "|")
	}
	model := fmt.Sprintf("%s|%s|%d", mc.EmbeddingBaseURL, mc.EmbeddingModel, mc.EmbeddingDimensions)
	s := newService(index, func(ctx context.Context, tenantID, text string) ([]float32, error) {
		return chatmemory.EmbedText(ctx, cfg, tenantID, text)
	}, store, model, cfg.EncryptionKey)
	s.oauth = OAuthApp{ID: strings.TrimSpace(cfg.GoogleOAuthClientID), Secret: strings.TrimSpace(cfg.GoogleOAuthClientSecret)}
	s.revokeURL = googleRevoke
	return s
}

func newService(index chatmemory.VectorIndex, embed knowledge.EmbedFunc, store, model, encryptionKey string) *Service {
	return &Service{
		index: index, embed: embed, embedModel: model, indexKey: digest(store, model, noteFormat)[:16],
		encryptionKey: encryptionKey, newClient: newDriveClient, now: time.Now, location: tenantLocation,
	}
}

func digest(parts ...string) string {
	h := sha256.New()
	for _, p := range parts {
		fmt.Fprintf(h, "%d:%s", len(p), p)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func tenantLocation(tenantID string) *time.Location {
	loc, err := time.LoadLocation(engine.TenantTimezone(tenantID))
	if err != nil {
		return time.FixedZone("ICT", 7*3600)
	}
	return loc
}

// Run syncs whatever is due until ctx ends. Several app processes may run it
// together: a lease in MySQL gives each tenant to one of them.
func (s *Service) Run(ctx context.Context) {
	slots := make(chan struct{}, tenantsAtOnce)
	var running sync.WaitGroup
	defer running.Wait()
	running.Go(func() { s.settleDrafts(ctx) })
	running.Go(func() { s.copyRightsEachMinute(ctx) })
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		var sources []models.DriveKnowledgeSource
		err := db.DB.WithContext(ctx).Where("lease_until IS NULL OR lease_until < ?", s.now()).Order("tenant_id").Find(&sources).Error
		if err != nil && ctx.Err() == nil {
			log.Printf("[drivekb] list sources: %v", err)
		}
		for _, src := range sources {
			if !s.due(ctx, src) {
				continue
			}
			select {
			case slots <- struct{}{}:
			case <-ctx.Done():
				return
			}
			running.Add(1)
			go func() {
				defer running.Done()
				defer func() { <-slots }()
				s.runTenant(ctx, src.TenantID)
			}()
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (s *Service) due(ctx context.Context, src models.DriveKnowledgeSource) bool {
	waiting := src.NextCheckAt != nil && src.NextCheckAt.After(s.now())
	if src.Enabled && !waiting && (s.checkDue(src) || s.loadDue(ctx, src)) {
		return true
	}
	var expired int64
	db.DB.WithContext(ctx).Model(&models.DriveKnowledgeFile{}).
		Where("tenant_id = ? AND removed_at < ?", src.TenantID, s.now().Add(-purgeAfter)).Limit(1).Count(&expired)
	return expired > 0
}

func (s *Service) checkDue(src models.DriveKnowledgeSource) bool {
	return src.CheckedAt == nil || s.now().Sub(*src.CheckedAt) >= checkEvery || src.PageToken == "" || s.reconcileDue(src) ||
		(src.SyncRequestedAt != nil && src.CheckedAt.Before(*src.SyncRequestedAt))
}

func (s *Service) reconcileDue(src models.DriveKnowledgeSource) bool {
	return src.ReconciledAt == nil || (s.inLoadWindow(src) && s.now().Sub(*src.ReconciledAt) >= reconcileEvery)
}

func (s *Service) inLoadWindow(src models.DriveKnowledgeSource) bool {
	hour, from, to := s.now().In(s.location(src.TenantID)).Hour(), src.LoadFromHour, src.LoadToHour
	if from == to {
		return true
	}
	if from < to {
		return hour >= from && hour < to
	}
	return hour >= from || hour < to
}

func (s *Service) loadDue(ctx context.Context, src models.DriveKnowledgeSource) bool {
	if src.SyncRequestedAt == nil && !s.inLoadWindow(src) {
		return false
	}
	files, err := s.toLoad(ctx, src, 1)
	// A request with nothing left to load still needs a run to be cleared.
	return err == nil && (len(files) > 0 || src.SyncRequestedAt != nil)
}

// runTenant takes the tenant's lease and does everything that is due.
func (s *Service) runTenant(parent context.Context, tenantID string) {
	ctx, src, release, ok := s.hold(parent, tenantID)
	if !ok {
		return
	}
	defer release()
	if src.Enabled {
		err := s.sync(ctx, &src)
		if errors.Is(err, errLeaseLost) {
			return
		}
		if err != nil && ctx.Err() == nil {
			log.Printf("[drivekb] tenant=%s sync: %v", tenantID, err)
			s.saveFailure(ctx, src, err)
		}
	}
	if err := s.sweep(ctx, src); err != nil && ctx.Err() == nil && !errors.Is(err, errLeaseLost) {
		log.Printf("[drivekb] tenant=%s cleanup: %v", tenantID, err)
	}
}

// hold takes the tenant's lease, false when someone else has it. The context
// ends when the lease is lost, and release gives it back.
func (s *Service) hold(parent context.Context, tenantID string) (ctx context.Context, src models.DriveKnowledgeSource, release func(), ok bool) {
	ctx, cancel := context.WithCancel(parent)
	token := pkg.NewUUID()
	now := s.now()
	claim := db.DB.WithContext(ctx).Model(&models.DriveKnowledgeSource{}).
		Where("tenant_id = ? AND (lease_until IS NULL OR lease_until < ?)", tenantID, now).
		Updates(map[string]any{"lease_token": token, "lease_until": now.Add(leaseFor)})
	if claim.Error != nil || claim.RowsAffected != 1 {
		cancel()
		return ctx, src, nil, false
	}
	go s.keepLease(ctx, cancel, tenantID, token)
	release = func() {
		// The parent may be shutting down; the release must still be written.
		db.DB.Model(&models.DriveKnowledgeSource{}).Where("tenant_id = ? AND lease_token = ?", tenantID, token).
			Updates(map[string]any{"lease_token": "", "lease_until": nil})
		cancel()
	}
	if err := db.DB.WithContext(ctx).First(&src, "tenant_id = ? AND lease_token = ?", tenantID, token).Error; err != nil {
		release()
		return ctx, src, nil, false
	}
	return ctx, src, release, true
}

func (s *Service) keepLease(ctx context.Context, cancel context.CancelFunc, tenantID, token string) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			kept := db.DB.WithContext(ctx).Model(&models.DriveKnowledgeSource{}).
				Where("tenant_id = ? AND lease_token = ?", tenantID, token).
				Updates(map[string]any{"lease_until": s.now().Add(leaseFor)})
			if kept.Error == nil && kept.RowsAffected == 0 {
				cancel()
				return
			}
		}
	}
}

// sourceClient opens the stored key file of a source.
func (s *Service) sourceClient(src models.DriveKnowledgeSource) (*driveClient, error) {
	credentials, err := pkg.Decrypt(src.CredentialsEncrypted, s.encryptionKey)
	if err != nil {
		return nil, coded(ErrCredentials, errors.New("stored key file cannot be decrypted"))
	}
	return s.newClient(credentials)
}

// sync checks Google when a check is due, then loads content when allowed.
func (s *Service) sync(ctx context.Context, src *models.DriveKnowledgeSource) error {
	client, err := s.sourceClient(*src)
	if err != nil {
		return err
	}
	if s.checkDue(*src) {
		if err := s.check(ctx, src, client); err != nil {
			return err
		}
	}
	if src.SyncRequestedAt == nil && !s.inLoadWindow(*src) {
		return nil
	}
	return s.load(ctx, src, client)
}

// guarded runs fn in a transaction while this worker still holds the lease,
// so a worker never writes over a source that was changed under it.
func (s *Service) guarded(ctx context.Context, src models.DriveKnowledgeSource, fn func(tx *gorm.DB) error) error {
	return db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var held models.DriveKnowledgeSource
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("tenant_id").
			Take(&held, "tenant_id = ? AND lease_token = ?", src.TenantID, src.LeaseToken).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return errLeaseLost
		}
		if err != nil {
			return err
		}
		return fn(tx)
	})
}

func (s *Service) saveSource(ctx context.Context, src models.DriveKnowledgeSource, values map[string]any) error {
	return s.guarded(ctx, src, func(tx *gorm.DB) error { return updateSource(tx, src.TenantID, values) })
}

func updateSource(tx *gorm.DB, tenantID string, values map[string]any) error {
	return tx.Model(&models.DriveKnowledgeSource{}).Where("tenant_id = ?", tenantID).Updates(values).Error
}

// saveFailure records why the sync stopped and when to try again. Synced
// data stays as it is: an outage is not a deletion.
func (s *Service) saveFailure(ctx context.Context, src models.DriveKnowledgeSource, cause error) {
	code := CodeOf(cause)
	wait := min(5*time.Minute<<min(src.ErrorCount, 4), checkEvery)
	if err := s.saveSource(ctx, src, map[string]any{
		"error": code, "error_count": src.ErrorCount + 1, "next_check_at": s.now().Add(wait), "sync_requested_at": nil,
	}); err != nil {
		return
	}
	if src.Error != code {
		db.LogActivity(src.TenantID, "", "system", "knowledge.drive.sync_failed", "knowledge_drive", src.FolderID, src.FolderName, code, "")
	}
}

func backoff(count int) time.Duration {
	return min(5*time.Minute<<min(count, 7), 6*time.Hour)
}
