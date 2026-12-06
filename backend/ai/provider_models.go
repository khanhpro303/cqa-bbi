package ai

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// Live model lists for the vendors whose keys a tenant saves (Claude, Gemini,
// OpenAI). Each vendor's list-models endpoint is called with the tenant's own
// key; only models that can answer a chat are kept, and each gets a readable
// name ("gemini-3.1-flash-lite" → "Gemini 3.1 Flash Lite").
//
// The key is sent in a header only (never in the URL) and never appears in an
// error: errors carry the HTTP status, not the vendor's response body, since
// some vendors echo part of a rejected key.

// ProviderModel is one model a provider can serve.
type ProviderModel struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Vision: the model reads images.
	Vision        bool `json:"vision"`
	ContextLength int  `json:"context_length,omitempty"`
}

// ModelListProviders are the providers ProviderModels can list. OpenRouter
// and 9router have their own catalogs (OpenRouterFreeModels, FetchNineRouterModels).
var ModelListProviders = []string{"claude", "gemini", "openai"}

// CanListProviderModels reports whether ProviderModels supports provider.
func CanListProviderModels(provider string) bool {
	for _, p := range ModelListProviders {
		if p == provider {
			return true
		}
	}
	return false
}

// ProviderModelsError is a failed list-models call. Status is the vendor's
// HTTP status (0 when the request did not get an answer).
type ProviderModelsError struct {
	Provider string
	Status   int
	Reason   string
}

func (e *ProviderModelsError) Error() string {
	if e.Status > 0 {
		return fmt.Sprintf("%s models: HTTP %d", e.Provider, e.Status)
	}
	return fmt.Sprintf("%s models: %s", e.Provider, e.Reason)
}

// InvalidKey reports whether the vendor rejected the key.
func (e *ProviderModelsError) InvalidKey() bool {
	return e.Status == http.StatusUnauthorized || e.Status == http.StatusForbidden
}

// ProviderModelsResult is a model list and where it came from.
type ProviderModelsResult struct {
	Models    []ProviderModel
	FetchedAt time.Time
	// Source: "live" (just fetched), "cache" (fetched recently) or "stale"
	// (the last good list, served because a new fetch failed; Err says why).
	Source string
	Err    error
}

const (
	providerModelsTTL             = time.Hour
	providerModelsRefreshCooldown = 15 * time.Second
	providerModelsForget          = 24 * time.Hour
	providerModelsMaxBytes        = 8 << 20
	providerModelsMaxPages        = 20
)

type providerModelsEntry struct {
	models    []ProviderModel
	fetchedAt time.Time
	triedAt   time.Time
	tryErr    error
}

var (
	providerModelsMu    sync.Mutex
	providerModelsCache = map[string]*providerModelsEntry{}
	// providerModelsFetch is swapped in tests.
	providerModelsFetch = FetchProviderModels
	providerModelsNow   = time.Now
)

// ProviderModels lists a provider's chat models with a tenant's key, cached
// for an hour per key and URL. refresh skips the cache (at most once per 15
// seconds per key). When a fetch fails, the last good list is returned with
// Source "stale"; with no list at all, the error is returned.
func ProviderModels(ctx context.Context, provider, apiKey, baseURL string, refresh bool) (ProviderModelsResult, error) {
	if !CanListProviderModels(provider) {
		return ProviderModelsResult{}, fmt.Errorf("cannot list models for provider %q", provider)
	}
	if strings.TrimSpace(apiKey) == "" {
		return ProviderModelsResult{}, errors.New("API key not configured")
	}
	cacheKey := providerModelsCacheKey(provider, apiKey, baseURL)

	providerModelsMu.Lock()
	defer providerModelsMu.Unlock()
	now := providerModelsNow()
	entry := providerModelsCache[cacheKey]
	if entry != nil {
		fresh := entry.models != nil && now.Sub(entry.fetchedAt) < providerModelsTTL
		// A fetch in the last 15 seconds answers refreshes and failures too,
		// so a bad key or a flood of clicks does not hammer the vendor.
		recentTry := now.Sub(entry.triedAt) < providerModelsRefreshCooldown
		if (!refresh && fresh) || recentTry {
			if entry.models == nil {
				return ProviderModelsResult{}, entry.tryErr
			}
			return entry.result("cache"), nil
		}
	}
	if err := ctx.Err(); err != nil {
		return ProviderModelsResult{}, err
	}

	models, err := providerModelsFetch(ctx, provider, apiKey, baseURL)
	if err != nil && ctx.Err() != nil {
		// The caller went away; that says nothing about the provider.
		return ProviderModelsResult{}, err
	}
	now = providerModelsNow()
	if entry == nil {
		entry = &providerModelsEntry{}
		pruneProviderModelsCache(now)
		providerModelsCache[cacheKey] = entry
	}
	entry.triedAt, entry.tryErr = now, err
	if err != nil {
		if entry.models != nil {
			return entry.result("stale"), nil
		}
		return ProviderModelsResult{}, err
	}
	entry.models, entry.fetchedAt = models, now
	return entry.result("live"), nil
}

