package handlers

import "github.com/vietbui/chat-quality-agent/engine"

// What a bot reads about a tool is a text of the AI Engine page (engine/
// tool_texts.go). A tool is built with the default text and keeps its words;
// each list a bot is given goes through wordTools, so a company's edit reaches
// every channel in one place.

// toolWords words a tool with one tool text.
var toolWords = engine.ToolTextWords

// worded is tool with the default of its words as description.
func worded(words engine.ToolWords, tool erpMCPTool) erpMCPTool {
	tool.words, tool.Description = words, words(nil)
	return tool
}

// and is tool with more after its words: a note of the turn, or a text kept
// under another key.
func (tool erpMCPTool) and(more string) erpMCPTool {
	words := tool.words
	return worded(func(t engine.ToolTexts) string { return words(t) + more }, tool)
}

// wordTools is tools as a company with texts words them. The tools given are
// shared by every company, so they are left as they are.
func wordTools(texts engine.ToolTexts, tools []erpMCPTool) []erpMCPTool {
	out := make([]erpMCPTool, len(tools))
	for i, tool := range tools {
		if tool.words != nil && len(texts) > 0 {
			tool.Description = tool.words(texts)
		}
		out[i] = tool
	}
	return out
}

// withNotFound words a product tool: its own text, then what to do when the
// lookup finds nothing.
func withNotFound(key string, fill map[string]string) engine.ToolWords {
	return func(t engine.ToolTexts) string {
		return t.Text(key, fill) + " " + t.Text(engine.PromptToolProductNotFound, nil)
	}
}

// incomingStockArguments documents the arguments of lookup_incoming_stock.
const incomingStockArguments = "Chọn đúng một trong sku, line_name (tên dòng chính xác) hoặc category (loại hàng, chỉ cho recently_received/all). Riêng recently_received có thể bỏ bộ lọc khi hỏi chung hàng mới về. Có thể lọc brand, color, size theo dòng hoặc loại. days là số ngày tra phiếu nhập, 1–31, mặc định 14. "

func incomingStockWords(t engine.ToolTexts) string {
	return incomingStockArguments + engine.IncomingStockGuide(t)
}
