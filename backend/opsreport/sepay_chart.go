package opsreport

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"regexp"
	"strconv"
	"strings"

	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"

	"github.com/vietbui/chat-quality-agent/cloudifyorders"
)

const (
	sePayChartWidth   = 1200
	sePayChartPadding = 32
	sePayChartRows    = 12
	sePayChartMaxPNG  = 512 << 10
	sePayChartTableY  = 260
	sePayChartRowH    = 43
)

var (
	sePayChartPrimary   = rgb(0x126355)
	sePayChartSecondary = rgb(0x385e96)
	sePayChartTint      = rgb(0xf3f7f6)
	sePayChartDecimal   = regexp.MustCompile(`^[0-9]{1,20}(\.[0-9]{1,6})?$`)
)

// SePayReport contains the totals and series supplied by SePay for a single
// report. A blank amount is unavailable. The renderer never computes totals.
type SePayReport struct {
	Title, Scope, Unit           string
	PrimaryLabel, SecondaryLabel string
	Total, SecondaryTotal        string
	Rows                         []SePayReportRow
	Omitted                      int
}

type SePayReportRow struct {
	Label, Primary, Secondary string
}

type sePayChartValue struct {
	label  string
	length float64
}

func sePayValue(raw string) (sePayChartValue, error) {
	if raw == "" {
		return sePayChartValue{label: "—"}, nil
	}
	if !sePayChartDecimal.MatchString(raw) {
		return sePayChartValue{}, errors.New("số liệu báo cáo SePay không hợp lệ")
	}
	// Use floating point only to draw the bar. Keep the text decimal exact.
	amount, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		return sePayChartValue{}, err
	}
	whole, fraction, _ := strings.Cut(raw, ".")
	whole = strings.TrimLeft(whole, "0")
	if whole == "" {
		whole = "0"
	}
	var label strings.Builder
	for i, c := range whole {
		if i > 0 && (len(whole)-i)%3 == 0 {
			label.WriteByte('.')
		}
		label.WriteRune(c)
	}
	if fraction != "" {
		label.WriteByte(',')
		label.WriteString(fraction)
	}
	return sePayChartValue{label: label.String(), length: amount}, nil
}

