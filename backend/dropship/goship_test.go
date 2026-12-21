package dropship

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
)

// The documented sample of a Goship status webhook.
const goshipSample = `{
  "gcode": "GS6ZE234V6",
  "new_location": 0,
  "code": "GAPBLXAE",
  "order_id": "SML-003749",
  "weight": "2360.0000000000005",
  "fee": "35650",
  "cod": "0",
  "payer": "0",
  "status": "901",
  "status_text": "Chờ lấy hàng",
  "message": "Chờ shipper qua lấy hàng",
  "tracking_url": "https://donhang.ghn.vn/?order_code=GAPBLXAE",
  "description": "Shipper đang trên đường đến lấy hàng",
  "sorting_code": "GAPBLXAE",
  "return_sorting_code": "HN-01-01-TM01",
  "is_return": 0,
  "is_part_delivery": 0,
  "is_lost"  : 0,
  "carrier_short_name": "ghn",
  "amount_return_shop": -35650,
  "update_time": 1735700400
}`

func TestGoshipSignatureAcceptsRawCompactAndPHPForms(t *testing.T) {
	secret := []byte("bestshop_secret_with_enough_length")
	body := []byte(goshipSample)
	if !verifyGoshipSignature(body, signGoship(body, secret), secret) {
		t.Fatal("raw body signature rejected")
	}
	// PHP's json_encode of the decoded payload: compact, "/" and Vietnamese escaped.
	php, err := phpJSONEncode(body)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(php), `https:\/\/donhang.ghn.vn`) || !strings.Contains(string(php), `Ch\u1edd l\u1ea5y h\u00e0ng`) {
		t.Fatalf("php form = %s", php)
	}
	if !verifyGoshipSignature(body, signGoship(php, secret), secret) {
		t.Fatal("PHP json_encode signature rejected")
	}
	mac := hmac.New(sha256.New, secret)
	mac.Write(body)
	if !verifyGoshipSignature(body, strings.ToUpper(hex.EncodeToString(mac.Sum(nil))), secret) {
		t.Fatal("hex signature rejected")
	}
	for _, wrong := range []string{"", signGoship(body, []byte("other-secret-other-secret")), signGoship([]byte(`{"gcode":"X"}`), secret)} {
		if verifyGoshipSignature(body, wrong, secret) {
			t.Fatalf("signature %q accepted", wrong)
		}
	}
	tampered := []byte(strings.Replace(goshipSample, `"fee": "35650"`, `"fee": "1"`, 1))
	if verifyGoshipSignature(tampered, signGoship(body, secret), secret) {
		t.Fatal("tampered body accepted")
	}
}

func TestGoshipEventMapsSampleWithoutCarrierSpecificCode(t *testing.T) {
	event, err := parseGoshipEvent([]byte(goshipSample))
	if err != nil {
		t.Fatal(err)
	}
	order, err := event.order()
	if err != nil {
		t.Fatal(err)
	}
	if order.Code != "GS6ZE234V6" || order.Reference != "SML-003749" || order.Status != "901" || order.Carrier != "ghn" ||
		order.TrackingCode != "GAPBLXAE" || order.StatusLabel != "Chờ lấy hàng" || order.Source != sourceWebhook {
		t.Fatalf("order = %+v", order)
	}
	if order.Fee == nil || *order.Fee != 35650 || order.UpdatedAt == nil || order.UpdatedAt.Unix() != 1735700400 {
		t.Fatalf("fee/time = %v %v", order.Fee, order.UpdatedAt)
	}
	// payer 0 means the receiver pays: not BBI's terms.
	if order.BillingTermsUnknown || !order.BillingTermsMismatch {
		t.Fatalf("billing terms unknown=%v mismatch=%v", order.BillingTermsUnknown, order.BillingTermsMismatch)
	}
	if order.Details["weight"] != float64(2360) || order.Details["return_sorting_code"] != "HN-01-01-TM01" ||
		order.Details["is_lost"] != false || order.Details["new_location"] != false {
		t.Fatalf("details = %#v", order.Details)
	}
	if len(order.Events) != 1 || order.Events[0].Description != "Shipper đang trên đường đến lấy hàng" {
		t.Fatalf("events = %+v", order.Events)
	}
	if def, _ := statusOf("goship", order.Status); def.Phase != PhasePickup {
		t.Fatalf("phase = %q", def.Phase)
	}
}

