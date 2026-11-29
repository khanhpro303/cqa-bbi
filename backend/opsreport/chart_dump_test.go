package opsreport

import (
	"os"
	"testing"
)

func TestDumpChart(t *testing.T) {
	out := os.Getenv("OPS_CHART_OUT")
	if out == "" {
		t.Skip()
	}
	on := 82.0
	med := 190.0
	qc := 7.4
	r := &Report{Date: "2026-11-28", Messenger: MessengerSection{Included: true, Pages: []PageReport{
		{Name: "BBI Mũ bảo hiểm chính hãng", Conversations: 64, CustomerMessages: 412, AgentMessages: 380,
			LeadMessages: map[string]int{"converted": 40, "high": 90, "medium": 120, "low": 80, "spam": 12, "unknown": 70}, Unanalyzed: 9,
			Quality: &PageQuality{OnTimePercent: &on, MedianSeconds: &med, Overdue: 3, QCAverageScore: &qc}},
		{Name: "BBI Sỉ toàn quốc", Conversations: 21, CustomerMessages: 150, AgentMessages: 101,
			LeadMessages: map[string]int{"high": 30, "medium": 60, "low": 40, "unknown": 20}},
		{Name: "BBI Outlet", Conversations: 3, CustomerMessages: 9, AgentMessages: 4, LeadMessages: map[string]int{"unknown": 9}},
	}}}
	img, err := MessengerChart(r)
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(out, img, 0o644)
}
