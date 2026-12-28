package drivekb

import (
	"context"
	"errors"
	"slices"
	"sync/atomic"
	"time"

	"golang.org/x/sync/errgroup"
	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
)

const (
	// maxNoteBytes is the largest note ever read, whatever the setting says.
	maxNoteBytes = 5 << 20
	// tagReaders bounds the parallel tag reads of one tenant.
	tagReaders = 4
)

// entry is one folder or note found under the root folder.
type entry struct {
	driveFile
	parent string
	path   string
	// readers is set only by a listing that asked for the sharing.
	readers *models.KnowledgeTagList
}

// check brings the ledger up to date: which notes exist, and their tags.
// It downloads no content beyond the top of changed notes.
func (s *Service) check(ctx context.Context, src *models.DriveKnowledgeSource, client *driveClient) error {
	// The start counts as the time of the check, so that a request made
	// while it runs is not taken for answered.
	started := s.now()
	// Google does not say reliably which notes a changed sharing touches, so
	// the guard lists the folder every time.
	complete := src.PageToken == "" || s.reconcileDue(*src) || src.GoogleGuard
	if !complete {
		var err error
		complete, err = s.applyChanges(ctx, src, client)
		if errors.Is(err, errBadRequest) {
			complete, err = true, nil
		}
		if err != nil {
			return err
		}
	}
	if complete {
		err := s.applyListing(ctx, src, client)
		if errors.Is(err, errTrashed) {
			// Google confirms the deletion, so unlike an outage it closes the
			// notes. Without a bookmark the next check lists the folder again,
			// which brings them back once it is restored.
			if hideErr := s.guarded(ctx, *src, func(tx *gorm.DB) error {
				if err := markRemoved(tx, src.TenantID, s.now(), "removed_at IS NULL"); err != nil {
					return err
				}
				return updateSource(tx, src.TenantID, map[string]any{"page_token": ""})
			}); hideErr != nil {
				return hideErr
			}
		}
		if err != nil {
			return err
		}
	}
	if err := s.readTags(ctx, *src, client); err != nil {
		return err
	}
	if err := s.readDepartments(ctx, *src, client); err != nil {
		return err
	}
	if err := s.saveSource(ctx, *src, map[string]any{
		"checked_at": started, "next_check_at": nil, "error": "", "error_count": 0,
	}); err != nil {
		return err
	}
	src.CheckedAt, src.Error, src.ErrorCount = &started, "", 0
	return nil
}

// applyListing lists the whole folder (names only) and matches the ledger
// to it. The bookmark is taken first, so a change made while listing is seen
// again by the next check.
func (s *Service) applyListing(ctx context.Context, src *models.DriveKnowledgeSource, client *driveClient) error {
	root, err := client.folder(ctx, src.FolderID)
	if err != nil {
		return err
	}
	token, err := client.startPageToken(ctx, root.DriveID)
	if err != nil {
		return err
	}
	entries, err := walk(ctx, client, src.FolderID, src.GoogleGuard, s.now())
	if err != nil {
		return err
	}
	ledger, err := loadLedger(ctx, src.TenantID)
	if err != nil {
		return err
	}
	now := s.now()
	seen := make(map[string]bool, len(entries))
	for _, e := range entries {
		seen[e.ID] = true
	}
	var missing []string
	for id, f := range ledger {
		if f.RemovedAt == nil && !seen[id] {
			missing = append(missing, id)
		}
	}
	name := truncateRunes(root.Name, 255)
	err = s.guarded(ctx, *src, func(tx *gorm.DB) error {
		if err := saveEntries(tx, *src, ledger, entries, now); err != nil {
			return err
		}
		if err := markMissing(tx, src.TenantID, missing, now); err != nil {
			return err
		}
		return updateSource(tx, src.TenantID, map[string]any{
			"page_token": token, "reconciled_at": now, "shared_drive_id": root.DriveID, "folder_name": name,
		})
	})
	if err != nil {
		return err
	}
	src.PageToken, src.ReconciledAt, src.SharedDriveID, src.FolderName = token, &now, root.DriveID, name
	return nil
}