func (e *providerModelsEntry) result(source string) ProviderModelsResult {
	if e.models == nil {
		return ProviderModelsResult{Source: source, Err: e.tryErr}
	}
	out := ProviderModelsResult{Models: e.models, FetchedAt: e.fetchedAt, Source: source}
	if source == "stale" || (source == "cache" && e.tryErr != nil) {
		out.Source, out.Err = "stale", e.tryErr
	}
	return out
}

// providerModelsCacheKey never stores the key itself, only a hash of it.
func providerModelsCacheKey(provider, apiKey, baseURL string) string {
	sum := sha256.Sum256([]byte(provider + "\x00" + strings.TrimSpace(baseURL) + "\x00" + apiKey))
	return hex.EncodeToString(sum[:])
}

func pruneProviderModelsCache(now time.Time) {
	for key, entry := range providerModelsCache {
		if now.Sub(entry.triedAt) > providerModelsForget && now.Sub(entry.fetchedAt) > providerModelsForget {
			delete(providerModelsCache, key)
		}
	}
}

// ResetProviderModelsCache drops every cached list (tests).
func ResetProviderModelsCache() {
	providerModelsMu.Lock()
	providerModelsCache = map[string]*providerModelsEntry{}
	providerModelsMu.Unlock()
}

var providerModelsHTTPClient = &http.Client{
	Timeout: 20 * time.Second,
	// A redirect could carry the key header to another host.
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// FetchProviderModels calls the provider's list-models endpoint (all pages),
// keeps chat models and names them. baseURL is the tenant's custom gateway
// for that provider, as the chat calls use it; empty means the vendor's API.
func FetchProviderModels(ctx context.Context, provider, apiKey, baseURL string) ([]ProviderModel, error) {
	switch provider {
	case "claude":
		return fetchClaudeModels(ctx, apiKey, baseURL)
	case "gemini":
		return fetchGeminiModels(ctx, apiKey, baseURL)
	case "openai":
		return fetchOpenAIModels(ctx, apiKey, baseURL)
	}
	return nil, fmt.Errorf("cannot list models for provider %q", provider)
}

func getProviderModelsPage(ctx context.Context, provider, endpoint string, headers map[string]string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return &ProviderModelsError{Provider: provider, Reason: "invalid URL"}
	}
	req.Header.Set("Accept", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := providerModelsHTTPClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		// The URL holds no key, but keep the message generic all the same.
		return &ProviderModelsError{Provider: provider, Reason: "request failed"}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
		return &ProviderModelsError{Provider: provider, Status: resp.StatusCode}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, providerModelsMaxBytes+1))
	if err != nil {
		return &ProviderModelsError{Provider: provider, Reason: "read failed"}
	}
	if len(body) > providerModelsMaxBytes {
		return &ProviderModelsError{Provider: provider, Reason: "response too large"}
	}
	if err := json.Unmarshal(body, out); err != nil {
		return &ProviderModelsError{Provider: provider, Reason: "unexpected response"}
	}
	return nil
}

// ---- Claude: GET /v1/models (x-api-key), newest first ----

