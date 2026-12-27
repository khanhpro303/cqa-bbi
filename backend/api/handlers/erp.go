package handlers

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/channels/zalotoken"
	"github.com/vietbui/chat-quality-agent/cloudifyorders"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/gorm"
)

// permissionResource maps variant reads to the products grant.
func permissionResource(resource string) string {
	if resource == "product_variants" {
		return "products"
	}
	return resource
}

// ---------------------------------------------------------------------------
// ERPQuery — called by Langflow agent to query live Cloudify ERP data
// ---------------------------------------------------------------------------

// ERPQuery handles queries from the Langflow agent to fetch ERP data.
// Authentication is done via Agent Token (X-Agent-Token or Bearer header),
// which determines whether the caller is a public or private agent.
// Data is fetched live from Cloudify ERP; mock data is used only when no
// Cloudify credentials are configured (development fallback).
func ERPQuery(c *gin.Context) {
	started := time.Now()
	tenantID := c.Param("tenantId")
	if tenantID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "tenant_id_required"})
		return
	}

	// ── 1. Authenticate via Agent Secure Token ────────────────────────────
	token := c.GetHeader("X-Agent-Token")
	if token == "" {
		authHeader := c.GetHeader("Authorization")
		if strings.HasPrefix(authHeader, "Bearer ") {
			token = strings.TrimPrefix(authHeader, "Bearer ")
		}
	}
	if token == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized", "message": "Missing Agent Token"})
		return
	}

	// Identify agent type by matching token to stored setting
	agentType := resolveAgentType(tenantID, token)
	if agentType == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized", "message": "Invalid Agent Token"})
		return
	}

	// ── 2. Check ERP integration is active for this agent type ────────────
	if !isERPActive(tenantID, agentType) {
		c.JSON(http.StatusBadRequest, gin.H{
			"error":   "erp_inactive",
			"message": fmt.Sprintf("Tích hợp ERP cho loại Bot '%s' hiện đang tắt", agentType),
		})
		return
	}

	// ── 3. Parse request parameters ───────────────────────────────────────
	var req struct {
		Resource          string  `json:"resource" form:"resource" binding:"required"` // products|inventory|orders|customers|debt
		Search            string  `json:"search" form:"search"`
		FromDate          *string `json:"from_date" form:"from_date"`
		ToDate            *string `json:"to_date" form:"to_date"`
		OrderCustomerCode string  `json:"customer_code" form:"customer_code"`
		OrderStatusFilter string  `json:"status_filter" form:"status_filter"`
		Limit             int     `json:"limit" form:"limit"`
		PartnerID         string  `json:"partner_id" form:"partner_id"`     // filter orders/debt by customer Cloudify ID
		ZaloUserID        string  `json:"zalo_user_id" form:"zalo_user_id"` // reserved for user-level scoping
		PermissionToken   string  `json:"permission_token" form:"permission_token"`
		ParentCode        string  `json:"parent_code" form:"parent_code"`
		ExactSKU          bool    `json:"exact_sku" form:"exact_sku"`
		ExactWebName      bool    `json:"exact_web_name" form:"exact_web_name"`
		Color             string  `json:"color" form:"color"`
		Size              string  `json:"size" form:"size"`
		Brand             string  `json:"brand" form:"brand"`
		Mode              string  `json:"mode"`
		Category          string  `json:"category"`
		Days              int     `json:"days"`
		RequestedQuantity *int    `json:"requested_quantity" form:"requested_quantity"`
		// Intent is the Agent's price-vs-stock classification of the ORIGINAL
		// product question (price|stock; anything else folds to stock). It is
		// baked into the #stockpick_web pending-option postbacks so a later
		// numeric pick replays the captured intent verbatim — the worker no
		// longer keyword-classifies. See engine.BuildStockPickPendingButtons.
		Intent string `json:"intent" form:"intent"`
		// IncludeStock asks product_variants to enrich each returned variant row
		// with its live ERP stock (ton_kho). The Agent sets it when the customer
		// wants quantities per size (e.g. "đen bóng còn size nào", "tồn các size
		// màu đen bóng"); left false for a pure price/size listing. The backend
		// makes NO intent guess — it only honours this explicit flag.
		IncludeStock bool `json:"include_stock" form:"include_stock"`
	}

	if c.Request.Method == "POST" {
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request", "details": err.Error()})
			return
		}
	} else {
		if err := c.ShouldBindQuery(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request", "details": err.Error()})
			return
		}
	}

	if req.Limit <= 0 {
		req.Limit = 10
	}
	if req.Limit > 100 {
		req.Limit = 100
	}
	if req.RequestedQuantity != nil && *req.RequestedQuantity <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_requested_quantity", "message": "requested_quantity phải là số nguyên dương."})
		return
	}

	// ── 4. Scope / permission check ───────────────────────────────────────
	var permCtx *engine.GroupPermissionContext
	var err error

	permissionToken := c.GetHeader("X-Permission-Token")
	if permissionToken == "" {
		permissionToken = req.PermissionToken
	}

	cfg, _ := config.Load()

	if permissionToken != "" {
		permCtx, err = engine.VerifyPermissionToken(permissionToken, cfg.EncryptionKey)
		if err != nil {
			c.JSON(http.StatusForbidden, gin.H{
				"error":   "forbidden_token",
				"message": fmt.Sprintf("Token phân quyền không hợp lệ hoặc đã hết hạn: %v", err),
			})
			return
		}
	} else {
		// No signed token, no data. The old fallback rebuilt permissions from
		// the caller-supplied zalo_user_id, so anyone holding an agent token
		// (it sits in Langflow's MCP server config) could read any customer's
		// orders and debt, and the private token opened everything.
		c.JSON(http.StatusForbidden, gin.H{
			"error":   "forbidden_token",
			"message": "Thiếu token phân quyền.",
		})
		return
	}

	switch req.Resource {
	case "products", "product_variants", "inventory", "orders", "customers", "debt":
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_resource"})
		return
	}
	forbidden := permCtx.TenantID != tenantID || permCtx.AgentType != agentType
	if !forbidden && permCtx.ZaloGroupID != "" && !permCtx.DryRun {
		_, live, err := liveZaloGroupGrant(c.Request.Context(), permCtx, false)
		if err != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "erp_unavailable"})
			return
		}
		forbidden = !live
	}
	if forbidden {
		c.JSON(http.StatusForbidden, gin.H{"error": "forbidden_token"})
		return
	}
	if c.GetString(erpMCPToolContextKey) == "" && permCtx.UnansweredLookupID != "" {
		switch req.Resource {
		case "products", "product_variants", "inventory":
			c.Writer = legacyZaloProductLookupWriter{ResponseWriter: c.Writer, ctx: c.Request.Context(), resource: req.Resource, permissions: permCtx}
		}
	}
	// MCP calls are measured at their shared entry point.
	if c.GetString(erpMCPToolContextKey) == "" {
		var tool string
		switch req.Resource {
		case "orders":
			tool = agents.ToolLookupOrder
		case "debt":
			tool = agents.ToolLookupDebt
		}
		if timing := startERPToolTiming(c, started, tool, "erp_http", permCtx); timing != nil {
			defer func() {
				if c.Writer.Written() {
					timing.outcome = erpHTTPOutcome(c.Writer.Status())
				}
				timing.log()
			}()
		}
	}
	incomingStock := c.GetString(erpMCPToolContextKey) == engine.ToolLookupIncomingStock
	if permCtx.ZaloGroupID != "" && !engine.ZaloGroupResource(req.Resource) {
		c.JSON(http.StatusForbidden, gin.H{"error": "forbidden_scope"})
		return
	}
	// Legacy Langflow HTTP callers bypass the MCP wrapper. Record their
	// authorized result or refusal against the same signed attempt.
	if permCtx.ERPReadAttemptID != "" && c.GetString(erpMCPToolContextKey) == "" {
		lookup := req
		lookup.PermissionToken = ""
		defer func() {
			switch c.Writer.Status() {
			case http.StatusForbidden:
				engine.RecordZaloERPReadOutcome(c.Request.Context(), permCtx, "erp_query", lookup, true)
			case http.StatusOK:
				engine.RecordZaloERPReadOutcome(c.Request.Context(), permCtx, "erp_query", lookup, false)
			}
		}()
	}
	// AI matching done for this tool call is billed to the chat turn.
	c.Request = c.Request.WithContext(engine.WithAIUsageScope(c.Request.Context(), erpUsageScope(permCtx)))
	if permCtx.AgentKey != "" {
		toolName := c.GetString(erpMCPToolContextKey)
		if toolName == "" || !permCtx.ToolAllowed(toolName) {
			c.JSON(http.StatusForbidden, gin.H{"error": "tool_not_allowed"})
			return
		}
	}

	// Enforce permitted resources & scope. product_variants inherits the
	// products grant via permissionResource (same cache, finer read).
	allowed, scopeType, productGroups := permCtx.IsResourceAllowed(permissionResource(req.Resource))
	// Personal staff grants and task runs have no customer or assigned-group
	// mapping. A restricted private scope must never become an unfiltered
	// customer read.
	if staffScopeUnmapped(permCtx) && scopeType != "all" {
		switch req.Resource {
		case "orders", "customers", "debt":
			allowed = false
		}
	}
	// Brand (nhãn hiệu) boundary — a second filter parallel to productGroups,
	// resolved alongside it and threaded through the same chokepoints. allBrands
	// (or an empty list) means no brand restriction → legacy behavior preserved.
	brandFilter, allBrands := permCtx.ResolveBrandFilter(permissionResource(req.Resource))
	if !allowed {
		c.JSON(http.StatusForbidden, gin.H{
			"error":   "forbidden_scope",
			"message": fmt.Sprintf("Quyền truy cập tài nguyên '%s' bị từ chối cho Agent hoặc khách hàng hiện tại.", req.Resource),
		})
		writeAuditLog(tenantID, permCtx, req.Resource, "none", productGroups, req.Search, http.StatusForbidden, 0, c.ClientIP())
		return
	}

	orderFilter := orderLookupFilter{CustomerCode: strings.TrimSpace(req.OrderCustomerCode)}
	if req.OrderStatusFilter != "" {
		if req.Resource != "orders" || req.OrderStatusFilter != orderStatusFilterNotDispatched ||
			strings.TrimSpace(req.Search) != "" || strings.TrimSpace(req.PartnerID) != "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_order_status_filter",
				"message": "Tra đơn chưa đi dùng status_filter=not_dispatched, có thể kèm customer_code và khoảng ngày tạo. Để trống search và partner_id."})
			return
		}
		orderFilter.NotDispatched = true
	}
	if req.FromDate != nil || req.ToDate != nil {
		var from, to string
		if req.FromDate != nil {
			from = *req.FromDate
		}
		if req.ToDate != nil {
			to = *req.ToDate
		}
		orderFilter.Dates, err = parseOrderLookupRange(from, to)
		if req.Resource != "orders" || err != nil || orderFilter.Dates.From.IsZero() {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_order_date_range",
				"message": "Tra đơn theo ngày cần đủ from_date và to_date hợp lệ (YYYY-MM-DD), theo thứ tự và tối đa 31 ngày mỗi lần."})
			return
		}
	}

	// ── 5. Apply Rate Limiting per-group ──────────────────────────────────
	if permCtx.AgentType != "private" && len(permCtx.Groups) > 0 {
		var exceededGroup string
		for _, grp := range permCtx.Groups {
			var exceeded bool
			var err error
			if isAgentConsoleERPTurn(permCtx) {
				exceeded, err = agentConsoleERPGroupLimitReached(c.Request.Context(), tenantID, grp.GroupID)
			} else {
				exceeded, err = checkAndIncrementRateLimit(tenantID, grp.GroupID, grp.GroupName)
			}
			if err != nil {
				log.Printf("[erp_query] error checking rate limit: %v", err)
			}
			if exceeded {
				exceededGroup = grp.GroupName
				break
			}
		}
		if exceededGroup != "" {
			c.JSON(http.StatusTooManyRequests, gin.H{
				"error":   "rate_limit_exceeded",
				"message": fmt.Sprintf("Nhóm '%s' đã vượt quá giới hạn lượt truy cập ERP trong ngày.", exceededGroup),
			})
			writeAuditLog(tenantID, permCtx, req.Resource, scopeType, productGroups, req.Search, http.StatusTooManyRequests, 0, c.ClientIP())
			return
		}
	}

	// ── 6. Products are served from local cache only ──────────────────────
	if req.Resource == "products" {
		// Exact-match path: agent already resolved a specific web name from
		// the disambiguation history and is asking the backend NOT to push
		// the option list again (which would loop on prefix-overlapping web
		// names like "FF901" vs "FF901 Carbon").
		if req.ExactWebName && strings.TrimSpace(req.Search) != "" {
			search := strings.TrimSpace(req.Search)
			cachedData, err := searchProductsByExactWebNameFromCache(c.Request.Context(), tenantID, search, exactWebNameLineRowCap, engine.ExcludeDKCopies)
			if err != nil {
				log.Printf("[erp_query] exact web-name search error: %v", err)
				c.JSON(http.StatusInternalServerError, gin.H{
					"error":   "product_cache_error",
					"message": fmt.Sprintf("Không thể lấy dữ liệu sản phẩm từ cache: %s", err.Error()),
				})
				writeAuditLog(tenantID, permCtx, req.Resource, scopeType, productGroups, search, http.StatusInternalServerError, 0, c.ClientIP())
				return
			}
			if cachedData == nil {
				cachedData = []map[string]interface{}{}
			}

			if len(cachedData) >= exactWebNameLineRowCap {
				log.Printf("[erp_query] exact web-name %q hit the %d-row cap; price range may be partial", search, exactWebNameLineRowCap)
			}
			filteredCached, slim := priceExactWebLine(c.Request.Context(), cachedData, productGroups, brandFilter, allBrands)
			if isVariantPriceIntent(req.Intent, req.Color, req.Size, req.Brand) {
				// A locked line remains exact even when the call also carries
				// attributes. A match on a sibling cannot supply its price.
				variants := slimVariantsForLLM(filterVariantsByAttributes(filteredCached, req.Color, req.Size, req.Brand))
				response := gin.H{
					"status": "success", "resource": "product_variants", "source": "astradb_cache_exact_web",
					"pivoted_from": "products", "data": variants, "count": len(variants),
					"parent_codes": collectParentCodesFromProducts(filteredCached),
				}
				if len(variants) == 0 {
					response["available_colors"], response["available_sizes"], response["available_brands"] = collectAvailableAttributes(filteredCached)
				}
				writeAuditLog(tenantID, permCtx, "product_variants", scopeType, productGroups, search, http.StatusOK, len(variants), c.ClientIP())
				c.JSON(http.StatusOK, response)
				return
			}

			// The debug push gets only rows the caller may see, capped at the
			// caller's limit: the read above takes the whole line for pricing.
			if os.Getenv("DEBUG_PUSH_FALLBACK_TO_ZALO") == "true" {
				debugRows := filteredCached
				if len(debugRows) > req.Limit {
					debugRows = debugRows[:req.Limit]
				}
				go func(s string, payload []map[string]interface{}) {
					ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
					defer cancel()
					pushFallbackPayloadToZaloOA(ctx, tenantID, "exact_web", s, payload, permCtx)
				}(search, debugRows)
			}
			// Surface the line's parent SKU(s) so the agent can chain to
			// product_variants. slimProductsForLLM collapses by web name and drops
			// ma_cha, but the STOCK-pick continuation (system prompt "KHÓA ĐÚNG
			// DÒNG ĐÃ CHỌN") needs parent_codes[0] from THIS exact-web response to
			// resolve a variant under the chosen line. Without it the agent has no
			// parent_code after a deterministic numeric pick (the disambiguation
			// web-groups response it would otherwise read is now intercepted by the
			// worker), so the variant lookup dead-ends at count=0. Mirror the
			// web-groups payload's parent_codes shape.
			parentCodes := collectParentCodesFromProducts(filteredCached)
			writeAuditLog(tenantID, permCtx, req.Resource, scopeType, productGroups, search, http.StatusOK, len(slim), c.ClientIP())
			c.JSON(http.StatusOK, gin.H{
				"status":       "success",
				"data":         slim,
				"parent_codes": parentCodes,
				"source":       "astradb_cache_exact_web",
				"resource":     req.Resource,
				"count":        len(slim),
			})
			return
		}

		// Resolve product rows via B-driven flow:
		//   - B (searchProductWebGroupsFromCache) probes via LIKE web/ten
		//   - >1 group → disambiguation list, return
		//   - 1 group  → use B's ma_cha directly, no re-LIKE, no LLM
		//   - 0 group  → LLM fuzzy (name-aware, see engine.MatchProductCodeWithLLM)
		// Empty search → return empty + source=empty_search_use_knowledge so
		// the agent falls back to the knowledge base (no catalog dump).
		var cachedData []map[string]interface{}
		// resolvedParent is the single product line (ma_cha) this search pinned
		// down — set by the LIKE single-group path or the fuzzy fallback. It
		// feeds the variant price-pivot below (shouldPivotToVariant).
		var resolvedParent string
		// lineWebName is set when the keyword matched exactly one web line;
		// that line is then priced like the exact web-name path.
		var lineWebName string
		search := strings.TrimSpace(req.Search)

		if search != "" {
			webGroups, err := searchProductWebGroupsFromCache(c.Request.Context(), tenantID, req.Search, productGroups, brandFilter, allBrands)
			if err != nil {
				log.Printf("[erp_query] product web-group search error: %v", err)
				webGroups = nil
			}

			if len(webGroups) > 1 {
				// A variant-specific PRICE question ("FF901 Nardo grey XL giá bao
				// nhiêu") whose keyword LIKE-collides into several lines must not be
				// dropped into the disambiguation list: the pick path loses the
				// color/size and only ever returns a family price_range, trapping the
				// customer in a loop. Resolve the exact SKU across the colliding lines
				// first; answer directly when exactly one line carries that variant.
				// Stock/vague questions (isVariantPriceIntent=false) skip this and
				// disambiguate as before.
				if isVariantPriceIntent(req.Intent, req.Color, req.Size, req.Brand) {
					if vResp, ok := pivotVariantAcrossGroups(c.Request.Context(), tenantID, webGroups, req.Color, req.Size, req.Brand, req.Limit, productGroups, brandFilter, allBrands); ok {
						cnt, _ := vResp["count"].(int)
						writeAuditLog(tenantID, permCtx, "product_variants", scopeType, productGroups, req.Search, http.StatusOK, cnt, c.ClientIP())
						c.JSON(http.StatusOK, vResp)
						return
					}
				}

				groupPayloads := make([]map[string]interface{}, 0, len(webGroups))
				webNames := make([]string, 0, len(webGroups))
				allExactWebNames := true
				for _, g := range webGroups {
					webNames = append(webNames, g.WebName)
					allExactWebNames = allExactWebNames && !g.IsFallback
					groupPayloads = append(groupPayloads, map[string]interface{}{
						"web_name":     g.WebName,
						"parent_codes": g.ParentCodes,
						// variant_count = số biến thể (màu×size) thuộc dòng này, KHÔNG phải tồn kho.
						// Đổi tên từ "count" để LLM không nhầm với SL tồn khi đọc danh sách disambiguation.
						"variant_count": g.Count,
						"is_fallback":   g.IsFallback,
					})
				}

				if os.Getenv("DEBUG_PUSH_FALLBACK_TO_ZALO") == "true" {
					go func(search string, payload []map[string]interface{}) {
						ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
						defer cancel()
						pushFallbackPayloadToZaloOA(ctx, tenantID, "raw_like_groups", search, payload, permCtx)
					}(req.Search, groupPayloads)
				}

				buttons := engine.BuildStockPickPendingButtons(webNames, req.Intent)
				if !permCtx.PersonalZalo {
					buttons = engine.BuildProductVariantLineChoices(webNames, req.Intent, req.Color, req.Size, req.Brand)
				}
				if permCtx.PersonalZalo {
					inventoryAllowed, _, _ := permCtx.IsResourceAllowed("inventory")
					if allExactWebNames && inventoryAllowed && permCtx.ToolAllowed("inventory_by_line") &&
						strings.EqualFold(strings.TrimSpace(req.Intent), engine.StockPickIntentStock) && !hasVariantAttribute(req.Color, req.Size, req.Brand) {
						recordPersonalZaloStockMenu(c.Request.Context(), permCtx, buttons)
					}
				} else {
					// Keep the order shown by the agent for the OA worker's numeric pick.
					storePendingDisambiguationOptions(c.Request.Context(), tenantID, permCtx, buttons)
				}

				writeAuditLog(tenantID, permCtx, req.Resource, scopeType, productGroups, req.Search, http.StatusOK, len(groupPayloads), c.ClientIP())
				c.JSON(http.StatusOK, gin.H{
					"status":   "success",
					"data":     groupPayloads,
					"source":   "astradb_cache_web_groups",
					"resource": req.Resource,
					"count":    len(groupPayloads),
				})
				return
			}

			if len(webGroups) == 1 && len(webGroups[0].ParentCodes) > 0 {
				// B already pinpointed the parent SKU(s). Pull rows directly.
				if len(webGroups[0].ParentCodes) == 1 {
					resolvedParent = webGroups[0].ParentCodes[0]
				}
				if !webGroups[0].IsFallback {
					// One web line matched: read and price exactly that line, the
					// same way the exact web-name path does, so "ff399" and
					// "LS2 FF399" can never quote different prices (a parent can
					// also carry other web lines, which must not widen the range).
					lineWebName = webGroups[0].WebName
					rows, fetchErr := searchProductsByExactWebNameFromCache(c.Request.Context(), tenantID, lineWebName, exactWebNameLineRowCap, engine.ExcludeDKCopies)
					if fetchErr != nil {
						log.Printf("[erp_query] fetch by web name=%s failed: %v", lineWebName, fetchErr)
					}
					cachedData = rows
				}
				// The grouped name is trimmed; if the stored name is not, the exact
				// read finds nothing. Fall back to the line's parent codes.
				if len(cachedData) == 0 {
					lineWebName = ""
					for _, pc := range webGroups[0].ParentCodes {
						rows, fetchErr := getProductsByMaChaFromCache(c.Request.Context(), tenantID, pc, engine.ExcludeDKCopies)
						if fetchErr != nil {
							log.Printf("[erp_query] fetch by ma_cha=%s failed: %v", pc, fetchErr)
							continue
						}
						cachedData = append(cachedData, rows...)
					}
				}
			} else if !hasRomanProductEdition(search) {
				// B proved LIKE returns nothing. Resolve the product *family*
				// (ma_cha) via embedding fuzzy first (cheaper + robust against
				// name variations); fall back to the LLM-list matcher when
				// disabled, unavailable, or below the similarity threshold.
				//
				// products intentionally resolves at the FAMILY level only and
				// returns every variant so price_range covers the whole line.
				// Pinpointing one SKU from a color/size query (e.g. "FF800 trắng
				// L") is the job of the product_variants resource (erp_variants.go),
				// where the agent routes SPECIFIC-VARIANT intent. Keeping pinpoint
				// out of products avoids a duplicate hybrid-search engine and a
				// second Astra round trip when a color/size query lands here.
				// Resolve the family code via the shared embedding→LLM matcher
				// (resolveMaChaFuzzy). The same helper backs the inventory
				// web-name fallback, so both resources resolve identically and a
				// single env toggle (ERP_EMBEDDING_FUZZY_ENABLED) governs both.
				// This fuzzy step resolves the family code only — it does NOT pinpoint
				// a SKU. For a vague/stock query the family price_range is the answer;
				// for a variant PRICE query the pivot below (shouldPivotToVariant) takes
				// resolvedParent and re-resolves the exact SKU via product_variants.
				_, matchedMaCha, _ := resolveMaChaFuzzy(c.Request.Context(), tenantID, req.Search, engine.ExcludeDKCopies)
				// The embedding index may still point at a "_DK" copy line.
				matchedMaCha = engine.RealParentOf(matchedMaCha)
				if matchedMaCha != "" {
					resolvedParent = matchedMaCha
					rows, fetchErr := getProductsByMaChaFromCache(c.Request.Context(), tenantID, matchedMaCha, engine.ExcludeDKCopies)
					if fetchErr != nil {
						log.Printf("[erp_query] fetch by ma_cha=%s failed: %v", matchedMaCha, fetchErr)
					} else {
						cachedData = rows
					}
				}
			}

			// Forcing function — a variant-specific PRICE question must not be
			// answered with a family price_range. Once products has pinned the line
			// (resolvedParent) and the agent already named a color/size, the agent
			// otherwise grabs the range and stops. The stock path never needs this:
			// products carries no stock, so a stock question is already forced on to
			// product_variants → inventory; only price questions terminate here, on a
			// range that looks like a finished answer (the FF901 "đen XL đơn giá"
			// bug). Re-resolve the exact SKU with the SAME engine the
			// product_variants resource uses, so both routes agree on price.
			if shouldPivotToVariant(req.Intent, req.Color, req.Size, req.Brand, resolvedParent) {
				// Stay on the matched web line: the parent may carry sibling
				// lines with the same colour/size.
				vResp, vErr := buildVariantResponse(c.Request.Context(), tenantID, resolvedParent, req.Color, req.Size, req.Brand, req.Limit, productGroups, brandFilter, allBrands, lineWebName, "")
				if vErr != nil {
					log.Printf("[erp_query] variant price-pivot from products failed parent=%s: %v", resolvedParent, vErr)
				} else if vResp != nil {
					cnt, _ := vResp["count"].(int)
					// Tag so the agent component renders this as a variant answer even
					// though the request resource was "products".
					vResp["pivoted_from"] = "products"
					writeAuditLog(tenantID, permCtx, "product_variants", scopeType, productGroups, req.Search, http.StatusOK, cnt, c.ClientIP())
					c.JSON(http.StatusOK, vResp)
					return
				}
			}
		} else {
			// Empty search → the agent provided no product keyword. Listing the
			// whole catalog is noisy and meaningless for a price/info question,
			// so return an empty result with a distinct source. The agent reads
			// this signal and falls back to the Astra DB Retrieval (knowledge
			// base) tool instead of dumping products.
			writeAuditLog(tenantID, permCtx, req.Resource, scopeType, productGroups, req.Search, http.StatusOK, 0, c.ClientIP())
			c.JSON(http.StatusOK, gin.H{
				"status":   "success",
				"data":     []map[string]interface{}{},
				"source":   "empty_search_use_knowledge",
				"resource": req.Resource,
				"count":    0,
				"message":  "No product keyword provided. Use the Astra DB Retrieval Tool (knowledge base) to answer this request instead of listing products.",
			})
			return
		}

		if cachedData == nil {
			cachedData = []map[string]interface{}{}
		}

		var filteredCached, slim []map[string]interface{}
		if lineWebName != "" {
			filteredCached, slim = priceExactWebLine(c.Request.Context(), cachedData, productGroups, brandFilter, allBrands)
		} else {
			filteredCached = withoutDKCopies(filterProductsByBrands(filterProductsByGroups(cachedData, productGroups), brandFilter, allBrands))
			filteredCached = enrichProductsWithPriceRanges(c.Request.Context(), filteredCached, productGroups, brandFilter, allBrands, func(ctx context.Context, maCha string) ([]map[string]interface{}, error) {
				return getProductsByMaChaFromCache(ctx, tenantID, maCha, engine.ExcludeDKCopies)
			})
			slim = slimProductsForLLM(filteredCached)
		}

		// Debug push: only rows the caller may see, capped at their limit.
		if os.Getenv("DEBUG_PUSH_FALLBACK_TO_ZALO") == "true" {
			debugRows := filteredCached
			if len(debugRows) > req.Limit {
				debugRows = debugRows[:req.Limit]
			}
			go func(search string, payload []map[string]interface{}) {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				pushFallbackPayloadToZaloOA(ctx, tenantID, "raw_like", search, payload, permCtx)
			}(req.Search, debugRows)
		}

		if os.Getenv("DEBUG_PUSH_FALLBACK_TO_ZALO") == "true" {
			go func(search string, payload []map[string]interface{}) {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				pushFallbackPayloadToZaloOA(ctx, tenantID, "slim", search, payload, permCtx)
			}(req.Search, slim)
		}

		// Surface the resolved line's parent SKU(s) so the agent can chain to
		// product_variants WITHOUT the customer having to re-pick a line. The
		// exact-web short-circuit above already returns parent_codes (erp.go:347);
		// the normal single-group/fuzzy path dropped them, leaving the agent with
		// no ma_cha after slimProductsForLLM collapses by web name — the root cause
		// of "chưa có mã cha để tách đúng biến thể". Mirror the same shape here.
		parentCodes := collectParentCodesFromProducts(filteredCached)
		writeAuditLog(tenantID, permCtx, req.Resource, scopeType, productGroups, req.Search, http.StatusOK, len(slim), c.ClientIP())
		c.JSON(http.StatusOK, gin.H{
			"status":       "success",
			"data":         slim,
			"parent_codes": parentCodes,
			"source":       "astradb_cache",
			"resource":     req.Resource,
			"count":        len(slim),
		})
		return
	}

	// ── 6b. product_variants — variant-level lookup with attribute filters ──
	// Used by the agent when the customer asks about a specific variant
	// ("FF901 đen bóng size L giá bao nhiêu?"). Returns concrete variant
	// SKUs + prices instead of an aggregated price_range.
	if req.Resource == "product_variants" {
		parentCode := strings.TrimSpace(req.ParentCode)
		if parentCode == "" {
			c.JSON(http.StatusBadRequest, gin.H{
				"error":   "missing_parent_code",
				"message": "product_variants yêu cầu parent_code (mã cha sản phẩm).",
			})
			writeAuditLog(tenantID, permCtx, req.Resource, scopeType, productGroups, req.Search, http.StatusBadRequest, 0, c.ClientIP())
			return
		}
		lineWebName, skuName := "", strings.TrimSpace(req.Search)
		if req.ExactWebName {
			lineWebName, skuName = skuName, ""
			if lineWebName == "" {
				c.JSON(http.StatusBadRequest, gin.H{
					"error":   "missing_exact_web_name",
					"message": "exact_web_name=true yêu cầu search là tên dòng web đã chọn.",
				})
				writeAuditLog(tenantID, permCtx, req.Resource, scopeType, productGroups, req.Search, http.StatusBadRequest, 0, c.ClientIP())
				return
			}
		}

		// Staff and their assistants name a line by one of its SKUs too.
		var staffSKU []map[string]interface{}
		unknownParent := false
		if permCtx.AgentType == agents.TierPrivate {
			var known bool
			parentCode, known, staffSKU, err = staffCatalog{tenantID, productGroups, brandFilter, allBrands}.parentOf(c.Request.Context(), parentCode)
			if err != nil {
				log.Printf("[erp_query] parent of %q not read: %v", req.ParentCode, err)
			}
			unknownParent = err == nil && !known
		}

		var response gin.H
		if len(staffSKU) > 0 && (!hasVariantAttribute(req.Color, req.Size, req.Brand) || getMapString(staffSKU[0], "MA_CHA", "ma_cha") == "") {
			slim := slimVariantsForLLM(staffSKU)
			response = gin.H{"status": "success", "data": slim, "source": "astradb_cache_variants", "resource": req.Resource, "parent_code": parentCode, "count": len(slim)}
		} else {
			response, err = buildVariantResponse(c.Request.Context(), tenantID, parentCode, req.Color, req.Size, req.Brand, req.Limit, productGroups, brandFilter, allBrands, lineWebName, skuName)
		}
		if err != nil {
			log.Printf("[erp_query] variant attribute search error: %v", err)
			c.JSON(http.StatusInternalServerError, gin.H{
				"error":   "variant_cache_error",
				"message": fmt.Sprintf("Không thể tra cứu variant từ cache: %s", err.Error()),
			})
			writeAuditLog(tenantID, permCtx, req.Resource, scopeType, productGroups, req.Search, http.StatusInternalServerError, 0, c.ClientIP())
			return
		}

		// Optional live-stock enrichment. The Agent (not the backend) decides this
		// via include_stock=true, so a "còn size nào / tồn các size" question can be
		// answered with one product_variants call returning every size + its stock.
		// Pure price/size listings leave the flag false and skip the ERP round trip.
		// Stock is live in Cloudify (not the product cache), so this needs ERP
		// credentials; when absent (dev/mock) we degrade to variants-without-stock.
		if req.IncludeStock {
			if inventoryAllowed, _, inventoryGroups := permCtx.IsResourceAllowed("inventory"); inventoryAllowed {
				if rows, ok := response["data"].([]map[string]interface{}); ok && len(rows) > 0 {
					inventoryBrands, allInventoryBrands := permCtx.ResolveBrandFilter("inventory")
					eligible := make([]map[string]interface{}, 0, len(rows))
					for _, row := range rows {
						sku := getMapString(row, "ma", "MA", "ma_hang")
						if sku == "" {
							continue
						}
						// The catalog row the variant came from decides its warehouse
						// permission. A lookup by name or model per SKU can miss and
						// silently drop the stock of some sizes.
						products, err := getProductByMaFromCache(c.Request.Context(), tenantID, sku)
						if err != nil || len(products) == 0 {
							log.Printf("[erp_query] variant stock skipped tenant=%s sku=%s: catalog row not read (error=%v)", tenantID, sku, err)
							continue
						}
						group := getMapString(products[0], "LIST_TEN_NHOM_VTHH", "list_ten_nhom_vthh")
						brand := getMapString(products[0], "NHAN_HIEU_NAME", "nhan_hieu_name")
						if engine.WarehouseProductAllowed(group, brand, inventoryGroups, inventoryBrands, allInventoryBrands) {
							eligible = append(eligible, row)
						}
					}
					if erpURL, erpDB, erpLogin, erpPassword, credErr := loadCloudifyCredentials(tenantID, cfg); credErr == nil && erpURL != "" && erpLogin != "" && erpPassword != "" && len(eligible) > 0 {
						stockClient := &pkg.CloudifyClient{BaseURL: erpURL, DB: erpDB, Login: erpLogin, Password: erpPassword}
						hideQty := hideStockQuantity(permCtx)
						enrichVariantRowsWithStockVisibility(c.Request.Context(), stockClient, tenantID, eligible, hideQty)
						response["stock_metric"] = "available"
						if hideQty {
							response["stock_visibility"] = "status_only"
						}
					} else if credErr != nil {
						log.Printf("[erp_query] include_stock skipped, credential error: %v", credErr)
					}
				}
			}
		}

		count, _ := response["count"].(int)
		writeAuditLog(tenantID, permCtx, req.Resource, scopeType, productGroups, parentCode, http.StatusOK, count, c.ClientIP())
		// On Zalo an empty result starts that channel's own way of handing over.
		if unknownParent && permCtx.AppChatTurnID != "" && count == 0 && !hasVariantChoices(response) {
			response = unknownParentResponse()
		}
		c.JSON(http.StatusOK, response)
		return
	}

	// ── 6. Load Cloudify credentials ──────────────────────────────────────
	erpURL, erpDB, erpLogin, erpPassword, credErr := loadCloudifyCredentials(tenantID, cfg)
	if credErr != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "credential_error", "message": credErr.Error()})
		return
	}

	client := &pkg.CloudifyClient{
		BaseURL:  erpURL,
		DB:       erpDB,
		Login:    erpLogin,
		Password: erpPassword,
	}
	if incomingStock {
		respondWithIncomingStock(c, client, permCtx, scopeType, productGroups, brandFilter, allBrands, incomingStockQuery{
			Search: req.Search, ByLine: req.ExactWebName, Color: req.Color, Size: req.Size,
			Mode: req.Mode, Category: req.Category, Days: req.Days, Brand: req.Brand,
		})
		return
	}

	if req.RequestedQuantity != nil {
		if req.Resource != "inventory" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_requested_quantity", "message": "requested_quantity chỉ dùng cho tra tồn kho."})
			return
		}
		if erpURL == "" || erpLogin == "" || erpPassword == "" {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "erp_credentials_missing"})
			return
		}
		respondWithRequestedStockQuantity(c, client, permCtx, scopeType, productGroups, brandFilter, allBrands, requestedStockQuery{
			Search:       req.Search,
			ExactSKU:     req.ExactSKU,
			ExactWebName: req.ExactWebName,
			Color:        req.Color,
			Size:         req.Size,
			Brand:        req.Brand,
			Quantity:     *req.RequestedQuantity,
		})
		return
	}

	// ── 7. Apply Scope Type Filters ───────────────────────────────────────
	partnerFilterID := req.PartnerID

	if permCtx.AgentType != "private" {
		// scope "own": mỗi group GMF đã được gán sẵn 1 mã khách hàng khớp với mã
		// trên Cloudify (worker ký vào permCtx.CustomerCode, tasks.go:565-567).
		// orders/debt lọc client-side bằng chính mã đó (orders: erp.go ~1974,
		// debt-own: erp.go ~2141) và KHÔNG dùng partner_id, nên không cần vòng
		// SearchPartners để xác thực mã nữa.
		if scopeType == "assigned" && !orderFilter.NotDispatched {
			var groupIDs []string
			for _, grp := range permCtx.Groups {
				groupIDs = append(groupIDs, grp.GroupID)
			}
			allowedCodes, err := resolveGroupCustomerCodes(tenantID, groupIDs)
			if err != nil {
				log.Printf("[erp_query] error resolving group customer codes: %v", err)
			}

			if req.Resource == "orders" || req.Resource == "debt" {
				if partnerFilterID == "" {
					c.JSON(http.StatusForbidden, gin.H{
						"error":   "forbidden_scope",
						"message": "Scope 'assigned' yêu cầu truyền partner_id cụ thể của khách hàng trong nhóm.",
					})
					writeAuditLog(tenantID, permCtx, req.Resource, scopeType, productGroups, req.Search, http.StatusForbidden, 0, c.ClientIP())
					return
				}
				ok, err := isPartnerInAllowedCodes(client, partnerFilterID, allowedCodes, erpURL == "")
				if err != nil || !ok {
					c.JSON(http.StatusForbidden, gin.H{
						"error":   "forbidden_scope",
						"message": "Bạn không có quyền truy cập dữ liệu của khách hàng này (ngoài nhóm được phân công).",
					})
					writeAuditLog(tenantID, permCtx, req.Resource, scopeType, productGroups, req.Search, http.StatusForbidden, 0, c.ClientIP())
					return
				}
			}
		}
	}

	if tool := c.GetString(erpMCPToolContextKey); tool != "" {
		if erpURL == "" || erpLogin == "" || erpPassword == "" {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "erp_credentials_missing"})
			return
		}
		if tool == "inventory_by_line" {
			respondWithWarehouseStock(c, client, permCtx, scopeType, productGroups, req.Search, warehouseByLine)
			return
		}
		if tool == "inventory_by_sku" {
			// A parent code (often identical to its first variant's SKU) asks for
			// the whole line, not one variant: sum every SKU under it unless the
			// agent also named a color/size/brand.
			code := strings.TrimSpace(req.Search)
			if code == "" {
				code = strings.TrimSpace(req.ParentCode)
			}
			if !hasVariantAttribute(req.Color, req.Size, req.Brand) && isParentProductCode(c.Request.Context(), tenantID, code, !req.ExactSKU) {
				respondWithWarehouseStock(c, client, permCtx, scopeType, productGroups, code, warehouseByParent)
				return
			}
			if req.ExactSKU {
				respondWithWarehouseStock(c, client, permCtx, scopeType, productGroups, req.Search, warehouseBySKU)
				return
			}
		}
	}

	// ── 8. If no credentials → fallback mock (dev only) ──────────────────
	if erpURL == "" || erpLogin == "" || erpPassword == "" {
		if permCtx.PersonalZalo || orderFilter.NotDispatched || isAgentConsoleERPTurn(permCtx) || permCtx.AppChatTurnID != "" {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "erp_credentials_missing"})
			return
		}
		var allowedGroups []string
		if permCtx.AgentType == "private" {
			allowedGroups = []string{}
		} else {
			allowedGroups = productGroups
		}
		respondWithMockDataV2(c, req.Resource, req.Search, req.Limit, allowedGroups, scopeType, permCtx.CustomerCode, tenantID, permCtx.Groups, permCtx.ZaloUserID, permCtx.AgentType, orderFilter)
		writeAuditLog(tenantID, permCtx, req.Resource, scopeType, productGroups, req.Search, http.StatusOK, 0, c.ClientIP())
		return
	}

	// ── 10. Execute live Cloudify call with filters ───────────────────────
	respondWithLiveDataV2(c, client, req.Resource, req.Search, req.ParentCode, partnerFilterID, req.Limit, productGroups, scopeType, tenantID, permCtx, req.ExactWebName, req.Color, req.Size, req.Brand, orderFilter)
}

