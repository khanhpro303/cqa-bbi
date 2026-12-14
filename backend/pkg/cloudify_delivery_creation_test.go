package pkg

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync"
	"testing"
	"time"
)

func TestCreatedDeliveryListHeadersPageDirectlyByID(t *testing.T) {
	const startUTC = "2026-12-14 03:00:00"
	const endUTC = "2026-12-14 03:05:00"
	var mu sync.Mutex
	var cursors []int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.URL.Path == "/web/session/authenticate" {
			http.SetCookie(w, &http.Cookie{Name: "session_id", Value: "fixture"})
			_, _ = fmt.Fprint(w, `{"result":{"uid":1}}`)
			return
		}
		if r.URL.Path != "/web/dataset/call_kw/giao.hang.bang.ke/search_read" {
			t.Errorf("unexpected Cloudify model/method: %s", r.URL.Path)
			http.NotFound(w, r)
			return
		}
		var rpc struct {
			Params struct {
				Args   [][][]any      `json:"args"`
				Kwargs map[string]any `json:"kwargs"`
			} `json:"params"`
		}
		if err := json.NewDecoder(r.Body).Decode(&rpc); err != nil || len(rpc.Params.Args) != 1 || len(rpc.Params.Args[0]) != 3 {
			t.Errorf("invalid search request: %v, %v", rpc, err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		filter := rpc.Params.Args[0]
		if !reflect.DeepEqual(filter[0], []any{"create_date", ">=", startUTC}) ||
			!reflect.DeepEqual(filter[1], []any{"create_date", "<=", endUTC}) ||
			len(filter[2]) != 3 || filter[2][0] != "id" || filter[2][1] != ">" ||
			rpc.Params.Kwargs["order"] != "id asc" || rpc.Params.Kwargs["limit"] != float64(250) {
			t.Errorf("unexpected header search: %v", rpc)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		cursor, _ := filter[2][2].(float64)
		cursors = append(cursors, int(cursor))
		page := make([]map[string]any, 0)
		for id := int(cursor) + 1; id <= 251 && len(page) < 250; id++ {
			page = append(page, map[string]any{"id": id, "name": fmt.Sprintf("BKGH%d", id), "create_date": startUTC})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"result": page})
	}))
	defer server.Close()

	client := &CloudifyClient{BaseURL: server.URL, DB: "fixture", Login: "test", Password: "test"}
	t.Cleanup(client.InvalidateSession)
	since := time.Date(2026, 12, 14, 10, 0, 0, 0, time.FixedZone("ICT", 7*3600))
	rows, err := client.SearchCreatedDeliveryListHeaders(t.Context(), since, since.Add(5*time.Minute))
	if len(rows) != 251 || err != nil || rows[250]["name"] != "BKGH251" {
		t.Fatalf("returned %d headers, error: %v", len(rows), err)
	}
	mu.Lock()
	defer mu.Unlock()
	if !reflect.DeepEqual(cursors, []int{0, 250}) {
		t.Fatalf("unexpected page cursors: %v", cursors)
	}
}