func fetchClaudeModels(ctx context.Context, apiKey, baseURL string) ([]ProviderModel, error) {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if base == "" {
		base = "https://api.anthropic.com"
	}
	headers := map[string]string{"x-api-key": apiKey, "anthropic-version": "2023-06-01"}
	var raw []claudeModelJSON
	afterID := ""
	for page := 0; page < providerModelsMaxPages; page++ {
		q := url.Values{"limit": {"1000"}}
		if afterID != "" {
			q.Set("after_id", afterID)
		}
		var parsed struct {
			Data    []claudeModelJSON `json:"data"`
			HasMore bool              `json:"has_more"`
			LastID  string            `json:"last_id"`
		}
		if err := getProviderModelsPage(ctx, "claude", base+"/v1/models?"+q.Encode(), headers, &parsed); err != nil {
			return nil, err
		}
		raw = append(raw, parsed.Data...)
		if !parsed.HasMore || parsed.LastID == "" || parsed.LastID == afterID {
			break
		}
		afterID = parsed.LastID
	}
	return parseClaudeModels(raw, baseURL != ""), nil
}

type claudeModelJSON struct {
	ID             string `json:"id"`
	Type           string `json:"type"`
	MaxInputTokens int    `json:"max_input_tokens"`
	Capabilities   *struct {
		ImageInput struct {
			Supported bool `json:"supported"`
		} `json:"image_input"`
	} `json:"capabilities"`
}

// parseClaudeModels keeps the API's order (newest first). A custom gateway
// may serve other vendors' models in OpenAI format; non-chat ones are dropped.
func parseClaudeModels(raw []claudeModelJSON, customGateway bool) []ProviderModel {
	out := []ProviderModel{}
	seen := map[string]bool{}
	for _, m := range raw {
		id := strings.TrimSpace(m.ID)
		if id == "" || seen[id] || (customGateway && !isChatModelID(id)) {
			continue
		}
		seen[id] = true
		vision := true
		if m.Capabilities != nil {
			vision = m.Capabilities.ImageInput.Supported
		}
		out = append(out, ProviderModel{ID: id, Name: ModelDisplayName(id), Vision: vision, ContextLength: m.MaxInputTokens})
	}
	return out
}

// ---- Gemini: GET /v1beta/models (x-goog-api-key) ----

type geminiModelJSON struct {
	Name                       string   `json:"name"`
	SupportedGenerationMethods []string `json:"supportedGenerationMethods"`
	InputTokenLimit            int      `json:"inputTokenLimit"`
}

func fetchGeminiModels(ctx context.Context, apiKey, baseURL string) ([]ProviderModel, error) {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if base == "" {
		base = "https://generativelanguage.googleapis.com"
	}
	headers := map[string]string{"x-goog-api-key": apiKey}
	var raw []geminiModelJSON
	pageToken := ""
	for page := 0; page < providerModelsMaxPages; page++ {
		q := url.Values{"pageSize": {"1000"}}
		if pageToken != "" {
			q.Set("pageToken", pageToken)
		}
		var parsed struct {
			Models        []geminiModelJSON `json:"models"`
			NextPageToken string            `json:"nextPageToken"`
		}
		if err := getProviderModelsPage(ctx, "gemini", base+"/v1beta/models?"+q.Encode(), headers, &parsed); err != nil {
			return nil, err
		}
		raw = append(raw, parsed.Models...)
		if parsed.NextPageToken == "" || parsed.NextPageToken == pageToken {
			break
		}
		pageToken = parsed.NextPageToken
	}
	return parseGeminiModels(raw), nil
}

// geminiNonChat: models that answer with images, audio, video or vectors,
// or that need a special API (Live, computer use).
var geminiNonChat = regexp.MustCompile(`(?i)(embedding|^aqa$|imagen|veo|lyria|tts|-image|image-generation|native-audio|-live|robotics|computer-use|-audio)`)

// parseGeminiModels keeps models that support generateContent and answer in
// text. Gemma is left out: the Gemini API rejects system instructions for it,
// and every CQA task sends one. Newest versions first.
func parseGeminiModels(raw []geminiModelJSON) []ProviderModel {
	out := []ProviderModel{}
	seen := map[string]bool{}
	for _, m := range raw {
		id := strings.TrimPrefix(strings.TrimSpace(m.Name), "models/")
		if id == "" || seen[id] || !containsString(m.SupportedGenerationMethods, "generateContent") {
			continue
		}
		if geminiNonChat.MatchString(id) || strings.HasPrefix(strings.ToLower(id), "gemma") {
			continue
		}
		seen[id] = true
		out = append(out, ProviderModel{ID: id, Name: ModelDisplayName(id), Vision: true, ContextLength: m.InputTokenLimit})
	}
	sortModelsNewestFirst(out)
	return out
}

// ---- OpenAI: GET /models (Bearer) ----

