<template>
  <v-dialog :model-value="modelValue" max-width="1120" scrollable :persistent="linking" @update:model-value="emit('update:modelValue', $event)">
    <v-card data-testid="crm-bulk-link">
      <v-card-title class="px-6 pt-6 pb-1 font-weight-bold">Gắn mã KH hàng loạt cho nhóm Zalo cá nhân</v-card-title>
      <v-card-subtitle class="px-6 text-wrap">
        Các nhóm Zalo cá nhân chưa gắn mã KH. Nhóm Zalo giữ nguyên, không tạo nhóm mới. Xem lại mã đề xuất, sửa nếu cần, rồi bấm Gắn mã.
      </v-card-subtitle>

      <v-card-text class="px-6 pt-4">
        <div class="d-flex flex-wrap align-center ga-3 mb-3">
          <v-text-field
            v-model="search"
            label="Tìm theo tên nhóm hoặc mã KH"
            density="compact"
            hide-details
            clearable
            prepend-inner-icon="mdi-magnify"
            style="max-width: 320px; min-width: 220px;"
          />
          <v-btn-toggle v-model="filter" density="compact" variant="outlined" divided mandatory data-testid="crm-bulk-filter">
            <v-btn value="all" size="small">Tất cả ({{ pending.length }})</v-btn>
            <v-btn value="suggested" size="small">Có mã ({{ withCodes.length }})</v-btn>
            <v-btn value="empty" size="small">Chưa có mã ({{ withoutCodes.length }})</v-btn>
          </v-btn-toggle>
          <v-spacer />
          <v-btn
            color="primary"
            variant="tonal"
            prepend-icon="mdi-creation"
            :loading="aiBusy"
            :disabled="!aiAvailable || !aiTargets.length || linking"
            data-testid="crm-bulk-ai"
            @click="askAI"
          >
            {{ aiTargets.length ? `Nhờ AI gợi ý ${aiTargets.length} nhóm chưa có mã` : 'AI đã xem hết các nhóm chưa có mã' }}
          </v-btn>
        </div>
        <div class="text-caption text-medium-emphasis mb-3">
          <template v-if="aiAvailable">
            AI chỉ gợi ý, không tự gắn. Model chọn ở Agents AI › Model tác vụ (nhóm CRM), cách gợi ý sửa ở AI Engine.
          </template>
          <template v-else>
            Chưa dùng được AI gợi ý: hãy cấu hình model ở Agents AI › Model tác vụ hoặc khoá API ở Cài đặt.
          </template>
          <span v-if="aiProgress"> {{ aiProgress }}</span>
        </div>

        <v-alert v-if="loadError" type="error" variant="tonal" density="compact" class="mb-3">{{ loadError }}</v-alert>
        <v-alert v-if="aiError" type="warning" variant="tonal" density="compact" class="mb-3">{{ aiError }}</v-alert>
        <v-alert v-if="customerCount === 0 && !loading" type="warning" variant="tonal" density="compact" class="mb-3">
          Chưa có danh sách khách hàng ERP nên chưa gợi ý được mã. Hãy chạy đồng bộ khách hàng trước.
        </v-alert>

        <div v-if="loading" class="text-center py-8 text-medium-emphasis" role="status">Đang tải danh sách nhóm…</div>
        <div v-else-if="!visible.length" class="text-center py-8 text-medium-emphasis">
          {{ pending.length ? 'Không có nhóm phù hợp.' : 'Không còn nhóm Zalo cá nhân nào cần gắn mã KH.' }}
        </div>
        <v-table v-else density="comfortable" class="crm-bulk-table">
          <thead>
            <tr>
              <th style="width: 44px;">
                <v-checkbox-btn
                  :model-value="allVisibleChecked"
                  :indeterminate="someVisibleChecked && !allVisibleChecked"
                  aria-label="Chọn tất cả nhóm đang hiện"
                  @update:model-value="checkVisible(!!$event)"
                />
              </th>
              <th>Nhóm Zalo</th>
              <th style="width: 300px;">Mã KH</th>
              <th style="width: 300px;">Gợi ý</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="row in visible" :key="row.key" :data-testid="`crm-bulk-row-${row.key}`">
              <td>
                <v-checkbox-btn
                  v-model="row.checked"
                  :disabled="!row.codes.length || row.status === 'linked'"
                  :aria-label="`Chọn ${row.name}`"
                />
              </td>
              <td>
                <div class="font-weight-medium">{{ row.name }}</div>
                <div class="text-caption text-medium-emphasis">{{ row.channel_name }}</div>
                <div v-if="row.status === 'failed'" class="text-caption text-error" role="alert">{{ row.error }}</div>
              </td>
              <td>
                <v-autocomplete
                  v-model="row.codes"
                  :items="customerCodes"
                  :disabled="row.status === 'linked' || linking"
                  placeholder="Chọn mã KH"
                  density="compact"
                  variant="outlined"
                  multiple
                  chips
                  closable-chips
                  hide-details
                  no-data-text="Không tìm thấy mã KH"
                  :data-testid="`crm-bulk-codes-${row.key}`"
                  @update:model-value="row.checked = row.codes.length > 0"
                />
              </td>
              <td>
                <template v-if="row.suggestion">
                  <v-chip size="x-small" :color="sourceColor(row.suggestion)" variant="tonal" class="mb-1" :data-testid="`crm-bulk-source-${row.key}`">
                    {{ sourceLabel(row.suggestion) }}
                  </v-chip>
                  <div v-for="c in row.suggestion.customers" :key="c.code" class="text-caption">
                    <b>{{ c.code }}</b><span v-if="c.name"> · {{ c.name }}</span>
                  </div>
                  <div v-if="row.suggestion.reason" class="text-caption text-medium-emphasis">{{ row.suggestion.reason }}</div>
                </template>
                <span v-else class="text-caption text-medium-emphasis">Chưa có gợi ý</span>
              </td>
            </tr>
          </tbody>
        </v-table>
        <p v-if="limited" class="text-caption text-medium-emphasis mt-2">
          Hiển thị tối đa 300 nhóm mỗi loại. Gắn xong đợt này rồi mở lại để xem các nhóm còn lại.
        </p>
      </v-card-text>

      <v-divider />
      <v-card-actions class="px-6 py-4">
        <span class="text-body-2" data-testid="crm-bulk-summary">{{ summary }}</span>
        <v-spacer />
        <v-btn variant="text" :disabled="linking" @click="emit('update:modelValue', false)">Đóng</v-btn>
        <v-btn
          color="primary"
          variant="flat"
          :loading="linking"
          :disabled="!checked.length || aiBusy || linking"
          data-testid="crm-bulk-submit"
          @click="link"
        >
          Gắn mã cho {{ checked.length }} nhóm
        </v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import api from '../../api'

