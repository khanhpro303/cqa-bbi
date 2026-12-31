package zaloimage

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/engine"
)

// PersonalPhoto is either a signed gateway URL or an imported attachment with
// a copy archived under the tenant and conversation that own the message.
type PersonalPhoto struct {
	URL            string
	LocalPath      string
	ConversationID string
	Caption        string
	// Staff: a member of staff sent it, not a customer.
	Staff bool
}

var downloadPersonalPhoto = NewDownloader(channels.AllowedPersonalZaloAttachmentURL)

// DownloadPersonalPhoto fetches a Zalo attachment using the same restrictions as vision.
func DownloadPersonalPhoto(ctx context.Context, url string) (ai.ImageInput, error) {
	return downloadPersonalPhoto(ctx, strings.TrimSpace(url))
}

// PersonalPhotoPreviewURL reads the fallback URL used by older imported
// photos that did not carry a structured attachment.
func PersonalPhotoPreviewURL(content string) string {
	var media struct {
		Thumb  string          `json:"thumb"`
		Params json.RawMessage `json:"params"`
	}
	if json.Unmarshal([]byte(content), &media) != nil {
		return ""
	}
	var paramsJSON string
	if json.Unmarshal(media.Params, &paramsJSON) == nil {
		media.Params = json.RawMessage(paramsJSON)
	}
	var params struct {
		HD string `json:"hd"`
	}
	_ = json.Unmarshal(media.Params, &params)
	for _, candidate := range []string{params.HD, media.Thumb} {
		if channels.AllowedPersonalZaloAttachmentURL(candidate) {
			return strings.TrimSpace(candidate)
		}
	}
	return ""
}

// Caption is what people wrote with a picture or file of personal Zalo, whose
// message keeps Zalo's own object as its content; "" when they wrote nothing.
func Caption(content string) string {
	var payload map[string]json.RawMessage
	if err := json.Unmarshal([]byte(content), &payload); err != nil {
		return content
	}
	for _, key := range []string{"description", "title"} {
		var value string
		_ = json.Unmarshal(payload[key], &value)
		value = strings.TrimSpace(value)
		if value != "" && !strings.HasPrefix(value, "https://") && !strings.HasPrefix(value, "http://") {
			return value
		}
	}
	return ""
}

// DescribePersonal returns descriptions in input order. An unreadable image
// leaves its slot empty so text handling can continue. The caller sets the
// total time budget and selects relevant photos before calling.
func DescribePersonal(ctx context.Context, cfg *config.Config, tenantID, channelID string, photos []PersonalPhoto) []string {
	descriptions := make([]string, len(photos))
	var wg sync.WaitGroup
	jobs := make(chan int)
	for range min(4, len(photos)) {
		wg.Go(func() {
			for i := range jobs {
				if ctx.Err() != nil {
					return
				}
				photo := photos[i]
				image, err := readPersonalPhoto(ctx, tenantID, photo)
				if err != nil {
					continue
				}
				caption := engine.UntrustedText(engine.RedactPersonalZaloSecrets(photo.Caption))
				description, err := Describe(ctx, cfg, tenantID, channelID, image, caption, photo.Staff)
				if err == nil {
					descriptions[i] = engine.UntrustedText(engine.RedactPersonalZaloSecrets(description))
				}
			}
		})
	}
enqueue:
	for i := range photos {
		select {
		case jobs <- i:
		case <-ctx.Done():
			break enqueue
		}
	}
	close(jobs)
	wg.Wait()
	return descriptions
}

func readPersonalPhoto(ctx context.Context, tenantID string, photo PersonalPhoto) (ai.ImageInput, error) {
	if photo.LocalPath != "" {
		if image, ok := readArchivedPhoto("/var/lib/cqa/files", tenantID, photo); ok {
			return image, nil
		}
	}
	return downloadPersonalPhoto(ctx, strings.TrimSpace(photo.URL))
}

func readArchivedPhoto(baseDir, tenantID string, photo PersonalPhoto) (ai.ImageInput, bool) {
	for _, part := range []string{tenantID, photo.ConversationID} {
		if part == "" || part == "." || part == ".." || filepath.Base(part) != part {
			return ai.ImageInput{}, false
		}
	}
	dir := filepath.Join(tenantID, photo.ConversationID, channels.PersonalZaloAttachmentDirectory)
	if filepath.Dir(photo.LocalPath) != dir || !filepath.IsLocal(photo.LocalPath) {
		return ai.ImageInput{}, false
	}
	root, err := os.OpenRoot(baseDir)
	if err != nil {
		return ai.ImageInput{}, false
	}
	defer root.Close()
	file, err := root.Open(photo.LocalPath)
	if err != nil {
		return ai.ImageInput{}, false
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > imageMaxBytes {
		return ai.ImageInput{}, false
	}
	image, err := decodeImage(file)
	return image, err == nil
}
