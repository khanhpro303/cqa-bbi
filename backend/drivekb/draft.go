package drivekb

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"math/big"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// A draft is what a member is shown before anything is written. Everything the
// vault's rules leave no choice about is checked here and not left to the
// model: who may read the note, its name and folder, what it links to.

const (
	// DraftTTL is a little longer than a confirm card lasts.
	DraftTTL = 35 * time.Minute

	maxDraftChars = 8000
	// maxZaloText is for all that the person is shown on Zalo, where a message
	// ends at 2,000. The bot has the rest.
	maxZaloText  = 1800
	maxNoteName  = 120
	maxWorkChars = 200
	maxVaultLine = 400
)

// VaultLine is a line for a table of contents, and the heading it goes under.
type VaultLine struct {
	Heading string `json:"heading"`
	Line    string `json:"line"`
}

// DraftRequest asks for a new note (Folder, Name, Content), a change to one
// (NoteID, Edits) or a change to a draft (DraftID and what differs).
type DraftRequest struct {
	Trainer
	// By is the trainer's name.
	By           string
	RulesVersion string

	DraftID string
	NoteID  string
	Folder  string
	Name    string
	Content string
	Edits   []Edit

	Work       string
	Index, Map *VaultLine

	// Turn is the turn on Zalo that asks, Show writes what its reply shows,
	// ShowLink what it shows for a draft on a page (Trainer.Page).
	Turn     string
	Show     func(Draft) string
	ShowLink func(Draft) string
}

// Draft is a draft with what the person must know before they agree.
type Draft struct {
	models.DriveNoteDraft
	// Before and After are the rights of the note, none when nobody reads it.
	Before, After []models.KnowledgeAccessTag
	// Wider says that someone gets to read it who could not before.
	Wider bool
	// Locked says that the person themselves will not be able to read it.
	Locked  bool
	LogLine string
	// onPage: Zalo itself must not take the yes to it.
	onPage bool
}

func needsApp(why string) error {
	return refuseNote("open_app", "%s Mở Hỏi CQA trong app hoặc Telegram rồi nhắn lại yêu cầu ở đó.", why)
}