// shouldPivotToVariant decides whether a products query must be re-resolved as a
// specific variant before answering. It fires only for a PRICE question
// (intent=price) that named a concrete attribute (color/size/brand) and resolved
// to exactly one parent line. This is the forcing function that keeps the price
// path symmetric with the stock path: a stock question can never terminate at
// products (no stock there, so the agent is already pushed to product_variants →
// inventory), but a price question otherwise stops at the family price_range and
// shows a wrong span like "11.9tr–12.9tr" for a question that named one SKU.
func shouldPivotToVariant(intent, color, size, brand, resolvedParent string) bool {
	if strings.TrimSpace(resolvedParent) == "" {
		return false
	}
	return isVariantPriceIntent(intent, color, size, brand)
}

// isVariantPriceIntent identifies prices requested by color, size or brand.
func isVariantPriceIntent(intent, color, size, brand string) bool {
	if !strings.EqualFold(strings.TrimSpace(intent), "price") {
		return false
	}
	return hasVariantAttribute(color, size, brand)
}

// pivotVariantAcrossGroups handles a variant-specific PRICE question whose
// keyword LIKE-collides into MULTIPLE product lines (e.g. "FF901" matches both
// "LS2 FF901" and "LS2 FF901 Carbon"). The plain disambiguation list is wrong
// here: it drops the color/size the customer gave, and the deterministic pick
// that follows only ever yields a family price_range — never the named variant —
// so the customer loops ("cho mình biết màu + size" ⇄ they already did). Instead,
// resolve the exact SKU under each colliding parent and, if EXACTLY ONE line
// carries the requested color/size, answer that variant's price directly.
//
// Returns (resp, true) only on a unique match. Zero matches (the attributes
// don't exist on any line) or more than one match (genuinely ambiguous — both
// lines have that variant) return (nil, false) so the caller falls back to the
// normal disambiguation list. Scanning is capped so a broad keyword can't fan
// out into an unbounded number of variant lookups before we just ask the user.
func pivotVariantAcrossGroups(ctx context.Context, tenantID string, groups []engine.WebGroupMatch, color, size, brand string, limit int, productGroups []string, allowedBrands []string, allBrands bool) (gin.H, bool) {
	return selectUniqueVariantMatch(groups, func(parentCode string) (gin.H, bool) {
		vResp, vErr := buildVariantResponse(ctx, tenantID, parentCode, color, size, brand, limit, productGroups, allowedBrands, allBrands, "", "")
		if vErr != nil {
			log.Printf("[erp_query] cross-group variant pivot parent=%s failed: %v", parentCode, vErr)
			return nil, false
		}
		if vResp == nil {
			return nil, false
		}
		cnt, _ := vResp["count"].(int)
		return vResp, cnt > 0
	})
}

// variantPivotMaxCandidates caps how many colliding parent lines a single PRICE
// pivot will scan. Beyond this the keyword is too broad to resolve confidently,
// so we hand off to the disambiguation list rather than fan out unbounded variant
// lookups.
const variantPivotMaxCandidates = 6

// selectUniqueVariantMatch walks the colliding product lines, resolving the
// requested variant under each parent via `resolve`, and returns a match ONLY
// when exactly one line carries it. resolve reports (payload, matched): a true
// `matched` means that parent has the color/size. Zero matches or a second match
// (ambiguous) yield (nil, false) so the caller disambiguates instead. Scanning
// stops once variantPivotMaxCandidates parents have been tried. The decision
// logic is isolated here (no DB) so the unique/ambiguous/none/cap branches are
// unit-testable independent of buildVariantResponse.
func selectUniqueVariantMatch(groups []engine.WebGroupMatch, resolve func(parentCode string) (gin.H, bool)) (gin.H, bool) {
	var matched gin.H
	tried := 0
	for _, g := range groups {
		for _, pc := range g.ParentCodes {
			if strings.TrimSpace(pc) == "" {
				continue
			}
			if tried >= variantPivotMaxCandidates {
				// Too many colliding lines to scan confidently → let the customer pick.
				return nil, false
			}
			tried++
			resp, ok := resolve(pc)
			if !ok {
				continue
			}
			if matched != nil {
				// A second line also carries this color/size → genuinely ambiguous.
				return nil, false
			}
			matched = resp
		}
	}
	if matched == nil {
		return nil, false
	}
	// Tag so the agent component renders this as a variant answer (exact price),
	// matching the single-line price-pivot below.
	matched["pivoted_from"] = "products"
	return matched, true
}

// buildVariantResponse resolves ONE specific variant (color/size/brand) under a
// parent line and returns the agent-facing payload: the concrete DON_GIA_BAN per
// matched SKU, or available_* candidate lists when nothing matches. It is the
// shared engine behind BOTH the product_variants resource and the products
// price-pivot (a variant-specific PRICE question that landed on products); both
// must resolve the SKU identically, so the logic lives in one place.
//
// Returns (nil, err) only when the initial cache lookup hard-fails; every
// downstream fallback tolerates its own errors by logging and pressing on.
//
// lineWebName, when set, keeps every read off sibling web lines of the parent
// (see webLineScope): cache reads are narrowed in SQL before LIMIT, and Astra
// hybrid hits from a sibling line are dropped so the bilingual fallback still
// runs.
// skuName limits results to matching SKU names under the supplied parent.
func buildVariantResponse(ctx context.Context, tenantID, parentCode, color, size, brand string, limit int, productGroups []string, allowedBrands []string, allBrands bool, lineWebName, skuName string) (gin.H, error) {
	var scopes []func(*gorm.DB) *gorm.DB
	if lineWebName != "" {
		scopes = append(scopes, webLineScope(lineWebName))
	}
	if skuName != "" {
		scopes = append(scopes, variantSKUNameScope(skuName))
	}
	// A "_DK" copy parent has no visible variants; read its real line.
	parentCode = engine.RealParentOf(parentCode)
	variants, err := searchVariantsByAttributes(ctx, tenantID, parentCode, color, size, brand, limit, scopes...)
	if err != nil {
		return nil, err
	}

	filtered := withoutDKCopies(filterProductsByBrands(filterProductsByGroups(variants, productGroups), allowedBrands, allBrands))
	slim := slimVariantsForLLM(filtered)

	response := gin.H{
		"status":      "success",
		"data":        slim,
		"source":      "astradb_cache_variants",
		"resource":    "product_variants",
		"parent_code": parentCode,
		"count":       len(slim),
	}

	// (0a) Parent resolution. The agent passes a human model code ("FF901") as
	//      parent_code, but the cache/Astra key it on the internal parent SKU
	//      (ma_cha, e.g. "SP458484"). The Step-1 exact `ma_cha = parent_code`
	//      filter therefore returns zero for the normal case. When that happens,
	//      resolve the model code to its real ma_cha via the Astra hybrid label
	//      search and retry the exact attribute lookup against the resolved
	//      parent. effectiveParent is then used by every fallback below.
	effectiveParent := parentCode
	// A legitimate specific-variant call always carries at least one attribute
	// (color/size/brand). When the parent_code does not exact-match a ma_cha AND
	// no attribute is given, embedding parent-resolution has only the bare code
	// to go on and can misfire (a hallucinated "LS2-FF901" resolves to an
	// unrelated accessory whose label contains "FF901"). Skip resolution in that
	// case so the response stays empty (count=0) and the caller re-evaluates.
	if skuName == "" && len(slim) == 0 && hasVariantAttribute(color, size, brand) {
		if resolved := engine.RealParentOf(resolveParentMaCha(ctx, tenantID, parentCode, brand)); resolved != "" && !strings.EqualFold(resolved, parentCode) {
			effectiveParent = resolved
			resolvedVariants, resolvedErr := searchVariantsByAttributes(ctx, tenantID, effectiveParent, color, size, brand, limit, scopes...)
			if resolvedErr != nil {
				log.Printf("[erp_query] variant search after parent resolve error: %v", resolvedErr)
			} else {
				resolvedSlim := slimVariantsForLLM(withoutDKCopies(filterProductsByBrands(filterProductsByGroups(resolvedVariants, productGroups), allowedBrands, allBrands)))
				if len(resolvedSlim) > 0 {
					slim = resolvedSlim
					response["resolved_parent"] = resolved
					response["data"] = resolvedSlim
					response["count"] = len(resolvedSlim)
					response["source"] = "astradb_cache_variants_resolved"
				}
			}
		}
	}

	// (0) Astra hybrid (BM25 lexical + vector) scoped to this parent, tried
	//     BEFORE the bilingual/available_* fallback. The MySQL match above uses
	//     exact size equality + substring colour, which misses "Size L"/"L (40)"
	//     storage and EN/VI colour spelling ("trắng" vs stored "Gloss White").
	//     The hybrid index ("FF901 — Gloss White — L") handles both.
	if skuName == "" && len(slim) == 0 && hasVariantAttribute(color, size, brand) {
		if hybridRows := hybridMatchVariant(ctx, tenantID, parentCode, effectiveParent, color, size, brand); len(hybridRows) > 0 {
			visible := func(rows []map[string]interface{}) []map[string]interface{} {
				return rowsOfWebLine(withoutDKCopies(filterProductsByBrands(filterProductsByGroups(rows, productGroups), allowedBrands, allBrands)), lineWebName)
			}
			hybridRows = visible(hybridRows)
			if len(hybridRows) > 0 && strings.TrimSpace(color) != "" && strings.TrimSpace(size) == "" {
				hybridRows = visible(everySizeOf(ctx, tenantID, hybridRows, limit))
			}
			hybridSlim := slimVariantsForLLM(hybridRows)
			if len(hybridSlim) > 0 {
				slim = hybridSlim
				response["data"] = hybridSlim
				response["count"] = len(hybridSlim)
				response["source"] = "astradb_hybrid_variants"
				log.Printf("[erp_query] variant hybrid matched parent=%s color=%q size=%q brand=%q → %d SKU",
					parentCode, color, size, brand, len(hybridSlim))
			}
		}
	}

	// Zero-result fallback. Two passes:
	//  (1) Bilingual fuzzy match — the cache may store "Gloss Black" while the
	//      customer typed "đen bóng". Resolve against the parent's actual stored
	//      values and retry once.
	//  (2) If still zero, surface available_* lists so the agent can ask the
	//      customer to pick a real combination.
	if len(slim) == 0 && (strings.TrimSpace(color) != "" || strings.TrimSpace(size) != "" || strings.TrimSpace(brand) != "") {
		allVariants, allErr := getProductsByMaChaFromCache(ctx, tenantID, effectiveParent, append([]func(*gorm.DB) *gorm.DB{engine.ExcludeDKCopies}, scopes...)...)
		if allErr != nil {
			log.Printf("[erp_query] variant fallback lookup error: %v", allErr)
		} else {
			allowed := withoutDKCopies(filterProductsByBrands(filterProductsByGroups(allVariants, productGroups), allowedBrands, allBrands))
			if len(allowed) > 0 && effectiveParent != parentCode {
				response["resolved_parent"] = effectiveParent
			}
			availColors, availSizes, availBrands := collectAvailableAttributes(allowed)

			matchedColor, matchedSize, matchedBrand, matchErr := fuzzyMatchAttributesWithLLM(
				ctx, tenantID,
				color, size, brand,
				availColors, availSizes, availBrands,
			)
			if matchErr != nil {
				log.Printf("[erp_query] bilingual attribute match failed: %v", matchErr)
			}
			// A size the asker left open is not a filter, even when the model
			// fills one in: it would hide the other sizes of the colour.
			if strings.TrimSpace(size) == "" {
				matchedSize = ""
			}

			// Only retry if the LLM moved at least one filter to a value
			// different from what we already tried (otherwise we'd loop).
			movedColor := matchedColor != "" && !strings.EqualFold(matchedColor, strings.TrimSpace(color))
			movedSize := matchedSize != "" && !strings.EqualFold(matchedSize, strings.TrimSpace(size))
			movedBrand := matchedBrand != "" && !strings.EqualFold(matchedBrand, strings.TrimSpace(brand))

			if movedColor || movedSize || movedBrand {
				retryColor := matchedColor
				if retryColor == "" {
					retryColor = color
				}
				retrySize := matchedSize
				if retrySize == "" {
					retrySize = size
				}
				retryBrand := matchedBrand
				if retryBrand == "" {
					retryBrand = brand
				}

				retryVariants, retryErr := searchVariantsByAttributes(ctx, tenantID, effectiveParent, retryColor, retrySize, retryBrand, limit, scopes...)
				if retryErr != nil {
					log.Printf("[erp_query] variant retry after bilingual match error: %v", retryErr)
				} else {
					retryFiltered := withoutDKCopies(filterProductsByBrands(filterProductsByGroups(retryVariants, productGroups), allowedBrands, allBrands))
					retrySlim := slimVariantsForLLM(retryFiltered)
					if len(retrySlim) > 0 {
						slim = retrySlim
						response["data"] = retrySlim
						response["count"] = len(retrySlim)
						response["bilingual_match"] = gin.H{
							"color": retryColor,
							"size":  retrySize,
							"brand": retryBrand,
						}
						log.Printf("[erp_query] bilingual match resolved parent=%s color=%q→%q size=%q→%q brand=%q→%q",
							parentCode, color, retryColor, size, retrySize, brand, retryBrand)
					}
				}
			}

			// Still zero after bilingual retry → surface the candidate set.
			if len(slim) == 0 {
				response["available_colors"] = availColors
				response["available_sizes"] = availSizes
				response["available_brands"] = availBrands
				response["message"] = "Không có variant khớp màu/size yêu cầu (kể cả sau khi thử map song ngữ). Tham khảo các tuỳ chọn có sẵn ở available_colors / available_sizes / available_brands."
			}
		}
	}

	return response, nil
}

