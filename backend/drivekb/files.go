package drivekb

import (
	"context"
	"errors"
	"net/url"
	"slices"
	"strings"
	"time"

	"golang.org/x/sync/errgroup"
	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
)

// The connected folder also holds files that are no notes: catalogues, price
// lists, contracts. The sync does not keep them; they are looked up on Google
// Drive when someone wants to pass one on. They carry no access tag, so who may
// take one is what Google Drive says (canTake), asked at every call.

const (
	// maxFileFolders bounds how many folders one search looks into.
	maxFileFolders = 500
	fileListers    = 4
	maxFileWords   = 8
	googleAppMime  = "application/vnd.google-apps."
	pdfMime        = "application/pdf"
)

var (
	// ErrNoFile is a file that is not in the connected folder.
	ErrNoFile = errors.New("no such file in the connected Google Drive folder")
	// ErrFileClosed is a file there that the reader may not take.
	ErrFileClosed = errors.New("the reader may not take this Google Drive file")
	// ErrFileTooLarge is a file over the caller's limit.
	ErrFileTooLarge = errors.New("the Google Drive file is over the limit")
)

// googleExports are the Google documents that can be passed on, as PDF: a
// spreadsheet exported as one would carry its hidden sheets along.
var googleExports = []string{googleAppMime + "document", googleAppMime + "spreadsheet", googleAppMime + "presentation", googleAppMime + "drawing"}

// File is a file of the connected folder that is no note.
type File struct {
	ID string
	// Name ends in .pdf for a PDF and for a Google document, which is passed on
	// as one.
	Name, Path string
	// Size is 0 for a Google document.
	Size       int64
	ModifiedAt time.Time
	// Open tells that anyone with its link reads it.
	Open bool

	export bool
}

// canTake reports whether r may take a file that is shared with readers on
// Google Drive (nil: Google did not say). It has no access tag, so nothing
// else opens it: anyone on the staff when it is open to anyone with the link,
// else those it is shared with, and who manages the folder.
func canTake(readers *models.KnowledgeTagList, r Reader) bool {
	if !r.Staff || r.Customer {
		return false
	}
	return r.Manager || openFile(readers) || (r.Google != nil && r.Google.sharedWith(readers))
}

func openFile(readers *models.KnowledgeTagList) bool {
	return readers != nil && slices.Contains(*readers, readerAnyone)
}

func fileOf(f driveFile, folder string, readers *models.KnowledgeTagList) File {
	out := File{ID: f.ID, Name: f.Name, Path: joinPath(folder, f.Name), Size: f.sizeBytes(), ModifiedAt: f.ModifiedTime, Open: openFile(readers)}
	if slices.Contains(googleExports, f.MimeType) {
		out.export = true
	}
	if (out.export || f.MimeType == pdfMime) && !strings.HasSuffix(strings.ToLower(out.Name), ".pdf") {
		out.Name += ".pdf"
	}
	return out
}

// takeable leaves out folders, notes (they have readers of their own),
// shortcuts, which may lead out of the folder, and what Google cannot export.
func (f driveFile) takeable() bool {
	return !f.isFolder() && !f.isNote() && !f.Trashed && !f.hidden() &&
		(!strings.HasPrefix(f.MimeType, googleAppMime) || slices.Contains(googleExports, f.MimeType))
}

// folderPaths are the folders the last check saw, the connected one included,
// with their paths.
func folderPaths(ctx context.Context, src models.DriveKnowledgeSource) (map[string]string, error) {
	var rows []models.DriveKnowledgeFile
	err := db.DB.WithContext(ctx).Select("file_id", "path").Where("tenant_id = ? AND is_folder = ? AND removed_at IS NULL", src.TenantID, true).
		Order("path, file_id").Limit(maxFileFolders).Find(&rows).Error
	paths := map[string]string{src.FolderID: ""}
	for _, f := range rows {
		paths[f.FileID] = f.Path
	}
	return paths, err
}

// openFolder is what a call on the files needs: the folder, a client for it
// and who asks. ErrNotConnected when no folder is connected and on.
func (s *Service) openFolder(ctx context.Context, tenantID string, asker Asker) (*driveClient, map[string]string, Reader, error) {
	src, err := GetSource(ctx, tenantID)
	if err != nil {
		return nil, nil, Reader{}, err
	}
	if src == nil || !src.Enabled {
		return nil, nil, Reader{}, ErrNotConnected
	}
	reader, err := asker(db.DB.WithContext(ctx))
	if err != nil {
		return nil, nil, Reader{}, err
	}
	paths, err := folderPaths(ctx, *src)
	if err != nil {
		return nil, nil, Reader{}, err
	}
	client, err := s.sourceClient(*src)
	return client, paths, reader, err
}

func quoteDrive(value string) string {
	return "'" + strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(value) + "'"
}

// fileQuery finds files by the words of their name or by what they say.
func fileQuery(words []string) string {
	names := make([]string, len(words))
	for i, word := range words {
		names[i] = "name contains " + quoteDrive(word)
	}
	return "((" + strings.Join(names, " and ") + ") or fullText contains " + quoteDrive(strings.Join(words, " ")) + ")"
}

