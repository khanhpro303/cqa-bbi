<template>
  <section class="journal">
    <header class="d-flex align-center ga-3 mb-4">
      <img src="/assets/sepay-blue.svg" alt="SePay" class="provider" />
      <v-spacer />
      <v-btn icon="mdi-refresh" aria-label="Tải lại giao dịch" variant="text" size="small"
        :loading="loading" @click="load(page)" />
    </header>

    <div v-ascii-reveal class="summary mb-4">
      <div v-for="tile in tiles" :key="tile.label" class="metric border rounded-lg" data-ascii="surface">
        <v-icon :color="tile.color" size="20">{{ tile.icon }}</v-icon>
        <span class="text-body-2">{{ tile.label }}</span>
        <strong data-ascii-value :class="'text-' + tile.color">{{ result ? money(tile.amount) : '—' }}</strong>
      </div>
    </div>

    <v-card variant="flat" class="border ledger rounded-lg">
      <div class="filters pa-4">
        <v-text-field v-model="q" label="Tìm kiếm" prepend-inner-icon="mdi-magnify" clearable
          density="compact" variant="outlined" hide-details />
        <v-select v-model="type" :items="directions" label="Loại giao dịch" density="compact" variant="outlined" hide-details />
        <v-select v-model="customer" :items="customerStates" label="Khách hàng" density="compact" variant="outlined" hide-details />
        <v-text-field v-model="from" type="date" label="Từ ngày" :max="to || undefined" density="compact" variant="outlined" hide-details />
        <v-text-field v-model="to" type="date" label="Đến ngày" :min="from || undefined" density="compact" variant="outlined" hide-details />
      </div>
      <v-progress-linear v-if="loading" indeterminate color="primary" />
      <v-alert v-else-if="error" type="error" variant="tonal">{{ error }}</v-alert>
      <template v-else-if="result">
        <div class="row headings text-medium-emphasis text-caption bg-surface-light">
          <span>Thời gian</span><span>Ngân hàng</span><span>Nội dung giao dịch</span><span class="text-right">Số tiền</span>
        </div>
        <div v-for="tx in result.transactions" :key="tx.id" class="row entry border-t">
          <time class="when" :datetime="tx.transaction_date">{{ date(tx.transaction_date) }}</time>
          <div class="bank">
            <BankLogo :gateway="tx.gateway" />
            <div class="text-caption">{{ tx.account_number }}<span v-if="tx.sub_account"> · VA {{ tx.sub_account }}</span></div>
          </div>
          <div class="memo">
            {{ tx.content || tx.description || 'Không có nội dung' }}
            <div class="text-caption text-medium-emphasis">#{{ tx.reference_code || tx.sepay_id }}<span v-if="tx.code"> · {{ tx.code }}</span></div>
            <div class="customer">
              <span v-if="tx.customer_code" class="confirmed" :title="confirmedBy(tx)">
                <v-icon size="16" color="success">mdi-account-check</v-icon> {{ customerLabel(tx.customer_code, tx.customer_name) }}
              </span>
              <span v-else-if="tx.not_customer_reason" class="confirmed not-customer" :title="confirmedBy(tx)">
                <v-icon size="16" color="info">mdi-account-off-outline</v-icon> Không phải tiền khách: {{ tx.not_customer_reason }}
              </span>
              <span v-else-if="tx.suggested_customer_code" class="suggested text-medium-emphasis">
                Gợi ý: {{ customerLabel(tx.suggested_customer_code, tx.suggested_customer_name) }}
              </span>
              <v-btn v-if="canSetCustomer" class="set-customer" variant="text" size="x-small" color="primary" @click="choosing = tx">
                {{ tx.customer_code || tx.not_customer_reason ? 'Sửa' : tx.suggested_customer_code ? 'Xác nhận' : 'Gắn khách' }}
              </v-btn>
            </div>
          </div>
          <strong class="amount" :class="tx.transfer_type === 'in' ? 'text-success' : 'text-error'">{{ signed(tx) }}</strong>
          <v-btn v-if="owner" class="remove" variant="text" size="small" icon="mdi-delete-outline" color="error"
            :aria-label="'Xoá giao dịch ' + tx.sepay_id" title="Xoá vĩnh viễn" @click="pending = tx; deleteError = ''" />
        </div>
        <div v-if="!result.transactions.length" class="pa-8 text-center text-medium-emphasis">
          <v-icon size="36" class="mb-2">mdi-bank-transfer</v-icon>
          <p>{{ filtered ? 'Không có giao dịch phù hợp.' : 'Chưa có giao dịch từ SePay.' }}</p>
          <v-btn v-if="filtered" variant="text" color="primary" @click="clearFilters">Xoá bộ lọc</v-btn>
        </div>
        <footer class="border-t pa-3 d-flex flex-wrap align-center justify-space-between ga-2">
          <span class="text-body-2 text-medium-emphasis">{{ result.totals.transaction_count.toLocaleString('vi-VN') }} giao dịch</span>
          <v-pagination v-if="pages > 1" :model-value="page" :length="pages" :total-visible="5"
            density="compact" @update:model-value="load" />
        </footer>
      </template>
    </v-card>

    <SePayCustomerDialog v-if="choosing" :tenant-id="tenantId" :tx="choosing" @close="choosing = null" @saved="customerSaved"
      :summary="signed(choosing) + ' · ' + date(choosing.transaction_date) + ' · ' + (choosing.content || choosing.description || 'Không có nội dung')" />

    <v-dialog v-if="pending" :model-value="true" :persistent="deleting" max-width="460" @update:model-value="pending = null">
      <v-card class="pa-5">
        <h2 class="text-h6">Xoá vĩnh viễn giao dịch?</h2>
        <div class="my-4 pa-3 rounded-lg border memo">
          <div class="d-flex align-center justify-space-between ga-2"><BankLogo :gateway="pending.gateway" /><strong>{{ signed(pending) }}</strong></div>
          <div>{{ pending.account_number }}<span v-if="pending.sub_account"> · VA {{ pending.sub_account }}</span> · {{ date(pending.transaction_date) }}</div>
          <div class="text-caption">Mã SePay #{{ pending.sepay_id }} · {{ pending.reference_code }}</div>
          <div class="memo">{{ pending.content || pending.description }}</div>
        </div>
        <p class="text-body-2">Giao dịch sẽ bị xoá khỏi CQA và không thể khôi phục. Thao tác này không thay đổi giao dịch tại ngân hàng hoặc SePay.</p>
        <v-alert v-if="deleteError" type="error" variant="tonal" class="mt-3">{{ deleteError }}</v-alert>
        <div class="d-flex justify-end ga-2 mt-5">
          <v-btn variant="text" :disabled="deleting" @click="pending = null">Huỷ</v-btn>
          <v-btn color="error" :loading="deleting" @click="remove">Xoá vĩnh viễn</v-btn>
        </div>
      </v-card>
    </v-dialog>
    <v-snackbar v-model="deleted" color="success" timeout="2500">Đã xoá giao dịch khỏi CQA.</v-snackbar>
  </section>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import api from '../../api'
