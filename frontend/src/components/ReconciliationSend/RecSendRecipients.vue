<template>
  <div class="rec-recipients">
    <v-alert v-if="setupError" type="error" variant="tonal" density="compact" class="mb-4">{{ setupError }}</v-alert>
    <v-alert v-if="setup && !setup.source_ready" type="warning" variant="tonal" density="compact" class="mb-4">
      Máy chủ chưa bật nguồn file đối soát trên Google Drive, nên tác vụ chưa gửi được. Nhờ quản trị kỹ thuật bật (giống tool gửi đối soát của chatbot).
    </v-alert>

    <h3 class="text-subtitle-1 font-weight-bold mb-1">1. Gửi từ đâu</h3>
    <p class="text-body-2 text-medium-emphasis mb-3">
      Chọn kênh sẽ gửi file. Zalo cá nhân chỉ dùng được khi kênh chạy <b>Chatbot</b> (kênh chạy Internbot không gửi được).
      Zalo OA cần đang bật chatbot. Email lấy từ <b>Cài đặt › Thông báo</b>.
    </p>
    <v-select
      :model-value="senderValue"
      :items="senderItems"
      item-title="title"
      item-value="value"
      label="Kênh gửi đi"
      placeholder="Chọn kênh Zalo hoặc email"
      persistent-placeholder
      :loading="loadingSetup"
      variant="outlined"
      density="comfortable"
      style="max-width: 560px"
      data-testid="rec-sender"
      @update:model-value="pickSender"
    >
      <template #item="{ props: itemProps, item }">
        <v-list-item v-bind="itemProps" :disabled="!item.ok" :subtitle="item.ok ? item.detail : item.reason">
          <template #prepend><v-icon :color="item.ok ? 'primary' : 'grey'">{{ item.icon }}</v-icon></template>
        </v-list-item>
      </template>
    </v-select>
    <v-alert v-if="senderProblem" type="warning" variant="tonal" density="compact" class="mt-2" style="max-width: 560px">
      {{ senderProblem }}
    </v-alert>

    <template v-if="config.sender.kind">
      <h3 class="text-subtitle-1 font-weight-bold mt-6 mb-1">2. Gửi cho khách nào</h3>
      <p class="text-body-2 text-medium-emphasis mb-3">
        Tìm theo mã KH hoặc tên. Mỗi khách chọn một nơi nhận:
        <template v-if="isEmail">địa chỉ email của khách (lấy sẵn từ ERP nếu có, sửa được).</template>
        <template v-else><b>nhắn riêng</b> cho khách đã liên kết Zalo, hoặc gửi vào <b>nhóm CRM</b> quản lý khách.</template>
        Chỉ khách (hoặc nhóm) có nhãn <b>Cần quản lý</b> và đúng mã KH mới nhận được, giống chatbot.
      </p>

      <v-text-field
        v-model="query"
        prepend-inner-icon="mdi-magnify"
        label="Tìm mã KH hoặc tên khách"
        placeholder="Ví dụ: KH0012 hoặc Hùng"
        persistent-placeholder
        clearable
        variant="outlined"
        density="comfortable"
        hide-details
        style="max-width: 560px"
        data-testid="rec-search"
      />
      <div class="text-caption text-medium-emphasis mt-1 mb-2">
        {{ query ? 'Kết quả tìm kiếm' : 'Gợi ý: khách và nhóm đang có nhãn Cần quản lý' }}
      </div>

      <div class="search-results mb-4">
        <div v-if="searching" class="pa-3 text-medium-emphasis">Đang tìm…</div>
        <div v-else-if="searchError" class="pa-3 text-error">{{ searchError }}</div>
        <div v-else-if="!results.length" class="pa-3 text-medium-emphasis">Không thấy khách nào.</div>
        <div v-for="c in results" v-else :key="c.code" class="result-row">
          <div class="result-customer">
            <span class="font-weight-medium">{{ c.code }}</span>
            <span v-if="c.name" class="text-medium-emphasis"> · {{ c.name }}</span>
          </div>
          <div class="result-options">
            <div v-if="!c.options.length" class="text-caption text-medium-emphasis">
              Chưa có nơi nhận trên kênh này (chưa liên kết khách Zalo hay nhóm CRM nào với mã này).
            </div>
            <div v-for="opt in c.options" :key="optionKey(c.code, opt)" class="option-row">
              <v-icon size="small" :color="opt.ok ? 'success' : 'warning'" class="mr-1">{{ opt.ok ? 'mdi-check-circle' : 'mdi-alert-circle-outline' }}</v-icon>
              <div class="option-text">
                <div class="text-body-2">{{ opt.label }}<span v-if="opt.email"> ({{ opt.email }})</span></div>
                <div v-if="!opt.ok" class="text-caption text-warning">{{ opt.reason }}</div>
              </div>
              <v-btn
                size="small"
                :variant="isAdded(c, opt) ? 'text' : 'tonal'"
                :color="isAdded(c, opt) ? 'success' : 'primary'"
                :disabled="isAdded(c, opt) || atLimit"
                :prepend-icon="isAdded(c, opt) ? 'mdi-check' : 'mdi-plus'"
                @click="addRecipient(c, opt)"
              >
                {{ isAdded(c, opt) ? 'Đã thêm' : 'Thêm' }}
              </v-btn>
            </div>
          </div>
        </div>
      </div>

      <div class="d-flex align-center flex-wrap ga-2 mb-2">
        <div class="text-subtitle-2">Khách sẽ nhận ({{ config.recipients.length }}<span v-if="setup">/{{ setup.max_recipients }}</span>)</div>
        <v-spacer />
        <v-btn v-if="config.recipients.length" size="small" variant="text" prepend-icon="mdi-shield-check" :loading="checking" @click="checkAll">
          Kiểm tra lại quyền gửi
        </v-btn>
      </div>
      <div v-if="!config.recipients.length" class="empty-recipients text-medium-emphasis">
        Chưa chọn khách nào. Tìm ở trên rồi bấm <b>Thêm</b>.
      </div>
      <div v-else class="recipient-table">
        <div v-for="(r, i) in config.recipients" :key="i" class="recipient-row" data-testid="rec-recipient">
          <div class="recipient-customer">
            <div class="font-weight-medium">{{ r.code }}</div>
            <div class="text-caption text-medium-emphasis text-truncate">{{ r.name || '—' }}</div>
          </div>
          <div class="recipient-route">
            <v-text-field
              v-if="isEmail"
              :model-value="r.email"
              label="Email nhận"
              placeholder="ketoan@cuahang.vn"
              persistent-placeholder
              density="compact"
              variant="outlined"
              hide-details="auto"
              :rules="[emailRule]"
              @update:model-value="setEmail(i, $event)"
            />
            <v-select
              v-else
              :model-value="routeValue(r)"
              :items="routeItems(r)"
              item-title="title"
              item-value="value"
              label="Nhận qua"
              density="compact"
              variant="outlined"
              hide-details
              :loading="loadingCodes[r.code]"
              :placeholder="r.via ? undefined : 'Chọn nơi nhận'"
              persistent-placeholder
              @update:menu="$event && ensureOptions(r.code)"
              @update:model-value="setRoute(i, $event)"
            />
          </div>
          <div class="recipient-status">
            <v-chip v-if="statusOf(r)?.ok" size="small" color="success" variant="tonal" prepend-icon="mdi-check">Gửi được</v-chip>
            <v-tooltip v-else-if="statusOf(r)" :text="statusOf(r)?.reason" location="top">
              <template #activator="{ props: tip }">
                <v-chip v-bind="tip" size="small" color="warning" variant="tonal" prepend-icon="mdi-alert">Chưa gửi được</v-chip>
              </template>
            </v-tooltip>
            <div v-if="statusOf(r) && !statusOf(r)?.ok" class="text-caption text-warning mt-1">{{ statusOf(r)?.reason }}</div>
          </div>
          <v-btn icon="mdi-close" size="small" variant="text" aria-label="Bỏ khách này" @click="removeRecipient(i)" />
        </div>
      </div>
      <div class="text-caption text-medium-emphasis mt-2">
        Khách "chưa gửi được" vẫn được lưu; tới lượt gửi hệ thống kiểm tra lại và bỏ qua nếu vẫn chưa đủ điều kiện (ghi lý do trong lịch sử).
      </div>
    </template>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from 'vue'
