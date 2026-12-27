<template>
  <v-dialog :model-value="modelValue" max-width="1120" scrollable :persistent="linking" @update:model-value="emit('update:modelValue', $event)">
    <v-card data-testid="crm-bulk-link" class="cqa-dialog">
      <v-card-title>
        <v-icon>mdi-playlist-check</v-icon>
        Gắn mã KH hàng loạt cho nhóm Zalo cá nhân
      </v-card-title>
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
          <BotWaiting v-if="aiBusy" />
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

        <div v-if="shared.length" class="shared-bots cqa-panel mb-3" data-testid="crm-bulk-shared">
          <span><b>{{ shared.length }} nhóm có nhiều bot.</b> Mỗi nhóm chỉ một bot được trả lời, nên hãy chọn bot phụ trách trước khi gắn.</span>
          <v-select
            :model-value="null"
            :items="sharedBots"
            :disabled="linking"
            label="Giao tất cả cho"
            density="compact"
            hide-details
            class="shared-bots__all"
            data-testid="crm-bulk-assign-all"
            @update:model-value="assignAll"
          />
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
                  :model-value="row.checked && ready(row)"
                  :disabled="!ready(row) || row.status === 'linked'"
                  :aria-label="`Chọn ${row.name}`"
                  @update:model-value="row.checked = !!$event"
                />
              </td>
              <td>
                <div class="crm-bulk-group">
                  <div class="font-weight-medium">{{ row.name }}</div>
                  <v-select
                    v-if="servable(row).length > 1"
                    :model-value="row.bot || null"
                    :items="servable(row)"
                    item-title="channel_name"
                    item-value="channel_id"
                    :item-props="botItem"
                    :disabled="row.status === 'linked' || linking"
                    :color="row.bot ? undefined : 'warning'"
                    :base-color="row.bot ? undefined : 'warning'"
                    :label="row.bot ? 'Bot phụ trách' : 'Chọn bot phụ trách'"
                    density="compact"
                    variant="outlined"
                    hide-details
                    class="mt-2"
                    :aria-label="`Bot phụ trách ${row.name}`"
                    :data-testid="`crm-bulk-bot-${row.key}`"
                    @update:model-value="row.bot = $event || ''"
                  />
                  <div v-else-if="servable(row)[0]" class="text-caption text-medium-emphasis">
                    <ChannelLabel :channel-id="servable(row)[0]!.channel_id" channel-type="personal_zalo_import" :name="servable(row)[0]!.channel_name" size="16" />
                  </div>
                  <div v-if="row.status === 'failed'" class="text-caption text-error" role="alert">{{ row.error }}</div>
                </div>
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
                  :aria-label="`Mã khách hàng cho ${row.name}`"
                  :data-testid="`crm-bulk-codes-${row.key}`"
                  @keydown.capture="guardHiddenCodeKeyboard"
                  @update:model-value="updateCodeApproval(row)"
                >
                  <template #chip="{ index }">
                    <CodeSelection
                      v-if="index === 0"
                      :codes="row.codes"
                      :disabled="row.status === 'linked' || linking"
                      :test-id="`crm-bulk-code-selection-${row.key}`"
                      @remove="removeCode(row, $event)"
                    />
                  </template>
                </v-autocomplete>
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
          Hiển thị tối đa 300 nhóm. Gắn xong đợt này rồi mở lại để xem các nhóm còn lại.
        </p>
      </v-card-text>

      <v-card-actions>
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
import BotWaiting from '../BotWaiting.vue'
import { computed, defineComponent, h, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import ChannelLabel from '../channels/ChannelLabel.vue'
import api from '../../api'
import { onlyBot, type GroupBot, type UnlinkedGroup } from './groupBots'

// PersonalZaloBulkLinkDialog links many existing personal Zalo groups to
// their mã KH at once. The backend suggests codes written in the group name
// (free); the AI task suggests the rest when staff ask. Nothing is linked
// until staff approve. A group with several bots waits for staff to say which
// one is in charge.

interface SuggestedCustomer { code: string; name: string }
interface Suggestion {
  customers: SuggestedCustomer[]
  source: 'rule_code' | 'rule_name' | 'ai'
  confidence: 'high' | 'medium' | 'low'
  reason?: string
}
interface Candidate extends UnlinkedGroup {
  suggestion?: Suggestion
}
interface Row extends Candidate {
  bot: string // the account in charge, '' until chosen
  codes: string[]
  checked: boolean
  status: '' | 'linked' | 'failed'
  error: string
}

const props = defineProps<{ modelValue: boolean; tenantId: string; customerCodes: string[] }>()
const emit = defineEmits<{ 'update:modelValue': [boolean]; linked: [number] }>()

const AI_CHUNK = 40
const LINK_CHUNK = 100
const CHIP_GAP = 4

function fittedCodeCount(availableWidth: number, chipWidths: number[], overflowWidth: number) {
  if (!chipWidths.length || availableWidth <= 0) return chipWidths.length

  let used = 0
  let fitted = 0
  for (let count = 0; count <= chipWidths.length; count++) {
    const needsOverflow = count < chipWidths.length
    const required = used + (needsOverflow && count ? CHIP_GAP : 0) + (needsOverflow ? overflowWidth : 0)
    if (required <= availableWidth) fitted = count
    if (!needsOverflow) break
    used += (count ? CHIP_GAP : 0) + chipWidths[count]!
  }
  return fitted
}

const CodeSelection = defineComponent({
  name: 'CodeSelection',
  props: {
    codes: { type: Array as () => string[], required: true },
    disabled: { type: Boolean, default: false },
    testId: { type: String, required: true },
  },
  emits: { remove: (_code: string) => true },
  setup(props, { emit }) {
    const root = ref<HTMLElement | null>(null)
    const visibleCount = ref(props.codes.length)
    const measuring = ref(false)
    let resizeObserver: ResizeObserver | undefined
    let measureVersion = 0

    async function measure() {
      const version = ++measureVersion
      measuring.value = true
      await nextTick()
      if (version !== measureVersion || !root.value) return

      const availableWidth = root.value.getBoundingClientRect().width
      const chipWidths = [...root.value.querySelectorAll<HTMLElement>('[data-measure-code]')]
        .map(element => element.getBoundingClientRect().width)
      const overflowWidth = root.value.querySelector<HTMLElement>('[data-measure-overflow]')
        ?.getBoundingClientRect().width || 0
      visibleCount.value = fittedCodeCount(availableWidth, chipWidths, overflowWidth)
      measuring.value = false
    }

    watch(() => props.codes, () => void measure(), { deep: true })
    onMounted(() => {
      void measure()
      if (typeof ResizeObserver !== 'undefined' && root.value) {
        resizeObserver = new ResizeObserver(() => void measure())
        resizeObserver.observe(root.value)
      }
    })
    onBeforeUnmount(() => resizeObserver?.disconnect())

    function codeChip(code: string, measure = false) {
      const children = [h('span', { class: 'crm-code-selection__text' }, code)]
      if (!measure && !props.disabled) {
        children.push(h('button', {
          type: 'button',
          class: 'crm-code-selection__close',
          'aria-label': `Bỏ mã khách hàng ${code}`,
          onClick: (event: MouseEvent) => {
            event.preventDefault()
            event.stopPropagation()
            emit('remove', code)
          },
        }, [h('span', { 'aria-hidden': 'true' }, '×')]))
      } else if (measure) {
        children.push(h('span', { class: 'crm-code-selection__close', 'aria-hidden': 'true' }, '×'))
      }
      return h('span', {
        key: measure ? `measure-${code}` : code,
        class: 'crm-code-selection__chip',
        'aria-label': measure ? undefined : `Mã khách hàng ${code}`,
        'data-measure-code': measure ? '' : undefined,
      }, children)
    }

    return () => {
      const shown = props.codes.slice(0, visibleCount.value)
      const hidden = props.codes.slice(visibleCount.value)
      const children = shown.map(code => codeChip(code))

      if (hidden.length) {
        children.push(h('span', {
          key: 'overflow',
          class: 'crm-code-selection__overflow',
          title: hidden.join(', '),
          'aria-label': `Còn ${hidden.length} mã đã chọn: ${hidden.join(', ')}`,
        }, `+${hidden.length}`))
      }

      if (measuring.value) {
        children.push(h('div', { class: 'crm-code-selection__measure', 'aria-hidden': 'true' }, [
          ...props.codes.map(code => codeChip(code, true)),
          h('span', {
            key: 'measure-overflow',
            class: 'crm-code-selection__overflow',
            'data-measure-overflow': '',
          }, `+${props.codes.length}`),
        ]))
      }

      return h('div', {
        ref: root,
        class: 'crm-code-selection',
        'data-testid': props.testId,
      }, children)
    }
  },
})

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
const servable = (row: Row) => row.bots.filter(bot => bot.can_serve)
const ready = (row: Row) => !!row.bot && row.codes.length > 0
const checked = computed(() => pending.value.filter(r => r.checked && ready(r)))
const allVisibleChecked = computed(() => {
  const selectable = visible.value.filter(ready)
  return selectable.length > 0 && selectable.every(r => r.checked)
})
const someVisibleChecked = computed(() => visible.value.some(r => r.checked && ready(r)))
// Groups that still need a choice, and the bots that could take them.
const shared = computed(() => pending.value.filter(r => !r.bot))
const sharedBots = computed(() => {
  const groups = new Map<string, { name: string; count: number }>()
  for (const bot of shared.value.flatMap(servable)) {
    groups.set(bot.channel_id, { name: bot.channel_name, count: (groups.get(bot.channel_id)?.count || 0) + 1 })
  }
  return [...groups].map(([value, { name, count }]) => ({ value, title: `${name} (${count} nhóm)` }))
})
const summary = computed(() => {
  const parts = [`${pending.value.length} nhóm chưa gắn`, `${withCodes.value.length} nhóm đã có mã`]
  if (shared.value.length) parts.push(`${shared.value.length} nhóm chưa chọn bot`)
  if (linkedCount.value) parts.push(`đã gắn ${linkedCount.value} nhóm`)
  return parts.join(' · ')
})

// Rows whose suggestion is sure enough start checked; staff still review.
function preChecked(s?: Suggestion) {
  if (!s?.customers.length) return false
  if (s.source === 'rule_name') return true
  return s.confidence === 'high'
}

function applySuggestion(row: Row, s: Suggestion) {
  row.suggestion = s
  if (!row.codes.length && s.customers.length) {
    row.codes = s.customers.map(c => c.code)
    row.checked = preChecked(s)
  }
}

function sourceLabel(s: Suggestion) {
  if (s.source === 'rule_code') return s.confidence === 'high' ? 'Mã có trong tên nhóm' : 'Mã trong tên · cần xem lại'
  if (s.source === 'rule_name') return 'Trùng tên khách'
  if (!s.customers.length) return 'AI: không tìm được'
  return { high: 'AI: khá chắc', medium: 'AI: cần xem lại', low: 'AI: chỉ là đoán' }[s.confidence]
}

function sourceColor(s: Suggestion) {
  if (s.source === 'rule_code') return s.confidence === 'high' ? 'success' : 'warning'
  if (s.source === 'rule_name') return 'teal'
  if (!s.customers.length) return 'grey'
  return { high: 'info', medium: 'warning', low: 'grey' }[s.confidence]
}

function checkVisible(on: boolean) {
  for (const r of visible.value) if (ready(r)) r.checked = on
}

const botModes = { chatbot: 'Tự trả lời', internbot: 'Soạn nháp', off: 'Đang tắt trả lời' }
function botItem(bot: GroupBot) {
  return { subtitle: botModes[bot.mode] }
}

// Fills in only the groups that nobody chose a bot for yet.
function assignAll(channelID: string | null) {
  for (const row of shared.value) {
    if (servable(row).some(bot => bot.channel_id === channelID)) row.bot = channelID!
  }
}

function removeCode(row: Row, code: string) {
  row.codes = row.codes.filter(value => value !== code)
  updateCodeApproval(row)
}

function updateCodeApproval(row: Row) {
  const needsApproval = row.suggestion?.source === 'rule_code' && row.suggestion.confidence !== 'high'
  row.checked = row.codes.length > 0 && (!needsApproval || row.checked)
}

function guardHiddenCodeKeyboard(event: KeyboardEvent) {
  if (!['ArrowLeft', 'Backspace', 'Delete'].includes(event.key)) return
  const input = event.target
  const control = event.currentTarget as HTMLElement
  if (!(input instanceof HTMLInputElement) || input.value || !control.querySelector('.crm-code-selection__overflow')) return
  event.preventDefault()
  event.stopPropagation()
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
      const row: Row = { ...item, bot: onlyBot(item.bots), codes: [], checked: false, status: '', error: '' }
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
    row, input: {
      key: row.key, name: row.name, codes: [...row.codes], channel_id: row.bot,
      zalo_group_id: row.bots.find(bot => bot.channel_id === row.bot)!.zalo_group_id,
    },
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
.shared-bots { display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: 12px; padding: 12px 14px; }
.shared-bots > span { flex: 1 1 320px; }
.shared-bots__all { flex: 0 1 280px; min-width: 220px; }

.crm-bulk-group { min-width: 0; flex: 1 1 auto; }
.crm-bulk-table td {
  vertical-align: top;
  padding-top: 10px !important;
  padding-bottom: 10px !important;
}

:global(.crm-code-selection) {
  position: relative;
  display: flex;
  flex: 1 1 auto;
  min-width: 0;
  max-width: 100%;
  align-items: center;
  gap: 4px;
  overflow: hidden;
  white-space: nowrap;
}

:global(.crm-code-selection__chip),
:global(.crm-code-selection__overflow) {
  display: inline-flex;
  flex: 0 0 auto;
  align-items: center;
  height: 26px;
  border-radius: 999px;
  background: rgba(var(--v-theme-on-surface), 0.08);
  color: rgba(var(--v-theme-on-surface), 0.87);
  font-size: 14px;
  line-height: 1;
  padding-inline: 12px;
}

:global(.crm-code-selection__chip) {
  padding-inline-end: 6px;
}

:global(.crm-code-selection__close) {
  display: inline-grid;
  flex: 0 0 auto;
  width: 18px;
  height: 18px;
  margin-inline-start: 4px;
  place-items: center;
  border: 0;
  border-radius: 50%;
  padding: 0;
  background: rgba(var(--v-theme-on-surface), 0.62);
  color: rgb(var(--v-theme-surface));
  cursor: pointer;
  font: inherit;
}

:global(.crm-code-selection__close:focus-visible) {
  outline: 2px solid rgb(var(--v-theme-primary));
  outline-offset: 1px;
}

:global(.crm-code-selection__measure) {
  position: absolute;
  display: flex;
  gap: 4px;
  visibility: hidden;
  pointer-events: none;
  width: max-content;
}

:global(.crm-code-selection__measure > *) {
  flex: none;
}

:deep(.v-autocomplete .v-field__input) {
  flex-wrap: nowrap;
  min-width: 0;
  overflow: hidden;
}

:deep(.v-autocomplete__selection:first-child) {
  flex: 1 1 0;
  min-width: 0;
  overflow: hidden;
}

:deep(.v-autocomplete .v-field--dirty:not(.v-field--focused) .v-field__input > input) {
  flex: 0 1 0;
  width: 0;
  padding-inline: 0;
}
</style>
