package drivekb

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"runtime/debug"
	"slices"
	"time"

	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
)

// Saving a confirmed draft: the note, its lines in the vault's own files, then
// the copy that the bots search. Each step looks at what is on Google Drive
// first, so doing one again changes nothing. What Google does not let through
// now is tried again later, without the person.

// The steps of a save, as in DriveNoteDraft.Done and Skipped.
const (
	StepNote  = "note"
	StepIndex = "index"
	StepMap   = "map"
	StepLog   = "log"
	StepLoad  = "load"
)

const (
	saveRun = 90 * time.Second
	// saveLease is how long a run has a draft to itself.
	saveLease       = 2 * time.Minute
	maxSaveAttempts = 8
	vaultLockWait   = 30 * time.Second
	maxVaultDepth   = 30
	keepDrafts      = 30 * 24 * time.Hour
)

var errBusy = errors.New("another change to this vault is running")

// SaveDraft saves a draft its person agreed to and waits up to wait for it.
// What it returns may still be models.NoteSaving: the server goes on. A draft
// that was settled before comes back as it is.
func (s *Service) SaveDraft(ctx context.Context, tenantID, userID, draftID string, wait time.Duration) (models.DriveNoteDraft, error) {
	now := s.now()
	claim := db.DB.WithContext(ctx).Model(&models.DriveNoteDraft{}).
		Where("id = ? AND tenant_id = ? AND user_id = ? AND status = ? AND expires_at > ?", draftID, tenantID, userID, models.NoteDraft, now).
		Updates(map[string]any{"status": models.NoteSaving, "confirmed_at": now, "attempts": 1, "next_try_at": now.Add(saveLease), "updated_at": now})
	if claim.Error != nil {
		return models.DriveNoteDraft{}, claim.Error
	}
	if claim.RowsAffected == 1 {
		done := make(chan struct{})
		go func() {
			defer close(done)
			s.saveNow(context.WithoutCancel(ctx), draftID)
		}()
		timer := time.NewTimer(wait)
		defer timer.Stop()
		select {
		case <-done:
		case <-timer.C:
		case <-ctx.Done():
		}
	}
	return GetDraft(context.WithoutCancel(ctx), tenantID, userID, draftID)
}

