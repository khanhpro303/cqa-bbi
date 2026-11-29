package handlers

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/engine"
)

// fuzzyMatchAttributesWithLLM resolves user-supplied attribute filters
// (typed in Vietnamese / mixed language) against the canonical stored
// values for a parent SKU. Used when the SQL filter returns zero rows
// because, for example, the cache stores "Gloss Black" but the customer
// asked for "đen bóng".
//
// One LLM call resolves color/size/brand together to keep latency and
// cost low. The LLM is constrained to return values from the supplied
// candidate lists (or NONE), and the result is validated against those
// lists before being returned.
func fuzzyMatchAttributesWithLLM(
	ctx context.Context,
	tenantID, color, size, brand string,
	availableColors, availableSizes, availableBrands []string,
) (matchedColor, matchedSize, matchedBrand string, err error) {
	// Skip when the caller gave nothing to resolve.
	if strings.TrimSpace(color) == "" && strings.TrimSpace(size) == "" && strings.TrimSpace(brand) == "" {
		return "", "", "", nil
	}

	resolved, clientErr := engine.ResolveTaskClient(tenantID, engine.PromptAttributeMatch)
	if clientErr != nil {
		return "", "", "", fmt.Errorf("AI client not available: %w", clientErr)
	}

	// Build a compact bilingual-matching prompt. The LLM gets every
	// candidate set and must respond with line-tagged values it picked
	// from those sets (or NONE), nothing else.
	systemPrompt := engine.BuildTaskPrompt(tenantID, engine.PromptAttributeMatch, map[string]string{
		"color":  strconv.Quote(color),
		"size":   strconv.Quote(size),
		"brand":  strconv.Quote(brand),
		"colors": joinForPrompt(availableColors),
		"sizes":  joinForPrompt(availableSizes),
		"brands": joinForPrompt(availableBrands),
	})

	llmCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	resp, llmErr := resolved.Client.AnalyzeChat(llmCtx, systemPrompt, "Map thuộc tính theo hướng dẫn.")
	engine.RecordAITask(ctx, tenantID, engine.PromptAttributeMatch, resolved, resp, llmErr)
	if llmErr != nil {
		return "", "", "", llmErr
	}

	matchedColor = pickValidatedAttribute(parseAttributeLine(resp.Content, "COLOR"), availableColors)
	matchedSize = pickValidatedAttribute(parseAttributeLine(resp.Content, "SIZE"), availableSizes)
	matchedBrand = pickValidatedAttribute(parseAttributeLine(resp.Content, "BRAND"), availableBrands)
	return matchedColor, matchedSize, matchedBrand, nil
}

// joinForPrompt renders a candidate list inline for the LLM prompt, with
// a visible placeholder when the list is empty so the model never sees a
// blank section it might hallucinate around.
func joinForPrompt(values []string) string {
	if len(values) == 0 {
		return "(không có giá trị nào)"
	}
	return strings.Join(values, " | ")
}

// parseAttributeLine extracts the value following "TAG:" from a multi-line
// LLM response. Case-insensitive on the tag itself; trims whitespace and
// surrounding quote/backtick wrappers from the value.
func parseAttributeLine(body, tag string) string {
	prefix := tag + ":"
	for _, line := range strings.Split(body, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(strings.ToUpper(trimmed), strings.ToUpper(prefix)) {
			value := strings.TrimSpace(trimmed[len(prefix):])
			value = strings.Trim(value, "`'\"")
			return value
		}
	}
	return ""
}

// pickValidatedAttribute returns candidate iff it appears (case-insensitive)
// in the allowed list. NONE / empty / hallucinated values become "".
func pickValidatedAttribute(candidate string, allowed []string) string {
	c := strings.TrimSpace(candidate)
	if c == "" || strings.EqualFold(c, "NONE") {
		return ""
	}
	for _, a := range allowed {
		if strings.EqualFold(a, c) {
			return a
		}
	}
	return ""
}