// ---------------------------------------------------------------------------
// resolveAgentType — identifies public vs private from token
// ---------------------------------------------------------------------------

func resolveAgentType(tenantID, token string) string {
	// New split tokens (public / private)
	for _, agentType := range []string{"public", "private"} {
		key := "ai_agent_erp_token_" + agentType
		var setting models.AppSetting
		if err := db.DB.Where("tenant_id = ? AND setting_key = ?", tenantID, key).First(&setting).Error; err == nil {
			if subtle.ConstantTimeCompare([]byte(setting.ValuePlain), []byte(token)) == 1 {
				return agentType
			}
		}
	}

	// Legacy: single token (treated as private)
	var legacy models.AppSetting
	if err := db.DB.Where("tenant_id = ? AND setting_key = 'ai_agent_erp_token'", tenantID).First(&legacy).Error; err == nil {
		if subtle.ConstantTimeCompare([]byte(legacy.ValuePlain), []byte(token)) == 1 {
			return "private"
		}
	}

	return ""
}

// ---------------------------------------------------------------------------
// isERPActive — checks per-agent-type active flag
// ---------------------------------------------------------------------------

func isERPActive(tenantID, agentType string) bool {
	settings, err := loadPersonalZaloChatbotSettings(context.Background(), tenantID, erpActivationKeys...)
	return err == nil && erpActiveForRole(settings, agentType)
}

var erpActivationKeys = []string{"erp_private_active", "erp_integration_active", "erp_api_url"}

func erpActiveForRole(settings map[string]models.AppSetting, agentType string) bool {
	switch agentType {
	case "private":
		if flag, ok := settings["erp_private_active"]; ok {
			return flag.ValuePlain == "true"
		}
	case "public":
		// Public resource permissions belong to CRM groups.
	default:
		return false
	}
	if flag, ok := settings["erp_integration_active"]; ok {
		return flag.ValuePlain == "true"
	}
	return strings.TrimSpace(settings["erp_api_url"].ValuePlain) != ""
}

// ---------------------------------------------------------------------------
// isResourcePermitted — checks ERPEndpoint table for customer's GMF groups
// ---------------------------------------------------------------------------

func isResourcePermitted(tenantID, agentType, resource, zaloUserID string) bool {
	if agentType == "private" {
		return true
	}

	if zaloUserID == "" {
		return false
	}

	// 1. Find ZaloCustomer
	var customer models.ZaloCustomer
	if err := db.DB.Where("tenant_id = ? AND zalo_user_id = ? AND status = ?", tenantID, zaloUserID, "approved").First(&customer).Error; err != nil {
		return false
	}

	// 2. Find groups that customer belongs to
	var groupIDs []string
	db.DB.Table("crm_group_customers").Where("zalo_customer_id = ? AND group_id IN (?)", customer.ID, db.ActiveCRMGroupIDs()).Pluck("group_id", &groupIDs)
	if len(groupIDs) == 0 {
		return false
	}

	// 3. Check if any group has this resource enabled
	var count int64
	db.DB.Model(&models.ERPEndpoint{}).
		Where("tenant_id = ? AND group_id IN (?) AND resource = ? AND is_enabled = ?", tenantID, groupIDs, resource, true).
		Count(&count)

	return count > 0
}

// ---------------------------------------------------------------------------
// loadCloudifyCredentials — reads ERP connection config from app_settings
// ---------------------------------------------------------------------------

func loadCloudifyCredentials(tenantID string, cfg *config.Config) (erpURL, erpDB, erpLogin, erpPassword string, err error) {
	settings := map[string]*string{
		"erp_api_url":      &erpURL,
		"erp_api_db":       &erpDB,
		"erp_api_username": &erpLogin,
	}
	for key, dst := range settings {
		var s models.AppSetting
		if e := db.DB.Where("tenant_id = ? AND setting_key = ?", tenantID, key).First(&s).Error; e == nil {
			*dst = strings.TrimSpace(s.ValuePlain)
		}
	}

	// Password is encrypted
	var pwSetting models.AppSetting
	if e := db.DB.Where("tenant_id = ? AND setting_key = 'erp_api_password'", tenantID).First(&pwSetting).Error; e == nil {
		if len(pwSetting.ValueEncrypted) > 0 {
			decrypted, decErr := pkg.Decrypt(pwSetting.ValueEncrypted, cfg.EncryptionKey)
			if decErr != nil {
				err = fmt.Errorf("decrypt ERP password: %w", decErr)
				return
			}
			erpPassword = string(decrypted)
		} else {
			erpPassword = pwSetting.ValuePlain
		}
	}

	return
}

// ---------------------------------------------------------------------------
// loadAllowedGroupsForCustomer — for mock data fallback filtering based on GMF groups
// ---------------------------------------------------------------------------

func loadAllowedGroupsForCustomer(tenantID, zaloUserID, resource string) []string {
	var groups []string
	if zaloUserID == "" {
		return groups
	}

	// 1. Find ZaloCustomer
	var customer models.ZaloCustomer
	if err := db.DB.Where("tenant_id = ? AND zalo_user_id = ? AND status = ?", tenantID, zaloUserID, "approved").First(&customer).Error; err != nil {
		return groups
	}

	// 2. Find groups that customer belongs to
	var groupIDs []string
	db.DB.Table("crm_group_customers").Where("zalo_customer_id = ? AND group_id IN (?)", customer.ID, db.ActiveCRMGroupIDs()).Pluck("group_id", &groupIDs)
	if len(groupIDs) == 0 {
		return groups
	}

	// 3. Load enabled endpoints
	var endpoints []models.ERPEndpoint
	db.DB.Where("tenant_id = ? AND group_id IN (?) AND resource = ? AND is_enabled = ?", tenantID, groupIDs, resource, true).Find(&endpoints)

	var rawGroups []string
	for _, ep := range endpoints {
		if ep.ProductGroups != "" {
			rawGroups = append(rawGroups, ep.ProductGroups)
		}
	}

	for _, raw := range rawGroups {
		for _, g := range strings.Split(raw, ",") {
			if t := strings.TrimSpace(g); t != "" {
				groups = append(groups, strings.ToLower(t))
			}
		}
	}
	return groups
}

func isFullName(search string) bool {
	search = strings.TrimSpace(search)
	if search == "" {
		return false
	}
	return strings.Contains(search, " ")
}

// searchProductsFromCache — queries the local MySQL product cache
// (models.CachedProduct, which mirrors the Astra-synced catalog). No vector
// search here; it resolves a search string as follows:
//  1. Full name (contains a space) → LLM fuzzy match to a ma_cha, fetch that group.
//  2. Otherwise → SQL LIKE in two passes: ten_dong_bo_web, then ten.
//  3. Still empty (and search != "") → LLM fuzzy match as a fallback.
//
// Empty search lists all rows up to limit. Embedding/vector fuzzy lives in the
// ERPQuery products orchestration (FuzzyMatchProductWithEmbedding), not here.
// ---------------------------------------------------------------------------
func searchProductsFromCache(ctx context.Context, tenantID, search string, limit int) ([]map[string]interface{}, error) {
	var products []models.CachedProduct
	var err error

	// 1. If it's a full name, attempt LLM fuzzy matching immediately
	if isFullName(search) {
		matchedMaCha, llmErr := engine.MatchProductCodeWithLLM(ctx, tenantID, search)
		if llmErr == nil && matchedMaCha != "" {
			log.Printf("[handler] Direct LLM fuzzy matched full name '%s' to ma_cha '%s'", search, matchedMaCha)
			err = db.DB.WithContext(ctx).
				Where("tenant_id = ? AND ma_cha = ?", tenantID, matchedMaCha).
				Limit(limit).
				Find(&products).Error
		}
	}

	// 2. If not a full name or fuzzy matched returned no products, run SQL LIKE
	//    in two passes: ten_dong_bo_web first, ten as fallback. Drop legacy
	//    ma/ma_cha LIKE — those keywords are resolved by the LLM fallback below.
	if len(products) == 0 {
		likePattern := "%" + search + "%"

		err = db.DB.WithContext(ctx).
			Where("tenant_id = ? AND ten_dong_bo_web LIKE ?", tenantID, likePattern).
			Limit(limit).
			Find(&products).Error
		if err != nil {
			return nil, fmt.Errorf("local MySQL cache web-name query failed: %w", err)
		}

		if len(products) == 0 {
			err = db.DB.WithContext(ctx).
				Where("tenant_id = ? AND ten LIKE ?", tenantID, likePattern).
				Limit(limit).
				Find(&products).Error
			if err != nil {
				return nil, fmt.Errorf("local MySQL cache ten query failed: %w", err)
			}
		}

		// Fallback to LLM fuzzy matching if both LIKE passes returned no results
		if len(products) == 0 && search != "" {
			matchedMaCha, llmErr := engine.MatchProductCodeWithLLM(ctx, tenantID, search)
			if llmErr != nil {
				log.Printf("[handler] LLM fuzzy matching failed for keyword '%s': %v", search, llmErr)
			} else if matchedMaCha != "" {
				log.Printf("[handler] LLM fuzzy matched keyword '%s' to ma_cha '%s'", search, matchedMaCha)
				// Query again using the matched parent product code
				err = db.DB.WithContext(ctx).
					Where("tenant_id = ? AND ma_cha = ?", tenantID, matchedMaCha).
					Limit(limit).
					Find(&products).Error
				if err != nil {
					return nil, fmt.Errorf("local MySQL cache query (LLM fallback) failed: %w", err)
				}
			}
		}
	}

	var results []map[string]interface{}
	for _, p := range products {
		results = append(results, mapCachedProductToAPIResponse(map[string]interface{}{
			"MA":                 p.MA,
			"ma":                 p.MA,
			"code":               p.MA,
			"ma_hang":            p.MA,
			"product_code":       p.MA,
			"TEN_DONG_BO_WEB":    p.TEN_DONG_BO_WEB,
			"TEN":                p.TEN,
			"ten":                p.TEN,
			"ten_hang":           p.TEN,
			"THUOC_TINH_1":       p.THUOC_TINH_1,
			"THUOC_TINH_2":       p.THUOC_TINH_2,
			"DON_GIA_BAN":        p.DON_GIA_BAN,
			"LINK_ANH":           p.LINK_ANH,
			"NHAN_HIEU_NAME":     p.NHAN_HIEU_NAME,
			"LIST_TEN_NHOM_VTHH": p.LIST_TEN_NHOM_VTHH,
			"KHO":                p.KHO,
			"MA_CHA":             p.MA_CHA,
			"ma_cha":             p.MA_CHA,
			"DVT":                p.DVT,
		}))
	}

	return results, nil
}

// webLineScope keeps a parent's SKUs on one web line, plus its SKUs whose
// web name is not synced yet (blank), which belong to no sibling line.
func webLineScope(lineWebName string) func(*gorm.DB) *gorm.DB {
	return func(tx *gorm.DB) *gorm.DB {
		return tx.Where("(ten_dong_bo_web = ? OR TRIM(COALESCE(ten_dong_bo_web, '')) = '')", lineWebName)
	}
}

// rowsOfWebLine is webLineScope for rows already read: it keeps rows on
// lineWebName or with a blank web name. An empty lineWebName keeps every row.
func rowsOfWebLine(rows []map[string]interface{}, lineWebName string) []map[string]interface{} {
	if lineWebName == "" {
		return rows
	}
	kept := make([]map[string]interface{}, 0, len(rows))
	for _, r := range rows {
		if name := getMapString(r, "TEN_DONG_BO_WEB", "ten_dong_bo_web"); name == lineWebName || strings.TrimSpace(name) == "" {
			kept = append(kept, r)
		}
	}
	return kept
}

// withoutDKCopies drops ERP "_DK" copy rows (engine.IsDKCopy) from rows the
// bot shows as a catalog: prices, colour/size lists, search results. Stock
// sums read the cache directly and keep them, since they hold real stock.
func withoutDKCopies(rows []map[string]interface{}) []map[string]interface{} {
	kept := make([]map[string]interface{}, 0, len(rows))
	for _, r := range rows {
		if engine.IsDKCopy(getMapString(r, "MA", "ma", "ma_hang"), getMapString(r, "MA_CHA", "ma_cha")) {
			continue
		}
		kept = append(kept, r)
	}
	return kept
}

// exactWebNameLineRowCap bounds the products exact web-name read, which must
// see every row of the line to price it. A line has at most a few hundred
// rows (LS2 FF399: 74 across two parent codes).
const exactWebNameLineRowCap = 1000

// priceExactWebLine filters the rows of one exact web name by product group
// and brand, then prices each parent code over those same rows, so the range
// covers exactly the SKUs the caller may see, with no second per-parent query
// (whose own LIMIT could drop the cheapest or dearest SKU). This matches the
// worker's priceRangeReplyByWebName, which prices a web name over its rows.
// Returns the filtered, enriched rows and their slim LLM view.
func priceExactWebLine(ctx context.Context, rows []map[string]interface{}, productGroups []string, brandFilter []string, allBrands bool) ([]map[string]interface{}, []map[string]interface{}) {
	filtered := withoutDKCopies(filterProductsByBrands(filterProductsByGroups(rows, productGroups), brandFilter, allBrands))
	byParent := make(map[string][]map[string]interface{})
	for _, r := range filtered {
		if maCha := getMapString(r, "MA_CHA", "ma_cha"); maCha != "" {
			byParent[maCha] = append(byParent[maCha], r)
		}
	}
	enriched := enrichProductsWithPriceRanges(ctx, filtered, productGroups, brandFilter, allBrands, func(_ context.Context, maCha string) ([]map[string]interface{}, error) {
		return byParent[maCha], nil
	})
	return enriched, slimProductsForLLM(enriched)
}

// searchProductsByExactWebNameFromCache queries the local MySQL cache for
// products whose ten_dong_bo_web equals webName exactly. Used by the agent's
// disambiguation-resolution path to skip the LIKE-based fuzzy lookup that
// would otherwise re-trigger the option-list disambiguation push for
// prefix-overlapping web names (e.g. "FF901" matching "FF901 Carbon").
func searchProductsByExactWebNameFromCache(ctx context.Context, tenantID, webName string, limit int, scopes ...func(*gorm.DB) *gorm.DB) ([]map[string]interface{}, error) {
	var products []models.CachedProduct
	// Fixed order: without ORDER BY, MySQL returned whichever rows it met
	// first; for "LS2 FF399" that was the unpriced "_DK" copies. Sorting by
	// ma_cha also lists parent codes in the same order as the keyword path
	// (RankProductWebGroups sorts them).
	err := db.DB.WithContext(ctx).Scopes(scopes...).
		Where("tenant_id = ? AND ten_dong_bo_web = ?", tenantID, webName).
		Order("ma_cha, ma").
		Limit(limit).
		Find(&products).Error
	if err != nil {
		return nil, fmt.Errorf("local MySQL cache exact web-name query failed: %w", err)
	}

	results := make([]map[string]interface{}, 0, len(products))
	for _, p := range products {
		results = append(results, mapCachedProductToAPIResponse(map[string]interface{}{
			"MA":                 p.MA,
			"ma":                 p.MA,
			"code":               p.MA,
			"ma_hang":            p.MA,
			"product_code":       p.MA,
			"TEN_DONG_BO_WEB":    p.TEN_DONG_BO_WEB,
			"TEN":                p.TEN,
			"ten":                p.TEN,
			"ten_hang":           p.TEN,
			"THUOC_TINH_1":       p.THUOC_TINH_1,
			"THUOC_TINH_2":       p.THUOC_TINH_2,
			"DON_GIA_BAN":        p.DON_GIA_BAN,
			"LINK_ANH":           p.LINK_ANH,
			"NHAN_HIEU_NAME":     p.NHAN_HIEU_NAME,
			"LIST_TEN_NHOM_VTHH": p.LIST_TEN_NHOM_VTHH,
			"KHO":                p.KHO,
			"MA_CHA":             p.MA_CHA,
			"ma_cha":             p.MA_CHA,
			"DVT":                p.DVT,
		}))
	}
	return results, nil
}

func searchProductWebGroupsFromCache(ctx context.Context, tenantID, search string, allowedGroups []string, allowedBrands []string, allBrands bool) ([]engine.WebGroupMatch, error) {
	search = strings.TrimSpace(search)
	if search == "" {
		return nil, nil
	}

	var products []models.CachedProduct
	likePattern := "%" + search + "%"
	selectCols := []string{"ma", "ten_dong_bo_web", "ten", "nhan_hieu_name", "list_ten_nhom_vthh", "ma_cha"}

	// Pass 1 — match against ten_dong_bo_web (web-synced display name).
	err := db.DB.WithContext(ctx).Scopes(engine.ExcludeDKCopies).
		Select(selectCols).
		Where("tenant_id = ? AND ten_dong_bo_web LIKE ?", tenantID, likePattern).
		Find(&products).Error
	if err != nil {
		return nil, fmt.Errorf("local MySQL cache web-name match query failed: %w", err)
	}

	// Pass 2 — only if pass 1 returned nothing, fall back to ERP's ten column.
	if len(products) == 0 {
		err = db.DB.WithContext(ctx).Scopes(engine.ExcludeDKCopies).
			Select(selectCols).
			Where("tenant_id = ? AND ten LIKE ?", tenantID, likePattern).
			Find(&products).Error
		if err != nil {
			return nil, fmt.Errorf("local MySQL cache ten match query failed: %w", err)
		}
	}

	candidates := make([]map[string]interface{}, 0, len(products))
	for _, p := range products {
		candidates = append(candidates, map[string]interface{}{
			"MA":                 p.MA,
			"ma":                 p.MA,
			"code":               p.MA,
			"ma_hang":            p.MA,
			"TEN_DONG_BO_WEB":    p.TEN_DONG_BO_WEB,
			"TEN":                p.TEN,
			"ten":                p.TEN,
			"ten_hang":           p.TEN,
			"NHAN_HIEU_NAME":     p.NHAN_HIEU_NAME,
			"LIST_TEN_NHOM_VTHH": p.LIST_TEN_NHOM_VTHH,
			"MA_CHA":             p.MA_CHA,
			"ma_cha":             p.MA_CHA,
		})
	}

	filtered := withoutDKCopies(filterProductsByBrands(filterProductsByGroups(candidates, allowedGroups), allowedBrands, allBrands))
	filtered = matchRomanProductEdition(filtered, search)
	return engine.RankProductWebGroups(filtered), nil
}

// searchProductsFromCacheWithFilter — queries the cached product collection in the local MySQL database with a parent code filter.
func searchProductsFromCacheWithFilter(ctx context.Context, tenantID, search, parentCode string, limit int) ([]map[string]interface{}, error) {
	var products []models.CachedProduct
	likePattern := "%" + search + "%"
	err := db.DB.WithContext(ctx).
		Where("tenant_id = ? AND ma_cha = ? AND (ten_dong_bo_web LIKE ? OR ma LIKE ? OR ten LIKE ?)", tenantID, parentCode, likePattern, likePattern, likePattern).
		Limit(limit).
		Find(&products).Error
	if err != nil {
		return nil, fmt.Errorf("local MySQL cache query with filter failed: %w", err)
	}

	var results []map[string]interface{}
	for _, p := range products {
		results = append(results, mapCachedProductToAPIResponse(map[string]interface{}{
			"MA":                 p.MA,
			"ma":                 p.MA,
			"code":               p.MA,
			"ma_hang":            p.MA,
			"product_code":       p.MA,
			"TEN_DONG_BO_WEB":    p.TEN_DONG_BO_WEB,
			"TEN":                p.TEN,
			"ten":                p.TEN,
			"ten_hang":           p.TEN,
			"THUOC_TINH_1":       p.THUOC_TINH_1,
			"THUOC_TINH_2":       p.THUOC_TINH_2,
			"DON_GIA_BAN":        p.DON_GIA_BAN,
			"LINK_ANH":           p.LINK_ANH,
			"NHAN_HIEU_NAME":     p.NHAN_HIEU_NAME,
			"LIST_TEN_NHOM_VTHH": p.LIST_TEN_NHOM_VTHH,
			"KHO":                p.KHO,
			"MA_CHA":             p.MA_CHA,
			"ma_cha":             p.MA_CHA,
			"DVT":                p.DVT,
		}))
	}

	return results, nil
}

// slimProductsForLLM reduces a product list to the minimal set of fields the
// Langflow LLM needs to answer a price/availability question: name,
// price_range, brand, product group, unit. Variants that share the same name
// (and therefore the same parent SKU + price_range) collapse into one row, and
// the result is capped at slimProductsForLLMLimit entries to keep the payload
// tiny.
const slimProductsForLLMLimit = 5

// collectParentCodesFromProducts returns the unique parent SKU codes (ma_cha)
// present in a product row set, preserving first-seen order. It backs the
// exact-web products response so the agent can copy parent_codes[0] into a
// follow-up product_variants call — the same field name and shape the
// disambiguation web-groups response exposes. Rows without a ma_cha are skipped
// (a slimmed/aggregated row carries no parent), and an empty input yields an
// empty (non-nil) slice so the JSON field is always an array.
func collectParentCodesFromProducts(products []map[string]interface{}) []string {
	codes := make([]string, 0, len(products))
	seen := make(map[string]struct{}, len(products))
	for _, p := range products {
		maCha := getMapString(p, "MA_CHA", "ma_cha")
		if maCha == "" {
			continue
		}
		if _, dup := seen[maCha]; dup {
			continue
		}
		seen[maCha] = struct{}{}
		codes = append(codes, maCha)
	}
	return codes
}

func slimProductsForLLM(products []map[string]interface{}) []map[string]interface{} {
	slim := make([]map[string]interface{}, 0, len(products))
	type lineSpan struct {
		row      map[string]interface{}
		min, max float64
	}
	byName := make(map[string]*lineSpan, len(products))

	for _, p := range products {
		name := getFirstNonEmptyMapString(p, "TEN_DONG_BO_WEB", "ten_dong_bo_web", "TEN", "ten", "name")
		if name == "" {
			continue
		}
		minP := getMapFloat(p, "price_min")
		maxP := getMapFloat(p, "price_max")
		if span, dup := byName[name]; dup {
			// Rows of one web name can belong to several parent codes, some
			// unpriced (FF399: SP000557 priced, SP000557_DK all 0). The line's
			// price is the span over all of them, not the first row's, or the
			// same line answers "Liên hệ" or a range depending on row order.
			if minP > 0 && (span.min == 0 || minP < span.min) {
				span.min = minP
			}
			if maxP > span.max {
				span.max = maxP
			}
			if span.min > 0 && span.max > 0 {
				span.row["price_range"] = engine.FormatPriceRange(span.min, span.max)
			}
			continue
		}
		if len(slim) >= slimProductsForLLMLimit {
			continue
		}

		row := map[string]interface{}{
			"name":               name,
			"price_range":        getFirstNonEmptyMapString(p, "price_range"),
			"nhan_hieu_name":     getFirstNonEmptyMapString(p, "NHAN_HIEU_NAME", "nhan_hieu_name"),
			"list_ten_nhom_vthh": getFirstNonEmptyMapString(p, "LIST_TEN_NHOM_VTHH", "list_ten_nhom_vthh"),
			"dvt":                getFirstNonEmptyMapString(p, "DVT", "dvt_chinh_id", "unit"),
		}
		byName[name] = &lineSpan{row: row, min: minP, max: maxP}
		slim = append(slim, row)
	}

	return slim
}

func mapCachedProductToAPIResponse(p map[string]interface{}) map[string]interface{} {
	res := make(map[string]interface{})
	for k, v := range p {
		res[k] = v
	}

	// Extract values using helper for uppercase/lowercase keys
	maVal := getMapString(p, "MA", "ma_hang", "ma")
	tenVal := getMapString(p, "TEN", "ten_hang", "ten")
	webNameVal := getMapString(p, "TEN_DONG_BO_WEB", "ten_dong_bo_web")
	dvtVal := getMapString(p, "DVT", "dvt_chinh_id", "dvt")
	priceVal := getMapFloat(p, "DON_GIA_BAN", "don_gia_ban", "price")
	weightVal := getMapFloat(p, "WEIGHT", "weight", "khoi_luong", "trong_luong")
	if weightVal == 0 {
		weightVal = 1.0 // default/fallback weight
	}

	// Inject old keys to maintain backward compatibility
	res["ma_hang"] = maVal
	res["ten_hang"] = tenVal
	res["ten_dong_bo_web"] = webNameVal
	res["dvt_chinh_id"] = dvtVal
	res["don_gia_ban"] = priceVal
	res["weight"] = weightVal
	res["list_ten_nhom_vthh"] = getMapString(p, "LIST_TEN_NHOM_VTHH", "list_ten_nhom_vthh")

	res["code"] = maVal
	if webNameVal != "" {
		res["name"] = webNameVal
	} else {
		res["name"] = tenVal
	}
	res["unit"] = dvtVal
	res["price"] = priceVal
	res["group"] = getMapString(p, "NHAN_HIEU_NAME", "nhan_hieu_name", "LIST_TEN_NHOM_VTHH", "list_ten_nhom_vthh", "group")

	return res
}

