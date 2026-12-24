package fileread

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math/rand/v2"
	"os"
	"testing"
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
	s, err := See(t.Context(), name, data, page)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	var out []image.Image
	for _, p := range s.Pictures {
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

func TestSeeRefuses(t *testing.T) {
	needPDF(t)
	photo := asJPEG(t, halves(20, 20))
	bomb := asJPEG(t, halves(20, 20))
	size := bytes.Index(bomb, []byte{0xFF, 0xC0}) + 5
	copy(bomb[size:], []byte{0xFF, 0xF0, 0xFF, 0xF0})
	for name, c := range map[string]struct {
		file string
		data []byte
		page int
		want string
	}{
		"text":                {"a.txt", []byte("a"), 1, "type"},
		"a broken picture":    {"a.png", photo[:40], 1, "broken"},
		"a picture's page 2":  {"a.png", photo, 2, "page"},
		"a huge picture":      {"a.jpg", bomb, 1, "picture_heavy"},
		"a broken PDF":        {"a.pdf", []byte("%PDF-1.4"), 1, "broken"},
		"past the last page":  {"a.pdf", scan(t), 5, "page"},
		"what is not one yet": {"a.heic", photo, 1, "type"},
	} {
		var refused *Refusal
		if _, err := See(t.Context(), c.file, c.data, c.page); !errors.As(err, &refused) || refused.Code != c.want {
			t.Errorf("%s: %v", name, err)
		}
	}
}
