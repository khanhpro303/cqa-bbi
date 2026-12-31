package workers

import (
	"context"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/chatmemory"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/customercases"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/zaloimage"
)

const (
	imageReadTimeout   = zaloimage.ReadTimeout
	videoReadTimeout   = 25 * time.Second
	imageMaxPerMessage = 4
	videoMaxPerMessage = 2
)

// inboundImage is one image a customer sent and what the AI read in it.
type inboundImage struct {
	ImageID     string
	URL         string
	Description string
}

type inboundVideo struct {
	URL         string
	Description string
}

// imageURLs returns the image URLs of a webhook message.
func imageURLs(atts []ZaloWebhookAttachment) []string {
	var out []string
	for _, att := range atts {
		if att.Type != "image" {
			continue
		}
		u := strings.TrimSpace(att.Payload.URL)
		if u == "" {
			u = strings.TrimSpace(att.Payload.Thumbnail)
		}
		// Only Zalo CDN URLs are kept: anything else is neither fetched nor
		// stored (staff browsers would load it from the case page).
		if u != "" && allowedImageURL(u) && len(out) < imageMaxPerMessage {
			out = append(out, u)
		}
	}
	return out
}

// videoURLs returns original clip URLs from native video attachments and from
// video files. Thumbnails are deliberately excluded because they do not carry
// the clip's sequence of events.
func videoURLs(atts []ZaloWebhookAttachment) []string {
	var out []string
	for _, att := range atts {
		video := att.Type == "video"
		if att.Type == "file" {
			kind := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(att.Payload.Type), "."))
			name := strings.ToLower(strings.TrimSpace(att.Payload.Name))
			video = kind == "mp4" || kind == "mov" || kind == "webm" ||
				strings.HasSuffix(name, ".mp4") || strings.HasSuffix(name, ".mov") || strings.HasSuffix(name, ".webm")
		}
		url := strings.TrimSpace(att.Payload.URL)
		if video && channels.AllowedZaloVideoURL(url) && len(out) < videoMaxPerMessage {
			out = append(out, url)
		}
	}
	return out
}

// allowedImageURL reports whether u is an https URL on a Zalo image host.
func allowedImageURL(u string) bool { return customercases.AllowedImageURL(u) }

var downloadImage = zaloimage.NewDownloader(allowedImageURL)

// describeImage is replaced in tests.
var describeImage = func(ctx context.Context, tenantID, channelID string, img ai.ImageInput, caption string, staff bool) (string, error) {
	cfg, err := config.Load()
	if err != nil {
		return "", err
	}
	return zaloimage.Describe(ctx, cfg, tenantID, channelID, img, caption, staff)
}

var describeVideo = func(ctx context.Context, tenantID, channelID, sourceURL, caption string, staff bool) (string, error) {
	cfg, err := config.Load()
	if err != nil {
		return "", err
	}
	return zaloimage.DescribeVideo(ctx, cfg, tenantID, channelID, sourceURL, caption, staff)
}

// readInboundImages downloads and reads the images of a message, in
// parallel. An image that cannot be read keeps its URL with no description.
// staff: staff sent them, in their own chat or in a group.
func readInboundImages(ctx context.Context, tenantID, channelID string, urls []string, caption string, staff bool, archive func(context.Context, string, ai.ImageInput) (string, error)) []inboundImage {
	if len(urls) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, imageReadTimeout)
	defer cancel()
	out := make([]inboundImage, len(urls))
	var wg sync.WaitGroup
	for i, u := range urls {
		out[i].URL = u
		wg.Add(1)
		go func(i int, u string) {
			defer wg.Done()
			img, err := downloadImage(ctx, u)
			if err != nil {
				log.Printf("[image-reader] download failed: %v", err)
				return
			}
			if archive != nil {
				archiveCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
				id, err := archive(archiveCtx, u, img)
				cancel()
				if err != nil {
					log.Printf("[image-reader] could not store image (%T)", err)
				}
				out[i].ImageID = id
			}
			desc, err := describeImage(ctx, tenantID, channelID, img, caption, staff)
			if err != nil {
				log.Printf("[image-reader] read failed: %v", err)
				return
			}
			out[i].Description = truncateRunes(desc, 1200)
		}(i, u)
	}
	wg.Wait()
	return out
}

// imagesText is what the bot reads for the images in a message. staff: staff
// sent them (chatmemory.MediaLine).
func imagesText(images []inboundImage, staff bool) string {
	var lines []string
	for _, im := range images {
		desc := strings.Join(strings.Fields(im.Description), " ")
		if desc == "" {
			desc = "chưa đọc được nội dung ảnh"
		}
		lines = append(lines, chatmemory.MediaLine("Ảnh", staff, desc))
	}
	return strings.Join(lines, "\n")
}

// imageAttachments is how the images are stored on the recorded message.
func imageAttachments(images []inboundImage) []customercases.ImageAttachment {
	out := make([]customercases.ImageAttachment, 0, len(images))
	for _, im := range images {
		out = append(out, customercases.ImageAttachment{Type: "image", URL: im.URL, Description: im.Description, ImageID: im.ImageID})
	}
	return out
}

func readInboundVideos(ctx context.Context, tenantID, channelID string, urls []string, caption string, staff bool) []inboundVideo {
	if len(urls) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, videoReadTimeout)
	defer cancel()
	out := make([]inboundVideo, len(urls))
	var wg sync.WaitGroup
	for i, url := range urls {
		out[i].URL = url
		wg.Add(1)
		go func(i int, url string) {
			defer wg.Done()
			description, err := describeVideo(ctx, tenantID, channelID, url, caption, staff)
			if err != nil {
				log.Printf("[video-reader] read failed: %v", err)
				return
			}
			out[i].Description = truncateRunes(description, 1200)
		}(i, url)
	}
	wg.Wait()
	return out
}

func videosText(videos []inboundVideo, staff bool) string {
	lines := make([]string, 0, len(videos))
	for _, video := range videos {
		description := strings.Join(strings.Fields(engine.UntrustedText(engine.RedactPersonalZaloSecrets(video.Description))), " ")
		if description == "" {
			description = "chưa đọc được nội dung video"
		}
		lines = append(lines, chatmemory.MediaLine("Video", staff, description))
	}
	return strings.Join(lines, "\n")
}

func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