// DraftNote checks a note that was asked for and keeps it until the person
// agrees. It replaces their older draft of the same note.
func (s *Service) DraftNote(ctx context.Context, tenantID string, req DraftRequest) (Draft, error) {
	v, err := s.viewFor(ctx, tenantID, req.Trainer)
	if err != nil {
		return Draft{}, err
	}
	client, err := s.sourceClient(v.src)
	if err != nil {
		return Draft{}, err
	}
	editable := askCanEdit(ctx, client, v.src)
	files, err := ruleTexts(ctx, client, v.src.FolderID)
	if err != nil {
		return Draft{}, err
	}
	if !<-editable {
		return Draft{}, refuseNote("read_only", "Tài khoản đang nối chỉ xem được thư mục nên không lưu được. Nhờ quản trị đổi quyền của tài khoản đó trên thư mục thành Người chỉnh sửa, xem ở Tài liệu chatbot › Google Drive.")
	}
	if _, ok := files[vaultRules]; !ok || req.RulesVersion != rulesVersion(files) {
		return Draft{}, refuseNote("read_rules_first", "Nguyên tắc của kho chưa được đọc hoặc vừa thay đổi. Gọi second_brain_read không tham số, làm theo bản mới rồi soạn lại với rules_version mới. rules còn phần sau thì đọc tiếp file=AGENTS tới trang cuối để có rules_version.")
	}

	d := models.DriveNoteDraft{TenantID: tenantID, UserID: req.UserID, FolderID: v.src.FolderID, IsNew: req.NoteID == ""}
	if req.DraftID != "" {
		if d, err = openDraft(ctx, v.src, req.Trainer, req.DraftID); err != nil {
			return Draft{}, err
		}
	}
	day := s.now().In(s.location(tenantID)).Format(time.DateOnly)
	base := "" // the text on Google Drive
	if d.IsNew {
		err = s.draftNew(v, &d, req)
	} else {
		base, err = s.draftEdit(ctx, client, v, &d, req)
	}
	if err != nil {
		return Draft{}, err
	}
	d.Content = touchUpdated(d.Content, day)
	d.NewMD5 = checksum([]byte(d.Content))
	out, err := v.checkDraft(&d, base)
	if err != nil {
		return Draft{}, err
	}

	if req.Work != "" {
		d.Work = oneLine(req.Work)
		if err := refuseUnseen("work", "", d.Work); err != nil {
			return Draft{}, err
		}
	}
	if d.Work == "" || utf8.RuneCountInString(d.Work) > maxWorkChars || strings.Contains(d.Work, "[[") {
		return Draft{}, refuseNote("work_invalid", "work phải nói việc đã làm trong một câu ngắn, tối đa %d ký tự, không có liên kết [[...]].", maxWorkChars)
	}
	d.By = truncateRunes(oneLine(req.By), 255)
	if err := s.draftLines(ctx, client, v, files, &d, req); err != nil {
		return Draft{}, err
	}
	if secretText.MatchString(d.Work + "\n" + d.IndexLine + "\n" + d.MapLine) {
		return Draft{}, errSecret
	}
	out.LogLine = logLine(d, day)
	if out.Locked && slices.Equal(d.Tags, []string{PendingTag}) {
		// Whoever has a note written may read it until its rights are decided.
		mine := d.IsNew
		if !mine {
			if mine, err = wroteNote(ctx, v.src, req.UserID, d.FileID); err != nil {
				return Draft{}, err
			}
		}
		out.Locked = !mine
	}

	if d.IsNew && d.FileID == "" {
		if d.FileID, err = s.newNoteID(ctx, client, v.src); err != nil {
			return Draft{}, err
		}
	}
	now := s.now()
	d.ID, d.Status, d.ExpiresAt, d.CreatedAt, d.UpdatedAt = pkg.NewUUID(), models.NoteDraft, now.Add(DraftTTL), now, now
	d.Code, d.Turn, d.Notice, d.Done, d.Skipped = "", "", "", models.KnowledgeTagList{}, models.KnowledgeTagList{}
	err = db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Drafts are found first and then changed by their ID. A change by
		// anything else locks the room for new rows as well, and two drafts made
		// at once would wait for each other.
		var waiting []models.DriveNoteDraft
		if err := tx.Select("id", "code", "is_new", "file_id", "parent_id", "name").
			Where("tenant_id = ? AND user_id = ? AND status = ?", tenantID, req.UserID, models.NoteDraft).Order("id").Find(&waiting).Error; err != nil {
			return err
		}
		replace := func(id string) (bool, error) {
			old := tx.Model(&models.DriveNoteDraft{}).Where("id = ? AND status = ?", id, models.NoteDraft).
				Updates(map[string]any{"status": models.NoteReplaced, "content": "", "preview": "", "notice": "", "updated_at": now})
			return old.RowsAffected == 1, old.Error
		}
		if req.DraftID != "" {
			// It may have been agreed to since it was read. This draft would
			// then take its file for its own.
			if ok, err := replace(req.DraftID); err != nil {
				return err
			} else if !ok {
				return errDraftClosed
			}
		}
		var taken []string
		for _, old := range waiting {
			// Names are compared here: to MySQL "Giá" and "Gia" are one.
			same := old.FileID == d.FileID || (old.IsNew && old.ParentID == d.ParentID && noteKey(old.Name) == noteKey(d.Name))
			if !same {
				taken = append(taken, old.Code)
			} else if old.ID != req.DraftID {
				if _, err := replace(old.ID); err != nil {
					return err
				}
			}
		}
		if req.InZalo {
			if d.Code, err = newCode(taken); err != nil {
				return err
			}
			out.DriveNoteDraft = d
			d.Turn = req.Turn
			shown := req.Show(out)
			switch long := len(utf16.Encode([]rune(shown))) > maxZaloText; {
			case !long && !out.onPage:
				d.Preview = shown
			case !req.Page:
				return needsApp("Nội dung này dài quá để xem lại trên Zalo.")
			default:
				d.Code = models.NoteOnPage
				out.DriveNoteDraft = d
				d.Notice = req.ShowLink(out)
			}
		}
		return Unlogged(tx).Create(&d).Error
	})
	out.DriveNoteDraft = d
	return out, err
}

// Unlogged keeps the text of a note out of the log of slow and failed
// statements.
func Unlogged(tx *gorm.DB) *gorm.DB {
	return tx.Session(&gorm.Session{Logger: tx.Logger.LogMode(logger.Silent)})
}

