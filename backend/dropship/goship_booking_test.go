package dropship

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/vietbui/chat-quality-agent/db/models"
)

func goshipReply(status int, body string) (*http.Response, error) {
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func TestGoshipLocationsUseTheNewTwoLevelList(t *testing.T) {
	var calls atomic.Int32
	client := &http.Client{Transport: inboxTransport(func(req *http.Request) (*http.Response, error) {
		calls.Add(1)
		if req.Header.Get("Authorization") != "Bearer tok" {
			t.Errorf("missing token: %v", req.Header)
		}
		switch req.URL.String() {
		case "https://loc.test/api/v2/cities?new_location=1":
			return goshipReply(200, `{"code":200,"data":[{"id":"700","name":"TP Hồ Chí Minh"},{"id":"100","name":"Hà Nội"},{"id":"bad id","name":"x"}],"meta":{"new_location":1}}`)
		case "https://loc.test/api/v2/cities/100/wards":
			return goshipReply(200, `{"code":200,"data":[{"id":10010,"name":"Phường Ba Đình","city_id":"100"},{"id":"99","name":"Khác tỉnh","city_id":"700"}]}`)
		}
		t.Errorf("unexpected %s", req.URL)
		return goshipReply(404, `{}`)
	})}
	ctx := context.Background()
	provinces, err := goshipLocations(ctx, client, "https://loc.test/api/v2", "tok", "")
	if err != nil || len(provinces) != 2 || provinces[0].Name != "Hà Nội" || provinces[0].Code != "100" {
		t.Fatalf("provinces = %+v, %v", provinces, err)
	}
	wards, err := goshipLocations(ctx, client, "https://loc.test/api/v2", "tok", "100")
	if err != nil || len(wards) != 1 || wards[0].Code != "10010" {
		t.Fatalf("wards = %+v, %v", wards, err)
	}
	if _, err := goshipLocations(ctx, client, "https://loc.test/api/v2", "tok", ""); err != nil || calls.Load() != 2 {
		t.Fatalf("lists are cached: %d calls, %v", calls.Load(), err)
	}
	if _, err := goshipLocations(ctx, client, "https://loc.test/api/v2", "tok", "../x"); !errors.Is(err, errInvalid) {
		t.Fatalf("a bad parent never reaches the source: %v", err)
	}
}

func TestGoshipQuotesPriceEveryCarrierCheapestFirst(t *testing.T) {
	client := &http.Client{Transport: inboxTransport(func(req *http.Request) (*http.Response, error) {
		var body struct {
			Shipment map[string]any `json:"shipment"`
		}
		if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		parcel, _ := body.Shipment["parcel"].(map[string]any)
		from, _ := body.Shipment["address_from"].(map[string]any)
		if req.URL.Path != "/api/v2/rates" || body.Shipment["new_location"] != 1.0 || body.Shipment["payer"] != 1.0 ||
			parcel["cod"] != 0.0 || parcel["weight"] != 750.0 || from["city"] != "100" || from["ward"] != "10010" {
			t.Errorf("rate request %s %+v", req.URL.Path, body.Shipment)
		}
		// Goship may send the sorted list as an object with numeric keys.
		return goshipReply(200, `{"code":200,"data":{
			"1":{"id":"Ymo=","rate":"Ymo=","carrier_name":"J&T Express","carrier_short_name":"jnt","service":"Chuẩn","total_fee":"25000","own_account":1},
			"0":{"id":"Z2g=","rate":"Z2g=","carrier_name":"Giao hàng nhanh","carrier_short_name":"ghnv3","service":"Nhanh","expected":"2 ngày","total_fee":19540,"insurance_fee":0,"remote_area_fee":3000,"report":{"success_percent":88.64}},
			"2":{"id":"bad rate!","carrier_name":"X","total_fee":1}
		}}`)
	})}
	quotes, err := goshipQuotes(context.Background(), client, "https://rate.test/api/v2", "tok", QuoteInput{
		Sender:    Address{ProvinceCode: "100", WardCode: "10010"},
		Recipient: Address{ProvinceCode: "700", WardCode: "70010"},
		Parcel:    Parcel{WeightGrams: 750, LengthCM: 10, WidthCM: 10, HeightCM: 10},
	})
	if err != nil || len(quotes) != 2 {
		t.Fatalf("quotes = %+v, %v", quotes, err)
	}
	first, second := quotes[0], quotes[1]
	if first.ID != "Z2g=" || first.Carrier != "ghn" || first.Fee != 19540 || first.SuccessRate == nil || *first.SuccessRate != 88.6 ||
		first.Fees["remote_area_fee"] != 3000 || first.Fees["insurance_fee"] != 0 {
		t.Fatalf("first quote %+v", first)
	}
	if second.Carrier != "jnt" || !second.OwnAccount || second.Fee != 25000 {
		t.Fatalf("second quote %+v", second)
	}
}

func TestCreateGoshipBooksTheQuoteAndCleansUpCarrierErrors(t *testing.T) {
	input := Input{
		Quote:     "Z2g=",
		Sender:    Address{Name: "Shop", Phone: "0913131313", Address: "195 Thạch Bàn", ProvinceCode: "100", WardCode: "10010"},
		Recipient: Address{Name: "B", Phone: "0912121212", Address: "51 Lê Đại Hành", ProvinceCode: "700", WardCode: "70010"},
		Parcel:    Parcel{Description: "Áo", WeightGrams: 220, LengthCM: 15, WidthCM: 15, HeightCM: 15, DeclaredValue: 500000},
	}
	book := func(reply func(*http.Request) (*http.Response, error)) (CarrierOrder, error, []string) {
		var seen []string
		client := &http.Client{Transport: inboxTransport(func(req *http.Request) (*http.Response, error) {
			seen = append(seen, req.Method+" "+req.URL.Path)
			if req.Method == http.MethodPost {
				var body struct {
					Shipment struct {
						NewLocation int               `json:"new_location"`
						Rate        string            `json:"rate"`
						Payer       int               `json:"payer"`
						OrderID     string            `json:"order_id"`
						To          map[string]string `json:"address_to"`
						Parcel      map[string]any    `json:"parcel"`
					} `json:"shipment"`
				}
				if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
					t.Fatal(err)
				}
				s := body.Shipment
				if s.NewLocation != 1 || s.Rate != "Z2g=" || s.Payer != 1 || s.OrderID != "DSREF" || s.To["ward"] != "70010" ||
					s.To["street"] != "51 Lê Đại Hành" || s.Parcel["cod"] != 0.0 || s.Parcel["amount"] != 500000.0 || s.Parcel["metadata"] != "Áo" {
					t.Errorf("booking body %+v", s)
				}
			}
			return reply(req)
		})}
		order, err := createGoship(context.Background(), client, "https://book.test/api/v2", "tok", "DSREF", input)
		return order, err, seen
	}

	order, err, _ := book(func(*http.Request) (*http.Response, error) {
		return goshipReply(200, `{"code":200,"status":"success","data":[],"id":"GSL9VBJ2Y6","new_location":1,"shipment_status":901,
			"shipment_status_txt":"Chờ lấy hàng","cod":0,"fee":25000,"tracking_number":"GA6NWFXL","carrier":"Giao Hàng Nhanh (v3)",
			"carrier_short_name":"ghnv3","sorting_code":"HN01-01-02"}`)
	})
	if err != nil || order.Code != "GSL9VBJ2Y6" || order.Status != "901" || order.Carrier != "ghn" || order.TrackingCode != "GA6NWFXL" ||
		order.Fee != nil || !order.BillingTermsUnknown || order.BillingTermsMismatch || order.Details["sorting_code"] != "HN01-01-02" {
		t.Fatalf("booked %+v, %v", order, err)
	}

	// A carrier refusal after Goship accepted: the order can be booked
	// again once CQA has recorded and cancelled the attempt (see abandon.go).
	_, err, seen := book(func(req *http.Request) (*http.Response, error) {
		return goshipReply(200, `{"code":200,"id":"GSERR1","shipment_status":900,"carrier_error":"Sai số điện thoại người nhận"}`)
	})
	var abandoned *abandonedBooking
	if !errors.Is(err, errCarrierRejected) || !errors.As(err, &abandoned) || abandoned.Code != "GSERR1" ||
		!strings.Contains(err.Error(), "Sai số điện thoại") || len(seen) != 1 {
		t.Fatalf("carrier error: %v, %v", err, seen)
	}
	if reason := rejectionReason(err); reason != "Goship: Sai số điện thoại người nhận" {
		t.Fatalf("reason = %q", reason)
	}
	for _, code := range []string{"", "invalid code", strings.Repeat("A", 101)} {
		_, err, _ := book(func(*http.Request) (*http.Response, error) {
			return inboxJSON(map[string]any{"code": 200, "id": code, "carrier_error": "Hãng từ chối"})
		})
		var unconfirmed goshipBookingUnconfirmed
		if !errors.As(err, &unconfirmed) || errors.Is(err, errCarrierRejected) {
			t.Errorf("carrier error without a usable ID is unconfirmed, got %v", err)
		}
	}
	var deleted []string
	cancelClient := &http.Client{Transport: inboxTransport(func(req *http.Request) (*http.Response, error) {
		deleted = append(deleted, req.Method+" "+req.URL.Path)
		if strings.HasSuffix(req.URL.Path, "/GSGONE") {
			return goshipReply(404, `{"code":404,"status":"Error","data":"Resource Not Found","message":"Not Found"}`)
		}
		return goshipReply(200, `{"code":200,"status":"success"}`)
	})}
	if err := goshipCancel(context.Background(), cancelClient, "https://book.test/api/v2", "tok", "GSERR1"); err != nil ||
		len(deleted) != 1 || deleted[0] != "DELETE /api/v2/shipments/GSERR1" {
		t.Fatalf("cancel: %v, %v", err, deleted)
	}
	if err := goshipCancel(context.Background(), cancelClient, "https://book.test/api/v2", "tok", "GSGONE"); err != nil {
		t.Fatalf("a shipment Goship no longer has is cancelled: %v", err)
	}
	for _, test := range []struct {
		status int
		body   string
		ok     bool
	}{
		{204, ``, true},
		{200, `{"code":200,"status":"success"}`, true},
		{200, `{"code":404,"status":"Error","data":"Resource Not Found"}`, true},
		// The live API (sandbox, 2026-12) answers a second delete like this.
		{404, `{"code":404,"status":"error","data":[],"message":"Resource Not Found"}`, true},
		{404, `{"code":404,"status":"error","data":[],"message":"Not Found"}`, false},
		{200, `{"code":400,"status":"error","message":"Không thể hủy"}`, false},
		{200, `{"code":200}`, false},
		{200, `{"code":200.4,"status":"success"}`, false},
		{200, `{}`, false},
		{200, ``, false},
		{404, `{"code":404}`, false},
		{422, `{"code":422}`, false},
		{401, `{}`, false},
		{403, `{}`, false},
		{429, `{}`, false},
		{502, `bad gateway`, false},
		{200, `not json`, false},
	} {
		client := &http.Client{Transport: inboxTransport(func(*http.Request) (*http.Response, error) {
			return goshipReply(test.status, test.body)
		})}
		err := goshipCancel(context.Background(), client, "https://book.test/api/v2", "tok", "GSX")
		if (err == nil) != test.ok {
			t.Errorf("cancel answered %d %s: %v", test.status, test.body, err)
		}
	}
	refusalClient := &http.Client{Transport: inboxTransport(func(*http.Request) (*http.Response, error) {
		return goshipReply(200, `{"code":422,"status":"error","message":"Không thể hủy"}`)
	})}
	var cancelRefusal *carrierHTTPError
	if err := goshipCancel(context.Background(), refusalClient, "https://book.test/api/v2", "tok", "GSX"); !errors.As(err, &cancelRefusal) || cancelRefusal.Status != 422 {
		t.Fatalf("explicit refusal must remain available for staff review: %v", err)
	}
	row := models.DropshipShipment{}
	for _, code := range []string{"GSERR1", "GSERR2", "GSERR1", "GS ERR"} {
		row.Details, _ = mergeDetails(row.Details, map[string]any{detailAbandoned: withCode(abandonedCodes(row), code, true)})
	}
	if !abandonedCode(row, "GSERR1") || !abandonedCode(row, "GSERR2") || abandonedCode(row, "GSOK") || abandonedCode(row, "") ||
		len(abandonedCodes(row)) != 2 || ViewOf(row).DetailValues != nil {
		t.Fatalf("abandoned codes = %s", row.Details)
	}
	// A long history keeps its newest codes whole, within what details keep.
	var long []string
	for i := range 40 {
		long = strings.Fields(withCode(long, fmt.Sprintf("GS%030d", i), true))
	}
	if joined := strings.Join(long, " "); len(joined) > codeListBudget || long[len(long)-1] != fmt.Sprintf("GS%030d", 39) || len(long[0]) != 32 {
		t.Fatalf("bounded list = %q", joined)
	}

	if _, err, _ := book(func(*http.Request) (*http.Response, error) {
		return goshipReply(422, `{"code":422,"status":"error","data":{"errors":{"shipment.rate":["Rate hết hạn"]}}}`)
	}); !errors.Is(err, errCarrierRejected) || rejectionReason(err) != "" {
		t.Fatalf("validation refusal must allow a retry: %v", err)
	}
	if reason := rejectionReason(fmt.Errorf("%w: GHTK: %s", errCarrierRejected, "Sai địa chỉ")); reason != "GHTK: Sai địa chỉ" {
		t.Fatalf("direct carrier reason = %q", reason)
	}
	if _, err, _ := book(func(*http.Request) (*http.Response, error) {
		return goshipReply(502, `bad gateway`)
	}); err == nil || errors.Is(err, errCarrierRejected) {
		t.Fatalf("an unknown outcome stays unconfirmed: %v", err)
	}
}