func TestGoshipEventAdaptsToUnknownCodesCarriersAndFields(t *testing.T) {
	body := `{"gcode":"GS1","code":"JT1","status":"950","status_text":"Trạng thái mới","is_lost":1,
		"carrier_short_name":"newcarrier","eta_text":"Sáng mai","nested":{"a":1},"fee":12000,"cod":0,"payer":1,
		"recipient_phone":"0987131313","tracking_code":"FAKE"}`
	event, err := parseGoshipEvent([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	order, err := event.order()
	if err != nil {
		t.Fatal(err)
	}
	// Unknown fields add keys but never fill catalog keys customers can read.
	if order.Carrier != "newcarrier" || order.Details["eta_text"] != "Sáng mai" || order.Details["nested"] != nil ||
		order.Details["recipient_phone"] != nil || order.Details["tracking_code"] != "JT1" {
		t.Fatalf("order = %+v", order)
	}
	if order.Details[detailPhaseHint] != PhaseException || order.BillingTermsUnknown || order.BillingTermsMismatch {
		t.Fatalf("phase hint / terms = %#v %v %v", order.Details[detailPhaseHint], order.BillingTermsUnknown, order.BillingTermsMismatch)
	}
	details, _ := mergeDetails(nil, order.Details)
	row := models.DropshipShipment{Provider: "goship", Carrier: order.Carrier, State: "created", CarrierStatus: "950", StatusLabel: "Trạng thái mới", Details: details}
	if phaseOf(row) != PhaseException || statusLabel(row) != "Trạng thái mới" {
		t.Fatalf("phase=%q label=%q", phaseOf(row), statusLabel(row))
	}
	view := ViewOf(row)
	if _, hidden := view.DetailValues[detailPhaseHint]; hidden || view.CarrierName != "NEWCARRIER" || view.SourceName != "Goship" {
		t.Fatalf("view = %+v", view)
	}
	if _, ok := CustomerDetails(view.DetailValues)["eta_text"]; ok {
		t.Fatal("an unknown field reached customers")
	}
}

func TestGoshipBookingErrorNeedsSavedShipment(t *testing.T) {
	event, err := parseGoshipEvent([]byte(`{"order_id":"A1","shipment_code":null,"shipment_status":null,"error":"Sai địa chỉ","carrier_error":{"msg":"x"},"update_time":1735700400}`))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := event.errorOrder(); ok {
		t.Fatal("an error without a saved shipment produced an update")
	}
	event, _ = parseGoshipEvent([]byte(`{"order_id":"A1","shipment_code":"GS9","shipment_status":900,"error":"Sai địa chỉ","carrier_error":{"msg":"x"}}`))
	order, ok := event.errorOrder()
	if !ok || order.Code != "GS9" || order.Status != "1000" || order.Details["source_status"] != "900" || order.Events[0].Phase != PhaseException ||
		order.Events[0].Description != "" || order.Details["carrier_error"] != `{"msg":"x"}` || !order.BillingTermsUnknown {
		t.Fatalf("order = %+v", order)
	}
}

func TestCatalogKeepsLegacyMilestonesAndResolvesBrands(t *testing.T) {
	legacy := map[[2]string]string{
		{"ghn", "delivering"}: "delivery_started", {"ghn", "delivered"}: "delivery_done", {"ghn", "cancel"}: "delivery_cancel",
		{"ghn", "cancelled"}: "delivery_cancel", {"ghn", "returned"}: "delivery_return", {"ghn", "delivery_fail"}: "",
		{"viettelpost", "500"}: "delivery_started", {"viettelpost", "501"}: "delivery_done", {"viettelpost", "101"}: "delivery_cancel",
		{"viettelpost", "107"}: "delivery_cancel", {"viettelpost", "201"}: "delivery_cancel", {"viettelpost", "503"}: "delivery_cancel",
		{"viettelpost", "504"}: "delivery_return", {"viettelpost", "502"}: "",
		{"ghtk", "4"}: "delivery_started", {"ghtk", "5"}: "delivery_done", {"ghtk", "6"}: "delivery_done", {"ghtk", "-1"}: "delivery_cancel",
		{"ghtk", "11"}: "delivery_return", {"ghtk", "21"}: "delivery_return", {"ghtk", "45"}: "", {"vnpost", "3"}: "",
	}
	for key, want := range legacy {
		if got := carrierMilestone(key[0], key[1]); got != want {
			t.Errorf("carrierMilestone(%s, %s) = %q, want %q", key[0], key[1], got, want)
		}
	}
	for _, alias := range []string{"ghnv3", "GHN", "Giao Hàng Nhanh", "Giao hàng nhanh (v3)"} {
		if b, ok := ResolveBrand(alias); !ok || b.Key != "ghn" {
			t.Errorf("ResolveBrand(%q) = %+v", alias, b)
		}
	}
	if brandKey("vtp", "") != "viettelpost" || brandKey("", "J&T Express") != "jnt" || brandKey("ZZ Fast", "") != "zz fast" {
		t.Fatal("brand keys")
	}
	for _, source := range Sources() {
		for _, status := range source.Statuses {
			if _, ok := phaseInfo(status.Phase); !ok {
				t.Errorf("%s status %s has unknown phase %q", source.Key, status.Code, status.Phase)
			}
		}
		if !canCreate(source.Key) {
			t.Errorf("%s lost its create capability", source.Key)
		}
		if source.Booking.Quotes != (source.quotes != nil) || source.Booking.Locations != (source.locations != nil) {
			t.Errorf("%s booking form and hooks disagree", source.Key)
		}
	}
	goship, _ := sourceProfile("goship")
	if !canCreate("goship") || !available("goship") || goship.oneEnvironment() || !goship.Booking.Sender {
		t.Fatal("goship capabilities")
	}
	if ghn, _ := sourceProfile("ghn"); !ghn.oneEnvironment() {
		t.Fatal("a direct carrier books in one environment at a time")
	}
}

// Until the carrier assigns its code, Goship sends the text "NULL" for it
// (booking reply, lookup and webhook) and builds the tracking link from it.
func TestGoshipPlaceholderIsBlank(t *testing.T) {
	event, err := parseGoshipEvent([]byte(`{"gcode":"GSLP2V2RY6","code":"NULL","order_id":"DS1","status":"900","fee":"NULL",
		"tracking_url":"https://donhang.ghn.vn/?order_code=NULL","sorting_code":"null","carrier_short_name":"ghnv3","update_time":1797843971}`))
	if err != nil {
		t.Fatal(err)
	}
	order, err := event.order()
	if err != nil || order.TrackingCode != "" || order.TrackingURL != "" || order.Fee != nil || order.Details["sorting_code"] != "" {
		t.Fatalf("webhook order = %+v, %v", order, err)
	}
	var found goshipShipment
	if err := json.Unmarshal([]byte(`{"id":"GSLP2V2RY6","order_id":"DS1","status_code":900,"carrier_code":"NULL",
		"tracking_url":"https://donhang.ghn.vn/?order_code=NULL","total_fee":30400}`), &found); err != nil {
		t.Fatal(err)
	}
	if order, err = found.order(); err != nil || order.TrackingCode != "" || order.TrackingURL != "" || order.Fee == nil || *order.Fee != 30400 {
		t.Fatalf("lookup order = %+v, %v", order, err)
	}
	// A real code keeps its link.
	if goshipTrackingURL("GAPBLXAE", "https://donhang.ghn.vn/?order_code=GAPBLXAE") == "" {
		t.Fatal("tracking link dropped with a code")
	}
}

func TestMaskPhoneAndTrackingURL(t *testing.T) {
	if maskPhone("0912 345 678") != "•••••••678" || maskPhone("12") != "" {
		t.Fatal(maskPhone("0912 345 678"))
	}
	if safeTrackingURL("http://x.vn/a") != "" || safeTrackingURL("javascript:alert(1)") != "" || safeTrackingURL("https://u:p@x.vn") != "" ||
		safeTrackingURL("https://donhang.ghn.vn/?order_code=A") == "" {
		t.Fatal("tracking url filter")
	}
}

func TestWebhookDestinationMustBeTheAdminsHTTPSHost(t *testing.T) {
	ours := "https://cqa.example.vn/api/v1/dropship/webhook/1"
	for _, test := range []struct {
		endpoint, host string
		want           error
	}{
		{ours, "cqa.example.vn", nil},
		{ours, "CQA.example.vn:443", nil},
		{ours, "", nil},
		{ours, "evil.example", errWebhookElsewhere},
		{"http://cqa.example.vn/api/v1/dropship/webhook/1", "cqa.example.vn", errWebhookInsecure},
	} {
		if err := checkWebhookDestination(test.endpoint, test.host); !errors.Is(err, test.want) && err != test.want {
			t.Errorf("%s from %q = %v, want %v", test.endpoint, test.host, err, test.want)
		}
	}
}

func TestPhaseAndMilestonesFollowGoshipFlags(t *testing.T) {
	flags := func(values map[string]any) []byte {
		data, _ := mergeDetails(nil, values)
		return data
	}
	settled := models.DropshipShipment{Provider: "goship", State: "created", CarrierStatus: "909"}
	if phaseOf(settled) != PhaseDelivered {
		t.Fatalf("settled delivery = %s", phaseOf(settled))
	}
	settled.Details = flags(map[string]any{"is_return": true})
	if phaseOf(settled) != PhaseReturned {
		t.Fatalf("settled return = %s", phaseOf(settled))
	}
	// A parcel flagged lost does not tell the group it was delivered.
	row := models.DropshipShipment{Provider: "goship", State: "created", CarrierStatus: "904"}
	if milestoneAgrees(row, "905", map[string]any{"details": flags(map[string]any{"is_lost": true})}) {
		t.Fatal("a lost parcel sent the delivered milestone")
	}
	if !milestoneAgrees(row, "905", map[string]any{}) || !milestoneAgrees(models.DropshipShipment{Provider: "ghn", State: "unconfirmed"}, "delivering", map[string]any{}) {
		t.Fatal("a plain delivery lost its milestone")
	}
	// Finished shipments hold their status against events without a newer time.
	at := time.Date(2026, 12, 16, 3, 0, 0, 0, time.UTC)
	done := models.DropshipShipment{Provider: "goship", State: "created", CarrierStatus: "905", CarrierUpdatedAt: &at}
	later := at.Add(time.Minute)
	for _, test := range []struct {
		order CarrierOrder
		hold  bool
	}{
		{CarrierOrder{Status: "904", UpdatedAt: &at}, true},
		{CarrierOrder{Status: "914"}, true},
		{CarrierOrder{Status: "909", UpdatedAt: &later}, false},
		{CarrierOrder{Status: "905", UpdatedAt: &at}, false},
	} {
		if got := holdsFinishedStatus(done, test.order); got != test.hold {
			t.Errorf("%s at %v: hold = %v", test.order.Status, test.order.UpdatedAt, got)
		}
	}
	untimed := models.DropshipShipment{Provider: "ghn", State: "created", CarrierStatus: "delivered"}
	if holdsFinishedStatus(untimed, CarrierOrder{Status: "returned"}) {
		t.Fatal("a source without times stopped moving")
	}
}
