package engine

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/vietbui/chat-quality-agent/db/models"
)

func TestCatalogImageSyncSourcesDeduplicateSizesAndKeepScopes(t *testing.T) {
	base := models.CachedProduct{
		MA: "SKU-A", MA_CHA: "LINE", TEN: "Helmet – ECE 22.06 Red – M", THUOC_TINH_1: "ECE 22.06 Red",
		THUOC_TINH_2: "M", LINK_ANH: "https://cdn.example/a.jpg?signature=private", NHAN_HIEU_NAME: "Brand",
		LIST_TEN_NHOM_VTHH: "helmets, full face",
	}
	larger := base
	larger.MA, larger.TEN, larger.THUOC_TINH_2, larger.LINK_ANH = "SKU-B", "Helmet – ECE 22.06 Red – XXL", "XXL", "https://cdn.example/b.jpg"
	larger.LIST_TEN_NHOM_VTHH = "FULL FACE;helmets"
	otherScope := base
	otherScope.MA, otherScope.LIST_TEN_NHOM_VTHH = "SKU-C", "trade-only"
	otherEdition := base
	otherEdition.MA, otherEdition.TEN, otherEdition.THUOC_TINH_1 = "SKU-D", "Helmet – ECE 22.05 Red – M", "ECE 22.05 Red"
	copy := base
	copy.MA = "SKU-A_DK"
	badURL := base
	badURL.MA, badURL.LINK_ANH = "SKU-E", "https://user:password@example.test/image"

	sources := catalogImageSources("tenant", []models.CachedProduct{larger, copy, base, otherEdition, otherScope, badURL})
	if len(sources) != 3 {
		t.Fatalf("expected one photo per edition and scope, got %d", len(sources))
	}
	var selected catalogImageSource
	for _, source := range sources {
		if source.SKU == base.MA {
			selected = source
		}
		if source.SKU == larger.MA {
			t.Errorf("duplicated same colorway across sizes: %#v", source)
		}
	}
	if selected.Name != "Helmet – ECE 22.06 Red" {
		t.Errorf("display name = %q", selected.Name)
	}
	metadata, err := json.Marshal(selected.catalogImageSyncDocument)
	if err != nil || strings.Contains(string(metadata), "signature") {
		t.Fatalf("URL must stay outside Astra metadata: %s (%v)", metadata, err)
	}
	oldFingerprint := catalogImageFingerprint(selected.ImageID, selected.Name, selected.Category, selected.SKU,
		selected.imageURL, CatalogImageEncoderRevision)
	todo, stale := planCatalogImageSync(map[string]catalogImageSource{selected.ID: selected}, map[string]string{selected.ID: oldFingerprint}, false)
	if len(todo) != 1 || todo[0].ID != selected.ID || len(stale) != 0 {
		t.Fatalf("appearance migration should refresh the existing document: todo=%v stale=%v", todo, stale)
	}
	base.LINK_ANH = "https://cdn.example/new.jpg"
	updated := catalogImageSources("tenant", []models.CachedProduct{base})
	if changed := updated[selected.ID]; changed.Fingerprint == "" || changed.Fingerprint == selected.Fingerprint {
		t.Fatal("changed image URL should update the same document")
	}
}

func TestCatalogImageSyncPlanUpdatesAndPrunes(t *testing.T) {
	source := func(id, fingerprint string) catalogImageSource {
		return catalogImageSource{catalogImageSyncDocument: catalogImageSyncDocument{ID: id, Fingerprint: fingerprint}}
	}
	sources := map[string]catalogImageSource{"a": source("a", "same"), "b": source("b", "new"), "c": source("c", "unseen")}
	indexed := map[string]string{"a": "same", "b": "old", "d": "removed"}
	todo, stale := planCatalogImageSync(sources, indexed, false)
	if len(todo) != 2 || todo[0].ID != "b" || todo[1].ID != "c" || !slices.Equal(stale, []string{"d"}) {
		t.Fatalf("unexpected plan todo=%v stale=%v", todo, stale)
	}
	refresh, _ := planCatalogImageSync(sources, indexed, true)
	if len(refresh) != 3 {
		t.Fatalf("refresh should include every source: %v", refresh)
	}
	if sameCatalogImageSources(catalogImageSourceSnapshot{sources}, catalogImageSourceSnapshot{map[string]catalogImageSource{"a": sources["a"]}}) {
		t.Fatal("changed cache snapshot must block pruning")
	}
}