import { useAuthStore } from '../../stores/auth'
import BankLogo from './BankLogo.vue'
import SePayCustomerDialog from './SePayCustomerDialog.vue'
import { customerLabel, type SePayCustomerFields } from '../../utils/sepay-customer'
import { vAsciiReveal } from '../../utils/asciiReveal'

interface Account { gateway: string; account_number: string; sub_account?: string }
interface Transaction extends Account, SePayCustomerFields {
  id: string
  sepay_id: number
  transaction_date: string
  transfer_type: 'in' | 'out'
  transfer_amount: number
  content: string
  description: string
  reference_code: string
  code: string
}
interface Journal {
  transactions: Transaction[]
  totals: { money_in: number; money_out: number; transaction_count: number }
  page: number
  page_size: number
}

const props = defineProps<{ tenantId: string; account?: Account }>()
const emit = defineEmits<{ deleted: [] }>()
const auth = useAuthStore()
const owner = computed(() => auth.tenantPerms.role === 'owner')
const directions = [
  { title: 'Tất cả', value: '' },
  { title: 'Thu', value: 'in' },
  { title: 'Chi', value: 'out' },
]
const customerStates = [
  { title: 'Tất cả', value: '' },
  { title: 'Đã xác nhận', value: 'confirmed' },
  { title: 'Chưa xác nhận', value: 'unconfirmed' },
  { title: 'Không phải khách', value: 'not_customer' },
]
const canSetCustomer = computed(() => auth.canView('reports') && auth.canEdit('crm'))
const q = ref('')
const type = ref('')
const customer = ref('')
const from = ref('')
const to = ref('')
const filtered = computed(() => q.value || type.value || customer.value || from.value || to.value)
const result = ref<Journal>()
const page = ref(1)
const pages = computed(() => result.value ? Math.ceil(result.value.totals.transaction_count / result.value.page_size) : 0)
const loading = ref(false)
const error = ref('')
const pending = ref<Transaction | null>(null)
const choosing = ref<Transaction | null>(null)
const deleting = ref(false)
const deleted = ref(false)
const deleteError = ref('')
const tiles = computed(() => {
  const { money_in, money_out } = result.value?.totals ?? { money_in: 0, money_out: 0 }
  return [
    { label: 'Tổng thu', amount: money_in, color: 'success', icon: 'mdi-arrow-bottom-left' },
    { label: 'Tổng chi', amount: money_out, color: 'error', icon: 'mdi-arrow-top-right' },
    { label: 'Chênh lệch', amount: money_in - money_out, color: 'info', icon: 'mdi-swap-horizontal' },
  ]
})
const money = new Intl.NumberFormat('vi-VN', { style: 'currency', currency: 'VND' }).format
const timeFormat = new Intl.DateTimeFormat('vi-VN', {
  timeZone: 'Asia/Ho_Chi_Minh', hour: '2-digit', minute: '2-digit', day: '2-digit', month: '2-digit', year: 'numeric',
})
const date = (iso: string) => timeFormat.format(new Date(iso))
const signed = (tx: Transaction) => (tx.transfer_type === 'in' ? '+' : '−') + money(tx.transfer_amount)