func TestBookingValidationFollowsTheCatalog(t *testing.T) {
	sandbox := true
	base := func() Input {
		return Input{
			Sandbox: &sandbox, RequestID: "6f1c2a5e-4a7b-4c1d-9e2f-0a1b2c3d4e5f", Provider: "goship", CustomerCode: "S1", OrderReference: "SO-1",
			Quote:     "Z2g=",
			Sender:    Address{Name: "Shop", Phone: "0913131313", Address: "195 Thạch Bàn", Province: "Hà Nội", Ward: "Ba Đình", ProvinceCode: "100", WardCode: "10010"},
			Recipient: Address{Name: "B", Phone: "0912121212", Address: "51 Lê Đại Hành", Province: "HCM", Ward: "Sài Gòn", ProvinceCode: "700", WardCode: "70010"},
			Parcel:    Parcel{Description: "Áo", WeightGrams: 220, LengthCM: 15, WidthCM: 15, HeightCM: 15},
		}
	}
	if input := base(); validateInput(&input) != nil {
		t.Fatal("a complete Goship booking is valid")
	}
	for name, change := range map[string]func(*Input){
		"no quote":            func(in *Input) { in.Quote = "" },
		"bad quote":           func(in *Input) { in.Quote = "a b" },
		"no sender":           func(in *Input) { in.Sender = Address{} },
		"no ward code":        func(in *Input) { in.Recipient.WardCode = "" },
		"old 3-level address": func(in *Input) { in.Recipient.DistrictCode = "100100" },
		"quote for a direct carrier": func(in *Input) {
			in.Provider = "ghn"
			in.Sender = Address{}
		},
	} {
		input := base()
		change(&input)
		if validateInput(&input) == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// Reading a booking back by its reference passes over attempts CQA
// abandoned, which Goship keeps under the same order id.
func TestGoshipLookupSkipsAbandonedAttempts(t *testing.T) {
	client := &http.Client{Transport: inboxTransport(func(req *http.Request) (*http.Response, error) {
		return goshipReply(200, `{"code":200,"data":[
			{"id":"GSERR1","order_id":"DSREF","status_code":1000,"status_text":"Lỗi"},
			{"id":"GSOK2","order_id":"DSREF","status_code":901,"status_text":"Chờ lấy hàng"}]}`)
	})}
	order, err := lookupGoship(context.Background(), client, "https://book.test/api/v2", "tok", "DSREF", "", "GSERR1")
	if err != nil || order.Code != "GSOK2" {
		t.Fatalf("lookup = %+v, %v", order, err)
	}
	if order, err := lookupGoship(context.Background(), client, "https://book.test/api/v2", "tok", "DSREF", ""); err != nil || order.Code != "GSERR1" {
		t.Fatalf("lookup without skips = %+v, %v", order, err)
	}
}

// A source that reports a booking did not go through (Goship's "Đơn lỗi")
// stops billing for finance review.
func TestVoidStatusStopsBilling(t *testing.T) {
	row := models.DropshipShipment{Provider: "goship", DebtState: "awaiting_fee"}
	if !needsCarrierFeeReview(row, CarrierOrder{Status: "1000"}) || needsCarrierFeeReview(row, CarrierOrder{Status: "903"}) {
		t.Fatal("a void status must stop billing, a normal one must not")
	}
	row.Sandbox = true
	if needsCarrierFeeReview(row, CarrierOrder{Status: "1000"}) {
		t.Fatal("sandbox shipments are never billed")
	}
}
