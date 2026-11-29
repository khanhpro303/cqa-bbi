package opsreport

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"time"

	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
	"golang.org/x/text/unicode/norm"

	"github.com/vietbui/chat-quality-agent/cloudifyorders"
)

// Lead level colors: an ordinal blue ramp from "converted" (darkest) to
// "low" (validated: monotone lightness, light end >= 2:1 on white), then two
// neutral grays for spam and not yet classified. Every segment also has its
// label in the legend and, when it fits, its count inside the bar.
var leadColors = map[string]color.RGBA{
	"converted": rgb(0x0e3d7e), "high": rgb(0x1b64be), "medium": rgb(0x338ced), "low": rgb(0x84b9f3),
	"spam": rgb(0x9c9c9c), "unknown": rgb(0xd6d6d6),
}

var (
	chartSurface   = rgb(0xffffff)
	chartText      = rgb(0x191919)
	chartTextMuted = rgb(0x666666)
	chartGrid      = rgb(0xe6e6e6)
)

func rgb(v uint32) color.RGBA {
	return color.RGBA{R: uint8(v >> 16), G: uint8(v >> 8), B: uint8(v), A: 255}
}

// ErrNoChartData means no page had Messenger messages in the day.
var ErrNoChartData = errors.New("không có tin nhắn Messenger để vẽ biểu đồ")

const (
	chartWidth   = 1200
	chartPad     = 48
	chartLabelW  = 300
	chartBarH    = 40
	chartRowH    = 104
	chartMaxRows = 12
)

