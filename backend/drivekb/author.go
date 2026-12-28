package drivekb

import (
	"context"
	"errors"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// Every file on Google Drive belongs to an account with storage, which a
// service account does not have. It can change the notes of others, but a new
// note has to be made by a person's account (models.DriveNoteAuthor). In a
// shared drive the files belong to the drive, so there none is needed.

// OAuthApp is the app's registration with Google.
type OAuthApp struct{ ID, Secret string }

func (a OAuthApp) ready() bool { return a.ID != "" && a.Secret != "" }

// AuthorScope is the least that lets the app make a note: it reaches only
// files that the app made itself. AuthorWideScope is for a folder where Google
// does not accept that.
const (
	AuthorScope     = "https://www.googleapis.com/auth/drive.file"
	AuthorWideScope = writeScope
)

// probeName starts with a dot, so neither Obsidian nor the sync shows it.
const probeName = ".cqa-kiem-tra-quyen.md"

// GetAuthor returns the account for new notes, or nil. It may be for another
// folder than the one connected now, or no longer work: see AuthorWorks.
func GetAuthor(ctx context.Context, tenantID string) (*models.DriveNoteAuthor, error) {
	return authorOf(db.DB.WithContext(ctx), tenantID)
}

func authorOf(tx *gorm.DB, tenantID string) (*models.DriveNoteAuthor, error) {
	var found []models.DriveNoteAuthor
	if err := tx.Where("tenant_id = ?", tenantID).Limit(1).Find(&found).Error; err != nil || len(found) == 0 {
		return nil, err
	}
	return &found[0], nil
}

// AuthorWorks reports whether a can make notes in the folder of src.
func AuthorWorks(src models.DriveKnowledgeSource, a *models.DriveNoteAuthor) bool {
	return a != nil && a.FolderID == src.FolderID && a.Error == "" && len(a.TokenEncrypted) > 0
}

// NeedsAuthor reports whether new notes need a person's account at all.
func NeedsAuthor(src models.DriveKnowledgeSource) bool { return src.SharedDriveID == "" }

// authorFor returns who makes new notes in the folder of src, nil when nobody
// can. The service account itself is an author without a token.
func (s *Service) authorFor(ctx context.Context, src models.DriveKnowledgeSource) (*models.DriveNoteAuthor, error) {
	if !NeedsAuthor(src) {
		return &models.DriveNoteAuthor{TenantID: src.TenantID, FolderID: src.FolderID}, nil
	}
	a, err := GetAuthor(ctx, src.TenantID)
	if err != nil || !AuthorWorks(src, a) || !s.oauth.ready() {
		return nil, err
	}
	return a, nil
}

// authorClient signs in as a. client is the service account's.
func (s *Service) authorClient(client *driveClient, a models.DriveNoteAuthor) (*driveClient, error) {
	if len(a.TokenEncrypted) == 0 {
		return client.with(writeScope, nil), nil
	}
	token, err := pkg.Decrypt(a.TokenEncrypted, s.encryptionKey)
	if err != nil {
		return nil, coded(ErrAuthor, errors.New("the stored sign-in cannot be decrypted"))
	}
	return client.with("", s.refreshGrant(string(token))), nil
}

func (s *Service) refreshGrant(token string) url.Values {
	return url.Values{"grant_type": {"refresh_token"}, "refresh_token": {token}, "client_id": {s.oauth.ID}, "client_secret": {s.oauth.Secret}}
}

// NewAuthor is a person who has just let the app make files for them.
type NewAuthor struct {
	FolderID                     string // the folder they were asked for
	Subject, Email, RefreshToken string
	By                           string // who connected it, for the Drive tab
}

// ConnectAuthor tries the account in the connected folder and keeps it, or
// ends the access it gave. The trial makes a small hidden file and deletes it
// again.
func (s *Service) ConnectAuthor(ctx context.Context, tenantID string, who NewAuthor) (err error) {
	defer func() {
		if err != nil {
			s.endAccess(ctx, who.Subject, who.RefreshToken)
		}
	}()
	src, err := GetSource(ctx, tenantID)
	if err != nil {
		return err
	}
	if src == nil || !src.Enabled || src.FolderID != who.FolderID {
		return ErrNotConnected
	}
	client, err := s.sourceClient(*src)
	if err != nil {
		return err
	}
	if err := s.tryAuthor(ctx, client, client.with("", s.refreshGrant(who.RefreshToken)), src.FolderID); err != nil {
		return err
	}
	before, err := GetAuthor(ctx, tenantID)
	if err != nil {
		return err
	}
	sealed, err := pkg.Encrypt([]byte(who.RefreshToken), s.encryptionKey)
	if err != nil {
		return err
	}
	row := models.DriveNoteAuthor{
		TenantID: tenantID, FolderID: src.FolderID, Subject: who.Subject, Email: who.Email, TokenEncrypted: sealed, ConnectedBy: truncateRunes(who.By, 255),
	}
	err = db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var held models.DriveKnowledgeSource
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Take(&held, "tenant_id = ?", tenantID).Error; err != nil {
			return err
		}
		if !held.Enabled || held.FolderID != src.FolderID {
			return ErrNotConnected // reconnected or disconnected meanwhile
		}
		return tx.Clauses(clause.OnConflict{UpdateAll: true}).Create(&row).Error
	})
	if err == nil && before != nil && before.Subject != who.Subject {
		s.forget(ctx, *before)
	}
	return err
}

