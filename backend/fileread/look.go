package fileread

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	_ "image/jpeg" // the pictures decode reads
	_ "image/png"
	"os/exec"
	"slices"
	"strconv"
	"strings"

	"github.com/vietbui/chat-quality-agent/imagefit"
	"github.com/vietbui/chat-quality-agent/sandbox"
	_ "golang.org/x/image/webp"
)

// ImageExtensions are the pictures Look takes.
var ImageExtensions = []string{".jpg", ".jpeg", ".png", ".webp"}

// IsImage reports whether name is a picture's.
func IsImage(name string) bool { return slices.Contains(ImageExtensions, Extension(name)) }

const (
	// lookWork names a look in the sandbox.
	lookWork = "look-at-file"
	// maxPictureBytes bounds the picture a look answers with.
	maxPictureBytes = 2 << 20
	// maxPixels of a picture: phones take up to 50 megapixels.
	maxPixels = 60_000_000
	// pageSide is the longer side of a drawn page: about 210 dots an inch of A4.
	pageSide = 2480
	// maxDrawnPage bounds the PNG of a page.
	maxDrawnPage = 64 << 20
)

// Reasons a file is not looked at.
var (
	ErrNoPicture = &Refusal{"no_picture", "chỉ xem được bằng mắt file pdf và ảnh (jpg, png, webp)"}
	ErrPage      = &Refusal{"page", "file không có trang này"}
	ErrPicture   = &Refusal{"picture_size", "ảnh quá lớn để xem: hãy gửi ảnh nhỏ hơn"}
)

// Picture is a page of a PDF, or a photo, as a JPEG for a vision model.
type Picture struct {
	JPEG []byte `json:"jpeg"`
	// Pages the file has; a photo is one.
	Pages int `json:"pages"`
}

type lookRequest struct {
	Name  string `json:"name"`
	Page  int    `json:"page"`
	Bytes int    `json:"bytes"`
}

type lookAnswer struct {
	Picture *Picture `json:"picture,omitempty"`
	Refused *Refusal `json:"refused,omitempty"`
}

func init() { sandbox.Register(lookWork, serveLook) }

func serveLook(head, data []byte) (any, error) {
	var req lookRequest
	if err := json.Unmarshal(head, &req); err != nil {
		return nil, err
	}
	picture, err := look(req, data)
	var refused *Refusal
	switch {
	case errors.As(err, &refused):
		return lookAnswer{Refused: refused}, nil
	case errors.Is(err, imagefit.ErrTooSmall):
		return lookAnswer{Refused: ErrPicture}, nil
	case err != nil:
		return lookAnswer{Refused: ErrBroken}, nil
	}
	return lookAnswer{Picture: &picture}, nil
}

// Look draws page (from 1) of the PDF name, or takes the photo it is, in at
// most maxBytes. A file that cannot be looked at answers with a *Refusal.
func Look(ctx context.Context, name string, data []byte, page, maxBytes int) (Picture, error) {
	var out lookAnswer
	err := inSlot(ctx, func() error {
		return sandbox.Run(ctx, lookWork, sandbox.Bounds{Timeout: readTimeout, Answer: maxPictureBytes},
			lookRequest{Name: name, Page: page, Bytes: maxBytes}, data, &out)
	})
	switch {
	case errors.Is(err, sandbox.ErrEnded):
		return Picture{}, ErrHeavy
	case err != nil:
		return Picture{}, err
	case out.Refused != nil:
		return Picture{}, out.Refused
	case out.Picture == nil:
		return Picture{}, errors.New("fileread: the child gave no picture")
	}
	return *out.Picture, nil
}

// look runs in the child process.
func look(req lookRequest, data []byte) (Picture, error) {
	page := max(req.Page, 1)
	out := Picture{Pages: 1}
	turn := 1
	switch {
	case Extension(req.Name) == ".pdf":
		pages, err := pdfPages(data)
		if err != nil {
			return out, err
		}
		if page > pages {
			return out, ErrPage
		}
		if data, err = drawPage(data, page); err != nil {
			return out, err
		}
		out.Pages = pages
	case !IsImage(req.Name):
		return out, ErrNoPicture
	case page > 1:
		return out, ErrPage
	default:
		turn = orientation(data)
	}
	config, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || config.Width <= 0 || config.Height <= 0 {
		return out, ErrBroken
	}
	if config.Width > maxPixels/config.Height {
		return out, ErrPicture
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return out, ErrBroken
	}
	out.JPEG, err = imagefit.JPEG(context.Background(), upright(img, turn), req.Bytes)
	return out, err
}

