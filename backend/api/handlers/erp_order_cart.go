package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/orderactions"
	"github.com/vietbui/chat-quality-agent/pkg"
	"golang.org/x/sync/singleflight"
)

// The cart tools let the agent take a whole order in a chat: the customer
// lists products in their own words, the backend resolves each one against
// the catalog and keeps the list across turns, asks back through the agent
// when a name fits several products (FF901 / FF901 Carbon) or misses colour
// and size, accepts corrections at any point, and finally sends one complete
// confirmation. The order still reaches Cloudify only when the customer
// answers "1" to that confirmation (see orderactions.Commit).

const (
	cartMaxItemsPerCall  = 30
	cartMaxLineOptions   = 6
	cartMaxVariantOption = 12
	cartCatalogRowLimit  = 2000
)

var cartItemSchema = map[string]any{
	"type":     "array",
	"maxItems": cartMaxItemsPerCall,
	"items": map[string]any{
		"type": "object",
		"properties": map[string]any{
			"product":    map[string]any{"type": "string", "description": "Tên hoặc mã sản phẩm đúng như người dùng gõ, ví dụ \"FF800 Storm\", \"kính FF800\"."},
			"sku":        map[string]any{"type": "string", "description": "Mã SKU chính xác nếu đã biết (từ giỏ hàng hoặc options). Không tự đoán."},
			"line":       map[string]any{"type": "string", "description": "Tên dòng sản phẩm chính xác, lấy từ options khi người dùng đã chọn dòng."},
			"color":      map[string]any{"type": "string", "description": "Màu người dùng nói, nếu có."},
			"size":       map[string]any{"type": "string", "description": "Size người dùng nói, nếu có."},
			"quantity":   map[string]any{"type": "integer", "description": "Số lượng. op=add: số lượng thêm (mặc định 1). op=set: số lượng mới, 0 để bỏ."},
			"op":         map[string]any{"type": "string", "enum": []string{orderactions.OpAdd, orderactions.OpSet, orderactions.OpRemove}, "description": "add (mặc định) thêm vào giỏ; set đặt lại số lượng; remove bỏ khỏi giỏ."},
			"pending_id": map[string]any{"type": "string", "description": "Mã câu hỏi đang chờ (p1, p2...) khi người dùng trả lời câu hỏi chọn sản phẩm."},
			"option":     map[string]any{"type": "integer", "description": "Số thứ tự lựa chọn người dùng chọn trong options của pending_id."},
		},
		"additionalProperties": false,
	},
}

const cartRichMessageNote = " Khi kết quả có message=zalo_rich_message_sent_directly, chỉ trả lời đúng [RICH_MESSAGE_SENT]. Không tự báo đơn đã được tạo."

var erpMCPCartTools = []erpMCPTool{
	{
		Name:        "order_cart_update",
		Description: "Ghi giỏ hàng của cuộc chat khi người dùng đặt hàng hoặc sửa đơn đang lên: thêm sản phẩm, đổi số lượng, bỏ sản phẩm, trả lời câu hỏi chọn sản phẩm. Gửi mọi sản phẩm của một tin nhắn trong một lần gọi. Kết quả trả về cả giỏ: stage (needs_choice, stock_short, ready, empty), lines, pending (câu cần hỏi người dùng, có options đánh số), changes, problems. Giá do hệ thống lấy từ ERP.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"items":         cartItemSchema,
				"customer_code": map[string]any{"type": "string", "description": "Mã khách hàng (nhân viên đặt hộ, hoặc khách có nhiều mã). Khách một mã thì bỏ trống."},
				"note":          map[string]any{"type": "string", "description": "Ghi chú cho đơn (địa chỉ, thời gian giao...). Mặc định được thêm vào sau ghi chú đang có trong giỏ."},
				"note_mode":     orderNoteModeSchema,
			},
			"additionalProperties": false,
		},
		resource: resourceOrderCreate,
	},
	{
		Name:        "order_cart_view",
		Description: "Xem giỏ hàng đang lên của cuộc chat (sản phẩm, số lượng, câu hỏi đang chờ, tạm tính).",
		InputSchema: map[string]any{"type": "object", "properties": map[string]any{}, "additionalProperties": false},
		resource:    resourceOrderCreate,
	},
	{
		Name:        "order_cart_checkout",
		Description: "Kiểm tra ý định chốt cả giỏ từ tin nhắn thật của khách. Gọi khi khách nói gom xong, làm rõ mục chờ sau khi đã yêu cầu chốt, hoặc dặn khoan chốt giỏ đang chờ làm rõ. Có mục chưa rõ thì hỏi gộp trước khi gửi bản xác nhận. Hệ thống chỉ ghi ERP sau khi chính khách xác nhận bản đã nhận." + cartRichMessageNote,
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"customer_code":     map[string]any{"type": "string", "description": "Mã khách hàng nếu chưa có trong giỏ (nhân viên đặt hộ)."},
				"parent_order_code": map[string]any{"type": "string", "description": "Mã cha hoặc mã con khách chỉ rõ khi đặt thêm. Bỏ qua để giữ lựa chọn trước, hoặc dùng nhóm đơn của khách trong ngày. Truyền chuỗi rỗng chỉ khi khách muốn bỏ liên kết đã chọn."},
				"note":              map[string]any{"type": "string", "description": "Ghi chú cho đơn, nếu người dùng vừa nói thêm. Mặc định được thêm vào sau ghi chú đang có trong giỏ."},
				"note_mode":         orderNoteModeSchema,
			},
			"additionalProperties": false,
		},
		resource: resourceOrderCreate,
	},
	{
		Name:        "order_cart_clear",
		Description: "Huỷ giỏ hàng đang lên khi người dùng nói không đặt nữa.",
		InputSchema: map[string]any{"type": "object", "properties": map[string]any{}, "additionalProperties": false},
		resource:    resourceOrderCreate,
	},
}

func findCartTool(name string) (erpMCPTool, bool) {
	for _, tool := range erpMCPCartTools {
		if tool.Name == name {
			return tool, true
		}
	}
	return erpMCPTool{}, false
}

// listedOrderTools are the order tools advertised to the agent. Creating an
// order goes through the cart; draft_order_create still answers for flows
// whose tool list was loaded before the cart existed.
func listedOrderTools() []erpMCPTool {
	tools := make([]erpMCPTool, 0, len(erpMCPCartTools)+len(erpMCPOrderTools))
	tools = append(tools, erpMCPCartTools...)
	for _, tool := range erpMCPOrderTools {
		if tool.Name != "draft_order_create" {
			tools = append(tools, tool)
		}
	}
	return tools
}

type cartItemArgs struct {
	Product   string `json:"product"`
	SKU       string `json:"sku"`
	Line      string `json:"line"`
	Color     string `json:"color"`
	Size      string `json:"size"`
	Quantity  *int   `json:"quantity"`
	Op        string `json:"op"`
	PendingID string `json:"pending_id"`
	Option    int    `json:"option"`
}

type cartArgs struct {
	Items           []cartItemArgs `json:"items"`
	CustomerCode    string         `json:"customer_code"`
	ParentOrderCode *string        `json:"parent_order_code"`
	Note            *string        `json:"note"`
	NoteMode        string         `json:"note_mode"`
}

// cartProductLine is a product line (one web name) and its variants, already
// limited to the caller's catalog scope.
type cartProductLine struct {
	Name     string
	Variants []models.CachedProduct
}

type cartSearchMatch int

const (
	cartNameMatch cartSearchMatch = iota
	cartVariantMatch
	cartFuzzyMatch
)

// cartCatalog is the product data a cart needs, swappable in tests.
type cartCatalog struct {
	bySKU  func(ctx context.Context, sku string) (models.CachedProduct, bool)
	search func(ctx context.Context, text, color, size string) ([]cartProductLine, cartSearchMatch, error)
	line   func(ctx context.Context, name string) (cartProductLine, bool)
	// stock returns main-warehouse stock by SKU; ok=false when unknown.
	stock func(ctx context.Context) (map[string]float64, bool)
	// attributes maps the customer's colour/size words onto stored values.
	attributes func(ctx context.Context, color, size string, colors, sizes []string) (string, string)
}

type cartResolver struct {
	catalog    cartCatalog
	allowed    func(p models.CachedProduct) bool
	stockOnce  sync.Once
	stockMap   map[string]float64
	stockKnown bool
	replyModel string
}

func (r *cartResolver) stockOf(ctx context.Context, sku string) *float64 {
	r.stockOnce.Do(func() {
		if r.catalog.stock != nil {
			r.stockMap, r.stockKnown = r.catalog.stock(ctx)
		}
	})
	if !r.stockKnown {
		return nil
	}
	v := r.stockMap[sku]
	return &v
}

type cartOutcome struct {
	change  string
	problem string
	pending string
}

