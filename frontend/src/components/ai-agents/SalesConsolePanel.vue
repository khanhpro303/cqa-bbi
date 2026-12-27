<template>
  <div data-testid="panel-sales-test">
    <v-alert type="info" variant="tonal" density="compact" class="mb-4" icon="mdi-shield-check-outline">
      {{ $t('sc_intro') }}
    </v-alert>

    <!-- Setup: who the tester plays and the sandbox mission -->
    <v-card v-if="!state" class="pa-4 pa-sm-5" data-testid="sc-setup">
      <div class="text-subtitle-1 font-weight-bold mb-3">{{ $t('sc_setup_title') }}</div>
      <v-alert v-if="options && !options.agents.length" type="warning" variant="tonal" density="compact" class="mb-3" data-testid="sc-no-agent">
        {{ $t('sc_need_agent') }}
      </v-alert>
      <v-row dense>
        <v-col cols="12" md="6">
          <v-select v-model="draft.agent_key" :items="agentItems" :label="$t('sc_field_agent')" :error-messages="fieldError('agent_key')"
            variant="outlined" density="compact" data-testid="sc-field-agent" />
        </v-col>
        <v-col cols="12" md="6">
          <MissionPicker
            v-model="draft.customer_code"
            kind="customer"
            :tenant-id="tenantId"
            :label="$t('sc_field_customer')"
            :hint="$t('sc_field_customer_hint')"
            :error-messages="fieldError('customer_code')"
            icon="mdi-account-outline"
            testid="sc-field-customer"
          />
        </v-col>
        <!-- Where the tester plays the customer: whose ERP permissions the bot reads with -->
        <v-col cols="12" data-testid="sc-role">
          <v-select v-model="playGroupId" :items="roleItems" :label="$t('sc_role_label')" :loading="rolesLoading"
            :disabled="!draft.customer_code" variant="outlined" density="compact" hide-details data-testid="sc-field-role" />
          <div v-if="selectedGrant" class="d-flex align-center ga-1 mt-1 text-caption" :class="grantColor(selectedGrant)" data-testid="sc-role-grant">
            <v-icon size="small">{{ grantIcon(selectedGrant) }}</v-icon>
            <span>{{ grantText(selectedGrant) }}</span>
          </div>
        </v-col>
        <v-col cols="12">
          <SalesLotFields v-model:lot="draft" :tenant-id="tenantId" :customer="draft.customer_code" :errors="errors" id-prefix="sc" @check="lotCheck = $event" />
        </v-col>
        <v-col cols="12" md="4">
          <v-text-field v-model.number="draft.opening_price" type="number" :label="$t('sm_field_opening')" :error-messages="fieldError('opening_price')"
            :suffix="vndSuffix(draft.opening_price)" variant="outlined" density="compact" data-testid="sc-field-opening" />
        </v-col>
        <v-col cols="12" md="4">
          <v-text-field v-model.number="draft.floor_price" type="number" :label="$t('sm_field_floor')" :error-messages="fieldError('floor_price')"
            :suffix="vndSuffix(draft.floor_price)" prepend-inner-icon="mdi-eye-off-outline" variant="outlined" density="compact" data-testid="sc-field-floor" />
        </v-col>
        <v-col cols="12" md="4">
          <v-text-field v-model.number="draft.max_step" type="number" :label="$t('sm_field_step')" :suffix="vndSuffix(draft.max_step)"
            variant="outlined" density="compact" />
        </v-col>
        <v-col cols="12">
          <v-textarea v-model="draft.brief" :label="$t('sm_field_brief')" :error-messages="fieldError('brief')" rows="2" auto-grow
            variant="outlined" density="compact" />
        </v-col>
        <v-col cols="12">
          <v-switch v-model="draft.open_first" color="primary" inset density="compact" :label="$t('sc_open_first')" :hint="$t('sc_open_first_hint')"
            persistent-hint data-testid="sc-open-first" />
        </v-col>
        <v-col cols="12">
          <v-radio-group v-model="draft.close_mode" :label="$t('sm_field_close_mode')" density="compact" class="close-mode-options" hide-details inline>
            <v-radio value="customer_confirm" :label="$t('sc_close_customer_confirm')" />
            <v-radio value="manager" :label="$t('sc_close_manager')" />
          </v-radio-group>
        </v-col>
      </v-row>
      <v-alert v-if="setupError" type="error" variant="tonal" density="compact" class="mt-3">{{ setupError }}</v-alert>
      <div class="d-flex justify-end mt-3">
        <v-btn color="primary" prepend-icon="mdi-play-circle-outline" :loading="starting" :disabled="!draft.agent_key" data-testid="sc-start" @click="start">
          {{ $t('sc_start') }}
        </v-btn>
      </div>
    </v-card>

    <!-- Running test chat -->
    <v-row v-else>
      <v-col cols="12" md="7">
        <v-card class="chat-card d-flex flex-column" data-testid="sc-chat">
          <div class="d-flex align-center flex-wrap ga-2 pa-3">
            <v-icon color="primary">mdi-account-outline</v-icon>
            <div class="flex-grow-1">
              <div class="text-subtitle-2 font-weight-bold">{{ $t('sc_customer_side') }}: {{ state.mission.customer_code }} {{ state.mission.customer_name }}</div>
              <div class="text-caption text-medium-emphasis">{{ agentName }} · {{ $t('sc_simulated') }}</div>
              <div v-if="liveGrant" class="d-flex align-center flex-wrap ga-1 mt-1" data-testid="sc-live-grant">
                <v-chip size="x-small" variant="tonal" :color="grantChipColor(liveGrant)" :prepend-icon="grantIcon(liveGrant)">{{ grantText(liveGrant) }}</v-chip>
                <v-chip v-if="preloaded.length" size="x-small" variant="tonal" color="teal" prepend-icon="mdi-account-search-outline" data-testid="sc-preloaded">
                  {{ $t('sc_preloaded', { list: preloaded.map(toolName).join(', ') }) }}
                </v-chip>
              </div>
            </div>
            <v-btn v-if="!messages.length" size="small" variant="tonal" color="primary" prepend-icon="mdi-message-arrow-right-outline" :loading="opening"
              data-testid="sc-open-now" @click="openFirst">{{ $t('sc_open_now') }}</v-btn>
            <v-btn size="small" variant="outlined" prepend-icon="mdi-restart" data-testid="sc-end" @click="end">{{ $t('sc_end') }}</v-btn>
          </div>
          <v-divider />
          <div ref="chatBox" class="chat-body pa-3 flex-grow-1">
            <div v-if="!messages.length && !opening" class="text-caption text-medium-emphasis text-center py-6">{{ $t('sc_chat_empty') }}</div>
            <div v-for="(m, i) in messages" :key="i" class="d-flex mb-2" :class="m.role === 'customer' ? 'justify-end' : 'justify-start'">
              <div class="bubble" :class="`bubble--${m.role}`" :data-testid="`sc-msg-${m.role}`">
                <div v-if="m.label" class="text-caption font-weight-bold mb-1">{{ m.label }}</div>
                <div v-ascii-reveal.chat="m.role === 'bot'" class="bubble-text">{{ m.text }}</div>
              </div>
            </div>
            <div v-if="sending || opening" class="text-caption text-medium-emphasis" data-testid="sc-typing"><BotWaiting>{{ $t('sc_typing') }}</BotWaiting></div>
          </div>
          <v-divider />
          <div class="pa-3">
            <v-alert v-if="chatError" type="error" variant="tonal" density="compact" class="mb-2">{{ chatError }}</v-alert>
            <div v-if="state.mission.status === 'awaiting_confirm'" class="text-caption text-info mb-1">{{ $t('sc_hint_confirm') }}</div>
            <div class="d-flex ga-2 align-end">
              <v-textarea v-model="input" :placeholder="$t('sc_placeholder')" rows="1" auto-grow max-rows="5" hide-details variant="outlined" density="compact"
                :disabled="sending" data-testid="sc-input" @keydown.enter.exact.prevent="send" />
              <v-btn color="primary" icon="mdi-send" :loading="sending" :disabled="!input.trim()" :aria-label="$t('sc_send')" data-testid="sc-send" @click="send" />
            </div>
          </div>
        </v-card>
      </v-col>

      <v-col cols="12" md="5">
        <!-- The tester as the person in charge -->
        <v-card class="pa-3 mb-3" data-testid="sc-manager">
          <div class="d-flex align-center ga-2 mb-2">
            <v-icon color="deep-purple">mdi-account-tie-outline</v-icon>
            <div class="text-subtitle-2 font-weight-bold">{{ $t('sc_manager_side') }}</div>
          </div>
          <div v-if="!managerLog.length" class="text-caption text-medium-emphasis mb-2">{{ $t('sc_no_question') }}</div>
          <div v-for="(item, i) in managerLog" :key="i" class="d-flex mb-2" :class="item.mine ? 'justify-end' : 'justify-start'">
            <div class="bubble" :class="item.mine ? 'bubble--customer' : 'bubble--manager'" :data-testid="`sc-manager-${item.kind}`">
              <div class="text-caption font-weight-bold mb-1">{{ item.label }}</div>
              <div v-ascii-reveal.chat="!item.mine" class="bubble-text">{{ item.text }}</div>
            </div>
          </div>
          <template v-if="pendingQuestion">
            <v-alert type="warning" variant="tonal" density="compact" class="mb-2" data-testid="sc-pending">
              {{ $t('sc_waiting_question', { code: pendingQuestion.code }) }}
            </v-alert>
            <div class="d-flex ga-2 align-end">
              <v-textarea v-model="answerText" :placeholder="$t('sc_answer_placeholder')" rows="1" auto-grow max-rows="4" hide-details variant="outlined"
                density="compact" :disabled="answering" data-testid="sc-answer" @keydown.enter.exact.prevent="answer" />
              <v-btn color="deep-purple" variant="flat" :loading="answering" :disabled="!answerText.trim()" data-testid="sc-answer-send" @click="answer">
                {{ $t('sc_answer_send') }}
              </v-btn>
            </div>
          </template>
        </v-card>

        <!-- The sandbox mission as the system sees it -->
        <v-card class="pa-3" data-testid="sc-state">
          <div class="d-flex align-center flex-wrap ga-2 mb-2">
            <div class="text-subtitle-2 font-weight-bold flex-grow-1">{{ $t('sc_state_title') }}</div>
            <v-chip size="small" variant="tonal" :color="statusColor(state.mission.status)" data-testid="sc-status">{{ statusText(state.mission.status) }}</v-chip>
          </div>
          <div class="state-grid text-body-2">
            <span class="text-medium-emphasis">{{ $t('sm_col_lot') }}</span>
            <span data-testid="sc-state-lot">
              {{ state.mission.quantity }} {{ state.mission.product_name }}
              <span v-if="state.mission.lot_mode === 'line'" class="text-caption text-medium-emphasis">
                · {{ $t('sm_lot_row_line', { code: state.mission.line_code, n: (state.mission.lot_items || []).length }) }}
              </span>
            </span>
            <template v-if="state.mission.lot_warehouses?.length">
              <span class="text-medium-emphasis">{{ $t('sm_lot_warehouses') }}</span><span data-testid="sc-state-warehouses">{{ state.mission.lot_warehouses.join(', ') }}</span>
            </template>
            <span class="text-medium-emphasis">{{ $t('sc_state_offer') }}</span><span class="tabular">{{ vnd(state.mission.current_offer || state.mission.opening_price) }}</span>
            <span class="text-medium-emphasis">{{ $t('sc_state_bid') }}</span><span class="tabular">{{ vnd(state.mission.customer_bid) }}</span>
            <span class="text-medium-emphasis">{{ $t('sm_field_floor') }}</span><span class="tabular text-error">{{ vnd(state.mission.floor_price) }}</span>
            <template v-if="state.mission.manager_price">
              <span class="text-medium-emphasis">{{ $t('sm_detail_manager_price') }}</span><span class="tabular">{{ vnd(state.mission.manager_price) }}</span>
            </template>
            <template v-if="state.mission.agreed_price">
              <span class="text-medium-emphasis">{{ $t('sm_detail_agreed') }}</span><span class="tabular">{{ state.mission.agreed_quantity }} × {{ vnd(state.mission.agreed_price) }}</span>
            </template>
          </div>
          <v-table v-if="state.mission.lot_mode === 'line'" density="compact" class="mt-2 lot-table" data-testid="sc-state-items">
            <thead>
              <tr>
                <th>{{ $t('sm_lot_v_sku') }}</th>
                <th>{{ $t('sm_lot_v_color') }} / {{ $t('sm_lot_v_size') }}</th>
                <th class="text-right">{{ $t('sm_lot_v_quantity') }}</th>
                <th v-if="state.mission.agreed_items?.length" class="text-right">{{ $t('sm_lot_v_agreed') }}</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="it in state.mission.lot_items || []" :key="it.sku">
                <td><code>{{ it.sku }}</code></td>
                <td>{{ [it.color, it.size].filter(Boolean).join(' / ') || '—' }}</td>
                <td class="text-right tabular">{{ it.quantity }}</td>
                <td v-if="state.mission.agreed_items?.length" class="text-right tabular">{{ agreedOf(it.sku) || '—' }}</td>
              </tr>
            </tbody>
          </v-table>
          <v-expansion-panels variant="accordion" class="mt-3">
            <v-expansion-panel :title="$t('sm_detail_bot_view')">
              <v-expansion-panel-text><pre class="bot-brief" data-testid="sc-brief">{{ state.mission.bot_brief }}</pre></v-expansion-panel-text>
            </v-expansion-panel>
            <v-expansion-panel :title="$t('sm_detail_history')">
              <v-expansion-panel-text>
                <div v-for="e in state.events" :key="e.id" class="mb-1 text-body-2">
                  <strong>{{ eventText(e.kind) }}</strong><span v-if="e.price"> · {{ vnd(e.price) }}</span>
                  <div v-if="e.text" class="text-caption text-medium-emphasis event-text">{{ eventNote(e) }}</div>
                </div>
              </v-expansion-panel-text>
            </v-expansion-panel>
          </v-expansion-panels>
          <div v-if="usage" class="text-caption text-medium-emphasis mt-2">{{ $t('sc_cost', { cost: usage.cost_usd.toFixed(4), model: usage.model || '—' }) }}</div>
        </v-card>
      </v-col>
    </v-row>
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../../api'
import MissionPicker from './MissionPicker.vue'
import SalesLotFields from './SalesLotFields.vue'
import type { LotCheck, LotItem } from './SalesLotCard.vue'
import type { SalesMission } from './SalesMissionsPanel.vue'
import BotWaiting from '../BotWaiting.vue'
import { vAsciiReveal } from '../../utils/asciiReveal'

