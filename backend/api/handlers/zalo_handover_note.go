package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/orderactions"
	"github.com/vietbui/chat-quality-agent/pkg"
)

const (
	zaloOrderUpdateTool     = "draft_order_update"
	zaloOrderChoiceMaxRows  = 8
	zaloOrderChoiceLifetime = 10 * time.Minute
)

type zaloOrderDraftComparisonKey struct{}
type zaloOrderDraftTargetKey struct{}

type zaloOrderChoiceOrder struct {
	RowID    int64
	Code     string
	Customer string
}

type zaloOrderChoiceState struct {
	ID      string
	Created time.Time
	Orders  []zaloOrderChoiceOrder
	Note    string
}

// HandleZaloHandoverOrderAction looks up scoped ERP orders. A safe note-only
// request may become a selection or a draft, never a Cloudify write.
func HandleZaloHandoverOrderAction(ctx context.Context, tenantID, agentToken, permissionToken, text string, sentAt time.Time) orderactions.ZaloHandoverOutcome {
	classify := func(ctx context.Context, tenantID, text string, codes []string) (zaloHandoverOrderTarget, bool) {
		return classifyZaloHandoverOrderAt(ctx, tenantID, text, codes, sentAt)
	}
	return handleZaloHandoverOrderAction(ctx, tenantID, agentToken, permissionToken, text, sentAt, classify)
}

func handleZaloHandoverOrderAction(ctx context.Context, tenantID, agentToken, permissionToken, text string, sentAt time.Time,
	classify func(context.Context, string, string, []string) (zaloHandoverOrderTarget, bool),
) orderactions.ZaloHandoverOutcome {
	if ctx.Err() != nil || strings.TrimSpace(text) == "" {
		return orderactions.ZaloHandoverOutcome{}
	}
	code, choiceID, selecting := orderactions.ParseZaloHandoverOrderChoice(text)
	p, codes := zaloHandoverReadGrant(tenantID, agentToken, permissionToken)
	if p == nil || p.ChannelID == "" || p.ZaloUserID == "" {
		if selecting {
			return noZaloOrderChoice()
		}
		return orderactions.ZaloHandoverOutcome{}
	}
	preview := p.PersonalZalo && personalZaloOrderPreview(p)
	tool, _ := findOrderTool(zaloOrderUpdateTool)
	canDraft := zaloHandoverMayDraft(p, tool)
	if selecting {
		if preview || !canDraft || resolveAgentType(tenantID, agentToken) != p.AgentType || !isERPActive(tenantID, p.AgentType) {
			return noZaloOrderChoice()
		}
		order, note, ok := takeZaloOrderChoice(ctx, p, codes, code, choiceID, sentAt)
		if !ok {
			return noZaloOrderChoice()
		}
		return stageZaloHandoverNote(ctx, p, permissionToken, tool, order, note,
			"Khách đã chọn đơn "+order.Code+" để thêm ghi chú. Nội dung khách yêu cầu: "+note)
	}

	matches := findZaloHandoverOrders(ctx, tenantID, agentToken, permissionToken, text, codes, classify)
	staff := orderactions.ZaloHandoverOutcome{StaffEvidence: matches.Evidence}
	if len(matches.Rows) > 1 {
		staff.StaffEvidence += "\nCác đơn để đối chiếu:\n" + renderZaloHandoverChoices(matches.Rows, matches.Product)
		if preview || !canDraft || matches.Note == "" || len(matches.Rows) > zaloOrderChoiceMaxRows ||
			slices.ContainsFunc(matches.Rows, func(row zaloHandoverOrderRow) bool { return row.RowID <= 0 }) {
			return staff
		}
		state := zaloOrderChoiceState{ID: strings.ToUpper(uuid.NewString()[:8]), Created: time.Now(), Note: matches.Note}
		for _, row := range matches.Rows {
			state.Orders = append(state.Orders, zaloOrderChoiceOrder{RowID: row.RowID, Code: row.Code, Customer: row.Customer})
		}
		reply := fmt.Sprintf(
			"Dạ có vài đơn phù hợp. Anh/chị đối chiếu giúp em đơn cần thêm ghi chú:\n%s\n\nNhắn %s <mã đơn> %s trong %d phút. Ví dụ %s %s %s. Sau khi chọn, em sẽ gửi nội dung ghi chú để anh/chị xác nhận.",
			renderZaloHandoverChoices(matches.Rows, matches.Product), orderactions.ZaloHandoverOrderChoiceCommand,
			state.ID, int(zaloOrderChoiceLifetime.Minutes()), orderactions.ZaloHandoverOrderChoiceCommand, state.Orders[0].Code, state.ID)
		if personalZaloUTF16Len(reply) > personalZaloOrderReplyLimit || !saveZaloOrderChoice(ctx, p, state) {
			return staff
		}
		return orderactions.ZaloHandoverOutcome{Handled: true, Reply: reply}
	}
	if len(matches.Rows) != 1 || !canDraft || matches.Note == "" || matches.Rows[0].RowID <= 0 {
		return staff
	}
	row := matches.Rows[0]
	return stageZaloHandoverNote(ctx, p, permissionToken, tool, zaloOrderChoiceOrder{RowID: row.RowID, Code: row.Code, Customer: row.Customer}, matches.Note, matches.Evidence)
}