type productPriceRange struct {
	Min   float64
	Max   float64
	Label string
}

func enrichProductsWithPriceRanges(ctx context.Context, products []map[string]interface{}, allowedGroups []string, allowedBrands []string, allBrands bool, loadVariants func(context.Context, string) ([]map[string]interface{}, error)) []map[string]interface{} {
	priceRangeByMaCha := make(map[string]productPriceRange)
	enriched := make([]map[string]interface{}, 0, len(products))

	for _, product := range products {
		maCha := getMapString(product, "MA_CHA", "ma_cha")
		var priceRange productPriceRange

		if maCha == "" {
			priceRange = calculateProductPriceRange([]map[string]interface{}{product})
		} else {
			var ok bool
			priceRange, ok = priceRangeByMaCha[maCha]
			if !ok {
				var variants []map[string]interface{}
				var err error
				if loadVariants != nil {
					variants, err = loadVariants(ctx, maCha)
				}
				if err != nil || len(variants) == 0 {
					variants = []map[string]interface{}{product}
				}

				variants = filterProductsByBrands(filterProductsByGroups(variants, allowedGroups), allowedBrands, allBrands)
				if len(variants) == 0 {
					variants = []map[string]interface{}{product}
				}

				priceRange = calculateProductPriceRange(variants)
				priceRangeByMaCha[maCha] = priceRange
			}
		}

		enriched = append(enriched, withProductPriceRange(product, priceRange))
	}

	return enriched
}

func withProductPriceRange(product map[string]interface{}, priceRange productPriceRange) map[string]interface{} {
	enriched := make(map[string]interface{}, len(product)+5)
	for k, v := range product {
		enriched[k] = v
	}
	enriched["price_min"] = priceRange.Min
	enriched["price_max"] = priceRange.Max
	enriched["don_gia_ban_min"] = priceRange.Min
	enriched["don_gia_ban_max"] = priceRange.Max
	enriched["price_range"] = priceRange.Label
	return enriched
}

func calculateProductPriceRange(products []map[string]interface{}) productPriceRange {
	var minPrice float64
	var maxPrice float64

	for _, product := range products {
		price := getMapFloat(product, "DON_GIA_BAN", "don_gia_ban", "price")
		if price <= 0 {
			continue
		}
		if minPrice == 0 || price < minPrice {
			minPrice = price
		}
		if price > maxPrice {
			maxPrice = price
		}
	}

	return productPriceRange{
		Min:   minPrice,
		Max:   maxPrice,
		Label: formatProductPriceRange(minPrice, maxPrice),
	}
}

// formatProductPriceRange / formatVNDPrice delegate to the canonical engine
// formatters so the products resource and the worker disambiguation price reply
// never diverge in format. Kept as thin package-local wrappers to avoid churning
// the existing call sites.
func formatProductPriceRange(minPrice, maxPrice float64) string {
	return engine.FormatPriceRange(minPrice, maxPrice)
}

func formatVNDPrice(price float64) string {
	return engine.FormatVNDPrice(price)
}

func getMapString(m map[string]interface{}, keys ...string) string {
	for _, k := range keys {
		if val, ok := m[k]; ok && val != nil {
			if s, ok := val.(string); ok {
				return s
			}
			return fmt.Sprintf("%v", val)
		}
	}
	return ""
}

func getMapFloat(m map[string]interface{}, keys ...string) float64 {
	for _, k := range keys {
		if val, ok := m[k]; ok && val != nil {
			switch v := val.(type) {
			case float64:
				return v
			case float32:
				return float64(v)
			case int:
				return float64(v)
			case int64:
				return float64(v)
			case string:
				if f, err := strconv.ParseFloat(v, 64); err == nil {
					return f
				}
			}
		}
	}
	return 0
}

// ---------------------------------------------------------------------------
// respondWithLiveData — executes live Cloudify call and writes response
// ---------------------------------------------------------------------------

func respondWithLiveData(c *gin.Context, client *pkg.CloudifyClient, resource, search, partnerID string, limit int) {
	var (
		data []map[string]interface{}
		err  error
	)

	switch resource {
	case "inventory":
		data, err = client.SearchInventory(search, limit)
	case "orders":
		data, err = client.SearchSaleDocuments(partnerID, search, limit)
	case "customers":
		data, err = client.SearchPartners(search, limit)
	case "debt":
		data, err = client.SearchPartnerLedger(partnerID, search, limit)
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": "unknown_resource"})
		return
	}

	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{
			"error":   "erp_upstream_error",
			"message": fmt.Sprintf("Không thể lấy dữ liệu từ Cloudify ERP: %s", err.Error()),
		})
		return
	}

	if data == nil {
		data = []map[string]interface{}{}
	}

	c.JSON(http.StatusOK, gin.H{
		"status":   "success",
		"data":     data,
		"source":   "cloudify_live",
		"resource": resource,
		"count":    len(data),
	})
}

// ---------------------------------------------------------------------------
// respondWithMockData — development fallback (no ERP credentials configured)
// ---------------------------------------------------------------------------

func respondWithMockData(c *gin.Context, resource, search string, limit int, allowedGroups []string) {
	searchLower := strings.ToLower(search)

	isGroupAllowed := func(groupName string) bool {
		if len(allowedGroups) == 0 {
			return true
		}
		gLower := strings.ToLower(groupName)
		for _, allowed := range allowedGroups {
			if strings.Contains(gLower, allowed) || strings.Contains(allowed, gLower) {
				return true
			}
		}
		return false
	}

	switch resource {
	case "products":
		allProducts := []gin.H{
			{"code": "SP001", "name": "Nguyên Đầu Bò Mỹ", "group": "Nguyên Đầu", "price": 280000, "unit": "kg"},
			{"code": "SP002", "name": "Nguyên Đầu Heo Tươi", "group": "Nguyên Đầu", "price": 140000, "unit": "kg"},
			{"code": "SP003", "name": "Nửa Đầu Bò Úc", "group": "Nửa Đầu", "price": 165000, "unit": "kg"},
			{"code": "SP004", "name": "Nửa Đầu Heo Đông Lạnh", "group": "Nửa Đầu", "price": 85000, "unit": "kg"},
			{"code": "SP005", "name": "Ba Chỉ Bò Cuộn", "group": "Thịt Bò", "price": 199000, "unit": "khay"},
			{"code": "SP006", "name": "Sườn Non Heo", "group": "Thịt Heo", "price": 160000, "unit": "kg"},
		}
		var filtered []gin.H
		for _, p := range allProducts {
			name := strings.ToLower(p["name"].(string))
			code := strings.ToLower(p["code"].(string))
			if search != "" && !strings.Contains(name, searchLower) && !strings.Contains(code, searchLower) {
				continue
			}
			if !isGroupAllowed(p["group"].(string)) {
				continue
			}
			filtered = append(filtered, p)
			if len(filtered) >= limit {
				break
			}
		}
		c.JSON(http.StatusOK, gin.H{"status": "success", "data": filtered, "source": "mock_erp", "count": len(filtered)})

	case "inventory":
		allInventory := []gin.H{
			{"code": "SP001", "name": "Nguyên Đầu Bò Mỹ", "group": "Nguyên Đầu", "stock": 45.5, "unit": "kg", "warehouse": "Kho Lạnh Quận 7"},
			{"code": "SP002", "name": "Nguyên Đầu Heo Tươi", "group": "Nguyên Đầu", "stock": 120.0, "unit": "kg", "warehouse": "Kho Lạnh Quận 7"},
			{"code": "SP003", "name": "Nửa Đầu Bò Úc", "group": "Nửa Đầu", "stock": 12.0, "unit": "kg", "warehouse": "Kho Lạnh Bình Tân"},
			{"code": "SP005", "name": "Ba Chỉ Bò Cuộn", "group": "Thịt Bò", "stock": 350.0, "unit": "khay", "warehouse": "Kho Lạnh Quận 7"},
		}
		var filtered []gin.H
		for _, item := range allInventory {
			name := strings.ToLower(item["name"].(string))
			code := strings.ToLower(item["code"].(string))
			if search != "" && !strings.Contains(name, searchLower) && !strings.Contains(code, searchLower) {
				continue
			}
			if !isGroupAllowed(item["group"].(string)) {
				continue
			}
			filtered = append(filtered, item)
			if len(filtered) >= limit {
				break
			}
		}
		c.JSON(http.StatusOK, gin.H{"status": "success", "data": filtered, "source": "mock_erp", "count": len(filtered)})

	case "orders":
		allOrders := []gin.H{
			{"order_id": "ORD-2026-001", "customer_name": "Nguyễn Văn A", "status": "Đang giao hàng", "total": 560000},
			{"order_id": "ORD-2026-002", "customer_name": "Trần Thị B", "status": "Đã hoàn thành", "total": 700000},
		}
		var filtered []gin.H
		for _, o := range allOrders {
			id := strings.ToLower(o["order_id"].(string))
			cust := strings.ToLower(o["customer_name"].(string))
			if search != "" && !strings.Contains(id, searchLower) && !strings.Contains(cust, searchLower) {
				continue
			}
			filtered = append(filtered, o)
			if len(filtered) >= limit {
				break
			}
		}
		c.JSON(http.StatusOK, gin.H{"status": "success", "data": filtered, "source": "mock_erp", "count": len(filtered)})

	case "customers":
		allCustomers := []gin.H{
			{"customer_id": "CUST-001", "name": "Nguyễn Văn A", "phone": "0901234567", "tier": "Gold"},
			{"customer_id": "CUST-002", "name": "Trần Thị B", "phone": "0987654321", "tier": "Platinum"},
		}
		var filtered []gin.H
		for _, cust := range allCustomers {
			name := strings.ToLower(cust["name"].(string))
			phone := cust["phone"].(string)
			if search != "" && !strings.Contains(name, searchLower) && !strings.Contains(phone, searchLower) {
				continue
			}
			filtered = append(filtered, cust)
			if len(filtered) >= limit {
				break
			}
		}
		c.JSON(http.StatusOK, gin.H{"status": "success", "data": filtered, "source": "mock_erp", "count": len(filtered)})

	case "debt":
		c.JSON(http.StatusOK, gin.H{
			"status": "success",
			"data":   []gin.H{},
			"source": "mock_erp",
			"count":  0,
			"note":   "Dữ liệu công nợ chỉ khả dụng khi kết nối ERP thực",
		})

	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": "unknown_resource"})
	}
}

// ---------------------------------------------------------------------------
// Helper: Rate Limiting & Scope Enforcement & Audit Logs
// ---------------------------------------------------------------------------

func checkAndIncrementRateLimit(tenantID, groupID, groupName string) (bool, error) {
	dateKey := time.Now().Format("2006-01-02")
	var rateLimit models.ERPGroupRateLimit

	err := db.DB.Transaction(func(tx *gorm.DB) error {
		err := tx.Where("tenant_id = ? AND group_id = ? AND date_key = ?", tenantID, groupID, dateKey).
			First(&rateLimit).Error

		if err != nil {
			if err == gorm.ErrRecordNotFound {
				rateLimit = models.ERPGroupRateLimit{
					ID:        uuid.New().String(),
					TenantID:  tenantID,
					GroupID:   groupID,
					DateKey:   dateKey,
					CallCount: 1,
					DayLimit:  500,
					UpdatedAt: time.Now(),
				}
				return tx.Create(&rateLimit).Error
			}
			return err
		}

		if rateLimit.CallCount >= rateLimit.DayLimit {
			return fmt.Errorf("rate limit exceeded")
		}

		rateLimit.CallCount++
		rateLimit.UpdatedAt = time.Now()
		return tx.Save(&rateLimit).Error
	})

	if err != nil {
		if err.Error() == "rate limit exceeded" {
			return true, nil
		}
		return false, err
	}

	return false, nil
}

// resolveOwnCustomerCodes returns every mã KH bound to the verified caller for
// scope="own" — a store owner who runs several shops resolves to several codes,
// so debt/orders/customer queries aggregate across all their shops. Priority:
// the codes signed into the token (permCtx.CustomerCodes, set by the worker);
// then the single permCtx.CustomerCode; then, for OA, codes assigned to the
// caller's CRM group(s) in legacy grants. Returns the full MA values (labels
// preserved) so DS_KHACH_HANG matching works.
func resolveOwnCustomerCodes(permCtx *engine.GroupPermissionContext, tenantID string) []string {
	if len(permCtx.CustomerCodes) > 0 {
		return dedupeCustomerCodes(permCtx.CustomerCodes)
	}
	if code := strings.TrimSpace(permCtx.CustomerCode); code != "" {
		return []string{code}
	}
	if permCtx.PersonalZalo {
		return nil
	}
	var groupIDs []string
	for _, grp := range permCtx.Groups {
		groupIDs = append(groupIDs, grp.GroupID)
	}
	// Known debt, left to the ERP scope rework (user decision, 2026-12-21):
	// an unread code list still reads as "no own codes" here. Every other
	// caller of the group code read reports the error.
	codes, _ := db.ReadGroupCustomerCodes(context.Background(), tenantID, groupIDs)
	return codes
}

// ownCustomerCodesLeading reduces resolveOwnCustomerCodes to bare leading codes
// (labels stripped) for the per-item authorization comparisons in the orders
// filter loop. Returns nil when no own code resolves.
func ownCustomerCodesLeading(permCtx *engine.GroupPermissionContext, tenantID string) []string {
	codes := resolveOwnCustomerCodes(permCtx, tenantID)
	out := make([]string, 0, len(codes))
	for _, c := range codes {
		if lc := leadingCustomerCode(c); lc != "" {
			out = append(out, lc)
		}
	}
	return out
}

func resolveGroupCustomerCodes(tenantID string, groupIDs []string) ([]string, error) {
	if len(groupIDs) == 0 {
		return []string{}, nil
	}
	var codes []string
	err := db.DB.Table("zalo_customers").
		Joins("join crm_group_customers on crm_group_customers.zalo_customer_id = zalo_customers.id").
		Where("crm_group_customers.group_id IN (?) AND zalo_customers.tenant_id = ? AND zalo_customers.status = ?", groupIDs, tenantID, "approved").
		Pluck("zalo_customers.customer_code", &codes).Error
	return codes, err
}

func isPartnerInAllowedCodes(client *pkg.CloudifyClient, partnerID string, allowedCodes []string, isMock bool) (bool, error) {
	if isMock {
		return true, nil
	}
	if len(allowedCodes) == 0 {
		return false, nil
	}

	partners, err := client.SearchPartners("", 100)
	if err != nil {
		return false, err
	}

	for _, p := range partners {
		idVal := getMapString(p, "ID", "id")
		if idVal == partnerID {
			maVal := getMapString(p, "MA", "code", "ma")
			for _, code := range allowedCodes {
				if strings.EqualFold(maVal, code) {
					return true, nil
				}
			}
			return false, nil
		}
	}

	return false, nil
}

func writeAuditLog(tenantID string, permCtx *engine.GroupPermissionContext, resource, scopeApplied string, productFilter []string, searchQuery string, status int, count int, ipAddress string) {
	if isAgentConsoleERPTurn(permCtx) {
		return
	}
	var groupIDs []string
	for _, g := range permCtx.Groups {
		groupIDs = append(groupIDs, g.GroupID)
	}

	logRec := models.ERPAuditLog{
		ID:             uuid.New().String(),
		TenantID:       tenantID,
		AgentType:      permCtx.AgentType,
		ZaloUserID:     permCtx.Asker(),
		CustomerCode:   permCtx.CustomerCode,
		GroupIDs:       strings.Join(groupIDs, ","),
		Resource:       resource,
		ScopeApplied:   scopeApplied,
		ProductFilter:  strings.Join(productFilter, ","),
		SearchQuery:    searchQuery,
		ResponseStatus: status,
		ResponseCount:  count,
		IPAddress:      ipAddress,
		CreatedAt:      time.Now(),
	}

	if err := db.DB.Create(&logRec).Error; err != nil {
		log.Printf("[audit_log] failed to write ERP audit log: %v", err)
	}
}

func filterProductsByGroups(products []map[string]interface{}, allowedGroups []string) []map[string]interface{} {
	if len(allowedGroups) == 0 {
		return products
	}
	var filtered []map[string]interface{}
	for _, p := range products {
		if productMatchesAllowedGroups(p, allowedGroups) {
			filtered = append(filtered, p)
		}
	}
	return filtered
}

// filterProductsByBrands enforces the per-group brand (nhãn hiệu) boundary. It
// is ADDITIVE to filterProductsByGroups and intentionally a no-op when allBrands
// is set or the allowed list is empty, so legacy configs / JWTs without a brand
// filter keep their current behavior. Unlike the group filter (substring across
// several fields), brand matching is EXACT on nhan_hieu_name because the allowed
// values are rendered from distinct nhan_hieu_name of the product cache.
func filterProductsByBrands(products []map[string]interface{}, allowedBrands []string, allBrands bool) []map[string]interface{} {
	if allBrands || len(allowedBrands) == 0 {
		return products
	}
	allowed := make(map[string]struct{}, len(allowedBrands))
	for _, b := range allowedBrands {
		if v := strings.ToLower(strings.TrimSpace(b)); v != "" {
			allowed[v] = struct{}{}
		}
	}
	if len(allowed) == 0 {
		return products
	}
	var filtered []map[string]interface{}
	for _, p := range products {
		brand := strings.ToLower(strings.TrimSpace(getFirstNonEmptyMapString(p, "NHAN_HIEU_NAME", "nhan_hieu_name")))
		if _, ok := allowed[brand]; ok {
			filtered = append(filtered, p)
		}
	}
	return filtered
}

func productMatchesAllowedGroups(product map[string]interface{}, allowedGroups []string) bool {
	valuesToCheck := []string{
		getFirstNonEmptyMapString(product, "LIST_TEN_NHOM_VTHH", "list_ten_nhom_vthh", "group"),
		getFirstNonEmptyMapString(product, "TEN_HANG", "ten_hang", "TEN", "ten", "name"),
		getFirstNonEmptyMapString(product, "NHAN_HIEU_NAME", "nhan_hieu_name"),
		getFirstNonEmptyMapString(product, "MA", "ma", "ma_hang", "code"),
		getFirstNonEmptyMapString(product, "MA_CHA", "ma_cha"),
	}

	for _, value := range valuesToCheck {
		valueLower := strings.ToLower(value)
		for _, allowed := range allowedGroups {
			allowedLower := strings.ToLower(strings.TrimSpace(allowed))
			if allowedLower != "" && strings.Contains(valueLower, allowedLower) {
				return true
			}
		}
	}
	return false
}

func getFirstNonEmptyMapString(m map[string]interface{}, keys ...string) string {
	for _, k := range keys {
		val, ok := m[k]
		if !ok || val == nil {
			continue
		}
		if s, ok := val.(string); ok {
			if strings.TrimSpace(s) != "" {
				return s
			}
			continue
		}
		s := fmt.Sprintf("%v", val)
		if strings.TrimSpace(s) != "" {
			return s
		}
	}
	return ""
}

// resolveVariantStockDirect reads live stock for each variant row (color/size
// already resolved by the caller) and writes the inventory JSON response. It is
// the shared "answer the exact SKU(s) directly" path used by both the exact-web
// guard (Branch-0) and the generic-search guard (Branch-2) so a customer who
// already named color+size never sees the redundant dòng-vs-SKU picker. Returns
// true when it answered (≥1 SKU resolved); false (no response written) lets the
// caller fall through to the picker.
func resolveVariantStockDirect(
	c *gin.Context,
	client *pkg.CloudifyClient,
	tenantID string,
	permCtx *engine.GroupPermissionContext,
	productGroups []string,
	scopeType string,
	search string,
	variantRows []map[string]interface{},
) bool {
	var variantData []map[string]interface{}
	stocks := loadInventoryStock(c.Request.Context(), client, variantRows, "MA", "ma", "ma_hang")
	for _, child := range variantRows {
		childSKU := getMapString(child, "MA", "ma", "ma_hang")
		if childSKU == "" {
			continue
		}
		skuStock, errQuery := stocks.get(childSKU)
		if errQuery != nil {
			log.Printf("[inventory_query] variant stock error for SKU %s: %v", childSKU, errQuery)
			writeAuditLog(tenantID, permCtx, "inventory", scopeType, productGroups, search, http.StatusBadGateway, 0, c.ClientIP())
			c.JSON(http.StatusBadGateway, gin.H{"error": "warehouse_stock_unavailable"})
			return true
		}
		record := map[string]interface{}{
			"MA":                 childSKU,
			"ma":                 childSKU,
			"code":               childSKU,
			"ma_hang":            childSKU,
			"product_code":       childSKU,
			"TEN":                getMapString(child, "TEN", "ten", "ten_hang"),
			"ten":                getMapString(child, "TEN", "ten", "ten_hang"),
			"TEN_DONG_BO_WEB":    getMapString(child, "TEN_DONG_BO_WEB", "ten_dong_bo_web"),
			"MA_CHA":             getMapString(child, "MA_CHA", "ma_cha"),
			"ma_cha":             getMapString(child, "MA_CHA", "ma_cha"),
			"THUOC_TINH_1":       getMapString(child, "THUOC_TINH_1", "thuoc_tinh_1"),
			"THUOC_TINH_2":       getMapString(child, "THUOC_TINH_2", "thuoc_tinh_2"),
			"DON_GIA_BAN":        getMapFloat(child, "DON_GIA_BAN", "don_gia_ban"),
			"LINK_ANH":           getMapString(child, "LINK_ANH", "link_anh"),
			"DVT":                getMapString(child, "DVT", "dvt"),
			"LIST_TEN_NHOM_VTHH": getMapString(child, "LIST_TEN_NHOM_VTHH", "list_ten_nhom_vthh"),
			"list_ten_nhom_vthh": getMapString(child, "LIST_TEN_NHOM_VTHH", "list_ten_nhom_vthh"),
		}
		applyStockVisibility(record, skuStock, hideStockQuantity(permCtx), false)
		variantData = append(variantData, record)
	}
	if len(variantData) == 0 {
		return false
	}
	writeAuditLog(tenantID, permCtx, "inventory", scopeType, productGroups, search, http.StatusOK, len(variantData), c.ClientIP())
	resp := gin.H{
		"status":       "success",
		"data":         variantData,
		"source":       "cloudify_live_exact_web_variant",
		"resource":     "inventory",
		"count":        len(variantData),
		"stock_metric": "available",
	}
	if hideStockQuantity(permCtx) {
		resp["stock_visibility"] = "status_only"
	}
	c.JSON(http.StatusOK, resp)
	return true
}

