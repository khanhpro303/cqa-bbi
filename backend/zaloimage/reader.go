package zaloimage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"syscall"
	"time"

	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/engine"
)

// ReadTimeout caps the photo-reading stage, including provider fallback.
const ReadTimeout = 30 * time.Second

const imageMaxBytes = 8 << 20

// publicAddress reports whether ip is a public unicast address: the image
// host's name may resolve anywhere, so the connection itself is checked.
func publicAddress(ip net.IP) bool {
	return ip != nil && !ip.IsLoopback() && !ip.IsPrivate() && !ip.IsUnspecified() &&
		!ip.IsLinkLocalUnicast() && !ip.IsLinkLocalMulticast() && !ip.IsInterfaceLocalMulticast() &&
		!ip.IsMulticast() && !cgnat.Contains(ip)
}

var cgnat = &net.IPNet{IP: net.IPv4(100, 64, 0, 0), Mask: net.CIDRMask(10, 32)}

// imageDialer refuses connections to non-public addresses, checked on the
// address actually dialled (after DNS), so a Zalo-looking host name that
// resolves to the server's own network is not reachable.
var imageDialer = &net.Dialer{
	Timeout: 10 * time.Second,
	Control: func(network, address string, _ syscall.RawConn) error {
		host, _, err := net.SplitHostPort(address)
		if err != nil {
			return err
		}
		if !publicAddress(net.ParseIP(host)) {
			return fmt.Errorf("image host resolves to a non-public address %s", host)
		}
		return nil
	},
}

// NewDownloader fetches only approved Zalo CDN URLs and checks every redirect.
func NewDownloader(allowedURL func(string) bool) func(context.Context, string) (ai.ImageInput, error) {
	client := &http.Client{
		Timeout: 15 * time.Second,
		// No proxy: the dialer's address check must see the image host itself.
		Transport: &http.Transport{
			Proxy:                 nil,
			DialContext:           imageDialer.DialContext,
			TLSHandshakeTimeout:   10 * time.Second,
			ResponseHeaderTimeout: 10 * time.Second,
			MaxIdleConns:          10,
			IdleConnTimeout:       60 * time.Second,
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 3 || !allowedURL(req.URL.String()) {
				return errors.New("redirect to a non-Zalo host refused")
			}
			return nil
		},
	}

	return func(ctx context.Context, u string) (ai.ImageInput, error) {
		if !allowedURL(u) {
			return ai.ImageInput{}, fmt.Errorf("image host not allowed")
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			return ai.ImageInput{}, err
		}
		resp, err := client.Do(req)
		if err != nil {
			return ai.ImageInput{}, err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return ai.ImageInput{}, fmt.Errorf("image download status %d", resp.StatusCode)
		}
		return decodeImage(resp.Body)
	}
}

func decodeImage(reader io.Reader) (ai.ImageInput, error) {
	data, err := io.ReadAll(io.LimitReader(reader, imageMaxBytes+1))
	if err != nil {
		return ai.ImageInput{}, err
	}
	if len(data) > imageMaxBytes {
		return ai.ImageInput{}, fmt.Errorf("image larger than %d bytes", imageMaxBytes)
	}
	mediaType := sniffImageType(data)
	if mediaType == "" {
		return ai.ImageInput{}, fmt.Errorf("not a supported image (%s)", http.DetectContentType(data))
	}
	return ai.ImageInput{MediaType: mediaType, Data: data}, nil
}

// sniffImageType returns the media type of a JPEG, PNG, GIF or WebP image,
// or "" for anything else.
func sniffImageType(data []byte) string {
	switch ct := http.DetectContentType(data); ct {
	case "image/jpeg", "image/png", "image/gif", "image/webp":
		return ct
	}
	return ""
}

// Describe uses the tenant's shared chatbot image-reading model and prompt.
// staff: a member of staff sent the picture, not a customer.
func Describe(ctx context.Context, cfg *config.Config, tenantID, channelID string, img ai.ImageInput, caption string, staff bool) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, ReadTimeout)
	defer cancel()

	resolved, err := engine.ResolveTenantAIProvider(tenantID, cfg, engine.PromptImageReader)
	if err != nil {
		return "", err
	}
	vision, ok := resolved.Client.(ai.VisionProvider)
	if resolved.Client == nil || !ok {
		return "", errors.New("tenant AI provider cannot read images")
	}
	text := wordsSentWithImage(caption, staff)
	prompt := engine.BuildTaskPrompt(tenantID, engine.PromptImageReader, nil)
	prepared, err := prepareVisionImage(ctx, img, prompt, text)
	if err != nil {
		return "", err
	}
	resp, err := vision.AnalyzeImages(ctx, prompt, text, []ai.ImageInput{prepared})
	engine.RecordAITask(engine.WithAIUsageChannel(ctx, channelID), tenantID, engine.PromptImageReader, resolved, resp, err)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(resp.Content), nil
}

// staffSent tells the model, whose prompt speaks of customers, that this
// picture or clip is not a customer's.
const staffSent = "Người gửi là nhân viên của shop, không phải khách hàng.\nLời nhân viên: "

// wordsSentWithImage is what the model reads of the words sent with a picture.
func wordsSentWithImage(caption string, staff bool) string {
	caption = strings.TrimSpace(caption)
	switch {
	case staff && caption == "":
		return staffSent + "(không nhắn kèm)"
	case staff:
		return staffSent + caption
	case caption == "":
		return "Lời khách: (khách không nhắn kèm)"
	}
	return "Lời khách: " + caption
}