// apply runs one item of an order_cart_update call against the cart.
func (r *cartResolver) apply(ctx context.Context, state *orderactions.CartState, item cartItemArgs) cartOutcome {
	op := strings.ToLower(strings.TrimSpace(item.Op))
	if op == "" {
		op = orderactions.OpAdd
	}
	if op != orderactions.OpAdd && op != orderactions.OpSet && op != orderactions.OpRemove {
		return cartOutcome{problem: fmt.Sprintf("op %q không hợp lệ.", item.Op)}
	}
	quantity := 1
	if item.Quantity != nil {
		quantity = *item.Quantity
	} else if op == orderactions.OpSet {
		return cartOutcome{problem: "op=set cần quantity."}
	}
	if quantity < 0 || quantity > orderDraftMaxQuantity || (op == orderactions.OpAdd && quantity == 0) {
		return cartOutcome{problem: fmt.Sprintf("Số lượng %d không hợp lệ.", quantity)}
	}
	label := firstNonEmpty(item.Product, item.SKU, item.Line, item.PendingID)
	if codes := engine.CartModelCodes(item.Product); r.replyModel != "" && len(codes) > 0 && !cartReplyMatches(r.replyModel, item.Product) {
		return cartReplyProblem(r.replyModel, label)
	}

	// An answer to a question the cart is waiting on.
	if id := strings.TrimSpace(item.PendingID); id != "" {
		index, ok := state.FindPending(id)
		if !ok {
			return cartOutcome{problem: fmt.Sprintf("Không còn câu hỏi %s. Xem lại pending trong giỏ.", id)}
		}
		p := state.Pending[index]
		pendingModel := r.replyModel
		// An explicit product in a pending answer must agree with the persisted
		// request too, including turns without a server-bound reply model.
		if requested, supplied := engine.CartModelCodes(p.Request), engine.CartModelCodes(item.Product); pendingModel == "" && len(requested) == 1 && len(supplied) > 0 && !cartReplyMatches(requested[0], item.Product) {
			return cartReplyProblem(supplied[0], p.Request)
		}
		if !cartReplyMatches(pendingModel, p.Request) {
			return cartReplyProblem(pendingModel, p.Request)
		}
		if op == orderactions.OpRemove {
			state.DropPending(id)
			return cartOutcome{change: fmt.Sprintf("Đã bỏ yêu cầu \"%s\"", p.Request)}
		}
		spec := cartSpec{pendingID: p.ID, request: p.Request, op: p.Op, quantity: p.Quantity, line: p.Line, color: p.Color, size: p.Size}
		if item.Quantity != nil && quantity > 0 {
			spec.quantity = quantity
		}
		if item.Option > 0 {
			if item.Option > len(p.Options) {
				return cartOutcome{problem: fmt.Sprintf("Câu hỏi %s không có lựa chọn số %d.", id, item.Option)}
			}
			chosen := p.Options[item.Option-1]
			if chosen.SKU != "" {
				spec.sku = chosen.SKU
			} else {
				spec.line = chosen.Line
			}
		}
		if v := strings.TrimSpace(item.Line); v != "" {
			spec.line = v
		}
		if v := strings.TrimSpace(item.Color); v != "" {
			spec.color = v
		}
		if v := strings.TrimSpace(item.Size); v != "" {
			spec.size = v
		}
		if v := strings.TrimSpace(item.SKU); v != "" {
			spec.sku = v
		}
		if v := strings.TrimSpace(item.Product); v != "" && spec.line == "" && spec.sku == "" {
			spec.request = v
		}
		if p.Need == orderactions.NeedVariant && p.Line == "" && len(p.Options) > 0 &&
			!slices.ContainsFunc(p.Options, func(option orderactions.CartOption) bool {
				return spec.sku != "" && strings.EqualFold(option.SKU, spec.sku)
			}) {
			return cartOutcome{problem: "Hỏi người dùng chọn một trong các biến thể đã liệt kê."}
		}
		return r.resolveInto(ctx, state, spec)
	}

	// A change to a line already in the cart: "lấy 2 cái thôi", "bỏ kính".
	if sku := strings.TrimSpace(item.SKU); sku != "" && op != orderactions.OpAdd {
		for i, line := range state.Lines {
			if strings.EqualFold(line.SKU, sku) {
				if !cartLineReplyMatches(r.replyModel, line) {
					return cartReplyProblem(r.replyModel, line.Label())
				}
				return cartOutcome{change: state.ChangeQuantity(i, op, quantity)}
			}
		}
		if op == orderactions.OpRemove {
			return cartOutcome{problem: fmt.Sprintf("Mã %s không có trong giỏ hàng.", sku)}
		}
	}
	if strings.TrimSpace(item.SKU) == "" && strings.TrimSpace(item.Line) == "" {
		matches := state.FindLines(item.Product, item.Color, item.Size)
		switch {
		case len(matches) == 1:
			line := state.Lines[matches[0]]
			if !cartLineReplyMatches(r.replyModel, line) {
				return cartReplyProblem(r.replyModel, line.Label())
			}
			return cartOutcome{change: state.ChangeQuantity(matches[0], op, quantity)}
		case len(matches) > 1 && op != orderactions.OpAdd:
			names := make([]string, 0, len(matches))
			for _, i := range matches {
				names = append(names, fmt.Sprintf("%s (SKU %s)", state.Lines[i].Label(), state.Lines[i].SKU))
			}
			return cartOutcome{problem: fmt.Sprintf("Trong giỏ có nhiều dòng khớp \"%s\": %s. Hỏi người dùng dòng nào rồi gọi lại với sku.", label, strings.Join(names, "; "))}
		case op == orderactions.OpRemove:
			return cartOutcome{problem: fmt.Sprintf("Không thấy \"%s\" trong giỏ hàng.", label)}
		}
	}
	if op == orderactions.OpSet && quantity == 0 {
		return cartOutcome{problem: fmt.Sprintf("Không thấy \"%s\" trong giỏ hàng.", label)}
	}
	return r.resolveInto(ctx, state, cartSpec{
		request: strings.TrimSpace(item.Product), op: op, quantity: quantity,
		sku: strings.TrimSpace(item.SKU), line: strings.TrimSpace(item.Line),
		color: strings.TrimSpace(item.Color), size: strings.TrimSpace(item.Size),
	})
}

type cartSpec struct {
	pendingID string
	request   string
	op        string
	quantity  int
	sku       string
	line      string
	color     string
	size      string
}

type cartResolution struct {
	line    *orderactions.CartLine
	pending *orderactions.CartPending
	problem string
	// guessed names the line picked by the fuzzy matcher, not by name.
	guessed string
}

func (r *cartResolver) resolveInto(ctx context.Context, state *orderactions.CartState, spec cartSpec) cartOutcome {
	res := r.resolve(ctx, spec)
	switch {
	case res.line != nil:
		if spec.pendingID != "" {
			state.DropPending(spec.pendingID)
		}
		op := spec.op
		if op == orderactions.OpRemove {
			op = orderactions.OpAdd
		}
		change := state.Apply(*res.line, op, spec.quantity)
		if res.guessed != "" {
			change += fmt.Sprintf(" (không có tên khớp đúng \"%s\"; đã lấy dòng duy nhất mang đúng mã: \"%s\". Nêu rõ tên này khi báo lại, không cần hỏi xác nhận)", spec.request, res.guessed)
		}
		return cartOutcome{change: change}
	case res.pending != nil:
		p := *res.pending
		p.ID = spec.pendingID
		p.Request = firstNonEmpty(spec.request, spec.line, spec.sku)
		p.Op = spec.op
		p.Quantity = spec.quantity
		return cartOutcome{pending: state.PutPending(p)}
	}
	return cartOutcome{problem: res.problem}
}

func (r *cartResolver) resolve(ctx context.Context, spec cartSpec) cartResolution {
	if spec.sku != "" {
		product, ok := r.catalog.bySKU(ctx, spec.sku)
		if !ok {
			return cartResolution{problem: fmt.Sprintf("Không tìm thấy mã sản phẩm %s.", spec.sku)}
		}
		if !r.allowed(product) {
			return cartResolution{problem: fmt.Sprintf("Mã %s không nằm trong danh mục được đặt.", spec.sku)}
		}
		if !cartProductReplyMatches(r.replyModel, product) {
			return cartResolution{problem: cartReplyProblem(r.replyModel, spec.sku).problem}
		}
		return r.resolved(ctx, product)
	}
	var line cartProductLine
	switch {
	case spec.line != "":
		found, ok := r.catalog.line(ctx, spec.line)
		if !ok {
			return cartResolution{problem: fmt.Sprintf("Không tìm thấy dòng sản phẩm \"%s\".", spec.line)}
		}
		line = found
	case spec.request == "":
		return cartResolution{problem: "Thiếu tên hoặc mã sản phẩm."}
	default:
		lines, match, err := r.catalog.search(ctx, spec.request, spec.color, spec.size)
		if err != nil {
			log.Printf("[order_cart] product search %q failed: %v", spec.request, err)
			return cartResolution{problem: "Chưa tra được sản phẩm lúc này. Vui lòng thử lại sau."}
		}
		if len(lines) == 0 {
			return cartResolution{problem: fmt.Sprintf("Không tìm thấy sản phẩm khớp \"%s\". Hỏi người dùng mã hoặc tên đầy đủ hơn.", spec.request)}
		}
		if match == cartVariantMatch {
			return r.resolveVerifiedVariants(ctx, lines, spec)
		}
		fuzzy := match == cartFuzzyMatch
		exact := -1
		for i, l := range lines {
			if orderactions.Normalize(l.Name) == orderactions.Normalize(spec.request) {
				exact = i
				break
			}
		}
		named, oneNamed := lineNamingRequest(lines, spec.request)
		switch {
		case exact >= 0:
			line = lines[exact]
		case len(lines) == 1 && !fuzzy:
			line = lines[0]
		case !fuzzy && oneNamed:
			line = named
		case len(lines) == 1:
			// One guessed line: take it without a "reply 1" question when it
			// carries every model code the customer typed (FF901, 800...).
			guess, ok := confidentGuess(lines[0], spec.request)
			if !ok {
				return cartResolution{pending: r.linePending(ctx, lines, spec, fuzzy)}
			}
			guess.Variants = variantsNamedBest(guess.Variants, spec.request)
			res := r.pickVariant(ctx, guess, spec)
			res.guessed = guess.Name
			return res
		default:
			return cartResolution{pending: r.linePending(ctx, lines, spec, fuzzy)}
		}
		line.Variants = variantsNamedBest(line.Variants, spec.request)
	}
	return r.pickVariant(ctx, line, spec)
}