func TestCatalogImageSyncAstraScoping(t *testing.T) {
	tenant := "tenant-a"
	id := managedCatalogImageID + tenant + ":a"
	var pages, writes, deletes atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var commands map[string]json.RawMessage
		if err := json.NewDecoder(r.Body).Decode(&commands); err != nil {
			t.Error(err)
			http.Error(w, "invalid JSON", http.StatusBadRequest)
			return
		}
		switch {
		case commands["find"] != nil:
			var command struct {
				Filter  map[string]string `json:"filter"`
				Options map[string]string `json:"options"`
			}
			if err := json.Unmarshal(commands["find"], &command); err != nil || command.Filter["tenant_id"] != tenant {
				t.Errorf("find did not isolate tenant: %+v (%v)", command, err)
			}
			pages.Add(1)
			if command.Options["pageState"] == "" {
				fmt.Fprintf(w, `{"data":{"documents":[{"_id":%q,"parent_code":"LINE","fingerprint":"known","encoder_revision":%q}],"nextPageState":"next"}}`, id, CatalogImageEncoderRevision)
			} else {
				fmt.Fprintf(w, `{"data":{"documents":[{"_id":"operator","parent_code":"LINE"},{"_id":%q,"parent_code":"OTHER"}]}}`, managedCatalogImageID+tenant+":b")
			}
		case commands["findOneAndReplace"] != nil:
			write := writes.Add(1)
			var command struct {
				Filter      map[string]string `json:"filter"`
				Replacement struct {
					ID         string    `json:"_id"`
					SKU        string    `json:"sku"`
					Vector     []float32 `json:"$vector"`
					Appearance *string   `json:"appearance"`
				} `json:"replacement"`
			}
			err := json.Unmarshal(commands["findOneAndReplace"], &command)
			if err != nil || command.Filter["tenant_id"] != tenant || command.Filter["_id"] != id ||
				command.Replacement.ID != id || command.Replacement.SKU != "SKU-A" || len(command.Replacement.Vector) != CatalogImageVectorDimension {
				t.Errorf("wrong scoped upsert query: %+v (%v)", command, err)
			}
			switch {
			case write == 1 && (command.Replacement.Appearance == nil || *command.Replacement.Appearance != "fixture-profile"):
				t.Errorf("configured appearance was not saved: %+v", command.Replacement)
			case write == 2 && command.Replacement.Appearance != nil:
				t.Errorf("missing appearance field should be omitted: %+v", command.Replacement)
			}
			fmt.Fprint(w, `{"data":{"document":null}}`)
		case commands["deleteMany"] != nil:
			deletes.Add(1)
			var command struct {
				Filter struct {
					TenantID string `json:"tenant_id"`
					ID       struct {
						In []string `json:"$in"`
					} `json:"_id"`
				} `json:"filter"`
			}
			err := json.Unmarshal(commands["deleteMany"], &command)
			if err != nil || command.Filter.TenantID != tenant || len(command.Filter.ID.In) == 0 || len(command.Filter.ID.In) > 20 {
				t.Errorf("wrong scoped prune query: %+v (%v)", command, err)
			}
			fmt.Fprintf(w, `{"status":{"deletedCount":%d}}`, len(command.Filter.ID.In))
		default:
			t.Error("unexpected Astra command")
			http.Error(w, "unexpected", http.StatusBadRequest)
		}
	}))
	defer server.Close()
	cfg := ProductEmbeddingConfig{AstraEndpoint: server.URL, AstraToken: "test", AstraCollection: ProductionCatalogImageCollection}
	existing, err := loadIndexedCatalogImages(t.Context(), cfg, tenant, "LINE")
	if err != nil || pages.Load() != 2 || len(existing) != 1 || existing[id] != "known" {
		t.Fatalf("managed scope listing = %v, pages=%d (%v)", existing, pages.Load(), err)
	}
	doc := catalogImageSyncDocument{ID: id, TenantID: tenant, SKU: "SKU-A", ParentCode: "LINE"}
	for _, appearance := range []string{"fixture-profile", ""} {
		embedding := CatalogImageEmbedding{
			Vector:     make([]float32, CatalogImageVectorDimension),
			Appearance: appearance,
		}
		if err := upsertIndexedCatalogImage(t.Context(), cfg, doc, embedding); err != nil {
			t.Fatalf("scoped upsert: %v", err)
		}
	}
	if writes.Load() != 2 {
		t.Fatalf("scoped upsert writes=%d", writes.Load())
	}
	stale := make([]string, 21)
	for i := range stale {
		stale[i] = fmt.Sprintf("%s%d", id, i)
	}
	if removed, err := deleteIndexedCatalogImages(t.Context(), cfg, tenant, stale); err != nil || removed != 21 || deletes.Load() != 2 {
		t.Fatalf("scoped prune removed=%d deletes=%d (%v)", removed, deletes.Load(), err)
	}
}