const confirmedBy = (tx: Transaction) => {
  const how = tx.customer_source === 'staff_reply' ? 'trả lời trong nhóm Zalo' : 'chọn trong nhật ký'
  return `${tx.customer_confirmed_by || 'Nhân viên'} ${how}${tx.customer_confirmed_at ? ' lúc ' + date(tx.customer_confirmed_at) : ''}`
}

// The row is updated in place, so it stays visible under the "chưa xác nhận" filter.
function customerSaved(saved: Partial<SePayCustomerFields>) {
  if (choosing.value) Object.assign(choosing.value, saved)
  choosing.value = null
}

function clearFilters() {
  q.value = type.value = customer.value = from.value = to.value = ''
}

let requestId = 0
let timer: ReturnType<typeof setTimeout> | undefined
async function load(nextPage: number) {
  clearTimeout(timer)
  const id = ++requestId
  result.value = undefined
  if (from.value && to.value && from.value > to.value) {
    error.value = 'Ngày kết thúc phải từ ngày bắt đầu trở đi.'
    loading.value = false
    return
  }
  loading.value = true
  error.value = ''
  const account = props.account
  const path = account ? 'settings' : 'ops-reports'
  try {
    const { data } = await api.get<Journal>(`/tenants/${props.tenantId}/${path}/sepay/transactions`, {
      params: {
        page: nextPage, q: q.value?.trim() || undefined, type: type.value || undefined, customer: customer.value || undefined,
        from: from.value || undefined, to: to.value || undefined,
        ...(account && { gateway: account.gateway, account_number: account.account_number, sub_account: account.sub_account || '' }),
      },
    })
    if (id !== requestId) return
    result.value = data
    page.value = data.page
  } catch {
    if (id === requestId) error.value = 'Không tải được nhật ký thu chi. Vui lòng tải lại.'
  } finally {
    if (id === requestId) loading.value = false
  }
}