interface MissionEvent { id: string, kind: string, price: number, quantity: number, text: string, created_at: string }
interface Question { id: string, code: string, status: string, question: string, price: number, expires_at: string }
interface ConsoleState {
  mission: SalesMission & { customer_bid: number, manager_price: number, bot_brief: string }
  events: MissionEvent[]
  questions: Question[]
}
interface ChatMessage { role: 'customer' | 'bot' | 'system', text: string, label?: string }
interface ManagerItem { kind: string, label: string, text: string, mine?: boolean }
interface Options { agents: { key: string, name: string, is_active: boolean }[] }

const props = defineProps<{ tenantId: string }>()
const { t, te } = useI18n()

const options = ref<Options | null>(null)
const state = ref<ConsoleState | null>(null)
const sessionId = ref('')
const messages = ref<ChatMessage[]>([])
const managerLog = ref<ManagerItem[]>([])
const seen = new Set<string>()
const input = ref('')
const sending = ref(false)
const chatError = ref('')
const answerText = ref('')
const answering = ref(false)
const usage = ref<{ cost_usd: number, model: string } | null>(null)
const chatBox = ref<HTMLElement | null>(null)

const base = computed(() => `/tenants/${props.tenantId}`)
const agentItems = computed(() => (options.value?.agents || []).map(a => ({ title: a.is_active ? a.name : `${a.name} (${t('ag_inactive').toLowerCase()})`, value: a.key })))
const agentName = computed(() => options.value?.agents.find(a => a.key === state.value?.mission.agent_key)?.name || state.value?.mission.agent_key || '')
const pendingQuestion = computed(() => state.value?.questions.find(q => q.status === 'pending' && new Date(q.expires_at) > new Date()) || null)

