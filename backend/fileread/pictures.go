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
	// drawTime is how long after its deadline a See gives up on the page it is
	// at, in time for those before it to be answered with (readTimeout).
	drawTime = 4 * time.Second
)

// Pictures are the file types See reads that hold no text to Read.
var Pictures = []string{".jpg", ".jpeg", ".png", ".webp"}

// IsPicture reports whether name is a picture's.
func IsPicture(name string) bool { return slices.Contains(Pictures, Extension(name)) }

var (
	// ErrPicture: a picture is too large to open.
	ErrPicture = &Refusal{"picture_heavy", "ảnh quá lớn để mở: hãy giảm kích thước rồi gửi lại"}
	// ErrLong: a page is so long that a model could not read it, and would be
	// paid for trying.
	ErrLong = &Refusal{"page_long", "trang quá dài để nhìn rõ chữ: hãy chụp từng phần rồi gửi ảnh"}
	// errPage is of one page: the others of its file may be seen.
	errPage = &Refusal{"page_unseen", "trang này hỏng hoặc quá nặng nên không nhìn được"}
)

// maxLong is how many times longer than wide a page may be to be read.
const maxLong = 3

// Picture is a page of a file as it looks, for a model that sees: an upright
// JPEG, or why it cannot be drawn.
type Picture struct {
	Page    int      `json:"page"`
	JPEG    []byte   `json:"jpeg,omitempty"`
	Refused *Refusal `json:"refused,omitempty"`
}

// Sight is what a See answers with: some of the Total pages of a file.
type Sight struct {
	Pictures []Picture `json:"pictures"`
	Total    int       `json:"total"`
	// Overlap: the end of a page is also the beginning of the next (cuts).
	Overlap bool `json:"overlap,omitempty"`
}

// See draws up to most (MaxPictures) pages of a PDF from page on, which count
// from 1, or opens a picture: a file of one page, or of several when it is long.
// A file that cannot be seen answers with a *Refusal.
func See(ctx context.Context, name string, data []byte, page, most int) (Sight, error) {
	out, err := inChild(ctx, request{Name: name, See: max(page, 1), Most: min(max(most, 1), MaxPictures)}, data)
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
		if p.Refused == nil && (len(p.JPEG) > maxPictureBytes || !bytes.HasPrefix(p.JPEG, jpegStart)) {
			return Sight{}, errors.New("fileread: the child gave something else than a picture")
		}
	}
	return *out.Sight, nil
}

var jpegStart = []byte{0xFF, 0xD8}

// see draws what a request asks to See. It runs in the child.
func see(name string, data []byte, page, most int, deadline time.Time) (Sight, error) {
	switch {
	case IsPicture(name):
		picture, turned, err := openPicture(data)
		if err != nil {
			return Sight{}, err
		}
		cut := []image.Rectangle{picture.Bounds()}
		if turned == 1 {
			cut = cuts(picture.Bounds())
		}
		s, err := drawPages(len(cut), page, most, deadline, func(n int) ([]byte, error) {
			return fit(picture, cut[n-1], turned)
		})
		s.Overlap = len(cut) > 1
		return s, err
	case Extension(name) == ".pdf":
		total, err := countPages(data)
		if err != nil {
			return Sight{}, err
		}
		return drawPages(total, page, most, deadline, func(n int) ([]byte, error) {
			ctx, cancel := context.WithDeadline(context.Background(), deadline.Add(drawTime))
			defer cancel()
			at := strconv.Itoa(n)
			drawn, err := poppler(ctx, data, maxPDFPicture, "pdftoppm", "-jpeg", "-jpegopt", "quality=92", "-cropbox", "-scale-to", strconv.Itoa(sides[0]), "-f", at, "-l", at, "-singlefile", "-")
			if err != nil {
				return nil, err
			}
			picture, turned, err := openPicture(drawn)
			if err != nil {
				return nil, err
			}
			return fit(picture, picture.Bounds(), turned)
		})
	}
	return Sight{}, ErrType
}