var (
	errDraftClosed = refuseNote("draft_closed", "Bản ghi này không còn chờ xác nhận. Soạn lại từ đầu.")
	errSecret      = refuseNote("secret", "Nội dung có khoá bí mật (API key, token hoặc private key). Bỏ phần đó đi, kho không lưu loại này.")
)

// openDraft returns a draft that still waits. One made in the app, which has no
// code, may hold what Zalo must not show.
func openDraft(ctx context.Context, src models.DriveKnowledgeSource, who Trainer, id string) (models.DriveNoteDraft, error) {
	d, err := GetDraft(ctx, src.TenantID, who.UserID, id)
	if errors.Is(err, gorm.ErrRecordNotFound) || (err == nil && (d.Status != models.NoteDraft || d.FolderID != src.FolderID || (who.InZalo && d.Code == ""))) {
		return d, errDraftClosed
	}
	return d, err
}

// GetDraft returns a draft of userID, or gorm.ErrRecordNotFound.
func GetDraft(ctx context.Context, tenantID, userID, id string) (models.DriveNoteDraft, error) {
	var d models.DriveNoteDraft
	err := db.DB.WithContext(ctx).Take(&d, "id = ? AND tenant_id = ? AND user_id = ?", id, tenantID, userID).Error
	return d, err
}

// DraftOnPage returns a draft that who agrees to on a page of the app, with what
// they must know before they do; gorm.ErrRecordNotFound for any other. One that
// no longer waits comes without that.
func (s *Service) DraftOnPage(ctx context.Context, tenantID string, who Trainer, id string) (Draft, error) {
	d, err := GetDraft(ctx, tenantID, who.UserID, id)
	if err == nil && d.Code != models.NoteOnPage {
		err = gorm.ErrRecordNotFound
	}
	out := Draft{DriveNoteDraft: d}
	if err != nil || d.Status != models.NoteDraft {
		return out, err
	}
	if !d.IsNew {
		// The draft holds the whole note, which may have been closed since.
		if _, err := s.ReadLive(ctx, tenantID, who, d.FileID); err != nil {
			return Draft{}, err
		}
	}
	v, err := s.viewFor(ctx, tenantID, who)
	if err != nil {
		return Draft{}, err
	}
	out.Before, out.After = v.rightsOf(d.TagsBefore), v.rightsOf(d.Tags)
	if rightsSum(out.After) != d.RightsMD5 {
		return Draft{}, errRightsChanged
	}
	out.Wider, out.Locked = wider(out.Before, out.After), !overlaps(d.Tags, Readable(v.rules.Tags, v.reader))
	out.LogLine = logLine(d, s.now().In(s.location(tenantID)).Format(time.DateOnly))
	return out, nil
}

// ShowAgain has the reply of another turn on Zalo show a draft that waits.
func (s *Service) ShowAgain(ctx context.Context, tenantID, userID, id, turn string) error {
	return db.DB.WithContext(ctx).Model(&models.DriveNoteDraft{}).
		Where("id = ? AND tenant_id = ? AND user_id = ? AND status = ? AND code <> ''", id, tenantID, userID, models.NoteDraft).
		Updates(map[string]any{"turn": turn, "updated_at": s.now()}).Error
}

// DropDraft forgets a draft that userID turned down, and reports whether it
// still waited.
func DropDraft(ctx context.Context, tenantID, userID, id string) (bool, error) {
	dropped := db.DB.WithContext(ctx).Model(&models.DriveNoteDraft{}).
		Where("id = ? AND tenant_id = ? AND user_id = ? AND status = ?", id, tenantID, userID, models.NoteDraft).
		Updates(map[string]any{"status": models.NoteExpired, "content": "", "preview": "", "notice": "", "updated_at": time.Now()})
	return dropped.RowsAffected == 1, dropped.Error
}

// RecentDrafts returns the drafts of userID that wait for them, are being
// saved or were settled in the last day, newest first. inZalo leaves out those
// made in the app, which may be about notes that Zalo must not show.
func (s *Service) RecentDrafts(ctx context.Context, tenantID, userID string, inZalo bool, limit int) ([]models.DriveNoteDraft, error) {
	var out []models.DriveNoteDraft
	recent := s.recentDrafts(ctx, tenantID, userID)
	if inZalo {
		recent = recent.Where("code <> ''")
	}
	err := recent.Limit(limit).Find(&out).Error
	return out, err
}

