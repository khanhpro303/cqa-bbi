package handlers

import (
	"bufio"
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/zaloimage"
)

const taiDatCatalogCollection = "catalog_images_trial_20261203_clip"
const taiDatCatalogMatch = "LS2 MX701 Explorer Carbon – Frontier G.Titanium Red"
const taiDatCatalogQuestion = "còn bé nào 3xl ko em"
const taiDatCatalogPhotoCaption = "cho anh chọn con này 3x nha"

func taiDatCatalogProductRows(tenant string) []models.CachedProduct {
	return []models.CachedProduct{
		{TenantID: tenant, MA: "SP457288", MA_CHA: "SP459968", LIST_TEN_NHOM_VTHH: "Mũ", NHAN_HIEU_NAME: "LS2"},
		{TenantID: tenant, MA: "SP458691", MA_CHA: "SP459968", LIST_TEN_NHOM_VTHH: "Mũ", NHAN_HIEU_NAME: "LS2"},
		{TenantID: tenant, MA: "SP457291", MA_CHA: "SP459968", LIST_TEN_NHOM_VTHH: "Mũ", NHAN_HIEU_NAME: "LS2"},
	}
}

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
			if c.Name() == "set" || c.Name() == "setnx" {
				key := fmt.Sprint(args[1])
				_, found := cache.values[key]
				if !found {
					cache.values[key] = fmt.Sprint(args[2])
				}
				c.SetVal(!found)
				return nil
			}
			c.SetVal(true)
			return nil
		case *redis.Cmd:
			// engine.HoldChatSession and what ends it: sessions do not expire here.
			if c.Name() == "evalsha" && len(args) > 4 && strings.HasSuffix(fmt.Sprint(args[4]), ":holds") {
				c.SetVal([]any{cache.values[fmt.Sprint(args[3])], time.Minute.Milliseconds()})
				return nil
			}
		case *redis.IntCmd:
			if c.Name() == "exists" {
				if _, found := cache.values[fmt.Sprint(args[1])]; found {
					c.SetVal(1)
					return nil
				}
			}
			if c.Name() == "del" {
				delete(cache.values, fmt.Sprint(args[1]))
			}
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