func zaloHandoverMayDraft(p *engine.GroupPermissionContext, tool erpMCPTool) bool {
	allowed, scope := orderWriteScope(p, resourceOrderUpdate)
	return allowed && scope == "own" && p.ToolAllowed(zaloOrderUpdateTool) &&
		(!p.PersonalZalo || personalZaloMayDraftOrder(p, tool))
}

func groundedZaloHandoverOrderNote(text string, excerpts []string) string {
	var parts []string
	source := strings.Join(strings.Fields(text), " ")
	prevEnd := 0
	for _, excerpt := range excerpts {
		part := strings.Join(strings.Fields(excerpt), " ")
		if part == "" {
			continue
		}
		pos := strings.Index(source[prevEnd:], part)
		if pos < 0 {
			return ""
		}
		prevEnd += pos + len(part)
		parts = append(parts, part)
	}
	note := strings.Join(parts, "\n")
	if personalZaloUTF16Len(note) > 1000 {
		return ""
	}
	return note
}

func renderZaloHandoverChoices(rows []zaloHandoverOrderRow, product string) string {
	var lines []string
	for _, row := range rows[:min(len(rows), zaloOrderChoiceMaxRows)] {
		var total, matched float64
		for _, line := range row.Lines {
			qty := getMapFloat(line, "SO_LUONG", "so_luong", "quantity", "SL", "sl")
			total += qty
			if product != "" && zaloHandoverProductMatches(line, product) {
				matched += qty
			}
		}
		line := "• " + row.Code + " · " + zaloOrderComparison(row.Date, total)
		if matched > 0 && !math.IsInf(matched, 0) {
			line += fmt.Sprintf(" · %g × %s", matched, strings.Join(strings.Fields(product), " "))
		}
		lines = append(lines, line)
	}
	if len(rows) > zaloOrderChoiceMaxRows {
		lines = append(lines, fmt.Sprintf("Còn %d đơn phù hợp cần đối chiếu.", len(rows)-zaloOrderChoiceMaxRows))
	}
	return strings.Join(lines, "\n")
}

func zaloOrderComparison(date string, qty float64) string {
	created := "ERP chưa có giờ tạo"
	if at, err := time.Parse(time.RFC3339, date); err == nil {
		created = pkg.ToVN(at).Format("15:04 02/01/2006")
	} else if at, err := time.Parse("2006-01-02 15:04:05", date); err == nil {
		created = at.Format("15:04 02/01/2006")
	} else if at, ok := parseOrderDate(map[string]any{"date": date}); ok {
		created = at.Format("02/01/2006") + " (ERP chưa có giờ)"
	}
	quantity := "ERP chưa có số lượng"
	if qty > 0 && !math.IsInf(qty, 0) {
		quantity = fmt.Sprintf("%g sản phẩm", qty)
	}
	return created + " · " + quantity
}

func zaloOrderChoiceKey(p *engine.GroupPermissionContext) string {
	scope := strings.Join([]string{p.TenantID, p.ChannelID, p.ZaloGroupID, p.ZaloUserID, chatOrderWorkKey(p)}, "\x00")
	return "zalo-order-note-choice:" + personalZaloIdentityDigest(scope)
}

func saveZaloOrderChoice(ctx context.Context, p *engine.GroupPermissionContext, state zaloOrderChoiceState) bool {
	if db.RedisClient == nil {
		return false
	}
	raw, err := json.Marshal(state)
	if err != nil {
		return false
	}
	return db.RedisClient.Set(ctx, zaloOrderChoiceKey(p), raw, zaloOrderChoiceLifetime).Err() == nil
}