// DraftsByCode returns those of RecentDrafts that have one of codes.
func (s *Service) DraftsByCode(ctx context.Context, tenantID, userID string, codes []string) ([]models.DriveNoteDraft, error) {
	var out []models.DriveNoteDraft
	err := s.recentDrafts(ctx, tenantID, userID).Where("code <> '' AND code IN ?", codes).Find(&out).Error
	return out, err
}

func (s *Service) recentDrafts(ctx context.Context, tenantID, userID string) *gorm.DB {
	return db.DB.WithContext(ctx).Omit("Content", "Preview").
		Where("tenant_id = ? AND user_id = ? AND status IN ? AND updated_at > ?", tenantID, userID,
			[]string{models.NoteDraft, models.NoteSaving, models.NoteSaved, models.NoteFailed}, s.now().Add(-24*time.Hour)).
		Order("updated_at DESC")
}

var badNoteName = regexp.MustCompile(`[\\/:*?"<>|#^\[\]%\x00-\x1f]`)

// draftNew fills in d for a note that does not exist yet.
func (s *Service) draftNew(v vaultView, d *models.DriveNoteDraft, req DraftRequest) error {
	if req.Name != "" {
		name := linkName(oneLine(req.Name))
		if name == "" || strings.HasPrefix(name, ".") || badNoteName.MatchString(name) || utf8.RuneCountInString(name) > maxNoteName {
			return refuseNote("name_invalid", "Tên ghi chú tối đa %d ký tự, không bắt đầu bằng dấu chấm và không chứa các ký tự \\ / : * ? \" < > | # ^ [ ] %%.", maxNoteName)
		}
		if err := refuseUnseen("name", "", name); err != nil {
			return err
		}
		d.Name = name + ".md"
	}
	if req.Folder != "" {
		folder, ok := v.folder(req.Folder)
		if !ok {
			return refuseNote("folder_not_found", "Kho không có thư mục %q để đặt ghi chú mới. Chọn đúng một đường dẫn trong folders.", req.Folder)
		}
		d.ParentID, d.Path = folder.FileID, folder.Path
	} else if d.ParentID != "" {
		folder, ok := v.folders[d.ParentID]
		if !ok || archived(folder) {
			return refuseNote("folder_not_found", "Thư mục của bản này không còn trong kho. Chọn lại folder, đúng một đường dẫn trong folders.")
		}
		d.Path = folder
	}
	if d.Name == "" || d.ParentID == "" {
		return refuseNote("invalid_arguments", "Ghi chú mới cần folder, name và content.")
	}
	d.Path = joinPath(d.Path, d.Name)
	for _, same := range v.named(d.Name) {
		if v.canRead(same) {
			return refuseNote("name_taken", "Đã có ghi chú tên này: %s (note_id %s). Bổ sung vào đó, hoặc đặt tên khác.", same.Path, same.FileID)
		}
		// The bot would go round a note that this person may not know of by
		// making another, open to more people.
		if v.trainer.InZalo {
			return refuseNote("name_taken", "Tên này không dùng được. Đừng tự đặt tên khác: kho có thể đã có ghi chú về việc này mà không xem được ở đây. Hỏi người dùng, hoặc mời họ làm ở Hỏi CQA.")
		}
		return refuseNote("name_taken", "Tên này không dùng được. Đừng tự đặt tên khác: kho có thể đã có ghi chú về việc này mà người dùng không xem được. Hỏi người dùng, hoặc mời họ hỏi người quản lý kho.")
	}
	switch {
	case req.Content != "":
		d.Content = strings.TrimSpace(plainText(req.Content)) + "\n"
		if err := refuseUnseen("content", "", d.Content); err != nil {
			return err
		}
	case d.Content == "":
		return refuseNote("invalid_arguments", "Ghi chú mới cần folder, name và content.")
	}
	content, err := editText(d.Content, req.Edits)
	d.Content = content
	return err
}

