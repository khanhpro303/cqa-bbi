package fileread

import (
	"bytes"
	"errors"
	"image/jpeg"
	"math"
)

// minPhotoSide: a picture drawn narrower than this says nothing any more.
const minPhotoSide = 450

// Photo is a picture of at most limit bytes for a person to look at: the
// picture itself, or a smaller upright JPEG of it. ErrPicture: it cannot be made
// that small and still be seen, as a very long screenshot.
func Photo(data []byte, limit int) ([]byte, error) {
	picture, turned, err := openPicture(data)
	if len(data) <= limit && (err == nil || errors.Is(err, ErrPicture)) {
		return data, nil
	}
	if err != nil {
		return nil, err
	}
	size := picture.Bounds()
	short, long := min(size.Dx(), size.Dy()), max(size.Dx(), size.Dy())
	// By area, so that a long price list keeps the width its words need.
	for _, points := range []float64{8e6, 4e6, 2.5e6, 1.6e6, 1e6, 6e5, 3.6e5} {
		scale := min(1, math.Sqrt(points/(float64(short)*float64(long))))
		if scale < 1 && scale*float64(short) < minPhotoSide {
			break
		}
		drawn := shrink(picture, size, int(math.Ceil(scale*float64(long))))
		if turned > 1 {
			drawn = upright(drawn, turned)
		}
		for _, quality := range []int{86, 76} {
			var out bytes.Buffer
			if err := jpeg.Encode(&out, drawn, &jpeg.Options{Quality: quality}); err != nil {
				return nil, err
			}
			if out.Len() <= limit {
				return out.Bytes(), nil
			}
		}
	}
	return nil, ErrPicture
}
