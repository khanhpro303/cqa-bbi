package zaloimage

import (
	"cmp"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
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

// Words is what people read in an object of personal Zalo that is no picture or
// file, such as a reminder or a line about the group: its title and what stands
// below it. A reminder has what it is about in the first and its time in the
// second, so neither is enough alone. A shared link is read by Caption.
func Words(content string) []string {
	var object struct {
		Action      string          `json:"action"`
		Title       string          `json:"title"`
		Description string          `json:"description"`
		Params      json.RawMessage `json:"params"`
	}
	_ = json.Unmarshal([]byte(content), &object) // one odd field leaves the others
	words := []string{}
	if action := strings.ToLower(strings.TrimSpace(object.Action)); action == "recommened.link" || action == "recommended.link" {
		return words
	}
	if title := cmp.Or(strings.TrimSpace(object.Title), noticeSentence(object.Params)); title != "" {
		words = append(words, title)
	}
	// A contact card has an object of its own here.
	if below := strings.TrimSpace(object.Description); below != "" && !strings.HasPrefix(below, "{") && !strings.Contains(strings.Join(words, ""), below) {
		words = append(words, below)
	}
	return words
}

var noticeSlot = regexp.MustCompile(`%(\d+)\$s`)

// noticeSentence writes out a line of Zalo about the chat that came without a
// title: a sentence with a slot for each name, title or time, and those. The
// page reads it the same way (frontend/src/utils/message-render.ts).
func noticeSentence(params json.RawMessage) string {
	type line struct {
		Sentence map[string]string `json:"msg"`
		Parts    []struct {
			Name string          `json:"dpn"`
			At   json.RawMessage `json:"ts"` // milliseconds, as a number or as text
		} `json:"highLightsV2"`
	}
	var outer struct {
		Custom json.RawMessage `json:"customMsg"`
	}
	params = unquoted(params)
	_ = json.Unmarshal(params, &outer)
	for _, raw := range []json.RawMessage{params, unquoted(outer.Custom)} {
		var notice line
		_ = json.Unmarshal(raw, &notice)
		sentence := cmp.Or(strings.TrimSpace(notice.Sentence["vi"]), strings.TrimSpace(notice.Sentence["en"]))
		if sentence == "" {
			continue
		}
		return strings.TrimSpace(noticeSlot.ReplaceAllStringFunc(sentence, func(slot string) string {
			i, err := strconv.Atoi(strings.Trim(slot, "%$s"))
			if err != nil || i < 1 || i > len(notice.Parts) {
				return ""
			}
			part := notice.Parts[i-1]
			if at, err := strconv.ParseInt(strings.Trim(string(part.At), `"`), 10, 64); strings.TrimSpace(part.Name) == "" && err == nil && at > 0 {
				return pkg.ToVN(time.UnixMilli(at)).Format("15:04 02/01/2006")
			}
			return strings.TrimSpace(part.Name)
		}))
	}
	return ""
}

// unquoted is an object that Zalo may write as text.
func unquoted(raw json.RawMessage) json.RawMessage {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return json.RawMessage(text)
	}
	return raw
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
