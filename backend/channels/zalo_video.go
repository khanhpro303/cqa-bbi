package channels

import (
	"net/http"
	"net/url"
	"strings"
)

// AllowedZaloVideoURL applies the Zalo attachment host policy to a clip source.
func AllowedZaloVideoURL(source string) bool {
	source = strings.TrimSpace(source)
	if len(source) == 0 || len(source) > 2048 {
		return false
	}
	u, err := url.Parse(source)
	return err == nil && u.Path != "" && u.Path != "/" && allowedPersonalZaloAttachmentURL(u)
}

func zaloVideoExtension(header []byte) string {
	switch http.DetectContentType(header) {
	case "video/mp4":
		return ".mp4"
	case "video/webm":
		return ".webm"
	}
	if len(header) >= 16 && string(header[4:12]) == "ftypqt  " {
		return ".mov"
	}
	return ""
}