// PersonalZaloBulkLinkDialog links many existing personal Zalo groups to
// their mã KH at once. The backend suggests codes written in the group name
// (free); the AI task suggests the rest when staff ask. Nothing is linked
// until staff approve.

interface SuggestedCustomer { code: string; name: string }
interface Suggestion {
  customers: SuggestedCustomer[]
  source: 'rule_code' | 'rule_name' | 'ai'
  confidence: 'high' | 'medium' | 'low'
  reason?: string
}
interface Candidate {
  key: string
  name: string
  channel_id: string
  channel_name: string
  zalo_group_id: string
  suggestion?: Suggestion
}
interface Row extends Candidate {
  codes: string[]
  checked: boolean
  status: '' | 'linked' | 'failed'
  error: string
}

const props = defineProps<{ modelValue: boolean; tenantId: string; customerCodes: string[] }>()
const emit = defineEmits<{ 'update:modelValue': [boolean]; linked: [number] }>()

const AI_CHUNK = 40
const LINK_CHUNK = 100

const rows = ref<Row[]>([])
const loading = ref(false)
const loadError = ref('')
const aiAvailable = ref(false)
const customerCount = ref<number | null>(null)
const limited = ref(false)
const search = ref<string | null>('')
const filter = ref<'all' | 'suggested' | 'empty'>('all')
const aiBusy = ref(false)
const aiProgress = ref('')
const aiError = ref('')
const linking = ref(false)
const linkedCount = ref(0)

const pending = computed(() => rows.value.filter(r => r.status !== 'linked'))
const withCodes = computed(() => pending.value.filter(r => r.codes.length))
const withoutCodes = computed(() => pending.value.filter(r => !r.codes.length))
const aiTargets = computed(() => withoutCodes.value.filter(r => r.suggestion?.source !== 'ai'))
const visible = computed(() => {
  const q = (search.value || '').trim().toLowerCase()
  const base = filter.value === 'suggested' ? withCodes.value : filter.value === 'empty' ? withoutCodes.value : pending.value
  if (!q) return base
  return base.filter(r => r.name.toLowerCase().includes(q) || r.codes.some(c => c.toLowerCase().includes(q)) ||
    r.suggestion?.customers.some(c => c.name.toLowerCase().includes(q)))
})
const checked = computed(() => pending.value.filter(r => r.checked && r.codes.length))
const allVisibleChecked = computed(() => {
  const selectable = visible.value.filter(r => r.codes.length)
  return selectable.length > 0 && selectable.every(r => r.checked)
})
const someVisibleChecked = computed(() => visible.value.some(r => r.checked))
const summary = computed(() => {
  const parts = [`${pending.value.length} nhóm chưa gắn`, `${withCodes.value.length} nhóm đã có mã`]
  if (linkedCount.value) parts.push(`đã gắn ${linkedCount.value} nhóm`)
  return parts.join(' · ')
})

