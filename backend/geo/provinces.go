// Package geo holds Vietnam's province-level administrative directory (the 34
// provinces in force since 1 July 2025) with each province's region, the
// names of the provinces merged into it, a representative point and its
// boundary. It is reference data, not a parser: callers use it to check and
// complete what an AI model decided about an address.
package geo

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"sync"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// Regions (Miền) used across the app.
const (
	RegionNorth   = "Miền Bắc"
	RegionCentral = "Miền Trung"
	RegionSouth   = "Miền Nam"
)

// Province is one province-level unit. Code is the national two-digit code.
type Province struct {
	Code   int
	Name   string
	Region string
	// LegacyNames lists the pre-2025 provinces merged into this one and
	// common names of the province itself.
	LegacyNames []string
}

// CodeString is the zero-padded code ("01", "79") used by delivery settings.
func (p Province) CodeString() string { return fmt.Sprintf("%02d", p.Code) }

// Provinces follow the national administrative directory after the 2025 merger.
var Provinces = []Province{
	{1, "Hà Nội", RegionNorth, nil},
	{4, "Cao Bằng", RegionNorth, nil},
	{8, "Tuyên Quang", RegionNorth, []string{"Hà Giang"}},
	{11, "Điện Biên", RegionNorth, nil},
	{12, "Lai Châu", RegionNorth, nil},
	{14, "Sơn La", RegionNorth, nil},
	{15, "Lào Cai", RegionNorth, []string{"Yên Bái"}},
	{19, "Thái Nguyên", RegionNorth, []string{"Bắc Kạn"}},
	{20, "Lạng Sơn", RegionNorth, nil},
	{22, "Quảng Ninh", RegionNorth, nil},
	{24, "Bắc Ninh", RegionNorth, []string{"Bắc Giang"}},
	{25, "Phú Thọ", RegionNorth, []string{"Vĩnh Phúc", "Hòa Bình"}},
	{31, "Hải Phòng", RegionNorth, []string{"Hải Dương"}},
	{33, "Hưng Yên", RegionNorth, []string{"Thái Bình"}},
	{37, "Ninh Bình", RegionNorth, []string{"Hà Nam", "Nam Định"}},
	{38, "Thanh Hóa", RegionCentral, nil},
	{40, "Nghệ An", RegionCentral, nil},
	{42, "Hà Tĩnh", RegionCentral, nil},
	{44, "Quảng Trị", RegionCentral, []string{"Quảng Bình"}},
	{46, "Huế", RegionCentral, []string{"Thừa Thiên Huế"}},
	{48, "Đà Nẵng", RegionCentral, []string{"Quảng Nam"}},
	{51, "Quảng Ngãi", RegionCentral, []string{"Kon Tum"}},
	{52, "Gia Lai", RegionCentral, []string{"Bình Định"}},
	{56, "Khánh Hòa", RegionCentral, []string{"Ninh Thuận"}},
	{66, "Đắk Lắk", RegionCentral, []string{"Phú Yên"}},
	{68, "Lâm Đồng", RegionCentral, []string{"Đắk Nông", "Bình Thuận"}},
	{75, "Đồng Nai", RegionSouth, []string{"Bình Phước"}},
	{79, "Hồ Chí Minh", RegionSouth, []string{"TP.HCM", "Sài Gòn", "Bà Rịa - Vũng Tàu", "Bình Dương"}},
	{80, "Tây Ninh", RegionSouth, []string{"Long An"}},
	{82, "Đồng Tháp", RegionSouth, []string{"Tiền Giang"}},
	{86, "Vĩnh Long", RegionSouth, []string{"Bến Tre", "Trà Vinh"}},
	{91, "An Giang", RegionSouth, []string{"Kiên Giang"}},
	{92, "Cần Thơ", RegionSouth, []string{"Sóc Trăng", "Hậu Giang"}},
	{96, "Cà Mau", RegionSouth, []string{"Bạc Liêu"}},
}

// ProvinceByCode returns the province with the national code.
func ProvinceByCode(code int) (Province, bool) {
	for _, p := range Provinces {
		if p.Code == code {
			return p, true
		}
	}
	return Province{}, false
}

// Boundaries come from the MIT-licensed map also served to the frontend
// (see vietnam-provinces.MIT.txt).
//
//go:embed vietnam-provinces.geojson
var boundaryGeoJSON []byte

type point struct{ lat, lng float64 }

type shape struct {
	label    point
	polygons [][][]point // polygon -> rings (first outer, rest holes) -> points
}

var (
	shapesOnce sync.Once
	shapes     map[int]shape
	shapesErr  error
)