watch([q, type, customer, from, to], () => {
  clearTimeout(timer)
  requestId++
  page.value = 1
  result.value = undefined
  loading.value = true
  timer = setTimeout(() => load(1), 300)
})

async function remove() {
  if (!pending.value || deleting.value || !owner.value) return
  deleting.value = true
  deleteError.value = ''
  try {
    await api.delete(`/tenants/${props.tenantId}/settings/sepay/transactions/${encodeURIComponent(pending.value.id)}`)
    pending.value = null
    deleted.value = true
    emit('deleted')
    await load(page.value)
  } catch {
    deleteError.value = 'Không xoá được giao dịch. Vui lòng thử lại.'
  } finally {
    deleting.value = false
  }
}

onBeforeUnmount(() => {
  clearTimeout(timer)
  requestId++
})
load(1)
</script>

<style scoped>
.journal { font-size: 14px; font-variant-numeric: tabular-nums; }
.provider { width: 76px; padding: 4px 6px; background: white; border-radius: 6px; }
.summary, .filters, .row { display: grid; align-items: center; gap: 14px; }
.summary { grid-template-columns: repeat(3, minmax(0, 1fr)); }
.metric { padding: 16px 20px; background: rgb(var(--v-theme-surface)); }
.metric i { margin-right: 6px; border-radius: 8px; padding: 14px; background: rgba(var(--v-theme-info), .1); }
.metric:first-child i { background: rgba(var(--v-theme-success), .12); }
.metric:nth-child(2) i { background: rgba(var(--v-theme-error), .1); }
.v-theme--light .journal :is(strong, i).text-success { color: #097453 !important; }
.v-theme--light .journal :is(strong, i).text-error { color: #bc3038 !important; }
.v-theme--light .journal :is(strong, i).text-info { color: #245ca8 !important; }
.metric strong { display: block; font-size: clamp(18px, 2vw, 26px); margin-top: 6px; overflow-wrap: anywhere; }
.ledger { border-color: rgba(var(--v-border-color), var(--v-border-opacity)); }
.filters { grid-template-columns: minmax(170px, 2fr) repeat(4, minmax(136px, 1fr)); }
.customer { display: flex; flex-wrap: wrap; align-items: center; gap: 2px 6px; margin-top: 4px; font-size: 13px; }
.confirmed { font-weight: 600; }
.row { grid-template-columns: 94px 150px minmax(0, 1fr) minmax(145px, 20%) 36px; padding: 12px 16px; }
.when, .bank, .memo { overflow-wrap: anywhere; }
.when { color: rgba(var(--v-theme-on-surface), 0.72); }
.amount { text-align: right; font-size: 15px; }
.entry:hover { background: rgba(var(--v-theme-primary), .035); }
.journal { container-type: inline-size; }
@container (max-width: 780px) {
  .filters, .summary { grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 8px; }
  .filters > :first-child { grid-column: 1 / -1; }
  .metric { padding: 10px; }
  .metric:nth-child(3) { grid-column: 1 / -1; display: flex; align-items: center; }
  .metric:nth-child(3) strong { margin: 0 0 0 auto; }
  .headings { display: none; }
  .entry { grid-template-columns: 1fr auto 36px; gap: 6px; padding: 12px; }
  .bank { grid-column: 1 / -1; display: flex; align-items: center; gap: 8px; }
  .when { grid-row: 2; font-size: 12px; }
  .amount { grid-row: 2; grid-column: 2 / -1; }
  .memo { grid-column: 1 / -2; }
  .remove { grid-column: -2 / -1; }
}
@container (max-width: 392px) {
  .filters > .v-text-field:has(input[type="date"]) { grid-column: 1 / -1; }
}
@container (max-width: 320px) {
  .filters, .summary { grid-template-columns: minmax(0, 1fr); }
  .metric { display: flex; align-items: center; }
  .metric strong { margin: 0 0 0 auto; }
  .provider { width: 56px; }
}
</style>
