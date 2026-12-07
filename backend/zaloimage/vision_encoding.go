package zaloimage

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"

	"github.com/vietbui/chat-quality-agent/ai"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

const (
	maxVisionImageBytes = 160 << 10
	visionRelayMaxBytes = 256 << 10
	// Allow for model and message fields and the image data URL prefix.
	visionRequestOverhead = 2 << 10
	maxVisionImagePixels  = 20_000_000
)

// prepareVisionImage keeps a single model request below the private 9router
// relay limit, including when a different primary provider gets the image first.
func prepareVisionImage(ctx context.Context, input ai.ImageInput, prompt, caption string) (ai.ImageInput, error) {
	if err := ctx.Err(); err != nil {
		return ai.ImageInput{}, err
	}
	// JSON escaping (including line breaks and HTML characters) takes bytes too.
	text, _ := json.Marshal([2]string{prompt, caption})
	base64Budget := visionRelayMaxBytes - visionRequestOverhead - len(text)
	maxBytes := min(maxVisionImageBytes, base64Budget/4*3)
	if maxBytes <= 0 {
		return ai.ImageInput{}, errors.New("image prompt exceeds the vision request budget")
	}
	if len(input.Data) <= maxBytes {
		return input, nil
	}

	config, format, err := image.DecodeConfig(bytes.NewReader(input.Data))
	if err != nil || config.Width <= 0 || config.Height <= 0 || config.Width > maxVisionImagePixels/config.Height {
		return ai.ImageInput{}, errors.New("image cannot be decoded or is too large to resize")
	}
	original, _, err := image.Decode(bytes.NewReader(input.Data))
	if err != nil {
		return ai.ImageInput{}, errors.New("image cannot be decoded")
	}

	longest := max(config.Width, config.Height)
	var encoded bytes.Buffer
	lastSide := 0
	for _, limit := range []int{3200, 2048, 1280, 800, 512} {
		side := min(longest, limit)
		if side == lastSide {
			continue
		}
		lastSide = side
		if err := ctx.Err(); err != nil {
			return ai.ImageInput{}, err
		}
		var resized image.Image = original
		if side != longest || format != "jpeg" {
			bounds := image.Rect(0, 0, max(1, config.Width*side/longest), max(1, config.Height*side/longest))
			canvas := image.NewRGBA(bounds)
			draw.Draw(canvas, bounds, image.NewUniform(color.White), image.Point{}, draw.Src)
			if side == longest {
				draw.Draw(canvas, bounds, original, original.Bounds().Min, draw.Over)
			} else {
				draw.ApproxBiLinear.Scale(canvas, bounds, original, original.Bounds(), draw.Over, nil)
			}
			resized = canvas
		}
		// Try to retain the original dimensions so small text stays legible.
		for _, quality := range []int{85, 73, 64, 56, 46} {
			if err := ctx.Err(); err != nil {
				return ai.ImageInput{}, err
			}
			encoded.Reset()
			if err := jpeg.Encode(&encoded, resized, &jpeg.Options{Quality: quality}); err != nil {
				return ai.ImageInput{}, err
			}
			if encoded.Len() <= maxBytes {
				return ai.ImageInput{MediaType: "image/jpeg", Data: encoded.Bytes()}, nil
			}
		}
	}
	return ai.ImageInput{}, errors.New("image cannot fit within the vision request budget")
}