const vndFormat = new Intl.NumberFormat('vi-VN')
function vnd(v: number | null | undefined): string {
  return v ? `${vndFormat.format(v)} đ` : '—'
}
function vndSuffix(v: number | null | undefined): string {
  return v ? vndFormat.format(v) : ''
}
function statusText(s: string): string {
  return te(`sm_status_${s}`) ? t(`sm_status_${s}`) : s
}
function statusColor(s: string): string {
  return ({ active: 'primary', awaiting_confirm: 'info', won: 'success', lost: 'grey', needs_manager: 'warning' } as Record<string, string>)[s] || 'grey'
}
function eventText(kind: string): string {
  return te(`sm_event_${kind}`) ? t(`sm_event_${kind}`) : kind
}
function eventNote(e: { kind: string, text: string }) {
  if (e.kind.endsWith('_refused') && te(`sm_refuse_${e.text}`)) return t(`sm_refuse_${e.text}`)
  return e.text
}

// ---- setup ----
const draft = ref({
  agent_key: '', customer_code: '', sku: '', quantity: 100, whole_lot: true, opening_price: 0, floor_price: 0, max_step: 0, brief: '',
  close_mode: 'customer_confirm' as 'customer_confirm' | 'manager',
  // As on a real mission, the bot greets the customer first.
  open_first: true,
  // The lot as on the missions page: one SKU, or a whole product line
  // narrowed by colour and size, from the warehouses the tester allows.
  lot_mode: 'sku' as 'sku' | 'line', line_code: '', lot_colors: [] as string[], lot_sizes: [] as string[], lot_warehouses: [] as string[],
  lot_items: null as LotItem[] | null,
})
// ---- who the tester plays: 1:1 or inside a CRM group holding the mã KH ----
interface Grant { source: 'customer' | 'group' | 'none', group_id?: string, name?: string, codes?: string[], groups?: string[], resources?: string[], erp_token: boolean }
const roles = ref<{ direct: Grant, groups: Grant[] } | null>(null)
const rolesLoading = ref(false)
const playGroupId = ref('')
const liveGrant = ref<Grant | null>(null)
const preloaded = ref<string[]>([])
const roleItems = computed(() => [
  { title: t('sc_role_direct'), value: '' },
  ...(roles.value?.groups || []).map(g => ({ title: t('sc_role_group', { name: g.name || g.group_id }), value: g.group_id || '' })),
])
const selectedGrant = computed<Grant | null>(() => {
  if (!roles.value) return null
  return playGroupId.value ? roles.value.groups.find(g => g.group_id === playGroupId.value) || null : roles.value.direct
})
let rolesSeq = 0
watch(() => draft.value.customer_code, async code => {
  const seq = ++rolesSeq
  roles.value = null
  playGroupId.value = ''
  if (!code) return
  rolesLoading.value = true
  try {
    const { data } = await api.get(`${base.value}/sales-console/roles`, { params: { customer_code: code } })
    if (seq !== rolesSeq) return
    roles.value = { direct: data.direct, groups: data.groups || [] }
    // No verified 1:1 customer but a group holds the code: play in the group.
    if (data.direct?.source === 'none' && roles.value.groups.length) playGroupId.value = roles.value.groups[0].group_id || ''
  } catch {
    if (seq === rolesSeq) roles.value = null
  } finally {
    if (seq === rolesSeq) rolesLoading.value = false
  }
})
function resourceName(r: string): string {
  return te(`sc_res_${r}`) ? t(`sc_res_${r}`) : r
}
function toolName(n: string): string {
  return te(`ag_tool_${n}`) ? t(`ag_tool_${n}`) : n
}
function grantText(g: Grant): string {
  if (!g.erp_token) return t('sc_grant_no_token')
  if (g.source === 'none') return t('sc_grant_none')
  const who = g.source === 'group' ? t('sc_grant_group', { name: g.name || '' }) : t('sc_grant_customer', { name: g.name || '' })
  const data = (g.resources || []).map(resourceName).join(', ')
  return data ? t('sc_grant_line', { who, data }) : t('sc_grant_line_empty', { who })
}
function grantUsable(g: Grant): boolean {
  return g.erp_token && g.source !== 'none' && !!g.resources?.length
}
function grantIcon(g: Grant): string {
  return grantUsable(g) ? 'mdi-shield-key-outline' : 'mdi-shield-alert-outline'
}
function grantColor(g: Grant): string {
  return grantUsable(g) ? 'text-medium-emphasis' : 'text-warning'
}
function grantChipColor(g: Grant): string {
  return grantUsable(g) ? 'blue-grey' : 'warning'
}
const lotCheck = ref<LotCheck | null>(null)
const errors = ref<Record<string, string>>({})
const setupError = ref('')
const starting = ref(false)
watch(() => draft.value.lot_mode, () => {
  lotCheck.value = null
  errors.value = {}
})
function agreedOf(sku: string): number {
  return state.value?.mission.agreed_items?.find(x => x.sku === sku)?.quantity || 0
}
function fieldError(field: string): string[] {
  return errors.value[field] ? [errors.value[field]] : []
}
async function loadOptions() {
  try {
    const { data } = await api.get(`${base.value}/sales-missions/options`)
    options.value = { agents: data.agents || [] }
    if (!draft.value.agent_key && options.value.agents.length) draft.value.agent_key = options.value.agents[0].key
  } catch {
    options.value = { agents: [] }
  }
}
onMounted(loadOptions)

