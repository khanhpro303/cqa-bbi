package handlers

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/engine"
)

// orderPriceKeys are result fields that carry money: unit prices, line
// amounts, order totals, discounts and amounts to collect.
var orderPriceKeys = map[string]bool{
	"price": true, "prices": true, "amount": true, "total": true, "total_value": true,
	"total_amount": true, "total_text": true, "value": true, "discount": true,
	"price_range": true, "price_min": true, "price_max": true, "unit_price": true, "line_total": true,
}

// orderPriceTokens mark a money field by one word of its snake_case name:
// DON_GIA, THANH_TIEN, SO_TIEN_PHAI_THU, CHIET_KHAU, GIAM_GIA_HOA_DON...
// "gia" must be a whole word so that delivery fields (GIAO) stay.
var orderPriceTokens = map[string]bool{"gia": true, "tien": true, "chiet": true, "price": true, "amount": true, "discount": true}

func isOrderPriceKey(key string) bool {
	key = strings.ToLower(strings.TrimSpace(key))
	if orderPriceKeys[key] {
		return true
	}
	for _, token := range strings.Split(key, "_") {
		if orderPriceTokens[token] {
			return true
		}
	}
	return false
}

// stripOrderPrices removes every money field from a decoded JSON value.
func stripOrderPrices(value any) any {
	switch v := value.(type) {
	case map[string]any:
		out := make(map[string]any, len(v))
		for key, item := range v {
			if !isOrderPriceKey(key) {
				out[key] = stripOrderPrices(item)
			}
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, item := range v {
			out[i] = stripOrderPrices(item)
		}
		return out
	}
	return value
}

// redactOrderPriceText strips money fields from a tool's JSON text and marks
// the result, so the agent knows prices are left out on purpose. Text that is
// not a JSON object is returned unchanged.
func redactOrderPriceText(text string) string {
	var decoded any
	if json.Unmarshal([]byte(text), &decoded) != nil {
		return text
	}
	object, ok := stripOrderPrices(decoded).(map[string]any)
	if !ok {
		return text
	}
	object["prices_hidden"] = true
	encoded, err := json.Marshal(object)
	if err != nil {
		return text
	}
	return string(encoded)
}

// redactOrderToolPrices keeps prices out of an order tool's result in a group
// whose CRM group has an owner: the agent cannot repeat what it never sees.
func redactOrderToolPrices(ctx context.Context, p *engine.GroupPermissionContext, result gin.H) gin.H {
	if p == nil || !orderPricesHidden(ctx, p) {
		return result
	}
	content, ok := result["content"].([]gin.H)
	if !ok {
		return result
	}
	redacted := make([]gin.H, len(content))
	for i, part := range content {
		copied := gin.H{}
		for key, value := range part {
			copied[key] = value
		}
		if text, ok := part["text"].(string); ok && part["type"] == "text" {
			copied["text"] = redactOrderPriceText(text)
		}
		redacted[i] = copied
	}
	out := gin.H{}
	for key, value := range result {
		out[key] = value
	}
	out["content"] = redacted
	return out
}