// walk lists the folder level by level and keeps folders and notes, on request
// with whom the notes are shared.
func walk(ctx context.Context, client *driveClient, rootID string, sharing bool, now time.Time) ([]entry, error) {
	paths := map[string]string{rootID: ""}
	var out []entry
	for level := []string{rootID}; len(level) > 0; {
		files, err := client.children(ctx, level, sharing)
		if err != nil {
			return nil, err
		}
		level = nil
		for _, f := range files {
			if _, again := paths[f.ID]; again || f.Trashed || f.hidden() || !(f.isFolder() || f.isNote()) {
				continue
			}
			parent, ok := knownParent(f, paths)
			if !ok {
				continue
			}
			path := joinPath(paths[parent], f.Name)
			paths[f.ID] = path
			found := entry{driveFile: f, parent: parent, path: path}
			if f.isFolder() {
				level = append(level, f.ID)
			} else if sharing {
				found.readers = googleReaders(f.Permissions, now)
			}
			out = append(out, found)
		}
	}
	return out, nil
}

func knownParent(f driveFile, folders map[string]string) (string, bool) {
	for _, id := range f.Parents {
		if _, ok := folders[id]; ok {
			return id, true
		}
	}
	return "", false
}

func joinPath(parent, name string) string {
	if parent == "" {
		return name
	}
	return parent + "/" + name
}

// applyChanges asks Google what changed since the bookmark. needListing is
// true when a folder changed: its notes may have come, gone or moved without
// being named, so the folder is listed again.
func (s *Service) applyChanges(ctx context.Context, src *models.DriveKnowledgeSource, client *driveClient) (needListing bool, err error) {
	changes, token, err := client.changes(ctx, src.SharedDriveID, src.PageToken)
	if err != nil {
		return false, err
	}
	if len(changes) == 0 {
		if token == src.PageToken {
			return false, nil
		}
		src.PageToken = token
		return false, s.saveSource(ctx, *src, map[string]any{"page_token": token})
	}
	ledger, err := loadLedger(ctx, src.TenantID)
	if err != nil {
		return false, err
	}
	folders := map[string]string{src.FolderID: ""}
	for id, f := range ledger {
		if f.IsFolder && f.RemovedAt == nil {
			folders[id] = f.Path
		}
	}
	latest := make(map[string]driveChange, len(changes))
	for _, c := range changes {
		latest[c.FileID] = c
	}
	var entries []entry
	var gone []string
	for id, c := range latest {
		known, inLedger := ledger[id]
		inLedger = inLedger && known.RemovedAt == nil
		deleted := c.Removed || c.File == nil || c.File.Trashed
		if id == src.FolderID {
			if deleted || truncateRunes(c.File.Name, 255) != src.FolderName {
				return true, nil
			}
			continue
		}
		if inLedger && known.IsFolder {
			if deleted || truncateRunes(c.File.Name, 512) != known.Name || !slices.Contains(c.File.Parents, known.ParentID) {
				return true, nil
			}
			continue
		}
		if deleted {
			if inLedger {
				gone = append(gone, id)
			}
			continue
		}
		parent, inScope := knownParent(*c.File, folders)
		inScope = inScope && !c.File.hidden()
		switch {
		case inScope && c.File.isFolder():
			return true, nil
		case inScope && c.File.isNote():
			entries = append(entries, entry{driveFile: *c.File, parent: parent, path: joinPath(folders[parent], c.File.Name)})
		case inLedger:
			gone = append(gone, id)
		}
	}
	now := s.now()
	err = s.guarded(ctx, *src, func(tx *gorm.DB) error {
		if err := saveEntries(tx, *src, ledger, entries, now); err != nil {
			return err
		}
		if err := markMissing(tx, src.TenantID, gone, now); err != nil {
			return err
		}
		return updateSource(tx, src.TenantID, map[string]any{"page_token": token})
	})
	if err == nil {
		src.PageToken = token
	}
	return false, err
}