async function start() {
  starting.value = true
  errors.value = {}
  setupError.value = ''
  const d = draft.value
  try {
    const { data } = await api.post(`${base.value}/sales-console/sessions`, {
      ...d, opening_price: Number(d.opening_price) || 0, floor_price: Number(d.floor_price) || 0, max_step: Number(d.max_step) || 0,
      ...(d.lot_mode === 'line'
        ? {
            sku: '',
            // Start with exactly what the check showed; the server checks it again.
            lot_items: d.lot_items ?? (lotCheck.value ? lotCheck.value.variants.map(v => ({ sku: v.sku, quantity: v.quantity })) : null),
            quantity: lotCheck.value?.quantity || 0,
          }
        : { quantity: Number(d.quantity) || 0, line_code: '', lot_colors: [], lot_sizes: [], lot_items: null }),
    })
    sessionId.value = data.session_id || ''
    liveGrant.value = selectedGrant.value
    preloaded.value = []
    messages.value = []
    managerLog.value = []
    seen.clear()
    usage.value = null
    applyState(data.state)
    if (d.open_first) void openFirst()
  } catch (e: any) {
    const data = e?.response?.data
    if (data?.field) errors.value = { [data.field]: data.message }
    else setupError.value = data?.message || t('sc_err_generic')
  } finally {
    starting.value = false
  }
}

