package main

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/vietbui/chat-quality-agent/engine"
)

func TestQueryCatalogVectorAcceptsEncoderObjectAndLegacyArray(t *testing.T) {
	pixels := make([]byte, 2+24*24*3)
	pixels[0], pixels[1] = 3, 232
	appearance := base64.StdEncoding.EncodeToString(pixels)
	for i := 2; i < len(pixels); i++ {
		pixels[i] = 100
	}
	otherAppearance := base64.StdEncoding.EncodeToString(pixels)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		var query struct {
			Find struct {
				Filter map[string]string    `json:"filter"`
				Sort   map[string][]float32 `json:"sort"`
			} `json:"find"`
		}
		err := json.NewDecoder(request.Body).Decode(&query)
		if err != nil || query.Find.Filter["tenant_id"] != "tenant" || len(query.Find.Sort["$vector"]) != engine.CatalogImageVectorDimension {
			t.Errorf("unexpected Astra request: %v (%v)", query, err)
		}
		fmt.Fprintf(w, `{"data":{"documents":[
			{"sku":"OTHER","parent_code":"other","name":"Other model","$similarity":0.90,"appearance":%q},
			{"sku":"EXACT","parent_code":"exact","name":"Exact model","$similarity":0.89,"appearance":%q}
		]}}`, otherAppearance, appearance)
	}))
	defer server.Close()
	cfg := engine.ProductEmbeddingConfig{AstraEndpoint: server.URL, AstraToken: "test", AstraCollection: engine.ProductionCatalogImageCollection}
	vector := "[" + strings.Repeat("0,", engine.CatalogImageVectorDimension-1) + "1]"

	legacy, err := queryCatalogVector(t.Context(), cfg, "tenant", strings.NewReader(vector))
	if err != nil || len(legacy) != 0 {
		t.Errorf("legacy near tie should abstain, got %v (%v)", legacy, err)
	}
	object := fmt.Sprintf(`{"model":"ignored by catalog query","vector":%s,"appearance":%q}`, vector, appearance)
	ranked, err := queryCatalogVector(t.Context(), cfg, "tenant", strings.NewReader(object))
	if err != nil || len(ranked) != 1 || ranked[0].ParentCode != "exact" {
		t.Errorf("appearance should resolve the tie, got %v (%v)", ranked, err)
	}
}

func TestQueryCatalogVectorRejectsInvalidInput(t *testing.T) {
	for _, input := range []string{
		"[] {}",
		`{"vector":[1,"invalid"]}`,
		`{"appearance":"missing vector"}`,
		strings.Repeat(" ", 64<<10) + "[]",
	} {
		if _, err := queryCatalogVector(t.Context(), engine.ProductEmbeddingConfig{}, "tenant", strings.NewReader(input)); err == nil {
			t.Errorf("expected invalid embedding to fail")
		}
	}
}