func loadLedger(ctx context.Context, tenantID string) (map[string]models.DriveKnowledgeFile, error) {
	var rows []models.DriveKnowledgeFile
	if err := db.DB.WithContext(ctx).Where("tenant_id = ?", tenantID).Find(&rows).Error; err != nil {
		return nil, err
	}
	ledger := make(map[string]models.DriveKnowledgeFile, len(rows))
	for _, f := range rows {
		ledger[f.FileID] = f
	}
	return ledger, nil
}

// saveEntries writes only what differs from the ledger. A changed checksum
// hides the note until its tags are read again (CanRead).
func saveEntries(tx *gorm.DB, src models.DriveKnowledgeSource, ledger map[string]models.DriveKnowledgeFile, entries []entry, now time.Time) error {
	var added []models.DriveKnowledgeFile
	for _, e := range entries {
		name := truncateRunes(e.Name, 512)
		old, exists := ledger[e.ID]
		if !exists {
			added = append(added, models.DriveKnowledgeFile{
				TenantID: src.TenantID, FileID: e.ID, ParentID: e.parent, IsFolder: e.isFolder(), Name: name, Path: e.path,
				SizeBytes: e.sizeBytes(), MD5: e.MD5, ModifiedAt: orNow(e.ModifiedTime, now),
				GoogleReaders: e.readers,
			})
			continue
		}
		readers := e.readers
		if old.LoadedMD5 != "" && old.LoadedMD5 != e.MD5 {
			// As with tags, whoever is added now must not read the old text.
			readers = narrowReaders(old.GoogleReaders, readers)
		}
		sameReaders := !src.GoogleGuard || equalReaders(old.GoogleReaders, readers)
		if sameReaders && old.RemovedAt == nil && old.ParentID == e.parent && old.Name == name && old.Path == e.path && old.MD5 == e.MD5 &&
			old.SizeBytes == e.sizeBytes() && old.ModifiedAt.Equal(e.ModifiedTime) {
			continue
		}
		values := map[string]any{
			"parent_id": e.parent, "name": name, "path": e.path, "size_bytes": e.sizeBytes(), "md5": e.MD5,
			"modified_at": orNow(e.ModifiedTime, now), "removed_at": nil,
		}
		if !sameReaders {
			values["google_readers"] = readers
		}
		if old.Name != name {
			values["index_key"] = "" // the name is part of what is searched
		}
		if old.MD5 != e.MD5 {
			values["error"], values["retry_at"], values["retry_count"] = "", nil, 0
		}
		if err := tx.Model(&models.DriveKnowledgeFile{}).Where("tenant_id = ? AND file_id = ?", src.TenantID, e.ID).
			Updates(values).Error; err != nil {
			return err
		}
	}
	if len(added) == 0 {
		return nil
	}
	return tx.CreateInBatches(&added, 200).Error
}

func orNow(t, now time.Time) time.Time {
	if t.IsZero() {
		return now
	}
	return t
}

func markMissing(tx *gorm.DB, tenantID string, ids []string, now time.Time) error {
	for len(ids) > 0 {
		n := min(len(ids), 500)
		if err := markRemoved(tx, tenantID, now, "file_id IN ? AND removed_at IS NULL", ids[:n]); err != nil {
			return err
		}
		ids = ids[n:]
	}
	return nil
}

// readTags reads the front matter of every note whose current version was
// not read yet.
func (s *Service) readTags(ctx context.Context, src models.DriveKnowledgeSource, client *driveClient) error {
	var files []models.DriveKnowledgeFile
	if err := db.DB.WithContext(ctx).
		Where("tenant_id = ? AND is_folder = ? AND removed_at IS NULL AND tags_md5 <> md5", src.TenantID, false).
		Where("retry_at IS NULL OR retry_at <= ?", s.now()).Find(&files).Error; err != nil {
		return err
	}
	group, ctx := errgroup.WithContext(ctx)
	group.SetLimit(tagReaders)
	var unexplained atomic.Int32
	for _, f := range files {
		group.Go(func() error {
			tags, err := fetchTags(ctx, client, f)
			if errors.Is(err, errUnexplained) && unexplained.Add(1) >= giveUpAfter {
				return err // this is not about one file
			}
			if err != nil {
				return s.fileFailed(ctx, src, f, err)
			}
			return s.saveTags(ctx, src, f, tags)
		})
	}
	return group.Wait()
}

