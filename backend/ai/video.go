package ai

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"google.golang.org/genai"
)

// VideoInput is the original clip. The source URL is used by compatible
// providers for clips too large to encode inline.
type VideoInput struct {
	MediaType string
	Content   io.ReadSeeker
	Size      int64
	SourceURL string
}

type VideoProvider interface {
	AnalyzeVideo(context.Context, string, string, VideoInput) (AIResponse, error)
}

const (
	compatibleInlineVideoLimit = 7 << 20
	geminiInlineVideoLimit     = 14 << 20
)

var errVideoUnavailable = errors.New("configured AI provider does not accept this video")

func (v VideoInput) read() ([]byte, error) {
	if v.Content == nil || v.Size <= 0 {
		return nil, errors.New("empty video")
	}
	if _, err := v.Content.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(v.Content, v.Size+1))
	if err != nil || int64(len(data)) != v.Size {
		return nil, errors.New("could not read complete video")
	}
	return data, nil
}

// AnalyzeVideo sends a video_url content part to an OpenAI-compatible provider
// that accepts native video, such as a video-enabled route on OpenRouter.
func (o *OpenAIProvider) AnalyzeVideo(ctx context.Context, system, text string, video VideoInput) (answer AIResponse, err error) {
	defer func() { o.ended(ctx, err) }()
	endpoint, err := url.Parse(o.chatCompletionsURL())
	if err != nil || strings.EqualFold(endpoint.Hostname(), "api.openai.com") {
		return AIResponse{}, errVideoUnavailable
	}
	source := video.SourceURL
	if video.Size <= compatibleInlineVideoLimit {
		data, err := video.read()
		if err != nil {
			return AIResponse{}, err
		}
		source = "data:" + video.MediaType + ";base64," + base64.StdEncoding.EncodeToString(data)
	}
	if source == "" {
		return AIResponse{}, errVideoUnavailable
	}
	body, err := o.doJSONPost(ctx, endpoint.String(), map[string]any{
		"model": o.model,
		"messages": []map[string]any{
			{"role": "system", "content": system},
			{"role": "user", "content": []map[string]any{
				{"type": "text", "text": text},
				{"type": "video_url", "video_url": map[string]string{"url": source}},
			}},
		},
	})
	if err != nil {
		return AIResponse{}, videoAPIError(err)
	}
	response, err := parseChatCompletion(body, o.model)
	if err != nil || strings.TrimSpace(response.Content) == "" {
		return AIResponse{}, errors.New("video model returned no description")
	}
	response.Provider = o.providerName()
	return response, nil
}

func (g *GeminiProvider) AnalyzeVideo(ctx context.Context, system, text string, video VideoInput) (answer AIResponse, err error) {
	defer func() { g.ended(ctx, err) }()
	cfg := &genai.ClientConfig{APIKey: g.apiKey, Backend: genai.BackendGeminiAPI, HTTPClient: NewHTTPClientWithTimeout()}
	if g.baseURL != "" {
		cfg.HTTPOptions = genai.HTTPOptions{BaseURL: g.baseURL}
	}
	client, err := genai.NewClient(ctx, cfg)
	if err != nil {
		return AIResponse{}, errors.New("could not initialize the video model")
	}

	var part *genai.Part
	if video.Size <= geminiInlineVideoLimit {
		data, err := video.read()
		if err != nil {
			return AIResponse{}, err
		}
		part = genai.NewPartFromBytes(data, video.MediaType)
	} else {
		if video.Content == nil {
			return AIResponse{}, errors.New("empty video")
		}
		if _, err := video.Content.Seek(0, io.SeekStart); err != nil {
			return AIResponse{}, err
		}
		file, err := client.Files.Upload(ctx, video.Content, &genai.UploadFileConfig{MIMEType: video.MediaType})
		if err != nil {
			return AIResponse{}, videoAPIError(err)
		}
		if file == nil || file.Name == "" {
			return AIResponse{}, errors.New("video upload returned no file")
		}
		defer func(name string) {
			cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
			defer cancel()
			_, _ = client.Files.Delete(cleanupCtx, name, nil)
		}(file.Name)
		for file.State == genai.FileStateProcessing {
			select {
			case <-ctx.Done():
				return AIResponse{}, ctx.Err()
			case <-time.After(time.Second):
			}
			file, err = client.Files.Get(ctx, file.Name, nil)
			if err != nil {
				return AIResponse{}, videoAPIError(err)
			}
			if file == nil {
				return AIResponse{}, errors.New("video upload returned no file")
			}
		}
		if file.State != genai.FileStateActive || file.URI == "" {
			return AIResponse{}, errors.New("uploaded video could not be processed")
		}
		part = genai.NewPartFromURI(file.URI, video.MediaType)
	}
	result, err := client.Models.GenerateContent(ctx, g.model,
		[]*genai.Content{genai.NewContentFromParts([]*genai.Part{part, genai.NewPartFromText(text)}, genai.RoleUser)},
		&genai.GenerateContentConfig{SystemInstruction: genai.NewContentFromText(system, "user")})
	if err != nil {
		return AIResponse{}, videoAPIError(err)
	}
	if result == nil || strings.TrimSpace(result.Text()) == "" {
		return AIResponse{}, errors.New("video model returned no description")
	}
	return geminiResponse(strings.TrimSpace(result.Text()), g.model, result), nil
}

func (p *fallbackProvider) AnalyzeVideo(ctx context.Context, system, text string, video VideoInput) (AIResponse, error) {
	clip, shareable := video.Content.(io.ReaderAt)
	if !shareable && video.Content != nil {
		data, err := video.read()
		if err != nil {
			return AIResponse{}, err
		}
		clip = bytes.NewReader(data)
	}
	return p.run(ctx, func(ctx context.Context, client AIProvider) (AIResponse, error) {
		video := video
		if clip != nil {
			// Models can overlap: each reads the clip at its own position.
			video.Content = io.NewSectionReader(clip, 0, video.Size)
		}
		if provider, ok := client.(VideoProvider); ok {
			return provider.AnalyzeVideo(ctx, system, text, video)
		}
		return AIResponse{}, errVideoUnavailable
	})
}

// Provider failures can echo signed URLs or the submitted data. Keep the status
// for fallback logic without exposing the response body.
func videoAPIError(err error) error {
	switch status := providerHTTPStatus(err); status {
	case 0:
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			if errors.Is(err, context.DeadlineExceeded) {
				return context.DeadlineExceeded
			}
			return context.Canceled
		}
		var networkError net.Error
		if errors.As(err, &networkError) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return &providerHTTPError{status: http.StatusServiceUnavailable, body: "could not reach the video model"}
		}
		return errors.New("could not reach the video model")
	case http.StatusBadRequest, http.StatusRequestEntityTooLarge, http.StatusUnsupportedMediaType, http.StatusUnprocessableEntity:
		return fmt.Errorf("%w (HTTP %d)", errVideoUnavailable, status)
	default:
		return &providerHTTPError{status: status, body: "video request failed"}
	}
}
