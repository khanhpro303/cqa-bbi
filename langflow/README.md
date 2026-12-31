# Langflow flows (legacy)

> The app runs its agents natively and no longer has a screen for Langflow. This
> folder documents the flows for agents that have not been moved yet and for the
> backup made before Langflow is removed: see
> [docs/admin/langflow-to-native.md](../docs/admin/langflow-to-native.md).

Before the native runtime the Zalo chatbot ran two flows on the self-hosted
Langflow instance.

| Flow | Used for | Langflow ID |
| --- | --- | --- |
| `BBI_RAG_Bot_Int` | private bot (whitelisted staff, 1:1) | `4dd93268-5540-4617-8998-4ba78d2d6d18` |
| `BBI_RAG_Bot_Ext` | public bot (customers, groups) | `37593e48-052f-4be3-abcc-94a21465b3aa` |

- `flows/` — exports of the live flows with secrets blanked (global-variable
  names such as `OPENAI_API_KEY` are kept). Refresh after every change made in
  the Langflow UI and commit the diff:

  ```bash
  LANGFLOW_API_URL=https://lf.kariendoan.xyz LANGFLOW_API_KEY=... \
      python3 scripts/export_langflow_flows.py
  ```

- `components/ERPGatewayCaller.py` — the code of the "ERP Gateway Caller" custom
  component used before the ERP MCP migration. Keep it only while an older flow
  export still references the node. New flows must use the native MCP Tools
  component described below.

## ERP MCP Tools

Both `BBI_RAG_Bot_Int` and `BBI_RAG_Bot_Ext` connect their Agent `Tools` input
to one native **MCP Tools** component. Register the server in Langflow with:

```json
{
  "mcpServers": {
    "cqa-erp": {
      "url": "https://cqa.kariendoan.xyz/mcp/erp/<tenant-id>",
      "headers": {
        "X-Agent-Token": "CQA_ERP_AGENT_TOKEN",
        "X-Permission-Token": "ERP_PERMISSION_TOKEN"
      }
    }
  }
}
```

CQA sends both header values with every `/run` request as request-scoped
Langflow global variables:

| MCP header | Variable name in the node | Sent by CQA as |
| --- | --- | --- |
| `X-Agent-Token` | `CQA_ERP_AGENT_TOKEN` | `X-Langflow-Global-Var-CQA_ERP_AGENT_TOKEN` (public or private agent token, matching the flow) |
| `X-Permission-Token` | `ERP_PERMISSION_TOKEN` | `X-Langflow-Global-Var-ERP_PERMISSION_TOKEN` (signed, per user, 5 min) |

Both must come from the request. Once a `/run` carries any
`X-Langflow-Global-Var-*` header, Langflow (lfx 1.10) resolves MCP header
variables only from the request and no longer loads stored global variables,
so a header that points at a stored variable (for example
`BBI_SECURE_PUBLIC_CQA_TOKEN`) is sent as its literal name and the server
answers 401. Do not expose either value as a Tool Mode input, prompt variable,
or model-selected tool argument.

Keep `use_cache` **off** on the MCP Tools node. Langflow keys its MCP sessions
by the resolved headers, so each user's permission token gets its own session,
but the tool-list cache key ignores the resolved headers and would be shared
across users if caching were on.

The node's tool table (`tools_metadata`) is an allow-list in Langflow: a tool
the server lists but the saved table lacks is dropped at run time, and an empty
table drops every tool. For a turn that runs as an agent, CQA clears the table
of every node connected to `/mcp/erp/<tenant-id>` in the `/run` request, so the agent gets
exactly the tools the server lists for its signed permission token, read from the
same server list as the native runtime. A tool added by a deploy, such as
`read_agent_playbook`, needs no change in the flow. CQA finds those nodes by
the server URL saved in the node, or by its name in Langflow's MCP server
registry, and rereads the flow every 10 minutes.

