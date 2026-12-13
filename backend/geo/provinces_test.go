package geo

import "testing"

func TestEveryProvinceHasABoundaryAndRepresentativePoint(t *testing.T) {
	if len(Provinces) != 34 {
		t.Fatalf("want 34 provinces, got %d", len(Provinces))
	}
	for _, p := range Provinces {
		lat, lng, ok := RepresentativePoint(p.Code)
		if !ok {
			t.Fatalf("%s has no representative point", p.Name)
		}
		if !InProvince(p.Code, lat, lng) {
			t.Errorf("%s representative point %.4f,%.4f is outside its boundary", p.Name, lat, lng)
		}
	}
}

func TestInProvinceKnownPlaces(t *testing.T) {
	for _, c := range []struct {
		name     string
		code     int
		lat, lng float64
	}{
		{"Hoàn Kiếm, Hà Nội", 1, 21.0285, 105.8542},
		{"Quận 1, TP.HCM", 79, 10.7769, 106.7009},
		{"Thủ Dầu Một (Bình Dương cũ)", 79, 10.98, 106.65},
		{"Vũng Tàu (Bà Rịa - Vũng Tàu cũ)", 79, 10.346, 107.084},
		{"Hội An (Quảng Nam cũ)", 48, 15.880, 108.335},
		{"Phú Quốc (Kiên Giang cũ)", 91, 10.227, 103.967},
		{"Đà Lạt", 68, 11.940, 108.458},
		{"Hải Dương cũ", 31, 20.940, 106.330},
	} {
		if !InProvince(c.code, c.lat, c.lng) {
			t.Errorf("%s should be inside province %d", c.name, c.code)
		}
	}
	for _, c := range []struct {
		name     string
		code     int
		lat, lng float64
	}{
		{"TP.HCM point given for Hà Nội", 1, 10.7769, 106.7009},
		{"Hà Nội point given for Đà Nẵng", 48, 21.0285, 105.8542},
		{"Cần Thơ point given for Cà Mau", 96, 10.0452, 105.7469},
		{"Open sea", 79, 8.0, 110.0},
	} {
		if InProvince(c.code, c.lat, c.lng) {
			t.Errorf("%s should be rejected", c.name)
		}
	}
	if InProvince(99, 21, 105) {
		t.Error("unknown province code accepted")
	}
}