// SePayChart draws a private, compact snapshot of aggregated SePay figures.
// All visible bars share a scale, and the table includes their exact values.
func SePayChart(r SePayReport) ([]byte, error) {
	if r.Title == "" || r.PrimaryLabel == "" || r.Unit == "" || r.Total == "" || r.Omitted < 0 {
		return nil, errors.New("thiếu thông tin báo cáo SePay")
	}
	total, err := sePayValue(r.Total)
	if err != nil {
		return nil, err
	}
	secondaryTotal, err := sePayValue(r.SecondaryTotal)
	if err != nil {
		return nil, err
	}
	rows := r.Rows
	omitted := r.Omitted
	if len(rows) > sePayChartRows {
		omitted += len(rows) - sePayChartRows
		rows = rows[:sePayChartRows]
	}
	values := make([][2]sePayChartValue, len(rows))
	hasSecondary := r.SecondaryTotal != ""
	var scale float64
	for i, row := range rows {
		if row.Label == "" || (row.Primary == "" && row.Secondary == "") {
			return nil, errors.New("thiếu thông tin của dòng báo cáo SePay")
		}
		for j, raw := range [2]string{row.Primary, row.Secondary} {
			value, err := sePayValue(raw)
			if err != nil {
				return nil, err
			}
			values[i][j] = value
			scale = max(scale, value.length)
		}
		hasSecondary = hasSecondary || row.Secondary != ""
	}
	if hasSecondary && r.SecondaryLabel == "" {
		return nil, errors.New("thiếu nhãn cột của báo cáo SePay")
	}

	regular, bold, err := cloudifyorders.ReportFonts()
	if err != nil {
		return nil, err
	}
	title, err := opentype.NewFace(bold, &opentype.FaceOptions{Size: 34, DPI: 72})
	if err != nil {
		return nil, err
	}
	defer title.Close()
	label, err := opentype.NewFace(bold, &opentype.FaceOptions{Size: 20, DPI: 72})
	if err != nil {
		return nil, err
	}
	defer label.Close()
	body, err := opentype.NewFace(regular, &opentype.FaceOptions{Size: 18, DPI: 72})
	if err != nil {
		return nil, err
	}
	defer body.Close()

	const (
		tableWidth = sePayChartWidth - 2*sePayChartPadding
		inner      = sePayChartPadding + 18
		valueX     = 480
		secondX    = 798
	)
	tableEnd := sePayChartTableY + (max(1, len(rows))+1)*sePayChartRowH
	height := tableEnd + 60
	if omitted > 0 {
		height += 25
	}
	img := image.NewRGBA(image.Rect(0, 0, sePayChartWidth, height))
	fillRect(img, 0, 0, sePayChartWidth, height, chartSurface)
	text(img, title, sePayChartPadding, 62, chartText, fitText(title, r.Title, tableWidth))
	text(img, body, sePayChartPadding, 95, chartTextMuted, fitText(body, r.Scope, tableWidth))

	cardWidth := tableWidth
	if hasSecondary {
		cardWidth = (tableWidth - 16) / 2
	}
	drawSePayTotal(img, title, label, sePayChartPadding, cardWidth, sePayChartPrimary, r.PrimaryLabel, total.label, r.Unit)
	if hasSecondary {
		drawSePayTotal(img, title, label, sePayChartPadding+cardWidth+16, cardWidth, sePayChartSecondary, r.SecondaryLabel, secondaryTotal.label, r.Unit)
	}

	chartX := 507
	if hasSecondary {
		chartX = 820
	}
	chartW := sePayChartWidth - sePayChartPadding - 18 - chartX
	text(img, label, sePayChartPadding, 241, chartText, "Chi tiết theo kỳ")
	fillRect(img, sePayChartPadding, sePayChartTableY, tableWidth, sePayChartRowH, sePayChartTint)
	headerY := sePayChartTableY + 28
	text(img, label, inner, headerY, chartText, "Kỳ")
	drawSePayRight(img, label, valueX, headerY, sePayChartPrimary, fitText(label, r.PrimaryLabel, 265))
	if hasSecondary {
		drawSePayRight(img, label, secondX, headerY, sePayChartSecondary, fitText(label, r.SecondaryLabel, 265))
	}
	text(img, label, chartX, headerY, chartText, "Biểu đồ cùng thang đo")

	for i, row := range rows {
		y := sePayChartTableY + (i+1)*sePayChartRowH
		fillRect(img, sePayChartPadding, y+sePayChartRowH-1, tableWidth, 1, chartGrid)
		text(img, body, inner, y+27, chartText, fitText(body, row.Label, 122))
		drawSePayRight(img, body, valueX, y+27, chartText, values[i][0].label)
		if hasSecondary {
			drawSePayRight(img, body, secondX, y+27, chartText, values[i][1].label)
			drawSePayBar(img, chartX, y+11, chartW, 8, sePayChartPrimary, values[i][0].length, scale)
			drawSePayBar(img, chartX, y+23, chartW, 8, sePayChartSecondary, values[i][1].length, scale)
		} else {
			drawSePayBar(img, chartX, y+15, chartW, 12, sePayChartPrimary, values[i][0].length, scale)
		}
	}
	if len(rows) == 0 {
		text(img, body, inner, tableEnd-16, chartTextMuted, "SePay chưa trả số liệu chi tiết theo kỳ.")
	}
	if omitted > 0 {
		text(img, body, sePayChartPadding, tableEnd+26, chartTextMuted, fmt.Sprintf("Ảnh hiển thị %d kỳ, còn %d kỳ trong báo cáo.", len(rows), omitted))
		tableEnd += 25
	}
	text(img, body, sePayChartPadding, tableEnd+34, chartTextMuted, "Nguồn SePay · "+fitText(body, r.Unit, 230))

	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	if buf.Len() > sePayChartMaxPNG {
		return nil, errors.New("ảnh báo cáo SePay vượt giới hạn dung lượng")
	}
	return buf.Bytes(), nil
}

func drawSePayTotal(img *image.RGBA, title, label font.Face, x, width int, ink color.RGBA, name, value, unit string) {
	fillRect(img, x, 119, width, 84, sePayChartTint)
	text(img, label, x+18, 149, ink, fitText(label, name+" trong kỳ", width-36))
	if value != "—" {
		value += " " + unit
	}
	maxWidth := width - 36
	if measure(title, value) <= maxWidth {
		text(img, title, x+18, 187, chartText, value)
		return
	}
	text(img, label, x+18, 187, chartText, value)
}

func drawSePayRight(img *image.RGBA, face font.Face, x, y int, ink color.RGBA, value string) {
	text(img, face, x-measure(face, value), y, ink, value)
}

func drawSePayBar(img *image.RGBA, x, y, width, height int, ink color.RGBA, value, scale float64) {
	fillRect(img, x, y, width, height, sePayChartTint)
	if value > 0 && scale > 0 {
		fillRect(img, x, y, max(1, int(value/scale*float64(width))), height, ink)
	}
}