The saved table still applies to turns without an agent (AI Engine prompts) and
to nodes of other MCP servers. For those, do not use **Refresh MCP server** in
the editor: it sends the stored `ERP_PERMISSION_TOKEN`, which expires after 5
minutes; CQA then lists no tools and Langflow saves an empty table. Add the
tool's name to the table instead (name, tags `[name]`, status `true`, no
description, so the description stays CQA's), and check the saved flow still
lists every tool.

Point the server URL at the app over the internal Docker network or the HTTPS
domain, not at the VPS public IP over plain HTTP: both tokens travel in the
headers.

Leave the MCP Tools `Tool` field empty, enable Tool Mode, and connect its
`Toolset` output to the Agent's `Tools` input in both flows. The Agent then sees
the typed tools exported by CQA and chooses between them from their schemas:

- `search_products` for product-line discovery, price intent, and web-name
  disambiguation.
- `search_product_variants` after a product parent has been resolved.
- `inventory_by_sku` only for an exact SKU or a concrete colour/size variant.
- `inventory_by_line` when the customer asks for stock of a whole named line.
- `lookup_incoming_stock` for both planned and recently received stock. Use
  `mode=planned` with one exact `sku` or `line_name` for goods that have not
  arrived yet. Use `mode=recently_received` with `category`, `line_name`, or
  `sku` for goods received on posted Cloudify purchase receipts. The receipt
  window defaults to 14 days and can be set with `days` from 1 through 31.
  Use `mode=all` only when the customer asks about both states in one turn.
  `category` is intentionally unavailable in planned mode.
- `find_customer`, `lookup_order`, and `lookup_debt` for customer-specific ERP
  questions.
- `draft_order_approve` and `draft_order_unapprove` for an internal specialist
  agent that may approve or unapprove Cloudify sales orders. Select these tools
  explicitly on the staff agent; they reuse its existing **Sửa đơn** ERP scope
  and only write after the same chat user replies `XÁC NHẬN` to the draft. If
  Langflow's tool picker still shows the old list after deployment, refresh the
  MCP Tools node before editing the flow.
- `lookup_delivery` for orders on a Cloudify delivery list (bảng kê giao hàng),
  which means the goods are on their way. Same customer scope as
  `lookup_order`. Its description is the editable AI Engine task prompt
  `chatbot_delivery_tool`.
- `search_knowledge` for business documents (policies, warranty, shipping,
  guides) managed on the CQA "Tài liệu chatbot" page. The public agent token
  only sees documents marked for customers. Its description is the editable
  AI Engine task prompt `chatbot_knowledge_tool`. See
  `docs/admin/knowledge-base.md`.

What the bot reads about every tool of this server is edited in AI Engine
(group "Công cụ của bot"). A turn that runs as an agent reads an edit at its
next message: CQA clears the tool table saved in the flow for it. Only a flow
that still runs without an agent needs its MCP Tools node refreshed.

The Agent must copy identifiers returned by tools. It must not invent parent
codes, SKUs, customer codes, endpoint paths, HTTP methods, warehouse names, or
tenant IDs. Inventory tool results use the backend's fixed `1.KHO-TONG` report
semantics.

The agent decides intent and lookup arguments from the conversation. Call
`lookup_incoming_stock` before answering or escalating a recent-arrival request.
Use `sku` for an exact code. A general recently_received query can omit the
category. Before accepting an agent handover without signed receipt evidence,
the shared harness asks the tenant intent model whether a receipt read is
needed. It can execute that one scoped read and ask for a grounded answer
without replaying the agent or any write tool. Explicit requests for a person
and complaints retain their own routing. A receipt can represent a restock. Only claim a new
launch when separately verified. Prefer rows with `in_stock=true`.
A missing `in_stock` field
means availability was not confirmed. When the result is empty, say that no
matching receipt was confirmed in the checked window. Availability is separate. For a photo request with positive `photo_count`, end the
reply with a standalone `[RECENT_ARRIVAL_IMAGES]` marker. The shared Zalo
handler checks the latest signed result and can attach up to six approved
photos. If no photos are available, follow the channel handover policy.

