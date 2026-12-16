<template>
  <v-card class="pa-4 pa-sm-6" data-testid="sepay-settings">
    <div class="d-flex align-center ga-2 text-subtitle-1 font-weight-bold mb-1">
      <v-icon size="20" color="primary">mdi-bank-transfer</v-icon>
      <span>Ngân hàng (SePay)</span>
    </div>
    <div class="text-body-2 text-medium-emphasis mb-4">
      SePay theo dõi tài khoản ngân hàng của công ty và báo cho CQA ngay khi có tiền vào hoặc ra. CQA dùng các báo này cho
      tác vụ "Báo tiền chuyển khoản (SePay)" trong mục Tác vụ AI: tự gửi tin vào nhóm Zalo / Telegram / email, thay cho việc kế toán tổng hợp tay.
    </div>

    <v-progress-linear v-if="loading" indeterminate color="primary" class="mb-4" />
    <v-alert v-if="error" type="error" variant="tonal" density="compact" class="mb-4">{{ error }}</v-alert>

    <template v-if="data">
      <!-- Status -->
      <v-alert v-if="!data.status.has_secret" type="warning" variant="tonal" density="compact" class="mb-4">
        Chưa kết nối: CQA chưa có khoá bảo mật nên sẽ từ chối mọi webhook từ SePay. Làm theo 3 bước dưới đây.
      </v-alert>
      <v-alert v-else-if="data.status.last_error" type="error" variant="tonal" density="compact" class="mb-4">
        Lần gần nhất SePay gọi vào bị từ chối ({{ formatTime(data.status.last_error.at) }}): {{ data.status.last_error.reason }}.
        Thường do khoá trong webhook trên my.sepay.vn khác khoá đang lưu ở đây, hoặc chọn sai kiểu xác thực.
      </v-alert>
      <v-alert v-else type="success" variant="tonal" density="compact" class="mb-4">
        Đã cài khoá ({{ data.status.auth_type === 'hmac' ? 'HMAC-SHA256' : 'API Key' }}, kết thúc bằng …{{ data.status.secret_hint }}).
        <span v-if="data.last_received_at">Giao dịch gần nhất nhận lúc {{ formatTime(data.last_received_at) }}.</span>
        <span v-else>Chưa nhận giao dịch nào.</span>
        <span v-if="data.active_jobs === 0"> Chưa có tác vụ báo tiền nào đang bật: vào Tác vụ AI › Tạo tác vụ › "Báo tiền chuyển khoản (SePay)".</span>
      </v-alert>

      <!-- Step 1 -->
      <div class="text-subtitle-2 font-weight-bold mb-1">Bước 1 · Địa chỉ nhận webhook</div>
      <div class="text-body-2 text-medium-emphasis mb-2">Dán địa chỉ này vào ô "URL nhận webhook" khi tạo webhook trên my.sepay.vn.</div>
      <v-text-field
        :model-value="webhookURL"
        readonly
        density="compact"
        variant="outlined"
        class="mb-1"
        data-testid="sepay-webhook-url"
      >
        <template #append-inner>
          <v-btn size="small" variant="text" icon="mdi-content-copy" aria-label="Sao chép địa chỉ" @click="copy(webhookURL)" />
        </template>
      </v-text-field>
      <div v-if="!data.webhook_url" class="text-caption text-warning mb-4">
        Địa chỉ trên lấy theo trang bạn đang mở. Nếu CQA có tên miền công khai khác, sửa "Địa chỉ ứng dụng" trong Cài đặt › Chung.
      </div>
      <div v-else class="mb-4" />

      <!-- Step 2 -->
      <div class="text-subtitle-2 font-weight-bold mb-1">Bước 2 · Khoá bảo mật</div>
      <div class="text-body-2 text-medium-emphasis mb-2">
        Khoá giúp CQA chắc chắn tin báo đến từ SePay, không phải ai đó giả mạo. Chọn cùng một kiểu ở đây và trên my.sepay.vn.
      </div>
      <v-alert v-if="!isOwner" type="info" variant="tonal" density="compact" class="mb-4">
        Chỉ chủ tài khoản CQA mới cài hoặc đổi được khoá.
      </v-alert>
      <template v-else>
        <v-radio-group v-model="authType" inline hide-details class="mb-2">
          <v-radio value="hmac" label="HMAC-SHA256 (khuyên dùng)" />
          <v-radio value="apikey" label="API Key" />
        </v-radio-group>
        <div class="d-flex flex-wrap ga-2 align-center mb-2">
          <v-btn color="primary" variant="tonal" prepend-icon="mdi-key-plus" :loading="generating" data-testid="sepay-generate-secret" @click="generate">
            Tạo khoá mới
          </v-btn>
          <span class="text-caption text-medium-emphasis">hoặc dán khoá đã tạo trên my.sepay.vn:</span>
        </div>
        <div class="d-flex flex-wrap ga-2 align-center mb-2">
          <v-text-field
            v-model="pastedSecret"
            :label="authType === 'hmac' ? 'Secret Key từ SePay' : 'API Key từ SePay'"
            type="password"
            autocomplete="new-password"
            density="compact"
            hide-details
            style="max-width: 420px"
          />
          <v-btn variant="outlined" :loading="saving" :disabled="!pastedSecret.trim() && authType === data.status.auth_type" @click="save">Lưu</v-btn>
        </div>
        <v-alert v-if="newSecret" type="warning" variant="tonal" density="compact" class="mb-2">
          <div class="mb-1">Khoá mới (chỉ hiện một lần, hãy sao chép ngay và dán vào webhook trên my.sepay.vn):</div>
          <div class="d-flex align-center ga-2">
            <code class="secret">{{ newSecret }}</code>
            <v-btn size="small" variant="text" icon="mdi-content-copy" aria-label="Sao chép khoá" @click="copy(newSecret)" />
          </div>
          <div class="text-caption mt-1">Khoá cũ hết hiệu lực ngay: webhook trên SePay phải đổi sang khoá này, nếu không SePay sẽ bị từ chối.</div>
        </v-alert>
        <div v-if="saveMessage" class="text-caption text-success mb-2">{{ saveMessage }}</div>
      </template>

      <!-- Step 3 -->
      <div class="text-subtitle-2 font-weight-bold mt-4 mb-1">Bước 3 · Tạo webhook trên my.sepay.vn</div>
      <ol class="text-body-2 steps mb-4">
        <li>Đăng nhập <b>my.sepay.vn</b>. Nên thử trước ở <b>Test mode</b> (menu bên trái), rồi làm lại y hệt ở chế độ thật.</li>
        <li>Vào <b>Webhooks</b> › <b>Thêm webhook</b>. Đặt tên, ví dụ "CQA báo tiền".</li>
        <li>Sự kiện: chọn <b>Tiền vào</b> (hoặc cả tiền ra nếu nhóm cần biết). Chọn các tài khoản ngân hàng cần báo.</li>
        <li><b>Tắt</b> "Dùng để xác thực thanh toán" (CQA chỉ báo tin, không xác nhận đơn). Để tắt các bộ lọc mã thanh toán.</li>
        <li>URL nhận webhook: dán địa chỉ ở Bước 1. Kiểu nội dung: <b>application/json</b>.</li>
        <li>Bảo mật: chọn đúng kiểu đã chọn ở Bước 2 (<b>HMAC-SHA256</b> hoặc <b>API Key</b>) và dán khoá.</li>
        <li>Lưu, rồi bấm <b>Mô phỏng giao dịch</b> (Test mode) hoặc chuyển thử một khoản nhỏ. Giao dịch sẽ hiện ở bảng dưới.</li>
        <li>Khi đã chạy ổn: trong webhook bật <b>Tự động gửi lại khi server trả lỗi</b> và <b>Bật cảnh báo khi webhook gặp lỗi liên tiếp</b>.</li>
      </ol>

      <!-- Accounts seen -->
      <div class="text-subtitle-2 font-weight-bold mb-1">Tài khoản SePay đã gửi về</div>
      <div v-if="!data.accounts.length" class="text-body-2 text-medium-emphasis">Chưa có giao dịch nào.</div>
      <v-table v-else density="compact">
        <thead><tr><th>Ngân hàng</th><th>Tài khoản</th><th>VA</th><th class="text-right">Số giao dịch</th><th>Gần nhất</th><th v-if="isOwner">Giao dịch</th></tr></thead>
        <tbody>
          <tr v-for="a in data.accounts" :key="a.gateway + a.account_number + (a.sub_account || '')">
            <td><BankLogo :gateway="a.gateway" /></td>
            <td>{{ a.account_number }}</td>
            <td>{{ a.sub_account || '—' }}</td>
            <td class="text-right">{{ a.count }}</td>
            <td>{{ formatTime(a.last_at) }}</td>
            <td v-if="isOwner">
              <v-btn size="small" variant="tonal" color="primary" class="text-none"
                prepend-icon="mdi-format-list-bulleted" @click="selectedAccount = a">Xem giao dịch</v-btn>
            </td>
          </tr>
        </tbody>
      </v-table>
      <div v-if="accountPageCount > 1" class="account-pagination mt-3">
        <div class="text-caption text-medium-emphasis">
          {{ accountRangeText }}
        </div>
        <v-pagination
          :model-value="accountPage"
          :length="accountPageCount"
          :total-visible="5"
          density="compact"
          aria-label="Chuyển trang tài khoản SePay"
          @update:model-value="loadAccountsPage"
        />
      </div>
    </template>
    <v-dialog v-if="selectedAccount && isOwner" :model-value="true" max-width="1100"
      @update:model-value="selectedAccount = null">
      <v-card class="pa-3 pa-sm-6">
        <div class="d-flex align-center flex-wrap ga-2 mb-4 account-heading">
          <BankLogo :gateway="selectedAccount.gateway" />
          <strong>{{ selectedAccount.account_number }}</strong>
          <span v-if="selectedAccount.sub_account">VA {{ selectedAccount.sub_account }}</span>
          <v-spacer />
          <v-btn icon="mdi-close" variant="text" aria-label="Đóng" @click="selectedAccount = null" />
        </div>
        <SePayJournal :tenant-id="tenantId" :account="selectedAccount" @deleted="loadAccountsPage(accountPage)" />
      </v-card>
    </v-dialog>
    <v-snackbar v-model="copied" timeout="1500" color="success">Đã sao chép</v-snackbar>
  </v-card>
