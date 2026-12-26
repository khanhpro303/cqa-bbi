package fileread

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"strings"
	"testing"
	"time"
)

func seen(t *testing.T, name string, data []byte, page, most int) (Picture, image.Image) {
	t.Helper()
	p, err := Look(t.Context(), name, data, page, most)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	img, err := jpeg.Decode(bytes.NewReader(p.JPEG))
	if err != nil || len(p.JPEG) > most {
		t.Fatalf("%s: %d bytes, %v", name, len(p.JPEG), err)
	}
	return p, img
}

func dark(c color.Color) bool { r, g, b, _ := c.RGBA(); return r+g+b < 3*0x8000 }

// A scan has no text to read, but its page can be looked at.
func TestLookDrawsAPage(t *testing.T) {
	needPDF(t)
	// The lower left quarter of the page is black.
	p, img := seen(t, "Scan.PDF", makePDF("0 0 297 421 re f"), 0, 100<<10)
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	if p.Pages != 1 || h < 1200 || w >= h {
		t.Fatalf("page = %d of %dx%d", p.Pages, w, h)
	}
	if !dark(img.At(w/4, h*3/4)) || dark(img.At(w/4, h/4)) || dark(img.At(w*3/4, h*3/4)) {
		t.Error("the page is not drawn as it is")
	}
	if _, err := Look(t.Context(), "a.pdf", makePDF(""), 2, 100<<10); !errors.Is(err, ErrPage) {
		t.Errorf("a page past the last: %v", err)
	}
}

// A phone stores a photo as its sensor saw it, and how it was held.
func TestLookTurnsAPhotoUpright(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 80, 40))
	for y := range 40 {
		for x := range 80 {
			src.Set(x, y, color.White)
			if x < 20 && y < 20 { // the stored top left corner
				src.Set(x, y, color.Black)
			}
		}
	}
	var stored bytes.Buffer
	if err := jpeg.Encode(&stored, src, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatal(err)
	}
	for turn, corner := range map[uint16]image.Point{1: {5, 5}, 2: {74, 5}, 3: {74, 34}, 4: {5, 34}, 5: {5, 5}, 6: {34, 5}, 7: {34, 74}, 8: {5, 74}} {
		exif := []byte("Exif\x00\x00MM\x00\x2a\x00\x00\x00\x08\x00\x01\x01\x12\x00\x03\x00\x00\x00\x01")
		exif = binary.BigEndian.AppendUint16(exif, turn)
		exif = append(exif, 0, 0, 0, 0, 0, 0)
		photo := binary.BigEndian.AppendUint16([]byte{0xFF, 0xD8, 0xFF, 0xE1}, uint16(len(exif)+2))
		photo = append(append(photo, exif...), stored.Bytes()[2:]...)
		_, img := seen(t, "a.jpg", photo, 0, 100<<10)
		if upright := img.Bounds().Dx() == 80; upright != (turn < 5) || !dark(img.At(corner.X, corner.Y)) {
			t.Errorf("orientation %d: %v, dark corner is not at %v", turn, img.Bounds(), corner)
		}
	}
}

func TestLookKeepsItsBounds(t *testing.T) {
	var clear bytes.Buffer
	if err := png.Encode(&clear, image.NewNRGBA(image.Rect(0, 0, 30, 30))); err != nil {
		t.Fatal(err)
	}
	if _, img := seen(t, "a.png", clear.Bytes(), 1, 10<<10); dark(img.At(15, 15)) {
		t.Error("what is transparent turned black")
	}
	// A header that promises 4 gigapixels.
	bomb := bytes.Clone(clear.Bytes())
	binary.BigEndian.PutUint32(bomb[16:], 1<<16)
	binary.BigEndian.PutUint32(bomb[20:], 1<<16)
	for name, c := range map[string]struct {
		file string
		data []byte
		page int
		want error
	}{
		"no picture":    {"a.docx", clear.Bytes(), 0, ErrNoPicture},
		"broken":        {"a.jpg", []byte("chữ"), 0, ErrBroken},
		"second page":   {"a.png", clear.Bytes(), 2, ErrPage},
		"broken pdf":    {"a.pdf", []byte("%PDF"), 1, ErrBroken},
		"broken header": {"a.png", bomb, 0, ErrBroken},
	} {
		if c.file == "a.pdf" {
			needPDF(t)
		}
		at := time.Now()
		if _, err := Look(t.Context(), c.file, c.data, c.page, 100<<10); !errors.Is(err, c.want) || time.Since(at) > readTimeout {
			t.Errorf("%s: %v after %v, want %v", name, err, time.Since(at), c.want)
		}
	}
	var large bytes.Buffer
	if err := jpeg.Encode(&large, image.NewYCbCr(image.Rect(0, 0, 8000, 6000), image.YCbCrSubsampleRatio420), nil); err != nil {
		t.Fatal(err)
	}
	if _, img := seen(t, "48mp.jpg", large.Bytes(), 0, 300<<10); img.Bounds().Dx() != 3200 {
		t.Errorf("a photo of 48 megapixels = %v", img.Bounds())
	}
	if !IsImage("Ảnh.JPEG") || IsImage("a.pdf") || strings.Contains(ErrNoPicture.Message, "docx") {
		t.Error("the kinds of pictures changed")
	}
}