// fetchTags reads the top of a note, and makes sure that it belongs to the
// version in the ledger: tags of another version could open or close the
// wrong text.
func fetchTags(ctx context.Context, client *driveClient, f models.DriveKnowledgeFile) (noteTags, error) {
	data, err := client.content(ctx, f.FileID, frontMatterHead, maxNoteBytes)
	if err != nil {
		return noteTags{}, err
	}
	front, _, closed := splitFrontMatter(data)
	if !closed && f.SizeBytes > int64(len(data)) && f.SizeBytes <= maxNoteBytes {
		if data, err = client.content(ctx, f.FileID, 0, maxNoteBytes); err != nil {
			return noteTags{}, err
		}
		front, _, closed = splitFrontMatter(data)
	}
	version := checksum(data)
	if f.SizeBytes > int64(len(data)) {
		// Only a part was read: ask which version it came from.
		current, err := client.file(ctx, f.FileID, fileFields)
		if err != nil {
			return noteTags{}, err
		}
		version = current.MD5
	}
	if version != f.MD5 {
		return noteTags{}, errVersionChanged
	}
	switch {
	case !closed:
		return noteTags{Err: tagErrFrontMatter}, nil
	case front == nil:
		return noteTags{}, nil
	}
	return parseTags(front), nil
}

// saveTags applies a lost access tag at once. A gained one is only recorded:
// it goes live when that version of the note is loaded. A note that grew
// over the size limit never gets loaded, so its old text is closed.
func (s *Service) saveTags(ctx context.Context, src models.DriveKnowledgeSource, f models.DriveKnowledgeFile, tags noteTags) error {
	live := intersect(f.LiveTags, tags.Access)
	switch {
	case f.LoadedMD5 == f.MD5:
		// An edit was undone: this very version is still loaded.
		live = tags.Access
	case tooLarge(f, src.MaxFileKB):
		live = nil
	}
	return s.guarded(ctx, src, func(tx *gorm.DB) error {
		return tx.Model(&models.DriveKnowledgeFile{}).
			Where("tenant_id = ? AND file_id = ? AND md5 = ?", f.TenantID, f.FileID, f.MD5).
			Updates(map[string]any{
				"tags_md5": f.MD5, "access_tags": models.KnowledgeTagList(tags.Access), "topic_tags": models.KnowledgeTagList(tags.Topics),
				"tag_error": tags.Err, "live_tags": models.KnowledgeTagList(live),
				"error": "", "retry_at": nil, "retry_count": 0,
			}).Error
	})
}

// fileFailed records a problem with one note and lets the others continue.
// A problem with the connection is returned, to stop the run.
func (s *Service) fileFailed(ctx context.Context, src models.DriveKnowledgeSource, f models.DriveKnowledgeFile, cause error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	code := CodeOf(cause)
	switch {
	case errors.Is(cause, errNotFound):
		code = ErrChanged // the change feed will say what happened to it
	case errors.Is(cause, errUnexplained): // of this file, after several tries
	case code == ErrForbidden, code == ErrTooLarge, code == ErrChanged, code == ErrEmbedding, code == ErrVectorStore:
	default:
		return cause
	}
	return s.guarded(ctx, src, func(tx *gorm.DB) error {
		return tx.Model(&models.DriveKnowledgeFile{}).
			Where("tenant_id = ? AND file_id = ? AND md5 = ?", f.TenantID, f.FileID, f.MD5).
			Updates(map[string]any{"error": code, "retry_at": s.now().Add(backoff(f.RetryCount)), "retry_count": f.RetryCount + 1}).Error
	})
}
