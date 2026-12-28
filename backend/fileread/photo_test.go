package fileread

import (
	"bytes"
	"encoding/binary"
	"image/jpeg"
	"math/rand/v2"
	"testing"
)

func TestPhoto(t *testing.T) {
	small := held(asJPEG(t, halves(80, 40)), binary.BigEndian, 6)
	if got, err := Photo(small, len(small)); err != nil || !bytes.Equal(got, small) {
		t.Errorf("a small one was changed: %v", err)
	}
	// Half of it noise, so that it weighs like a photo.
	photo := halves(3000, 2000)
	random := rand.New(rand.NewPCG(1, 2))
	for i := range photo.Pix {
		if i%4 != 3 {
			photo.Pix[i] = photo.Pix[i]/2 + byte(random.UintN(100))
		}
	}
	const limit = 500_000
	data := held(asJPEG(t, photo), binary.LittleEndian, 6)
	if len(data) <= limit {
		t.Fatalf("the photo weighs only %d", len(data))
	}
	got, err := Photo(data, limit)
	if err != nil || len(got) > limit {
		t.Fatalf("%d bytes, %v", len(got), err)
	}
	drawn, err := jpeg.Decode(bytes.NewReader(got))
	if err != nil {
		t.Fatal(err)
	}
	if size := drawn.Bounds(); size.Dy() <= size.Dx() || !isRed(drawn, size.Dx()/2, 20) || isRed(drawn, size.Dx()/2, size.Dy()-20) {
		t.Errorf("not upright: %v", size)
	}
	if _, err := Photo([]byte("no picture"), limit); err == nil {
		t.Error("no picture was taken for one")
	}
}
