package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestBuildRFMSegmentSummary(t *testing.T) {
	rows := []rfmSegmentAggRow{
		{RFMSegment: "Lâu không nhập", Customers: 4, VectorCustomers: 3, Monetary: 200},
		{RFMSegment: "Khách VIP", Customers: 2, VectorCustomers: 2, Monetary: 1000},
		{RFMSegment: "", Customers: 1, VectorCustomers: 0, Monetary: 0},
		{RFMSegment: "Custom Tier", Customers: 1, VectorCustomers: 1, Monetary: 50},
		{RFMSegment: "Khách trung thành", Customers: 3, VectorCustomers: 3, Monetary: 600},
	}
	dueMap := map[string]int64{
		"Khách VIP":         2,
		"Khách trung thành": 1,
	}

	got := buildRFMSegmentSummary(rows, dueMap)
	if len(got) != 5 {
		t.Fatalf("len = %d, want 5: %+v", len(got), got)
	}
	wantOrder := []string{"Khách VIP", "Khách trung thành", "Lâu không nhập", "Custom Tier", ""}
	for i, want := range wantOrder {
		if got[i].Segment != want {
			t.Errorf("idx %d segment = %q, want %q", i, got[i].Segment, want)
		}
	}
	if got[0].DueCustomers != 2 || got[0].Monetary != 1000 {
		t.Errorf("vip summary = %+v", got[0])
	}
	if got[1].DueCustomers != 1 || got[1].VectorCustomers != 3 {
		t.Errorf("loyal summary = %+v", got[1])
	}
}

func TestParseCustomerSegments(t *testing.T) {
	if segs := parseCustomerSegments(""); len(segs) != 0 {
		t.Errorf("empty string = %+v", segs)
	}
	if segs := parseCustomerSegments("not-json"); len(segs) != 0 {
		t.Errorf("invalid json = %+v", segs)
	}
	segs := parseCustomerSegments(`[{"group":"Fullface","share":0.62},{"group":"Găng","share":0.38}]`)
	if len(segs) != 2 || segs[0].Group != "Fullface" || segs[0].Share != 0.62 {
		t.Errorf("parsed = %+v", segs)
	}
}

func TestListRecommendCustomerInsightsValidation(t *testing.T) {
	gin.SetMode(gin.TestMode)
	call := func(url string) (int, map[string]any) {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodGet, url, nil)
		c.Set("tenant_id", "t1")
		ListRecommendCustomerInsights(c)
		var body map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &body)
		return w.Code, body
	}

	if code, body := call("/customer-insights?filter=bogus"); code != http.StatusBadRequest || body["error"] != "invalid_filter" {
		t.Errorf("bad filter = %d %v", code, body)
	}
	if code, body := call("/customer-insights?sort=bogus"); code != http.StatusBadRequest || body["error"] != "invalid_sort" {
		t.Errorf("bad sort = %d %v", code, body)
	}
}