type openAIModelJSON struct {
	ID      string `json:"id"`
	Created int64  `json:"created"`
}

func fetchOpenAIModels(ctx context.Context, apiKey, baseURL string) ([]ProviderModel, error) {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	base = strings.TrimSuffix(base, "/chat/completions")
	base = strings.TrimSuffix(base, "/responses")
	official := base == "" || strings.HasPrefix(base, "https://api.openai.com")
	if base == "" {
		base = "https://api.openai.com/v1"
	}
	var parsed struct {
		Data []openAIModelJSON `json:"data"`
	}
	if err := getProviderModelsPage(ctx, "openai", base+"/models", map[string]string{"Authorization": "Bearer " + apiKey}, &parsed); err != nil {
		return nil, err
	}
	return parseOpenAIModels(parsed.Data, official), nil
}

// openAIChatFamily: on OpenAI's own API only these families chat. A custom
// gateway may serve any vendor, so there only the non-chat filter applies.
var openAIChatFamily = regexp.MustCompile(`(?i)^(gpt-|chatgpt-|o\d|ft:|codex-)`)

// openAINoVision: chat models that cannot read images.
var openAINoVision = regexp.MustCompile(`(?i)^(gpt-3\.5|gpt-4$|gpt-4-0\d{3}|gpt-4-32k|o1-mini|o3-mini|ft:gpt-3\.5|ft:gpt-4-0)`)

// parseOpenAIModels keeps chat models, newest first.
func parseOpenAIModels(raw []openAIModelJSON, official bool) []ProviderModel {
	sort.SliceStable(raw, func(i, j int) bool { return raw[i].Created > raw[j].Created })
	out := []ProviderModel{}
	seen := map[string]bool{}
	for _, m := range raw {
		id := strings.TrimSpace(m.ID)
		if id == "" || seen[id] || !isChatModelID(id) || (official && !openAIChatFamily.MatchString(id)) {
			continue
		}
		seen[id] = true
		out = append(out, ProviderModel{ID: id, Name: ModelDisplayName(id), Vision: !openAINoVision.MatchString(id)})
	}
	return out
}

// nonChatModel matches models that do not answer chats: embeddings, speech,
// images, video, moderation, realtime/audio, legacy completions, and models
// that need special tools (search, computer use, deep research).
var nonChatModel = regexp.MustCompile(`(?i)(embed|tts|whisper|transcribe|dall-e|gpt-image|chatgpt-image|imagen|veo|sora|moderation|realtime|audio|davinci|babbage|curie|ada-\d|-instruct|search|computer-use|deep-research|rerank)`)

func isChatModelID(id string) bool {
	return !nonChatModel.MatchString(id)
}