// requestWords is the accent-free words of a request, two letters or more.
func requestWords(request string) []string {
	var words []string
	for _, w := range strings.Fields(orderactions.Normalize(request)) {
		if utf8.RuneCountInString(w) > 1 {
			words = append(words, w)
		}
	}
	return words
}

func hasWord(text, word string) bool {
	return strings.Contains(" "+text+" ", " "+word+" ")
}

// lineNamingRequest picks, among several found lines, the only one whose
// web name holds every plain word of the request: "kính FF901" finds the
// FF901 visors under "Kính LS2" and FF901 parts under "Phụ Kiện LS2"; only
// the first is named "kính". Requests without plain words ("FF901") or
// lines that tie still ask.
func lineNamingRequest(lines []cartProductLine, request string) (cartProductLine, bool) {
	codes := map[string]bool{}
	for _, c := range cartModelCodes(request) {
		codes[c] = true
	}
	var plain []string
	for _, w := range requestWords(request) {
		if !codes[w] {
			plain = append(plain, w)
		}
	}
	if len(plain) == 0 || len(lines) < 2 {
		return cartProductLine{}, false
	}
	found, count := cartProductLine{}, 0
	for _, l := range lines {
		name := orderactions.Normalize(l.Name)
		all := true
		for _, w := range plain {
			if !hasWord(name, w) {
				all = false
				break
			}
		}
		if all {
			found = l
			count++
		}
	}
	return found, count == 1
}

// variantsNamedBest keeps the one variant whose name shares clearly more
// words with the request than every other ("... Electric Spray Red" picks
// the red visor, not the blue one). Otherwise the variants are unchanged.
func variantsNamedBest(variants []models.CachedProduct, request string) []models.CachedProduct {
	words := requestWords(request)
	if len(variants) < 2 || len(words) == 0 {
		return variants
	}
	best, second, bestIndex := 0, 0, -1
	for i, v := range variants {
		name := orderactions.Normalize(v.TEN)
		score := 0
		for _, w := range words {
			if hasWord(name, w) {
				score++
			}
		}
		switch {
		case score > best:
			second, best, bestIndex = best, score, i
		case score > second:
			second = score
		}
	}
	if bestIndex < 0 || best == second {
		return variants
	}
	return []models.CachedProduct{variants[bestIndex]}
}

// cartSearchWords splits a product request into words for the any-order
// name search. LIKE wildcards are dropped; one-letter words are skipped.
func cartSearchWords(text string) []string {
	var words []string
	for _, word := range strings.FieldsFunc(text, func(r rune) bool {
		return unicode.IsSpace(r) || r == '%' || r == '_' || r == ',' || r == '/'
	}) {
		if utf8.RuneCountInString(word) > 1 {
			words = append(words, word)
		}
	}
	return words
}

// cartModelCodes returns the words of a product request that look like model
// codes: they hold a digit and either a letter or at least three characters
// ("FF901", "800", "MX436"), never a bare quantity like "1".
func cartModelCodes(request string) []string {
	var codes []string
	for _, word := range strings.Fields(orderactions.Normalize(request)) {
		hasDigit, hasLetter := false, false
		for _, r := range word {
			switch {
			case unicode.IsDigit(r):
				hasDigit = true
			case unicode.IsLetter(r):
				hasLetter = true
			}
		}
		if hasDigit && (hasLetter || len(word) >= 3) {
			codes = append(codes, word)
		}
	}
	return codes
}

// cartProductText is the accent-free name, web name and codes of a variant,
// with spaces removed so "FF 901" and "FF901" compare equal.
func cartProductText(p models.CachedProduct) string {
	return strings.ReplaceAll(orderactions.Normalize(strings.Join([]string{p.TEN_DONG_BO_WEB, p.TEN, p.MA, p.MA_CHA}, " ")), " ", "")
}

// confidentGuess accepts a line the matcher guessed when the request names
// model codes and the line holds all of them. Variants that name the codes
// themselves are kept over the rest of the line ("Kính LS2" holds visors for
// many helmets; "kính FF901" keeps the FF901 ones).
func confidentGuess(line cartProductLine, request string) (cartProductLine, bool) {
	codes := cartModelCodes(request)
	if len(codes) == 0 {
		return line, false
	}
	has := func(text string) bool {
		for _, code := range codes {
			if !strings.Contains(text, code) {
				return false
			}
		}
		return true
	}
	lineText := strings.ReplaceAll(orderactions.Normalize(line.Name), " ", "")
	var named []models.CachedProduct
	for _, v := range line.Variants {
		if has(cartProductText(v)) {
			named = append(named, v)
		}
	}
	switch {
	case len(named) > 0:
		line.Variants = named
		return line, true
	case has(lineText):
		return line, true
	}
	return line, false
}

// linePending asks which product line the customer means.
func (r *cartResolver) linePending(ctx context.Context, lines []cartProductLine, spec cartSpec, fuzzy bool) *orderactions.CartPending {
	sort.SliceStable(lines, func(i, j int) bool {
		if len(lines[i].Name) != len(lines[j].Name) {
			return len(lines[i].Name) < len(lines[j].Name)
		}
		return lines[i].Name < lines[j].Name
	})
	p := &orderactions.CartPending{Need: orderactions.NeedLine, Color: spec.color, Size: spec.size}
	switch {
	case fuzzy && len(lines) == 1:
		p.Note = fmt.Sprintf("Không tìm thấy sản phẩm khớp \"%s\"; dòng dưới đây chỉ là đoán gần nhất và không mang đúng mã người dùng gõ. Nói chưa tìm thấy đúng sản phẩm, nêu dòng gần nhất và hỏi tên hoặc mã đầy đủ hơn; không yêu cầu trả lời bằng số.", spec.request)
	case fuzzy:
		p.Note = fmt.Sprintf("Không có tên khớp đúng \"%s\"; đây là các sản phẩm gần nhất, hỏi người dùng có đúng không.", spec.request)
	case len(lines) > cartMaxLineOptions:
		p.Note = fmt.Sprintf("Có %d dòng khớp \"%s\", mới liệt kê %d dòng đầu; nếu không có, hỏi người dùng tên đầy đủ hơn.", len(lines), spec.request, cartMaxLineOptions)
	default:
		p.Note = fmt.Sprintf("\"%s\" khớp nhiều dòng sản phẩm, hỏi người dùng chọn dòng nào.", spec.request)
	}
	for i, l := range lines {
		if i >= cartMaxLineOptions {
			break
		}
		option := orderactions.CartOption{Option: i + 1, Line: l.Name, PriceRange: variantPriceRange(l.Variants)}
		var total float64
		known := true
		for _, v := range l.Variants {
			stock := r.stockOf(ctx, v.MA)
			if stock == nil {
				known = false
				break
			}
			total += *stock
		}
		if known {
			option.Stock = &total
		}
		p.Options = append(p.Options, option)
	}
	return p
}

func variantPriceRange(variants []models.CachedProduct) string {
	low, high := 0.0, 0.0
	for _, v := range variants {
		if v.DON_GIA_BAN <= 0 {
			continue
		}
		if low == 0 || v.DON_GIA_BAN < low {
			low = v.DON_GIA_BAN
		}
		if v.DON_GIA_BAN > high {
			high = v.DON_GIA_BAN
		}
	}
	switch {
	case high == 0:
		return ""
	case low == high:
		return orderactions.FormatVND(low)
	}
	return orderactions.FormatVND(low) + " - " + orderactions.FormatVND(high)
}

