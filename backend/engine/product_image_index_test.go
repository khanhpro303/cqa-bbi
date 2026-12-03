package engine

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
)

func TestCatalogImageIndexCreateUpsertAndSearch(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	var requests []map[string]interface{}
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer r.Body.Close()
		var body map[string]interface{}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode request: %v", err)
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		mu.Lock()
		requests = append(requests, body)
		paths = append(paths, r.URL.Path)
		mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		switch {
		case body["createCollection"] != nil:
			_, _ = w.Write([]byte(`{"status":{"ok":1}}`))
		case body["findOneAndReplace"] != nil:
			_, _ = w.Write([]byte(`{"status":{"matchedCount":1}}`))
		case body["find"] != nil:
			_, _ = w.Write([]byte(`{
				"data":{"documents":[
				{"sku":"SP459694","parent_code":"SP459968","name":"LS2 FF900 Đen Đỏ","category":"Nón bảo hiểm","$similarity":0.97},
				{"sku":"SP459694","parent_code":"SP459968","name":"  ls2 ff900 đen   đỏ ","category":"Nón bảo hiểm","$similarity":0.95},
					{"parent_code":"SP459968","name":"LS2 FF900 Đen Trắng","category":"Nón bảo hiểm","$similarity":0.93},
					{"parent_code":"SP500001","name":"KYT TT Course Xanh","category":"Nón bảo hiểm","$similarity":0.90},
					{"parent_code":"SP500002","name":"AGV K1 Đỏ","category":"Nón bảo hiểm","$similarity":0.80}
				]}
			}`))
		default:
			http.Error(w, "unexpected command", http.StatusBadRequest)
		}
	}))
	defer srv.Close()

	cfg := ProductEmbeddingConfig{
		AstraEndpoint:   srv.URL,
		AstraToken:      "test-token",
		AstraKeyspace:   "catalog_ks",
		AstraCollection: "catalog_image_vectors",
	}
	ctx := context.Background()
	if err := EnsureCatalogImageCollection(ctx, cfg, 3); err != nil {
		t.Fatalf("EnsureCatalogImageCollection: %v", err)
	}
	if err := UpsertCatalogImage(ctx, cfg, "S079", "ls2-front", "LS2", "Nón LS2 X", "Nón bảo hiểm", []float32{0.1, 0.2, 0.3}); err != nil {
		t.Fatalf("UpsertCatalogImage: %v", err)
	}
	got, err := SearchCatalogImage(ctx, cfg, "S079", []float32{0.4, 0.5, 0.6})
	if err != nil {
		t.Fatalf("SearchCatalogImage: %v", err)
	}
	want := []CatalogImageCandidate{
		{SKU: "SP459694", ParentCode: "SP459968", Name: "LS2 FF900 Đen Đỏ", Category: "Nón bảo hiểm", Similarity: 0.97},
		{ParentCode: "SP459968", Name: "LS2 FF900 Đen Trắng", Category: "Nón bảo hiểm", Similarity: 0.93},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("candidates mismatch\n got: %#v\nwant: %#v", got, want)
	}

	mu.Lock()
	defer mu.Unlock()
	if !reflect.DeepEqual(paths, []string{
		"/api/json/v1/catalog_ks",
		"/api/json/v1/catalog_ks/catalog_image_vectors",
		"/api/json/v1/catalog_ks/catalog_image_vectors",
	}) {
		t.Fatalf("request paths: %#v", paths)
	}

	create := requests[0]["createCollection"].(map[string]interface{})
	if create["name"] != "catalog_image_vectors" {
		t.Fatalf("create collection name: %#v", create["name"])
	}
	vectorSchema := create["options"].(map[string]interface{})["vector"].(map[string]interface{})
	if vectorSchema["dimension"] != float64(3) || vectorSchema["metric"] != "cosine" {
		t.Fatalf("vector schema: %#v", vectorSchema)
	}
	indexingSchema := create["options"].(map[string]interface{})["indexing"].(map[string]interface{})
	if !reflect.DeepEqual(indexingSchema["allow"], []interface{}{"tenant_id"}) {
		t.Fatalf("selective indexing schema: %#v", indexingSchema)
	}

	replace := requests[1]["findOneAndReplace"].(map[string]interface{})
	filter := replace["filter"].(map[string]interface{})
	if filter["_id"] != "S079:ls2-front" || filter["tenant_id"] != "S079" {
		t.Fatalf("upsert filter: %#v", filter)
	}
	replacement := replace["replacement"].(map[string]interface{})
	if replacement["parent_code"] != "LS2" || replacement["tenant_id"] != "S079" {
		t.Fatalf("upsert document: %#v", replacement)
	}

	find := requests[2]["find"].(map[string]interface{})
	if find["filter"].(map[string]interface{})["tenant_id"] != "S079" {
		t.Fatalf("search tenant filter: %#v", find["filter"])
	}
	if !reflect.DeepEqual(find["sort"].(map[string]interface{})["$vector"], []interface{}{0.4, 0.5, 0.6}) {
		t.Fatalf("search vector sort: %#v", find["sort"])
	}
	options := find["options"].(map[string]interface{})
	if options["limit"] != float64(catalogImageSearchDocuments) || options["includeSimilarity"] != true {
		t.Fatalf("search options: %#v", options)
	}
}

