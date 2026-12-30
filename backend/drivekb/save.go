package drivekb

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"log"
	"runtime/debug"
	"slices"
	"time"
	"unicode/utf8"

	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/conversationturn"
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
	saveLease = 2 * time.Minute
	// lateYes is how long after its time a draft can still be agreed to: a yes
	// sent before reaches the app once the turn on Zalo is collected and the bot
	// has read it.
	lateYes         = conversationturn.MaxAge + 2*time.Minute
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
		Where("id = ? AND tenant_id = ? AND user_id = ? AND status = ? AND expires_at > ?", draftID, tenantID, userID, models.NoteDraft, now.Add(-lateYes)).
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
	report(drafts.Where("status = ? AND expires_at < ?", models.NoteDraft, now.Add(-lateYes)).
		Updates(map[string]any{"status": models.NoteExpired, "content": "", "preview": "", "notice": "", "updated_at": now}).Error)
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
		tried := d.Attempts > 1
		if err := s.again(ctx, client, func() error {
			err := s.writeNote(ctx, client, writer, *src, *d, tried)
			tried = true
			return err
		}); err != nil {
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
		err := s.again(ctx, client, func() error {
			return addToFile(ctx, client, writer, src.FolderID, table.file, today, table.add, writer.replace)
		})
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
	switch later, err := s.loadSaved(ctx, *d); {
	case err != nil:
		return StepLoad, err
	case later != "":
		d.Skipped = append(d.Skipped, StepLoad+": "+later)
		return StepLoad, s.updateDraft(*d, map[string]any{"skipped": d.Skipped})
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

// writeNote puts the note on Google Drive, unless an earlier attempt did. tried
// says that there may have been one.
func (s *Service) writeNote(ctx context.Context, client, writer *driveClient, src models.DriveKnowledgeSource, d models.DriveNoteDraft, tried bool) error {
	if !d.IsNew {
		return replaceNote(ctx, client, writer, src, d, tried)
	}
	_, err := client.file(ctx, d.FileID, fileFields)
	missing := errors.Is(err, errNotFound)
	if err != nil && !missing {
		return err
	}
	if !missing {
		return nil
	}
	if err := stillAgreed(ctx, client, src, d, errFolderGone); err != nil {
		return err
	}
	if taken, err := nameTaken(ctx, client, src, d); err != nil || taken {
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

// replaceNote puts the text of d in place of the version it was made from.
func replaceNote(ctx context.Context, client, writer *driveClient, src models.DriveKnowledgeSource, d models.DriveNoteDraft, tried bool) error {
	look := func(as *driveClient) (written bool, err error) {
		now, err := as.file(ctx, d.FileID, fileFields)
		switch {
		case errors.Is(err, errNotFound), err == nil && now.Trashed:
			return false, refuseNote("note_gone", "Ghi chú không còn trên Google Drive.")
		case err != nil:
			return false, err
		case now.MD5 == d.NewMD5, tried && now.MD5 != d.BaseMD5 && wroteBefore(ctx, client, d):
			return true, nil
		case now.MD5 != d.BaseMD5 || !slices.Contains(now.Parents, d.ParentID):
			return false, errNoteMoved
		}
		return false, nil
	}
	if written, err := look(client); err != nil || written {
		return err
	}
	if err := stillAgreed(ctx, client, src, d, errNoteMoved); err != nil {
		return err
	}
	// That took a while, and Google has no change "only if still so". This look
	// signs the writer in, so that nothing slow is left between it and the change.
	if written, err := look(writer); err != nil || written {
		return err
	}
	_, err := writer.replace(ctx, d.FileID, []byte(d.Content))
	return err
}

// wroteBefore looks in the history of a note for the text of d, after the
// version it was made from: an earlier attempt got through without an answer,
// and someone has edited the note since.
func wroteBefore(ctx context.Context, client *driveClient, d models.DriveNoteDraft) bool {
	held, err := client.revisions(ctx, d.FileID)
	if err != nil {
		log.Printf("[drivekb] tenant=%s save draft %s, history: %v", d.TenantID, d.ID, err)
		return false
	}
	base := len(held) - 1
	for base >= 0 && held[base] != d.BaseMD5 {
		base--
	}
	return base >= 0 && slices.Contains(held[base+1:], d.NewMD5)
}

var (
	errNoteMoved  = refuseNote("note_changed", "Ghi chú đã được sửa hoặc chuyển chỗ trên Google Drive sau khi soạn.")
	errFolderGone = refuseNote("folder_gone", "Thư mục để đặt ghi chú không còn trong kho.")
	// errRightsChanged: the person would agree to other readers than they saw.
	errRightsChanged = refuseNote("rights_changed", "Thẻ quyền của ghi chú vừa được đổi người đọc trong app sau khi soạn.")
	errArchived      = refuseNote("folder_archived", "Thư mục của ghi chú đã được chuyển vào lưu trữ.")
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
		return errRightsChanged
	}
	return nil
}

// inVault follows a folder up to the connected one, as Google Drive has it now:
// what the last check listed may have been moved out since, or into the archive
// (errArchived), where nothing is written any more.
func inVault(ctx context.Context, client *driveClient, rootID, folderID string) (bool, error) {
	var why error
	for level, depth := []string{folderID}, 0; len(level) > 0 && depth < maxVaultDepth; depth++ {
		if slices.Contains(level, rootID) {
			return true, nil
		}
		var above []string
		for _, id := range level {
			f, err := client.file(ctx, id, fileFields)
			switch {
			case errors.Is(err, errNotFound), err == nil && f.Trashed:
			case err != nil:
				return false, err
			case archived(f.Name):
				why = errArchived
			default:
				above = append(above, f.Parents...)
			}
		}
		level = above
	}
	return false, why
}

// listedLate is how much later than it was made a new file may still show up in
// what Google lists.
const listedLate = 10 * time.Minute

// nameTaken looks for another note with the name of d, in its folder now and
// elsewhere in the vault as of the last check, or made by the app since.
func nameTaken(ctx context.Context, client *driveClient, src models.DriveKnowledgeSource, d models.DriveNoteDraft) (bool, error) {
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
	// Once a check has seen a file, or should have, only the ledger counts: it
	// may have been renamed or deleted since it was made.
	listed := db.DB.Model(&models.DriveKnowledgeFile{}).Select("file_id").Where("tenant_id = ?", d.TenantID)
	made := db.DB.WithContext(ctx).Model(&models.DriveNoteDraft{}).
		Where("tenant_id = ? AND folder_id = ? AND is_new = ? AND file_id <> ? AND file_id NOT IN (?)", d.TenantID, d.FolderID, true, d.FileID, listed).
		Where("(status = ? OR (status = ? AND JSON_CONTAINS(done, JSON_QUOTE(?))))", models.NoteSaved, models.NoteSaving, StepNote)
	if src.CheckedAt != nil {
		made = made.Where("updated_at > ?", src.CheckedAt.Add(-listedLate))
	}
	var since []string
	if err := made.Pluck("name", &since).Error; err != nil {
		return false, err
	}
	names = append(names, since...)
	key := noteKey(d.Name)
	return slices.ContainsFunc(names, func(name string) bool { return noteKey(name) == key }), nil
}

// addToFile changes one of the vault's own files by the text it has right now.
// The writer signs in first: nothing slow may come between reading and changing.
func addToFile(ctx context.Context, client, writer *driveClient, rootID, name, day string, add func(text string) (string, error),
	replace func(context.Context, string, []byte) (driveFile, error)) error {
	if _, err := writer.accessToken(ctx); err != nil {
		return err
	}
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
	// Letters without a mark at the front, two bytes each, are valid UTF-8 too.
	if !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		return refuseNote("not_text", "File %s không ở dạng văn bản UTF-8.", name)
	}
	text, err := add(string(data))
	if err != nil || text == string(data) {
		return err
	}
	_, err = replace(ctx, f.ID, []byte(touchUpdated(text, day)))
	return err
}

// loadSaved brings the saved note alone into what the bots search, so that it
// can be asked about at once and a right that was taken away ends at once. The
// other changed notes wait for their hour, as the admin has set. later says why
// this one waits for the sync too.
func (s *Service) loadSaved(ctx context.Context, d models.DriveNoteDraft) (later string, err error) {
	ctx, src, release, ok := s.hold(ctx, d.TenantID)
	if !ok {
		return "", errBusy
	}
	defer release()
	if !src.Enabled || src.FolderID != d.FolderID {
		return "", refuseNote("drive_off", "Kho Google Drive đã ngắt kết nối hoặc đổi sang thư mục khác.")
	}
	client, err := s.sourceClient(src)
	if err != nil {
		return "", err
	}
	f, err := client.file(ctx, d.FileID, sharingFields)
	if errors.Is(err, errNotFound) && d.IsNew {
		// The rights of the folder may take a moment to reach a new file.
		return "", coded(ErrUnavailable, err)
	}
	if err != nil {
		return "", err
	}
	ledger, err := loadLedger(ctx, d.TenantID)
	if err != nil {
		return "", err
	}
	folders := map[string]string{src.FolderID: ""}
	for id, known := range ledger {
		if known.IsFolder && known.RemovedAt == nil {
			folders[id] = known.Path
		}
	}
	parent, inVault := knownParent(f, folders)
	if !inVault || f.Trashed || !f.isNote() {
		return "", refuseNote("note_gone", "Ghi chú không còn trong kho.")
	}
	found := entry{driveFile: f, parent: parent, path: joinPath(folders[parent], f.Name)}
	if src.GoogleGuard {
		found.readers = googleReaders(f.Permissions, s.now())
	}
	if err := s.guarded(ctx, src, func(tx *gorm.DB) error {
		return saveEntries(tx, src, ledger, []entry{found}, s.now())
	}); err != nil {
		return "", err
	}
	row := func() (r models.DriveKnowledgeFile, err error) {
		err = db.DB.WithContext(ctx).Take(&r, "tenant_id = ? AND file_id = ?", d.TenantID, d.FileID).Error
		return r, err
	}
	note, err := row()
	if err != nil {
		return "", err
	}
	tags, err := fetchTags(ctx, client, note)
	if err != nil {
		return "", err
	}
	if err := s.saveTags(ctx, src, note, tags); err != nil {
		return "", err
	}
	rights, err := ListRights(ctx, db.DB, d.TenantID)
	if err != nil {
		return "", err
	}
	if !overlaps(tags.Access, RightTags(rights)) || tooLarge(note, src.MaxFileKB) {
		return "", nil // open to nobody: there is nothing to search
	}
	if note, err = row(); err != nil {
		return "", err
	}
	if err := s.loadFile(ctx, src, client, note); err != nil {
		// Kept with the note like any other load that failed: the next run of
		// the sync tries again.
		return reason(err), s.fileFailed(ctx, src, note, err)
	}
	return "", nil
}

func (s *Service) finished(d *models.DriveNoteDraft, step string) error {
	d.Done = append(d.Done, step)
	return s.updateDraft(*d, map[string]any{"done": d.Done})
}

func (s *Service) settle(d models.DriveNoteDraft, status, code string) {
	_ = s.updateDraft(d, map[string]any{
		"status": status, "error": code, "skipped": d.Skipped, "content": "", "preview": "", "notice": "", "next_try_at": nil,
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