import api from '../../api'
import {
  recipientKey,
  type CustomerResult, type RecConfig, type RecipientCheck, type RecRecipient, type RouteOption, type SenderOption,
} from '../../utils/reconciliation-send'

const props = defineProps<{ tenantId: string }>()
const config = defineModel<RecConfig>('config', { required: true })

interface Setup { senders: SenderOption[]; source_ready: boolean; max_recipients: number; max_months: number; timezone: string }

const setup = ref<Setup | null>(null)
const setupError = ref('')
const loadingSetup = ref(false)
const query = ref('')
const results = ref<CustomerResult[]>([])
const searching = ref(false)
const searchError = ref('')
const optionsByCode = reactive<Record<string, RouteOption[]>>({})
const loadingCodes = reactive<Record<string, boolean>>({})
const checks = ref<Record<string, RecipientCheck>>({})
const checking = ref(false)

const isEmail = computed(() => config.value.sender.kind === 'email')
const atLimit = computed(() => !!setup.value && config.value.recipients.length >= setup.value.max_recipients)

const base = computed(() => `/tenants/${props.tenantId}/jobs/reconciliation-send`)

function senderId(s: { kind: string; channel_id?: string; route_id?: string }) {
  return `${s.kind}:${s.channel_id || s.route_id || ''}`
}