// FindFiles looks in the connected folder for files about query that keep
// accepts, those with the words in their name first, then the last changed. It
// returns at most limit files the asker may take, how many more there are, and
// how many others match that they may not take.
func (s *Service) FindFiles(ctx context.Context, tenantID string, asker Asker, query string, keep func(File) bool, limit int) (files []File, more, closed int, err error) {
	words := strings.Fields(strings.ToValidUTF8(query, ""))
	if len(words) == 0 {
		return nil, 0, 0, nil
	}
	words = words[:min(len(words), maxFileWords)]
	client, paths, reader, err := s.openFolder(ctx, tenantID, asker)
	if err != nil {
		return nil, 0, 0, err
	}
	folders := make([]string, 0, len(paths))
	for id := range paths {
		folders = append(folders, id)
	}
	slices.Sort(folders)
	chunks := slices.Collect(slices.Chunk(folders, parentsPerQuery))
	found := make([][]driveFile, len(chunks))
	listing, listCtx := errgroup.WithContext(ctx)
	listing.SetLimit(fileListers)
	for i, parents := range chunks {
		listing.Go(func() (err error) {
			found[i], err = client.matching(listCtx, parents, fileQuery(words))
			return err
		})
	}
	if err := listing.Wait(); err != nil {
		return nil, 0, 0, err
	}
	named := map[string]bool{}
	seen := map[string]bool{}
	for _, f := range slices.Concat(found...) {
		parent, ok := knownParent(f, paths)
		if !ok || seen[f.ID] || !f.takeable() {
			continue
		}
		seen[f.ID] = true
		readers := googleReaders(f.Permissions, s.now())
		file := fileOf(f, paths[parent], readers)
		if !keep(file) {
			continue
		}
		if !canTake(readers, reader) {
			closed++
			continue
		}
		name := strings.ToLower(f.Name)
		named[f.ID] = !slices.ContainsFunc(words, func(word string) bool { return !strings.Contains(name, strings.ToLower(word)) })
		files = append(files, file)
	}
	slices.SortFunc(files, func(a, b File) int {
		if named[a.ID] != named[b.ID] {
			if named[a.ID] {
				return -1
			}
			return 1
		}
		if c := b.ModifiedAt.Compare(a.ModifiedAt); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	if len(files) > limit {
		files, more = files[:limit], len(files)-limit
	}
	return files, more, closed, nil
}

// TakeFile reads a file of the connected folder for the asker, a Google
// document as PDF.
func (s *Service) TakeFile(ctx context.Context, tenantID string, asker Asker, id string, maxBytes int64) (File, []byte, error) {
	if !driveIDExpr.MatchString(id) {
		return File{}, nil, ErrNoFile
	}
	client, paths, reader, err := s.openFolder(ctx, tenantID, asker)
	if err != nil {
		return File{}, nil, err
	}
	f, err := client.file(ctx, id, sharingFields)
	if errors.Is(err, errNotFound) || CodeOf(err) == ErrForbidden {
		return File{}, nil, ErrNoFile
	}
	if err != nil {
		return File{}, nil, err
	}
	parent, ok := knownParent(f, paths)
	if !ok || !f.takeable() {
		return File{}, nil, ErrNoFile
	}
	readers := googleReaders(f.Permissions, s.now())
	file := fileOf(f, paths[parent], readers)
	if !canTake(readers, reader) {
		return File{}, nil, ErrFileClosed
	}
	if file.Size > maxBytes {
		return file, nil, ErrFileTooLarge
	}
	var data []byte
	if file.export {
		data, err = client.get(ctx, "/files/"+url.PathEscape(id)+"/export", url.Values{"mimeType": {pdfMime}}, "", maxBytes)
	} else {
		data, err = client.content(ctx, id, 0, maxBytes)
	}
	if CodeOf(err) == ErrTooLarge {
		return file, nil, ErrFileTooLarge
	}
	return file, data, err
}

// matching lists what lies directly inside the folders and matches q, with
// whom it is shared. The first pages are enough: nobody picks from hundreds.
func (c *driveClient) matching(ctx context.Context, parents []string, q string) ([]driveFile, error) {
	in := make([]string, len(parents))
	for i, id := range parents {
		in[i] = quoteDrive(id) + " in parents"
	}
	query := url.Values{
		"q":                         {"(" + strings.Join(in, " or ") + ") and trashed = false and " + q},
		"fields":                    {"nextPageToken,files(" + sharingFields + ")"},
		"pageSize":                  {"100"},
		"supportsAllDrives":         {"true"},
		"includeItemsFromAllDrives": {"true"},
	}
	var out []driveFile
	for range 3 {
		var page struct {
			NextPageToken string      `json:"nextPageToken"`
			Files         []driveFile `json:"files"`
		}
		if err := c.getJSON(ctx, "/files", query, &page); err != nil {
			return nil, err
		}
		out = append(out, page.Files...)
		if page.NextPageToken == "" {
			break
		}
		query.Set("pageToken", page.NextPageToken)
	}
	return out, nil
}

// MemberTaker is MemberReader for the files: it also knows who manages the
// folder.
func MemberTaker(ctx context.Context, tenantID, userID string, manages func(tx *gorm.DB) (bool, error)) Asker {
	return func(tx *gorm.DB) (Reader, error) {
		r, err := MemberReader(ctx, tx, tenantID, userID)
		if err == nil {
			r.Manager, err = manages(tx)
		}
		return r, err
	}
}