func respondWithLiveDataV2(c *gin.Context, client *pkg.CloudifyClient, resource, search, parentCode, partnerID string, limit int, productGroups []string, scopeType string, tenantID string, permCtx *engine.GroupPermissionContext, exactWebName bool, color, size, brand string, orderFilter orderLookupFilter) {
	var (
		data []map[string]interface{}
		err  error
	)

	// Brand (nhãn hiệu) boundary for this resource — parallel to productGroups,
	// no-op when allBrands or empty so existing inventory flows are unchanged.
	var brandFilter []string
	allBrands := true
	if permCtx != nil {
		brandFilter, allBrands = permCtx.ResolveBrandFilter(resource)
	}

	switch resource {
	case "inventory":
		stockCtx, cancel := context.WithTimeout(c.Request.Context(), engine.WarehouseAvailabilityTimeout)
		defer cancel()
		c.Request = c.Request.WithContext(stockCtx)

		if !exactWebName && parentCode != "" && search != "" {
			matchedProducts, errSearch := searchProductsFromCacheWithFilter(c.Request.Context(), tenantID, search, parentCode, 20)
			if errSearch == nil && len(matchedProducts) > 0 {
				matchedProducts = filterWarehouseProducts(matchedProducts, productGroups, brandFilter, allBrands)
				variantData := make([]map[string]interface{}, 0, len(matchedProducts))
				stocks := loadInventoryStock(c.Request.Context(), client, matchedProducts, "MA", "ma", "ma_hang")
				for _, child := range matchedProducts {
					childSKU := getMapString(child, "MA", "ma", "ma_hang")
					if childSKU == "" {
						continue
					}

					skuStock, errQuery := stocks.get(childSKU)
					if errQuery != nil {
						log.Printf("[inventory_query_filtered] error querying stock for SKU %s: %v", childSKU, errQuery)
						writeAuditLog(tenantID, permCtx, "inventory", scopeType, productGroups, search, http.StatusBadGateway, 0, c.ClientIP())
						c.JSON(http.StatusBadGateway, gin.H{"error": "warehouse_stock_unavailable"})
						return
					}

					record := map[string]interface{}{
						"MA":                 childSKU,
						"ma":                 childSKU,
						"code":               childSKU,
						"ma_hang":            childSKU,
						"product_code":       childSKU,
						"TEN":                getMapString(child, "TEN", "ten", "ten_hang"),
						"ten":                getMapString(child, "TEN", "ten", "ten_hang"),
						"TEN_DONG_BO_WEB":    getMapString(child, "TEN_DONG_BO_WEB", "ten_dong_bo_web"),
						"MA_CHA":             parentCode,
						"ma_cha":             parentCode,
						"THUOC_TINH_1":       getMapString(child, "THUOC_TINH_1", "thuoc_tinh_1"),
						"THUOC_TINH_2":       getMapString(child, "THUOC_TINH_2", "thuoc_tinh_2"),
						"DON_GIA_BAN":        getMapFloat(child, "DON_GIA_BAN", "don_gia_ban"),
						"LINK_ANH":           getMapString(child, "LINK_ANH", "link_anh"),
						"DVT":                getMapString(child, "DVT", "dvt"),
						"LIST_TEN_NHOM_VTHH": getMapString(child, "LIST_TEN_NHOM_VTHH", "list_ten_nhom_vthh"),
						"list_ten_nhom_vthh": getMapString(child, "LIST_TEN_NHOM_VTHH", "list_ten_nhom_vthh"),
					}
					applyStockVisibility(record, skuStock, hideStockQuantity(permCtx), false)
					variantData = append(variantData, record)
				}
				resp := gin.H{
					"status":       "success",
					"data":         variantData,
					"source":       "cloudify_live_filtered",
					"resource":     resource,
					"count":        len(variantData),
					"stock_metric": "available",
				}
				if hideStockQuantity(permCtx) {
					resp["stock_visibility"] = "status_only"
				}
				c.JSON(http.StatusOK, resp)
				return
			}
		}

		// Exact-web inventory: the agent resolved a single web-name line from a
		// prior disambiguation list (numbered "1. LS2 FF901 / 2. LS2 FF901 Carbon")
		// and passes exact_web_name=true so we DON'T re-LIKE — a LIKE on
		// "LS2 FF901" would also pull the prefix-overlapping "LS2 FF901 Carbon"
		// and re-trigger disambiguation. Match the line exactly and push the
		// dòng-vs-SKU Level-1 picker. The "dòng" button routes straight to the
		// exact by-web sum (#show_macha_options_by_web, which matches
		// ten_dong_bo_web exactly) so no second disambiguation fires.
		if exactWebName && search != "" {
			exactRows, errExact := searchProductsByExactWebNameFromCache(c.Request.Context(), tenantID, search, 100)
			if errExact != nil {
				log.Printf("[inventory_query] exact web-name search error for tenant=%s search=%s: %v", tenantID, search, errExact)
				c.JSON(http.StatusBadGateway, gin.H{"error": "catalog_unavailable"})
				return
			}
			exactRows = filterWarehouseProducts(exactRows, productGroups, brandFilter, allBrands)

			// STOCK continuation guard. When the agent already named a color/size,
			// the customer has passed the dòng-vs-SKU step (they chose "🔍 Xem theo
			// mã SKU cụ thể" and typed the variant, e.g. "nardo grey size XL").
			// Re-presenting the dòng-vs-SKU picker here is the redundant-message bug:
			// the exact web name "LS2 FF901" has >1 SKU rows, so without this guard
			// the len>1 branch below fires the picker a SECOND time. Resolve the
			// matching variant SKU(s) under this exact line and return their live
			// stock so the agent answers directly. Mirrors the PRICE-intent guard
			// (isVariantPriceIntent) at the top products branch, but for stock.
			if hasVariantAttribute(color, size, brand) || len(exactRows) == 0 {
				variantRows := filterVariantsByAttributes(exactRows, color, size, brand)
				if len(variantRows) > 0 && resolveVariantStockDirect(c, client, tenantID, permCtx, productGroups, scopeType, search, variantRows) {
					return
				}
				// An exact lookup cannot broaden to sibling lines or an unfiltered
				// SKU when the selected attribute or line has no visible matches.
				writeAuditLog(tenantID, permCtx, resource, scopeType, productGroups, search, http.StatusOK, 0, c.ClientIP())
				c.JSON(http.StatusOK, gin.H{
					"status": "success", "resource": resource, "count": 0, "data": []gin.H{},
					"lookup_outcome":   "no_visible_match",
					"customer_message": "Dạ em chưa xác nhận được tồn khả dụng cho dòng và thuộc tính đã chọn ạ.",
				})
				return
			}

			if len(exactRows) > 1 {
				if isAgentConsoleERPTurn(permCtx) {
					c.JSON(http.StatusOK, agentConsoleStockChoice(search))
					return
				}
				buttons := []channels.ZaloOAButton{
					{Title: "📦 Xem theo dòng sản phẩm", Payload: "#show_macha_options_by_web:" + search},
					{Title: "🔍 Xem theo mã SKU cụ thể", Payload: "#choose_flow_type:skucuthe:" + search},
				}
				prompt := fmt.Sprintf("Bạn muốn kiểm tra tồn kho cho '%s' theo dòng sản phẩm hay mã SKU cụ thể?", search)

				if permCtx.PersonalZalo {
					recordPersonalZaloInventoryPrompt(c.Request.Context(), permCtx, search)
				} else if adapter, activeChannel, adapterErr := loadZaloOAAdapterFor(tenantID, permCtx); adapterErr != nil {
					log.Printf("[inventory_query] cannot send exact-web Zalo Rich Message: %v", adapterErr)
					// Keep the numbered menu so the worker can resend it and a "1"/"2" reply still resolves.
					storePendingDisambiguationOptions(c.Request.Context(), tenantID, permCtx, buttons)
					recordPromptDelivery(c.Request.Context(), permCtx, channels.BuildButtonOptionsAsText(prompt, buttons), adapterErr)
				} else {
					var matchedGroup models.CRMGroup
					// The worker signs the exact chat (channel + group) into the token;
					// resolveZaloGroupID honours it so a 1:1 question is never answered in a group.
					matchedGroup.ZaloGroupID = resolveZaloGroupID(tenantID, permCtx)
					hasGroup := matchedGroup.ZaloGroupID != ""

					// Store the dòng-vs-SKU postbacks under the same session key the
					// worker uses so a "1"/"2" reply is resolved by the numeric-reply
					// intercept (workers/tasks.go) without a Langflow round-trip.
					if activeChannel != nil {
						groupID := ""
						if hasGroup {
							groupID = matchedGroup.ZaloGroupID
						}
						sessionKey := engine.BuildSessionKey(activeChannel.ID, permCtx.ZaloUserID, groupID)
						timeoutMinutes := 30
						if cfg, cfgErr := config.Load(); cfgErr == nil && cfg.ChatbotSessionTimeout > 0 {
							timeoutMinutes = cfg.ChatbotSessionTimeout
						}
						engine.StorePendingOptions(c.Request.Context(), sessionKey, buttons, timeoutMinutes)
					}

					text := channels.BuildButtonOptionsAsText(prompt, buttons)
					var sendErr error
					if hasGroup {
						sendErr = adapter.SendGroupMessage(c.Request.Context(), matchedGroup.ZaloGroupID, text)
					} else {
						sendErr = adapter.SendMessage(c.Request.Context(), permCtx.ZaloUserID, text)
					}
					recordPromptDelivery(c.Request.Context(), permCtx, text, sendErr)
					if sendErr != nil {
						log.Printf("[inventory_query] failed to send exact-web dòng-vs-SKU picker: %v", sendErr)
					} else {
						log.Printf("[inventory_query] sent exact-web dòng-vs-SKU picker for '%s' to %s", search, permCtx.ZaloUserID)
					}
				}

				c.JSON(http.StatusOK, gin.H{
					"status":            "success",
					"is_inventory_rich": true,
					"data":              []map[string]interface{}{},
					"message":           "zalo_rich_message_sent_directly",
					"count":             0,
				})
				return
			}
			if len(exactRows) == 1 {
				// Single-SKU line: skip the picker and let the generic path read
				// that SKU's live stock. SKU codes don't prefix-collide like web
				// names, so the LIKE lookup below resolves it cleanly.
				if sku := getMapString(exactRows[0], "MA", "ma", "ma_hang"); sku != "" {
					search = sku
				}
			}
		}

		var matchedProducts []map[string]interface{}
		if search != "" {
			rows, specificSKU, errSearch := searchProductsByWebNameFromCache(c.Request.Context(), tenantID, search)
			if errSearch != nil {
				log.Printf("[inventory_query] Astra DB search error for tenant=%s search=%s: %v", tenantID, search, errSearch)
			} else if specificSKU != "" {
				// Embedding pinpointed one SKU (e.g. the agent passed an already
				// resolved child SKU code). Read that SKU's live stock directly:
				// leave matchedProducts nil so classifyDominantMaCha returns false
				// and we take the single-SKU path below — never the family loop or
				// the dòng-vs-SKU disambiguation prompt.
				log.Printf("[inventory_query] fuzzy pinpointed specific SKU for tenant=%s search=%s → %s", tenantID, search, specificSKU)
				search = specificSKU
			} else {
				matchedProducts = filterWarehouseProducts(rows, productGroups, brandFilter, allBrands)
				log.Printf("[inventory_query] Astra DB search for tenant=%s search=%s returned %d products", tenantID, search, len(matchedProducts))
				if len(matchedProducts) > 1 {
					// STOCK short-circuit guard (mirrors the exact-web Branch-0 guard
					// above). When the customer already named a color/size, the
					// dòng-vs-SKU picker is redundant — they want the specific SKU,
					// not the line sum. Filter the matched rows by attribute and
					// answer that SKU's live stock directly. Conservative: only
					// short-circuit when the filtered variants resolve to a SINGLE
					// product line (one ma_cha) so a broad LIKE that spans sibling
					// lines (e.g. "Shiba" vs "Shiba Carbon") stays disambiguated.
					// No-op when color/size are empty, so the bare-keyword picker
					// ("FF901 tồn bao nhiêu") is unchanged.
					if hasVariantAttribute(color, size, brand) {
						variantRows := filterVariantsByAttributes(matchedProducts, color, size, brand)
						if len(variantRows) > 0 && distinctMaChaCount(variantRows) == 1 {
							if resolveVariantStockDirect(c, client, tenantID, permCtx, productGroups, scopeType, search, variantRows) {
								return
							}
						}
						log.Printf("[inventory_query] generic variant filter color=%q size=%q matched %d row(s) across %d line(s) — falling back to dòng-vs-SKU picker", color, size, len(variantRows), distinctMaChaCount(variantRows))
					}

					maChaCounts := make(map[string]int)
					for _, p := range matchedProducts {
						maChaVal := getMapString(p, "MA_CHA", "ma_cha")
						maVal := getMapString(p, "MA", "ma_hang", "ma")
						if maChaVal != "" {
							maChaCounts[maChaVal]++
						} else if maVal != "" {
							maChaCounts[maVal]++
						}
					}

					if len(maChaCounts) > 0 {
						if isAgentConsoleERPTurn(permCtx) {
							c.JSON(http.StatusOK, agentConsoleStockChoice(search))
							return
						}
						buttons := []channels.ZaloOAButton{
							{Title: "📦 Xem theo dòng sản phẩm", Payload: "#choose_flow_type:dongsp:" + search},
							{Title: "🔍 Xem theo mã SKU cụ thể", Payload: "#choose_flow_type:skucuthe:" + search},
						}
						prompt := fmt.Sprintf("Bạn muốn kiểm tra tồn kho cho '%s' theo dòng sản phẩm hay mã SKU cụ thể?", search)

						if permCtx.PersonalZalo {
							recordPersonalZaloInventoryPrompt(c.Request.Context(), permCtx, search)
						} else if adapter, activeChannel, adapterErr := loadZaloOAAdapterFor(tenantID, permCtx); adapterErr != nil {
							log.Printf("[inventory_query] cannot send Zalo Rich Message: %v", adapterErr)
							// Keep the numbered menu so the worker can resend it and a "1"/"2" reply still resolves.
							storePendingDisambiguationOptions(c.Request.Context(), tenantID, permCtx, buttons)
							recordPromptDelivery(c.Request.Context(), permCtx, channels.BuildButtonOptionsAsText(prompt, buttons), adapterErr)
						} else {
							var matchedGroup models.CRMGroup
							// The worker signs the exact chat (channel + group) into the token;
							// resolveZaloGroupID honours it so a 1:1 question is never answered in a group.
							matchedGroup.ZaloGroupID = resolveZaloGroupID(tenantID, permCtx)
							hasGroup := matchedGroup.ZaloGroupID != ""

							// Store the dòng-vs-SKU postbacks in Redis under the same session
							// key the worker uses (engine.BuildSessionKey). When the customer
							// replies with "1" or "2", the numeric-reply intercept in
							// workers/tasks.go reads pending_options and rewrites userText to
							// the matching #choose_flow_type:dongsp:/skucuthe: postback —
							// no Langflow round-trip, no LLM hallucination of the menu.
							if activeChannel != nil {
								groupID := ""
								if hasGroup {
									groupID = matchedGroup.ZaloGroupID
								}
								sessionKey := engine.BuildSessionKey(activeChannel.ID, permCtx.ZaloUserID, groupID)
								timeoutMinutes := 30
								if cfg, cfgErr := config.Load(); cfgErr == nil && cfg.ChatbotSessionTimeout > 0 {
									timeoutMinutes = cfg.ChatbotSessionTimeout
								}
								engine.StorePendingOptions(c.Request.Context(), sessionKey, buttons, timeoutMinutes)
							}

							// Zalo OA list template fallback to plain text — see
							// workers/tasks.go flow_type prompt for context.
							text := channels.BuildButtonOptionsAsText(prompt, buttons)
							var sendErr error
							if hasGroup {
								sendErr = adapter.SendGroupMessage(c.Request.Context(), matchedGroup.ZaloGroupID, text)
							} else {
								sendErr = adapter.SendMessage(c.Request.Context(), permCtx.ZaloUserID, text)
							}

							recordPromptDelivery(c.Request.Context(), permCtx, text, sendErr)
							if sendErr != nil {
								log.Printf("[inventory_query] failed to send Zalo option list directly: %v", sendErr)
							} else {
								log.Printf("[inventory_query] successfully sent Zalo option list directly to %s", permCtx.ZaloUserID)
							}
						}

						c.JSON(http.StatusOK, gin.H{
							"status":            "success",
							"is_inventory_rich": true,
							"data":              []map[string]interface{}{},
							"message":           "zalo_rich_message_sent_directly",
							"count":             0,
						})
						return
					}
				} else if len(matchedProducts) == 1 && (!hasVariantAttribute(color, size, brand) ||
					len(filterVariantsByAttributes(matchedProducts, color, size, brand)) == 1) {
					skuVal := getMapString(matchedProducts[0], "MA", "ma_hang", "ma")
					if skuVal != "" {
						search = skuVal
					}
				}
			}
		}

		// Reuse the rows already fetched above (no second cache/LLM lookup) to
		// decide whether this is a whole-line query (loop child SKUs) or a
		// single SKU. On a miss matchedProducts is empty → single-SKU path.
		maCha, isMaCha := classifyDominantMaCha(c.Request.Context(), tenantID, matchedProducts, productGroups, brandFilter, allBrands)
		if isMaCha {
			// Query for parent product line (ma_cha)
			childProducts, errVal := getProductsByMaChaFromCache(c.Request.Context(), tenantID, maCha)
			if errVal != nil {
				err = fmt.Errorf("failed to fetch variants from cache: %w", errVal)
			} else if len(childProducts) > 0 {
				childProducts = filterWarehouseProducts(childProducts, productGroups, brandFilter, allBrands)

				// Sum stocks for each child variant
				var variantData []map[string]interface{}
				stocks := loadInventoryStock(c.Request.Context(), client, childProducts, "MA", "ma", "ma_hang")
				for _, child := range childProducts {
					childSKU := getMapString(child, "MA", "ma", "ma_hang")
					if childSKU == "" {
						continue
					}

					skuStock, errQuery := stocks.get(childSKU)
					if errQuery != nil {
						err = errQuery
						break
					}

					record := map[string]interface{}{
						"MA":                 childSKU,
						"ma":                 childSKU,
						"code":               childSKU,
						"ma_hang":            childSKU,
						"product_code":       childSKU,
						"TEN":                getMapString(child, "TEN", "ten", "ten_hang"),
						"ten":                getMapString(child, "TEN", "ten", "ten_hang"),
						"TEN_DONG_BO_WEB":    getMapString(child, "TEN_DONG_BO_WEB", "ten_dong_bo_web"),
						"MA_CHA":             maCha,
						"ma_cha":             maCha,
						"THUOC_TINH_1":       getMapString(child, "THUOC_TINH_1", "thuoc_tinh_1"),
						"THUOC_TINH_2":       getMapString(child, "THUOC_TINH_2", "thuoc_tinh_2"),
						"DON_GIA_BAN":        getMapFloat(child, "DON_GIA_BAN", "don_gia_ban"),
						"LINK_ANH":           getMapString(child, "LINK_ANH", "link_anh"),
						"DVT":                getMapString(child, "DVT", "dvt"),
						"LIST_TEN_NHOM_VTHH": getMapString(child, "LIST_TEN_NHOM_VTHH", "list_ten_nhom_vthh"),
						"list_ten_nhom_vthh": getMapString(child, "LIST_TEN_NHOM_VTHH", "list_ten_nhom_vthh"),
					}
					applyStockVisibility(record, skuStock, hideStockQuantity(permCtx), false)
					variantData = append(variantData, record)
				}
				data = variantData
			}
		} else {
			data, err = getProductByMaFromCache(c.Request.Context(), tenantID, search)
			if err == nil {
				data = filterWarehouseProducts(data, productGroups, brandFilter, allBrands)
				stocks := loadInventoryStock(c.Request.Context(), client, data, "ma", "MA")
				for _, product := range data {
					sku := getMapString(product, "ma", "MA")
					total, stockErr := stocks.get(sku)
					if stockErr != nil {
						err = stockErr
						break
					}
					applyStockVisibility(product, total, hideStockQuantity(permCtx), true)
				}
			}
		}

	case "orders":
		// Public lookups without an order code or date range default to today's
		// order creation date.
		ordersEndpoint := "saorders/search" // default (official Cloudify endpoint)
		var allowedCodes []string
		if scopeType == "assigned" {
			var groupIDs []string
			for _, grp := range permCtx.Groups {
				groupIDs = append(groupIDs, grp.GroupID)
			}
			allowedCodes, _ = resolveGroupCustomerCodes(tenantID, groupIDs)
		}

		ownCodes := ownCustomerCodesLeading(permCtx, tenantID)
		if orderFilter.NotDispatched {
			respondWithUndispatchedOrders(c, client, tenantID, permCtx, scopeType, ownCodes, allowedCodes, orderFilter)
			return
		}

		explicitDates := !orderFilter.Dates.From.IsZero()
		var targetCodes []string
		if code := orderFilter.CustomerCode; code != "" {
			if !isOrderAuthorized(code, scopeType, ownCodes, allowedCodes) {
				writeAuditLog(tenantID, permCtx, resource, scopeType, productGroups, search, http.StatusForbidden, 0, c.ClientIP())
				c.JSON(http.StatusForbidden, gin.H{"error": "forbidden_scope", "message": ordersCustomerOutOfScopeText})
				return
			}
			targetCodes = []string{code}
		}

		// PRIVATE bot "orders by customer" flow. The staff member names a
		// customer, the backend resolves it against the local cache, intersects
		// with scope, then asks for a date window. Carried across turns via the
		// order-customer session state. Public (own) and order-code lookups are
		// untouched. See erp_orders_private.go and docs/admin/order-query-flow.md.
		if permCtx.AgentType == "private" {
			ctxReq := c.Request.Context()
			ordersPromptResponse := func() {
				c.JSON(http.StatusOK, gin.H{
					"status":           "success",
					"is_orders_prompt": true,
					"data":             []map[string]interface{}{},
					"message":          "zalo_rich_message_sent_directly",
					"count":            0,
				})
			}
			pushPrompt := func(text string) {
				if err := sendPrivateOrdersPrompt(ctxReq, tenantID, permCtx, text); err != nil {
					log.Printf("[orders_query] failed to send private orders prompt to %s: %v", permCtx.ZaloUserID, err)
				}
			}
			// pushPickPrompt sends the ENUMERATED multi-match prompt (lists the
			// real candidate codes + names) so staff pick the sub-account that
			// actually holds the orders, instead of re-typing the ambiguous prefix.
			pushPickPrompt := func(codes []string) {
				if err := sendOrdersCustomerPickPrompt(ctxReq, tenantID, permCtx, codes); err != nil {
					log.Printf("[orders_query] failed to send private orders pick prompt to %s: %v", permCtx.ZaloUserID, err)
				}
			}

			state, hasState := takeOrdersCustomerState(ctxReq, tenantID, permCtx)
			if hasState && state.Stage != engine.OrderCustomerStageAllTimeRange {
				state.Codes = scopeApprovedOrdersCodes(state.Codes, scopeType, ownCodes, allowedCodes)
				hasState = len(state.Codes) != 0
			}
			customerSearch, recentDays := splitPrivateOrdersSearch(search)
			hasWindow := explicitDates || recentDays > 0
			orderCode := extractOrderCode(search)
			allCustomers := isExplicitOrdersAllCustomers(customerSearch)
			genericCustomer := isPrivateOrdersCustomerQuery(customerSearch)
			if len(targetCodes) > 0 && !hasWindow && orderCode == "" {
				storeOrdersCustomerState(ctxReq, tenantID, permCtx, engine.OrderCustomerState{Stage: engine.OrderCustomerStageTimeRange, Codes: targetCodes})
				pushPrompt(ordersTimeRangePromptText)
				ordersPromptResponse()
				return
			}
			if len(targetCodes) == 0 && hasState && orderCode == "" {
				switch state.Stage {
				case engine.OrderCustomerStagePick:
					// "tất cả" is the explicit escape: keep every previously-matched
					// code and advance STRAIGHT to the date step, so a token that
					// maps to several sub-accounts ("S001" → S001_1, S001_2) always
					// terminates the pick loop and the summary covers all of them
					// ("nếu all thì summary hết"). The old code set chosen=state.Codes
					// here, then fell into the len>1 case below and re-asked the same
					// pick prompt forever — that loop is the bug this removes.
					if allCustomers {
						if hasWindow {
							targetCodes = state.Codes
							break
						}
						storeOrdersCustomerState(ctxReq, tenantID, permCtx, engine.OrderCustomerState{Stage: engine.OrderCustomerStageTimeRange, Codes: state.Codes})
						pushPrompt(ordersTimeRangePromptText)
						ordersPromptResponse()
						return
					}
					// EXACT pick of a listed code wins before the substring LIKE
					// resolve — otherwise a code that is a prefix of its siblings
					// ("S001" vs "S001_1"/"S001_2") re-matches the whole list and
					// the pick prompt loops forever (mirror of the debt fix). The
					// enumerated prompt below lists the real sub-codes so staff can
					// pick the account that actually holds the orders.
					if exact := exactCustomerCodePick(customerSearch, state.Codes); exact != "" {
						if hasWindow {
							targetCodes = []string{exact}
							break
						}
						storeOrdersCustomerState(ctxReq, tenantID, permCtx, engine.OrderCustomerState{Stage: engine.OrderCustomerStageTimeRange, Codes: []string{exact}})
						pushPrompt(ordersTimeRangePromptText)
						ordersPromptResponse()
						return
					}
					// Otherwise this turn names a (new) customer. Resolve the reply
					// against the cache + scope DIRECTLY — not constrained to the
					// previously-offered set — so any in-scope code advances.
					chosen := scopeApprovedOrdersCodes(resolveOrdersCustomerCodes(tenantID, customerSearch), scopeType, ownCodes, allowedCodes)
					switch {
					case len(chosen) == 0:
						// Nothing in scope resolved — re-list the candidates we have.
						storeOrdersCustomerState(ctxReq, tenantID, permCtx, state)
						pushPickPrompt(state.Codes)
						ordersPromptResponse()
						return
					case len(chosen) > 1:
						// Still ambiguous — ENUMERATE the matches so staff pick a
						// concrete sub-code instead of re-typing the prefix.
						storeOrdersCustomerState(ctxReq, tenantID, permCtx, engine.OrderCustomerState{Stage: engine.OrderCustomerStagePick, Codes: chosen})
						pushPickPrompt(chosen)
						ordersPromptResponse()
						return
					}
					if hasWindow {
						targetCodes = chosen
						break
					}
					storeOrdersCustomerState(ctxReq, tenantID, permCtx, engine.OrderCustomerState{Stage: engine.OrderCustomerStageTimeRange, Codes: chosen})
					pushPrompt(ordersTimeRangePromptText)
					ordersPromptResponse()
					return
				case engine.OrderCustomerStageTimeRange, engine.OrderCustomerStageAllTimeRange:
					if genericCustomer && hasWindow {
						targetCodes = state.Codes
						break
					}
					// A named customer is a new lookup, with or without a date.
					hasState = false
				default:
					hasState = false
				}
			}
			if len(targetCodes) == 0 && !hasState && orderCode == "" {
				// No in-flight flow and not a specific order code.
				if genericCustomer {
					pushPrompt(ordersCustomerPromptText)
					ordersPromptResponse()
					return
				}
				if allCustomers && !hasWindow {
					storeOrdersCustomerState(ctxReq, tenantID, permCtx, engine.OrderCustomerState{Stage: engine.OrderCustomerStageAllTimeRange})
					pushPrompt(ordersTimeRangePromptText)
					ordersPromptResponse()
					return
				}
				if !allCustomers {
					approved := scopeApprovedOrdersCodes(resolveOrdersCustomerCodes(tenantID, customerSearch), scopeType, ownCodes, allowedCodes)
					if len(approved) == 0 {
						writeAuditLog(tenantID, permCtx, resource, scopeType, productGroups, search, http.StatusBadRequest, 0, c.ClientIP())
						c.JSON(http.StatusBadRequest, gin.H{
							"status":   "error",
							"resource": "orders",
							"message":  ordersCustomerOutOfScopeText,
						})
						return
					}
					if len(approved) > 1 {
						storeOrdersCustomerState(ctxReq, tenantID, permCtx, engine.OrderCustomerState{Stage: engine.OrderCustomerStagePick, Codes: approved})
						pushPickPrompt(approved)
						ordersPromptResponse()
						return
					}
					// Exactly one customer. If the staff already gave a window in
					// the same message, answer now; otherwise ask for the window.
					if hasWindow {
						targetCodes = approved
					} else {
						storeOrdersCustomerState(ctxReq, tenantID, permCtx, engine.OrderCustomerState{Stage: engine.OrderCustomerStageTimeRange, Codes: approved})
						pushPrompt(ordersTimeRangePromptText)
						ordersPromptResponse()
						return
					}
				}
				// An explicit all-customers request with a window keeps the granted scope.
			}
		}

		// Specific order code (e.g. "ĐH000016"): saorders/search filters
		// server-side on SO_DON_HANG and returns just that order. We verify it
		// belongs to the verified customer before handing it to the LLM, and
		// reply 400 (with a Vietnamese message the agent relays) when it does
		// not exist or is not theirs.
		if code := extractOrderCode(search); code != "" {
			code = strings.ToUpper(code)
			data, err = searchCloudifyOrders(c.Request.Context(), client, ordersEndpoint, map[string]interface{}{
				"SO_DON_HANG": code,
			})
			if err != nil {
				break
			}

			var record, matchedRow map[string]interface{}
			wantedCode := foldDebtSearch(code)
			handoverOnly := c.GetBool(zaloHandoverOrderQueryKey)
			for _, item := range data {
				if foldDebtSearch(orderRecordCode(item)) != wantedCode {
					continue
				}
				if len(targetCodes) > 0 && !codesContain(targetCodes, orderCustomerCode(item)) {
					continue
				}
				if handoverOnly && !isOrderAuthorized(orderCustomerCode(item), scopeType, ownCodes, allowedCodes) {
					continue
				}
				normalized := normalizeOrderRecord(item)
				if !orderFilter.Dates.includesOrder(normalized) {
					continue
				}
				if record != nil {
					// Two authorized ERP rows share the supplied order code.
					// There is no safe single candidate to use in a draft.
					writeAuditLog(tenantID, permCtx, resource, scopeType, productGroups, search, http.StatusOK, 2, c.ClientIP())
					c.JSON(http.StatusOK, gin.H{"status": "success", "source": "cloudify_live", "resource": "orders",
						"scope": scopeType, "count": 2, "orders": []map[string]interface{}{}})
					return
				}
				matchedRow = item
				record = normalized
				if handoverOnly {
					record["erp_row_id"], _ = orderRowID(item)
				}
				if !handoverOnly {
					break
				}
			}
			if record == nil {
				writeAuditLog(tenantID, permCtx, resource, scopeType, productGroups, search, http.StatusBadRequest, 0, c.ClientIP())
				c.JSON(http.StatusBadRequest, gin.H{
					"status":   "error",
					"resource": "orders",
					"message":  fmt.Sprintf("Không tìm thấy đơn hàng %s.", code),
				})
				return
			}

			itemCustCode := getMapString(record, "customer_code")
			if !isOrderAuthorized(itemCustCode, scopeType, ownCodes, allowedCodes) {
				writeAuditLog(tenantID, permCtx, resource, scopeType, productGroups, search, http.StatusBadRequest, 0, c.ClientIP())
				c.JSON(http.StatusBadRequest, gin.H{
					"status":   "error",
					"resource": "orders",
					"message":  "Đơn hàng này không thuộc tài khoản của bạn.",
				})
				return
			}

			if !handoverOnly {
				ctx := c.Request.Context()
				slips, fresh := cloudifyorders.LookupOrderExportSlips(ctx, db.DB, client, tenantID, matchedRow, data)
				record["export_slips"] = slips
				if !fresh {
					record["export_slips_unavailable"] = true
				}
				addOrderAppointments(ctx, client, []map[string]interface{}{record})
			}
			writeAuditLog(tenantID, permCtx, resource, scopeType, productGroups, search, http.StatusOK, 1, c.ClientIP())
			c.JSON(http.StatusOK, gin.H{
				"status":        "success",
				"source":        "cloudify_live",
				"resource":      "orders",
				"scope":         scopeType,
				"customer_code": permCtx.CustomerCode,
				"order_code":    getMapString(record, "order_id"),
				"count":         1,
				"orders":        []map[string]interface{}{record},
				"data":          []map[string]interface{}{record},
			})
			return
		}

		days := parseDaysFromSearch(search)
		if explicitDates || days > 0 || permCtx.AgentType == "public" {
			tuNgay, denNgay, days := orderFilter.Dates.cloudifyWindow(time.Now(), days)
			defaultToday := !explicitDates && days == 0
			// saorders/search accepts only the date window as input — it does
			// NOT support filtering by MA_KHACH_HANG. Per the official docs we
			// POST {TU_NGAY, DEN_NGAY} as a JSON body (no limit), pull the full
			// window, then filter by customer code client-side below.
			body := map[string]interface{}{
				"TU_NGAY":  tuNgay,
				"DEN_NGAY": denNgay,
			}
			data, err = searchCloudifyOrders(c.Request.Context(), client, ordersEndpoint, body)
			if err == nil {
				var filteredData []map[string]interface{}
				for _, item := range data {
					// MA_KHACH_HANG arrives as [id, "CODE - Name"]; orderCustomerCode
					// normalizes that (and legacy flat shapes) to the bare code.
					itemCustCode := orderCustomerCode(item)
					// A selected customer narrows the already authorized scope.
					if len(targetCodes) > 0 {
						if !codesContain(targetCodes, itemCustCode) {
							continue
						}
					} else if !isOrderAuthorized(itemCustCode, scopeType, ownCodes, allowedCodes) {
						continue
					}
					record := normalizeOrderRecord(item)
					if !orderFilter.Dates.includesOrder(record) {
						continue
					}
					if c.GetBool(zaloHandoverOrderQueryKey) {
						record["erp_row_id"], _ = orderRowID(item)
					}
					filteredData = append(filteredData, record)
				}
				data = filteredData

				writeAuditLog(tenantID, permCtx, resource, scopeType, productGroups, search, http.StatusOK, len(filteredData), c.ClientIP())
				resp := orderCreationSummary(filteredData, days, tuNgay, denNgay, defaultToday)
				if days == 0 && !c.GetBool(zaloHandoverOrderQueryKey) {
					addOrderAppointments(c.Request.Context(), client, resp["orders"].([]map[string]interface{}))
				}
				resp["source"] = "cloudify_live"
				resp["scope"] = scopeType
				resp["customer_code"] = permCtx.CustomerCode
				// When a private query targeted specific customers, surface the
				// scope-approved codes so the LLM can name whose orders these are.
				if len(targetCodes) > 0 {
					resp["customer_codes"] = targetCodes
				}
				// Short replies such as "5 ngày" continue this signed chat's
				// lookup even in groups where the classifier has no history.
				if defaultToday && !c.GetBool(zaloHandoverOrderQueryKey) && permCtx.ChannelID != "" && permCtx.ZaloUserID != "" {
					key := engine.BuildSessionKey(permCtx.ChannelID, permCtx.ZaloUserID, permCtx.ZaloGroupID)
					engine.StoreAwaitingFollowup(c.Request.Context(), key, orderCustomerSessionTimeout())
				}
				c.JSON(http.StatusOK, resp)
				return
			}
		} else {
			// Staff can still choose a recent window after identifying the
			// customer scope. Keep the existing direct Zalo prompt.
			promptText := "Bạn muốn xem các đơn hàng phát sinh trong khoảng thời gian nào? Vui lòng nhắn: \"3 ngày gần đây\", \"5 ngày gần đây\" hoặc \"7 ngày gần đây\"."

			if adapter, _, adapterErr := loadZaloOAAdapterFor(tenantID, permCtx); adapterErr != nil {
				log.Printf("[orders_query] cannot send date-range prompt: %v", adapterErr)
				recordPromptDelivery(c.Request.Context(), permCtx, promptText, adapterErr)
			} else {
				var matchedGroup models.CRMGroup
				// The worker signs the exact chat (channel + group) into the token;
				// resolveZaloGroupID honours it so a 1:1 question is never answered in a group.
				matchedGroup.ZaloGroupID = resolveZaloGroupID(tenantID, permCtx)
				hasGroup := matchedGroup.ZaloGroupID != ""
				var sendErr error
				if hasGroup {
					sendErr = adapter.SendGroupMessage(c.Request.Context(), matchedGroup.ZaloGroupID, promptText)
				} else {
					sendErr = adapter.SendMessage(c.Request.Context(), permCtx.ZaloUserID, promptText)
				}
				recordPromptDelivery(c.Request.Context(), permCtx, promptText, sendErr)
				if sendErr != nil {
					log.Printf("[orders_query] failed to send date-range prompt to %s: %v", permCtx.ZaloUserID, sendErr)
				} else {
					log.Printf("[orders_query] sent đơn hàng date-range prompt to %s", permCtx.ZaloUserID)
				}
			}

			c.JSON(http.StatusOK, gin.H{
				"status":           "success",
				"is_orders_prompt": true,
				"data":             []map[string]interface{}{},
				"message":          "zalo_rich_message_sent_directly",
				"count":            0,
			})
			return
		}
	case "customers":
		if scopeType == "own" {
			// 1. Resolve the caller's full mã KH set. A store owner with several
			//    shops returns one profile per shop so the LLM can present them
			//    grouped by mã/tên cửa hàng.
			ownCodes := resolveOwnCustomerCodes(permCtx, tenantID)
			if len(ownCodes) == 0 && permCtx.ZaloUserID != "" && !permCtx.PersonalZalo {
				var customerRec models.ZaloCustomer
				if err := db.DB.Where("tenant_id = ? AND zalo_user_id = ? AND status = ?", tenantID, permCtx.ZaloUserID, "approved").First(&customerRec).Error; err == nil {
					ownCodes = db.GetZaloCustomerCodes(tenantID, customerRec.ID, customerRec.CustomerCode)
				}
			}

			if len(ownCodes) > 0 {
				cfg, _ := config.Load()

				const customPath = "partner/search"

				var aggregated []map[string]interface{}
				var lastErr error
				for _, rawCode := range ownCodes {
					customerCode := leadingCustomerCode(rawCode)
					if customerCode == "" {
						continue
					}
					// 2. Resolve ten_khach_hang from the local MySQL cache first
					//    (cached_customers, tenant-scoped), Postgres on a miss.
					var tenKhachHang string
					var cachedRec models.CachedCustomer
					if err := db.DB.Where("tenant_id = ? AND ma = ?", tenantID, customerCode).First(&cachedRec).Error; err == nil && cachedRec.HO_VA_TEN != "" {
						tenKhachHang = cachedRec.HO_VA_TEN
					} else if name, errName := db.GetCloudifyCustomerNameByCode(cfg.PostgresURL, customerCode); errName == nil {
						tenKhachHang = name
					} else {
						lastErr = fmt.Errorf("failed to fetch cloudify customer name for code %s: %w", customerCode, errName)
						continue
					}
					if tenKhachHang == "" {
						lastErr = fmt.Errorf("cloudify customer name is empty for code %s", customerCode)
						continue
					}

					// 3. partner/search by name, then keep only the matching code.
					apiData, errCall := client.SearchCustomEndpointWithBody(customPath, map[string]interface{}{
						"name":  tenKhachHang,
						"limit": 1000,
					})
					if errCall != nil {
						lastErr = errCall
						continue
					}
					for _, item := range apiData {
						maVal := getMapString(item, "MA", "ma", "name", "code")
						if strings.EqualFold(maVal, customerCode) {
							aggregated = append(aggregated, map[string]interface{}{
								"customer_code":  customerCode,
								"ten_khach_hang": tenKhachHang,
								"dia_chi":        getMapString(item, "DIA_CHI", "dia_chi", "address"),
								"dien_thoai":     getMapString(item, "DIEN_THOAI", "dien_thoai", "phone"),
								"create_date":    getMapString(item, "create_date", "CREATE_DATE"),
							})
						}
					}
				}
				data = aggregated
				// Surface an error only when every code failed to produce data.
				if len(aggregated) == 0 && lastErr != nil {
					err = lastErr
				}
			} else {
				err = fmt.Errorf("customer code is empty or unverified")
			}
		} else {
			partnerCtx := context.Background()
			if permCtx.NoChat() {
				// The run's deadline: a read that outlives it would outlive the
				// lease too, and the task would run twice.
				partnerCtx = c.Request.Context()
			}
			data, err = client.SearchPartnersContext(partnerCtx, search, limit)
			if err == nil && permCtx.AgentType == agents.TierPrivate && scopeType == "all" {
				data = withMissedCustomers(partnerCtx, tenantID, search, limit, data)
			}
		}
	case "debt":
		exactGroupDebtCodes := permCtx.PersonalZalo && permCtx.AgentType == "public" && permCtx.ZaloGroupID != "" && scopeType == "own"
		// Shared across the private debt-by-customer state machine (below) and
		// the legacy resolution that follows: the resolved customer codes and a
		// flag marking that the private driver already produced them (so the
		// legacy block is skipped and does not re-resolve the period word).
		var targetCustomerCodes []string
		privateDebtResolved := false

		if isGenericDebtSearch(search) {
			// PRIVATE bot: a bare "công nợ" names no customer yet, and staff must
			// scope debt to a customer. Ask WHICH CUSTOMER first (not the period) so
			// the order is customer → period, matching the private state machine
			// below. The public/own bot keeps asking the period straight away
			// because a customer only ever sees their own ledger. Sending the
			// customer prompt here (same zalo_rich_message_sent_directly shape) is
			// also what makes the worker store the awaiting-followup marker, so the
			// staff member's next reply ("S001") is forced IN_SCOPE instead of being
			// dropped as CASUAL by the intent classifier.
			if permCtx.AgentType == "private" && partnerID == "" {
				if errPrompt := sendDebtCustomerPrompt(c.Request.Context(), tenantID, permCtx); errPrompt != nil {
					log.Printf("[debt_query] cannot send customer prompt (generic private) to %s: %v", permCtx.ZaloUserID, errPrompt)
				} else {
					log.Printf("[debt_query] sent công nợ customer prompt (generic private) to %s", permCtx.ZaloUserID)
				}
				c.JSON(http.StatusOK, gin.H{
					"status":         "success",
					"is_debt_prompt": true,
					"data":           []map[string]interface{}{},
					"message":        "zalo_rich_message_sent_directly",
					"count":          0,
				})
				return
			}

			promptText := debtPeriodPromptText
			if permCtx.PersonalZalo && permCtx.AgentType == "private" && partnerID != "" {
				code, resolveErr := resolveCustomerCodeFromPartnerID(client, partnerID)
				if resolveErr != nil {
					err = resolveErr
					break
				}
				storeDebtCustomerState(c.Request.Context(), tenantID, permCtx, engine.DebtCustomerState{
					Stage: engine.DebtCustomerStagePeriod, Codes: []string{code},
				})
			}

			// Deliver the period question to the customer ourselves, exactly like
			// the inventory dòng-vs-SKU picker above. The Langflow agent only ever
			// gets a [RICH_MESSAGE_SENT] sentinel back, so if we merely return the
			// rich payload (the old behaviour) nobody sends it and the customer
			// never sees the "tháng này / tháng trước / quý này" question.
			if adapter, _, adapterErr := loadZaloOAAdapterFor(tenantID, permCtx); adapterErr != nil {
				log.Printf("[debt_query] cannot send period prompt: %v", adapterErr)
				recordPromptDelivery(c.Request.Context(), permCtx, promptText, adapterErr)
			} else {
				var matchedGroup models.CRMGroup
				// The worker signs the exact chat (channel + group) into the token;
				// resolveZaloGroupID honours it so a 1:1 question is never answered in a group.
				matchedGroup.ZaloGroupID = resolveZaloGroupID(tenantID, permCtx)
				hasGroup := matchedGroup.ZaloGroupID != ""
				var sendErr error
				if hasGroup {
					sendErr = adapter.SendGroupMessage(c.Request.Context(), matchedGroup.ZaloGroupID, promptText)
				} else {
					sendErr = adapter.SendMessage(c.Request.Context(), permCtx.ZaloUserID, promptText)
				}
				recordPromptDelivery(c.Request.Context(), permCtx, promptText, sendErr)
				if sendErr != nil {
					log.Printf("[debt_query] failed to send period prompt to %s: %v", permCtx.ZaloUserID, sendErr)
				} else {
					log.Printf("[debt_query] sent công nợ period prompt to %s", permCtx.ZaloUserID)
				}
			}

			c.JSON(http.StatusOK, gin.H{
				"status":         "success",
				"is_debt_prompt": true,
				"data":           []map[string]interface{}{},
				"message":        "zalo_rich_message_sent_directly",
				"count":          0,
			})
			return
		}

		// PRIVATE bot only: a debt query that references a customer generically
		// ("công nợ của khách hàng") with no code/name yet → ask for the code/name
		// ourselves. Returning the same shape as the period prompt makes the agent
		// reply [RICH_MESSAGE_SENT], so the worker stores the awaiting-followup
		// marker and the staff member's next turn ("S001") is not dropped as CASUAL.
		if permCtx.AgentType == "private" && partnerID == "" && isPrivateDebtCustomerQuery(search) {
			if errPrompt := sendDebtCustomerPrompt(c.Request.Context(), tenantID, permCtx); errPrompt != nil {
				log.Printf("[debt_query] cannot send customer prompt to %s: %v", permCtx.ZaloUserID, errPrompt)
			} else {
				log.Printf("[debt_query] sent công nợ customer prompt to %s", permCtx.ZaloUserID)
			}
			c.JSON(http.StatusOK, gin.H{
				"status":         "success",
				"is_debt_prompt": true,
				"data":           []map[string]interface{}{},
				"message":        "zalo_rich_message_sent_directly",
				"count":          0,
			})
			return
		}

		// PRIVATE bot "debt by customer" flow. The staff member names a customer,
		// the backend resolves it against the local cache + scope, then asks which
		// PERIOD (tháng này / tháng trước / quý này) before returning the ledger —
		// instead of silently defaulting to the current month. Carried across turns
		// via the debt-customer session state. Mirrors the orders-by-customer flow
		// in erp_orders_private.go. Placed AFTER the generic/customer prompts above
		// because a continuation reply (a bare code, or a period word) matches
		// neither, so it always reaches this driver. See docs/admin/debt-query-flow.md.
		if permCtx.AgentType == "private" && partnerID == "" {
			ctxReq := c.Request.Context()
			ownCodes := ownCustomerCodesLeading(permCtx, tenantID)
			var allowedDebtCodes []string
			if scopeType == "assigned" {
				var groupIDs []string
				for _, grp := range permCtx.Groups {
					groupIDs = append(groupIDs, grp.GroupID)
				}
				allowedDebtCodes, _ = resolveGroupCustomerCodes(tenantID, groupIDs)
			}
			debtPromptResponse := func() {
				c.JSON(http.StatusOK, gin.H{
					"status":         "success",
					"is_debt_prompt": true,
					"data":           []map[string]interface{}{},
					"message":        "zalo_rich_message_sent_directly",
					"count":          0,
				})
			}
			pushDebtPrompt := func(text string) {
				if err := sendPrivateDebtPrompt(ctxReq, tenantID, permCtx, text); err != nil {
					log.Printf("[debt_query] failed to send private debt prompt to %s: %v", permCtx.ZaloUserID, err)
				}
			}
			// pushDebtPickPrompt sends the multi-match prompt enumerating the
			// candidate codes/names so staff can pick a concrete code (e.g.
			// "S001_1") or reply "tất cả" — never just the ambiguous prefix again.
			pushDebtPickPrompt := func(codes []string) {
				if err := sendDebtCustomerPickPrompt(ctxReq, tenantID, permCtx, codes); err != nil {
					log.Printf("[debt_query] failed to send private debt pick prompt to %s: %v", permCtx.ZaloUserID, err)
				}
			}

			state, hasState := takeDebtCustomerState(ctxReq, tenantID, permCtx)
			if hasState && permCtx.PersonalZalo {
				state.Codes = scopeApprovedDebtCodes(state.Codes, scopeType, ownCodes, allowedDebtCodes)
				hasState = len(state.Codes) != 0
			}
			_, _, hasPeriod := parseDebtPeriodFromSearch(search)
			customerSearch := strings.TrimSpace(debtPeriodPhrase.ReplaceAllString(search, " "))
			customerTokens := tokenizeCustomerQuery(customerSearch)
			namedCustomer := len(customerTokens) > 0 && !(hasPeriod && allCustomersReplyWords[foldDebtSearch(strings.Join(customerTokens, " "))])
			if permCtx.PersonalZalo && !hasState && hasPeriod && strings.Trim(customerSearch, " .,;:?!") == "" {
				// A bare period is a continuation. If its customer selection expired
				// or could not be stored, ask again before reading any ledger.
				pushDebtPrompt(debtCustomerPromptText)
				debtPromptResponse()
				return
			}
			if hasPeriod && namedCustomer {
				// A newly named customer takes precedence over a previous pick.
				// A missing or ambiguous match must not widen to the whole ledger.
				hasState = false
			}
			if hasState {
				switch state.Stage {
				case engine.DebtCustomerStagePick:
					// "tất cả" is the explicit escape: keep every previously-matched
					// code and advance straight to the period step, so a token that
					// maps to several sub-accounts (e.g. "S001" → S001_1, S001_2) can
					// always terminate the pick loop. This reproduces the old "show
					// both" behaviour but now still asks the period first.
					if isAllCustomersReply(search) {
						storeDebtCustomerState(ctxReq, tenantID, permCtx, engine.DebtCustomerState{Stage: engine.DebtCustomerStagePeriod, Codes: state.Codes})
						pushDebtPrompt(debtPeriodPromptText)
						debtPromptResponse()
						return
					}
					// An EXACT pick of a listed code wins outright, before the LIKE
					// resolve below. The candidate codes were already scope-approved
					// when stored, and a code that is a PREFIX of its siblings
					// ("S001" alongside "S001_1"/"S001_2") can never narrow through
					// the substring LIKE in resolveDebtCustomerCodes — so without
					// this, picking exactly the code the prompt offered re-lists the
					// same codes forever (the reported loop).
					if exact := exactCustomerCodePick(search, state.Codes); exact != "" {
						storeDebtCustomerState(ctxReq, tenantID, permCtx, engine.DebtCustomerState{Stage: engine.DebtCustomerStagePeriod, Codes: []string{exact}})
						pushDebtPrompt(debtPeriodPromptText)
						debtPromptResponse()
						return
					}
					// Otherwise this turn names the customer to use. Resolve the reply
					// against the cache + scope DIRECTLY (not constrained to the
					// offered set) so any in-scope code advances; the prompt now lists
					// the real candidate codes so staff can pick one.
					chosen := scopeApprovedDebtCodes(resolveDebtCustomerCodes(tenantID, search), scopeType, ownCodes, allowedDebtCodes)
					switch {
					case len(chosen) == 0:
						storeDebtCustomerState(ctxReq, tenantID, permCtx, state)
						pushDebtPickPrompt(state.Codes)
						debtPromptResponse()
						return
					case len(chosen) > 1:
						storeDebtCustomerState(ctxReq, tenantID, permCtx, engine.DebtCustomerState{Stage: engine.DebtCustomerStagePick, Codes: chosen})
						pushDebtPickPrompt(chosen)
						debtPromptResponse()
						return
					}
					// Exactly one customer resolved — advance to the period step.
					storeDebtCustomerState(ctxReq, tenantID, permCtx, engine.DebtCustomerState{Stage: engine.DebtCustomerStagePeriod, Codes: chosen})
					pushDebtPrompt(debtPeriodPromptText)
					debtPromptResponse()
					return
				case engine.DebtCustomerStagePeriod:
					if _, _, isPeriod := parseDebtPeriodFromSearch(search); isPeriod {
						// Period supplied — replay the scope-approved codes and
						// fall through to the query (period parsed from search).
						targetCustomerCodes = state.Codes
						privateDebtResolved = true
					} else {
						storeDebtCustomerState(ctxReq, tenantID, permCtx, state)
						pushDebtPrompt(debtPeriodPromptText)
						debtPromptResponse()
						return
					}
				}
			} else if namedCustomer {
				approved := scopeApprovedDebtCodes(resolveCachedCustomerCodesFromTokens(tenantID, customerTokens), scopeType, ownCodes, allowedDebtCodes)
				switch {
				case len(approved) == 0:
					// Nothing in scope — ask again for a code/name (the legacy
					// safety net's behaviour, kept here for the resolved path).
					pushDebtPrompt(debtCustomerPromptText)
					debtPromptResponse()
					return
				case len(approved) > 1:
					storeDebtCustomerState(ctxReq, tenantID, permCtx, engine.DebtCustomerState{Stage: engine.DebtCustomerStagePick, Codes: approved})
					pushDebtPickPrompt(approved)
					debtPromptResponse()
					return
				}
				if !hasPeriod {
					storeDebtCustomerState(ctxReq, tenantID, permCtx, engine.DebtCustomerState{Stage: engine.DebtCustomerStagePeriod, Codes: approved})
					pushDebtPrompt(debtPeriodPromptText)
					debtPromptResponse()
					return
				}
				targetCustomerCodes = approved
				privateDebtResolved = true
			}
		}

		if !privateDebtResolved {
			if exactGroupDebtCodes {
				// Cloudify matches the full MA. Linked accounts sharing a leading
				// code can have separate ledgers, so send every signed group code.
				targetCustomerCodes = permCtx.CustomerCodes
			} else if scopeType == "own" {
				// Owner of multiple shops → all their mã KH, joined into
				// DS_KHACH_HANG so the ledger aggregates across shops.
				if ownCodes := resolveOwnCustomerCodes(permCtx, tenantID); len(ownCodes) > 0 {
					targetCustomerCodes = ownCodes
				}
			} else {
				if partnerID != "" {
					code, errCode := resolveCustomerCodeFromPartnerID(client, partnerID)
					if errCode != nil {
						err = errCode
						break
					}
					targetCustomerCodes = []string{code}
				} else if search != "" {
					_, _, isPeriod := parseDebtPeriodFromSearch(search)
					if !isPeriod {
						// PRIVATE bot: resolve the customer code/name against the local
						// MySQL cache (cached_customers) first — fast, no ERP round-trip.
						if permCtx.AgentType == "private" {
							targetCustomerCodes = resolveCustomerCodesFromCache(tenantID, search)
						}
						// Fallback to the live ERP lookup on a cache miss (also the only
						// path for non-private scopes) — preserves the original behaviour.
						if len(targetCustomerCodes) == 0 {
							partners, errPartners := client.SearchPartners(search, 5)
							if errPartners == nil {
								for _, p := range partners {
									maVal := getMapString(p, "MA", "code", "ma")
									if maVal != "" {
										targetCustomerCodes = append(targetCustomerCodes, maVal)
									}
								}
							}
						}
					}
				}

				if len(targetCustomerCodes) == 0 && scopeType == "assigned" {
					var groupIDs []string
					for _, grp := range permCtx.Groups {
						groupIDs = append(groupIDs, grp.GroupID)
					}
					targetCustomerCodes, _ = resolveGroupCustomerCodes(tenantID, groupIDs)
				}
			}

			// PRIVATE bot safety net: a specific code/name that resolved to nothing
			// (cache miss + ERP miss) must NOT fall through with an empty DS_KHACH_HANG,
			// which would return EVERY customer's debt. Ask again for the code/name
			// instead. Period queries are exempt — they legitimately span all customers.
			if permCtx.AgentType == "private" && partnerID == "" && len(targetCustomerCodes) == 0 {
				if _, _, isPeriod := parseDebtPeriodFromSearch(search); !isPeriod {
					if errPrompt := sendDebtCustomerPrompt(c.Request.Context(), tenantID, permCtx); errPrompt != nil {
						log.Printf("[debt_query] cannot send customer prompt to %s: %v", permCtx.ZaloUserID, errPrompt)
					} else {
						log.Printf("[debt_query] sent công nợ customer prompt (unresolved) to %s", permCtx.ZaloUserID)
					}
					c.JSON(http.StatusOK, gin.H{
						"status":         "success",
						"is_debt_prompt": true,
						"data":           []map[string]interface{}{},
						"message":        "zalo_rich_message_sent_directly",
						"count":          0,
					})
					return
				}
			}
		} // end if !privateDebtResolved

		// An empty DS_KHACH_HANG makes Cloudify return EVERY customer's ledger.
		// A customer-facing (public) call must always name its own codes; with
		// none resolved there is nothing they may see.
		if permCtx.AgentType != "private" && len(targetCustomerCodes) == 0 {
			writeAuditLog(tenantID, permCtx, resource, scopeType, productGroups, search, http.StatusForbidden, 0, c.ClientIP())
			c.JSON(http.StatusForbidden, gin.H{
				"error":   "forbidden_scope",
				"message": "Tài khoản Zalo này chưa được gắn mã khách hàng nên chưa tra được công nợ. Vui lòng liên hệ nhân viên.",
			})
			return
		}

		tuNgay, denNgay, _ := parseDebtPeriodFromSearch(search)
		if tuNgay == "" || denNgay == "" {
			tuNgay, denNgay, _ = parseDebtPeriodFromSearch("công nợ tháng này")
		}

		branchName := "BBI NỘI BỘ"
		var branchSetting models.AppSetting
		if errSetting := db.DB.Where("tenant_id = ? AND setting_key = 'erp_branch_name'", tenantID).First(&branchSetting).Error; errSetting == nil && branchSetting.ValuePlain != "" {
			branchName = branchSetting.ValuePlain
		}

		debtEndpoint := "th_cong_no_phai_thu/search"
		params := map[string]string{
			"CHI_NHANH":                           branchName,
			"TU_NGAY":                             tuNgay,
			"DEN_NGAY":                            denNgay,
			"BAO_GOM_SO_LIEU_CHI_NHANH_PHU_THUOC": "true",
			"DS_KHACH_HANG":                       strings.Join(targetCustomerCodes, ","),
		}
		data, err = client.SearchCustomEndpointContext(c.Request.Context(), debtEndpoint, params)

		if err == nil && data != nil {
			mappedData := make([]map[string]interface{}, 0, len(data))
			for _, item := range data {
				row := mapDebtItemForLLM(item)
				code := getMapString(row, "MA_KHACH_HANG")
				if exactGroupDebtCodes {
					if !slices.Contains(targetCustomerCodes, strings.TrimSpace(code)) {
						continue
					}
				} else if len(targetCustomerCodes) > 0 && !codesContain(targetCustomerCodes, code) {
					continue
				}
				mappedData = append(mappedData, row)
			}
			data = mappedData
		}
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": "unknown_resource"})
		writeAuditLog(tenantID, permCtx, resource, scopeType, productGroups, search, http.StatusBadRequest, 0, c.ClientIP())
		return
	}

	if err != nil {
		noteERPToolFailure(c.Request.Context(), err)
		log.Printf("[erp_query_error] tenant=%s resource=%s search=%s error=%v", tenantID, resource, search, err)
		message := "Chưa thể tra đơn hàng từ Cloudify ERP. Vui lòng thử lại sau."
		if resource != "orders" {
			message = fmt.Sprintf("Không thể lấy dữ liệu từ Cloudify ERP: %s", err.Error())
		}
		c.JSON(http.StatusBadGateway, gin.H{
			"error":   "erp_upstream_error",
			"message": message,
		})
		writeAuditLog(tenantID, permCtx, resource, scopeType, productGroups, search, http.StatusBadGateway, 0, c.ClientIP())
		return
	}

	if data == nil {
		data = []map[string]interface{}{}
	}

	if resource == "inventory" {
		for i, p := range data {
			sku := getMapString(p, "code", "ma_hang", "ma", "product_code", "MA_HANG", "MA")
			group, brandName := getProductGroupAndBrandFromAstra(c.Request.Context(), tenantID, sku)
			data[i]["list_ten_nhom_vthh"] = group
			// Enrich brand so the brand boundary below is fail-closed on the
			// single-SKU path (stock records don't carry nhan_hieu_name natively).
			if _, ok := data[i]["nhan_hieu_name"]; !ok {
				data[i]["nhan_hieu_name"] = brandName
			}
		}
		data = filterWarehouseProducts(data, productGroups, brandFilter, allBrands)
	}

	if resource == "customers" && permCtx.AgentType != "private" && scopeType == "assigned" {
		var groupIDs []string
		for _, grp := range permCtx.Groups {
			groupIDs = append(groupIDs, grp.GroupID)
		}
		allowedCodes, _ := resolveGroupCustomerCodes(tenantID, groupIDs)

		var filteredCustomers []map[string]interface{}
		for _, cust := range data {
			codeVal := getMapString(cust, "MA", "code", "ma")
			codeLower := strings.ToLower(codeVal)

			matched := false
			for _, ac := range allowedCodes {
				if strings.ToLower(ac) == codeLower {
					matched = true
					break
				}
			}
			if matched {
				filteredCustomers = append(filteredCustomers, cust)
			}
		}
		data = filteredCustomers
	}

	writeAuditLog(tenantID, permCtx, resource, scopeType, productGroups, search, http.StatusOK, len(data), c.ClientIP())

	response := gin.H{
		"status":   "success",
		"data":     data,
		"source":   "cloudify_live",
		"resource": resource,
		"count":    len(data),
	}
	if resource == "inventory" {
		response["stock_metric"] = "available"
		if hideStockQuantity(permCtx) {
			response["stock_visibility"] = "status_only"
		}
	}
	c.JSON(http.StatusOK, response)
}