// pdfPages counts the pages of a PDF.
func pdfPages(data []byte) (int, error) {
	text, err := poppler(data, 1<<20, "pdfinfo", "-")
	if err != nil {
		return 0, err
	}
	for line := range strings.Lines(string(text)) {
		if count, ok := strings.CutPrefix(line, "Pages:"); ok {
			if n, err := strconv.Atoi(strings.TrimSpace(count)); err == nil && n > 0 {
				return n, nil
			}
		}
	}
	return 0, ErrBroken
}

// drawPage is a page of a PDF as a PNG.
func drawPage(data []byte, page int) ([]byte, error) {
	n := strconv.Itoa(page)
	png, err := poppler(data, maxDrawnPage, "pdftoppm", "-q", "-f", n, "-l", n, "-scale-to", strconv.Itoa(pageSide), "-png", "-")
	if err == nil && len(png) == 0 {
		err = ErrBroken
	}
	return png, err
}

// poppler runs a program of poppler-utils on a PDF, under the limits of this
// child, and reads the first most bytes of what it writes.
func poppler(data []byte, most int, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(context.Background(), name, args...)
	cmd.Stdin = bytes.NewReader(data)
	stdout := sandbox.Buffer{Max: most}
	cmd.Stdout = &stdout
	if err := cmd.Run(); err != nil {
		var exit *exec.ExitError
		switch {
		case errors.Is(err, exec.ErrNotFound):
			return nil, ErrNoPDF
		case !errors.As(err, &exit):
			return nil, err
		case !exit.Exited():
			return nil, ErrHeavy
		case bytes.Contains(data, []byte("/Encrypt")):
			return nil, ErrLocked
		}
		return nil, ErrBroken
	}
	return stdout.Bytes(), nil
}

// orientation is how a phone held the picture (EXIF tag 0x0112, 1 to 8); 1
// when the file does not say.
func orientation(data []byte) int {
	if !bytes.HasPrefix(data, []byte{0xFF, 0xD8}) {
		return 1
	}
	for at := 2; at+4 <= len(data) && data[at] == 0xFF && data[at+1] != 0xDA; {
		size := int(binary.BigEndian.Uint16(data[at+2:]))
		end := at + 2 + size
		if size < 2 || end > len(data) {
			return 1
		}
		if part := data[at+4 : end]; data[at+1] == 0xE1 && bytes.HasPrefix(part, []byte("Exif\x00\x00")) {
			return tiffOrientation(part[6:])
		}
		at = end
	}
	return 1
}

func tiffOrientation(tiff []byte) int {
	var order binary.ByteOrder = binary.LittleEndian
	if bytes.HasPrefix(tiff, []byte("MM")) {
		order = binary.BigEndian
	}
	if len(tiff) < 8 {
		return 1
	}
	at := uint64(order.Uint32(tiff[4:]))
	if at+2 > uint64(len(tiff)) {
		return 1
	}
	for i := range uint64(order.Uint16(tiff[at:])) {
		entry := at + 2 + i*12
		if entry+12 > uint64(len(tiff)) {
			return 1
		}
		if order.Uint16(tiff[entry:]) == 0x0112 {
			if v := int(order.Uint16(tiff[entry+8:])); v >= 1 && v <= 8 {
				return v
			}
			return 1
		}
	}
	return 1
}

// upright shows img as it was seen, given its orientation.
func upright(img image.Image, turn int) image.Image {
	if turn == 1 {
		return img
	}
	return turned{img, turn}
}

// turned is an image seen through an EXIF orientation: nothing is copied.
type turned struct {
	image.Image
	turn int
}

func (t turned) Bounds() image.Rectangle {
	b := t.Image.Bounds()
	if t.turn >= 5 {
		return image.Rect(0, 0, b.Dy(), b.Dx())
	}
	return image.Rect(0, 0, b.Dx(), b.Dy())
}

func (t turned) At(x, y int) color.Color {
	b := t.Image.Bounds()
	right, bottom := b.Dx()-1, b.Dy()-1
	switch t.turn {
	case 2:
		x = right - x
	case 3:
		x, y = right-x, bottom-y
	case 4:
		y = bottom - y
	case 5:
		x, y = y, x
	case 6:
		x, y = y, bottom-x
	case 7:
		x, y = right-y, bottom-x
	case 8:
		x, y = right-y, x
	}
	return t.Image.At(b.Min.X+x, b.Min.Y+y)
}