</template>

<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import BankLogo from '../ops-report/BankLogo.vue'
import SePayJournal from '../ops-report/SePayJournal.vue'
import api from '../../api'
import { useAuthStore } from '../../stores/auth'
import { sepayWebhookURL } from '../../utils/sepay-notify'

const props = defineProps<{ tenantId: string }>()
const authStore = useAuthStore()
const isOwner = computed(() => authStore.tenantPerms.role === 'owner')

interface Status { auth_type: 'hmac' | 'apikey'; has_secret: boolean; secret_hint: string; last_error?: { at: string; reason: string } | null }
interface SeenAccount { gateway: string; account_number: string; sub_account?: string; count: number; last_at: string }
interface SettingsData {
  webhook_path: string
  webhook_url: string
  status: Status
  last_received_at: string | null
  accounts: SeenAccount[]
  active_jobs: number
  accounts_total?: number
  accounts_page?: number
}

const selectedAccount = ref<SeenAccount | null>(null)
const accountPageSize = 10

const data = ref<SettingsData | null>(null)
const loading = ref(false)
const error = ref('')
const authType = ref<'hmac' | 'apikey'>('hmac')
const pastedSecret = ref('')
const newSecret = ref('')
const saving = ref(false)
const generating = ref(false)
const saveMessage = ref('')
const copied = ref(false)
const accountPage = ref(1)
let loadRequestId = 0