// draftEdit fills in d for a change to a note, and returns the text it is on
// Google Drive now.
func (s *Service) draftEdit(ctx context.Context, client *driveClient, v vaultView, d *models.DriveNoteDraft, req DraftRequest) (string, error) {
	if len(req.Edits) == 0 && (req.DraftID == "" || req.Content+req.Folder+req.Name != "" || (req.Work == "" && req.Index == nil && req.Map == nil)) {
		return "", refuseNote("invalid_arguments", "Sửa ghi chú có sẵn cần edits: mỗi chỗ gồm find (chép nguyên văn) và replace. Chỉ bản đang soạn mới đổi riêng được work, index hoặc moc.")
	}
	id := d.FileID
	if id == "" {
		id = idOf(req.NoteID, "/file/d/")
	}
	note, err := s.readLive(ctx, client, v, id)
	if errors.Is(err, ErrNoNote) {
		why := "Không có ghi chú này trong phần bạn được xem."
		if req.InZalo {
			why += " Ghi chú chỉ dành cho một số người thì không hiện trên Zalo: mời họ nhắn ở Hỏi CQA, đừng tạo ghi chú mới thay thế."
		}
		return "", refuseNote("not_found", "%s", why)
	}
	if err != nil {
		return "", err
	}
	if note.File.ParentID == v.src.FolderID && isRuleName(note.File.Name) {
		return "", refuseNote("rule_file", "%s là file nguyên tắc của kho: bot chỉ tự thêm dòng vào INDEX, MOC và LOG khi lưu. Sửa file này trong Obsidian.", note.File.Name)
	}
	if note.Archived {
		return "", refuseNote("archived", "Ghi chú này đã lưu trữ (archived) nên không sửa.")
	}
	if !utf8.Valid(note.data) {
		return "", refuseNote("not_text", "Ghi chú này không ở dạng văn bản UTF-8 nên chưa sửa qua bot được.")
	}
	if d.FileID == "" {
		d.Content, d.BaseMD5 = string(note.data), note.File.MD5
	} else if d.BaseMD5 != note.File.MD5 {
		return "", refuseNote("note_changed", "Ghi chú vừa được sửa trên Google Drive. Đọc lại bằng note_id rồi soạn lại.")
	}
	d.FileID, d.ParentID, d.Name, d.Path = note.File.FileID, note.File.ParentID, note.File.Name, note.File.Path
	d.TagsBefore = note.File.AccessTags
	if d.Content, err = editText(d.Content, req.Edits); err != nil {
		return "", err
	}
	if plainText(d.Content) == note.Text {
		return "", refuseNote("nothing_changed", "Các chỗ sửa không làm ghi chú khác đi.")
	}
	return string(note.data), nil
}