func TestCatalogImageVerifiesAppearanceWithinSemanticCandidates(t *testing.T) {
	t.Parallel()

	render := func(gray byte) string {
		packed := bytes.Repeat([]byte{gray}, catalogAppearanceLength)
		binary.BigEndian.PutUint16(packed, 1000)
		return base64.StdEncoding.EncodeToString(packed)
	}
	for _, tc := range []struct {
		name         string
		rival        string
		query        string
		expected     string
		expectedSKUs []string
	}{
		{name: "same render below semantic leaders", rival: render(100), query: render(30), expected: "model-B", expectedSKUs: []string{"photo-SKU", "other-SKU"}},
		{name: "multiple product lines share a photo", rival: render(30), query: render(30)},
		{name: "ambiguous semantic-only results"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var cmd struct {
					Find struct {
						Projection map[string]int `json:"projection"`
					} `json:"find"`
				}
				if err := json.NewDecoder(r.Body).Decode(&cmd); err != nil || (cmd.Find.Projection["appearance"] == 1) != (tc.query != "") {
					t.Errorf("unexpected catalog projection %v (%v)", cmd.Find.Projection, err)
				}
				documents := []map[string]any{
					{"parent_code": "model-A", "sku": "rival-SKU", "name": "Similar", "$similarity": 0.898, "appearance": tc.rival},
					{"parent_code": "model-B", "sku": "other-SKU", "name": "Blue", "$similarity": 0.894, "appearance": render(75)},
					{"parent_code": "model-B", "sku": "photo-SKU", "name": "Red", "$similarity": 0.887, "appearance": render(31)},
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"documents": documents}})
			}))
			defer srv.Close()
			cfg := ProductEmbeddingConfig{AstraEndpoint: srv.URL, AstraToken: "test-token", AstraCollection: "catalog_images_test"}
			got, err := SearchCatalogImageWithAppearance(t.Context(), cfg, "fixture", CatalogImageEmbedding{Vector: []float32{1}, Appearance: tc.query})
			if err != nil || len(got) != len(tc.expectedSKUs) {
				t.Fatalf("got %v (%v) want SKUs %v", got, err, tc.expectedSKUs)
			}
			for i, item := range got {
				if item.ParentCode != tc.expected || item.SKU != tc.expectedSKUs[i] {
					t.Fatalf("unexpected ranked results: %v", got)
				}
			}
		})
	}
}

func TestConfidentCatalogImageLine(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name       string
		candidates []CatalogImageCandidate
		want       int
	}{
		{name: "no catalog match"},
		{name: "unrelated image", candidates: []CatalogImageCandidate{{ParentCode: "model-A", Similarity: 0.82}}},
		{name: "two nearly identical lines", candidates: []CatalogImageCandidate{
			{ParentCode: "model-A", Name: "red", Similarity: 0.91},
			{ParentCode: "model-A", Name: "black", Similarity: 0.907},
			{ParentCode: "model-B", Name: "red", Similarity: 0.904},
		}},
		{name: "variants of the same confirmed line", candidates: []CatalogImageCandidate{
			{ParentCode: "model-A", Name: "red", Similarity: 0.888},
			{ParentCode: "model-A", Name: "black", Similarity: 0.881},
			{ParentCode: "model-B", Name: "red", Similarity: 0.869},
			{ParentCode: "model-A", Name: "blue", Similarity: 0.868},
		}, want: 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := confidentCatalogImageLine(tc.candidates)
			if len(got) != tc.want {
				t.Fatalf("got %v, want %d confident candidates", got, tc.want)
			}
			for _, candidate := range got {
				if candidate.ParentCode != tc.candidates[0].ParentCode {
					t.Fatalf("candidate from another parent: %+v", candidate)
				}
			}
		})
	}
}

func TestCatalogImageIndexRejectsUnsafeInputsBeforeHTTP(t *testing.T) {
	t.Parallel()

	cfg := ProductEmbeddingConfig{AstraEndpoint: "http://unused.invalid", AstraToken: "token"}
	if _, err := SearchCatalogImage(context.Background(), cfg, "S079", []float32{1}); err == nil || !strings.Contains(err.Error(), "collection must be set explicitly") {
		t.Fatalf("missing explicit collection error = %v", err)
	}

	cfg.AstraCollection = "catalog_images"
	if _, err := SearchCatalogImage(context.Background(), cfg, "", []float32{1}); err == nil || !strings.Contains(err.Error(), "tenant is required") {
		t.Fatalf("missing tenant error = %v", err)
	}
	if _, err := SearchCatalogImage(context.Background(), cfg, "S079", nil); err == nil || !strings.Contains(err.Error(), "vector is required") {
		t.Fatalf("missing vector error = %v", err)
	}
	if _, err := SearchCatalogImage(context.Background(), cfg, "S079", []float32{float32(math.NaN())}); err == nil || !strings.Contains(err.Error(), "not finite") {
		t.Fatalf("nonfinite vector error = %v", err)
	}
}

func TestSearchCatalogImageRejectsMalformedDocument(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":{"documents":[{"parent_code":"LS2","name":"Missing score"}]}}`))
	}))
	defer srv.Close()

	cfg := ProductEmbeddingConfig{
		AstraEndpoint:   srv.URL,
		AstraToken:      "test-token",
		AstraCollection: "catalog_image_vectors",
	}
	_, err := SearchCatalogImage(context.Background(), cfg, "S079", []float32{1, 2, 3})
	if err == nil || !strings.Contains(err.Error(), "malformed document 0") {
		t.Fatalf("malformed document error = %v", err)
	}
}
