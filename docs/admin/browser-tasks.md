# Tác vụ trình duyệt (Trình duyệt MCP)

Agent có thể mở trang web, đọc thông tin và đề xuất thao tác trên trình duyệt riêng của tác vụ. **Kết nối MCP** ở menu chính dùng để cho AI bên ngoài đọc dữ liệu CQA. Để giao việc trên website, dùng **Agents AI**.

## Chuẩn bị và theo dõi

1. Vào **AI Engines → Trình duyệt MCP**. Trang xếp theo thứ tự cần làm và ghi rõ bước nào còn thiếu: **Nhà cung cấp trình duyệt**, **Website agent được mở**, **Bật Trình duyệt MCP**, **Cấp quyền cho agent**. Một nút **Lưu** ở cuối trang lưu cả key lẫn cấu hình.
2. Vào **Agents AI**, sửa agent, mở **Trình duyệt MCP** và bật **Cho agent này dùng trình duyệt**. Quyền này lưu cùng nút **Lưu** của agent. Nếu chỉ tra cứu, để trống **Được làm gì trên trang**.
3. **Kiểm tra kết nối** mở website và có gọi model. Hãy tính đến chi phí của nhà cung cấp.
4. Vào **Agents AI → Phiên agent → Giao việc trình duyệt**. Chọn agent, trang đích và mô tả mục tiêu, ví dụ “Đọc bảng thời gian giao hàng và tóm tắt theo từng vùng”.
5. Theo dõi từng bước trong [Phiên agent](./agent-sessions.md). Trước khi duyệt, kiểm tra đúng website, tài khoản và nội dung thao tác. Khi cho phép mở một website mới, quyền áp dụng trên cả website cho tác vụ đó. Nếu trạng thái yêu cầu kiểm tra, đối chiếu kết quả thực tế trước khi quyết định tiếp tục.

## Chọn nhà cung cấp trình duyệt

Trình duyệt chạy trên máy chủ của nhà cung cấp. Cần key của ít nhất một nhà cung cấp, trừ khi máy chủ có runner riêng kèm Chromium. Dùng được cả hai cùng lúc.

| | Steel | Kitesurf (Cloudflare) |
| --- | --- | --- |
| Website công khai | Có | Có |
| Website cần đăng nhập | Có | Không |
| Chi phí | Tính theo thời gian mở trình duyệt, kể cả lúc chờ duyệt | Đang thử nghiệm, Cloudflare chưa tính phí, có hạn mức theo tài khoản |
| Website chống bot, nhiều video hoặc đồ họa | Có thể bị chặn | Dễ không chạy hơn Steel |

Có key của cả hai thì chọn **Website không cần đăng nhập mở ở** Steel hay Kitesurf. Ai có quyền sửa **AI Engines** đều chọn được. Tác vụ dùng đăng nhập đã lưu luôn chạy ở Steel. Quyền của agent, danh sách website và bước duyệt giống nhau ở cả hai.

## Chạy trình duyệt ở Steel

