package dropship

import (
	"strings"

	"github.com/vietbui/chat-quality-agent/geo"
)

// A shipment's route for the tracking map: the provinces its pickup and
// delivery areas name, placed at each province's representative point. Only
// the province is resolved, so the map shows no more than the area the source
// already reports, and an area the directory cannot place is left off rather
// than guessed. Sources that report areas (Goship today) fill the detail keys
// below; any other source that fills them gets a map without a UI change.

// RoutePoint is one end of a route, at province level.
type RoutePoint struct {
	Code string  `json:"code"`
	Name string  `json:"name"`
	Lat  float64 `json:"lat"`
	Lng  float64 `json:"lng"`
}

// ShipmentRoute holds the ends the directory could place; either may be nil.
type ShipmentRoute struct {
	From *RoutePoint `json:"from,omitempty"`
	To   *RoutePoint `json:"to,omitempty"`
}

// Detail keys whose text names the pickup and delivery areas.
const (
	detailSenderArea    = "sender_area"
	detailRecipientArea = "recipient_area"
)

func routeOf(details map[string]any) *ShipmentRoute {
	route := ShipmentRoute{From: areaPoint(details[detailSenderArea]), To: areaPoint(details[detailRecipientArea])}
	if route.From == nil && route.To == nil {
		return nil
	}
	return &route
}

// areaPoint places an area written "ward, district, province" (the ward or
// district may be missing) at its province: the last part, looked up by its
// current or pre-2025 name.
func areaPoint(value any) *RoutePoint {
	text, _ := value.(string)
	parts := strings.Split(text, ",")
	last := ""
	for i := len(parts) - 1; i >= 0 && last == ""; i-- {
		last = strings.TrimSpace(parts[i])
	}
	if last == "" {
		return nil
	}
	province, ok := geo.ProvinceByName(last)
	if !ok {
		return nil
	}
	lat, lng, ok := geo.RepresentativePoint(province.Code)
	if !ok {
		return nil
	}
	return &RoutePoint{Code: province.CodeString(), Name: province.Name, Lat: lat, Lng: lng}
}