// drawPages draws up to most pages from page on, fewer when that takes long or
// one cannot be drawn: the next See starts there. A page it starts with that
// cannot be drawn is refused by itself, for those after it to be seen.
func drawPages(total, page, most int, deadline time.Time, draw func(n int) ([]byte, error)) (Sight, error) {
	if page > total {
		return Sight{}, &Refusal{"page", fmt.Sprintf("file chỉ có %d trang", total)}
	}
	s := Sight{Total: total}
	for n := page; n <= min(total, page+most-1); n++ {
		if n > page && time.Now().After(deadline) {
			break
		}
		drawn, err := draw(n)
		var refused *Refusal
		switch {
		case err == nil:
		case n > page:
			return s, nil
		case total == 1 || !errors.As(err, &refused):
			return Sight{}, err
		case refused != ErrLong:
			refused = errPage
		}
		s.Pictures = append(s.Pictures, Picture{Page: n, JPEG: drawn, Refused: refused})
	}
	return s, nil
}

// countPages is how many pages a PDF has. pdfinfo says so after what the file's
// author wrote, such as a title, which may hold a line like it.
func countPages(data []byte) (int, error) {
	info, err := poppler(context.Background(), data, maxPDFInfo, "pdfinfo", "-")
	if err != nil {
		return 0, err
	}
	total := 0
	for line := range strings.Lines(string(info)) {
		if count, ok := strings.CutPrefix(line, "Pages:"); ok {
			total, _ = strconv.Atoi(strings.TrimSpace(count))
		}
	}
	if total < 1 {
		return 0, ErrBroken
	}
	return total, nil
}

// cuts are the pages of a picture: itself or, when it is long, such as the
// screenshot of a whole chat, parts of it a model can still read. Each begins
// with the end of the one before, so that no line is only there in halves.
func cuts(b image.Rectangle) []image.Rectangle {
	wide := b.Dx()
	if b.Dy() <= maxLong*wide {
		return []image.Rectangle{b}
	}
	var out []image.Rectangle
	for top := b.Min.Y; ; top += 2*wide - wide/8 {
		if b.Max.Y-top <= 2*wide+wide/4 { // no part of a few lines only
			return append(out, image.Rect(b.Min.X, top, b.Max.X, b.Max.Y))
		}
		out = append(out, image.Rect(b.Min.X, top, b.Max.X, top+2*wide))
	}
}

// sides are the longest sides a picture may have, best first: small print stays
// legible longer as a large picture of less quality than the other way around.
var sides = []int{2400, 2048, 1800, 1600, 1280, 1000, 800, 600}

// openPicture decodes a picture; turned is how to hold it (turn).
func openPicture(data []byte) (picture image.Image, turned int, err error) {
	size, format, err := image.DecodeConfig(bytes.NewReader(data))
	switch {
	case err != nil || size.Width < 1 || size.Height < 1 || !slices.Contains([]string{"jpeg", "png", "webp"}, format):
		return nil, 0, ErrBroken
	case size.Width > maxPicturePixels/size.Height:
		return nil, 0, ErrPicture
	}
	picture, _, err = image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, 0, ErrBroken
	}
	return picture, turn(data), nil
}

// fit is part of a picture as an upright JPEG on white, as large as
// maxPictureBytes lets it be.
func fit(picture image.Image, part image.Rectangle, turned int) ([]byte, error) {
	wide, high := part.Dx(), part.Dy()
	if turned >= 5 {
		wide, high = high, wide
	}
	if high > maxLong*wide {
		return nil, ErrLong
	}
	var out bytes.Buffer
	for _, side := range sides {
		drawn := shrink(picture, part, side)
		if turned > 1 {
			drawn = upright(drawn, turned)
		}
		// The least quality comes first: when that does not fit, none does.
		for try, quality := range []int{34, 88, 76, 64, 54, 44, 34} {
			out.Reset()
			if err := jpeg.Encode(&out, drawn, &jpeg.Options{Quality: quality}); err != nil {
				return nil, err
			}
			fits := out.Len() <= maxPictureBytes
			if fits && try > 0 {
				return out.Bytes(), nil
			}
			if !fits && try == 0 {
				break
			}
		}
	}
	return nil, ErrPicture
}

// shrink draws part of p on white, no longer than side: each of its points is
// the average of what it covers, so that thin strokes stay. The scalers of
// x/image take 32 bytes for each point they pass, more than a child may have.
func shrink(p image.Image, from image.Rectangle, side int) *image.RGBA {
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
