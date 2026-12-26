# Bot nhân viên và bot khách hàng

Bot nhận diện người gửi trước khi tra cứu. Khách hàng chỉ được hỏi về dữ liệu của chính họ. Nhân viên có thể tra theo mã hoặc tên khách trong phạm vi được cấp. Việc một người có mặt trong nhóm chat chưa đủ để mở quyền xem dữ liệu của khách khác.

Muốn kiểm tra một câu trả lời, hãy đối chiếu danh tính người hỏi, nhóm CRM được giao và quyền của từng nguồn. Xem thêm [tra công nợ](./debt-query-flow.md), [tra đơn](./order-query-flow.md), [tìm sản phẩm](./product-query-flow.md) và [tra tồn kho](./inventory-query-flow.md).

Tin qua webhook được chuyển tới worker. Tùy [agent được chọn](./agents.md), app có thể gọi model và công cụ trực tiếp (Native) hoặc chạy flow Langflow. Các yêu cầu tra ERP vẫn chịu kiểm tra quyền trước khi trả dữ liệu.

## A. Định danh & kích hoạt (erp.go)

| Khía cạnh | Public | Private |
|---|---|---|
| Token agent | `ai_agent_erp_token_public` | `ai_agent_erp_token_private` (legacy `ai_agent_erp_token` → coi là private) |
| Hàm phân giải | `resolveAgentType` (`erp.go`) | nt |
| Cờ bật ERP | fallback `erp_integration_active` | `erp_private_active` (`isERPActive`, `erp.go`) |
| Cho phép resource | `isResourcePermitted` tra ERPEndpoint theo nhóm khách (`erp.go`) | **luôn `true`** — gate quyền chuyển sang scope (xem B) |

---

## B. Quyền & scope (permission_context.go)

Public và private nạp quyền bằng **hai nhánh khác nhau** trong
`ResolvePermissionsWithGroup`:

```
                 ResolvePermissionsWithGroup (permission_context.go)
                                   │
        ┌──────────────────────────┴──────────────────────────┐
   agentType == "private"                              agentType == "public"
   (permission_context.go)                     (permission_context.go)
        │                                                      │
   nạp ERPEndpoint của group "private_bot"            map ZaloUserID → ZaloCustomer
   → 1 GroupPermission {GroupID:"private_bot"}        → CRMGroupCustomer → các group
        │                                              → ERPEndpoint của từng group
        ▼                                                      ▼
   IsResourceAllowed (permission_context.go)   IsResourceAllowed (union các group)
   • private_bot có cấu hình resource → dùng scope đó  • scope hợp nhất, ưu tiên
     (own/assigned/all)                                  all > assigned > own
   • private_bot CHƯA cấu hình → full access "all"
```

**Ý nghĩa scope** (giống nhau cho mọi phân hệ):

- `own` — chỉ dữ liệu của **chính mình** (điển hình bot public/khách lẻ). Một
  khách có thể được gán **nhiều mã KH** (chủ nhiều cửa hàng) → `own` bao gồm dữ
  liệu của **tất cả cửa hàng** khách sở hữu, trả **gộp** trong 1 lần.
- `assigned` — dữ liệu của **nhóm khách được giao** (`resolveGroupCustomerCodes`).
- `all` — **toàn bộ** khách (điển hình bot private/nhân viên khi `private_bot`
  chưa giới hạn).

> 🏪 **CRM multi-code (1 user/nhóm → nhiều mã KH).** `zalo_customers` và `crm_groups`
> giữ field `customer_code` đơn làm **mã chính (primary)**; bảng join
> `zalo_customer_codes` / `crm_group_customer_codes` giữ **toàn bộ** tập mã. Worker
> nạp toàn bộ mã của người gửi (hoặc của nhóm GMF khi chat nhóm) vào
> `permCtx.CustomerCodes` và ký vào token; scope `own` của debt/orders/customers đọc
> tập này để gộp các cửa hàng. Hàng cũ chưa có dòng join → reader fallback về
> primary, nên không cần migrate thủ công (boot tự backfill, `db/mysql.go`).

> 🏷️ **Hai boundary danh mục cho `products`/`inventory` (ngoài scope khách).** Mỗi
> `ResourcePermission` còn mang hai bộ lọc danh mục, cấu hình ở admin "Phân quyền
> Agent": **ProductGroups** (nhóm VTHH, khớp substring) và **Brands/AllBrands** (nhãn
> hiệu, khớp **tuyệt đối** `nhan_hieu_name`). Cả hai resolve song song
> (`IsResourceAllowed` cho group, `ResolveBrandFilter` cho brand) và áp **cùng
> chokepoint** ở products/inventory/variant. Mặc định an toàn: danh sách rỗng hoặc
> `AllBrands` ⇒ **không lọc** (giữ nguyên hành vi cũ; token JWT/row DB cũ không bị
> ảnh hưởng). Với private, cả hai đọc từ group `private_bot`; chưa cấu hình ⇒ full
> access mọi nhóm + mọi nhãn hiệu.