This behavior belongs to the shared ERP MCP contract. Keep both public and
private Langflow flows connected to the same dynamic MCP Toolset as Native AI.
Do not recreate `lookup_incoming_stock` in `ERPGatewayCaller.py`, since that
legacy component cannot preserve the per-turn MCP permission contract. After
deploying a schema change, refresh the MCP Tools node in both flows and export
the sanitized flows so the checked-in snapshot matches production.

## SePay for the staff flow

Enable **Tra cứu SePay** on a staff-only agent and connect the workspace to
SePay in **Agents AI**. Native AI and Langflow share this setting and the
workspace connection. For Langflow, the API URL and key come from the
workspace settings. The existing ERP MCP Tools node exposes the SePay reads
and `sepay_render_report_png` only for a verified staff direct message. Keep
tool caching off so the node discovers the tools for each signed turn.

Both runtimes use the same prompt and draw the same cash flow PNG from
SePay's report for that turn. The app sends it back through the originating
Zalo OA or personal Zalo direct chat. Group messages, customer and mixed
audience agents, and preview runs have no SePay tools.

Never commit a raw `GET /api/v1/flows/{id}` dump: custom MCP and AstraDB nodes
can hold literal keys. Always go through the export script.

## Web pages in the knowledge base

CQA runs the URL ingestion flow. When an administrator imports a link, CQA calls
Firecrawl Scrape v2 with the tenant key saved in AI Engine and indexes the
resulting Markdown. Both Langflow flows search those passages using their
existing `search_knowledge` tool and public or private agent token. See
`docs/admin/knowledge-base.md` for the configuration and import steps.

## Công nợ đến hạn và lời nhắc

Tạo tác vụ **Báo cáo công nợ khách hàng** trong **Tác vụ AI**. Chọn ngày bắt
đầu đủ bao phủ sổ công nợ muốn theo dõi, chi nhánh, loại tiền và mẫu lời nhắc.
Ngày chốt dùng giờ Việt Nam. Với Langflow, giữ MCP Tools ở Tool Mode, dùng
Toolset của MCP ERP và tắt cache để danh sách công cụ bám theo quyền của lượt
chat. Chọn cùng các công cụ trong cấu hình AI Agent native nếu dùng runtime
native.

- `lookup_customer_debt` trả tổng số dư phải thu trong phạm vi báo cáo và
  số đã đến hạn, quá hạn, sắp đến hạn trong 7 ngày tới. Các chứng từ thiếu hạn
  nằm ở chỉ tiêu riêng. Với khách đã xác thực, gọi không tham số để dùng mã
  trong phiên. Với nhân viên, truyền mã Cloudify của một khách và bật quyền
  tra công nợ cho Private Bot.
- `draft_debt_reminder` dùng công nợ hiện tại và mẫu đã lưu để soạn lời nhắc
  cho nhân viên. Bảng điều hành có nút tải Excel theo từng mã và xem trước
  lời nhắc. Khi xác nhận gửi, CQA kiểm tra lại số liệu và nhóm CRM rồi gửi lời
  nhắc cùng Excel qua Zalo cá nhân. Nhóm cần có một mã Cloudify đầy đủ trùng
  với báo cáo, được quản lý và duyệt cho Chatbot trên kênh gửi.