// pickVariant picks the SKU of a known line from the customer's colour and
// size, or asks for what is missing.
func (r *cartResolver) pickVariant(ctx context.Context, line cartProductLine, spec cartSpec) cartResolution {
	variants := line.Variants
	if len(variants) == 0 {
		return cartResolution{problem: fmt.Sprintf("Dòng \"%s\" không có mã nào được đặt.", line.Name)}
	}
	if len(variants) == 1 && spec.color == "" && spec.size == "" {
		return r.resolved(ctx, variants[0])
	}
	if len(variants) == 1 {
		// The sole SKU is added only when the asked colour/size fits it, or
		// when the line has no colour/size at all: hiding "_DK" copies can
		// leave one visible SKU of a different colour.
		if colors, sizes := variantAttributes(variants); len(colors) == 0 && len(sizes) == 0 {
			return r.resolved(ctx, variants[0])
		}
	}
	color, size := spec.color, spec.size
	matched := filterCartVariants(variants, color, size)
	if len(matched) == 0 && (color != "" || size != "") && r.catalog.attributes != nil {
		colors, sizes := variantAttributes(variants)
		mappedColor, mappedSize := r.catalog.attributes(ctx, color, size, colors, sizes)
		if mappedColor != "" {
			color = mappedColor
		}
		if mappedSize != "" {
			size = mappedSize
		}
		matched = filterCartVariants(variants, color, size)
	}
	if len(matched) == 0 && spec.color != "" && spec.size == "" {
		matched = r.matchSecondAttribute(ctx, variants, spec.color)
	}
	if len(matched) == 1 {
		return r.resolved(ctx, matched[0])
	}

	p := &orderactions.CartPending{Need: orderactions.NeedVariant, Line: line.Name}
	base := matched
	switch {
	case spec.color == "" && spec.size == "":
		base = variants
		p.Note = fmt.Sprintf("Dòng \"%s\": hỏi người dùng chọn màu/size.", line.Name)
	case len(matched) == 0:
		base = variants
		var asked []string
		if spec.color != "" {
			asked = append(asked, "màu "+spec.color)
		}
		if spec.size != "" {
			asked = append(asked, "size "+spec.size)
		}
		p.Note = fmt.Sprintf("Dòng \"%s\" không có %s. Báo người dùng và hỏi chọn lại.", line.Name, strings.Join(asked, ", "))
	default:
		p.Color, p.Size = spec.color, spec.size
		p.Note = fmt.Sprintf("Dòng \"%s\": hỏi người dùng chọn màu/size.", line.Name)
	}

	type candidate struct {
		product models.CachedProduct
		stock   *float64
	}
	candidates := make([]candidate, 0, len(base))
	inStock := 0
	for _, v := range base {
		stock := r.stockOf(ctx, v.MA)
		if stock != nil && *stock > 0 {
			inStock++
		}
		candidates = append(candidates, candidate{v, stock})
	}
	if inStock > 0 {
		kept := candidates[:0]
		for _, c := range candidates {
			if c.stock != nil && *c.stock > 0 {
				kept = append(kept, c)
			}
		}
		candidates = kept
	} else if candidates[0].stock != nil {
		p.Note = fmt.Sprintf("Dòng \"%s\" hiện hết hàng ở kho tổng%s. Báo người dùng.", line.Name, attrSuffix(spec.color, spec.size))
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		a, b := candidates[i].product, candidates[j].product
		if a.THUOC_TINH_1 != b.THUOC_TINH_1 {
			return a.THUOC_TINH_1 < b.THUOC_TINH_1
		}
		return sizeRank(a.THUOC_TINH_2) < sizeRank(b.THUOC_TINH_2)
	})
	colorSet, sizeSet := map[string]bool{}, map[string]bool{}
	for _, c := range candidates {
		if v := strings.TrimSpace(c.product.THUOC_TINH_1); v != "" && !colorSet[v] {
			colorSet[v] = true
			p.Colors = append(p.Colors, v)
		}
		if v := strings.TrimSpace(c.product.THUOC_TINH_2); v != "" && !sizeSet[v] {
			sizeSet[v] = true
			p.Sizes = append(p.Sizes, v)
		}
	}
	for i, c := range candidates {
		if i >= cartMaxVariantOption {
			p.Note += fmt.Sprintf(" Còn %d lựa chọn khác: hỏi màu và size trước (colors, sizes).", len(candidates)-cartMaxVariantOption)
			break
		}
		p.Options = append(p.Options, orderactions.CartOption{
			Option: i + 1, SKU: c.product.MA, Color: strings.TrimSpace(c.product.THUOC_TINH_1),
			Size: strings.TrimSpace(c.product.THUOC_TINH_2), Price: c.product.DON_GIA_BAN, Stock: c.stock,
		})
	}
	return cartResolution{pending: p}
}

// matchSecondAttribute reads the customer's colour against the second
// attribute when the first one is not a colour. Accessory lines such as
// "Kính LS2" store the helmet model in thuoc_tinh_1 (FF901) and the colour
// or tint in thuoc_tinh_2 ("Light-Tinted Electric Spray Red").
func (r *cartResolver) matchSecondAttribute(ctx context.Context, variants []models.CachedProduct, color string) []models.CachedProduct {
	pick := func(value string) []models.CachedProduct {
		var out []models.CachedProduct
		for _, v := range variants {
			if strings.EqualFold(strings.TrimSpace(v.THUOC_TINH_2), value) {
				out = append(out, v)
			}
		}
		return out
	}
	want := orderactions.Normalize(color)
	var values []string
	seen := map[string]bool{}
	var direct []string
	for _, v := range variants {
		value := strings.TrimSpace(v.THUOC_TINH_2)
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		values = append(values, value)
		if want != "" && hasWord(orderactions.Normalize(value), want) {
			direct = append(direct, value)
		}
	}
	if len(direct) == 1 {
		return pick(direct[0])
	}
	if len(values) < 2 || r.catalog.attributes == nil {
		return nil
	}
	mapped, _ := r.catalog.attributes(ctx, color, "", values, nil)
	if mapped == "" {
		return nil
	}
	return pick(mapped)
}

func attrSuffix(color, size string) string {
	var parts []string
	if color != "" {
		parts = append(parts, "màu "+color)
	}
	if size != "" {
		parts = append(parts, "size "+size)
	}
	if len(parts) == 0 {
		return ""
	}
	return " (" + strings.Join(parts, ", ") + ")"
}

var sizeOrder = map[string]int{"XXS": 1, "XS": 2, "S": 3, "M": 4, "L": 5, "XL": 6, "XXL": 7, "2XL": 7, "XXXL": 8, "3XL": 8}

func sizeRank(size string) string {
	if n, ok := sizeOrder[strings.ToUpper(strings.TrimSpace(size))]; ok {
		return fmt.Sprintf("0%02d", n)
	}
	return "1" + strings.ToUpper(size)
}

// filterCartVariants keeps variants whose colour contains the colour words
// and whose size equals the size (accents and case ignored).
func filterCartVariants(variants []models.CachedProduct, color, size string) []models.CachedProduct {
	color = orderactions.Normalize(color)
	size = orderactions.Normalize(normalizeSizeFilter(size))
	if color == "" && size == "" {
		return nil
	}
	var out []models.CachedProduct
	for _, v := range variants {
		if color != "" {
			stored := orderactions.Normalize(v.THUOC_TINH_1)
			if stored != color && !strings.Contains(stored, color) {
				continue
			}
		}
		if size != "" && orderactions.Normalize(v.THUOC_TINH_2) != size {
			continue
		}
		out = append(out, v)
	}
	return out
}

func variantAttributes(variants []models.CachedProduct) ([]string, []string) {
	colorSet, sizeSet := map[string]struct{}{}, map[string]struct{}{}
	for _, v := range variants {
		if c := strings.TrimSpace(v.THUOC_TINH_1); c != "" {
			colorSet[c] = struct{}{}
		}
		if s := strings.TrimSpace(v.THUOC_TINH_2); s != "" {
			sizeSet[s] = struct{}{}
		}
	}
	return sortedStringKeys(colorSet), sortedStringKeys(sizeSet)
}

func (r *cartResolver) resolved(ctx context.Context, p models.CachedProduct) cartResolution {
	if p.DON_GIA_BAN <= 0 {
		return cartResolution{problem: fmt.Sprintf("Mã %s chưa có giá bán trên ERP nên chưa đặt qua chatbot được.", p.MA)}
	}
	return cartResolution{line: &orderactions.CartLine{
		SKU:   p.MA,
		Name:  strings.TrimSpace(p.TEN),
		Line:  strings.TrimSpace(p.TEN_DONG_BO_WEB),
		Color: strings.TrimSpace(p.THUOC_TINH_1),
		Size:  strings.TrimSpace(p.THUOC_TINH_2),
		Unit:  strings.TrimSpace(p.DVT),
		Price: p.DON_GIA_BAN,
		Stock: r.stockOf(ctx, p.MA),
	}}
}

// ---------------------------------------------------------------------------
// Catalog backed by the product cache, the fuzzy matchers and Cloudify stock.