func takeZaloOrderChoice(ctx context.Context, p *engine.GroupPermissionContext, codes []string, code, batch string, sentAt time.Time) (zaloOrderChoiceOrder, string, bool) {
	if db.RedisClient == nil || !zaloHandoverSafeOrderCode.MatchString(code) || batch == "" || sentAt.IsZero() {
		return zaloOrderChoiceOrder{}, "", false
	}
	key := zaloOrderChoiceKey(p)
	var selected zaloOrderChoiceOrder
	var note string
	err := db.RedisClient.Watch(ctx, func(tx *redis.Tx) error {
		raw, err := tx.Get(ctx, key).Bytes()
		if err != nil {
			return err
		}
		var state zaloOrderChoiceState
		if !validZaloOrderChoice(raw, batch, sentAt, &state) {
			return redis.Nil
		}
		index := slices.IndexFunc(state.Orders, func(candidate zaloOrderChoiceOrder) bool {
			return candidate.RowID > 0 && foldDebtSearch(candidate.Code) == foldDebtSearch(code) && slices.ContainsFunc(codes, func(alias string) bool {
				return strings.EqualFold(leadingCustomerCode(alias), leadingCustomerCode(candidate.Customer))
			})
		})
		if index < 0 {
			return redis.Nil
		}
		_, err = tx.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
			pipe.Del(ctx, key)
			return nil
		})
		if err == nil {
			selected, note = state.Orders[index], state.Note
		}
		return err
	}, key)
	return selected, note, err == nil
}

func validZaloOrderChoice(raw []byte, batch string, sentAt time.Time, state *zaloOrderChoiceState) bool {
	return json.Unmarshal(raw, state) == nil && state.ID == batch && state.Note != "" &&
		!state.Created.IsZero() && !sentAt.Before(state.Created.Truncate(time.Millisecond)) &&
		time.Since(state.Created) < zaloOrderChoiceLifetime
}

func noZaloOrderChoice() orderactions.ZaloHandoverOutcome {
	return orderactions.ZaloHandoverOutcome{Handled: true,
		Reply: "Dạ lựa chọn đơn chưa hợp lệ hoặc đã hết hạn. Anh/chị kiểm tra lại mã đơn và mã lượt trong danh sách vừa gửi, hoặc nhắn lại yêu cầu ạ."}
}

func stageZaloHandoverNote(ctx context.Context, p *engine.GroupPermissionContext, permissionToken string, tool erpMCPTool,
	order zaloOrderChoiceOrder, note, staffEvidence string,
) orderactions.ZaloHandoverOutcome {
	fail := orderactions.ZaloHandoverOutcome{StaffEvidence: staffEvidence + " Hệ thống chưa soạn được bản nháp ghi chú. Nhân viên cần kiểm tra đơn."}
	if !p.PersonalZalo || !personalZaloOrderPreview(p) {
		// Do not silently replace a different draft the customer might still be
		// reading or about to confirm in this chat.
		_, pending, err := orderactions.Pending(ctx, p.TenantID, chatOrderWorkKey(p))
		if err != nil {
			// Unknown is not "no other draft": staff check the order.
			return fail
		}
		if pending {
			fail.StaffEvidence = staffEvidence + " Cuộc trò chuyện đang có một bản nháp khác chờ xác nhận."
			return fail
		}
	}
	orderCodeJSON, _ := json.Marshal(order.Code)
	noteJSON, _ := json.Marshal(note)
	draftCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	draftCtx = context.WithValue(draftCtx, zaloOrderDraftComparisonKey{}, true)
	draftCtx = context.WithValue(draftCtx, zaloOrderDraftTargetKey{}, order)
	result := handleOrderDraftTool(draftCtx, p.TenantID, p.AgentType, permissionToken, tool, map[string]json.RawMessage{
		"order_code": orderCodeJSON, "note": noteJSON,
	})
	if failed, ok := result["isError"].(bool); !ok || failed {
		return fail
	}
	if !p.PersonalZalo {
		// The OA draft handler sends the confirmation and records delivery via
		// the same path as a tool call from the live agent.
		return orderactions.ZaloHandoverOutcome{Handled: true, OrderDraft: true}
	}
	summary := personalZaloPreparedOrderReply(ctx, p)
	if summary == "" {
		return fail
	}
	return orderactions.ZaloHandoverOutcome{Handled: true, OrderDraft: true, Reply: summary}
}
