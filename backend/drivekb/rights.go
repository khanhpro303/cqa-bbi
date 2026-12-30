package drivekb

import (
	"context"
	"slices"

	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/knowledge"
)

// Reader is who a passage would be shown to. The zero value reads nothing.
type Reader struct {
	// Customer is anyone who is not staff, or a chat where one is present.
	Customer bool
	// Staff is an active, whitelisted staff member, or a member of the
	// company in the app.
	Staff bool
	// Department is the staff member's InternalWorkStaffProfile.Department.
	Department string
	// Google is the Google account the staff member linked. GoogleUnlinked
	// says that they have none, which skips the Google guard: leave both empty
	// when it is not known.
	Google         *GoogleAccount
	GoogleUnlinked bool
	// Manager is an owner or admin, who connects the folder and sees the names
	// of all that is in it. It opens no note: it only counts for the files
	// that carry no access tag (canTake).
	Manager bool
}

// Readable returns the access tags whose documents r may read.
func Readable(rights []models.KnowledgeAccessTag, r Reader) []string {
	department := knowledge.NormalizeTag(r.Department)
	var tags []string
	for _, right := range rights {
		ok := false
		switch right.Audience {
		case models.AccessExternal:
			ok = r.Customer || r.Staff
		case models.AccessInternal:
			ok = r.Staff && !r.Customer
		case models.AccessDepartment:
			ok = r.Staff && !r.Customer && department != "" && slices.Contains(right.Departments, department)
		}
		if ok {
			tags = append(tags, right.Tag)
		}
	}
	return tags
}

// Rules decide who may read the notes of one tenant. Every reader must go
// through CanRead; there is no other way to ask.
//
// Tags come first and are the wider layer. The Google guard can only take
// readers away: a staff member who linked a Google account also needs the note
// to be shared with that account on Google Drive. Notes written for customers
// are open anyway, so they are not checked.
type Rules struct {
	Tags        []models.KnowledgeAccessTag
	GoogleGuard bool
}

// CanRead reports whether r may read f now.
func (rules Rules) CanRead(f models.DriveKnowledgeFile, r Reader) bool {
	if !IsLive(f, Readable(rules.Tags, r)) {
		return false
	}
	if !rules.Guards(f) {
		return true
	}
	return r.GoogleUnlinked || (r.Google != nil && r.Google.sharedWith(f.GoogleReaders))
}

// anyStaff reads only what everyone who works here may, whatever their
// department and Google account.
var anyStaff = Reader{Staff: true, Google: &GoogleAccount{}}

// OpenToStaff keeps a staff member to the notes that everyone who works here
// may read, whatever else is theirs, and anyone else to none: for a chat whose
// text colleagues may read, or a person of whom only that they are staff is
// known.
func OpenToStaff(asker Asker) Asker {
	return func(tx *gorm.DB) (Reader, error) {
		r, err := asker(tx)
		if err != nil || !r.Staff || r.Customer {
			return Reader{}, err
		}
		return anyStaff, nil
	}
}

// openToStaff reports whether everyone who works here may read f now.
func (rules Rules) openToStaff(f models.DriveKnowledgeFile) bool {
	return rules.CanRead(f, anyStaff)
}

// Guards reports whether the Google guard decides on f after the tags.
func (rules Rules) Guards(f models.DriveKnowledgeFile) bool {
	return rules.GoogleGuard && IsLive(f, RightTags(rules.Tags)) && !overlaps(f.LiveTags, Readable(rules.Tags, Reader{Customer: true}))
}

// IsLive reports whether f is loaded and open under one of tags. It is a state
// of the note, not a permission: see Rules.CanRead.
func IsLive(f models.DriveKnowledgeFile, tags []string) bool {
	if f.IsFolder || f.RemovedAt != nil || f.LoadedMD5 == "" || f.TagsMD5 != f.MD5 {
		return false
	}
	return overlaps(f.LiveTags, tags)
}

func overlaps(a, b []string) bool {
	return slices.ContainsFunc(a, func(tag string) bool { return slices.Contains(b, tag) })
}

func intersect(a, b []string) []string {
	out := []string{}
	for _, tag := range a {
		if slices.Contains(b, tag) {
			out = append(out, tag)
		}
	}
	return out
}

// ListRights returns the rights table of a tenant.
func ListRights(ctx context.Context, database *gorm.DB, tenantID string) ([]models.KnowledgeAccessTag, error) {
	var rows []models.KnowledgeAccessTag
	err := database.WithContext(ctx).Where("tenant_id = ?", tenantID).Order("tag").Find(&rows).Error
	return rows, err
}

// RightTags lists the tags the rights table knows.
func RightTags(rights []models.KnowledgeAccessTag) []string {
	tags := make([]string, len(rights))
	for i, r := range rights {
		tags[i] = r.Tag
	}
	return tags
}

// File states shown on the Drive tab.
const (
	StateNoTag      = "no_tag"
	StateBadTag     = "bad_tag"
	StateUnknownTag = "unknown_tag"
	StateTooLarge   = "too_large"
	StateFailed     = "failed"
	StateWaiting    = "waiting"
	StateReady      = "ready"
	StateRemoved    = "removed"
)

func tooLarge(f models.DriveKnowledgeFile, maxFileKB int) bool {
	return f.SizeBytes > int64(maxFileKB)<<10
}

// FileState says what the bot can do with a note, and why not when it can't.
func FileState(f models.DriveKnowledgeFile, known []string, maxFileKB int) string {
	switch {
	case f.RemovedAt != nil:
		return StateRemoved
	case f.TagsMD5 != f.MD5:
		if f.Error != "" {
			return StateFailed
		}
		return StateWaiting
	case f.TagError != "":
		return StateBadTag
	case len(f.AccessTags) == 0:
		return StateNoTag
	case !overlaps(f.AccessTags, known):
		return StateUnknownTag
	case f.LoadedMD5 == f.MD5:
		return StateReady
	case tooLarge(f, maxFileKB):
		return StateTooLarge
	case f.Error != "":
		return StateFailed
	default:
		return StateWaiting
	}
}