const webhookURL = computed(() => data.value?.webhook_url || (data.value ? sepayWebhookURL(data.value.webhook_path) : ''))
const accountTotal = computed(() => data.value?.accounts_total ?? data.value?.accounts.length ?? 0)
const accountPageCount = computed(() => Math.max(1, Math.ceil(accountTotal.value / accountPageSize)))
const accountRangeText = computed(() => {
  const start = (accountPage.value - 1) * accountPageSize + 1
  const end = Math.min(accountPage.value * accountPageSize, accountTotal.value)
  return `${start}–${end} trong ${accountTotal.value} tài khoản`
})

function formatTime(iso: string) {
  if (!iso) return '—'
  return new Date(iso).toLocaleString('vi-VN', { timeZone: 'Asia/Ho_Chi_Minh', hour: '2-digit', minute: '2-digit', day: '2-digit', month: '2-digit', year: 'numeric' })
}

async function copy(text: string) {
  try {
    await navigator.clipboard.writeText(text)
    copied.value = true
  } catch { /* the field stays selectable */ }
}

async function load() {
  const requestId = ++loadRequestId
  const tenantId = props.tenantId
  loading.value = true
  error.value = ''
  try {
    const { data: d } = await api.get(`/tenants/${tenantId}/settings/sepay`, { params: { page: 1 } })
    if (requestId !== loadRequestId || tenantId !== props.tenantId) return
    data.value = d
    accountPage.value = d.accounts_page || 1
    authType.value = d.status.auth_type || 'hmac'
  } catch (err: any) {
    if (requestId !== loadRequestId || tenantId !== props.tenantId) return
    error.value = err?.response?.data?.error || 'Không tải được cài đặt SePay.'
  } finally {
    if (requestId === loadRequestId) loading.value = false
  }
}

