package handlers

import (
	"encoding/json"
	"errors"
	"testing"
)

func TestSearchProductVariantsExactWebNamePayload(t *testing.T) {
	tool := mustERPTool(t, "search_product_variants")

	body, err := erpMCPQuery(tool, map[string]json.RawMessage{
		"parent_code":    json.RawMessage(`"SP458484"`),
		"search":         json.RawMessage(`"  LS2 FF901 Carbon  "`),
		"exact_web_name": json.RawMessage(`true`),
		"color":          json.RawMessage(`"Nardo Grey"`),
		"size":           json.RawMessage(`"XL"`),
	})
	if err != nil {
		t.Fatal(err)
	}

	var payload map[string]any
	if err := json.Unmarshal(body, &payload); err != nil {
		t.Fatal(err)
	}
	if payload["resource"] != "product_variants" || payload["parent_code"] != "SP458484" {
		t.Fatalf("unexpected product-variant payload: %#v", payload)
	}
	if payload["search"] != "LS2 FF901 Carbon" || payload["exact_web_name"] != true {
		t.Fatalf("exact web-line scope was not preserved: %#v", payload)
	}
}

func TestSearchProductVariantsExactWebNameRequiresSearch(t *testing.T) {
	tool := mustERPTool(t, "search_product_variants")

	for _, args := range []map[string]json.RawMessage{
		{
			"parent_code":    json.RawMessage(`"SP458484"`),
			"exact_web_name": json.RawMessage(`true`),
		},
		{
			"parent_code":    json.RawMessage(`"SP458484"`),
			"search":         json.RawMessage(`"   "`),
			"exact_web_name": json.RawMessage(`true`),
		},
	} {
		_, err := erpMCPQuery(tool, args)
		var argumentErr *erpMCPArgumentError
		if !errors.As(err, &argumentErr) || argumentErr.field != "search" {
			t.Fatalf("expected invalid search argument, got %v", err)
		}
	}
}

func TestSearchProductVariantsWithoutExactWebNameKeepsExistingCallShape(t *testing.T) {
	tool := mustERPTool(t, "search_product_variants")
	body, err := erpMCPQuery(tool, map[string]json.RawMessage{
		"parent_code": json.RawMessage(`"SP458484"`),
		"size":        json.RawMessage(`"L"`),
	})
	if err != nil {
		t.Fatal(err)
	}
	var payload map[string]any
	if err := json.Unmarshal(body, &payload); err != nil {
		t.Fatal(err)
	}
	if payload["parent_code"] != "SP458484" || payload["size"] != "L" {
		t.Fatalf("existing product-variant call changed shape: %#v", payload)
	}
	if _, ok := payload["exact_web_name"]; ok {
		t.Fatalf("optional exact scope must stay absent for existing callers: %#v", payload)
	}
}

func mustERPTool(t *testing.T, name string) erpMCPTool {
	t.Helper()
	for _, tool := range erpMCPTools {
		if tool.Name == name {
			return tool
		}
	}
	t.Fatalf("%s tool is missing", name)
	return erpMCPTool{}
}

func TestRowsOfWebLineExcludesSiblingExactLine(t *testing.T) {
	rows := []map[string]interface{}{
		{"MA": "SP458493", "TEN_DONG_BO_WEB": "LS2 FF901 Carbon"},
		{"MA": "SP458496", "TEN_DONG_BO_WEB": "LS2 FF901"},
		{"MA": "SP458499", "TEN_DONG_BO_WEB": ""},
	}

	got := rowsOfWebLine(rows, "LS2 FF901 Carbon")
	if len(got) != 2 {
		t.Fatalf("expected exact line plus unsynced row, got %#v", got)
	}
	for _, row := range got {
		if getMapString(row, "TEN_DONG_BO_WEB") == "LS2 FF901" {
			t.Fatalf("sibling web line leaked into exact variant result: %#v", got)
		}
	}
}