[Cloudify – Báo cáo công nợ khách hàng](https://doc1.gitbook.io/cloudify-api-bbi/api/bao-cao-cong-no-khach-hang-moi.md)

## Đối soát qua Zalo

Agent hiện tại dùng hai tool của [kỹ năng đối soát](reconciliation-flow.md)
qua MCP ERP. Chọn tool trong cấu hình AI Agent, giữ MCP Tools ở chế độ Tool Mode
và tắt cache. CQA cấp quyền theo từng lượt Zalo đủ điều kiện và thêm
[prompt đối soát](reconciliation-system-prompt.md) vào prompt hiện tại.
Agent tự hiểu câu hỏi, chọn kỳ và chọn tra số hoặc gửi PDF.
Xem [hồ sơ Compose](../docker/reconciliation/README.md) để cấu hình backend.

### Cấu hình dữ liệu và quyền

1. Bật Drive API và Sheets API cho dự án Google của service account dành cho
   tính năng này. Cấp Viewer trên thư mục gốc đối soát. Gắn JSON service account
   vào backend ở chế độ chỉ đọc rồi đặt
   `ZALO_RECONCILIATION_GOOGLE_CREDENTIALS_FILE` thành đường dẫn trong container.
2. Đặt `ZALO_RECONCILIATION_TENANT_ID` và
   `ZALO_RECONCILIATION_DRIVE_ROOT_ID=<DRIVE_FOLDER_ID>`.
   Chọn hai ô chữ trong mẫu Sheets cho
   `ZALO_RECONCILIATION_PERIOD_CELL` và `ZALO_RECONCILIATION_CUSTOMER_CELL`.
   Ô kỳ có thể chứa `2026-08` hoặc một tiêu đề theo mẫu. Với tiêu đề, đặt
   `ZALO_RECONCILIATION_PERIOD_REGEXP` thành biểu thức khớp cả ô với đúng hai
   nhóm tên `year` và `month`. Ví dụ mẫu doanh số đặt ô kỳ
   `TongHop_DoiSoat!B2` và ô mã `TongHop_DoiSoat!B4`. Ô mã khách chứa mã đầy đủ.
   Ngày `XuatNgay` dùng để chọn bản xuất mới của đúng kỳ. Mỗi bảng tính trong
   thư mục xuất chỉ chứa dữ liệu được phép chia sẻ với khách ghi trên file, vì Drive xuất cả bảng tính sang PDF.
3. Đặt `ZALO_RECONCILIATION_SUMMARY_FIELDS` thành mảng JSON chỉ tiêu. Mỗi mục
   gồm `label`, `range` theo dạng một ô `TênTab!A1` và `unit`. Ví dụ
   `[{"label":"Doanh số thuần","range":"TongHop_DoiSoat!F4","unit":"VND"},{"label":"Tổng cashback","range":"TongHop_DoiSoat!D23","unit":"VND"}]`
   dùng các chỉ tiêu của mẫu doanh số. Với mẫu khác, đặt địa chỉ và các
   chỉ tiêu theo bảng của kế toán. Backend giữ giá trị số để trả lời sau khi kiểm tra quyền hiện tại. Tool trả kỳ và nhãn chỉ tiêu cho Agent.
4. Rà nhãn **Cần quản lý** trong CRM. Tin nhắn 1:1 cần khách xác thực, có mã
   và nhãn trực tiếp hoặc kế thừa. Nhóm phải có nhãn trực tiếp. Người hỏi phải
   là thành viên được xác thực của đúng nhóm và có mã trùng với mã được gán cho
   nhóm. Mọi thành viên của nhóm nhìn thấy kết quả được gửi vào nhóm.
5. Bật từng chế độ qua `ZALO_RECONCILIATION_MODES` bằng danh sách
   `zalo_oa,personal_zalo,internbot`. Để trống sẽ tắt tính năng. Zalo OA yêu cầu
   webhook ở chế độ `enforce` và đúng OA/App ID. Zalo cá nhân cần bản gateway mới
   cùng `PERSONAL_ZALO_GATEWAY_ADMIN_SECRET` dùng chung với backend. Dùng phòng
   thử và dữ liệu mô phỏng khi kiểm tra lần đầu.

PDF tối đa 5 MB. Internbot trả lời phần đối soát được phép trong đúng hội thoại
nguồn. Các nhiệm vụ khác vẫn đi qua quy trình soạn nháp hiện có.

[Tài liệu Google Drive export](https://developers.google.com/workspace/drive/api/reference/rest/v3/files/export),
[Google Sheets values.get](https://developers.google.com/workspace/sheets/api/reference/rest/v4/spreadsheets.values/get),
[Zalo OA upload](https://docs.zaloplatforms.com/docs/OA/tin-nhan/quan-ly-tin-nhan/upload-file)
và [Langflow MCP Tools](https://docs.langflow.org/mcp-tools).