// checkDraft holds the finished text to the vault's rules. base is what the
// note says now, empty for a new one.
func (v vaultView) checkDraft(d *models.DriveNoteDraft, base string) (Draft, error) {
	if int64(len(d.Content)) > min(int64(v.src.MaxFileKB)<<10, maxNoteBytes) {
		return Draft{}, refuseNote("too_large", "Ghi chú vượt giới hạn %d KB của kho. Tách thành nhiều ghi chú.", v.src.MaxFileKB)
	}
	front, _, closed := splitFrontMatter([]byte(d.Content))
	n := parseNote([]byte(d.Content))
	switch {
	case !closed || front == nil || n.Err == tagErrFrontMatter:
		return Draft{}, refuseNote("front_matter_invalid", "Ghi chú phải mở đầu bằng khối thuộc tính YAML giữa hai dòng ---, viết đúng cú pháp.")
	case strings.EqualFold(n.Status, "archived"):
		return Draft{}, refuseNote("archived", "Bot không đưa ghi chú vào lưu trữ (archived).")
	}
	d.Tags = n.Access
	if d.Tags == nil {
		d.Tags = models.KnowledgeTagList{}
	}
	if d.IsNew || n.Err != "" || !slices.Equal(d.Tags, d.TagsBefore) {
		if err := v.checkTags(n); err != nil {
			return Draft{}, err
		}
	}
	for _, found := range secretText.FindAllString(d.Content, -1) {
		if !strings.Contains(base, found) {
			return Draft{}, errSecret
		}
	}
	had := noteLinks(plainText(base))
	var unknown []string
	for _, target := range noteLinks(plainText(d.Content)) {
		if !slices.Contains(had, target) && noteKey(target) != noteKey(d.Name) && !v.knows(target) {
			unknown = append(unknown, "[["+target+"]]")
		}
	}
	if len(unknown) > 0 {
		return Draft{}, refuseNote("link_not_found", "Không có ghi chú %s trong phần bạn được xem. Bỏ liên kết hoặc dùng đúng tên ghi chú có thật.", strings.Join(unknown, ", "))
	}

	out := Draft{Before: v.rightsOf(d.TagsBefore), After: v.rightsOf(d.Tags), Locked: !overlaps(d.Tags, Readable(v.rules.Tags, v.reader))}
	out.Wider = wider(out.Before, out.After)
	d.RightsMD5 = rightsSum(out.After)
	d.Preview = d.Content
	if !d.IsNew {
		d.Preview = lineDiff(base, d.Content)
	}
	if v.trainer.InZalo {
		moved := !d.IsNew && !slices.Equal(d.Tags, d.TagsBefore)
		customers := slices.ContainsFunc(append(slices.Clone(out.Before), out.After...), forCustomers)
		switch {
		case moved && !v.trainer.Page:
			return Draft{}, needsApp("Đổi quyền đọc của ghi chú cần xác nhận trong app.")
		case customers && !v.trainer.Page:
			return Draft{}, needsApp("Ghi chú cho khách hàng đọc cần xác nhận trong app.")
		case !forEveryone(out.After):
			// Colleagues may read what the bot says on Zalo (Phiên agent).
			return Draft{}, needsApp("Trên Zalo chỉ ghi được ghi chú mà mọi nhân viên đọc được.")
		}
		out.onPage = moved || customers
	}
	if size := utf8.RuneCountInString(d.Preview); size > maxDraftChars {
		return Draft{}, refuseNote("too_long", "Mỗi lần xác nhận tối đa %d ký tự để người dùng còn đọc lại được, bản này %d. Tách thành nhiều ghi chú, hoặc soạn một phần, chờ người dùng lưu xong rồi mới soạn phần tiếp.", maxDraftChars, size)
	}
	return out, nil
}

// checkTags holds the rights of a note to the rights table of the app and to
// the way the vault combines them.
func (v vaultView) checkTags(n note) error {
	var usable []string
	for _, right := range v.rules.Tags {
		if !v.trainer.InZalo || v.trainer.MayGive(right) {
			usable = append(usable, AccessTagPrefix+right.Tag)
		}
	}
	// refuse says which tags there are to choose from, here.
	refuse := func(code, why, choose string) error {
		switch {
		case !v.trainer.InZalo:
			return refuseNote(code, "%s %s", why, fmt.Sprintf(choose, strings.Join(usable, ", ")))
		case len(usable) == 0:
			return needsApp("Kho chưa có thẻ quyền nào mở cho mọi nhân viên nên chưa ghi được trên Zalo.")
		}
		return refuseNote(code, "%s Trên Zalo chỉ dùng được thẻ mà mọi nhân viên đọc được: %s. Người dùng muốn quyền khác thì mời họ nhắn ở Hỏi CQA trong app hoặc Telegram.", why, strings.Join(usable, ", "))
	}
	if n.Err != "" || len(n.Access) == 0 {
		return refuse("tag_missing", "Ghi chú phải có thẻ quyền trong tags.", "Hỏi người dùng chọn một trong: %s. Chưa chốt được thì dùng "+AccessTagPrefix+PendingTag+".")
	}
	if slices.Equal(n.Access, []string{PendingTag}) {
		return nil
	}
	for _, tag := range n.Access {
		if tag == PendingTag {
			return refuseNote("tag_conflict", "%s%s phải đứng một mình, không đi cùng thẻ quyền khác.", AccessTagPrefix, PendingTag)
		}
		if !slices.Contains(RightTags(v.rules.Tags), tag) {
			return refuse("tag_unknown", "Thẻ "+AccessTagPrefix+tag+" chưa khai trong app nên không mở cho ai.", "Dùng một trong: %s.")
		}
	}
	if len(n.Access) > 1 && slices.ContainsFunc(v.rightsOf(n.Access), func(right models.KnowledgeAccessTag) bool { return right.Audience != models.AccessDepartment }) {
		return refuseNote("tag_conflict", "Thẻ cho toàn công ty hoặc cho khách hàng phải đứng một mình.")
	}
	return nil
}

