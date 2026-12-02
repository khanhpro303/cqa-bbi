package engine

import (
	"strings"
	"testing"
)

func TestResolveProductImageURL(t *testing.T) {
	tests := []struct {
		name    string
		payload map[string]interface{}
		erpURL  string
		want    string
	}{
		{
			name: "falls back to uploaded Cloudify image when LINK_ANH is boolean false",
			payload: map[string]interface{}{
				"MA":       "SP462711",
				"LINK_ANH": false,
				"image":    "https://bbi.cloudify.vn/web/image/danh.muc.vat.tu.hang.hoa/30329/image",
			},
			erpURL: "https://bbiapi.cloudify.vn",
			want:   "https://bbi.cloudify.vn/web/image/danh.muc.vat.tu.hang.hoa/30329/image",
		},
		{
			name: "falls back to image when LINK_ANH is literal string false",
			payload: map[string]interface{}{
				"LINK_ANH": "False",
				"image":    "https://bbi.cloudify.vn/web/image/danh.muc.vat.tu.hang.hoa/30329/image",
			},
			erpURL: "https://bbiapi.cloudify.vn",
			want:   "https://bbi.cloudify.vn/web/image/danh.muc.vat.tu.hang.hoa/30329/image",
		},
		{
			name: "prefers explicit LINK_ANH URL over image fallback",
			payload: map[string]interface{}{
				"LINK_ANH": "https://cdn-images.kiotviet.vn/bbi/92d470a54df74465bee331f25a6bc4ab.jpg",
				"image":    "https://bbi.cloudify.vn/web/image/danh.muc.vat.tu.hang.hoa/25408/image",
			},
			erpURL: "https://bbiapi.cloudify.vn",
			want:   "https://cdn-images.kiotviet.vn/bbi/92d470a54df74465bee331f25a6bc4ab.jpg",
		},
		{
			name: "resolves relative /web/image path against Cloudify web host",
			payload: map[string]interface{}{
				"LINK_ANH": false,
				"image":    "/web/image/danh.muc.vat.tu.hang.hoa/30329/image",
			},
			erpURL: "https://bbiapi.cloudify.vn/",
			want:   "https://bbi.cloudify.vn/web/image/danh.muc.vat.tu.hang.hoa/30329/image",
		},
		{
			name: "returns empty string when both LINK_ANH and image are unset",
			payload: map[string]interface{}{
				"LINK_ANH": false,
				"image":    "",
			},
			erpURL: "https://bbiapi.cloudify.vn",
			want:   "",
		},
		{
			name: "ignores raw base64 or oversized URLs that exceed column limit",
			payload: map[string]interface{}{
				"LINK_ANH": false,
				"image":    "/9j/4AAQSkZJRgABAQEASABIAAD",
				"IMAGE":    "https://bbi.cloudify.vn/web/image/" + strings.Repeat("a", maxProductImageURLLen),
			},
			erpURL: "https://bbiapi.cloudify.vn",
			want:   "",
		},
		{
			name: "supports image_url fallback when image is empty",
			payload: map[string]interface{}{
				"link_anh":  "",
				"image":     false,
				"image_url": "https://cdn.example/product.jpg",
			},
			erpURL: "https://bbiapi.cloudify.vn",
			want:   "https://cdn.example/product.jpg",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := resolveProductImageURL(tt.payload, tt.erpURL)
			if got != tt.want {
				t.Errorf("resolveProductImageURL() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestGetStringVal_OdooSentinels(t *testing.T) {
	m := map[string]interface{}{
		"unset_bool":       false,
		"unset_pair":       []interface{}{false, false},
		"unset_pair_float": []interface{}{false, 0.0},
		"m2o_pair":         []interface{}{float64(79), "1.KHO-TONG"},
		"str_val":          "SP462711",
		"true_bool":        true,
	}

	cases := []struct {
		key  string
		want string
	}{
		{"unset_bool", ""},
		{"unset_pair", ""},
		{"unset_pair_float", ""},
		{"m2o_pair", "1.KHO-TONG"},
		{"str_val", "SP462711"},
		{"true_bool", "true"},
		{"missing", ""},
	}

	for _, tc := range cases {
		if got := getStringVal(m, tc.key); got != tc.want {
			t.Errorf("getStringVal(%q) = %q, want %q", tc.key, got, tc.want)
		}
	}
}

func TestBuildERPProductCacheDoc_RealCloudifyShape(t *testing.T) {
	payload := map[string]interface{}{
		"id":                 float64(30329),
		"MA":                 "SP462711",
		"MA_CHA":             "SP462693",
		"TEN":                "Mũ Bảo Hiểm Fullface LS2 FF818 Storm III - Solid Gloss Jeans Titanium - XL",
		"TEN_DONG_BO_WEB":    "LS2 FF818",
		"THUOC_TINH_1":       "Gloss Jeans Titanium",
		"THUOC_TINH_2":       "XL",
		"DON_GIA_BAN":        float64(3990000),
		"LINK_ANH":           false,
		"image":              "https://bbi.cloudify.vn/web/image/danh.muc.vat.tu.hang.hoa/30329/image",
		"NHAN_HIEU":          []interface{}{float64(1), "LS2"},
		"LIST_TEN_NHOM_VTHH": "Nguyên Đầu",
		"KHO_NGAM_DINH_ID":   []interface{}{float64(79), "1.KHO-TONG"},
		"DVT_CHINH_ID":       []interface{}{float64(41), "Cái"},
	}

	doc := buildERPProductCacheDoc(payload, "https://bbiapi.cloudify.vn", 1700000000)

	if got := doc["MA"]; got != "SP462711" {
		t.Errorf("MA = %v, want SP462711", got)
	}
	if got := doc["MA_CHA"]; got != "SP462693" {
		t.Errorf("MA_CHA = %v, want SP462693", got)
	}
	if got := doc["LINK_ANH"]; got != "https://bbi.cloudify.vn/web/image/danh.muc.vat.tu.hang.hoa/30329/image" {
		t.Errorf("LINK_ANH = %v, want Cloudify uploaded image URL", got)
	}
	if got := doc["NHAN_HIEU_NAME"]; got != "LS2" {
		t.Errorf("NHAN_HIEU_NAME = %v, want LS2", got)
	}
	if got := doc["KHO"]; got != "1.KHO-TONG" {
		t.Errorf("KHO = %v, want 1.KHO-TONG", got)
	}
	if got := doc["DVT"]; got != "Cái" {
		t.Errorf("DVT = %v, want Cái", got)
	}
	if got := doc["DON_GIA_BAN"]; got != float64(3990000) {
		t.Errorf("DON_GIA_BAN = %v, want 3990000", got)
	}
	if vec, _ := doc["$vectorize"].(string); strings.Contains(strings.ToLower(vec), "false") {
		t.Errorf("$vectorize unexpectedly contains false: %q", vec)
	}
}