async function end() {
  const id = state.value?.mission.id
  state.value = null
  messages.value = []
  managerLog.value = []
  seen.clear()
  if (id) {
    try {
      await api.delete(`${base.value}/sales-console/sessions/${id}`)
    } catch {
      // Left-over sandboxes are removed after a day.
    }
  }
}

// ---- running ----
// New events show where they would have gone: the order confirmation in the
// customer's chat, the bot's questions and the reports in the person in
// charge's Zalo.
function applyState(next: ConsoleState) {
  for (const e of next.events || []) {
    if (seen.has(e.id)) continue
    seen.add(e.id)
    if (e.kind === 'confirm_preview') {
      messages.value.push({ role: 'bot', label: t('sc_confirm_label'), text: e.text })
    } else if (e.kind === 'asked_manager') {
      const q = (next.questions || []).find(x => x.question === e.text)
      managerLog.value.push({ kind: 'question', label: q ? t('sc_question_label', { code: q.code }) : t('sm_event_asked_manager'), text: e.text })
    } else if (e.kind === 'report_preview') {
      managerLog.value.push({ kind: 'report', label: t('sc_report_label'), text: e.text })
    }
  }
  state.value = { ...next, events: next.events || [], questions: next.questions || [] }
  scrollChat()
}
function scrollChat() {
  nextTick(() => {
    if (chatBox.value) chatBox.value.scrollTop = chatBox.value.scrollHeight
  })
}