// settleDrafts goes on with saves that were interrupted, and drops drafts that
// nobody agreed to.
func (s *Service) settleDrafts(ctx context.Context) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		s.settleDue(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (s *Service) settleDue(ctx context.Context) {
	now, drafts := s.now(), db.DB.WithContext(ctx).Model(&models.DriveNoteDraft{}).Session(&gorm.Session{})
	report := func(err error) {
		if err != nil && ctx.Err() == nil {
			log.Printf("[drivekb] note drafts: %v", err)
		}
	}
	report(drafts.Where("status = ? AND expires_at < ?", models.NoteDraft, now).
		Updates(map[string]any{"status": models.NoteExpired, "content": "", "preview": "", "updated_at": now}).Error)
	// Saved ones stay: they tell who had a note written (wroteNote).
	report(db.DB.WithContext(ctx).Where("status IN ? AND updated_at < ?",
		[]string{models.NoteReplaced, models.NoteExpired, models.NoteFailed}, now.Add(-keepDrafts)).Delete(&models.DriveNoteDraft{}).Error)
	var due []models.DriveNoteDraft
	report(drafts.Select("id", "attempts").Where("status = ? AND next_try_at <= ?", models.NoteSaving, now).Order("confirmed_at").Limit(20).Find(&due).Error)
	for _, d := range due {
		claim := drafts.Where("id = ? AND status = ? AND attempts = ?", d.ID, models.NoteSaving, d.Attempts).
			Updates(map[string]any{"attempts": d.Attempts + 1, "next_try_at": s.now().Add(saveLease)})
		if claim.Error == nil && claim.RowsAffected == 1 {
			s.saveNow(ctx, d.ID)
		}
		report(claim.Error)
	}
}

// saveNow does what is left of a save that this process has claimed.
func (s *Service) saveNow(ctx context.Context, id string) {
	defer func() {
		// It runs on its own, where nothing else would catch this.
		if r := recover(); r != nil {
			log.Printf("[drivekb] save draft %s: panic: %v\n%s", id, r, debug.Stack())
		}
	}()
	ctx, cancel := context.WithTimeout(ctx, saveRun)
	defer cancel()
	var d models.DriveNoteDraft
	if err := db.DB.WithContext(ctx).Take(&d, "id = ? AND status = ?", id, models.NoteSaving).Error; err != nil {
		log.Printf("[drivekb] save draft %s: %v", id, err)
		return
	}
	if d.Attempts > maxSaveAttempts {
		s.giveUp(d, errors.New("the last attempt did not end"))
		return
	}
	step, err := s.save(ctx, &d)
	if err == nil {
		s.settle(d, models.NoteSaved, "")
		return
	}
	log.Printf("[drivekb] tenant=%s save draft %s, %s: %v", d.TenantID, d.ID, step, err)
	if !final(err) && d.Attempts < maxSaveAttempts {
		wait := min(time.Minute<<(d.Attempts-1), 30*time.Minute)
		s.updateDraft(d, map[string]any{"next_try_at": s.now().Add(wait)})
		return
	}
	s.giveUp(d, err)
}

// giveUp settles a save that err keeps from its end.
func (s *Service) giveUp(d models.DriveNoteDraft, err error) {
	if !d.HasDone(StepNote) {
		s.settle(d, models.NoteFailed, reason(err))
		return
	}
	for _, left := range []struct {
		step   string
		wanted bool
	}{{StepIndex, d.IndexLine != ""}, {StepMap, d.MapLine != ""}, {StepLog, true}, {StepLoad, true}} {
		if left.wanted && !d.HasDone(left.step) && d.WhySkipped(left.step) == "" {
			d.Skipped = append(d.Skipped, left.step+": "+reason(err))
		}
	}
	s.settle(d, models.NoteSaved, "")
}

// save does the steps that are left, and tells which one failed.
func (s *Service) save(ctx context.Context, d *models.DriveNoteDraft) (string, error) {
	written := d.HasDone(StepNote)
	failed := func(step string) string {
		if !written {
			return StepNote
		}
		return step
	}
	unlock, err := lockVault(ctx, d.TenantID)
	if err != nil {
		return failed(StepIndex), err
	}
	defer unlock()
	src, err := GetSource(ctx, d.TenantID)
	if err != nil {
		return failed(StepIndex), err
	}
	if src == nil || !src.Enabled || src.FolderID != d.FolderID {
		return failed(StepIndex), refuseNote("drive_off", "Kho Google Drive đã ngắt kết nối hoặc đổi sang thư mục khác.")
	}
	client, err := s.sourceClient(*src)
	if err != nil {
		return failed(StepIndex), err
	}
	writer := client.with(writeScope, nil)
	if !written {
		if err := s.again(ctx, client, func() error { return s.writeNote(ctx, client, writer, *src, *d) }); err != nil {
			return StepNote, err
		}
		if err := s.finished(d, StepNote); err != nil {
			return StepNote, err
		}
		s.logSave(*d, "knowledge.drive.note_saved", "")
	}
	day := s.now()
	if d.ConfirmedAt != nil {
		day = *d.ConfirmedAt
	}
	today := day.In(s.location(d.TenantID)).Format(time.DateOnly)
	name := linkName(d.Name)
	for _, table := range []struct {
		step, file string
		wanted     bool
		add        func(text string) (string, error)
	}{
		{StepIndex, VaultIndex, d.IndexLine != "", func(text string) (string, error) { return addUnder(text, d.IndexHeading, d.IndexLine, name) }},
		{StepMap, VaultMap, d.MapLine != "", func(text string) (string, error) { return addUnder(text, d.MapHeading, d.MapLine, name) }},
		{StepLog, vaultLog, true, func(text string) (string, error) { return addLog(text, today, logLine(*d, today)), nil }},
	} {
		if !table.wanted || d.HasDone(table.step) || d.WhySkipped(table.step) != "" {
			continue
		}
		err := s.again(ctx, client, func() error { return addToFile(ctx, client, writer, src.FolderID, table.file, today, table.add) })
		if err != nil && !final(err) {
			return table.step, err
		}
		if err != nil {
			// One file that cannot take its line must not keep the others from it.
			log.Printf("[drivekb] tenant=%s save draft %s, %s: %v", d.TenantID, d.ID, table.step, err)
			d.Skipped = append(d.Skipped, table.step+": "+reason(err))
			s.updateDraft(*d, map[string]any{"skipped": d.Skipped})
			continue
		}
		if err := s.finished(d, table.step); err != nil {
			return table.step, err
		}
	}
	if err := s.loadSaved(ctx, *d); err != nil {
		return StepLoad, err
	}
	return StepLoad, s.finished(d, StepLoad)
}

// again repeats a step a few times while Google is busy or someone else is
// writing: each time it starts from what is there then.
func (s *Service) again(ctx context.Context, client *driveClient, step func() error) error {
	for attempt := 0; ; attempt++ {
		err := step()
		if err == nil || final(err) || attempt == 2 {
			return err
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(client.retryDelay << attempt):
		}
	}
}

// final reports whether trying again later is of no use.
func final(err error) bool {
	var r *Refusal
	if errors.As(err, &r) || errors.Is(err, errNotFound) {
		return true
	}
	switch CodeOf(err) {
	case ErrCredentials, ErrFolder, ErrAPIDisabled, ErrForbidden, ErrTooLarge, ErrStorageFull, ErrFolderFull, ErrAuthor, ErrAuthorScope, ErrOAuthApp:
		return true
	}
	return false
}

// reason is the code kept with a draft.
func reason(err error) string {
	var r *Refusal
	switch {
	case errors.As(err, &r):
		return r.Code
	case errors.Is(err, errNotFound):
		return ErrForbidden
	}
	return CodeOf(err)
}

// writeNote puts the note on Google Drive, unless an earlier attempt did.
func (s *Service) writeNote(ctx context.Context, client, writer *driveClient, src models.DriveKnowledgeSource, d models.DriveNoteDraft) error {
	now, err := client.file(ctx, d.FileID, fileFields)
	missing := errors.Is(err, errNotFound)
	if err != nil && !missing {
		return err
	}
	if !d.IsNew {
		switch {
		case missing || now.Trashed:
			return refuseNote("note_gone", "Ghi chú không còn trên Google Drive.")
		case now.MD5 == d.NewMD5:
			return nil
		case now.MD5 != d.BaseMD5 || !slices.Contains(now.Parents, d.ParentID):
			return errNoteMoved
		}
		if err := stillAgreed(ctx, client, src, d, errNoteMoved); err != nil {
			return err
		}
		_, err := writer.replace(ctx, d.FileID, []byte(d.Content))
		return err
	}
	if !missing {
		return nil
	}
	if err := stillAgreed(ctx, client, src, d, errFolderGone); err != nil {
		return err
	}
	if taken, err := nameTaken(ctx, client, d); err != nil || taken {
		if taken {
			err = refuseNote("name_taken", "Kho vừa có một ghi chú khác cùng tên.")
		}
		return err
	}
	author, err := s.authorFor(ctx, src)
	if err != nil {
		return err
	}
	if author == nil {
		return refuseNote(ErrAuthor, "Tài khoản Google để tạo ghi chú mới không còn dùng được.")
	}
	maker, err := s.authorClient(client, *author)
	if err == nil {
		_, err = maker.create(ctx, d.FileID, d.ParentID, d.Name, []byte(d.Content))
	}
	switch {
	case errors.Is(err, errExists):
		return nil
	case CodeOf(err) == ErrAuthor:
		authorFailed(ctx, *author)
	}
	return err
}

var (
	errNoteMoved  = refuseNote("note_changed", "Ghi chú đã được sửa hoặc chuyển chỗ trên Google Drive sau khi soạn.")
	errFolderGone = refuseNote("folder_gone", "Thư mục để đặt ghi chú không còn trong kho.")
)

// stillAgreed holds a draft that is about to be written to what the person was
// shown: its folder is in the vault, else moved, and its tags open it to the
// same people.
func stillAgreed(ctx context.Context, client *driveClient, src models.DriveKnowledgeSource, d models.DriveNoteDraft, moved error) error {
	if ok, err := inVault(ctx, client, src.FolderID, d.ParentID); err != nil {
		return err
	} else if !ok {
		return moved
	}
	rules, _, err := rulesOf(db.DB.WithContext(ctx), d.TenantID)
	if err != nil {
		return err
	}
	if rightsSum(vaultView{rules: rules}.rightsOf(d.Tags)) != d.RightsMD5 {
		return refuseNote("rights_changed", "Thẻ quyền của ghi chú vừa được đổi người đọc trong app sau khi soạn.")
	}
	return nil
}

// inVault follows a folder up to the connected one, as Google Drive has it now:
// what the last check listed may have been moved out since.
func inVault(ctx context.Context, client *driveClient, rootID, folderID string) (bool, error) {
	for level, depth := []string{folderID}, 0; len(level) > 0 && depth < maxVaultDepth; depth++ {
		if slices.Contains(level, rootID) {
			return true, nil
		}
		var above []string
		for _, id := range level {
			f, err := client.file(ctx, id, fileFields)
			if errors.Is(err, errNotFound) {
				continue
			}
			if err != nil {
				return false, err
			}
			if !f.Trashed {
				above = append(above, f.Parents...)
			}
		}
		level = above
	}
	return false, nil
}

// nameTaken looks for another note with the name of d, in its folder now and
// elsewhere in the vault as of the last check.
func nameTaken(ctx context.Context, client *driveClient, d models.DriveNoteDraft) (bool, error) {
	files, err := client.children(ctx, []string{d.ParentID}, false)
	if err != nil {
		return false, err
	}
	var names []string
	if err := db.DB.WithContext(ctx).Model(&models.DriveKnowledgeFile{}).
		Where("tenant_id = ? AND is_folder = ? AND removed_at IS NULL AND file_id <> ?", d.TenantID, false, d.FileID).Pluck("name", &names).Error; err != nil {
		return false, err
	}
	for _, f := range files {
		if f.isNote() && f.ID != d.FileID {
			names = append(names, f.Name)
		}
	}
	key := noteKey(d.Name)
	return slices.ContainsFunc(names, func(name string) bool { return noteKey(name) == key }), nil
}

// addToFile changes one of the vault's own files by the text it has right now.
func addToFile(ctx context.Context, client, writer *driveClient, rootID, name, day string, add func(text string) (string, error)) error {
	files, err := ruleTexts(ctx, client, rootID)
	if err != nil {
		return err
	}
	f, ok := files[name]
	if !ok {
		return refuseNote("not_found", "Thư mục gốc của kho không có file %s.", name)
	}
	data, err := exactly(ctx, client, f)
	if err != nil {
		return err
	}
	text, err := add(string(data))
	if err != nil || text == string(data) {
		return err
	}
	_, err = writer.replace(ctx, f.ID, []byte(touchUpdated(text, day)))
	return err
}

// loadSaved brings the saved note alone into what the bots search, so that it
// can be asked about at once and a right that was taken away ends at once. The
// other changed notes wait for their hour, as the admin has set.
func (s *Service) loadSaved(ctx context.Context, d models.DriveNoteDraft) error {
	ctx, src, release, ok := s.hold(ctx, d.TenantID)
	if !ok {
		return errBusy
	}
	defer release()
	if !src.Enabled || src.FolderID != d.FolderID {
		return refuseNote("drive_off", "Kho Google Drive đã ngắt kết nối hoặc đổi sang thư mục khác.")
	}
	client, err := s.sourceClient(src)
	if err != nil {
		return err
	}
	f, err := client.file(ctx, d.FileID, sharingFields)
	if errors.Is(err, errNotFound) && d.IsNew {
		// The rights of the folder may take a moment to reach a new file.
		return coded(ErrUnavailable, err)
	}
	if err != nil {
		return err
	}
	ledger, err := loadLedger(ctx, d.TenantID)
	if err != nil {
		return err
	}
	folders := map[string]string{src.FolderID: ""}
	for id, known := range ledger {
		if known.IsFolder && known.RemovedAt == nil {
			folders[id] = known.Path
		}
	}
	parent, inVault := knownParent(f, folders)
	if !inVault || f.Trashed || !f.isNote() {
		return refuseNote("note_gone", "Ghi chú không còn trong kho.")
	}
	found := entry{driveFile: f, parent: parent, path: joinPath(folders[parent], f.Name)}
	if src.GoogleGuard {
		found.readers = googleReaders(f.Permissions, s.now())
	}
	if err := s.guarded(ctx, src, func(tx *gorm.DB) error {
		return saveEntries(tx, src, ledger, []entry{found}, s.now())
	}); err != nil {
		return err
	}
	row := func() (r models.DriveKnowledgeFile, err error) {
		err = db.DB.WithContext(ctx).Take(&r, "tenant_id = ? AND file_id = ?", d.TenantID, d.FileID).Error
		return r, err
	}
	note, err := row()
	if err != nil {
		return err
	}
	tags, err := fetchTags(ctx, client, note)
	if err != nil {
		return err
	}
	if err := s.saveTags(ctx, src, note, tags); err != nil {
		return err
	}
	rights, err := ListRights(ctx, db.DB, d.TenantID)
	if err != nil {
		return err
	}
	if !overlaps(tags.Access, RightTags(rights)) || tooLarge(note, src.MaxFileKB) {
		return nil // open to nobody: there is nothing to search
	}
	if note, err = row(); err != nil {
		return err
	}
	if err := s.loadFile(ctx, src, client, note); err != nil {
		// Kept with the note like any other load that failed: the next run of
		// the sync tries again.
		return s.fileFailed(ctx, src, note, err)
	}
	return nil
}

func (s *Service) finished(d *models.DriveNoteDraft, step string) error {
	d.Done = append(d.Done, step)
	return s.updateDraft(*d, map[string]any{"done": d.Done})
}

func (s *Service) settle(d models.DriveNoteDraft, status, code string) {
	_ = s.updateDraft(d, map[string]any{
		"status": status, "error": code, "skipped": d.Skipped, "content": "", "preview": "", "next_try_at": nil,
	})
	if status == models.NoteFailed {
		s.logSave(d, "knowledge.drive.note_failed", code)
	}
}

// updateDraft writes how far a save got, also when its time is over.
func (s *Service) updateDraft(d models.DriveNoteDraft, values map[string]any) error {
	values["updated_at"] = s.now()
	err := db.DB.Model(&models.DriveNoteDraft{}).Where("id = ? AND status = ?", d.ID, models.NoteSaving).Updates(values).Error
	if err != nil {
		log.Printf("[drivekb] save draft %s: %v", d.ID, err)
	}
	return err
}

func (s *Service) logSave(d models.DriveNoteDraft, action, code string) {
	// Whoever reads the activity log need not be a reader of the note: its name
	// is told only when everyone who works here may read it.
	path := ""
	if rules, _, err := rulesOf(db.DB.WithContext(context.Background()), d.TenantID); err != nil {
		log.Printf("[drivekb] save draft %s: %v", d.ID, err)
	} else if rules.openToStaff(models.DriveKnowledgeFile{LoadedMD5: d.NewMD5, LiveTags: d.Tags}) &&
		(d.IsNew || rules.openToStaff(models.DriveKnowledgeFile{LoadedMD5: d.BaseMD5, LiveTags: d.TagsBefore})) {
		path = d.Path
	}
	var email string
	if err := db.DB.Model(&models.User{}).Where("id = ?", d.UserID).Limit(1).Pluck("email", &email).Error; err != nil {
		log.Printf("[drivekb] save draft %s: %v", d.ID, err)
	}
	db.LogActivity(d.TenantID, d.UserID, email, action, "knowledge_drive", d.FileID, path, code, "")
}

// lockVault lets one save at a time change the vault's own files, across every
// app process: two at once would lose one of the lines.
func lockVault(ctx context.Context, tenantID string) (func(), error) {
	database, err := db.DB.DB()
	if err != nil {
		return nil, err
	}
	conn, err := database.Conn(ctx) // the lock belongs to its connection
	if err != nil {
		return nil, err
	}
	name := "cqa_vault_" + tenantID
	var got sql.NullInt64
	if err := conn.QueryRowContext(ctx, "SELECT GET_LOCK(?, ?)", name, int(vaultLockWait.Seconds())).Scan(&got); err != nil || got.Int64 != 1 {
		conn.Close()
		if err == nil {
			err = errBusy
		}
		return nil, err
	}
	return func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := conn.ExecContext(ctx, "SELECT RELEASE_LOCK(?)", name); err != nil {
			log.Printf("[drivekb] release lock: %v", err)
		}
		conn.Close()
	}, nil
}
