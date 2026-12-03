package handlers

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/vietbui/chat-quality-agent/db"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

// The products price pivot narrows the variant read to the matched web line
// in SQL, before LIMIT, and always leaves "_DK" copies out.
func TestSearchVariantsByAttributesAppliesLineScopeBeforeLimit(t *testing.T) {
	database, err := gorm.Open(mysql.New(mysql.Config{DSN: "fixture@tcp(127.0.0.1:3306)/fixture", SkipInitializeWithVersion: true}),
		&gorm.Config{DryRun: true, DisableAutomaticPing: true})
	if err != nil {
		t.Fatal(err)
	}
	saved := db.DB
	db.DB = database
	t.Cleanup(func() {
		db.DB = saved
		pool, _ := database.DB()
		_ = pool.Close()
	})
	var sql string
	var args []any
	if err := database.Callback().Query().After("gorm:query").Register("fixture:variants", func(q *gorm.DB) {
		sql = q.Statement.SQL.String()
		args = slices.Clone(q.Statement.Vars)
	}); err != nil {
		t.Fatal(err)
	}

	line := webLineScope("LS2 FF399")
	if _, err := searchVariantsByAttributes(context.Background(), "t", "SP000557", "Black", "L", "", 1, line); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"(ten_dong_bo_web = ? OR TRIM(COALESCE(ten_dong_bo_web, '')) = '')", "NOT LIKE ? ESCAPE '!'", "LIMIT"} {
		if !strings.Contains(sql, want) {
			t.Errorf("variant SQL %q lacks %q", sql, want)
		}
	}
	if strings.Index(sql, "ten_dong_bo_web = ?") > strings.Index(sql, "LIMIT") {
		t.Errorf("line scope must come before LIMIT: %s", sql)
	}
	if _, err := searchVariantsByAttributes(t.Context(), "t", "SP000557", "", "size 3XL", "", 10, line); err != nil {
		t.Fatal(err)
	}
	for _, want := range []any{"3xl", "xxxl", "3x", "SP000557", "t"} {
		if !slices.Contains(args, want) {
			t.Errorf("variant SQL arguments %v lack %q", args, want)
		}
	}
	if !strings.Contains(sql, "LOWER(TRIM(thuoc_tinh_2)) IN (?,?,?)") ||
		strings.Contains(sql, "LOWER(thuoc_tinh_1)") {
		t.Errorf("size must narrow the existing line before limit while searching any color: %s", sql)
	}
}

func TestFilterVariantsByAttributesMatchesEquivalentSizeLabelsOnly(t *testing.T) {
	rows := []map[string]interface{}{
		{"THUOC_TINH_1": "Cam", "THUOC_TINH_2": "XXXL"},
		{"THUOC_TINH_1": "Xanh", "THUOC_TINH_2": "3XL"},
		{"THUOC_TINH_1": "Trắng", "THUOC_TINH_2": " 3X "},
		{"THUOC_TINH_1": "Cam", "THUOC_TINH_2": "XXL"},
		{"THUOC_TINH_1": "Xanh", "THUOC_TINH_2": "4XL"},
		{"THUOC_TINH_1": "Đen", "THUOC_TINH_2": "XL"},
		{"THUOC_TINH_1": "Đen", "THUOC_TINH_2": "L"},
	}
	for _, tc := range []struct {
		color, size string
		want        []int
	}{
		{size: "3xl", want: []int{0, 1, 2}},
		{size: "size 3X", want: []int{0, 1, 2}},
		{color: "cam", size: "3X", want: []int{0}},
		{color: "cam", size: "2XL", want: []int{3}},
		{size: "4XL", want: []int{4}},
		{size: "L", want: []int{6}},
		{color: "đen", want: []int{5, 6}},
	} {
		got := filterVariantsByAttributes(rows, tc.color, tc.size, "")
		if len(got) != len(tc.want) {
			t.Errorf("color %q size %q returned %v", tc.color, tc.size, got)
			continue
		}
		for i, row := range tc.want {
			if got[i]["THUOC_TINH_2"] != rows[row]["THUOC_TINH_2"] {
				t.Errorf("color %q size %q returned %v", tc.color, tc.size, got)
				break
			}
		}
	}
}

// An explicit SKU request counts only the code's own children, so a code that
// is both a SKU and the parent of only itself stays one SKU even when a "_DK"
// copy parent exists; a search/parent_code request also counts the copies.
func TestIsParentProductCodeCopiesOnlyWhenAsked(t *testing.T) {
	database, err := gorm.Open(mysql.New(mysql.Config{DSN: "fixture@tcp(127.0.0.1:3306)/fixture", SkipInitializeWithVersion: true}),
		&gorm.Config{DryRun: true, DisableAutomaticPing: true})
	if err != nil {
		t.Fatal(err)
	}
	saved := db.DB
	db.DB = database
	t.Cleanup(func() {
		db.DB = saved
		pool, _ := database.DB()
		_ = pool.Close()
	})
	// SP1 has one regular SKU (itself) and one copy under SP1_DK.
	if err := database.Callback().Query().After("gorm:query").Register("fixture:parent", func(q *gorm.DB) {
		n := int64(0)
		for _, v := range q.Statement.Vars { // gorm expands the IN list
			if c, ok := v.(string); ok && (c == "SP1" || c == "SP1_DK") {
				n++
			}
		}
		if out, ok := q.Statement.Dest.(*int64); ok {
			*out = n
			q.RowsAffected = 1
		}
	}); err != nil {
		t.Fatal(err)
	}
	if isParentProductCode(context.Background(), "t", "SP1", false) {
		t.Error("exact SKU SP1 must stay a single SKU")
	}
	if !isParentProductCode(context.Background(), "t", "SP1", true) {
		t.Error("SP1 with its _DK copy should read as a line")
	}
}
