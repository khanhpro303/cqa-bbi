package fileread

import (
	"bytes"
	"image/jpeg"
)

// Photo is a picture of at most limit bytes for a person to look at: the
// picture itself, or a smaller upright JPEG of it.
func Photo(data []byte, limit int) ([]byte, error) {
	picture, turned, err := openPicture(data)
	if err != nil || len(data) <= limit {
		return data, err
	}
	for _, side := range []int{2048, 1600, 1280, 1000, 800, 600} {
		drawn := shrink(picture, picture.Bounds(), side)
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