const senderValue = computed(() => (config.value.sender.kind ? senderId(config.value.sender) : null))

const senderItems = computed(() => (setup.value?.senders || []).map(s => ({
  ...s,
  value: senderId(s),
  title: s.name,
  icon: s.kind === 'email' ? 'mdi-email-outline' : s.kind === 'zalo_oa' ? 'mdi-domain' : 'mdi-account-circle-outline',
})))

const senderProblem = computed(() => {
  if (!config.value.sender.kind || !setup.value) return ''
  const current = setup.value.senders.find(s => senderId(s) === senderValue.value)
  if (!current) return 'Kênh đã chọn không còn. Hãy chọn kênh khác.'
  return current.ok ? '' : current.reason || ''
})

async function loadSetup() {
  loadingSetup.value = true
  setupError.value = ''
  try {
    const { data } = await api.get(`${base.value}/setup`)
    setup.value = data
  } catch (err: any) {
    setupError.value = err?.response?.data?.error || 'Không tải được danh sách kênh gửi.'
  } finally {
    loadingSetup.value = false
  }
}

function pickSender(value: string | null) {
  const s = setup.value?.senders.find(x => senderId(x) === value)
  if (!s) return
  const kindChanged = (s.kind === 'email') !== isEmail.value || config.value.sender.channel_id !== s.channel_id
  config.value.sender = s.kind === 'email' ? { kind: 'email', route_id: s.route_id } : { kind: s.kind, channel_id: s.channel_id }
  if (kindChanged) {
    // Routes belong to a channel: keep the customers, pick their route again.
    config.value.recipients = config.value.recipients.map(r => ({
      code: r.code, name: r.name, via: s.kind === 'email' ? 'email' : '', email: s.kind === 'email' ? r.email : undefined,
    }))
    for (const k of Object.keys(optionsByCode)) delete optionsByCode[k]
    checks.value = {}
  }
  search()
  if (config.value.recipients.length) checkAll()
}

function senderParams() {
  const s = config.value.sender
  return { kind: s.kind, channel_id: s.channel_id || '', route_id: s.route_id || '' }
}

let searchSeq = 0
async function search() {
  if (!config.value.sender.kind) return
  const seq = ++searchSeq
  searching.value = true
  searchError.value = ''
  try {
    const { data } = await api.get(`${base.value}/customers`, { params: { ...senderParams(), q: query.value || '' } })
    if (seq !== searchSeq) return
    results.value = data.customers || []
    for (const c of results.value) optionsByCode[c.code] = c.options
  } catch (err: any) {
    if (seq === searchSeq) searchError.value = err?.response?.data?.error || 'Không tìm được khách.'
  } finally {
    if (seq === searchSeq) searching.value = false
  }
}

let searchTimer: ReturnType<typeof setTimeout> | undefined
watch(query, () => {
  clearTimeout(searchTimer)
  searchTimer = setTimeout(search, 350)
})

async function ensureOptions(code: string) {
  if (optionsByCode[code] || loadingCodes[code]) return
  loadingCodes[code] = true
  try {
    const { data } = await api.get(`${base.value}/customers`, { params: { ...senderParams(), q: code } })
    const exact = (data.customers || []).find((c: CustomerResult) => c.code === code)
    optionsByCode[code] = exact?.options || []
  } catch {
    optionsByCode[code] = []
  } finally {
    loadingCodes[code] = false
  }
}

function optionKey(code: string, opt: RouteOption) {
  return recipientKey({ code, via: opt.via, customer_id: opt.customer_id, group_id: opt.group_id, email: opt.email })
}

function isAdded(c: CustomerResult, opt: RouteOption) {
  if (opt.via === 'email') return config.value.recipients.some(r => r.code === c.code)
  const key = optionKey(c.code, opt)
  return config.value.recipients.some(r => recipientKey(r) === key)
}