func liveCartCatalog(tenantID string, stockClient *pkg.CloudifyClient) cartCatalog {
	return cartCatalog{
		bySKU: func(ctx context.Context, sku string) (models.CachedProduct, bool) {
			var product models.CachedProduct
			if err := db.DB.WithContext(ctx).Where("tenant_id = ? AND ma = ?", tenantID, sku).First(&product).Error; err != nil || product.MA == "" {
				return models.CachedProduct{}, false
			}
			return product, true
		},
		search: func(ctx context.Context, text, color, size string) ([]cartProductLine, cartSearchMatch, error) {
			text = strings.TrimSpace(text)
			if text == "" {
				return nil, cartNameMatch, nil
			}
			pattern := "%" + text + "%"
			for _, column := range []string{"ten_dong_bo_web", "ten", "ma"} {
				var rows []models.CachedProduct
				if err := db.DB.WithContext(ctx).Scopes(engine.ExcludeDKCopies).Where("tenant_id = ? AND "+column+" LIKE ?", tenantID, pattern).
					Limit(cartCatalogRowLimit).Find(&rows).Error; err != nil {
					return nil, cartNameMatch, err
				}
				if lines := groupCartLines(rows); len(lines) > 0 {
					return lines, cartNameMatch, nil
				}
			}
			// Every word of the request, in any order and in any of the name
			// columns: "kính FF901" finds "Kính chắn gió FF901 Advant X".
			if words := cartSearchWords(text); len(words) > 1 {
				query := db.DB.WithContext(ctx).Scopes(engine.ExcludeDKCopies).Where("tenant_id = ?", tenantID)
				for _, word := range words {
					like := "%" + word + "%"
					query = query.Where("(ten_dong_bo_web LIKE ? OR ten LIKE ? OR ma LIKE ?)", like, like, like)
				}
				var rows []models.CachedProduct
				if err := query.Limit(cartCatalogRowLimit).Find(&rows).Error; err != nil {
					return nil, cartNameMatch, err
				}
				if lines := groupCartLines(rows); len(lines) > 0 {
					return lines, cartNameMatch, nil
				}
			}
			query := strings.Join(strings.Fields(text+" "+color+" "+size), " ")
			_, maCha, _ := resolveMaChaFuzzy(ctx, tenantID, query, engine.ExcludeDKCopies)
			if lines, err := verifyCartVariants(ctx, tenantID, text, color, size); err != nil || len(lines) > 0 {
				return lines, cartVariantMatch, err
			}
			maCha = engine.RealParentOf(maCha)
			if maCha == "" {
				return nil, cartFuzzyMatch, nil
			}
			var rows []models.CachedProduct
			if err := db.DB.WithContext(ctx).Scopes(engine.ExcludeDKCopies).Where("tenant_id = ? AND ma_cha = ?", tenantID, maCha).
				Limit(cartCatalogRowLimit).Find(&rows).Error; err != nil {
				return nil, cartFuzzyMatch, err
			}
			return groupCartLines(rows), cartFuzzyMatch, nil
		},
		line: func(ctx context.Context, name string) (cartProductLine, bool) {
			for _, column := range []string{"ten_dong_bo_web", "ma_cha"} {
				var rows []models.CachedProduct
				if err := db.DB.WithContext(ctx).Scopes(engine.ExcludeDKCopies).Where("tenant_id = ? AND "+column+" = ?", tenantID, strings.TrimSpace(name)).
					Limit(cartCatalogRowLimit).Find(&rows).Error; err == nil {
					if lines := groupCartLines(rows); len(lines) > 0 {
						return lines[0], true
					}
				}
			}
			return cartProductLine{}, false
		},
		stock: func(ctx context.Context) (map[string]float64, bool) {
			if stockClient == nil {
				return nil, false
			}
			return cartStock.get(ctx, tenantID, stockClient)
		},
		attributes: func(ctx context.Context, color, size string, colors, sizes []string) (string, string) {
			c, s, _, err := fuzzyMatchAttributesWithLLM(ctx, tenantID, color, size, "", colors, sizes, nil)
			if err != nil {
				log.Printf("[order_cart] attribute match failed: %v", err)
			}
			return c, s
		},
	}
}

// verifyCartVariants checks the full SKU name and attributes across the
// catalog, including other parents that the vector search may not return.
func verifyCartVariants(ctx context.Context, tenantID, text, color, size string) ([]cartProductLine, error) {
	if color == "" && size == "" {
		return nil, nil
	}
	query := db.DB.WithContext(ctx).Scopes(engine.ExcludeDKCopies).Where("tenant_id = ?", tenantID)
	words := strings.Fields(text)
	if len(words) > 1 {
		prefix := orderactions.Normalize(words[0] + " " + words[1])
		if prefix == "bo lot" || prefix == "dem lot" {
			words = words[1:]
		}
		if orderactions.Normalize(words[0]) == "lot" {
			// Require the accessory category even if a helmet's name
			// also mentions its liner.
			const linerName = "^(đệm[[:space:]]+)?lót([^[:alnum:]]|$)"
			query = query.Where("(LOWER(TRIM(ten)) REGEXP ? OR LOWER(TRIM(ten_dong_bo_web)) REGEXP ?)", linerName, linerName)
			text = "lót " + strings.Join(words[1:], " ")
		}
	}
	var rows []models.CachedProduct
	err := query.Scopes(variantSKUNameScope(text)).Limit(cartCatalogRowLimit + 1).Find(&rows).Error
	if err != nil || len(rows) > cartCatalogRowLimit {
		return nil, err
	}
	if size != "" {
		rows = filterCartVariants(rows, "", size)
	}
	if want := orderactions.Normalize(color); want != "" {
		rows = slices.DeleteFunc(rows, func(row models.CachedProduct) bool {
			return orderactions.Normalize(row.THUOC_TINH_1) != want &&
				(size != "" || orderactions.Normalize(row.THUOC_TINH_2) != want)
		})
	}
	return groupCartLines(rows), nil
}

func (r *cartResolver) resolveVerifiedVariants(ctx context.Context, lines []cartProductLine, spec cartSpec) cartResolution {
	var variants []models.CachedProduct
	for _, line := range lines {
		variants = append(variants, line.Variants...)
	}
	if len(variants) == 1 {
		return r.resolved(ctx, variants[0])
	}
	pending := &orderactions.CartPending{
		Need: orderactions.NeedVariant, Color: spec.color, Size: spec.size,
		Note: "Có nhiều biến thể khớp tên và thuộc tính. Hỏi người dùng chọn biến thể trong danh sách.",
	}
	for i, variant := range variants[:min(len(variants), cartMaxVariantOption)] {
		pending.Options = append(pending.Options, orderactions.CartOption{
			Option: i + 1, SKU: variant.MA, Line: variant.TEN,
			Size: variant.THUOC_TINH_2, Color: variant.THUOC_TINH_1,
			Price: variant.DON_GIA_BAN, Stock: r.stockOf(ctx, variant.MA),
		})
	}
	return cartResolution{pending: pending}
}

// groupCartLines buckets cache rows by web name (or parent code when a row
// has none). ERP "_DK" copy rows are left out: unpriced, colour/size
// "false", never orderable. Lookups by exact SKU (bySKU) still see them.
func groupCartLines(rows []models.CachedProduct) []cartProductLine {
	index := map[string]int{}
	var lines []cartProductLine
	for _, row := range rows {
		if engine.IsDKCopy(row.MA, row.MA_CHA) {
			continue
		}
		name := strings.TrimSpace(row.TEN_DONG_BO_WEB)
		if name == "" {
			name = strings.TrimSpace(row.MA_CHA)
		}
		if name == "" {
			name = strings.TrimSpace(row.MA)
		}
		i, ok := index[name]
		if !ok {
			i = len(lines)
			index[name] = i
			lines = append(lines, cartProductLine{Name: name})
		}
		lines[i].Variants = append(lines[i].Variants, row)
	}
	return lines
}

// scopeLines drops variants outside the caller's catalog, and lines left
// empty.
func scopeLines(lines []cartProductLine, allowed func(models.CachedProduct) bool) []cartProductLine {
	out := lines[:0]
	for _, line := range lines {
		kept := make([]models.CachedProduct, 0, len(line.Variants))
		for _, v := range line.Variants {
			if allowed(v) {
				kept = append(kept, v)
			}
		}
		if len(kept) > 0 {
			line.Variants = kept
			out = append(out, line)
		}
	}
	return out
}

func scopedCatalog(c cartCatalog, allowed func(models.CachedProduct) bool) cartCatalog {
	search, line := c.search, c.line
	c.search = func(ctx context.Context, text, color, size string) ([]cartProductLine, cartSearchMatch, error) {
		lines, match, err := search(ctx, text, color, size)
		return scopeLines(lines, allowed), match, err
	}
	c.line = func(ctx context.Context, name string) (cartProductLine, bool) {
		found, ok := line(ctx, name)
		if !ok {
			return found, false
		}
		scoped := scopeLines([]cartProductLine{found}, allowed)
		if len(scoped) == 0 {
			return cartProductLine{}, false
		}
		return scoped[0], true
	}
	return c
}

func cartProductAllowed(permissions *engine.GroupPermissionContext) func(models.CachedProduct) bool {
	groups, brands, allBrands, filtered := productScope(permissions)
	return func(p models.CachedProduct) bool {
		return !filtered || engine.WarehouseProductAllowed(p.LIST_TEN_NHOM_VTHH, p.NHAN_HIEU_NAME, groups, brands, allBrands)
	}
}

