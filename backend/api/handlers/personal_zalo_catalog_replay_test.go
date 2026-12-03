package handlers

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/redis/go-redis/v9"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/engine"
)

const taiDatCatalogCollection = "catalog_images_trial_20261203_clip"
const taiDatCatalogMatch = "LS2 MX701 Explorer Carbon – Frontier G.Titanium Red"
const taiDatCatalogQuestion = "còn bé nào 3xl ko em"

// catalogReplayRedis handles cache operations without a Redis daemon.
type catalogReplayRedis struct {
	mu     sync.Mutex
	values map[string]string
}

func (*catalogReplayRedis) DialHook(redis.DialHook) redis.DialHook {
	return func(context.Context, string, string) (net.Conn, error) {
		return nil, fmt.Errorf("catalog replay never dials Redis")
	}
}

func (cache *catalogReplayRedis) ProcessHook(next redis.ProcessHook) redis.ProcessHook {
	return func(ctx context.Context, cmd redis.Cmder) error {
		cache.mu.Lock()
		defer cache.mu.Unlock()
		args := cmd.Args()
		switch c := cmd.(type) {
		case *redis.SliceCmd:
			if c.Name() == "mget" {
				values := make([]any, len(args)-1)
				for i, key := range args[1:] {
					if value, ok := cache.values[fmt.Sprint(key)]; ok {
						values[i] = value
					}
				}
				c.SetVal(values)
				return nil
			}
		case *redis.StatusCmd:
			if c.Name() == "set" {
				value, ok := args[2].([]byte)
				if ok {
					cache.values[fmt.Sprint(args[1])] = string(value)
				} else {
					cache.values[fmt.Sprint(args[1])] = fmt.Sprint(args[2])
				}
				c.SetVal("OK")
				return nil
			}
		case *redis.StringCmd:
			if value, ok := cache.values[fmt.Sprint(args[1])]; ok {
				c.SetVal(value)
				return nil
			}
			return redis.Nil
		case *redis.BoolCmd:
			c.SetVal(true)
			return nil
		case *redis.IntCmd:
			c.SetVal(0)
			return nil
		}
		return next(ctx, cmd)
	}
}

func (*catalogReplayRedis) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return next
}

