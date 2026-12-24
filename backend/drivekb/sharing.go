package drivekb

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
)

// Entries of DriveKnowledgeFile.GoogleReaders other than an email address.
const (
	readerAnyone = "anyone"
	// readerGroup opens nothing: Google does not tell the app who is in a
	// group. It is kept to explain why a member of one is refused.
	readerGroup = "group:"
)

// drivePermission is one line of the sharing dialog of a file. In My Drive it
// covers what the file inherits from its folders.
type drivePermission struct {
	Type           string     `json:"type"`
	EmailAddress   string     `json:"emailAddress"`
	ExpirationTime *time.Time `json:"expirationTime,omitempty"`
	Deleted        bool       `json:"deleted"`
	// View marks a permission for less than the content of the file.
	View string `json:"view"`
}

// googleReaders lists whom a file is shared with, or nil when Google did not
// say. A file always has an owner, so an empty list is no answer either.
func googleReaders(permissions []drivePermission, now time.Time) *models.KnowledgeTagList {
	if len(permissions) == 0 {
		return nil
	}
	readers := models.KnowledgeTagList{}
	for _, p := range permissions {
		if p.Deleted || p.View != "" || (p.ExpirationTime != nil && !p.ExpirationTime.After(now)) {
			continue
		}
		switch p.Type {
		case "user":
			if email := normalizeGoogleEmail(p.EmailAddress); email != "" {
				readers = append(readers, email)
			}
		case "group":
			readers = append(readers, readerGroup+strings.ToLower(p.EmailAddress))
		case "anyone":
			readers = append(readers, readerAnyone)
		}
	}
	slices.Sort(readers)
	readers = slices.Compact(readers)
	return &readers
}

func equalReaders(a, b *models.KnowledgeTagList) bool {
	if a == nil || b == nil {
		return a == b
	}
	return slices.Equal(*a, *b)
}

// narrowReaders keeps the readers who had access before. Nobody is known to
// have had it while the sharing was unknown.
func narrowReaders(before, now *models.KnowledgeTagList) *models.KnowledgeTagList {
	if now == nil {
		return nil
	}
	kept := models.KnowledgeTagList{}
	if before != nil {
		kept = intersect(*before, *now)
	}
	return &kept
}

// normalizeGoogleEmail gives the spellings of one Gmail address one form.
// Dots and "+" mean something in the addresses of other domains.
func normalizeGoogleEmail(email string) string {
	email = strings.ToLower(strings.TrimSpace(email))
	name, domain, ok := strings.Cut(email, "@")
	if !ok || (domain != "gmail.com" && domain != "googlemail.com") {
		return email
	}
	name, _, _ = strings.Cut(name, "+")
	return strings.ReplaceAll(name, ".", "") + "@gmail.com"
}

// GoogleAccount is a linked Google account.
type GoogleAccount struct{ Email string }

func (a GoogleAccount) sharedWith(readers *models.KnowledgeTagList) bool {
	if readers == nil {
		return false
	}
	return slices.Contains(*readers, readerAnyone) || (a.Email != "" && slices.Contains(*readers, normalizeGoogleEmail(a.Email)))
}

// MemberReader describes a member of the company as a reader. Someone who left
// is gorm.ErrRecordNotFound, although their staff profile remains.
func MemberReader(ctx context.Context, database *gorm.DB, tenantID, userID string) (Reader, error) {
	var found []struct {
		Department string
		Linked     bool
		Email      string
	}
	err := database.WithContext(ctx).Table("user_tenants AS m").
		Select("COALESCE(p.department, '') AS department, g.user_id IS NOT NULL AS linked, COALESCE(g.email, '') AS email").
		Joins("LEFT JOIN internal_work_staff_profiles AS p ON p.tenant_id = m.tenant_id AND p.user_id = m.user_id").
		Joins("LEFT JOIN google_identities AS g ON g.user_id = m.user_id").
		Where("m.tenant_id = ? AND m.user_id = ?", tenantID, userID).Limit(1).Scan(&found).Error
	if err != nil {
		return Reader{}, err
	}
	if len(found) == 0 {
		return Reader{}, gorm.ErrRecordNotFound
	}
	r := Reader{Staff: true, Department: found[0].Department, GoogleUnlinked: !found[0].Linked}
	if found[0].Linked {
		r.Google = &GoogleAccount{Email: found[0].Email}
	}
	return r, nil
}

// SharingSummary counts what an admin should know about the Google guard.
type SharingSummary struct {
	// Hidden notes have a sharing Google did not show: closed to linked staff.
	Hidden int `json:"hidden"`
	// Grouped notes are shared with a group, whose members the app can't see.
	Grouped int `json:"grouped"`
	// Public notes are open to anyone with the link, so the guard stops nobody.
	Public int `json:"public"`
}

// Add counts one note.
func (s *SharingSummary) Add(f models.DriveKnowledgeFile) {
	if f.GoogleReaders == nil {
		s.Hidden++
		return
	}
	if slices.Contains(*f.GoogleReaders, readerAnyone) {
		s.Public++
	}
	if slices.ContainsFunc(*f.GoogleReaders, func(reader string) bool { return strings.HasPrefix(reader, readerGroup) }) {
		s.Grouped++
	}
}

// sharingVisible checks that Google shows whom the folder is shared with. It
// never does for a shared drive.
func sharingVisible(folder driveFile, now time.Time) error {
	if googleReaders(folder.Permissions, now) == nil {
		return coded(ErrSharingHidden, errors.New("the service account may not see the sharing of the folder"))
	}
	return nil
}

func forgetReaders(tx *gorm.DB, tenantID string) error {
	return tx.Model(&models.DriveKnowledgeFile{}).Where("tenant_id = ? AND google_readers IS NOT NULL", tenantID).
		Update("google_readers", nil).Error
}

// SetGoogleGuard switches the check of the Google sharing. Turning it on needs
// a folder whose sharing Google shows, and closes the notes to linked staff
// until the next listing, due at once, has read whom each one is shared with.
// Turning it off also works while disconnected: the guard outlives that, and
// would refuse a folder whose sharing is hidden.
func (s *Service) SetGoogleGuard(ctx context.Context, tenantID string, on bool) error {
	src, err := GetSource(ctx, tenantID)
	if err != nil {
		return err
	}
	if src == nil || (on && !src.Enabled) {
		return ErrNotConnected
	}
	if on {
		client, err := s.sourceClient(*src)
		if err != nil {
			return err
		}
		folder, err := client.folder(ctx, src.FolderID)
		if err != nil {
			return err
		}
		if err := sharingVisible(folder, s.now()); err != nil {
			return err
		}
	}
	return db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var held models.DriveKnowledgeSource
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Take(&held, "tenant_id = ?", tenantID).Error; err != nil {
			return err
		}
		if held.Enabled != src.Enabled || held.FolderID != src.FolderID || (on && !bytes.Equal(held.CredentialsEncrypted, src.CredentialsEncrypted)) {
			return ErrNotConnected // reconnected or disconnected meanwhile
		}
		if held.GoogleGuard == on {
			return nil
		}
		// Dropping the lease stops a worker that still lists by the old rule.
		if err := updateSource(tx, tenantID, map[string]any{
			"google_guard": on, "page_token": "", "next_check_at": nil, "lease_token": "", "lease_until": nil,
			"error": "", "error_count": 0,
		}); err != nil {
			return err
		}
		return forgetReaders(tx, tenantID)
	})
}