[Steel](https://steel.dev) cho thuê trình duyệt trên máy chủ của họ, nên trang web không chạy trên máy chủ CQA. Máy chủ chỉ tốn thêm khoảng 200 MB RAM khi có tác vụ và trả lại sau khoảng 10 phút không dùng.

1. Tạo tài khoản tại [app.steel.dev](https://app.steel.dev) và lấy API key.
2. Vào **AI Engines → Trình duyệt MCP**, dán key vào ô Steel ở bước **Nhà cung cấp trình duyệt**. Chỉ **Owner** thêm, đổi hoặc gỡ được key, vì mọi đăng nhập nằm trong tài khoản Steel của key đó.
3. Chọn website agent được mở, bật công tắc ở bước **Bật Trình duyệt MCP**, rồi bấm **Lưu** một lần. Steel kiểm tra key trước. Key sai thì phần còn lại chưa lưu và vẫn nằm trên trang.

### Website cần đăng nhập

Owner hoặc Admin có quyền sửa **AI Engines** làm được các bước này.

1. Ở bước **Website agent được mở**, bấm **Thêm đăng nhập** (cần lưu API key Steel trước). Nhập tên, trang đăng nhập, và trang làm việc nếu nằm ở địa chỉ khác.
2. Bấm **Đăng nhập**. Cửa sổ Steel mở trong tab mới, bạn tự nhập tài khoản, mật khẩu và mã OTP. CQA và agent không thấy mật khẩu.
3. Quay lại CQA và bấm **Đã đăng nhập xong**. Steel lưu đăng nhập trong khoảng một phút.
4. Mở **Trình duyệt MCP** của agent, chọn đăng nhập ở **Đăng nhập được dùng** rồi bấm **Lưu**. Agent chưa được chọn thì mở website như khách.

CQA dùng đăng nhập có website trùng với trang bắt đầu của tác vụ. Mỗi đăng nhập phục vụ một tác vụ tại một thời điểm, tác vụ khác xếp hàng chờ. Cửa sổ đăng nhập chỉ dành cho người mở nó. Người khác bấm **Đăng nhập lại** thì bắt đầu từ đầu, không vào được tài khoản của người trước.

::: warning Trước khi dùng
- Agent làm được mọi việc mà tài khoản đó làm được trên website, nên dùng tài khoản phụ có ít quyền. Mỗi lần bấm hoặc gõ vẫn phải có người duyệt.
- Người có quyền sửa **AI Agents** chọn được đăng nhập đã lưu cho agent.
- Nội dung trang và đăng nhập đã lưu nằm ở Steel. CQA tắt tính năng quay lại màn hình của Steel. Xóa một đăng nhập thì CQA xóa cả bản lưu ở Steel. Nếu lúc đó chưa có API key, Steel tự xóa sau 30 ngày không dùng.
- Steel tính tiền theo thời gian mở trình duyệt, kể cả lúc chờ người duyệt. Mỗi phiên dài nhất 1 giờ. Duyệt sau 1 giờ thì agent mở lại trang và có thể xin duyệt lại.
- Website tự đăng xuất, hoặc đăng nhập không dùng trong 30 ngày, thì phải đăng nhập lại.
- Website chống bot mạnh hoặc bắt giải captcha có thể chặn trình duyệt của Steel.
:::

Đổi hoặc gỡ API key thì CQA đóng các trình duyệt đang mở bằng key cũ. Key của tài khoản Steel khác thì phải đăng nhập lại các website.

## Chạy trình duyệt ở Kitesurf (Cloudflare)

[Kitesurf](https://developers.cloudflare.com/browser-run/kitesurf/) là trình duyệt của Cloudflare dành cho agent, chạy trong dịch vụ Browser Run và đang ở giai đoạn thử nghiệm.

1. Trong Cloudflare, chép **Account ID** (32 ký tự) và [tạo API token](https://dash.cloudflare.com/profile/api-tokens) có quyền **Browser Run - Edit**. Nên tạo token riêng, chỉ có quyền này.
2. Vào **AI Engines → Trình duyệt MCP**, nhập cả hai vào ô Kitesurf ở bước **Nhà cung cấp trình duyệt** rồi bấm **Lưu**. Chỉ **Owner** làm được. CQA mở thử một trình duyệt để kiểm tra trước khi lưu.
3. Nếu đã có key Steel, chọn **Website không cần đăng nhập mở ở** Kitesurf.

::: warning Trước khi dùng
- Kitesurf không giữ đăng nhập. Tác vụ cần đăng nhập đã lưu mà chưa có key Steel thì dừng và báo cần key Steel.
- Hết thời lượng trong ngày của tài khoản Cloudflare thì tác vụ dừng và ghi rõ lý do. Khi có quá nhiều trình duyệt mở cùng lúc, tác vụ xếp hàng rồi tự chạy lại.
- Trang đang chờ duyệt được giữ tối đa 1 giờ. Quá giờ, hoặc runner trình duyệt khởi động lại (bản gộp: khi CQA khởi động lại), thì agent mở lại trang, mất phần đã nhập dở và có thể xin duyệt lại.
- Duyệt cho agent sang website mới thì trình duyệt mở lại ở website đó, phần nhập dở và cookie của website trước không còn.
- Nội dung trang đi qua máy chủ của Cloudflare.
:::

Đổi hoặc gỡ key không đóng trình duyệt Kitesurf đang mở: tác vụ đang chạy dùng nốt, tối đa 1 giờ. Token bị lộ thì thu hồi trong Cloudflare, gỡ trong CQA thôi chưa đủ. Gỡ key Kitesurf mà còn key Steel thì tác vụ mới, và tác vụ được duyệt sau đó, chạy ở Steel.

## Ghi chú kỹ thuật cho người vận hành

Phần dưới dùng tên cấu hình và trạng thái tiếng Anh như trong dịch vụ trình duyệt.

Browser Tasks lets a CQA agent operate Chromium through Playwright MCP. Choose
a tenant's native agent when creating the task. CQA runs Planner,
Executor and Verifier, stores step checkpoints in MySQL and schedules work
through a dedicated Redis/Asynq queue.

While the tenant's [AI Agents switch](./agents.md#cong-tac-agents-ai) is off,
queued tasks wait, a running task returns to the queue at its next step, and
new tasks are refused. They continue when the switch is on again.

## Configure the runner

Browser Tasks needs `REDIS_URL` and one of two runners:

- **Embedded, rented browsers only.** The app image contains `browser-mcp-runner` without
  Chromium and sets `BROWSER_MCP_EMBEDDED_DIR`. CQA starts it as the
  unprivileged `node` user on loopback when the first rented browser opens and
  stops it after 10 minutes without any browser. It holds 2 active and 4 parked
  browsers. A workspace needs a Steel or Kitesurf key. No other setting is needed.
- **Separate, with its own Chromium.** Set `BROWSER_TASK_RUNNER_URL`, which takes
  precedence. Workspaces without a vendor key use this Chromium. Workspaces with
  a key open their browsers at that vendor through the same runner. Kitesurf
  needs a runner that reports `remote_auth` in its health check.

The optional `docker-compose.browser-tasks.yml` overlay provides the separate
runner and an HTTPS CONNECT proxy. CQA workers need MySQL and `REDIS_URL`. Chromium runs
as a non-root user with its sandbox active. Set the following values before
starting the overlay.

| Setting | Value |
| --- | --- |
| `BROWSER_MCP_RUNNER_TOKEN` | A randomly generated internal token of at least 32 bytes, shared by CQA and the runner |
| `BROWSER_MCP_ALLOWED_ORIGINS` | Comma-separated HTTPS origins used by the browser, including required resource and authentication origins |
| `BROWSER_MCP_SECCOMP_PROFILE` | Host path to the [Playwright Chromium seccomp profile](https://playwright.dev/docs/docker#crawling-and-scraping) |
| `BROWSER_MCP_MAX_SESSIONS` | Active browsers per runner, default 2, range 1–32 |
| `BROWSER_MCP_MAX_PARKED_SESSIONS` | Additional browsers held for approval, default 4, range 0–32 |
| `BROWSER_MCP_RETENTION_HOURS` | Inactive profile and artifact retention, default 168, range 72–8760 |
| `BROWSER_TASK_SETTINGS_JSON` | Optional initial settings, superseded by the first UI save for each tenant |

Compose mounts the task artifacts read-only in CQA. Keep the runner and proxy
ports private. Use one runner for each persistent profile volume. Each task has
its own Chromium user-data directory. Use a dedicated browser account and
restrict profile volume access according to the site's data retention policy.

### How Steel browsers work

CQA creates and releases each Steel browser. The runner receives only its
DevTools address and connects Playwright MCP to it. The proxy and
`BROWSER_MCP_ALLOWED_ORIGINS` can't see a remote browser, so the runner blocks
page navigation inside the browser instead, including redirects, popups and
frames, and bypasses service workers. Only the task's approved websites and the
sign-in page's website open, and CQA withholds a snapshot of any other page. An
approved page can still load files from other websites and send data to them.

The API key is encrypted in `app_settings`. `browser_logins` stores the name,
addresses, Steel profile ID and state of each saved sign-in, never cookies or
passwords. A task keeps its Steel browser while it waits for approval, also
across a CQA restart, and releases it when the task ends. If that fails, the
worker's 15-second poll tries again until the browser's hour is over. After a
browser with a sign-in ends, the next one waits until Steel reports the save as
done, at most 3 minutes, so that it never starts with older cookies. A task that
finds no free Steel browser, or whose sign-in is in use or being saved, stays
queued with `runner_busy`. A task ends at once with one of these codes when a
person must change the setup: `steel_not_configured`, `steel_key_invalid`,
`steel_no_credit`, `browser_login_required`, `browser_runner_outdated`.

The network must allow HTTPS and WebSocket connections from CQA, or from the
separate runner, to Steel's hosts under `steel.dev`.

### How Kitesurf browsers work

The runner connects Playwright MCP to
`wss://api.cloudflare.com/client/v4/accounts/{account_id}/browser-run/devtools/browser?browser=kitesurf`
and sends the token in the `Authorization` header, never in the address. That
connection is the browser: Cloudflare offers no session ID to return to, no
saved profile and no live view, and closing the connection ends the browser.
CQA names each one `ks-…` in `browser_tasks.remote_session`. Cloudflare ends a
browser that gets no command for a minute, so the runner sends a harmless one
every 20 seconds, also while the task waits for approval. If the runner
restarts, the task opens a new browser and loads its page again. The runner also
connects anew for a newly approved website, which starts a new browser there.

The same block on other websites runs inside the browser as at Steel, because
Cloudflare's own guardrails do not support Kitesurf. Kitesurf lets a request
through when the runner does not decide within 5 seconds. CQA checks the
website of the page again before the model sees a snapshot.

The account ID and token are encrypted together in `app_settings`. A key change
leaves open browsers alone: they end with their task or after an hour. The policy's `vendor` holds the choice for tasks
without a saved sign-in. While it is empty, CQA uses Steel when there is a Steel
key. A parked task keeps the browser it already has when the choice changes.
HTTP 429 from Cloudflare keeps a task queued with `runner_busy`, unless the
time for the day is used up. A task ends at once with `browser_not_configured`,
`kitesurf_key_invalid`, `kitesurf_limit` or `browser_runner_outdated` when a
person must change the setup, and with `steel_not_configured` when it needs a
saved sign-in without a Steel key.

The network must allow WebSocket connections from CQA, and from a separate
runner, to `api.cloudflare.com`.

## Configure a workspace

1. Open **AI Engines → Trình duyệt MCP**. These settings apply to every
   agent. The page lists the steps in order and names the ones still missing.
   One **Lưu** button saves the vendor keys first, then the other settings.
   Sign-ins are saved as they are added. Check the active and parked counts.
   Add safe HTTPS entry URLs and optional action pages. Choose the tools on each
   page and set 1,000–40,000 tokens and 30–600 seconds per new task. Turn on
   **Bật cho cả công ty** and save. Enabling requires a healthy runner and allowed origins.
   Disabling is possible while it is offline. Removing an entry also revokes
   its grants. A stale version returns HTTP 409. Reload before editing again.
2. Save the agent and runtime first. Open **Agents AI → Sửa → Trình duyệt MCP**,
   enable access and select entries. The agent's **Lưu** button saves them with
   the agent. Native uses the agent's model and provider. An agent still on
   Langflow cannot be given access here: [move it to native](./agents.md#chuyen-agent-khoi-langflow)
   first. Access it already has moves along with it. An empty tool selection permits only entry navigation and
   reading. An interaction must be permitted by both the agent and the page.
3. Use **Kiểm tra kết nối** on a saved entry. This opens the page in an isolated
   browser and calls the model once to request a snapshot. Provider charges
   may apply. Confirm the final page and whether interactions are allowed.
4. In **Agents AI → Phiên agent**, press **Giao việc trình duyệt**, select the
   agent and entry, enter a goal and start the task. The task opens as a session
   next to chat and console runs: its plan as a checklist, each browser call
   under the step it served, and approve, reject or review buttons when it waits
   for a person (see [Agent sessions](./agent-sessions.md)). Tasks start from
   this panel or the API. Ordinary chat messages do not start browser tasks
   automatically.

### Open websites

By default a task can start only on a configured entry, and it can open only
pages of that entry's website. Choose **Website bất kỳ do người giao việc
nhập** in the shared settings when staff need to send the agent to websites
that aren't configured in advance. Then:

- The person who starts a task may paste any public HTTPS page. Starting the
  task approves that page's website for this task only. Configured entries stay
  available as shortcuts, and an agent needs no saved entry.
- The agent may open any page of a website approved for its task. When it needs
  another website, the task stops at `waiting_for_human` with a **Mở trang**
  request that names the page and its website. Approving it adds the whole
  website to this task, up to 16 websites. Rejecting it ends the task.
- Clicks, typing and other interactions use the agent's own permitted tools on
  any approved website, and each one still waits for approval.
- Addresses with sign-in details or tokens, IP addresses and local names such as
  `.local` or `.internal` are always refused.

The runner starts each task's Chromium with the runner's own origins plus the
task's approved websites, and restarts it with the same profile after a person
approves a new website. The egress proxy asks the runner before it connects to
a host outside `BROWSER_MCP_ALLOWED_ORIGINS`. It checks the connecting
browser's own active task and connects only to a public address. The compose overlay
passes the runner URL and token to the proxy for this check. Enabling open
websites needs a runner that reports `task_origins` in its health check.
Turning the setting off revokes tasks that started outside configured entries
or have additional approved websites.

Default access is off. For existing deployments, an explicit `langflow_flows`
mapping initially permits the mapped agent on the tenant's configured sites
and actions. Native agents require an explicit grant. Each workspace stores its
own policy in MySQL. An example bootstrap value follows.

```json
{
  "sites": {
    "TENANT_ID": [
      {
        "entry_url": "https://portal.example.com/reports",
        "actions": {
          "https://portal.example.com/reports": ["browser_click", "browser_type"]
        }
      }
    ]
  },
  "langflow_flows": {
    "TENANT_ID": {
      "LANGFLOW_AGENT_ID": "BROWSER_DECISION_FLOW_ID"
    }
  }
}
```

Use exact HTTPS URLs. Static query strings and hash routes must match. Do not
include secrets. A separate SSO host may be used if its origin is allowed and
its exact action page is configured for the entry. An entry
page should be safe to open with a GET. List only the interaction tools
permitted for that page. The browser can navigate to any page of the entry's
website. Navigation to another website fails unless open websites are on (see
above). Additional navigation can follow a permitted, approved interaction
within the proxy's allowed origins. The worker stops at `waiting_for_human`
before any configured interaction, including click, typing, selection and key
presses. Check the URL, step goal, observed target labels when available, and
arguments. Reject unclear requests. Treat page content as untrusted.

An approval is single-use. If the browser has lost its page, CQA can reload
the same entry page and re-check the snapshot. If the page changed, the model
must request a new approval. If CQA cannot confirm whether an action ran, or
cannot verify its outcome, it stops at `needs_review` for an operator to
inspect the site. Record the result to mark it `reviewed` without replaying
the action. A browser restart can lose unsaved page state.

## Capacity and recovery

The worker runs up to two jobs at once per process and polls MySQL every 15
seconds for queued jobs or expired worker leases. If the runner is full, tasks
stay queued with `runner_busy`. The worker stops retrying capacity failures
once the task is over 48 hours old. An approval holds a separate parked slot
for up to 24 hours. If none is available, the task enters `needs_review` with
`parked_capacity` before any interaction. Resolve pending approvals before
starting more interactive work. Idle active sessions are reaped after five
minutes. Failed child cleanup quarantines the affected profile until restart.
The retention sweep skips active, parked and quarantined profiles. The runner
retention setting does not purge MySQL history.

## Langflow flow contract (legacy)

This applies only to agents that still run on Langflow. The app no longer has
a field for the decision flow. Existing settings keep working until the agent
moves to native.

The flow is a dedicated text-input decision flow with one model request, no connected
browser or ERP tools, no chat history components and a chat output. It
differs from the workspace's private, public and agent chat flows. It runs only
with the Langflow URL and API key saved for the tenant. Shared environment
credentials are insufficient. Browser requests reject redirects.

The input is a JSON string. The flow should use `system` as its system prompt,
pass `input` and the allowed `tools` as data, and set the model's output cap
from `max_output_tokens`. Return the model's JSON as text in the chat output.
Use the model's token usage metadata when available.

| `phase` | Decision JSON |
| --- | --- |
| `planner` | `{"steps":[{"goal":"…","checklist":["…"],"postcondition":{"kind":"element_text","value":"…"}}]}` with 3–10 steps |
| `executor` | `{"tool":"browser_click","arguments":{"target":"…"}}` or `{"done":true,"data":{}}` |
| `verifier` | `{"pass":false,"reason":"The expected text is missing."}` |

## API

Base path `/api/v1/tenants/{tenantId}/browser-tasks`. Tenant owners can view,
create and approve tasks. Tenant admins need the corresponding AI Agent
Management read or write permission. Sales agents also require the corresponding
Sales Agent Management permission. Workspace settings require AI Engines read
or write permission. Without a runner these routes are unavailable.

| Method and path | Request or response |
| --- | --- |
| `GET /settings`, `PUT /settings` | Version, enabled, sites, max_tokens, max_seconds and `vendor` (`steel` or `kitesurf`, kept when omitted). The response includes runner health, `steel` with `has_key` and `required`, `kitesurf` with `has_key`, and the `vendor` in use |
| `PUT /settings/steel` | Owner only. `api_key`, checked with Steel before it is saved, or `clear_key`. Returns `has_key` and the `vendor` in use, never the key |
| `PUT /settings/kitesurf` | Owner only. `account_id` and `api_token`, checked with Cloudflare before they are saved, or `clear_key`. Returns `has_key` and the `vendor` in use, never the key |
| `GET /settings/logins`, `POST /settings/logins` | Saved sign-ins with their state. Create with `name`, `login_url` and optional `site_url` |
| `DELETE /settings/logins/{loginId}` | Deletes the sign-in and its Steel profile. Returns `409` while it is in use |
| `POST /settings/logins/{loginId}/session` | Opens the sign-in browser for 15 minutes. Returns `view_url`, which gives full control of it, only to the person who opened it. Others get `409` |
| `POST /settings/logins/{loginId}/finish`, `DELETE /settings/logins/{loginId}/session` | Saves the sign-in, for the person who opened it, or closes the browser without using it |
| `GET /agents/{agentId}`, `PUT /agents/{agentId}` | Version, enabled, runtime, entries, tools, flow_id and logins |
| `POST /agents/{agentId}/test` | Saved entry_url. Returns page and interaction_allowed |
| `GET /` | Up to 100 tasks with pending approvals and manual reviews first, plus available agents and entries |
| `POST /` | JSON `agent_id`, `goal`, `entry_url`. Returns `202` with the task ID and runtime |
| `GET /{taskId}` | Task status, plan revisions, step counters and the pending approval when present |
| `GET /{taskId}/logs?after=0` | Up to 100 events, ordered by ID. Use `next_after` for the next page |
| `POST /{taskId}/approval` | JSON `approval_id` and `decision` set to `approve` or `reject`. Stale and used approvals return `409` |
| `POST /{taskId}/review` | JSON `decision` set to `acknowledge` and a nonempty `note` of up to 160 characters |

Tasks have up to 15 browser calls per step across attempts. They start with one
attempt and can retry twice, then replan up to twice. Limits are 20 planned
steps across all plans, 40,000 tokens, 10 minutes excluding time waiting for
approval or capacity, and 24 hours per approval. When a provider omits token usage, CQA
retains a conservative reservation for that request.

## Tests

From `backend/`, run `go test ./browseragent/... ./ai ./api ./workers`. Set
`CQA_TEST_MYSQL_DSN` and `CQA_BROWSER_TEST_REDIS_URL` to dedicated test databases
to run the durable checkpoint and queue/approval integration tests. The
integration tests restart the worker during approval and exercise eight tasks
across both runtimes with simulated capacity failures and duplicate enqueues.
Run `go test -race -count=1 -p 1 ./browseragent/... ./api ./engine ./api/handlers -run 'Browser|TestApprovalBefore|TestRetryReplan|TestBudgetSurvives|TestCheckpointResumes'`
with isolated fixtures. The concurrency test uses scripted models and browser calls.

From `browser-mcp-runner/`, run `npm ci`, `npm test`, and
`npm run test:smoke`. Install Chromium for the pinned Playwright version first.
Set `BROWSER_MCP_RUN_GO_SMOKE=1` to exercise Go MCP and snapshot parsing in the
same real browser fixture. Include `CQA_TEST_MYSQL_DSN` for a real Chromium
approval and resume test using a scripted model. From `frontend/`, run
`npx vitest run src/__tests__/browser-settings.spec.ts src/__tests__/browser-task-create.spec.ts`
and `npm run build`.