func taiDatCatalogReplayReply(t *testing.T, mode, fallback string) string {
	t.Helper()
	dir := os.Getenv("CQA_CAPTURE_CATALOG_REPLAY")
	if dir == "" {
		return fallback
	}
	file, err := os.Open(filepath.Join(dir, "tai-dat-model-results.jsonl"))
	if os.IsNotExist(err) {
		return fallback
	}
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		var result struct {
			Mode   string `json:"mode"`
			Answer string `json:"answer"`
			Passed bool   `json:"passed"`
		}
		if err := json.Unmarshal(scanner.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		if result.Mode == mode {
			if !result.Passed || result.Answer == "" {
				t.Fatalf("%s model reply did not pass the replay checks", mode)
			}
			return result.Answer
		}
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	t.Fatalf("recorded trial is missing a %s model reply", mode)
	return fallback
}

func installTaiDatCatalogReplay(t *testing.T, cfg *config.Config, original personalZaloChatbotRequest, fixtureDir string) {
	t.Helper()
	var candidates []json.RawMessage
	vector := []float32{1, 0, 0}
	if fixtureDir == "" {
		candidates = []json.RawMessage{
			json.RawMessage(`{"name":"LS2 MX701 Explorer Carbon – Frontier G.Titanium Red","parent_code":"SP459968","$similarity":0.8876153}`),
			json.RawMessage(`{"name":"LS2 MX701 Explorer Carbon – Edge Fluo Orange","parent_code":"SP459968","$similarity":0.8830725}`),
			json.RawMessage(`{"name":"LS2 MX701 Explorer Carbon – Frontier G.Black Blue","parent_code":"SP459968","$similarity":0.8752456}`),
		}
	} else {
		var tools []erpMCPTool
		for _, tool := range erpMCPToolsForAgent("public") {
			switch tool.Name {
			case "search_products", "search_product_variants", "inventory_by_sku", "inventory_by_line":
				tools = append(tools, tool)
			}
		}
		encodedTools, err := json.MarshalIndent(tools, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(fixtureDir, "erp-tool-schemas.json"), encodedTools, 0o600); err != nil {
			t.Fatal(err)
		}
		jsonl, err := os.Open(filepath.Join(fixtureDir, "astra-results.jsonl"))
		if err != nil {
			t.Fatal(err)
		}
		defer jsonl.Close()
		scanner := bufio.NewScanner(jsonl)
		for scanner.Scan() {
			var result struct {
				Query      string            `json:"query"`
				Candidates []json.RawMessage `json:"candidates"`
			}
			if err := json.Unmarshal(scanner.Bytes(), &result); err != nil {
				t.Fatal(err)
			}
			if result.Query == "tai_dat_full_screenshot" {
				candidates = result.Candidates
				break
			}
		}
		if err := scanner.Err(); err != nil {
			t.Fatal(err)
		}
		if len(candidates) == 0 {
			t.Fatal("Astra screenshot candidates were not captured")
		}
		encoded, err := os.ReadFile(filepath.Join(fixtureDir, "final-screenshot-vector.json"))
		if err != nil {
			t.Fatal(err)
		}
		var result struct {
			Vector []float32 `json:"vector"`
		}
		if err := json.Unmarshal(encoded, &result); err != nil || len(result.Vector) != 512 {
			t.Fatalf("invalid screenshot embedding: %v", err)
		}
		vector = result.Vector
	}
	// Asset categories are public catalog metadata. Add them to the query projection
	// used by the handler because the captured trial only requested name and code.
	for i, raw := range candidates {
		var row map[string]any
		if err := json.Unmarshal(raw, &row); err != nil {
			t.Fatal(err)
		}
		row["category"] = "Nón bảo hiểm"
		candidates[i], _ = json.Marshal(row)
	}
	var searches atomic.Int32
	astra := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		searches.Add(1)
		var request struct {
			Find struct {
				Filter map[string]string    `json:"filter"`
				Sort   map[string][]float32 `json:"sort"`
			} `json:"find"`
		}
		if err := json.NewDecoder(req.Body).Decode(&request); err != nil ||
			req.URL.Path != "/api/json/v1/default_keyspace/"+taiDatCatalogCollection ||
			request.Find.Filter["tenant_id"] != original.TenantID ||
			len(request.Find.Sort["$vector"]) != len(vector) {
			t.Errorf("unexpected Astra query for original photo: path=%s err=%v", req.URL.Path, err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"documents": candidates}})
	}))
	t.Cleanup(astra.Close)
	t.Cleanup(func() {
		if searches.Load() != 1 {
			t.Errorf("each replay should query the trial index once at the original image, got %d", searches.Load())
		}
	})

	redisClient := redis.NewClient(&redis.Options{Addr: "127.0.0.1:0"})
	redisClient.AddHook(&catalogReplayRedis{values: make(map[string]string)})
	previousRedis := db.RedisClient
	db.RedisClient = redisClient
	t.Cleanup(func() {
		db.RedisClient = previousRedis
		_ = redisClient.Close()
	})
	cfg.AstraDBAPIEndpoint = astra.URL
	cfg.AstraDBToken = "catalog-replay-token"
	cfg.AstraDBCatalogImageCollection = taiDatCatalogCollection
	cfg.CatalogImageEncoderURL = "http://127.0.0.1:0/embed"
	cfg.CatalogImageTrialTenantID = original.TenantID
	original.ImageAttachments = []personalZaloPhoto{{URL: testPersonalPhotoURL}}
	out := catalogImageTurnContext(t.Context(), redisClient, taiDatCatalogCollection, original, func(ctx context.Context, _ string) ([]engine.CatalogImageCandidate, error) {
		return engine.SearchCatalogImage(ctx, engine.ProductEmbeddingConfig{
			AstraEndpoint: astra.URL, AstraToken: cfg.AstraDBToken, AstraCollection: taiDatCatalogCollection,
		}, original.TenantID, vector)
	})
	if !strings.Contains(out, taiDatCatalogMatch) || !strings.Contains(out, "Tin ảnh "+original.MessageID) {
		t.Fatalf("original image was not linked to the Astra candidates: %s", out)
	}
}