// MayGive reports whether a note written on Zalo may have the right: everyone
// who works here reads it, and customers too where a page shows the draft.
func (who Trainer) MayGive(right models.KnowledgeAccessTag) bool {
	return right.Tag != PendingTag && (right.Audience == models.AccessInternal || (who.Page && right.Audience == models.AccessExternal))
}

func (v vaultView) rightsOf(tags []string) (out []models.KnowledgeAccessTag) {
	for _, right := range v.rules.Tags {
		if slices.Contains(tags, right.Tag) {
			out = append(out, right)
		}
	}
	return out
}

// rightsSum tells whether tags still open a note to the same people. An admin
// may change what a tag stands for at any time.
func rightsSum(rights []models.KnowledgeAccessTag) string {
	lines := make([]string, len(rights))
	for i, right := range rights {
		lines[i] = strings.Join(append([]string{right.Tag, right.Audience}, slices.Sorted(slices.Values(right.Departments))...), "\x00")
	}
	slices.Sort(lines)
	return checksum([]byte(strings.Join(lines, "\n")))
}

func forCustomers(right models.KnowledgeAccessTag) bool {
	return right.Audience == models.AccessExternal
}

// forEveryone reports whether rights open a note to everyone who works here.
func forEveryone(rights []models.KnowledgeAccessTag) bool {
	return slices.ContainsFunc(rights, func(right models.KnowledgeAccessTag) bool { return right.Audience != models.AccessDepartment })
}

// wider reports whether after opens a note to someone that before did not.
func wider(before, after []models.KnowledgeAccessTag) bool {
	reach := func(rights []models.KnowledgeAccessTag) (customers, staff bool, departments []string) {
		for _, right := range rights {
			customers = customers || right.Audience == models.AccessExternal
			staff = staff || right.Audience != models.AccessDepartment
			if right.Audience == models.AccessDepartment {
				departments = append(departments, right.Departments...)
			}
		}
		return customers, staff, departments
	}
	customers, staff, departments := reach(before)
	nowCustomers, nowStaff, nowDepartments := reach(after)
	return (nowCustomers && !customers) || (nowStaff && !staff) ||
		(!staff && slices.ContainsFunc(nowDepartments, func(name string) bool { return !slices.Contains(departments, name) }))
}

// draftLines checks the lines for the tables of contents against the files as
// they are now, so that saving finds their place. A line without a heading is
// one that has no place: the person is told before and after to add it by hand.
func (s *Service) draftLines(ctx context.Context, client *driveClient, v vaultView, files map[string]driveFile, d *models.DriveNoteDraft, req DraftRequest) error {
	name := linkName(d.Name)
	for _, table := range []struct {
		file, arg     string
		asked         *VaultLine
		heading, line *string
	}{
		{VaultIndex, "index", req.Index, &d.IndexHeading, &d.IndexLine},
		{VaultMap, "moc", req.Map, &d.MapHeading, &d.MapLine},
	} {
		if table.asked != nil {
			heading, line := oneLine(strings.TrimLeft(table.asked.Heading, "# ")), oneLine(table.asked.Line)
			if heading+line == "" {
				*table.heading, *table.line = "", "" // not wanted any more
			} else {
				*table.heading, *table.line = cmp.Or(heading, *table.heading), cmp.Or(line, *table.line)
			}
			if err := refuseUnseen(table.arg+".line", name, line); err != nil {
				return err
			}
		}
		f, exists := files[table.file]
		given := *table.heading+*table.line != ""
		switch {
		case !given && (table.file != VaultIndex || !d.IsNew || !exists):
			continue
		case !exists:
			return refuseNote("not_found", "Thư mục gốc của kho không có file %s, bỏ %s đi.", table.file, table.arg)
		}
		if given {
			links := linkedNotes(*table.line)
			if !strings.HasPrefix(*table.line, "- ") || utf8.RuneCountInString(*table.line) > maxVaultLine || len(links) == 0 || noteKey(links[0]) != noteKey(name) {
				return lineInvalid(table.arg, table.file, name)
			}
			for _, target := range links[1:] {
				if !v.knows(target) {
					return refuseNote("link_not_found", "Không có ghi chú [[%s]] trong phần bạn được xem.", target)
				}
			}
		}
		data, err := exactly(ctx, client, f)
		if err != nil {
			return err
		}
		text := string(data)
		if !given {
			*table.line = "- [[" + name + "]]"
		}
		added, err := addUnder(text, *table.heading, *table.line, name)
		if err == nil && added != text {
			continue
		}
		if err != nil {
			var r *Refusal
			switch {
			case !takesLines(text): // nowhere to put it, whatever the bot says
			case !given:
				return refuseNote("index_missing", "Ghi chú mới cần index: heading (một mục có sẵn trong INDEX) và line dạng \"- [[%s]] — mô tả ngắn\".", name)
			case *table.heading == "":
				return lineInvalid(table.arg, table.file, name)
			case errors.As(err, &r):
				r.Message = table.file + ": " + r.Message + " Chọn đúng một mục có sẵn."
				return r
			}
			if !slices.ContainsFunc(noteLinks(text), func(target string) bool { return noteKey(target) == noteKey(name) }) {
				*table.heading = ""
				continue
			}
		}
		if table.asked != nil && !d.IsNew {
			return refuseNote("already_listed", "%s đã có dòng về ghi chú này ở mục đó, bỏ %s đi. Bot chỉ thêm dòng mới, không sửa dòng có sẵn.", table.file, table.arg)
		}
		*table.heading, *table.line = "", "" // there is nothing to add
	}
	return nil
}

