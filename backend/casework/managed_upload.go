package casework

import (
	"errors"
	"net/http"
	"os"
	"path"
	"regexp"
	"strings"
	"unicode"

	"github.com/vietbui/chat-quality-agent/pkg"
)

const ManagedUploadMaxBytes = 5_000_000
const ManagedUploadMaxFiles = 6

var ErrManagedUpload = errors.New("invalid work attachment")
var managedUploadTenant = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,36}$`)

type ManagedUpload struct {
	Name string
	Data []byte
}

type ManagedArchivedFile struct {
	Type      string
	Name      string
	LocalPath string
}

// StageManagedUploads writes validated uploads to the same private archive
// that serves Zalo evidence. The caller removes staged files on a failed or
// repeated creation. Each recipient gets a scoped attachment record.
func StageManagedUploads(tenantID string, uploads []ManagedUpload) ([]ManagedArchivedFile, func(), error) {
	return stageManagedUploadsAt(workAttachmentRoot, tenantID, uploads)
}

func stageManagedUploadsAt(rootPath, tenantID string, uploads []ManagedUpload) ([]ManagedArchivedFile, func(), error) {
	if len(uploads) == 0 {
		return nil, func() {}, nil
	}
	if len(uploads) > ManagedUploadMaxFiles || !managedUploadTenant.MatchString(tenantID) {
		return nil, nil, ErrManagedUpload
	}
	if err := os.MkdirAll(rootPath, 0700); err != nil {
		return nil, nil, err
	}
	root, err := os.OpenRoot(rootPath)
	if err != nil {
		return nil, nil, err
	}
	defer root.Close()
	dir := path.Join(tenantID, pkg.NewUUID())
	if err := root.MkdirAll(dir, 0700); err != nil {
		return nil, nil, err
	}
	cleanup := func() {
		if storage, err := os.OpenRoot(rootPath); err == nil {
			defer storage.Close()
			_ = storage.RemoveAll(dir)
		}
	}
	files := make([]ManagedArchivedFile, 0, len(uploads))
	for _, upload := range uploads {
		file, err := archiveManagedUpload(root, dir, upload)
		if err != nil {
			cleanup()
			return nil, nil, err
		}
		files = append(files, file)
	}
	return files, cleanup, nil
}

func archiveManagedUpload(root *os.Root, dir string, upload ManagedUpload) (ManagedArchivedFile, error) {
	var result ManagedArchivedFile
	if len(upload.Data) == 0 || len(upload.Data) > ManagedUploadMaxBytes {
		return result, ErrManagedUpload
	}
	kind, extension := "image", ""
	switch http.DetectContentType(upload.Data) {
	case "application/pdf":
		kind, extension = "file", ".pdf"
	case "image/png":
		extension = ".png"
	case "image/jpeg":
		extension = ".jpg"
	case "image/gif":
		extension = ".gif"
	case "image/webp":
		extension = ".webp"
	default:
		return result, ErrManagedUpload
	}
	name := path.Base(strings.ReplaceAll(upload.Name, "\\", "/"))
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, strings.TrimSpace(name))
	name = strings.TrimSpace(strings.TrimSuffix(name, path.Ext(name)))
	if name == "" || name == "." || name == "/" {
		name = "Tệp đính kèm"
	}
	localPath := path.Join(dir, pkg.NewUUID()+extension)
	if err := root.WriteFile(localPath, upload.Data, 0600); err != nil {
		return result, err
	}
	return ManagedArchivedFile{
		Type: kind, Name: clip(name, 220) + extension, LocalPath: localPath,
	}, nil
}
