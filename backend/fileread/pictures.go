package fileread

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/jpeg"
	_ "image/png"
	"slices"
	"strconv"
	"strings"
	"time"

	_ "golang.org/x/image/webp"
)

// A model of the app's gateway takes 256 KB a request, its picture as base64
// and its prompt together.
const maxPictureBytes = 160 << 10

const (
	// MaxPictures is how many pages one See answers with.
	MaxPictures = 3
	// maxPicturePixels is about what a child has the memory to open.
	maxPicturePixels = 30_000_000
	maxPDFInfo       = 64 << 10
	maxPDFPicture    = 16 << 20
)

// Pictures are the file types See reads that hold no text to Read.
var Pictures = []string{".jpg", ".jpeg", ".png", ".webp"}

// IsPicture reports whether name is a picture's.
func IsPicture(name string) bool { return slices.Contains(Pictures, Extension(name)) }

// ErrPicture: a picture is too large to open.
var ErrPicture = &Refusal{"picture_heavy", "ảnh quá lớn để mở: hãy giảm kích thước rồi gửi lại"}

// Picture is a page of a file as it looks, for a model that sees: an upright
// JPEG.
type Picture struct {
	Page int    `json:"page"`
	JPEG []byte `json:"jpeg"`
}

// Sight is what a See answers with: up to MaxPictures pages, of Total.
type Sight struct {
	Pictures []Picture `json:"pictures"`
	Total    int       `json:"total"`
}

// See draws the pages of a PDF from page on (they count from 1), or opens a
// picture, which is a file of one page. A file that cannot be seen answers
// with a *Refusal.
func See(ctx context.Context, name string, data []byte, page int) (Sight, error) {
	out, err := inChild(ctx, request{Name: name, See: max(page, 1)}, data)
	if errors.Is(err, ErrHeavy) && IsPicture(name) {
		return Sight{}, ErrPicture
	}
	if err != nil {
		return Sight{}, err
	}
	if out.Sight == nil || len(out.Sight.Pictures) == 0 {
		return Sight{}, errors.New("fileread: the child gave no picture")
	}
	for _, p := range out.Sight.Pictures {
		if len(p.JPEG) > maxPictureBytes || !bytes.HasPrefix(p.JPEG, jpegStart) {
			return Sight{}, errors.New("fileread: the child gave something else than a picture")
		}
	}
	return *out.Sight, nil
}

var jpegStart = []byte{0xFF, 0xD8}

// see draws what a request asks to See. It runs in the child.
func see(name string, data []byte, page int, deadline time.Time) (Sight, error) {
	switch {
	case IsPicture(name):
		if page > 1 {
			return Sight{}, pastLastPage(1)
		}
		drawn, err := fit(data)
		return Sight{Pictures: []Picture{{Page: 1, JPEG: drawn}}, Total: 1}, err
	case Extension(name) == ".pdf":
		return seePDF(data, page, deadline)
	}
	return Sight{}, ErrType
}

func pastLastPage(total int) error {
	return &Refusal{"page", fmt.Sprintf("file chỉ có %d trang", total)}
}

// seePDF draws fewer pages when one takes long or cannot be drawn: the next See
// starts there.
func seePDF(data []byte, page int, deadline time.Time) (Sight, error) {
	info, err := poppler(data, maxPDFInfo, "pdfinfo", "-")
	if err != nil {
		return Sight{}, err
	}
	var s Sight
	for line := range strings.Lines(string(info)) {
		if count, ok := strings.CutPrefix(line, "Pages:"); ok {
			s.Total, _ = strconv.Atoi(strings.TrimSpace(count))
		}
	}
	switch {
	case s.Total < 1:
		return Sight{}, ErrBroken
	case page > s.Total:
		return Sight{}, pastLastPage(s.Total)
	}
	for n := page; n <= min(s.Total, page+MaxPictures-1); n++ {
		if n > page && time.Now().After(deadline) {
			break
		}
		at := strconv.Itoa(n)
		drawn, err := poppler(data, maxPDFPicture, "pdftoppm", "-jpeg", "-jpegopt", "quality=92", "-scale-to", strconv.Itoa(sides[0]), "-f", at, "-l", at, "-singlefile", "-")
		if err == nil {
			drawn, err = fit(drawn)
		}
		if err != nil && n > page {
			break
		}
		if err != nil {
			return Sight{}, err
		}
		s.Pictures = append(s.Pictures, Picture{Page: n, JPEG: drawn})
	}
	return s, nil
}

// sides are the longest sides a picture may have, best first: small print stays
// legible longer as a large picture of less quality than the other way around.
var sides = []int{2400, 2048, 1800, 1600, 1280, 1000, 800, 600}

