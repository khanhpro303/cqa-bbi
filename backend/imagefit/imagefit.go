// Package imagefit makes a picture small enough to send to a vision model,
// with its text as legible as the size allows.
package imagefit

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/jpeg"

	"golang.org/x/image/draw"
)

const (
	// RelayBytes is the longest request the private 9router relay takes; any
	// provider may be the fallback of another, so it holds for all.
	RelayBytes = 256 << 10
	// Allow for model and message fields and the image data URL prefix.
	requestOverhead = 2 << 10
)

// Room is how many bytes a picture may take in a request beside texts.
func Room(texts ...string) int {
	// JSON escaping (including line breaks and HTML characters) takes bytes too.
	text, _ := json.Marshal(texts)
	return (RelayBytes - requestOverhead - len(text)) / 4 * 3
}

// ErrTooSmall: the picture does not fit in the bytes there are, even small.
var ErrTooSmall = errors.New("image cannot fit within the vision request budget")

// JPEG encodes img in at most maxBytes, on white where it is transparent. It
// keeps the original size where it can: small text stays legible.
func JPEG(ctx context.Context, img image.Image, maxBytes int) ([]byte, error) {
	width, height := img.Bounds().Dx(), img.Bounds().Dy()
	longest := max(width, height)
	var encoded bytes.Buffer
	lastSide := 0
	for _, limit := range []int{3200, 2048, 1280, 800, 512} {
		side := min(longest, limit)
		if side == lastSide {
			continue
		}
		lastSide = side
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		resized := img
		if _, photo := img.(*image.YCbCr); side != longest || !photo { // a photo has nothing transparent
			canvas := image.NewRGBA(image.Rect(0, 0, max(1, width*side/longest), max(1, height*side/longest)))
			draw.Draw(canvas, canvas.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
			if side == longest {
				draw.Draw(canvas, canvas.Bounds(), img, img.Bounds().Min, draw.Over)
			} else {
				draw.ApproxBiLinear.Scale(canvas, canvas.Bounds(), img, img.Bounds(), draw.Over, nil)
			}
			resized = canvas
		}
		for _, quality := range []int{85, 73, 64, 56, 46} {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			encoded.Reset()
			if err := jpeg.Encode(&encoded, resized, &jpeg.Options{Quality: quality}); err != nil {
				return nil, err
			}
			if encoded.Len() <= maxBytes {
				return encoded.Bytes(), nil
			}
		}
	}
	return nil, ErrTooSmall
}
