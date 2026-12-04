package reconciliation

import "testing"

func TestReconciliationReportPeriodFromConfiguredTitle(t *testing.T) {
	pattern, err := compilePeriodRegexp(`BÁO CÁO DOANH SỐ THUẦN & CASHBACK 10% KỲ THÁNG (?P<month>[0-9]{1,2})/(?P<year>[0-9]{4})`)
	if err != nil {
		t.Fatal(err)
	}
	const title = "BÁO CÁO DOANH SỐ THUẦN & CASHBACK 10% KỲ THÁNG "
	if period, ok := readReportPeriod(title+"8/2026", pattern); !ok || period != "2026-08" {
		t.Fatalf("unexpected period %q, %t", period, ok)
	}
	for _, cell := range []string{
		title + "13/2026", title + "8/0000", title + "8/2026 và 9/2026",
		"Nội dung khác. " + title + "8/2026", "8/2026",
	} {
		if period, ok := readReportPeriod(cell, pattern); ok || period != "" {
			t.Errorf("accepted mismatched title %q", cell)
		}
	}
	if period, ok := readReportPeriod("2026-08", nil); !ok || period != "2026-08" {
		t.Fatalf("ISO period behavior changed: %q, %t", period, ok)
	}
}

func TestReconciliationReportPeriodRejectsMisconfiguredCaptures(t *testing.T) {
	for _, pattern := range []string{
		`[0-9]{4}-[0-9]{2}`, `(?P<month>[0-9]+)/(?P<month>[0-9]+)`,
		`(?P<month>[0-9]+)/(?P<year>[0-9]+)(.*)`, `(`,
	} {
		if _, err := compilePeriodRegexp(pattern); err == nil {
			t.Errorf("accepted invalid config %q", pattern)
		}
	}
}
