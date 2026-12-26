package zaloimage

import (
	"bytes"
	"context"
	"errors"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"

	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/imagefit"
	_ "golang.org/x/image/webp"
)

const (
	maxVisionImageBytes  = 160 << 10
	maxVisionImagePixels = 20_000_000
)

// prepareVisionImage keeps a single model request below the private 9router
// relay limit, including when a different primary provider gets the image first.
func prepareVisionImage(ctx context.Context, input ai.ImageInput, prompt, caption string) (ai.ImageInput, error) {
	if err := ctx.Err(); err != nil {
		return ai.ImageInput{}, err
	}
	maxBytes := min(maxVisionImageBytes, imagefit.Room(prompt, caption))
	if maxBytes <= 0 {
		return ai.ImageInput{}, errors.New("image prompt exceeds the vision request budget")
	}
	if len(input.Data) <= maxBytes {
		return input, nil
	}

	config, _, err := image.DecodeConfig(bytes.NewReader(input.Data))
	if err != nil || config.Width <= 0 || config.Height <= 0 || config.Width > maxVisionImagePixels/config.Height {
		return ai.ImageInput{}, errors.New("image cannot be decoded or is too large to resize")
	}
	original, _, err := image.Decode(bytes.NewReader(input.Data))
	if err != nil {
		return ai.ImageInput{}, errors.New("image cannot be decoded")
	}

	encoded, err := imagefit.JPEG(ctx, original, maxBytes)
	if err != nil {
		return ai.ImageInput{}, err
	}
	return ai.ImageInput{MediaType: "image/jpeg", Data: encoded}, nil
}