// inventoryStockSet is the available stock of a list of SKUs read in one go
// (LIST_MA_HANG) before a handler walks the list.
type inventoryStockSet struct {
	totals map[string]float64
	err    error
}

// loadInventoryStock reads the stock of the SKU field of rows in as few
// Cloudify requests as possible.
func loadInventoryStock(ctx context.Context, client *pkg.CloudifyClient, rows []map[string]interface{}, keys ...string) inventoryStockSet {
	skus := make([]string, 0, len(rows))
	for _, row := range rows {
		if sku := strings.TrimSpace(getMapString(row, keys...)); sku != "" {
			skus = append(skus, sku)
		}
	}
	totals, err := engine.WarehouseAvailableStock(ctx, client, skus)
	return inventoryStockSet{totals: totals, err: err}
}

// get is the stock of one SKU, or why it could not be read.
func (s inventoryStockSet) get(sku string) (float64, error) {
	if stock, ok := s.totals[strings.TrimSpace(sku)]; ok {
		return stock, nil
	}
	if s.err != nil {
		return 0, s.err
	}
	return 0, fmt.Errorf("no available stock data for SKU")
}

// maxVariantStockEnrichment caps how many variant SKUs get a live stock lookup
// in one product_variants(include_stock=true) response. It is a fan-out safety
// limit only — never a flow decision — so a colour with an unusually long size
// run can't trigger an unbounded burst of ERP calls. Cached SKUs are cheap on
// repeat, so a normal size run (S..XXL) stays well under this.
const maxVariantStockEnrichment = 12

