package fileread

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"math/rand/v2"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// halves is a picture w by h, red on its left and blue on its right.
func halves(w, h int) *image.RGBA {
	p := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			if x < w/2 {
				p.Set(x, y, color.RGBA{R: 255, A: 255})
			} else {
				p.Set(x, y, color.RGBA{B: 255, A: 255})
			}
		}
	}
	return p
}

func asJPEG(t *testing.T, p image.Image) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := jpeg.Encode(&b, p, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// held is a JPEG whose camera was held as EXIF orientation says.
func held(data []byte, order binary.AppendByteOrder, orientation uint16) []byte {
	mark := "MM"
	if order == binary.AppendByteOrder(binary.LittleEndian) {
		mark = "II"
	}
	exif := order.AppendUint16([]byte("Exif\x00\x00"+mark), 42)
	exif = order.AppendUint32(exif, 8)
	exif = order.AppendUint16(exif, 2)
	for tag, value := range map[uint16]uint16{0x0100: 9, 0x0112: orientation} {
		exif = order.AppendUint16(exif, tag)
		exif = order.AppendUint16(exif, 3)
		exif = order.AppendUint32(exif, 1)
		exif = order.AppendUint16(order.AppendUint16(exif, value), 0)
	}
	out := append([]byte{0xFF, 0xD8, 0xFF, 0xE1}, binary.BigEndian.AppendUint16(nil, uint16(len(exif)+2))...)
	return append(append(out, exif...), data[2:]...)
}

func seen(t *testing.T, name string, data []byte, page int) (Sight, []image.Image) {
	t.Helper()
	s, err := See(t.Context(), name, data, page, MaxPictures)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	var out []image.Image
	for _, p := range s.Pictures {
		if p.Refused != nil {
			t.Fatalf("%s page %d: %v", name, p.Page, p.Refused)
		}
		decoded, err := jpeg.Decode(bytes.NewReader(p.JPEG))
		if err != nil || len(p.JPEG) > maxPictureBytes {
			t.Fatalf("%s page %d: %d bytes, %v", name, p.Page, len(p.JPEG), err)
		}
		out = append(out, decoded)
	}
	return s, out
}

func isRed(p image.Image, x, y int) bool {
	r, _, b, _ := p.At(x, y).RGBA()
	return r > b
}

// A photo is seen the way it was taken, however the phone was held.
func TestSeeTurnsPhotosUpright(t *testing.T) {
	photo := asJPEG(t, halves(80, 40))
	for orientation, want := range map[uint16]struct {
		tall     bool
		redFirst bool // on the left, or on top of a tall one
	}{1: {false, true}, 2: {false, false}, 3: {false, false}, 4: {false, true}, 5: {true, true}, 6: {true, true}, 7: {true, false}, 8: {true, false}, 9: {false, true}} {
		for _, order := range []binary.AppendByteOrder{binary.BigEndian, binary.LittleEndian} {
			_, got := seen(t, "a.JPG", held(photo, order, orientation), 1)
			size := got[0].Bounds()
			if (size.Dy() > size.Dx()) != want.tall || isRed(got[0], 4, 4) != want.redFirst || isRed(got[0], size.Dx()-4, size.Dy()-4) == want.redFirst {
				t.Errorf("orientation %d (%v): %v, red first %v", orientation, order, size, isRed(got[0], 4, 4))
			}
		}
	}
}

// Whatever a picture weighs, a model gets one that fits a request.
func TestSeeFitsPictures(t *testing.T) {
	noise := image.NewRGBA(image.Rect(0, 0, 1000, 1400))
	random := rand.New(rand.NewPCG(1, 2))
	for i := range noise.Pix {
		noise.Pix[i] = byte(random.UintN(256))
	}
	for i := 3; i < len(noise.Pix); i += 4 {
		noise.Pix[i] = 255
	}
	if _, got := seen(t, "a.jpg", asJPEG(t, noise), 1); got[0].Bounds().Dy() < 600 {
		t.Errorf("noise = %v", got[0].Bounds())
	}
	var clear bytes.Buffer
	if err := png.Encode(&clear, image.NewNRGBA(image.Rect(0, 0, 4000, 1000))); err != nil {
		t.Fatal(err)
	}
	s, got := seen(t, "a.png", clear.Bytes(), 1)
	if r, _, _, _ := got[0].At(5, 5).RGBA(); r < 0xF000 || got[0].Bounds() != image.Rect(0, 0, 2400, 600) || s.Total != 1 {
		t.Errorf("a clear picture = %v, red %x, %d pages", got[0].Bounds(), r, s.Total)
	}
}

// scan is a PDF of 4 pages that hold a picture each (halves), and no text.
func scan(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile("testdata/scan.pdf")
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// A scan has no text to read; its pages are seen a few at a time.
func TestSeeScans(t *testing.T) {
	needPDF(t)
	data := scan(t)
	if _, err := Read(t.Context(), "a.pdf", data, Query{}); !errors.Is(err, ErrNoText) {
		t.Errorf("read a scan: %v", err)
	}
	for page, want := range map[int][]int{0: {1, 2, 3}, 2: {2, 3, 4}, 4: {4}} {
		s, got := seen(t, "a.PDF", data, page)
		var pages []int
		for _, p := range s.Pictures {
			pages = append(pages, p.Page)
		}
		if fmt.Sprint(pages) != fmt.Sprint(want) || s.Total != 4 || !isRed(got[0], 5, 5) || isRed(got[0], got[0].Bounds().Dx()-5, 5) {
			t.Errorf("from page %d: %v of %d", page, pages, s.Total)
		}
	}
}

// A long screenshot is seen in parts wide enough to read. Each line is whole on
// one of them: what a part ends with, the next begins with.
func TestSeeCutsLongPictures(t *testing.T) {
	const wide, high = 200, 1500
	long := image.NewRGBA(image.Rect(0, 0, wide, high))
	for y := range high {
		for x := range wide {
			long.Set(x, y, color.RGBA{R: 255, G: 255, B: 255, A: 255})
			if y >= 380 && y < 395 { // a line where the first part ends
				long.Set(x, y, color.RGBA{R: 255, A: 255})
			}
		}
	}
	s, got := seen(t, "a.jpg", asJPEG(t, long), 1)
	if s.Total != 4 || len(got) != 3 || !s.Overlap || got[0].Bounds() != image.Rect(0, 0, wide, 2*wide) {
		t.Fatalf("%d of %d parts, overlap %v, the first %v", len(got), s.Total, s.Overlap, got[0].Bounds())
	}
	if !isRed(got[0], 100, 387) || !isRed(got[1], 100, 387-375) || isRed(got[1], 100, 40) {
		t.Error("the line between two parts is not on both")
	}
	if _, got = seen(t, "a.jpg", asJPEG(t, long), 4); len(got) != 1 || got[0].Bounds().Dy() != high-3*375 {
		t.Errorf("the last part = %v", got[0].Bounds())
	}
	if s, _ = seen(t, "a.jpg", asJPEG(t, halves(100, 390)), 1); s.Total != 2 {
		t.Errorf("a little more than two parts = %d", s.Total)
	}
	if s, _ = seen(t, "a.jpg", asJPEG(t, halves(100, 220)), 1); s.Total != 1 || s.Overlap {
		t.Errorf("a phone's screen = %+v parts", s.Total)
	}
}

// A page shows what a reader of the file sees, not what its author cut off, and
// one that cannot be drawn does not take the others along.
func TestSeePagesOfAPDF(t *testing.T) {
	needPDF(t)
	data, err := os.ReadFile("testdata/broken-page.pdf")
	if err != nil {
		t.Fatal(err)
	}
	s, got := seen(t, "a.pdf", data, 1)
	if size := got[0].Bounds(); len(got) != 1 || s.Total != 2 || size.Dx() != size.Dy() || !isRed(got[0], size.Dx()-5, 5) {
		t.Errorf("%d of %d pages, the first %v", len(got), s.Total, size)
	}
	titled := bytes.Replace(scan(t), []byte("trailer"), []byte("9 0 obj\n<< /Title (Phi\\nPages: 1) >>\nendobj\ntrailer"), 1)
	titled = bytes.Replace(titled, []byte("/Root"), []byte("/Info 9 0 R /Root"), 1)
	if s, err := See(t.Context(), "a.pdf", titled, 1, 1); err != nil || s.Total != 4 {
		t.Errorf("a title that names a number of pages: %d, %v", s.Total, err)
	}
	if s, err = See(t.Context(), "a.pdf", data, 2, 1); err != nil || len(s.Pictures) != 1 || s.Pictures[0].Refused == nil || s.Pictures[0].JPEG != nil {
		t.Errorf("a page that cannot be drawn = %+v, %v", s, err)
	}
}

func TestDrawPages(t *testing.T) {
	later := time.Now().Add(time.Hour)
	bad := func(pages ...int) func(int) ([]byte, error) {
		return func(n int) ([]byte, error) {
			if slices.Contains(pages, n) {
				return nil, ErrHeavy
			}
			return jpegStart, nil
		}
	}
	for name, c := range map[string]struct {
		total, page, most int
		deadline          time.Time
		draw              func(int) ([]byte, error)
		want              string
	}{
		"all it is asked for":     {9, 2, 3, later, bad(), "2 3 4"},
		"up to the last":          {3, 2, 3, later, bad(), "2 3"},
		"one at least":            {9, 2, 3, time.Now(), bad(), "2"},
		"those before a bad one":  {9, 2, 3, later, bad(4), "2 3"},
		"those after a bad one":   {9, 2, 3, later, bad(2), "2! 3 4"},
		"a file of one bad page":  {1, 1, 3, later, bad(1), "heavy"},
		"past the end":            {9, 10, 3, later, bad(), "page"},
		"a failure of the server": {9, 1, 3, later, func(int) ([]byte, error) { return nil, os.ErrPermission }, "permission denied"},
	} {
		s, err := drawPages(c.total, c.page, c.most, c.deadline, c.draw)
		var got []string
		for _, p := range s.Pictures {
			mark := strconv.Itoa(p.Page)
			if p.Refused != nil {
				mark += "!"
			}
			got = append(got, mark)
		}
		var refused *Refusal
		if errors.As(err, &refused) {
			got = append(got, refused.Code)
		} else if err != nil {
			got = append(got, err.Error())
		}
		if text := strings.Join(got, " "); text != c.want {
			t.Errorf("%s: %s", name, text)
		}
	}
}

func TestSeeRefuses(t *testing.T) {
	needPDF(t)
	photo := asJPEG(t, halves(20, 20))
	bomb := asJPEG(t, halves(20, 20))
	size := bytes.Index(bomb, []byte{0xFF, 0xC0}) + 5
	copy(bomb[size:], []byte{0xFF, 0xF0, 0xFF, 0xF0})
	var moving bytes.Buffer
	if err := gif.Encode(&moving, halves(20, 20), nil); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		file string
		data []byte
		page int
		want string
	}{
		"text":                 {"a.txt", []byte("a"), 1, "type"},
		"another picture type": {"a.jpg", moving.Bytes(), 1, "broken"},
		"a broken picture":     {"a.png", photo[:40], 1, "broken"},
		"a picture's page 2":   {"a.png", photo, 2, "page"},
		"a huge picture":       {"a.jpg", bomb, 1, "picture_heavy"},
		"a broken PDF":         {"a.pdf", []byte("%PDF-1.4"), 1, "broken"},
		"past the last page":   {"a.pdf", scan(t), 5, "page"},
		"a long photo turned":  {"a.jpg", held(asJPEG(t, halves(80, 20)), binary.BigEndian, 6), 1, "page_long"},
		"what is not one yet":  {"a.heic", photo, 1, "type"},
	} {
		var refused *Refusal
		if _, err := See(t.Context(), c.file, c.data, c.page, MaxPictures); !errors.As(err, &refused) || refused.Code != c.want {
			t.Errorf("%s: %v", name, err)
		}
	}
}