function history() {
  return messages.value.filter(m => m.role !== 'system').map(m => ({ role: m.role, text: m.text })).slice(-30)
}

async function send() {
  const text = input.value.trim()
  if (!text || sending.value || !state.value) return
  const past = history()
  messages.value.push({ role: 'customer', text })
  input.value = ''
  chatError.value = ''
  sending.value = true
  scrollChat()
  try {
    const { data } = await api.post(`${base.value}/sales-console/sessions/${state.value.mission.id}/message`, {
      message: text, session_id: sessionId.value || undefined, history: past, group_id: playGroupId.value || undefined,
    })
    if (data.session_id) sessionId.value = data.session_id
    if (data.grant) liveGrant.value = data.grant
    preloaded.value = data.preloaded || []
    for (const m of data.tool_messages || []) messages.value.push({ role: 'bot', label: t('sc_tool_message'), text: m })
    if (data.confirmed) messages.value.push({ role: 'system', text: t('sc_confirmed') })
    else if (data.reply) messages.value.push({ role: 'bot', text: data.reply })
    if (data.usage) usage.value = data.usage
    applyState(data.state)
  } catch (e: any) {
    const code = e?.response?.data?.error
    chatError.value = code === 'console_flow_not_configured' ? t('sc_err_flow') : code === 'console_reply_failed' ? t('sc_err_reply')
      : code === 'invalid_console_group' ? t('sc_err_group') : t('sc_err_generic')
  } finally {
    sending.value = false
  }
}