// enrichVariantsWithLiveStock attaches a "ton_kho" field to each variant row in
// place by resolving its live ERP stock in one batched read. It powers
// the colour-only "còn size nào / tồn các size" answer: one product_variants call
// returns every size already paired with its quantity, so the agent needs no
// per-SKU inventory round trips. A per-SKU lookup error is logged and that row is
// left without ton_kho rather than failing the whole response.
func enrichVariantsWithLiveStock(ctx context.Context, client *pkg.CloudifyClient, tenantID string, rows []map[string]interface{}) {
	enrichVariantRowsWithStockVisibility(ctx, client, tenantID, rows, false)
}

func enrichVariantRowsWithStock(ctx context.Context, client *pkg.CloudifyClient, tenantID string, rows []map[string]interface{}) {
	enrichVariantRowsWithStockVisibility(ctx, client, tenantID, rows, false)
}

func enrichVariantRowsWithStockVisibility(ctx context.Context, client *pkg.CloudifyClient, tenantID string, rows []map[string]interface{}, hideQuantity bool) {
	rows = rows[:min(len(rows), maxVariantStockEnrichment)]
	skus := make([]string, len(rows))
	for i, row := range rows {
		skus[i] = strings.TrimSpace(getFirstNonEmptyMapString(row, "ma", "MA", "ma_hang"))
	}
	totals, err := engine.WarehouseAvailableStock(ctx, client, skus)
	if err != nil {
		log.Printf("[erp_query] include_stock lookup incomplete tenant=%s: %v", tenantID, err)
	}
	for i, row := range rows {
		if stock, ok := totals[skus[i]]; ok {
			if hideQuantity {
				delete(row, "TON_KHO")
				delete(row, "ton_kho")
				delete(row, "stock")
				row["in_stock"] = stock > 0
				row["stock_status"] = stockStatusLabel(stock)
			} else {
				row["ton_kho"] = stock
			}
		}
	}
}

func respondWithMockDataV2(c *gin.Context, resource, search string, limit int, allowedGroups []string, scopeType string, customerCode string, tenantID string, groups []engine.GroupPermission, zaloUserID, agentType string, orderFilter orderLookupFilter) {
	searchLower := strings.ToLower(search)

	isGroupAllowed := func(groupName string) bool {
		if len(allowedGroups) == 0 {
			return true
		}
		gLower := strings.ToLower(groupName)
		for _, allowed := range allowedGroups {
			if strings.Contains(gLower, allowed) || strings.Contains(allowed, gLower) {
				return true
			}
		}
		return false
	}

	var allowedCodes []string
	var groupIDs []string
	for _, gp := range groups {
		groupIDs = append(groupIDs, gp.GroupID)
	}
	if scopeType == "assigned" {
		allowedCodes, _ = resolveGroupCustomerCodes(tenantID, groupIDs)
	}

	switch resource {
	case "products":
		allProducts := []gin.H{
			{"code": "SP001", "name": "Nguyên Đầu Bò Mỹ", "group": "Nguyên Đầu", "price": 280000, "unit": "kg"},
			{"code": "SP002", "name": "Nguyên Đầu Heo Tươi", "group": "Nguyên Đầu", "price": 140000, "unit": "kg"},
			{"code": "SP003", "name": "Nửa Đầu Bò Úc", "group": "Nửa Đầu", "price": 165000, "unit": "kg"},
			{"code": "SP004", "name": "Nửa Đầu Heo Đông Lạnh", "group": "Nửa Đầu", "price": 85000, "unit": "kg"},
			{"code": "SP005", "name": "Ba Chỉ Bò Cuộn", "group": "Thịt Bò", "price": 199000, "unit": "khay"},
			{"code": "SP006", "name": "Sườn Non Heo", "group": "Thịt Heo", "price": 160000, "unit": "kg"},
		}
		var filtered []gin.H
		for _, p := range allProducts {
			name := strings.ToLower(p["name"].(string))
			code := strings.ToLower(p["code"].(string))
			if search != "" && !strings.Contains(name, searchLower) && !strings.Contains(code, searchLower) {
				continue
			}
			if !isGroupAllowed(p["group"].(string)) {
				continue
			}
			filtered = append(filtered, p)
			if len(filtered) >= limit {
				break
			}
		}
		c.JSON(http.StatusOK, gin.H{"status": "success", "data": filtered, "source": "mock_erp", "count": len(filtered)})

	case "inventory":
		allInventory := []gin.H{
			{"code": "SP001", "name": "Nguyên Đầu Bò Mỹ", "group": "Nguyên Đầu", "stock": 45.5, "unit": "kg", "warehouse": "Kho Lạnh Quận 7"},
			{"code": "SP002", "name": "Nguyên Đầu Heo Tươi", "group": "Nguyên Đầu", "stock": 120.0, "unit": "kg", "warehouse": "Kho Lạnh Quận 7"},
			{"code": "SP003", "name": "Nửa Đầu Bò Úc", "group": "Nửa Đầu", "stock": 12.0, "unit": "kg", "warehouse": "Kho Lạnh Bình Tân"},
			{"code": "SP005", "name": "Ba Chỉ Bò Cuộn", "group": "Thịt Bò", "stock": 350.0, "unit": "khay", "warehouse": "Kho Lạnh Quận 7"},
		}
		var filtered []gin.H
		for _, item := range allInventory {
			name := strings.ToLower(item["name"].(string))
			code := strings.ToLower(item["code"].(string))
			if search != "" && !strings.Contains(name, searchLower) && !strings.Contains(code, searchLower) {
				continue
			}
			if !isGroupAllowed(item["group"].(string)) {
				continue
			}
			row := make(gin.H, len(item)+1)
			for k, v := range item {
				row[k] = v
			}
			if agentType != "private" {
				qty, _ := row["stock"].(float64)
				delete(row, "stock")
				row["in_stock"] = qty > 0
				row["stock_status"] = stockStatusLabel(qty)
			}
			filtered = append(filtered, row)
			if len(filtered) >= limit {
				break
			}
		}
		resp := gin.H{"status": "success", "data": filtered, "source": "mock_erp", "count": len(filtered)}
		if agentType != "private" {
			resp["stock_visibility"] = "status_only"
		}
		c.JSON(http.StatusOK, resp)

	case "orders":
		if agentType == "public" && extractOrderCode(search) != "" {
			c.JSON(http.StatusBadRequest, gin.H{
				"status":   "error",
				"resource": "orders",
				"message":  "Không thể tra đơn theo mã khi chưa kết nối Cloudify ERP.",
			})
			return
		}
		days := parseDaysFromSearch(search)
		explicitDates := !orderFilter.Dates.From.IsZero()
		if !explicitDates && days == 0 && agentType != "public" {
			// Same as the live branch: deliver the prompt ourselves so the
			// customer actually receives the date-range question.
			promptText := "Bạn muốn xem các đơn hàng phát sinh trong khoảng thời gian nào? Vui lòng nhắn: \"3 ngày gần đây\", \"5 ngày gần đây\" hoặc \"7 ngày gần đây\"."

			if adapter, _, adapterErr := loadActiveZaloOAAdapter(tenantID); adapterErr != nil {
				log.Printf("[orders_query_mock] cannot send date-range prompt: %v", adapterErr)
			} else {
				var matchedGroup models.CRMGroup
				hasGroup := false
				for _, gp := range groups {
					if gp.GroupID != "private_bot" {
						if errGrp := db.DB.Where("id = ? AND tenant_id = ?", gp.GroupID, tenantID).First(&matchedGroup).Error; errGrp == nil && matchedGroup.ZaloGroupID != "" {
							hasGroup = true
							break
						}
					}
				}
				var sendErr error
				if hasGroup {
					sendErr = adapter.SendGroupMessage(c.Request.Context(), matchedGroup.ZaloGroupID, promptText)
				} else {
					sendErr = adapter.SendMessage(c.Request.Context(), zaloUserID, promptText)
				}
				if sendErr != nil {
					log.Printf("[orders_query_mock] failed to send date-range prompt to %s: %v", zaloUserID, sendErr)
				}
			}

			c.JSON(http.StatusOK, gin.H{
				"status":           "success",
				"is_orders_prompt": true,
				"data":             []map[string]interface{}{},
				"message":          "zalo_rich_message_sent_directly",
				"count":            0,
			})
			return
		}

		now := pkg.ToVN(time.Now())
		allOrders := []map[string]interface{}{
			{"order_id": "ORD-2026-001", "customer_name": "Nguyễn Văn A", "customer_code": "CUST-001", "status": "5", "status_name": "Đang giao", "total": 560000, "date": now.Format(time.DateOnly)},
			{"order_id": "ORD-2026-002", "customer_name": "Trần Thị B", "customer_code": "CUST-002", "status": "2", "status_name": "Hoàn thành", "total": 700000, "date": now.AddDate(0, 0, -4).Format(time.DateOnly)},
			{"order_id": "ORD-2026-003", "customer_name": "Lê Văn C", "customer_code": "CUST-003", "status": "2", "status_name": "Hoàn thành", "total": 1200000, "date": now.AddDate(0, 0, -6).Format(time.DateOnly)},
		}
		from, to, days := orderFilter.Dates.cloudifyWindow(now, days)
		cutoff := now.AddDate(0, 0, -days).Format(time.DateOnly)
		var filtered []map[string]interface{}
		for _, o := range allOrders {
			code := strings.ToLower(o["customer_code"].(string))
			if orderFilter.CustomerCode != "" && !strings.EqualFold(code, orderFilter.CustomerCode) {
				continue
			}

			if scopeType == "own" && !strings.EqualFold(code, customerCode) {
				continue
			}
			if scopeType == "assigned" {
				matched := false
				for _, ac := range allowedCodes {
					if strings.EqualFold(ac, code) {
						matched = true
						break
					}
				}
				if !matched {
					continue
				}
			}

			if !orderFilter.Dates.includesOrder(o) || (!explicitDates && getMapString(o, "date") < cutoff) {
				continue
			}

			filtered = append(filtered, o)
		}
		resp := orderCreationSummary(filtered, days, from, to, !explicitDates && days == 0)
		resp["source"] = "mock_erp"
		c.JSON(http.StatusOK, resp)

	case "customers":
		allCustomers := []gin.H{
			{"customer_id": "CUST-001", "name": "Nguyễn Văn A", "customer_code": "CUST-001", "phone": "0901234567", "tier": "Gold"},
			{"customer_id": "CUST-002", "name": "Trần Thị B", "customer_code": "CUST-002", "phone": "0987654321", "tier": "Platinum"},
		}
		var filtered []gin.H
		for _, cust := range allCustomers {
			name := strings.ToLower(cust["name"].(string))
			phone := cust["phone"].(string)
			code := strings.ToLower(cust["customer_code"].(string))

			if scopeType == "own" {
				if !strings.EqualFold(code, customerCode) {
					continue
				}
				record := gin.H{
					"dia_chi":     "MM18 Trường sơn, P.15, Q10, TP HCM",
					"dien_thoai":  phone,
					"create_date": "2024-05-15 08:30:00",
				}
				filtered = append(filtered, record)
				break
			}

			if scopeType == "assigned" {
				matched := false
				for _, ac := range allowedCodes {
					if strings.EqualFold(ac, code) {
						matched = true
						break
					}
				}
				if !matched {
					continue
				}
			}

			if search != "" && !strings.Contains(name, searchLower) && !strings.Contains(phone, searchLower) {
				continue
			}
			filtered = append(filtered, cust)
			if len(filtered) >= limit {
				break
			}
		}
		c.JSON(http.StatusOK, gin.H{"status": "success", "data": filtered, "source": "mock_erp", "count": len(filtered)})

	case "debt":
		tuNgay, denNgay, _ := parseDebtPeriodFromSearch(search)
		if tuNgay == "" || denNgay == "" {
			tuNgay, denNgay, _ = parseDebtPeriodFromSearch("công nợ tháng này")
		}

		mockData := []map[string]interface{}{
			{
				"MA_KHACH_HANG":              "BBI - Đoàn Lâm Khải",
				"TEN_KHACH_HANG":             "BBI - Đoàn Lâm Khải",
				"TAI_KHOAN_CONG_NO":          "131",
				"NO_SO_DU_DAU_KY":            1050000.0,
				"CO_SO_DU_DAU_KY":            0.0,
				"NO_SO_PHAT_SINH":            0.0,
				"CO_SO_PHAT_SINH":            0.0,
				"NO_SO_DU_CUOI_KY":           1050000.0,
				"CO_SO_DU_CUOI_KY":           0.0,
				"NO_TRUOC":                   1050000.0,
				"NO_TRONG":                   0.0,
				"NO_SAU":                     1050000.0,
				"tu_ngay":                    tuNgay,
				"den_ngay":                   denNgay,
				"NO_SO_DU_DAU_KY_QUY_DOI":    1050000.0,
				"CO_SO_DU_DAU_KY_QUY_DOI":    0.0,
				"NO_SO_QUY_DOI":              0.0,
				"CO_SO_QUY_DOI":              0.0,
				"NO_SO_DU_CUOI_KY_QUY_DOI":   1050000.0,
				"CO_SO_DU_CUOI_KY_QUY_DOI":   0.0,
				"NO_SO_DU_DAU_KY_NGUYEN_TE":  1050000.0,
				"CO_SO_DU_DAU_KY_NGUYEN_TE":  0.0,
				"NO_SO_PHAT_SINH_NGUYEN_TE":  0.0,
				"CO_SO_PHAT_SINH_NGUYEN_TE":  0.0,
				"NO_SO_DU_CUOI_KY_NGUYEN_TE": 1050000.0,
				"CO_SO_DU_CUOI_KY_NGUYEN_TE": 0.0,
			},
			{
				"MA_KHACH_HANG":              "BBI - Nguyễn Đăng Khoa",
				"TEN_KHACH_HANG":             "BBI - Nguyễn Đăng Khoa",
				"TAI_KHOAN_CONG_NO":          "131",
				"NO_SO_DU_DAU_KY":            630000.0,
				"CO_SO_DU_DAU_KY":            0.0,
				"NO_SO_PHAT_SINH":            0.0,
				"CO_SO_PHAT_SINH":            0.0,
				"NO_SO_DU_CUOI_KY":           630000.0,
				"CO_SO_DU_CUOI_KY":           0.0,
				"NO_TRUOC":                   630000.0,
				"NO_TRONG":                   0.0,
				"NO_SAU":                     630000.0,
				"tu_ngay":                    tuNgay,
				"den_ngay":                   denNgay,
				"NO_SO_DU_DAU_KY_QUY_DOI":    630000.0,
				"CO_SO_DU_DAU_KY_QUY_DOI":    0.0,
				"NO_SO_QUY_DOI":              0.0,
				"CO_SO_QUY_DOI":              0.0,
				"NO_SO_DU_CUOI_KY_QUY_DOI":   630000.0,
				"CO_SO_DU_CUOI_KY_QUY_DOI":   0.0,
				"NO_SO_DU_DAU_KY_NGUYEN_TE":  630000.0,
				"CO_SO_DU_DAU_KY_NGUYEN_TE":  0.0,
				"NO_SO_PHAT_SINH_NGUYEN_TE":  0.0,
				"CO_SO_PHAT_SINH_NGUYEN_TE":  0.0,
				"NO_SO_DU_CUOI_KY_NGUYEN_TE": 630000.0,
				"CO_SO_DU_CUOI_KY_NGUYEN_TE": 0.0,
			},
		}

		var filtered []map[string]interface{}
		for _, item := range mockData {
			itemCustCode := item["MA_KHACH_HANG"].(string)
			if scopeType == "own" && !strings.Contains(strings.ToLower(itemCustCode), strings.ToLower(customerCode)) {
				continue
			}
			filtered = append(filtered, item)
		}

		c.JSON(http.StatusOK, gin.H{
			"status": "success",
			"data":   filtered,
			"source": "mock_erp",
			"count":  len(filtered),
		})

	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": "unknown_resource"})
	}
}

func getProductBySkuFromAstraDB(ctx context.Context, tenantID, sku string) (map[string]interface{}, error) {
	cfg, _ := config.Load()
	apiEndpoint := cfg.AstraDBAPIEndpoint
	token := cfg.AstraDBToken
	keyspace := "cache_product"
	if cfg.AstraDBKeyspace != "" {
		keyspace = cfg.AstraDBKeyspace
	}
	collection := "erp_product_bbi"
	if cfg.AstraDBProductCollection != "" {
		collection = cfg.AstraDBProductCollection
	}

	var endpointSetting models.AppSetting
	if err := db.DB.Where("tenant_id = ? AND setting_key = ?", tenantID, "astradb_api_endpoint").First(&endpointSetting).Error; err == nil && endpointSetting.ValuePlain != "" {
		apiEndpoint = endpointSetting.ValuePlain
	}
	var tokenSetting models.AppSetting
	if err := db.DB.Where("tenant_id = ? AND setting_key = ?", tenantID, "astradb_token").First(&tokenSetting).Error; err == nil {
		if len(tokenSetting.ValueEncrypted) > 0 {
			if decrypted, err := pkg.Decrypt(tokenSetting.ValueEncrypted, cfg.EncryptionKey); err == nil {
				token = string(decrypted)
			}
		} else if tokenSetting.ValuePlain != "" {
			token = tokenSetting.ValuePlain
		}
	}
	var keyspaceSetting models.AppSetting
	if err := db.DB.Where("tenant_id = ? AND setting_key = ?", tenantID, "astradb_keyspace").First(&keyspaceSetting).Error; err == nil && keyspaceSetting.ValuePlain != "" {
		keyspace = keyspaceSetting.ValuePlain
	}
	var collectionSetting models.AppSetting
	if err := db.DB.Where("tenant_id = ? AND setting_key = ?", tenantID, "astradb_product_collection").First(&collectionSetting).Error; err == nil && collectionSetting.ValuePlain != "" {
		collection = collectionSetting.ValuePlain
	}

	if apiEndpoint == "" || token == "" {
		return nil, fmt.Errorf("Astra DB is not configured")
	}

	url := fmt.Sprintf("%s/api/json/v1/%s/%s", apiEndpoint, keyspace, collection)
	payload := map[string]interface{}{
		"findOne": map[string]interface{}{
			"filter": map[string]interface{}{
				"MA": sku,
			},
		},
	}
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, "POST", url, bytes.NewBuffer(bodyBytes))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Token", token)

	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		return nil, fmt.Errorf("Astra DB HTTP status %d", resp.StatusCode)
	}

	var astraResp struct {
		Data struct {
			Document map[string]interface{} `json:"document"`
		} `json:"data"`
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&astraResp); err != nil {
		return nil, err
	}

	if len(astraResp.Errors) > 0 {
		return nil, fmt.Errorf("Astra DB error: %s", astraResp.Errors[0].Message)
	}

	return astraResp.Data.Document, nil
}