async function loadAccountsPage(page: number) {
  const requestId = ++loadRequestId
  const tenantId = props.tenantId
  loading.value = true
  error.value = ''
  try {
    const { data: d } = await api.get(`/tenants/${tenantId}/settings/sepay`, { params: { page } })
    if (requestId !== loadRequestId || tenantId !== props.tenantId || !data.value) return
    data.value = {
      ...data.value,
      last_received_at: d.last_received_at,
      accounts: d.accounts,
      accounts_total: d.accounts_total,
      accounts_page: d.accounts_page,
    }
    accountPage.value = d.accounts_page || page
  } catch (err: any) {
    if (requestId !== loadRequestId || tenantId !== props.tenantId) return
    error.value = err?.response?.data?.error || 'Không tải được danh sách tài khoản SePay.'
  } finally {
    if (requestId === loadRequestId) loading.value = false
  }
}

async function generate() {
  if (data.value?.status.has_secret && !window.confirm('Tạo khoá mới sẽ làm khoá cũ hết hiệu lực ngay. Tiếp tục?')) return
  generating.value = true
  saveMessage.value = ''
  try {
    const { data: d } = await api.post(`/tenants/${props.tenantId}/settings/sepay/secret`, { auth_type: authType.value })
    newSecret.value = d.secret
    if (data.value) data.value.status = d.status
  } catch (err: any) {
    error.value = err?.response?.data?.error || 'Không tạo được khoá.'
  } finally {
    generating.value = false
  }
}

async function save() {
  saving.value = true
  saveMessage.value = ''
  error.value = ''
  try {
    const { data: d } = await api.put(`/tenants/${props.tenantId}/settings/sepay`, { auth_type: authType.value, secret: pastedSecret.value })
    if (data.value) data.value.status = d.status
    pastedSecret.value = ''
    newSecret.value = ''
    saveMessage.value = 'Đã lưu khoá.'
  } catch (err: any) {
    error.value = err?.response?.data?.error || 'Không lưu được.'
  } finally {
    saving.value = false
  }
}

watch(() => props.tenantId, () => {
  selectedAccount.value = null
  accountPage.value = 1
  data.value = null
  load()
})
onMounted(load)
</script>

<style scoped>
.account-heading { overflow-wrap: anywhere; }
.steps { padding-left: 20px; }
.steps li { margin-bottom: 4px; }
.secret { word-break: break-all; font-size: 0.85rem; }
.account-pagination { display: flex; align-items: center; justify-content: space-between; gap: 12px; flex-wrap: wrap; }
@media (max-width: 599px) {
  .account-pagination { justify-content: center; }
  .account-pagination > div:first-child { width: 100%; text-align: center; }
}
</style>