// The bot's opening, written as on a real mission and sent nowhere.
const opening = ref(false)
async function openFirst() {
  if (!state.value || opening.value) return
  opening.value = true
  chatError.value = ''
  scrollChat()
  try {
    const { data } = await api.post(`${base.value}/sales-console/sessions/${state.value.mission.id}/opening`, { group_id: playGroupId.value || undefined })
    if (data.reply) messages.value.push({ role: 'bot', label: t('sc_open_label'), text: data.reply })
    if (data.preloaded) preloaded.value = data.preloaded
    if (data.state) applyState(data.state)
  } catch (e: any) {
    chatError.value = e?.response?.data?.message || t('sc_open_failed')
  } finally {
    opening.value = false
    scrollChat()
  }
}

async function answer() {
  const text = answerText.value.trim()
  if (!text || answering.value || !state.value) return
  answering.value = true
  managerLog.value.push({ kind: 'mine', label: t('sc_you_answered'), text, mine: true })
  answerText.value = ''
  try {
    const { data } = await api.post(`${base.value}/sales-console/sessions/${state.value.mission.id}/answer`, { text })
    const out = data.answer || {}
    if (out.ack) managerLog.value.push({ kind: 'ack', label: t('sc_ack_label'), text: out.ack })
    // The bot's message to the customer after the instruction.
    for (const e of data.state?.events || []) {
      if (e.kind === 'follow_up' && !seen.has(e.id)) {
        seen.add(e.id)
        messages.value.push({ role: 'bot', label: t('sc_followup_label'), text: e.text })
      }
    }
    if (out.follow_up_error) messages.value.push({ role: 'system', text: out.follow_up_error })
    applyState(data.state)
  } catch {
    chatError.value = t('sc_err_generic')
  } finally {
    answering.value = false
  }
}

defineExpose({ start, send, answer, end, openFirst, state, messages, managerLog, draft, playGroupId, roles, liveGrant, preloaded })
</script>

<style scoped>
.close-mode-options :deep(.v-selection-control-group--inline) {
  gap: 8px 24px;
}
.chat-card {
  min-height: 520px;
}
.chat-body {
  max-height: 560px;
  min-height: 320px;
  overflow-y: auto;
  background: rgba(var(--v-theme-on-surface), 0.02);
}
.bubble {
  max-width: 85%;
  border-radius: 12px;
  padding: 8px 12px;
  font-size: 0.9rem;
}
.bubble-text {
  white-space: pre-wrap;
  word-break: break-word;
}
.bubble--customer {
  background: rgb(var(--v-theme-primary));
  color: rgb(var(--v-theme-on-primary));
}
.bubble--bot {
  background: rgba(var(--v-theme-on-surface), 0.07);
}
.bubble--system {
  background: rgba(var(--v-theme-info), 0.12);
  font-style: italic;
}
.bubble--manager {
  background: rgba(103, 58, 183, 0.1);
}
.lot-table :deep(th),
.lot-table :deep(td) {
  padding: 0 8px !important;
  font-size: 0.8rem;
}
.state-grid {
  display: grid;
  grid-template-columns: auto 1fr;
  gap: 4px 12px;
}
.tabular {
  font-variant-numeric: tabular-nums;
}
.bot-brief {
  white-space: pre-wrap;
  font-family: inherit;
  font-size: 0.8rem;
}
.event-text {
  white-space: pre-wrap;
}
</style>