// Rows whose suggestion is sure enough start checked; staff still review.
function preChecked(s?: Suggestion) {
  return !!s?.customers.length && (s.source !== 'ai' || s.confidence === 'high')
}

function applySuggestion(row: Row, s: Suggestion) {
  row.suggestion = s
  if (!row.codes.length && s.customers.length) {
    row.codes = s.customers.map(c => c.code)
    row.checked = preChecked(s)
  }
}

function sourceLabel(s: Suggestion) {
  if (s.source === 'rule_code') return 'Mã có trong tên nhóm'
  if (s.source === 'rule_name') return 'Trùng tên khách'
  if (!s.customers.length) return 'AI: không tìm được'
  return { high: 'AI: khá chắc', medium: 'AI: cần xem lại', low: 'AI: chỉ là đoán' }[s.confidence]
}

function sourceColor(s: Suggestion) {
  if (s.source === 'rule_code') return 'success'
  if (s.source === 'rule_name') return 'teal'
  if (!s.customers.length) return 'grey'
  return { high: 'info', medium: 'warning', low: 'grey' }[s.confidence]
}

function checkVisible(on: boolean) {
  for (const r of visible.value) if (r.codes.length) r.checked = on
}

async function load() {
  loading.value = true
  loadError.value = ''
  aiError.value = ''
  aiProgress.value = ''
  linkedCount.value = 0
  try {
    const { data } = await api.get<{ items: Candidate[]; customer_count: number; ai_available: boolean; limited: boolean }>(
      `/tenants/${props.tenantId}/crm/groups/personal-zalo-link-suggestions`)
    aiAvailable.value = data.ai_available
    customerCount.value = data.customer_count
    limited.value = data.limited
    rows.value = (data.items || []).map(item => {
      const row: Row = { ...item, codes: [], checked: false, status: '', error: '' }
      if (item.suggestion) applySuggestion(row, item.suggestion)
      return row
    })
  } catch {
    rows.value = []
    loadError.value = 'Không tải được danh sách nhóm Zalo cá nhân.'
  } finally {
    loading.value = false
  }
}

async function askAI() {
  const targets = [...aiTargets.value]
  aiBusy.value = true
  aiError.value = ''
  let done = 0
  try {
    for (let i = 0; i < targets.length; i += AI_CHUNK) {
      const chunk = targets.slice(i, i + AI_CHUNK)
      aiProgress.value = `Đang gợi ý ${Math.min(i + chunk.length, targets.length)}/${targets.length} nhóm…`
      const { data } = await api.post<{ suggestions: Record<string, Suggestion>; failed_calls: number; details?: string }>(
        `/tenants/${props.tenantId}/crm/groups/personal-zalo-link-suggestions/ai`,
        { groups: chunk.map(r => ({ key: r.key, name: r.name })) })
      for (const row of chunk) {
        const s = data.suggestions?.[row.key]
        if (s) {
          applySuggestion(row, s)
          if (s.customers.length) done++
        }
      }
      if (data.details) aiError.value = data.details
    }
    aiProgress.value = `AI gợi ý được mã cho ${done}/${targets.length} nhóm.`
  } catch (err: any) {
    aiProgress.value = ''
    aiError.value = err?.response?.data?.details || 'AI chưa gợi ý được lúc này. Thử lại sau.'
  } finally {
    aiBusy.value = false
  }
}

async function link() {
  if (linking.value) return
  const items = checked.value.map(row => ({
    row, input: { key: row.key, name: row.name, codes: [...row.codes] },
  }))
  const endpoint = `/tenants/${props.tenantId}/crm/groups/personal-zalo-bulk-link`
  linking.value = true
  let totalLinked = 0
  try {
    for (let offset = 0; offset < items.length; offset += LINK_CHUNK) {
      const chunk = items.slice(offset, offset + LINK_CHUNK)
      try {
        const { data } = await api.post<{ results: { key: string; ok: boolean; details?: string }[]; linked: number }>(
          endpoint, { items: chunk.map(item => item.input) })
        const byKey = new Map(data.results.map(result => [result.key, result]))
        for (const { row } of chunk) {
          const result = byKey.get(row.key)
          if (result?.ok) {
            row.status = 'linked'
            row.checked = false
          } else {
            row.status = 'failed'
            row.error = result?.details || 'Chưa gắn được nhóm này.'
          }
        }
        totalLinked += data.linked
        linkedCount.value += data.linked
      } catch {
        for (const { row } of chunk) {
          row.status = 'failed'
          row.error = 'Chưa gắn được, thử lại sau.'
        }
        break
      }
    }
  } finally {
    linking.value = false
    if (totalLinked) emit('linked', totalLinked)
  }
}

watch(() => props.modelValue, open => { if (open) void load() }, { immediate: true })
</script>

<style scoped>
.crm-bulk-table td {
  vertical-align: top;
  padding-top: 10px !important;
  padding-bottom: 10px !important;
}
</style>