// cartStockCache keeps the main-warehouse report for a short time: a chat
// order calls the cart tools several times within a minute, and the report
// is one large Cloudify request. One read per tenant runs at a time, on its
// own deadline: a caller that stops waiting (a short pre-load wait, a closed
// request) leaves it running, so the next caller finds the report ready.
type cartStockCache struct {
	mu      sync.Mutex
	entries map[string]cartStockEntry
	// recent keeps the last good report after the fresh one expired, for
	// callers that accept an older one (product suggestions, see
	// getRecent).
	recent map[string]cartStockEntry
	flight singleflight.Group
	// read is the Cloudify report; replaced in tests.
	read func(ctx context.Context, tenantID string, client *pkg.CloudifyClient) (map[string]float64, error)
}

type cartStockEntry struct {
	totals  map[string]float64
	fetched time.Time
	failed  bool
}

const (
	cartStockTTL = 2 * time.Minute
	// cartStockRetryAfter keeps a failing report from stalling every cart
	// call: stock is shown as unknown for a minute, then tried again.
	cartStockRetryAfter = time.Minute
	// cartStockFetchTimeout bounds one Cloudify read, whoever waits for it.
	cartStockFetchTimeout = 45 * time.Second
)

var cartStock = newCartStockCache()

func newCartStockCache() *cartStockCache {
	return &cartStockCache{entries: map[string]cartStockEntry{}, recent: map[string]cartStockEntry{}, read: engine.MainWarehouseStock}
}

// get returns a report read less than cartStockTTL ago, reading it when
// needed, as long as ctx allows.
func (c *cartStockCache) get(ctx context.Context, tenantID string, client *pkg.CloudifyClient) (map[string]float64, bool) {
	totals, _, ok := c.load(ctx, tenantID, client, 0)
	return totals, ok
}

// getRecent is get for callers that can use an older report when a fresh
// one is not ready in time or failed: the last good one read within maxAge.
// It returns when the report was read.
func (c *cartStockCache) getRecent(ctx context.Context, tenantID string, client *pkg.CloudifyClient, maxAge time.Duration) (map[string]float64, time.Time, bool) {
	return c.load(ctx, tenantID, client, maxAge)
}

func (c *cartStockCache) load(ctx context.Context, tenantID string, client *pkg.CloudifyClient, maxAge time.Duration) (map[string]float64, time.Time, bool) {
	c.mu.Lock()
	entry, ok := c.entries[tenantID]
	c.mu.Unlock()
	switch {
	case ok && entry.failed && time.Since(entry.fetched) < cartStockRetryAfter:
		return c.fallback(tenantID, maxAge)
	case ok && !entry.failed && time.Since(entry.fetched) < cartStockTTL:
		return entry.totals, entry.fetched, true
	}
	ch := c.flight.DoChan(tenantID, func() (any, error) {
		readCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cartStockFetchTimeout)
		defer cancel()
		started := time.Now()
		totals, err := c.read(readCtx, tenantID, client)
		took := time.Since(started).Round(time.Millisecond)
		c.mu.Lock()
		defer c.mu.Unlock()
		if err != nil {
			log.Printf("[order_cart] main warehouse stock unavailable after %s: %v", took, err)
			c.entries[tenantID] = cartStockEntry{fetched: time.Now(), failed: true}
			return nil, err
		}
		if took > 5*time.Second {
			log.Printf("[order_cart] main warehouse stock tenant=%s read in %s", tenantID, took)
		}
		fresh := cartStockEntry{totals: totals, fetched: time.Now()}
		c.entries[tenantID] = fresh
		c.recent[tenantID] = fresh
		return fresh, nil
	})
	select {
	case res := <-ch:
		if res.Err != nil {
			return c.fallback(tenantID, maxAge)
		}
		fresh := res.Val.(cartStockEntry)
		return fresh.totals, fresh.fetched, true
	case <-ctx.Done():
		return c.fallback(tenantID, maxAge)
	}
}

// fallback is the last good report when the caller accepts one maxAge old.
func (c *cartStockCache) fallback(tenantID string, maxAge time.Duration) (map[string]float64, time.Time, bool) {
	if maxAge <= 0 {
		return nil, time.Time{}, false
	}
	c.mu.Lock()
	last, ok := c.recent[tenantID]
	c.mu.Unlock()
	if !ok || time.Since(last.fetched) > maxAge {
		return nil, time.Time{}, false
	}
	return last.totals, last.fetched, true
}

// forget drops the fresh report so the next get reads Cloudify again (a
// final check before confirming an order). The last good report stays for
// getRecent.
func (c *cartStockCache) forget(tenantID string) {
	c.mu.Lock()
	delete(c.entries, tenantID)
	c.mu.Unlock()
}

// warm starts reading the report in the background when the fresh one is
// missing, so a chat about to begin finds it ready.
func (c *cartStockCache) warm(tenantID string, client *pkg.CloudifyClient) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // return at once; the read keeps its own deadline
	c.load(ctx, tenantID, client, 0)
}

// ---------------------------------------------------------------------------
// Tool handler.

// cartDeps are the outside calls the cart tools make, swappable in tests.
type cartDeps struct {
	catalog          cartCatalog
	notify           func(ctx context.Context, permissions *engine.GroupPermissionContext, text string) error
	checkOrderFamily orderFamilyCheck
	checkoutIntent   func(context.Context, string, bool) (cartCheckoutIntent, error)
	// freshStock re-reads the available main-warehouse stock of the cart's
	// SKUs right before the final confirmation, in one LIST_MA_HANG request.
	freshStock func(ctx context.Context, skus []string) (engine.AvailableStock, bool)
}

func handleCartTool(ctx context.Context, tenantID, agentType, permissionToken string, tool erpMCPTool, rawArgs map[string]json.RawMessage) gin.H {
	result := func(body any, failed bool) gin.H {
		data, _ := json.Marshal(body)
		return erpMCPResult(data, failed)
	}
	if permissionToken == "" {
		return result(gin.H{"error": "forbidden_token"}, true)
	}
	cfg, _ := config.Load()
	permissions, err := engine.VerifyPermissionToken(permissionToken, cfg.EncryptionKey)
	if err != nil {
		return result(gin.H{"error": "forbidden_token", "message": "Token phân quyền không hợp lệ hoặc đã hết hạn."}, true)
	}
	if permissions.TenantID != tenantID || permissions.AgentType != agentType {
		return result(gin.H{"error": "forbidden_token"}, true)
	}
	if permissions.PersonalZalo && !personalZaloMayDraftOrder(permissions, tool) {
		return result(gin.H{"error": "forbidden_scope", "message": "Phiên chat này chưa có quyền thao tác giỏ hàng."}, true)
	}
	ctx = engine.WithAIUsageScope(ctx, erpUsageScope(permissions))
	if !isERPActive(tenantID, agentType) {
		return result(gin.H{"error": "erp_inactive", "message": "Tích hợp ERP đang tắt."}, true)
	}
	var args cartArgs
	if data, err := json.Marshal(rawArgs); err != nil || json.Unmarshal(data, &args) != nil {
		return result(gin.H{"error": "invalid_arguments", "message": "Tham số không hợp lệ."}, true)
	}

	var client *pkg.CloudifyClient
	if erpURL, erpDB, erpLogin, erpPassword, err := loadCloudifyCredentials(tenantID, cfg); err == nil && erpURL != "" && erpLogin != "" && erpPassword != "" {
		client = &pkg.CloudifyClient{BaseURL: erpURL, DB: erpDB, Login: erpLogin, Password: erpPassword}
	}
	deps := cartDeps{
		catalog:          liveCartCatalog(tenantID, client),
		checkOrderFamily: liveOrderFamilyCheck(client),
		checkoutIntent: func(ctx context.Context, message string, answersChoice bool) (cartCheckoutIntent, error) {
			return checkCartCheckoutIntent(ctx, cfg, tenantID, message, answersChoice)
		},
		notify: func(ctx context.Context, permissions *engine.GroupPermissionContext, text string) error {
			return sendPrivateOrdersPrompt(ctx, tenantID, permissions, text)
		},
		freshStock: func(ctx context.Context, skus []string) (engine.AvailableStock, bool) {
			return freshAvailableStock(ctx, client, skus)
		},
	}
	body, failed := runCartTool(ctx, permissions, tool, args, deps)
	if failed {
		writeAuditLog(tenantID, permissions, tool.resource, orderAuditScope(permissions), nil, tool.Name, 400, 0, "")
	} else {
		writeAuditLog(tenantID, permissions, tool.resource, orderAuditScope(permissions), nil, tool.Name, 200, 1, "")
	}
	return result(body, failed)
}

