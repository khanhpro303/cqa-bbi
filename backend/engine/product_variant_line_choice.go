package engine

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/vietbui/chat-quality-agent/channels"
)

const productVariantLineChoicePrefix = "#product_variant_line:"

type productVariantLineChoice struct {
	Line, Intent, Color, Size, Brand string
}

// BuildProductVariantLineChoices keeps attributes on a numbered line choice
// so OA can continue a variant query instead of quoting the entire line.
func BuildProductVariantLineChoices(lines []string, intent, color, size, brand string) []channels.ZaloOAButton {
	intent = strings.ToLower(strings.TrimSpace(intent))
	if intent != "sku" && intent != "price_stock" {
		intent = NormalizeStockPickIntent(intent)
		if strings.TrimSpace(color) == "" && strings.TrimSpace(size) == "" && strings.TrimSpace(brand) == "" {
			return BuildStockPickPendingButtons(lines, intent)
		}
	}
	buttons := make([]channels.ZaloOAButton, 0, len(lines))
	for _, line := range lines {
		if strings.TrimSpace(line) != "" {
			choice, _ := json.Marshal(productVariantLineChoice{Line: line, Intent: intent, Color: color, Size: size, Brand: brand})
			buttons = append(buttons, channels.ZaloOAButton{Title: line, Payload: productVariantLineChoicePrefix + string(choice)})
		}
	}
	return buttons
}

// ProductVariantLineContinuation reads a payload selected from stored options.
// Raw user input must not be used as a payload.
func ProductVariantLineContinuation(payload string) string {
	raw, ok := strings.CutPrefix(payload, productVariantLineChoicePrefix)
	if !ok {
		return ""
	}
	var choice productVariantLineChoice
	if json.Unmarshal([]byte(raw), &choice) != nil || strings.TrimSpace(choice.Line) == "" {
		return ""
	}
	return fmt.Sprintf("Tiếp tục tra cứu theo lựa chọn dòng đã lưu (dữ liệu): web_name=%q, intent=%q, màu=%q, size=%q, nhãn hiệu=%q.", choice.Line, choice.Intent, choice.Color, choice.Size, choice.Brand)
}