// fit is a picture as an upright JPEG on white, as large as maxPictureBytes
// lets it be.
func fit(data []byte) ([]byte, error) {
	size, _, err := image.DecodeConfig(bytes.NewReader(data))
	switch {
	case err != nil || size.Width < 1 || size.Height < 1:
		return nil, ErrBroken
	case size.Width > maxPicturePixels/size.Height:
		return nil, ErrPicture
	}
	picture, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, ErrBroken
	}
	turned := turn(data)
	var out bytes.Buffer
	for _, side := range sides {
		drawn := shrink(picture, side)
		if turned > 1 {
			drawn = upright(drawn, turned)
		}
		for _, quality := range []int{88, 76, 64, 54} {
			out.Reset()
			if err := jpeg.Encode(&out, drawn, &jpeg.Options{Quality: quality}); err != nil {
				return nil, err
			}
			if out.Len() <= maxPictureBytes {
				return out.Bytes(), nil
			}
		}
	}
	return nil, ErrPicture
}

// shrink draws a picture on white, no longer than side: each of its points is
// the average of what it covers, so that thin strokes stay. The scalers of
// x/image take 32 bytes for each point they pass, more than a child may have.
func shrink(p image.Image, side int) *image.RGBA {
	from := p.Bounds()
	fw, fh := from.Dx(), from.Dy()
	w, h := fw, fh
	if longest := max(w, h); longest > side {
		w, h = max(1, w*side/longest), max(1, h*side/longest)
	}
	to := image.NewRGBA(image.Rect(0, 0, w, h))
	rows := image.NewRGBA(image.Rect(0, 0, fw, fh/h+2)) // those a row of to covers
	for y := range h {
		// Lengths count in 1/h (and 1/w) of a point of p.
		top := y * fh / h
		draw.Draw(rows, rows.Bounds(), image.White, image.Point{}, draw.Src)
		draw.Draw(rows, rows.Bounds(), p, from.Min.Add(image.Pt(0, top)), draw.Over)
		for x := range w {
			var sum [3]int
			for fy := top; fy*h < (y+1)*fh; fy++ {
				tall := min((fy+1)*h, (y+1)*fh) - max(fy*h, y*fh)
				row := rows.Pix[(fy-top)*rows.Stride:]
				for fx := x * fw / w; fx*w < (x+1)*fw; fx++ {
					weight := tall * (min((fx+1)*w, (x+1)*fw) - max(fx*w, x*fw))
					for c := range sum {
						sum[c] += weight * int(row[fx*4+c])
					}
				}
			}
			at := to.PixOffset(x, y)
			for c := range sum {
				to.Pix[at+c] = byte(sum[c] / (fw * fh))
			}
			to.Pix[at+3] = 0xFF
		}
	}
	return to
}

// upright turns a picture the way its camera says it was held (EXIF, 2 to 8):
// a phone saves the photo of a page lying on its side.
func upright(p *image.RGBA, turned int) *image.RGBA {
	w, h := p.Bounds().Dx(), p.Bounds().Dy()
	to := image.NewRGBA(image.Rect(0, 0, w, h))
	if turned >= 5 {
		to = image.NewRGBA(image.Rect(0, 0, h, w))
	}
	for y := range to.Bounds().Dy() {
		for x := range to.Bounds().Dx() {
			fx, fy := x, y
			if turned >= 5 {
				fx, fy = y, x
			}
			if turned == 2 || turned == 3 || turned == 7 || turned == 8 {
				fx = w - 1 - fx
			}
			if turned == 3 || turned == 4 || turned == 6 || turned == 7 {
				fy = h - 1 - fy
			}
			to.SetRGBA(x, y, p.RGBAAt(fx, fy))
		}
	}
	return to
}

// turn is the EXIF orientation of a JPEG; 1, upright, when it names none.
func turn(data []byte) int {
	const tag = 0x0112
	if !bytes.HasPrefix(data, jpegStart) {
		return 1
	}
	for at := 2; at+4 <= len(data) && data[at] == 0xFF; {
		end := at + 2 + int(binary.BigEndian.Uint16(data[at+2:]))
		if data[at+1] == 0xDA || end > len(data) { // the picture itself starts
			break
		}
		exif, ok := bytes.CutPrefix(data[at+4:max(end, at+4)], []byte("Exif\x00\x00"))
		at = end
		if !ok || len(exif) < 8 {
			continue
		}
		var order binary.ByteOrder = binary.BigEndian
		if exif[0] == 'I' {
			order = binary.LittleEndian
		}
		first := int(order.Uint32(exif[4:]))
		if first < 8 || first+2 > len(exif) {
			break
		}
		for i := range int(order.Uint16(exif[first:])) {
			entry := first + 2 + i*12
			if entry+12 > len(exif) {
				break
			}
			if order.Uint16(exif[entry:]) == tag {
				if turned := int(order.Uint16(exif[entry+8:])); turned >= 1 && turned <= 8 {
					return turned
				}
			}
		}
		break
	}
	return 1
}