function addRecipient(c: CustomerResult, opt: RouteOption) {
  const r: RecRecipient = {
    code: c.code, name: c.name, via: opt.via,
    customer_id: opt.customer_id, group_id: opt.group_id, email: opt.email, label: opt.label,
  }
  config.value.recipients = [...config.value.recipients, r]
  checks.value = { ...checks.value, [recipientKey(r)]: { key: recipientKey(r), code: c.code, ok: opt.ok, reason: opt.reason, reason_code: opt.reason_code } }
}

function removeRecipient(i: number) {
  const next = config.value.recipients.slice()
  next.splice(i, 1)
  config.value.recipients = next
}

function routeValue(r: RecRecipient) {
  if (!r.via) return null
  return `${r.via}:${r.customer_id || r.group_id || ''}`
}

function routeItems(r: RecRecipient) {
  const opts = optionsByCode[r.code]
  const items = (opts || []).map(o => ({
    value: `${o.via}:${o.customer_id || o.group_id || ''}`,
    title: o.ok ? o.label : `${o.label} (chưa gửi được)`,
    raw: o,
  }))
  const current = routeValue(r)
  if (current && !items.some(i => i.value === current)) items.unshift({ value: current, title: r.label || current, raw: null as any })
  return items
}

function setRoute(i: number, value: string | null) {
  const r = config.value.recipients[i]
  const opt = (optionsByCode[r.code] || []).find(o => `${o.via}:${o.customer_id || o.group_id || ''}` === value)
  if (!opt) return
  const next = config.value.recipients.slice()
  next[i] = { code: r.code, name: r.name, via: opt.via, customer_id: opt.customer_id, group_id: opt.group_id, label: opt.label }
  if (next.some((x, j) => j !== i && recipientKey(x) === recipientKey(next[i]))) return
  config.value.recipients = next
  checks.value = { ...checks.value, [recipientKey(next[i])]: { key: recipientKey(next[i]), code: r.code, ok: opt.ok, reason: opt.reason } }
}

function setEmail(i: number, value: string) {
  const next = config.value.recipients.slice()
  next[i] = { ...next[i], via: 'email', email: (value || '').trim(), label: value ? `Email: ${value.trim()}` : '' }
  config.value.recipients = next
}

const emailRule = (v: string) => !v ? 'Nhập email nhận' : (/^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(v) || 'Email không hợp lệ')

function statusOf(r: RecRecipient): RecipientCheck | undefined {
  if (!r.via) return { key: '', code: r.code, ok: false, reason: 'Chưa chọn nơi nhận.' }
  return checks.value[recipientKey(r)]
}

async function checkAll() {
  if (!config.value.recipients.length) return
  checking.value = true
  try {
    const { data } = await api.post(`${base.value}/check`, { config: config.value })
    const next: Record<string, RecipientCheck> = {}
    for (const c of (data.recipients || []) as RecipientCheck[]) next[c.key] = c
    checks.value = next
  } catch {
    // Leave the previous statuses.
  } finally {
    checking.value = false
  }
}

onMounted(async () => {
  await loadSetup()
  if (config.value.sender.kind) {
    search()
    checkAll()
  }
})

defineExpose({ checkAll })
</script>

<style scoped>
.search-results {
  border: 1px solid rgba(var(--v-border-color), var(--v-border-opacity));
  border-radius: 8px;
  max-height: 340px;
  overflow-y: auto;
  max-width: 900px;
}
.result-row {
  display: grid;
  grid-template-columns: minmax(160px, 240px) 1fr;
  gap: 12px;
  padding: 10px 12px;
  border-bottom: 1px solid rgba(var(--v-border-color), var(--v-border-opacity));
}
.result-row:last-child { border-bottom: none; }
.option-row { display: flex; align-items: center; gap: 8px; padding: 2px 0; }
.option-text { flex: 1; min-width: 0; }
.recipient-table { max-width: 900px; }
.recipient-row {
  display: grid;
  grid-template-columns: minmax(120px, 200px) minmax(200px, 1fr) minmax(140px, 240px) 40px;
  gap: 12px;
  align-items: center;
  padding: 8px 0;
  border-bottom: 1px solid rgba(var(--v-border-color), var(--v-border-opacity));
}
.recipient-customer { min-width: 0; }
.empty-recipients {
  border: 1px dashed rgba(var(--v-border-color), var(--v-border-opacity));
  border-radius: 8px;
  padding: 16px;
  max-width: 900px;
}
@media (max-width: 700px) {
  .result-row, .recipient-row { grid-template-columns: 1fr; }
}
</style>