func containsString(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

// sortModelsNewestFirst orders by version, highest first: aliases without a
// version ("gemini-flash-latest") on top, then 3.1 before 3 before 2.5.
func sortModelsNewestFirst(models []ProviderModel) {
	sort.SliceStable(models, func(i, j int) bool {
		vi, vj := modelVersion(models[i].ID), modelVersion(models[j].ID)
		if vi != vj {
			return vi > vj
		}
		return models[i].ID < models[j].ID
	})
}

var modelVersionRe = regexp.MustCompile(`-(\d+)(?:\.(\d+))?(?:-|$)`)

// modelVersion turns "gemini-2.5-pro" into 2005; no version is the highest.
func modelVersion(id string) int {
	m := modelVersionRe.FindStringSubmatch(id)
	if m == nil {
		return 1 << 30
	}
	major, minor := 0, 0
	fmt.Sscan(m[1], &major)
	if m[2] != "" {
		fmt.Sscan(m[2], &minor)
	}
	return major*1000 + minor
}

// ---- display names ----

var (
	dateEightDigits = regexp.MustCompile(`^(20\d{2})(\d{2})(\d{2})$`)
	yearToken       = regexp.MustCompile(`^(19|20)\d{2}$`)
	twoDigits       = regexp.MustCompile(`^\d{2}$`)
	smallNumber     = regexp.MustCompile(`^(0|[1-9]\d?)$`)
	decimalVersion  = regexp.MustCompile(`^\d+(\.\d+)+$`)
	sizeToken       = regexp.MustCompile(`^(?i)(\d+(?:\.\d+)?)([bkmt])$`)
	oSeries         = regexp.MustCompile(`^(?i)o\d+$`)
)

var modelWords = map[string]string{
	"gpt": "GPT", "chatgpt": "ChatGPT", "claude": "Claude", "gemini": "Gemini", "gemma": "Gemma",
	"oss": "OSS", "tts": "TTS", "it": "IT", "ai": "AI", "exp": "Exp",
	"api": "API", "lm": "LM", "learnlm": "LearnLM", "llama": "Llama", "qwen": "Qwen", "deepseek": "DeepSeek",
}

// ModelDisplayName turns a model ID into a readable name:
// "gemini-3.1-flash-lite" → "Gemini 3.1 Flash Lite", "gpt-5.4-mini" →
// "GPT-5.4 Mini", "claude-sonnet-4-6" → "Claude Sonnet 4.6",
// "claude-haiku-4-5-20251001" → "Claude Haiku 4.5 (2025-10-01)".
// Fine-tuned IDs ("ft:...") are returned unchanged.
func ModelDisplayName(id string) string {
	id = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(id), "models/"))
	if id == "" || strings.HasPrefix(id, "ft:") {
		return id
	}
	prefix := ""
	if i := strings.LastIndex(id, "/"); i >= 0 {
		prefix, id = id[:i+1], id[i+1:]
	}
	tag := ""
	if i := strings.Index(id, ":"); i >= 0 {
		id, tag = id[:i], id[i+1:]
	}
	tokens := strings.FieldsFunc(id, func(r rune) bool { return r == '-' || r == '_' })
	var parts []string
	for i := 0; i < len(tokens); i++ {
		tok := tokens[i]
		// 2025-10-01 or 20251001: a snapshot date.
		if yearToken.MatchString(tok) && i+2 < len(tokens) && twoDigits.MatchString(tokens[i+1]) && twoDigits.MatchString(tokens[i+2]) {
			parts = append(parts, fmt.Sprintf("(%s-%s-%s)", tok, tokens[i+1], tokens[i+2]))
			i += 2
			continue
		}
		if m := dateEightDigits.FindStringSubmatch(tok); m != nil {
			parts = append(parts, fmt.Sprintf("(%s-%s-%s)", m[1], m[2], m[3]))
			continue
		}
		// 05-20 after "preview"/"exp": a month-day snapshot.
		if twoDigits.MatchString(tok) && i+1 < len(tokens) && twoDigits.MatchString(tokens[i+1]) && isMonthDay(tok, tokens[i+1]) {
			parts = append(parts, tok+"-"+tokens[i+1])
			i++
			continue
		}
		// 4-6 → 4.6 (Claude writes versions with dashes).
		if smallNumber.MatchString(tok) {
			version := tok
			for i+1 < len(tokens) && smallNumber.MatchString(tokens[i+1]) {
				version += "." + tokens[i+1]
				i++
			}
			parts = append(parts, version)
			continue
		}
		parts = append(parts, modelWord(tok))
	}
	// "GPT" and "ChatGPT" take their version with a dash: GPT-5.4, GPT-4o.
	var joined []string
	for i := 0; i < len(parts); i++ {
		p := parts[i]
		if (p == "GPT" || p == "ChatGPT") && i+1 < len(parts) && !strings.HasPrefix(parts[i+1], "(") {
			p += "-" + parts[i+1]
			i++
		}
		joined = append(joined, p)
	}
	name := strings.Join(joined, " ")
	if tag != "" {
		name += " (" + tag + ")"
	}
	if prefix != "" {
		return prefix + name
	}
	return name
}

func isMonthDay(month, day string) bool {
	var m, d int
	fmt.Sscan(month, &m)
	fmt.Sscan(day, &d)
	return m >= 1 && m <= 12 && d >= 1 && d <= 31
}

func modelWord(tok string) string {
	lower := strings.ToLower(tok)
	if w, ok := modelWords[lower]; ok {
		return w
	}
	if oSeries.MatchString(tok) {
		return lower
	}
	if m := sizeToken.FindStringSubmatch(tok); m != nil {
		return m[1] + strings.ToUpper(m[2])
	}
	if decimalVersion.MatchString(tok) {
		return tok
	}
	if tok == "" {
		return tok
	}
	if tok[0] >= '0' && tok[0] <= '9' {
		return lower
	}
	return strings.ToUpper(tok[:1]) + tok[1:]
}