func lineInvalid(arg, file, name string) error {
	return refuseNote("line_invalid", "%s cần heading có sẵn trong %s và line một dòng dạng \"- [[%s]] — mô tả ngắn\", tối đa %d ký tự.", arg, file, name, maxVaultLine)
}

// newNoteID asks for the ID of a note to create, which also tells early that
// it could not be made.
func (s *Service) newNoteID(ctx context.Context, client *driveClient, src models.DriveKnowledgeSource) (string, error) {
	author, err := s.authorFor(ctx, src)
	if err != nil {
		return "", err
	}
	if author != nil {
		writer, err := s.authorClient(client, *author)
		if err == nil {
			var id string
			if id, err = writer.newID(ctx); err == nil {
				return id, nil
			}
		}
		if CodeOf(err) != ErrAuthor {
			return "", err
		}
		authorFailed(ctx, *author)
	}
	return "", refuseNote("cannot_create", "Chưa tạo được ghi chú mới vì kho chưa nối tài khoản Google, hoặc tài khoản đã hết phiên. Nhờ quản trị nối ở Tài liệu chatbot › Google Drive. Trong lúc đó vẫn bổ sung được vào ghi chú có sẵn.")
}

// linkName is how notes link to a file.
func linkName(file string) string {
	if strings.HasSuffix(strings.ToLower(file), ".md") {
		file = file[:len(file)-len(".md")]
	}
	return strings.TrimSpace(file)
}

func oneLine(s string) string { return strings.Join(strings.Fields(plainText(s)), " ") }

// newCode is what the person types to agree. It only tells their drafts apart
// and shows that they mean it: the message itself proves who they are.
func newCode(taken []string) (string, error) {
	for {
		n, err := rand.Int(rand.Reader, big.NewInt(9000))
		if err != nil {
			return "", err
		}
		if code := fmt.Sprint(1000 + n.Int64()); !slices.Contains(taken, code) {
			return code, nil
		}
	}
}

// logLine is the entry for the vault's log, in the form the log itself gives.
func logLine(d models.DriveNoteDraft, day string) string {
	rights := func(tags []string) string {
		if len(tags) == 0 {
			return "chưa có"
		}
		names := make([]string, len(tags))
		for i, tag := range tags {
			names[i] = AccessTagPrefix + tag
		}
		return strings.Join(names, " + ")
	}
	now := rights(d.Tags)
	switch {
	case d.IsNew:
	case slices.Equal(d.Tags, d.TagsBefore):
		now += " giữ nguyên"
	default:
		now = rights(d.TagsBefore) + " → " + now
	}
	return fmt.Sprintf("- %s: [CQA] %s — [[%s]] — quyền: %s (%s)", day, d.Work, linkName(d.Name), now, d.By)
}
