package dropship

import (
	"encoding/json"
	"testing"

	"github.com/vietbui/chat-quality-agent/db/models"
)

func TestRoutePlacesAreasAtTheirProvince(t *testing.T) {
	cases := []struct {
		area string
		code string
	}{
		{"Phường Bến Nghé, Quận 1, Hồ Chí Minh", "79"},
		{"Phường Ba Đình, Hà Nội", "01"},
		{"Phường Ba Đình, Thành phố Hà Nội, ", "01"},
		{"TP. Hồ Chí Minh", "79"},
		// An address written before the 2025 merger lands in today's province.
		{"Phường Dĩ An, Thị xã Dĩ An, Bình Dương", "79"},
		{"Xã Tân Phú, Tỉnh Quảng Nam", "48"},
	}
	for _, tc := range cases {
		point := areaPoint(tc.area)
		if point == nil || point.Code != tc.code || point.Lat == 0 || point.Lng == 0 {
			t.Fatalf("areaPoint(%q) = %+v, want province %s with a point", tc.area, point, tc.code)
		}
	}
	for _, area := range []any{"", " , ", "Phường Bến Nghé, Quận 1", "Somewhere", nil, 42} {
		if point := areaPoint(area); point != nil {
			t.Fatalf("areaPoint(%v) = %+v, want nil: an unknown province is left off", area, point)
		}
	}
}

func TestViewOfCarriesTheRouteItsDetailsName(t *testing.T) {
	details, _ := json.Marshal(map[string]any{
		"sender_area": "Phường An Đông, Hồ Chí Minh", "recipient_area": "Phường Ba Đình, Hà Nội", "recipient_name": "Tran B",
	})
	view := ViewOf(models.DropshipShipment{Provider: "goship", State: "created", Details: details})
	if view.Route == nil || view.Route.From == nil || view.Route.To == nil ||
		view.Route.From.Code != "79" || view.Route.From.Name != "Hồ Chí Minh" || view.Route.To.Code != "01" {
		t.Fatalf("route = %+v", view.Route)
	}

	onlyTo, _ := json.Marshal(map[string]any{"recipient_area": "Đà Nẵng"})
	if route := ViewOf(models.DropshipShipment{Details: onlyTo}).Route; route == nil || route.From != nil || route.To.Code != "48" {
		t.Fatalf("one known end = %+v", route)
	}
	if route := ViewOf(models.DropshipShipment{}).Route; route != nil {
		t.Fatalf("no areas = %+v, want no route", route)
	}
	encoded, _ := json.Marshal(ViewOf(models.DropshipShipment{}))
	var fields map[string]any
	_ = json.Unmarshal(encoded, &fields)
	if _, ok := fields["route"]; ok {
		t.Fatalf("a shipment without areas must not send a route: %s", encoded)
	}
}
