package opsreport

import (
	"bytes"
	"image/color"
	"image/png"
	"strings"
	"testing"
)

func TestSePayChartUsesConsistentScaleAndCapsRows(t *testing.T) {
	r := SePayReport{
		Title: "Báo cáo dòng tiền SePay",
		Scope: "Từ 01/12/2026 đến 14/12/2026 · Tất cả tài khoản được cấp quyền",
		Unit:  "VND", PrimaryLabel: "Tiền vào", SecondaryLabel: "Tiền ra",
		Total: "123456789000001.27",
		Rows: []SePayReportRow{
			{Label: "01/12", Primary: "87500000", Secondary: "43750000"},
			{Label: "02/12", Primary: "0"},
		},
	}
	for i := 0; i < 15; i++ {
		r.Rows = append(r.Rows, SePayReportRow{Label: "03/12", Primary: "3000000"})
	}
	out, err := SePayChart(r)
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(out))
	if err != nil {
		t.Fatal(err)
	}
	if img.Bounds().Dx() != sePayChartWidth || img.Bounds().Dy() != sePayChartTableY+(sePayChartRows+1)*sePayChartRowH+85 || len(out) > sePayChartMaxPNG {
		t.Fatalf("unexpected PNG dimensions or size: %v, %d bytes", img.Bounds(), len(out))
	}
	pixel := func(x, y int) color.RGBA { return color.RGBAModel.Convert(img.At(x, y)).(color.RGBA) }
	primaryY := sePayChartTableY + sePayChartRowH + 11
	secondaryY := primaryY + 12
	if pixel(1100, primaryY) != sePayChartPrimary || pixel(850, secondaryY) != sePayChartSecondary ||
		pixel(1100, secondaryY) != sePayChartTint || pixel(850, primaryY+sePayChartRowH) != sePayChartTint ||
		pixel(850, secondaryY+sePayChartRowH) != sePayChartTint {
		t.Fatal("bars are not correctly scaled, or a zero/missing value drew a bar")
	}
}

func TestSePayChartPreservesDecimalText(t *testing.T) {
	value, err := sePayValue("123456789000001.270")
	if err != nil || value.label != "123.456.789.000.001,270" {
		t.Fatalf("unexpected exact label %q, err %v", value.label, err)
	}
	for _, malformed := range []string{"-1", "1e6", "1.234,56", strings.Repeat("9", 21), "1.0000001"} {
		if _, err := sePayValue(malformed); err == nil {
			t.Fatalf("accepted malformed or unsupported amount %q", malformed)
		}
	}
	blank, err := sePayValue("")
	if err != nil || blank.label != "—" {
		t.Fatalf("missing amount must display a dash: %+v, %v", blank, err)
	}
}

func TestSePayChartCanShowTotalsWhenTimelineIsEmpty(t *testing.T) {
	png, err := SePayChart(SePayReport{Title: "Dòng tiền", Unit: "VND", PrimaryLabel: "Tiền vào", Total: "0"})
	if err != nil || len(png) == 0 {
		t.Fatalf("empty timeline with a verified zero total should still produce a report: %v", err)
	}
}