// runCartTool runs a cart tool for a verified caller and returns the tool
// result body.
func runCartTool(ctx context.Context, permissions *engine.GroupPermissionContext, tool erpMCPTool, args cartArgs, deps cartDeps) (gin.H, bool) {
	allowed, scope := orderWriteScope(permissions, resourceOrderCreate)
	if !allowed {
		return gin.H{"status": "error", "message": "Tài khoản này chưa được cấp quyền đặt hàng qua chatbot. Vui lòng liên hệ nhân viên."}, true
	}
	if permissions.ChannelID == "" || permissions.ZaloUserID == "" {
		return gin.H{"status": "error", "message": "Không xác định được cuộc trò chuyện để lên đơn."}, true
	}
	workKey := chatOrderWorkKey(permissions)
	seed := models.OrderCart{
		TenantID: permissions.TenantID, WorkKey: workKey, AgentType: permissions.AgentType,
		ChannelID: permissions.ChannelID, ZaloUserID: permissions.ZaloUserID, ZaloGroupID: permissions.ZaloGroupID,
	}
	hidePrices := orderPricesHidden(ctx, permissions)
	fail := func(err error) (gin.H, bool) {
		var refusal *orderDraftError
		if errors.As(err, &refusal) {
			return gin.H{"status": "error", "message": refusal.message}, true
		}
		if errors.Is(err, orderactions.ErrCartChanged) {
			return gin.H{"error": "cart_changed", "message": "Giỏ vừa thay đổi. Xem lại giỏ và chờ khách yêu cầu chốt phiên bản mới."}, true
		}
		if errors.Is(err, orderactions.ErrCartFinalizing) {
			return gin.H{"error": "cart_finalizing", "message": "Hệ thống đang xử lý đơn đã xác nhận. Vui lòng chờ kết quả."}, true
		}
		if errors.Is(err, orderactions.ErrNoCart) {
			return gin.H{"status": "error", "message": "Chưa có giỏ hàng nào đang lên.", "cart": orderactions.ViewForChat(nil, orderactions.CartState{}, permissions.AgentType, hidePrices)}, true
		}
		log.Printf("[order_cart] %s failed for %s: %v", tool.Name, permissions.ZaloUserID, err)
		return gin.H{"error": "cart_unavailable", "message": "Chưa thể cập nhật giỏ hàng lúc này. Vui lòng thử lại sau."}, true
	}
	noteMode, err := orderNoteMode(args.NoteMode)
	if err != nil {
		return fail(err)
	}

	switch tool.Name {
	case "order_cart_view":
		cart, state, ok := orderactions.OpenCart(ctx, permissions.TenantID, workKey)
		if !ok {
			return gin.H{"status": "success", "message": "Chưa có giỏ hàng nào đang lên.", "cart": orderactions.ViewForChat(nil, orderactions.CartState{}, permissions.AgentType, hidePrices)}, false
		}
		return gin.H{"status": "success", "cart": orderactions.ViewForChat(cart, state, permissions.AgentType, hidePrices)}, false

	case "order_cart_clear":
		cancelled, err := orderactions.CancelCart(ctx, permissions.TenantID, workKey)
		if err != nil {
			return fail(err)
		}
		if !cancelled {
			return gin.H{"status": "success", "message": "Không có giỏ hàng nào đang lên."}, false
		}
		return gin.H{"status": "success", "message": "Đã huỷ giỏ hàng. Chưa có đơn nào được tạo."}, false

	case "order_cart_update":
		if len(args.Items) > cartMaxItemsPerCall {
			return gin.H{"status": "error", "message": fmt.Sprintf("Tối đa %d sản phẩm mỗi lần.", cartMaxItemsPerCall)}, true
		}
		allowedProduct := cartProductAllowed(permissions)
		model := permissions.CartReplyModel
		catalog := scopedCatalog(deps.catalog, func(p models.CachedProduct) bool {
			return allowedProduct(p) && cartProductReplyMatches(model, p)
		})
		resolver := &cartResolver{catalog: catalog, allowed: allowedProduct, replyModel: model}
		var changes, problems []string
		var asked []string
		repeated := false
		cart, state, err := orderactions.UpdateCart(ctx, seed, true, func(cart *models.OrderCart, state *orderactions.CartState) (bool, error) {
			if turn := permissions.CartTurn; turn != nil && turn.ID != "" && (cart.CheckoutTurnID == turn.ID || slices.Contains(state.AppliedTurns, turn.ID)) {
				repeated = true
				return false, nil
			}
			changed := false
			if code := strings.TrimSpace(args.CustomerCode); code != "" {
				resolvedCode, name, err := resolveDraftCustomer(permissions, scope, code)
				if err != nil {
					return false, err
				}
				if cart.CustomerCode != resolvedCode {
					cart.CustomerCode, cart.CustomerName = resolvedCode, name
					changes = append(changes, "Khách hàng: "+customerText(resolvedCode, name))
					changed = true
				}
			}
			if args.Note != nil {
				if note := mergeOrderNote(cart.Note, *args.Note, noteMode); note != cart.Note {
					cart.Note = note
					changes = append(changes, "Ghi chú của đơn: "+cart.Note)
					changed = true
				}
			}
			choiceOnly := !changed && state.CheckoutWaiting && permissions.CartTurn != nil
			for _, item := range args.Items {
				if strings.TrimSpace(item.PendingID) == "" {
					choiceOnly = false
				}
				outcome := resolver.apply(ctx, state, item)
				switch {
				case outcome.change != "":
					changes = append(changes, outcome.change)
					changed = true
				case outcome.pending != "":
					asked = append(asked, outcome.pending)
					changed = true
				case outcome.problem != "":
					problems = append(problems, outcome.problem)
					choiceOnly = false
				}
			}
			if changed {
				if turn := permissions.CartTurn; turn != nil && turn.ID != "" {
					const maxAppliedTurns = 64
					if len(state.AppliedTurns) >= maxAppliedTurns {
						state.AppliedTurns = state.AppliedTurns[len(state.AppliedTurns)-maxAppliedTurns+1:]
					}
					state.AppliedTurns = append(state.AppliedTurns, turn.ID)
				}
				state.CheckoutWaiting = choiceOnly
				state.CheckoutChoiceTurn = ""
				if choiceOnly {
					state.CheckoutChoiceTurn = permissions.CartTurn.ID
				}
			}
			if len(state.Lines) > orderDraftMaxLines {
				return false, refuse("Mỗi đơn tối đa %d dòng sản phẩm.", orderDraftMaxLines)
			}
			return changed, nil
		})
		if err != nil {
			return fail(err)
		}
		body := gin.H{"status": "success", "cart": orderactions.ViewForChat(cart, state, permissions.AgentType, hidePrices)}
		if repeated {
			body["message"] = "cart_update_already_applied"
		}
		if len(changes) > 0 {
			body["changes"] = changes
		}
		if len(asked) > 0 {
			body["new_questions"] = asked
		}
		if len(problems) > 0 {
			body["problems"] = problems
		}
		return body, false

	case "order_cart_checkout":
		cart, state, ok := orderactions.OpenCart(ctx, permissions.TenantID, workKey)
		if !ok {
			return fail(orderactions.ErrNoCart)
		}
		message := permissions.CartTurn.CustomerMessage(ctx)
		if message == "" || deps.checkoutIntent == nil {
			return fail(refuse("Chưa kiểm tra được yêu cầu chốt từ tin nhắn của khách. Giỏ vẫn được giữ."))
		}
		if cart.CheckoutTurnID == permissions.CartTurn.ID {
			return cartCheckoutAlreadyStaged(), false
		}
		answersChoice := state.CheckoutWaiting && state.CheckoutChoiceTurn == permissions.CartTurn.ID
		intent, err := deps.checkoutIntent(ctx, message, answersChoice)
		if err != nil {
			log.Printf("[order_cart] checkout intent unavailable for %s: %v", permissions.ZaloUserID, err)
			return gin.H{"error": "checkout_intent_unavailable", "message": "Chưa kiểm tra được yêu cầu chốt. Giỏ vẫn được giữ, nhờ khách thử lại sau."}, true
		}
		if intent != cartIntentFinish {
			if state.CheckoutWaiting && (intent == cartIntentDefer || answersChoice) {
				snapshot := cart
				_, _, err := orderactions.UpdateCart(ctx, seed, false, func(current *models.OrderCart, state *orderactions.CartState) (bool, error) {
					if !orderactions.SameCartVersion(snapshot, current) {
						return false, orderactions.ErrCartChanged
					}
					state.CheckoutWaiting, state.CheckoutChoiceTurn = false, ""
					return true, nil
				})
				if err != nil {
					return fail(err)
				}
			}
			return fail(refuse("Tin nhắn chưa cho thấy khách muốn chốt cả giỏ. Tiếp tục gom hoặc hỏi lại nếu khách nói chưa rõ."))
		}
		var parent string
		if args.ParentOrderCode != nil {
			var err error
			parent, err = supplementalOrderParent(*args.ParentOrderCode)
			if err != nil {
				return fail(err)
			}
		}
		if code := strings.TrimSpace(args.CustomerCode); code != "" || args.Note != nil || args.ParentOrderCode != nil || len(state.Pending) > 0 {
			snapshot := cart
			cart, state, err = orderactions.UpdateCart(ctx, seed, false, func(cart *models.OrderCart, state *orderactions.CartState) (bool, error) {
				if !orderactions.SameCartVersion(snapshot, cart) {
					return false, orderactions.ErrCartChanged
				}
				changed := false
				if len(state.Pending) > 0 && !state.CheckoutWaiting {
					state.CheckoutWaiting = true
					changed = true
				}
				if code != "" {
					resolvedCode, name, err := resolveDraftCustomer(permissions, scope, code)
					if err != nil {
						return false, err
					}
					changed = changed || cart.CustomerCode != resolvedCode
					cart.CustomerCode, cart.CustomerName = resolvedCode, name
				}
				if args.Note != nil && strings.TrimSpace(*args.Note) != "" {
					if note := mergeOrderNote(cart.Note, *args.Note, noteMode); note != cart.Note {
						cart.Note = note
						changed = true
					}
				}
				if args.ParentOrderCode != nil && state.ParentOrderCode != parent {
					state.ParentOrderCode = parent
					changed = true
				}
				return changed, nil
			})
			if err != nil {
				return fail(err)
			}
		}
		action, err := buildCartDraft(ctx, permissions, scope, cart, state, deps)
		if err != nil {
			if refusal := (*orderDraftError)(nil); errors.As(err, &refusal) {
				return gin.H{"status": "error", "message": refusal.message, "cart": orderactions.ViewForChat(cart, state, permissions.AgentType, hidePrices)}, true
			}
			return fail(err)
		}
		if permissions.PersonalZalo {
			staged, err := stagePersonalZaloCartCheckout(ctx, permissions, cart, action)
			if err != nil {
				return fail(err)
			}
			if !staged {
				return cartCheckoutAlreadyStaged(), false
			}
			return personalZaloOrderDraftResult(permissions, action), false
		}
		staged, err := orderactions.StageCartCheckout(ctx, cart, permissions.CartTurn.ID, action, nil)
		if err != nil {
			return fail(err)
		}
		if !staged {
			return cartCheckoutAlreadyStaged(), false
		}
		if err := deps.notify(ctx, permissions, action.Summary); err != nil {
			log.Printf("[order_cart] confirmation push failed for %s (worker will resend): %v", permissions.ZaloUserID, err)
		} else if err := orderactions.MarkConfirmationDelivered(ctx, action.ID, time.Now()); err != nil {
			log.Printf("[order_cart] confirmation receipt unavailable: %v", err)
		}
		log.Printf("[order_cart] cart %s → draft %s for user=%s customer=%s lines=%d", cart.ID, action.ID, action.ZaloUserID, action.CustomerCode, len(state.Lines))
		response := gin.H{
			"status":   "success",
			"draft_id": action.ID,
			"message":  "zalo_rich_message_sent_directly",
			"note":     "Đã gửi bản xác nhận đơn cho người dùng. Chờ họ nhắn XÁC NHẬN để lên đơn, hoặc nhắn điều cần sửa.",
		}
		addOrderDebtHoldResult(response, action)
		return response, false
	}
	return gin.H{"error": "unknown_tool"}, true
}