// MessengerChart draws customer messages per page as horizontal bars, each
// split by lead potential, with the response-time line of the page below
// its bar. One axis, shared scale across pages.
func MessengerChart(r *Report) ([]byte, error) {
	pages := []PageReport{}
	maxMsgs := 0
	for _, p := range r.Messenger.Pages {
		if p.CustomerMessages == 0 {
			continue
		}
		pages = append(pages, p)
		maxMsgs = max(maxMsgs, p.CustomerMessages)
	}
	if len(pages) == 0 {
		return nil, ErrNoChartData
	}
	others := 0
	if len(pages) > chartMaxRows {
		others = len(pages) - chartMaxRows
		pages = pages[:chartMaxRows]
	}
	regular, bold, err := cloudifyorders.ReportFonts()
	if err != nil {
		return nil, err
	}
	faces := map[string]font.Face{}
	for name, spec := range map[string]struct {
		f    *opentype.Font
		size float64
	}{"title": {bold, 32}, "label": {bold, 22}, "body": {regular, 20}, "small": {regular, 18}, "seg": {bold, 18}} {
		face, err := opentype.NewFace(spec.f, &opentype.FaceOptions{Size: spec.size, DPI: 72, Hinting: font.HintingNone})
		if err != nil {
			return nil, err
		}
		defer face.Close()
		faces[name] = face
	}

	top := 150
	height := top + len(pages)*chartRowH + 90
	if others > 0 {
		height += 30
	}
	img := image.NewRGBA(image.Rect(0, 0, chartWidth, height))
	draw.Draw(img, img.Bounds(), &image.Uniform{chartSurface}, image.Point{}, draw.Src)

	date := r.Date
	if d, err := time.Parse("2006-01-02", r.Date); err == nil {
		date = d.Format("02/01/2006")
	}
	text(img, faces["title"], chartPad, 64, chartText, "Tin nhắn khách Messenger theo mức tiềm năng")
	text(img, faces["body"], chartPad, 98, chartTextMuted, "Ngày "+date+" · số tin khách trong ngày, chia theo tiềm năng của hội thoại (AI Messenger Insights)")

	// Legend, in level order.
	x := chartPad
	for _, l := range LeadLevels {
		fillRect(img, x, top-30, 18, 18, leadColors[l])
		x += 26
		x += text(img, faces["small"], x, top-15, chartText, LeadLevelNames[l]) + 22
	}

	barX := chartPad + chartLabelW
	barW := chartWidth - barX - chartPad - 90
	for i, p := range pages {
		y := top + 20 + i*chartRowH
		text(img, faces["label"], chartPad, y+28, chartText, fitText(faces["label"], p.Name, chartLabelW-24))
		text(img, faces["small"], chartPad, y+52, chartTextMuted, fmt.Sprintf("%d hội thoại · %d tin NV", p.Conversations, p.AgentMessages))
		// Recessive track for the shared scale.
		fillRect(img, barX, y+chartBarH+2, barW, 1, chartGrid)
		total := p.CustomerMessages
		width := max(4, barW*total/maxMsgs)
		cx := barX
		levels := []string{}
		for _, l := range LeadLevels {
			if p.LeadMessages[l] > 0 {
				levels = append(levels, l)
			}
		}
		used := 0
		for k, l := range levels {
			n := p.LeadMessages[l]
			w := width * n / total
			if k == len(levels)-1 {
				w = width - used
			}
			used += w
			segW := w
			if k < len(levels)-1 && segW > 2 {
				segW -= 2 // 2px surface gap between segments
			}
			fillRect(img, cx, y+2, segW, chartBarH, leadColors[l])
			label := fmt.Sprint(n)
			if lw := measure(faces["seg"], label); lw+12 <= segW {
				ink := chartSurface
				if l == "low" || l == "unknown" || l == "spam" {
					ink = chartText
				}
				text(img, faces["seg"], cx+(segW-lw)/2, y+2+chartBarH/2+7, ink, label)
			}
			cx += w
		}
		text(img, faces["label"], barX+width+12, y+2+chartBarH/2+8, chartText, fmt.Sprint(total))
		if line := qualityLine(p); line != "" {
			text(img, faces["small"], barX, y+chartBarH+30, chartTextMuted, line)
		}
	}
	footY := top + 20 + len(pages)*chartRowH + 20
	if others > 0 {
		text(img, faces["small"], chartPad, footY, chartTextMuted, fmt.Sprintf("+ %d Fanpage ít tin hơn không hiển thị", others))
		footY += 30
	}
	text(img, faces["small"], chartPad, footY, chartTextMuted, "Phản hồi: tỷ lệ đúng hạn và thời gian phản hồi trung vị trong giờ trực (Chất lượng CSKH).")

	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func qualityLine(p PageReport) string {
	q := p.Quality
	parts := []string{}
	if q != nil {
		if q.OnTimePercent != nil {
			parts = append(parts, fmt.Sprintf("Đúng hạn %.0f%%", *q.OnTimePercent))
		}
		if q.MedianSeconds != nil {
			parts = append(parts, "trung vị "+duration(*q.MedianSeconds))
		}
		if q.Overdue > 0 {
			parts = append(parts, fmt.Sprintf("%d quá hạn", q.Overdue))
		}
		if q.QCAverageScore != nil {
			parts = append(parts, fmt.Sprintf("QC %.1f", *q.QCAverageScore))
		}
	}
	if p.Unanalyzed > 0 {
		parts = append(parts, fmt.Sprintf("%d chưa phân loại", p.Unanalyzed))
	}
	out := ""
	for i, s := range parts {
		if i > 0 {
			out += " · "
		}
		out += s
	}
	return out
}

func fillRect(img *image.RGBA, x, y, w, h int, c color.RGBA) {
	if w <= 0 || h <= 0 {
		return
	}
	draw.Draw(img, image.Rect(x, y, x+w, y+h), &image.Uniform{c}, image.Point{}, draw.Src)
}

// text draws s with its baseline at y and returns its width.
func text(img *image.RGBA, face font.Face, x, y int, c color.RGBA, s string) int {
	s = norm.NFC.String(s)
	d := &font.Drawer{Dst: img, Src: &image.Uniform{c}, Face: face, Dot: fixed.P(x, y)}
	d.DrawString(s)
	return d.MeasureString(s).Ceil()
}

func measure(face font.Face, s string) int {
	return font.MeasureString(face, norm.NFC.String(s)).Ceil()
}

// fitText shortens s with an ellipsis until it fits width pixels.
func fitText(face font.Face, s string, width int) string {
	if measure(face, s) <= width {
		return s
	}
	r := []rune(s)
	for len(r) > 1 {
		r = r[:len(r)-1]
		if c := string(r) + "…"; measure(face, c) <= width {
			return c
		}
	}
	return string(r)
}