> 🔑 Hệ quả: cùng một câu hỏi, **public khách lẻ** đi nhánh `scope == "own"`, còn
> **private nhân viên** đi nhánh `else` (`assigned`/`all`). Mọi logic riêng của
> private nằm ở nhánh `else` này.

---

## C. Xác định khách hàng cần tra (điểm khác lớn nhất)

| | Public (own) | Private (nhân viên) |
|---|---|---|
| "Ai đang hỏi?" | `ZaloUserID → zalo_customers → CustomerCode` (`tasks.go`) | nt (để biết nhóm/nhân viên), nhưng dữ liệu trả về **không** giới hạn về 1 khách |
| "Tra của khách nào?" | luôn là **chính khách đó** | **theo mã/tên khách nhân viên gõ** (vd `S001`, `Huy`, `S001 Huy`) |
| Nguồn resolve | — | **cache MySQL `cached_customers`** (LIKE tokenized) → live ERP `SearchPartners` fallback |

Cache khách hàng: bảng `cached_customers` (tenant-scoped, index `idx_cc_ma` +
`idx_cc_name`), đồng bộ hằng ngày từ Cloudify qua job `erp_customer_cache`
(`engine/erp_customer_cache.go`). Lõi resolve dùng chung:
`resolveCachedCustomerCodesFromTokens` (`erp_debt_private.go`) — nhận sẵn token
nên mỗi phân hệ tự tokenize theo stopword riêng:

| Phân hệ | Helper resolve theo khách |
|---|---|
| `debt` | `resolveCustomerCodesFromCache` / `resolveDebtCustomerCodes` / `tokenizeCustomerQuery` / `isPrivateDebtCustomerQuery` / `scopeApprovedDebtCodes` / `sendDebtCustomerPrompt` / `renderDebtCustomerPickText` + `debtCustomerCandidates` + `sendDebtCustomerPickPrompt` (liệt kê mã+tên khi nhiều khách khớp) / `isAllCustomersReply` ("tất cả") — `api/handlers/erp_debt_private.go` |
| `orders` | `resolveOrdersCustomerCodes` / `tokenizeOrdersCustomerQuery` / `isPrivateOrdersCustomerQuery` / `scopeApprovedOrdersCodes` / `isAllCustomersReply` / `sendPrivateOrdersPrompt` — `api/handlers/erp_orders_private.go` |

