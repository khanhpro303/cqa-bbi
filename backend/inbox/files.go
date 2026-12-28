package inbox

import (
	"net/http"
	"path"
	"slices"
	"strings"
	"unicode/utf8"
)

// documentTypes are the files besides pictures that staff send customers.
var documentTypes = []string{".pdf", ".doc", ".docx", ".xls", ".xlsx", ".csv", ".ppt", ".pptx", ".txt", ".zip", ".rar", ".mp4"}

var imageTypes = map[string]string{".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".png": "image/png"}

func pictures() []string { return []string{".jpg", ".jpeg", ".png"} }

// checkFile returns the file's name as the customer will see it, and its kind.
func checkFile(file NewFile, able Ability) (name, kind string, err error) {
	name = strings.TrimSpace(path.Base(strings.ReplaceAll(file.Name, "\\", "/")))
	name = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || r == utf8.RuneError {
			return -1
		}
		return r
	}, name)
	ext := strings.ToLower(path.Ext(name))
	if stem := []rune(strings.TrimSuffix(name, path.Ext(name))); len(stem) > 120 {
		name = string(stem[:120]) + ext
	}
	if len(file.Data) == 0 || !slices.Contains(able.Accept, ext) || strings.TrimSuffix(name, path.Ext(name)) == "" {
		return "", "", ErrFile
	}
	kind = File
	if want, ok := imageTypes[ext]; ok {
		if http.DetectContentType(file.Data) != want {
			return "", "", ErrFile
		}
		kind = Image
	}
	if len(file.Data) > able.MaxFileMB<<20 {
		return "", "", ErrTooLarge
	}
	return name, kind, nil
}