func loadShapes() (map[int]shape, error) {
	shapesOnce.Do(func() {
		var doc struct {
			Features []struct {
				Properties struct {
					Code     string  `json:"code"`
					LabelLat float64 `json:"labelLat"`
					LabelLng float64 `json:"labelLng"`
				} `json:"properties"`
				Geometry struct {
					Type        string          `json:"type"`
					Coordinates json.RawMessage `json:"coordinates"`
				} `json:"geometry"`
			} `json:"features"`
		}
		if err := json.Unmarshal(boundaryGeoJSON, &doc); err != nil {
			shapesErr = fmt.Errorf("read province boundaries: %w", err)
			return
		}
		shapes = make(map[int]shape, len(doc.Features))
		for _, f := range doc.Features {
			var code int
			if _, err := fmt.Sscanf(f.Properties.Code, "%d", &code); err != nil {
				continue
			}
			var raw [][][][2]float64
			switch f.Geometry.Type {
			case "Polygon":
				var poly [][][2]float64
				if err := json.Unmarshal(f.Geometry.Coordinates, &poly); err != nil {
					continue
				}
				raw = [][][][2]float64{poly}
			case "MultiPolygon":
				if err := json.Unmarshal(f.Geometry.Coordinates, &raw); err != nil {
					continue
				}
			default:
				continue
			}
			s := shape{label: point{f.Properties.LabelLat, f.Properties.LabelLng}}
			for _, poly := range raw {
				rings := make([][]point, 0, len(poly))
				for _, ring := range poly {
					pts := make([]point, len(ring))
					for i, c := range ring {
						pts[i] = point{lat: c[1], lng: c[0]}
					}
					rings = append(rings, pts)
				}
				s.polygons = append(s.polygons, rings)
			}
			shapes[code] = s
		}
	})
	return shapes, shapesErr
}

// RepresentativePoint is a point inside the province (its map label point).
func RepresentativePoint(code int) (lat, lng float64, ok bool) {
	all, err := loadShapes()
	if err != nil {
		return 0, 0, false
	}
	s, ok := all[code]
	if !ok {
		return 0, 0, false
	}
	return s.label.lat, s.label.lng, true
}

// boundaryToleranceKm accepts points just outside the simplified boundary
// (coastlines, river banks, islands drawn coarsely).
const boundaryToleranceKm = 3.0

// InProvince reports whether the point lies inside the province or within a
// few kilometres of its boundary. It returns false when the boundary is unknown.
func InProvince(code int, lat, lng float64) bool {
	all, err := loadShapes()
	if err != nil {
		return false
	}
	s, ok := all[code]
	if !ok {
		return false
	}
	p := point{lat, lng}
	for _, rings := range s.polygons {
		if len(rings) > 0 && inRing(p, rings[0]) {
			inHole := false
			for _, hole := range rings[1:] {
				if inRing(p, hole) {
					inHole = true
					break
				}
			}
			if !inHole {
				return true
			}
		}
	}
	for _, rings := range s.polygons {
		for _, ring := range rings {
			if distanceToRingKm(p, ring) <= boundaryToleranceKm {
				return true
			}
		}
	}
	return false
}

func inRing(p point, ring []point) bool {
	inside := false
	for i, j := 0, len(ring)-1; i < len(ring); j, i = i, i+1 {
		a, b := ring[i], ring[j]
		if (a.lat > p.lat) != (b.lat > p.lat) &&
			p.lng < (b.lng-a.lng)*(p.lat-a.lat)/(b.lat-a.lat)+a.lng {
			inside = !inside
		}
	}
	return inside
}

// distanceToRingKm uses a local flat projection, accurate enough at a few km.
func distanceToRingKm(p point, ring []point) float64 {
	const kmPerDegree = 111.32
	scale := math.Cos(p.lat * math.Pi / 180)
	project := func(q point) (float64, float64) {
		return (q.lng - p.lng) * kmPerDegree * scale, (q.lat - p.lat) * kmPerDegree
	}
	best := math.Inf(1)
	for i := 1; i < len(ring); i++ {
		ax, ay := project(ring[i-1])
		bx, by := project(ring[i])
		dx, dy := bx-ax, by-ay
		t := 0.0
		if length := dx*dx + dy*dy; length > 0 {
			t = math.Max(0, math.Min(1, -(ax*dx+ay*dy)/length))
		}
		best = math.Min(best, math.Hypot(ax+t*dx, ay+t*dy))
	}
	return best
}

// foldName compares province names without accents, case, punctuation or
// the "Thành phố"/"Tỉnh" prefix.
func foldName(value string) string {
	folded := strings.Map(func(r rune) rune {
		switch {
		case unicode.Is(unicode.Mn, r):
			return -1
		case r == 'đ' || r == 'Đ':
			return 'd'
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			return unicode.ToLower(r)
		default:
			return ' '
		}
	}, norm.NFD.String(value))
	name := strings.Join(strings.Fields(folded), " ")
	for _, prefix := range []string{"thanh pho ", "tinh ", "tp "} {
		name = strings.TrimPrefix(name, prefix)
	}
	return name
}

var provincesByName = sync.OnceValue(func() map[string]Province {
	byName := make(map[string]Province)
	for _, p := range Provinces {
		byName[foldName(p.Name)] = p
		for _, legacy := range p.LegacyNames {
			byName[foldName(legacy)] = p
		}
	}
	return byName
})

// ProvinceByName finds a province by its current or merged (pre-2025) name,
// as written in the directory. It is a lookup of a name an AI model or ERP
// already chose, not a parser of free-text addresses.
func ProvinceByName(name string) (Province, bool) {
	p, ok := provincesByName()[foldName(name)]
	return p, ok
}