> Hiện **`debt`** và **`orders`** đã dùng cache-resolve + prompt mã/tên (xem
> [delta debt](./debt-query-flow.md#h-bot-private-nhan-vien) và
> [delta orders](./order-query-flow.md#b2-flow-hoi-đon-theo-khach-moi-—-chi-private)).
> Các phân hệ khác có thể tái dùng `resolveCachedCustomerCodesFromTokens` khi cần.

> 🧠 **Nhận diện intent = việc của LLM, không phải stopword backend.** Agent (system
> prompt) tự đọc câu hỏi và CHỈ truyền **định danh sạch** vào `search`: nêu khách →
> mã/tên trần (`S001`, `Huy`); chưa nêu khách → cụm canonical (`"đơn hàng"` /
> `"công nợ"`). Backend chỉ tokenize tối thiểu cụm canonical để biết "chưa có khách"
> → gửi prompt "khách nào?". Nếu agent forward NGUYÊN câu chat ("tôi cần hỏi đơn
> hàng của khách…"), chữ thừa (`cần`/`hỏi`…) lọt vào LIKE `cached_customers` (bỏ dấu,
> không phân biệt hoa-thường) → khớp nhầm nhiều khách → backend liệt kê danh sách dài
> thay vì hỏi gọn. Vì vậy guardrail "làm sạch `search`" đặt ở **system prompt + field
> info của `ERPGatewayCaller`**, KHÔNG nhồi thêm stopword chatty vào Go.

> 🔑 **Thứ tự hỏi (private): KHÁCH trước, KỲ/khoảng-ngày sau.** Với `debt`, ngay cả
> câu mơ hồ **bare "công nợ"** (qua `isGenericDebtSearch`) cũng gửi prompt-khách
> trước cho bot private — KHÔNG hỏi kỳ trước như bot public/own (2026-06-03). Cùng
> shape `zalo_rich_message_sent_directly` → có marker `awaiting_followup` → mã khách
> ở lượt sau ("S001") không bị classifier chấm CASUAL. Trước bản vá, private bare
> "công nợ" hỏi KỲ trước → mất đồng bộ marker → "S001" rớt → bot im. Chi tiết ở
> [delta debt](./debt-query-flow.md#h-bot-private-nhan-vien).

> 🔑 **Scope khi nêu khách:** cả debt lẫn orders nay **đều giao mã khách với scope
> ngay khi resolve** — debt qua `scopeApprovedDebtCodes`, orders qua
> `scopeApprovedOrdersCodes` (cùng quy tắc: `all` giữ mọi mã resolve, `assigned`
> giao với mã trong nhóm, `own` giao với mã của chính mình, khác → từ chối). Nhờ
> đó kể cả scope `all`, query nêu khách chỉ trả dữ liệu của đúng khách đó.
> Khác biệt còn lại: khi **nhiều khách khớp**, orders chặn khách ngoài nhóm
> (`assigned`) bằng 1 thông báo trung tính, còn debt liệt kê mã+tên các khách
> trong scope để nhân viên chọn (hoặc "tất cả").

> 🔑 **Giữ nguyên nhãn MA (2026-06-03).** `cached_customers.ma` có thể chứa cả nhãn
> `"<mã> - <tên>"` (vd `"S001_1 - Huy"`); báo cáo ERP (`th_cong_no_phai_thu`,
> `saorders`) khớp theo **đúng chuỗi MA đầy đủ**. Vì vậy `scopeApprovedDebtCodes`/
> `scopeApprovedOrdersCodes` (qua `dedupeCustomerCodes`/`intersectCustomerCodes`)
> **gộp & giao theo leading code nhưng giữ nguyên chuỗi MA đầy đủ** thay vì cắt còn
> mã trần — cắt nhãn khiến `DS_KHACH_HANG` không khớp và ERP trả rỗng. Pick list
> hiển thị mã rút gọn cho gọn; `exactCustomerCodePick` nhận mã rút gọn hoặc chuỗi
> đầy đủ và luôn trả về **chuỗi đầy đủ**.

---

## D. Cơ chế prompt + marker (dùng chung public & private)

Khi backend cần **hỏi lại** (kỳ kế toán, khoảng ngày, hoặc **mã/tên khách**), nó
**tự gửi tin text** qua `adapter.SendMessage`/`SendGroupMessage` rồi trả JSON:

```json
{ "status":"success", "is_debt_prompt":true,
  "message":"zalo_rich_message_sent_directly", "data":[], "count":0 }
```

Agent đọc → trả sentinel `[RICH_MESSAGE_SENT]`. Worker thấy sentinel → lưu marker
`awaiting_followup` (`tasks.go`, helper `engine.StoreAwaitingFollowup`,
`session_options.go`). **Lượt kế tiếp**, worker gọi
`engine.TakeAwaitingFollowup` (`tasks.go`) → ép `IN_SCOPE` đúng một lượt, **bỏ
qua classifier** nên câu trả lời ngắn (vd `S001`, `tháng này`) **không bị nuốt**
thành CASUAL. Marker phủ chung debt/orders/inventory — không phụ thuộc phân hệ.

> ⚠️ Backend phải **tự gửi** prompt; nếu chỉ trả payload trong JSON thì không ai
> gửi (worker/ERPGatewayCaller không đọc field thô). Đây là lý do mọi prompt
> dùng đúng shape ở trên.

**Marker có payload (orders theo khách).** Ngoài `awaiting_followup` (cờ thuần,
ép `IN_SCOPE` 1 lượt), flow orders-theo-khách còn lưu **state có dữ liệu** ở key
`:awaiting_order_customer` (`engine.OrderCustomerState{Stage, Codes}`,
`session_options.go`): `Stage ∈ {pick, timerange}`, `Codes` là **mã khách đã được
giao scope**. Backend tự `StoreOrderCustomerState` khi gửi prompt (lúc đã resolve
xong khách), và `TakeOrderCustomerState` (single-use) ở lượt sau để nhớ khách qua
bước hỏi time range — vì câu trả lời "7 ngày gần đây" không còn token khách. Vì
`Codes` đã giao scope trước khi lưu, replay ở lượt sau **không thể nới quyền**.

---

## E. Bảng tham chiếu mã nguồn (private)

| Khía cạnh | File:Line |
|---|---|
| Phân giải agent type | `backend/api/handlers/erp.go` `resolveAgentType` |
| Cờ bật ERP private | `backend/api/handlers/erp.go` `isERPActive` (`erp_private_active`) |
| Cho phép resource (private→true) | `backend/api/handlers/erp.go` `isResourcePermitted` |
| Nạp quyền private | `backend/engine/permission_context.go` · `ResolvePermissionsWithGroup` |
| Scope private | `backend/engine/permission_context.go` `IsResourceAllowed` |
| Resolve khách từ cache (lõi dùng chung) | `backend/api/handlers/erp_debt_private.go` `resolveCachedCustomerCodesFromTokens` |
| Resolve khách — debt | `backend/api/handlers/erp_debt_private.go` |
| Resolve khách + giao scope — orders | `backend/api/handlers/erp_orders_private.go` `resolveOrdersCustomerCodes` / `scopeApprovedOrdersCodes` |
| Cache khách hàng (job) | `backend/engine/erp_customer_cache.go` |
| Marker prompt → followup | `backend/workers/tasks.go` · `backend/engine/session_options.go` |
| State orders-theo-khách (payload) | `backend/engine/session_options.go` `OrderCustomerState` / `StoreOrderCustomerState` / `TakeOrderCustomerState` · key `:awaiting_order_customer` |