func installTaiDatCatalogReplay(t *testing.T, cfg *config.Config, original personalZaloChatbotRequest, fixtureDir string) *atomic.Int32 {
	t.Helper()
	var candidates []json.RawMessage
	vector := make([]float32, engine.CatalogImageVectorDimension)
	vector[0] = 1
	if fixtureDir == "" {
		candidates = []json.RawMessage{
			json.RawMessage(`{"_id":"red","name":"LS2 MX701 Explorer Carbon – Frontier G.Titanium Red","parent_code":"SP459968","$similarity":0.8876153}`),
			json.RawMessage(`{"_id":"orange","name":"LS2 MX701 Explorer Carbon – Edge Fluo Orange","parent_code":"SP459968","$similarity":0.8830725}`),
			json.RawMessage(`{"_id":"blue","name":"LS2 MX701 Explorer Carbon – Frontier G.Black Blue","parent_code":"SP459968","$similarity":0.8752456}`),
		}
	} else {
		var tools []erpMCPTool
		for _, tool := range erpMCPToolsForAgent("public") {
			switch tool.Name {
			case "search_products", "search_product_variants", "inventory_by_sku", "inventory_by_line", agents.ToolSearchProductByImage:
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
	// The trial captured names and parent codes. Supply fixture SKU and category
	// fields to exercise the same permissions as the production index projection.
	skus := map[string]string{"red": "SP457288", "orange": "SP458691", "blue": "SP457291", "atlantis": "SP457294"}
	for i, raw := range candidates {
		var row map[string]any
		if err := json.Unmarshal(raw, &row); err != nil {
			t.Fatal(err)
		}
		row["category"] = "Nón bảo hiểm"
		if id, ok := row["_id"].(string); ok {
			row["sku"] = skus[id]
		}
		encoded, err := json.Marshal(row)
		if err != nil {
			t.Fatal(err)
		}
		candidates[i] = encoded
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
			t.Errorf("each replay should query the trial index once on demand, got %d", searches.Load())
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
	cfg.CatalogImageEncoderURL = installCatalogReplayPhoto(t, vector)
	cfg.CatalogImageTenantID = original.TenantID
	t.Setenv("JWT_SECRET", strings.Repeat("x", 32))
	t.Setenv("ENCRYPTION_KEY", cfg.EncryptionKey)
	t.Setenv("DB_PASSWORD", "fixture")
	t.Setenv("ASTRA_DB_API_ENDPOINT", cfg.AstraDBAPIEndpoint)
	t.Setenv("ASTRA_DB_TOKEN", cfg.AstraDBToken)
	t.Setenv("ASTRA_DB_KEYSPACE", "")
	t.Setenv("ASTRA_DB_CATALOG_IMAGE_COLLECTION", cfg.AstraDBCatalogImageCollection)
	t.Setenv("CATALOG_IMAGE_ENCODER_URL", cfg.CatalogImageEncoderURL)
	t.Setenv("CATALOG_IMAGE_TENANT_ID", cfg.CatalogImageTenantID)
	return &searches
}

func runCatalogReplayTool(t *testing.T, tenantID, prompt string, flowRequest *http.Request) string {
	t.Helper()
	ref := regexp.MustCompile(`anh_[a-f0-9]+_1`).FindString(prompt)
	if ref == "" {
		t.Errorf("catalog image reference was missing from the prompt: %q", prompt)
		return ""
	}
	router := gin.New()
	router.POST("/mcp/erp/:tenantId", ERPMCP)
	request := func(body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "/mcp/erp/"+tenantID, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Agent-Token", flowRequest.Header.Get("X-Langflow-Global-Var-CQA_ERP_AGENT_TOKEN"))
		r.Header.Set("X-Permission-Token", flowRequest.Header.Get("X-Langflow-Global-Var-ERP_PERMISSION_TOKEN"))
		res := httptest.NewRecorder()
		router.ServeHTTP(res, r)
		return res
	}
	listed := request(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
	if listed.Code != http.StatusOK || !strings.Contains(listed.Body.String(), agents.ToolSearchProductByImage) {
		t.Errorf("tool discovery did not offer catalog image search to the signed turn: %d %s", listed.Code, listed.Body)
		return ""
	}
	call := fmt.Sprintf(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":%q,"arguments":{"image_ref":%q}}}`, agents.ToolSearchProductByImage, ref)
	var output string
	for i := 0; i < 2; i++ { // The second call should reuse the same result.
		res := request(call)
		if res.Code != http.StatusOK || !strings.Contains(res.Body.String(), taiDatCatalogMatch) || strings.Contains(res.Body.String(), `"isError":true`) {
			t.Errorf("image MCP did not match the referenced photo: %d %s", res.Code, res.Body)
		}
		output = res.Body.String()
	}
	return output
}

func installCatalogReplayPhoto(t *testing.T, vector []float32) string {
	t.Helper()
	var data []byte
	if path := os.Getenv("CQA_CATALOG_REPLAY_PHOTO"); path != "" {
		var err error
		if data, err = os.ReadFile(path); err != nil {
			t.Fatal(err)
		}
	} else {
		var photo bytes.Buffer
		if err := png.Encode(&photo, image.NewRGBA(image.Rect(0, 0, 1, 1))); err != nil {
			t.Fatal(err)
		}
		data = photo.Bytes()
	}
	mediaType := http.DetectContentType(data)
	var downloads, encodes atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /photo":
			downloads.Add(1)
			w.Header().Set("Content-Type", mediaType)
			_, _ = w.Write(data)
		case "POST /embed":
			encodes.Add(1)
			body, err := io.ReadAll(r.Body)
			if err != nil || !bytes.Equal(body, data) || r.Header.Get("Content-Type") != mediaType {
				t.Errorf("encoder did not receive the original photo bytes and content type: %v", err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"model": engine.CatalogImageEncoderModel, "revision": engine.CatalogImageEncoderRevision, "vector": vector,
			})
		default:
			t.Errorf("unexpected photo or encoder request: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	t.Cleanup(func() {
		if downloads.Load() != 1 || encodes.Load() != 1 {
			t.Errorf("original photo should be downloaded and embedded once across both turns, got %d downloads and %d embeddings",
				downloads.Load(), encodes.Load())
		}
	})
	previousDownload, previousDescribe := downloadCatalogImage, describePersonalZaloPhotos
	downloadCatalogImage = func(ctx context.Context, photoURL string) (ai.ImageInput, error) {
		if photoURL != testPersonalPhotoURL {
			return ai.ImageInput{}, fmt.Errorf("unexpected signed photo attachment")
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+"/photo", nil)
		if err != nil {
			return ai.ImageInput{}, err
		}
		resp, err := server.Client().Do(req)
		if err != nil {
			return ai.ImageInput{}, err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return ai.ImageInput{}, fmt.Errorf("fixture photo returned status %d", resp.StatusCode)
		}
		body, err := io.ReadAll(resp.Body)
		return ai.ImageInput{MediaType: resp.Header.Get("Content-Type"), Data: body}, err
	}
	// This test exercises catalog matching. Keep the separate image description
	// model local so it cannot fetch the fixture CDN URL.
	describePersonalZaloPhotos = func(context.Context, *config.Config, string, string, []zaloimage.PersonalPhoto) []string {
		return nil
	}
	t.Cleanup(func() {
		downloadCatalogImage, describePersonalZaloPhotos = previousDownload, previousDescribe
	})
	return server.URL + "/embed"
}

func postSignedCatalogReplayTurn(t *testing.T, router http.Handler, path string, turn personalZaloChatbotRequest, importSecret, gatewaySecret string) *httptest.ResponseRecorder {
	t.Helper()
	body, err := json.Marshal(turn)
	if err != nil {
		t.Fatal(err)
	}
	timestamp := fmt.Sprint(time.Now().Unix())
	sign := func(secret string) string {
		mac := hmac.New(sha256.New, []byte(secret))
		fmt.Fprintf(mac, "%s.%s.", timestamp, turn.RequestID)
		mac.Write(body)
		return hex.EncodeToString(mac.Sum(nil))
	}
	request := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-CQA-Request-Id", turn.RequestID)
	request.Header.Set("X-CQA-Timestamp", timestamp)
	request.Header.Set("X-CQA-Signature", sign(importSecret))
	request.Header.Set("X-CQA-Chatbot-Signature", sign(gatewaySecret))
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	return response
}