func (s *Service) tryAuthor(ctx context.Context, service, author *driveClient, folderID string) error {
	id, err := author.newID(ctx)
	if err != nil {
		return err
	}
	defer func() {
		// It may be there although Google's answer was lost.
		clean, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
		defer cancel()
		if err := author.delete(clean, id); err != nil && !errors.Is(err, errNotFound) {
			log.Printf("[drivekb] delete the trial file: %v", err)
		}
	}()
	if _, err := author.create(ctx, id, folderID, probeName, []byte("File thử quyền của CQA, xoá được.\n")); err != nil {
		if errors.Is(err, errNotFound) || CodeOf(err) == ErrForbidden {
			return coded(ErrAuthorScope, err)
		}
		return err
	}
	// Asked with the access that saving uses. The rights of the folder may take
	// a moment to reach a new file: up to 15 seconds here, of the minute that
	// the way back from Google has.
	service = service.with(writeScope, nil)
	for attempt := 0; ; attempt++ {
		f, err := service.file(ctx, id, fileFields+",capabilities(canEdit)")
		if err == nil && f.Capabilities.CanEdit {
			return nil
		}
		if err != nil && !errors.Is(err, errNotFound) && CodeOf(err) != ErrForbidden {
			return err
		}
		if attempt == 4 {
			return coded(ErrAuthorHidden, errors.New("the service account cannot edit what this account makes"))
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(service.retryDelay << attempt):
		}
	}
}

// RemoveAuthor forgets the account.
func (s *Service) RemoveAuthor(ctx context.Context, tenantID string) error {
	a, err := GetAuthor(ctx, tenantID)
	if err != nil || a == nil {
		return err
	}
	if err := db.DB.WithContext(ctx).Delete(&models.DriveNoteAuthor{}, "tenant_id = ?", tenantID).Error; err != nil {
		return err
	}
	s.forget(ctx, *a)
	return nil
}

// forget ends the access of an account that the app no longer keeps.
func (s *Service) forget(ctx context.Context, a models.DriveNoteAuthor) {
	if token, err := pkg.Decrypt(a.TokenEncrypted, s.encryptionKey); err == nil {
		s.endAccess(ctx, a.Subject, string(token))
	}
}

// endAccess asks Google to end what token allows. That ends it for the whole
// account, so not while a company makes its notes with it. It is a courtesy:
// the app has forgotten the token either way.
func (s *Service) endAccess(ctx context.Context, subject, token string) {
	address := s.revokeURL
	if address == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	var used int64
	if err := db.DB.WithContext(ctx).Model(&models.DriveNoteAuthor{}).Where("subject = ?", subject).Count(&used).Error; err != nil || used > 0 {
		return
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, address, strings.NewReader(url.Values{"token": {token}}.Encode()))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := driveHTTP.Do(req)
	if err != nil {
		log.Printf("[drivekb] end Google access: %v", err)
		return
	}
	resp.Body.Close()
}

// authorFailed keeps that Google ended the sign-in of a, so that the Drive tab
// and the bot say so before the next note is lost. One that was connected in
// its place meanwhile is left alone.
func authorFailed(ctx context.Context, a models.DriveNoteAuthor) {
	if err := db.DB.WithContext(ctx).Model(&models.DriveNoteAuthor{}).
		Where("tenant_id = ? AND subject = ? AND token_encrypted = ?", a.TenantID, a.Subject, a.TokenEncrypted).Update("error", ErrAuthor).Error; err != nil {
		log.Printf("[drivekb] tenant=%s note author: %v", a.TenantID, err)
	}
}

// CanEdit asks Google whether the service account may change the notes in the
// connected folder, and not only read them.
func (s *Service) CanEdit(ctx context.Context, tenantID string) (bool, error) {
	src, err := GetSource(ctx, tenantID)
	if err != nil {
		return false, err
	}
	if src == nil || !src.Enabled {
		return false, ErrNotConnected
	}
	client, err := s.sourceClient(*src)
	if err != nil {
		return false, err
	}
	return canEdit(ctx, client, src.FolderID)
}

// canEdit asks with the access that saving uses.
func canEdit(ctx context.Context, client *driveClient, folderID string) (bool, error) {
	f, err := client.with(writeScope, nil).file(ctx, folderID, "id,capabilities(canEdit,canAddChildren)")
	if errors.Is(err, errNotFound) {
		return false, coded(ErrFolder, err)
	}
	return f.Capabilities.CanEdit, err
}