// getProductGroupAndBrandFromAstra resolves BOTH the product group and the brand
// (nhãn hiệu) for a SKU from a single doc lookup, so the inventory final-stage
// enrichment can enforce the group and brand boundaries without doubling the
// per-SKU catalog reads. Tries an exact Astra doc lookup, then the cache search.
func getProductGroupAndBrandFromAstra(ctx context.Context, tenantID, sku string) (group, brand string) {
	if sku == "" {
		return "", ""
	}

	if doc, err := getProductBySkuFromAstraDB(ctx, tenantID, sku); err == nil && doc != nil {
		return getMapString(doc, "LIST_TEN_NHOM_VTHH", "list_ten_nhom_vthh", "group"),
			getMapString(doc, "NHAN_HIEU_NAME", "nhan_hieu_name")
	}

	products, err := searchProductsFromCache(ctx, tenantID, sku, 5)
	if err != nil || len(products) == 0 {
		return "", ""
	}
	for _, p := range products {
		if strings.EqualFold(getMapString(p, "MA", "code", "ma"), sku) {
			return getMapString(p, "LIST_TEN_NHOM_VTHH", "list_ten_nhom_vthh", "group"),
				getMapString(p, "NHAN_HIEU_NAME", "nhan_hieu_name")
		}
	}
	return getMapString(products[0], "LIST_TEN_NHOM_VTHH", "list_ten_nhom_vthh", "group"),
		getMapString(products[0], "NHAN_HIEU_NAME", "nhan_hieu_name")
}

// getProductByMaFromCache fetches a single SKU by its variant code (MA) from
// the local MySQL product cache. Used when an embedding fuzzy match pinpoints
// one variant (e.g. "ff800 trắng L"). Returns a one-element slice to stay
// shape-compatible with getProductsByMaChaFromCache callers.
func getProductByMaFromCache(ctx context.Context, tenantID, ma string) ([]map[string]interface{}, error) {
	var products []models.CachedProduct
	err := db.DB.WithContext(ctx).
		Where("tenant_id = ? AND ma = ?", tenantID, ma).
		Limit(1).
		Find(&products).Error
	if err != nil {
		return nil, fmt.Errorf("local MySQL cache query failed: %w", err)
	}
	return cachedProductsToMaps(products), nil
}

func getProductsByMaChaFromCache(ctx context.Context, tenantID, maCha string, scopes ...func(*gorm.DB) *gorm.DB) ([]map[string]interface{}, error) {
	var products []models.CachedProduct
	err := db.DB.WithContext(ctx).Scopes(scopes...).
		Where("tenant_id = ? AND ma_cha = ?", tenantID, maCha).
		Limit(100).
		Find(&products).Error
	if err != nil {
		return nil, fmt.Errorf("local MySQL cache query failed: %w", err)
	}
	return cachedProductsToMaps(products), nil
}

// cachedProductsToMaps converts cached product rows into the loosely-typed map
// representation the ERP handler and LLM-slimming helpers expect.
func cachedProductsToMaps(products []models.CachedProduct) []map[string]interface{} {
	var results []map[string]interface{}
	for _, p := range products {
		results = append(results, map[string]interface{}{
			"MA":                 p.MA,
			"ma":                 p.MA,
			"code":               p.MA,
			"ma_hang":            p.MA,
			"product_code":       p.MA,
			"TEN_DONG_BO_WEB":    p.TEN_DONG_BO_WEB,
			"TEN":                p.TEN,
			"ten":                p.TEN,
			"ten_hang":           p.TEN,
			"THUOC_TINH_1":       p.THUOC_TINH_1,
			"THUOC_TINH_2":       p.THUOC_TINH_2,
			"DON_GIA_BAN":        p.DON_GIA_BAN,
			"LINK_ANH":           p.LINK_ANH,
			"NHAN_HIEU_NAME":     p.NHAN_HIEU_NAME,
			"LIST_TEN_NHOM_VTHH": p.LIST_TEN_NHOM_VTHH,
			"KHO":                p.KHO,
			"MA_CHA":             p.MA_CHA,
			"ma_cha":             p.MA_CHA,
			"DVT":                p.DVT,
		})
	}
	return results
}

// dominantMaCha returns the MA_CHA that appears most across the given product
// rows, or "" when none of the rows carry a MA_CHA. Pure helper (no I/O) so the
// grouping logic stays unit-testable independent of the database.
func dominantMaCha(rows []map[string]interface{}) string {
	counts := make(map[string]int)
	for _, p := range rows {
		if maCha := getMapString(p, "MA_CHA", "ma_cha"); maCha != "" {
			counts[maCha]++
		}
	}
	var dominant string
	maxCount := 0
	for maCha, count := range counts {
		if count > maxCount {
			maxCount = count
			dominant = maCha
		}
	}
	return dominant
}

// classifyDominantMaCha decides whether an already-fetched list of product rows
// collapses to a single product line (MA_CHA) that has more than one variant —
// i.e. an inventory query should answer for the whole family rather than a
// single SKU. It applies the permission group filter, picks the dominant MA_CHA
// via dominantMaCha, then confirms through getProductsByMaChaFromCache that the
// line truly has >1 variant. Returns (maCha, true) for the family case.
//
// It reuses rows already fetched by the caller (no second cache/LLM lookup),
// replacing the former detectMaChaFromSearch which re-queried on the same
// keyword that the caller had just searched.
func classifyDominantMaCha(ctx context.Context, tenantID string, rows []map[string]interface{}, allowedGroups []string, allowedBrands []string, allBrands bool) (string, bool) {
	rows = filterProductsByBrands(filterProductsByGroups(rows, allowedGroups), allowedBrands, allBrands)
	if len(rows) == 0 {
		return "", false
	}
	dominant := dominantMaCha(rows)
	if dominant == "" {
		return "", false
	}
	allVariants, err := getProductsByMaChaFromCache(ctx, tenantID, dominant)
	if err == nil && len(allVariants) > 1 {
		return dominant, true
	}
	return "", false
}

// resolveMaChaFuzzy maps a free-text product query to a product match using the
// two-stage matcher shared by the products and inventory resources: embedding
// fuzzy first (cheap, robust to name variations), then the LLM list matcher as a
// fallback. Embedding is gated by ERP_EMBEDDING_FUZZY_ENABLED (default ON); when
// disabled, unavailable, or below the relevance floor it falls through to the
// LLM. Returns the matched variant code (ma), its parent family (maCha), and
// whether the embedding pinpointed a single specific SKU. The LLM stage only
// resolves a family, so it never reports specific=true. An all-empty return
// means neither stage matched.
//
// Callers decide how to use `specific`: the products resource ignores it (it
// always answers at the family level so price_range covers the whole line),
// while the inventory resource honours it to read one SKU's live stock instead
// of collapsing an already-resolved SKU back into a whole-line query.
//
// candidateScopes narrow the LLM stage's parent candidates (catalog callers
// pass engine.ExcludeDKCopies; the inventory caller keeps "_DK" stock parents).
func resolveMaChaFuzzy(ctx context.Context, tenantID, search string, candidateScopes ...func(*gorm.DB) *gorm.DB) (ma, maCha string, specific bool) {
	appCfg, cfgErr := config.Load()
	if cfgErr != nil {
		log.Printf("[resolve_macha_fuzzy] embedding fuzzy config load error: %v", cfgErr)
	} else if appCfg.ERPEmbeddingFuzzyEnabled {
		embedCfg := engine.ProductEmbeddingConfig{
			AstraEndpoint: appCfg.AstraDBAPIEndpoint,
			AstraToken:    appCfg.AstraDBToken,
			AstraKeyspace: appCfg.AstraDBKeyspace,
		}
		if match, embedErr := engine.FuzzyMatchProductWithEmbedding(ctx, embedCfg, tenantID, search); embedErr != nil {
			log.Printf("[resolve_macha_fuzzy] embedding fuzzy error: %v", embedErr)
		} else if match.MaCha != "" {
			return match.MA, match.MaCha, match.Specific
		}
	}

	m, llmErr := engine.MatchProductCodeWithLLM(ctx, tenantID, search, candidateScopes...)
	if llmErr != nil {
		log.Printf("[resolve_macha_fuzzy] LLM fuzzy match failed for '%s': %v", search, llmErr)
	} else if m != "" {
		log.Printf("[resolve_macha_fuzzy] LLM fuzzy matched '%s' → ma_cha '%s'", search, m)
		return "", m, false
	}

	return "", "", false
}

// searchProductsByWebNameFromCache resolves an inventory search keyword to cached
// product rows. It first probes for an exact SKU code (ma); on a miss it probes
// the local MySQL cache by LIKE (ten_dong_bo_web, then ten); on a further miss it
// falls back to the shared embedding→LLM matcher.
//
// When the embedding pinpoints a single specific SKU (the agent already resolved
// a child SKU and passed its code), the function returns that code as specificSKU
// and does NOT expand to the family. The inventory caller answers that one SKU's
// live stock directly, instead of collapsing the resolved SKU back into a
// whole-line query or a dòng-vs-SKU disambiguation prompt.
func searchProductsByWebNameFromCache(ctx context.Context, tenantID, keyword string) ([]map[string]interface{}, string, error) {
	var products []models.CachedProduct
	likePattern := "%" + keyword + "%"

	// Pass 0 — exact SKU code (ma). When the agent already resolved the question
	// to a specific child SKU (e.g. "Shiba đen bóng size XXL" → SP461294) and
	// passes that code as the search keyword, it is a fully-resolved single SKU,
	// NOT a web-name keyword. The LIKE/fuzzy passes below would treat the code as
	// a display-name keyword, miss on ten_dong_bo_web/ten, then fuzzy-expand it to
	// the parent ma_cha — returning every sibling SKU and firing the redundant
	// dòng-vs-SKU picker. Surface the code as specificSKU instead so the inventory
	// caller reads that one SKU's live stock directly. Indexed by idx_cp_tenant_ma,
	// so this is a cheap point lookup. Only short-circuits on an exact single
	// match; a bare web-name/model keyword ("FF901", "Shiba") never equals a SKU
	// code, so the existing passes stay unchanged.
	if trimmedKeyword := strings.TrimSpace(keyword); trimmedKeyword != "" {
		var exactSKU []models.CachedProduct
		if err := db.DB.WithContext(ctx).
			Where("tenant_id = ? AND ma = ?", tenantID, trimmedKeyword).
			Limit(2).
			Find(&exactSKU).Error; err != nil {
			return nil, "", fmt.Errorf("local MySQL cache exact-SKU query failed: %w", err)
		}
		if len(exactSKU) == 1 {
			log.Printf("[handler] exact SKU code match for keyword '%s' → SKU '%s' (skip web-name fuzzy, answer directly)", trimmedKeyword, exactSKU[0].MA)
			return nil, exactSKU[0].MA, nil
		}
	}

	// Pass 1 — ten_dong_bo_web (web-synced display name).
	err := db.DB.WithContext(ctx).
		Where("tenant_id = ? AND ten_dong_bo_web LIKE ?", tenantID, likePattern).
		Limit(100).
		Find(&products).Error
	if err != nil {
		return nil, "", fmt.Errorf("local MySQL cache web-name query failed: %w", err)
	}

	// Pass 2 — ten (ERP raw name). Only if pass 1 empty.
	if len(products) == 0 {
		err = db.DB.WithContext(ctx).
			Where("tenant_id = ? AND ten LIKE ?", tenantID, likePattern).
			Limit(100).
			Find(&products).Error
		if err != nil {
			return nil, "", fmt.Errorf("local MySQL cache ten query failed: %w", err)
		}
	}

	// Fallback to the shared embedding→LLM matcher if both LIKE passes returned
	// nothing. This mirrors the products resource (resolveMaChaFuzzy), giving
	// inventory the same embedding-first resolution instead of LLM-only.
	if len(products) == 0 {
		matchedMA, matchedMaCha, specific := resolveMaChaFuzzy(ctx, tenantID, keyword)
		if specific && matchedMA != "" {
			// Embedding pinpointed one SKU — surface it as specificSKU and stop.
			// Expanding to ma_cha here would turn an already-resolved SKU into a
			// whole-line query (the regression this guard prevents).
			log.Printf("[handler] fuzzy pinpointed keyword '%s' to specific SKU '%s' (ma_cha '%s')", keyword, matchedMA, matchedMaCha)
			return nil, matchedMA, nil
		}
		if matchedMaCha != "" {
			log.Printf("[handler] fuzzy matched keyword '%s' to ma_cha '%s'", keyword, matchedMaCha)
			// Query again using the matched parent product code
			err = db.DB.WithContext(ctx).
				Where("tenant_id = ? AND ma_cha = ?", tenantID, matchedMaCha).
				Limit(100).
				Find(&products).Error
			if err != nil {
				return nil, "", fmt.Errorf("local MySQL cache query (fuzzy fallback) failed: %w", err)
			}
		}
	}

	var results []map[string]interface{}
	for _, p := range products {
		results = append(results, map[string]interface{}{
			"MA":                 p.MA,
			"ma":                 p.MA,
			"code":               p.MA,
			"ma_hang":            p.MA,
			"product_code":       p.MA,
			"TEN_DONG_BO_WEB":    p.TEN_DONG_BO_WEB,
			"TEN":                p.TEN,
			"ten":                p.TEN,
			"ten_hang":           p.TEN,
			"THUOC_TINH_1":       p.THUOC_TINH_1,
			"THUOC_TINH_2":       p.THUOC_TINH_2,
			"DON_GIA_BAN":        p.DON_GIA_BAN,
			"LINK_ANH":           p.LINK_ANH,
			"NHAN_HIEU_NAME":     p.NHAN_HIEU_NAME,
			"LIST_TEN_NHOM_VTHH": p.LIST_TEN_NHOM_VTHH,
			"KHO":                p.KHO,
			"MA_CHA":             p.MA_CHA,
			"ma_cha":             p.MA_CHA,
			"DVT":                p.DVT,
		})
	}
	return results, "", nil
}

// recordPromptDelivery tells the worker whether a backend-pushed Zalo prompt
// went out. Personal Zalo receipts are scoped to the signed gateway attempt.
func recordPromptDelivery(ctx context.Context, permCtx *engine.GroupPermissionContext, text string, sendErr error) {
	if permCtx != nil && permCtx.DryRun {
		captureConsoleMessage(ctx, permCtx, text)
		return
	}
	if permCtx != nil && permCtx.NoChat() {
		noteTaskQuestion(ctx, text)
		return
	}
	if permCtx == nil || permCtx.ChannelID == "" || permCtx.ZaloUserID == "" {
		return
	}
	if permCtx.PersonalZalo {
		engine.RecordPromptDelivery(ctx, permCtx.TurnID, text, sendErr)
		return
	}
	key := engine.BuildSessionKey(permCtx.ChannelID, permCtx.ZaloUserID, permCtx.ZaloGroupID)
	engine.RecordPromptDelivery(ctx, key, text, sendErr)
}

var errPersonalZaloPromptDeferred = errors.New("the originating gateway turn delivers personal Zalo replies")

// errConsoleNoSend: a test-console turn (DryRun) never sends a message.
var errConsoleNoSend = errors.New("test console: messages are not sent")

func recordPersonalZaloInventoryPrompt(ctx context.Context, permCtx *engine.GroupPermissionContext, search string) {
	text := fmt.Sprintf("Anh/chị muốn kiểm tra tồn kho của cả dòng hay một biến thể của %q? "+
		"Anh/chị nhắn “tồn cả dòng” kèm tên dòng, hoặc gửi mã SKU. Nếu chưa có mã SKU, anh/chị gửi tên dòng, màu và size giúp em nhé.", search)
	recordPromptDelivery(ctx, permCtx, text, errPersonalZaloPromptDeferred)
}

func resolveZaloGroupID(tenantID string, permCtx *engine.GroupPermissionContext) string {
	if permCtx == nil {
		return ""
	}
	// New tokens carry the exact chat the question came from. ChannelID is the
	// marker: when it is set, ZaloGroupID is authoritative ("" = 1:1 chat), so
	// a customer who belongs to a CRM group but asks in 1:1 gets the prompt in
	// 1:1 — not in the group.
	if permCtx.ChannelID != "" {
		return permCtx.ZaloGroupID
	}
	// Legacy tokens (signed before ChannelID existed): best-effort guess from
	// the caller's CRM groups.
	for _, gp := range permCtx.Groups {
		if gp.GroupID == "private_bot" {
			continue
		}
		var g models.CRMGroup
		if err := db.DB.Where("id = ? AND tenant_id = ?", gp.GroupID, tenantID).First(&g).Error; err == nil && g.ZaloGroupID != "" {
			return g.ZaloGroupID
		}
	}
	return ""
}

// storePendingDisambiguationOptions persists a numbered menu under the SAME
// Redis session key the worker uses (engine.BuildSessionKey) so a later
// "1"/"2" reply is resolved by the worker's numeric-reply intercept instead of
// round-tripping through Langflow. Store-only: the message itself is sent by
// whoever owns the surface (here, the Agent renders the products list). No-op
// when the menu is empty or no active OA channel exists.
func storePendingDisambiguationOptions(ctx context.Context, tenantID string, permCtx *engine.GroupPermissionContext, buttons []channels.ZaloOAButton) {
	if len(buttons) == 0 || permCtx == nil || permCtx.DryRun || permCtx.NoChat() {
		return
	}
	channelID := permCtx.ChannelID
	if channelID == "" {
		_, activeChannel, err := loadActiveZaloOAAdapter(tenantID)
		if err != nil || activeChannel == nil {
			log.Printf("[erp_query] cannot store pending options (no active OA channel): %v", err)
			return
		}
		channelID = activeChannel.ID
	}
	groupID := resolveZaloGroupID(tenantID, permCtx)
	sessionKey := engine.BuildSessionKey(channelID, permCtx.ZaloUserID, groupID)
	timeoutMinutes := 30
	if cfg, cfgErr := config.Load(); cfgErr == nil && cfg.ChatbotSessionTimeout > 0 {
		timeoutMinutes = cfg.ChatbotSessionTimeout
	}
	engine.StorePendingOptions(ctx, sessionKey, buttons, timeoutMinutes)
}

// erpUsageScope bills the AI task calls of an ERP tool call (product code
// and attribute matching) to the chat turn its signed permission token names.
func erpUsageScope(p *engine.GroupPermissionContext) engine.AIUsageScope {
	if p.AppChatTurnID != "" {
		// Like the turn itself (AppChatAPI.run): not one of the chatbot's.
		return engine.AIUsageScope{Source: "job", SenderExternalID: p.StaffUserID, AgentType: p.AgentType, AgentKey: p.AgentKey}
	}
	return engine.AIUsageScope{ChannelID: p.ChannelID, SenderExternalID: p.ZaloUserID, AgentType: p.AgentType, AgentKey: p.AgentKey}
}

// loadZaloOAAdapterFor returns the Zalo OA adapter for the exact channel the
// question arrived on (signed into the permission token by the worker). Zalo
// user IDs are per-OA, so sending through any other OA fails or reaches the
// wrong person — which used to make backend-pushed prompts (stock picker, debt
// period, orders range) silently vanish when a tenant has several OA channels.
// Falls back to the legacy "first active channel" lookup for old tokens.
func loadZaloOAAdapterFor(tenantID string, permCtx *engine.GroupPermissionContext) (*channels.ZaloOAAdapter, *models.Channel, error) {
	if permCtx != nil && permCtx.DryRun {
		// Test consoles never message anyone: the prompt is captured by
		// recordPromptDelivery instead.
		return nil, nil, errConsoleNoSend
	}
	if permCtx != nil && permCtx.NoChat() {
		// Its token names no channel: without this it would be taken for an
		// old token and fall back to the tenant's first OA.
		return nil, nil, errTaskNoChat
	}
	if permCtx != nil && permCtx.PersonalZalo {
		return nil, nil, errPersonalZaloPromptDeferred
	}
	if permCtx == nil || permCtx.ChannelID == "" {
		return loadActiveZaloOAAdapter(tenantID)
	}
	var ch models.Channel
	if err := db.DB.Where("id = ? AND tenant_id = ? AND channel_type = ? AND is_active = true", permCtx.ChannelID, tenantID, "zalo_oa").First(&ch).Error; err != nil {
		return nil, nil, fmt.Errorf("zalo_oa channel %s not found/active: %w", permCtx.ChannelID, err)
	}
	cfg, _ := config.Load()
	credBytes, err := pkg.Decrypt(ch.CredentialsEncrypted, cfg.EncryptionKey)
	if err != nil {
		return nil, &ch, fmt.Errorf("decrypt credentials: %w", err)
	}
	var zaloCreds channels.ZaloOACredentials
	if err := json.Unmarshal(credBytes, &zaloCreds); err != nil {
		return nil, &ch, fmt.Errorf("invalid credentials json: %w", err)
	}
	return zalotoken.NewAdapter(ch.ID, zaloCreds, cfg.EncryptionKey), &ch, nil
}

// staffScopeUnmapped reports a staff grant that carries no customer or
// assigned-group mapping: only the scope "all" can be read with it.
func staffScopeUnmapped(p *engine.GroupPermissionContext) bool {
	return p.AgentType == agents.TierPrivate && (p.PersonalZalo || p.NoChat())
}

func erpCustomerStateKey(tenantID string, permCtx *engine.GroupPermissionContext) (string, error) {
	if permCtx.DryRun {
		// Test consoles keep their own state, apart from real chats.
		if permCtx.ZaloUserID == "" {
			return "", errConsoleNoSend
		}
		return "console-erp-state:" + tenantID + ":" + permCtx.ZaloUserID, nil
	}
	if permCtx.PersonalZalo {
		if permCtx.PersonalZaloSessionID == "" {
			return "", errors.New("personal Zalo ERP continuation requires a signed session ID")
		}
		return "personal-zalo-erp-state:" + permCtx.PersonalZaloSessionID, nil
	}
	_, activeChannel, err := loadZaloOAAdapterFor(tenantID, permCtx)
	if err != nil {
		return "", err
	}
	return engine.BuildSessionKey(activeChannel.ID, permCtx.ZaloUserID, resolveZaloGroupID(tenantID, permCtx)), nil
}

// loadActiveZaloOAAdapter looks up the tenant's active Zalo OA channel,
// decrypts its credentials and builds a ZaloOAAdapter whose token rotation is
// persisted through the shared channel token store. Returns (nil, nil,
// err) when the tenant has no active OA channel or credentials cannot be
// loaded. Legacy fallback for tokens without a ChannelID; prefer loadZaloOAAdapterFor.
func loadActiveZaloOAAdapter(tenantID string) (*channels.ZaloOAAdapter, *models.Channel, error) {
	var allChannels []models.Channel
	if err := db.DB.Where("tenant_id = ? AND channel_type = ? AND is_active = true", tenantID, "zalo_oa").Find(&allChannels).Error; err != nil {
		return nil, nil, fmt.Errorf("query zalo_oa channels: %w", err)
	}
	if len(allChannels) == 0 {
		return nil, nil, fmt.Errorf("no active zalo_oa channel")
	}
	activeChannel := &allChannels[0]

	cfg, _ := config.Load()
	credBytes, err := pkg.Decrypt(activeChannel.CredentialsEncrypted, cfg.EncryptionKey)
	if err != nil {
		return nil, activeChannel, fmt.Errorf("decrypt credentials: %w", err)
	}

	var zaloCreds channels.ZaloOACredentials
	if err := json.Unmarshal(credBytes, &zaloCreds); err != nil {
		return nil, activeChannel, fmt.Errorf("invalid credentials json: %w", err)
	}

	adapter := zalotoken.NewAdapter(activeChannel.ID, zaloCreds, cfg.EncryptionKey)

	return adapter, activeChannel, nil
}

// resolveAstraCredsForTenant returns the AstraDB connection settings for a
// tenant by reading per-tenant overrides from app_settings and falling back to
// the global config. Mirrors the resolution done in workers/tasks.go so both
// write paths target the same collection.
func resolveAstraCredsForTenant(tenantID string, cfg *config.Config) (apiEndpoint, token, keyspace, collection string) {
	apiEndpoint = cfg.AstraDBAPIEndpoint
	token = cfg.AstraDBToken
	keyspace = cfg.AstraDBKeyspace
	collection = cfg.AstraDBCollection

	overrides := map[string]*string{
		"astradb_api_endpoint": &apiEndpoint,
		"astradb_token":        &token,
		"astradb_keyspace":     &keyspace,
		"astradb_collection":   &collection,
	}
	for key, ptr := range overrides {
		var s models.AppSetting
		if err := db.DB.Where("tenant_id = ? AND setting_key = ?", tenantID, key).First(&s).Error; err == nil && s.ValuePlain != "" {
			*ptr = s.ValuePlain
		}
	}
	return
}

// pushFallbackPayloadToZaloOA mirrors a product fallback payload to the user's
// Zalo OA as a plain-text debug message. The stage label tags the pipeline step
// being inspected (e.g. "raw_like" for the post-LIKE cache result, "slim" for
// the final LLM-ready payload) so multiple pushes from the same request stay
// distinguishable on the operator's screen. Gated by env flag
// DEBUG_PUSH_FALLBACK_TO_ZALO=true; no-op otherwise. All errors are logged and
// never propagate — this must not affect the HTTP response.
func pushFallbackPayloadToZaloOA(ctx context.Context, tenantID, stage, search string, payload []map[string]interface{}, permCtx *engine.GroupPermissionContext) {
	if permCtx == nil || permCtx.ZaloUserID == "" {
		return
	}

	adapter, _, err := loadZaloOAAdapterFor(tenantID, permCtx)
	if err != nil {
		log.Printf("[erp_query] debug push to zalo oa skipped (stage=%s): %v", stage, err)
		return
	}

	body, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		log.Printf("[erp_query] debug push to zalo oa skipped (stage=%s): marshal payload failed: %v", stage, err)
		return
	}

	text := fmt.Sprintf("[DEBUG fallback stage=%s] search=%q\n%s", stage, search, string(body))
	if err := adapter.SendMessage(ctx, permCtx.ZaloUserID, text); err != nil {
		log.Printf("[erp_query] debug push to zalo oa failed (stage=%s): %v", stage, err)
		return
	}
	log.Printf("[erp_query] debug push to zalo oa sent stage=%s search=%q items=%d", stage, search, len(payload))
}

func sanitizeSearchQuery(search string) string {
	search = strings.TrimSpace(search)
	if search == "" {
		return ""
	}
	// If it contains a separator " - ", take the part before it
	if idx := strings.Index(search, " - "); idx != -1 {
		part := strings.TrimSpace(search[:idx])
		if part != "" {
			return part
		}
	}
	return search
}