// buildCartDraft turns the cart into the final create draft: prices are read
// again from the cache, stock again from Cloudify, and the summary lists every
// line so the customer confirms exactly what will be written.
func buildCartDraft(ctx context.Context, permissions *engine.GroupPermissionContext, scope string, cart *models.OrderCart, state orderactions.CartState, deps cartDeps) (*models.OrderAction, error) {
	if len(state.Pending) > 0 {
		var asks []string
		for _, p := range state.Pending {
			asks = append(asks, fmt.Sprintf("%s \"%s\"", p.ID, p.Request))
		}
		return nil, refuse("Còn sản phẩm chờ người dùng chọn: %s. Hỏi xong rồi mới chốt đơn.", strings.Join(asks, ", "))
	}
	if len(state.Lines) == 0 {
		return nil, refuse("Giỏ hàng đang trống.")
	}
	items := make([]orderDraftItem, 0, len(state.Lines))
	for _, line := range state.Lines {
		items = append(items, orderDraftItem{SKU: line.SKU, Quantity: line.Quantity})
	}
	action := &models.OrderAction{
		ID:          uuid.NewString(),
		Kind:        orderactions.KindCreate,
		TenantID:    permissions.TenantID,
		AgentType:   permissions.AgentType,
		WorkKey:     cart.WorkKey,
		ChannelID:   permissions.ChannelID,
		ZaloUserID:  permissions.ZaloUserID,
		ZaloGroupID: permissions.ZaloGroupID,
		CartID:      cart.ID,
		ExpiresAt:   time.Now().Add(orderactions.CartDraftTTL),
	}
	body, err := buildCreateDraft(ctx, permissions, scope, orderDraftArgs{
		CustomerCode: cart.CustomerCode, ParentOrderCode: state.ParentOrderCode, Items: items, Note: cart.Note,
	}, action, nil, deps.checkOrderFamily)
	if err != nil {
		return nil, err
	}
	lines, _ := body["DON_DAT_HANG_CHI_TIET"].([]orderLine)

	if deps.freshStock != nil {
		skus := make([]string, 0, len(lines))
		for _, line := range lines {
			skus = append(skus, line.SKU)
		}
		stock, ok := deps.freshStock(ctx, skus)
		if !ok {
			return nil, refuse("Chưa kiểm tra được tồn kho lúc này. Giỏ vẫn được giữ, vui lòng thử chốt lại sau.")
		}
		var short []string
		for _, line := range lines {
			if stock.NotFound[line.SKU] {
				short = append(short, fmt.Sprintf("%s (SKU %s) không còn trên hệ thống ERP", line.Name, line.SKU))
				continue
			}
			if available := stock.Quantities[line.SKU]; line.Quantity > available {
				if permissions.AgentType != "private" {
					if available <= 0 {
						short = append(short, fmt.Sprintf("%s (SKU %s) hiện hết hàng ở kho tổng", line.Name, line.SKU))
					} else {
						short = append(short, fmt.Sprintf("%s (SKU %s) đặt %s nhưng kho tổng không đủ số lượng", line.Name, line.SKU, formatQuantity(line.Quantity)))
					}
				} else {
					short = append(short, fmt.Sprintf("%s (SKU %s) đặt %s, kho tổng còn %s", line.Name, line.SKU, formatQuantity(line.Quantity), formatQuantity(available)))
				}
			}
		}
		if len(short) > 0 {
			return nil, refuse("Kho tổng không đủ: %s. Hỏi người dùng giảm số lượng hoặc bỏ sản phẩm.", strings.Join(short, "; "))
		}
	}

	labels := map[string]string{}
	for _, line := range state.Lines {
		labels[strings.ToUpper(line.SKU)] = line.Label()
	}
	hidePrices := orderPricesHidden(ctx, permissions)
	var b strings.Builder
	b.WriteString("📝 XÁC NHẬN ĐƠN HÀNG\n")
	if state.ParentOrderCode != "" {
		fmt.Fprintf(&b, "Đặt thêm cho đơn gốc %s\n", state.ParentOrderCode)
	}
	fmt.Fprintf(&b, "Khách: %s\n\n", customerText(action.CustomerCode, action.CustomerName))
	var total, pieces float64
	for i, line := range lines {
		label := labels[strings.ToUpper(line.SKU)]
		if label == "" {
			label = line.Name
		}
		amount := line.Quantity * line.Price
		total += amount
		pieces += line.Quantity
		unit := strings.ToLower(firstNonEmpty(line.Unit, "cái"))
		if hidePrices {
			fmt.Fprintf(&b, "%d. %s (%s)\n   %s %s\n", i+1, label, line.SKU, formatQuantity(line.Quantity), unit)
			continue
		}
		fmt.Fprintf(&b, "%d. %s (%s)\n   %s %s × %s = %s\n", i+1, label, line.SKU, formatQuantity(line.Quantity), unit, orderactions.FormatVND(line.Price), orderactions.FormatVND(amount))
	}
	if hidePrices {
		fmt.Fprintf(&b, "\nTổng: %d sản phẩm, %s món.\n", len(lines), formatQuantity(pieces))
	} else {
		fmt.Fprintf(&b, "\nTổng: %d sản phẩm, %s món. Tạm tính %s (giá bán ERP, chưa gồm chiết khấu).\n", len(lines), formatQuantity(pieces), orderactions.FormatVND(total))
	}
	if cart.Note != "" {
		fmt.Fprintf(&b, "Ghi chú: %s\n", cart.Note)
	}
	fmt.Fprintf(&b, "\n✏️ Cần sửa thì cứ nhắn, ví dụ \"%s lấy 2 cái\" hoặc \"bỏ %s\".", shortName(labels, lines, 0), shortName(labels, lines, len(lines)-1))
	b.WriteString(orderactions.ConfirmationFooter(orderactions.CartDraftTTL))
	action.Summary = b.String()
	appendOrderDebtHoldConfirmation(ctx, permissions, action, orderactions.ConfirmationFooter(orderactions.CartDraftTTL))

	payload, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	action.Payload = string(payload)
	return action, nil
}

// shortName is a line's product name without colour and size, for the
// correction example in the confirmation.
func shortName(labels map[string]string, lines []orderLine, index int) string {
	if index < 0 || index >= len(lines) {
		return "sản phẩm"
	}
	label := labels[strings.ToUpper(lines[index].SKU)]
	if i := strings.Index(label, " - "); i > 0 {
		label = label[:i]
	}
	if label == "" {
		label = lines[index].SKU
	}
	return label
}

func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n])
	}
	return s
}
