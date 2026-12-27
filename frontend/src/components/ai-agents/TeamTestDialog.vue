<template>
  <v-dialog :model-value="modelValue" max-width="780" scrollable @update:model-value="v => emit('update:modelValue', v)">
    <v-card data-testid="team-test">
      <v-card-title class="editor-header d-flex align-center">
        <div class="header-icon mr-3">
          <v-icon color="primary" size="20">mdi-play-circle-outline</v-icon>
        </div>
        <span class="editor-title text-truncate flex-grow-1">{{ $t('ag_test_title', { name: team?.name || '' }) }}</span>
        <v-btn icon="mdi-close" variant="text" size="small" density="comfortable" class="ml-2 flex-shrink-0" :aria-label="$t('cancel')" @click="emit('update:modelValue', false)" />
      </v-card-title>
      <v-divider />

      <v-card-text class="test-body">
        <div class="test-intro mb-4">{{ $t('ag_test_intro') }}</div>

        <div class="test-controls mb-4">
          <v-btn-toggle
            v-model="audience"
            mandatory
            variant="text"
            density="comfortable"
            class="segmented-toggle"
            data-testid="test-audience"
          >
            <v-btn
              value="customer"
              rounded="md"
              variant="text"
              class="segmented-btn"
              :class="{ 'segmented-btn--active': audience === 'customer' }"
            >
              <v-icon start size="16">mdi-account-group-outline</v-icon>
              {{ $t('ag_sender_customer') }}
            </v-btn>
            <v-btn
              value="staff"
              rounded="md"
              variant="text"
              class="segmented-btn"
              :class="{ 'segmented-btn--active': audience === 'staff' }"
              :disabled="!canStaff"
            >
              <v-icon start size="16">mdi-badge-account-outline</v-icon>
              {{ $t('ag_sender_staff') }}
            </v-btn>
          </v-btn-toggle>

          <v-select
            v-model="currentAgent"
            :items="currentItems"
            :label="$t('ag_test_current')"
            density="comfortable"
            variant="outlined"
            hide-details
            class="current-select"
            data-testid="test-current"
          />
        </div>

        <v-textarea
          v-model="message"
          :label="$t('ag_test_message')"
          rows="3"
          max-rows="6"
          auto-grow
          counter="2000"
          density="comfortable"
          variant="outlined"
          class="mb-2"
          data-testid="test-message"
          @keydown.enter.exact.prevent="run"
        />

        <div class="test-actions">
          <div class="status-pill" :class="{ 'status-pill--active': reply }">
            <v-switch
              v-model="reply"
              :label="$t('ag_test_reply')"
              color="primary"
              density="compact"
              hide-details
              inset
              data-testid="test-reply"
            />
          </div>
          <div class="test-action-btns">
            <v-btn
              variant="outlined"
              class="action-btn"
              :disabled="running || (!result && !currentAgent)"
              @click="restart"
            >{{ $t('ag_test_restart') }}</v-btn>
            <v-btn
              color="primary"
              variant="flat"
              class="action-btn"
              prepend-icon="mdi-send"
              :loading="running"
              :disabled="!message.trim() || contextNeedsCode"
              data-testid="test-run"
              @click="run"
            >{{ $t('ag_test_run') }}</v-btn>
          </div>
        </div>
        <template v-if="reply">
          <div class="field-hint mt-2">{{ $t(selectedContext ? 'ag_test_erp_hint' : 'ag_test_reply_hint') }}</div>
          <div v-if="showERPContext" class="test-context mt-3">
            <v-autocomplete
              :model-value="selectedContext"
              v-model:search="contextSearch"
              :items="contextItems"
              item-title="title"
              item-value="key"
              return-object
              no-filter
              clearable
              variant="outlined"
              density="comfortable"
              :label="$t('ag_test_context_label')"
              :placeholder="$t('ag_test_context_placeholder')"
              :loading="contextsLoading"
              :no-data-text="$t('ag_test_context_empty')"
              :error-messages="contextsError ? [$t('ag_test_context_load_failed')] : []"
              hide-details="auto"
              data-testid="test-context"
              @update:model-value="chooseContext"
            />
            <v-select
              v-if="(selectedContext?.customer_codes?.length ?? 0) > 1"
              :model-value="customerCode"
              :items="selectedContext?.customer_codes"
              :label="$t('ag_test_context_code')"
              variant="outlined"
              density="comfortable"
              hide-details="auto"
              data-testid="test-context-code"
              @update:model-value="chooseCustomerCode"
            />
          </div>
          <v-switch
            v-if="canUseBudgetFeedback"
            v-model="budgetFeedback"
            :label="$t('ag_test_budget_feedback')"
            :disabled="running"
            color="primary"
            density="compact"
            hide-details
            inset
            data-testid="test-budget-feedback"
          />
        </template>

        <div v-if="running" class="field-hint mt-4" role="status" data-testid="test-waiting"><BotWaiting>{{ $t('sc_typing') }}</BotWaiting></div>
        <v-alert v-if="error" type="warning" variant="tonal" density="compact" class="mt-4" data-testid="test-error">{{ error }}</v-alert>

        <v-alert v-if="result?.silent" type="warning" variant="tonal" density="compact" class="mt-4" data-testid="test-silent">
          {{ $t(`ag_silent_warning_${audience}`) }}
        </v-alert>
        <v-card v-else-if="result" variant="outlined" class="result-card pa-4 mt-4" data-testid="test-result">
          <div class="d-flex flex-wrap align-center ga-2">
            <span class="text-body-2 text-medium-emphasis">{{ $t('ag_test_answered_by') }}</span>
            <v-chip color="primary" variant="flat" size="small" data-testid="test-agent">{{ result.agent?.name }}</v-chip>
            <span class="field-hint">{{ reasonText(result.reason) }}</span>
          </div>
          <div v-if="result.router_reason" v-ascii-reveal="result" class="router-reason text-body-2 mt-3" data-testid="test-router-reason">“{{ result.router_reason }}”</div>
          <div class="field-hint mt-2">
            {{ $t('ag_test_candidates') }}: {{ (result.candidates || []).map(c => c.name).join(', ') }}
          </div>
          <template v-if="result.reply !== undefined">
            <v-divider class="my-3" />
            <div v-ascii-reveal="result" class="reply-box text-body-2" data-testid="test-reply-text">{{ result.reply || $t('ag_test_empty_reply') }}</div>
            <div v-if="result.usage" class="d-flex align-center flex-wrap ga-1 field-hint tabular mt-2">
              <span v-if="result.usage.provider" class="d-inline-flex align-center ga-1">
                <AIProviderIcon :provider="result.usage.provider" :size="14" variant="mark" />
                <span>{{ result.usage.provider }}</span>
              </span>
              <span v-if="result.usage.provider && (result.usage.model || result.runtime)">{{ ' / ' }}</span>
              <span class="d-inline-flex align-center ga-1">
                <AIModelIcon v-if="result.usage.model" :model="result.usage.model" :provider="result.usage.provider" :size="14" />
                <span>{{ result.usage.model || result.runtime }}</span>
              </span>
              <span>{{ ' · ' }}{{ result.usage.input_tokens + result.usage.output_tokens }} tokens{{ result.usage.estimated ? ` (${$t('ag_test_estimated')})` : '' }}</span>
              <span v-if="result.usage.cost_source === 'unavailable'" data-testid="test-cost-unavailable">· {{ $t('ag_test_cost_unavailable') }}</span>
              <span v-else>· ${{ result.usage.cost_usd.toFixed(4) }}{{ result.usage.cost_source === 'estimated' ? ` (${$t('ag_test_estimated')})` : '' }}</span>
            </div>
            <div v-if="result.meter" class="field-hint tabular mt-2" data-testid="test-meter">
              <div>{{ $t(result.meter.feedback ? 'ag_test_meter_feedback' : 'ag_test_meter_baseline', {
                seconds: (result.meter.elapsed_ms / 1000).toFixed(2),
                rounds: result.meter.model_rounds,
                calls: result.meter.tool_calls,
                limit: result.meter.tool_call_limit,
              }) }}</div>
              <span v-if="result.meter.last_input_tokens">
                {{ $t('ag_test_meter_last_input', { tokens: result.meter.last_input_tokens }) }}
              </span>
              <span v-if="result.meter.usage_rounds > 0 && result.meter.usage_rounds < result.meter.model_rounds" class="d-block">
                {{ $t('ag_test_meter_partial_usage') }}
              </span>
            </div>
          </template>
          <div v-if="result.tool_calls" class="test-trace mt-3" data-testid="test-tool-calls">
            <v-divider class="mb-3" />
            <div class="text-body-2 font-weight-medium">{{ $t('ag_test_tool_calls') }}</div>
            <div v-if="!result.tool_calls.length" class="field-hint mt-1">{{ $t('ag_test_tool_calls_empty') }}</div>
            <ul v-else class="tool-call-list mt-1">
              <li v-for="(call, index) in result.tool_calls" :key="index" class="py-1">
                <code class="text-body-2">{{ call.name }}</code>
                <span class="field-hint ms-2">{{ $t(`ag_test_tool_${call.status}`) }}</span>
                <div v-if="call.skus?.length" class="field-hint">{{ $t('ag_test_tool_skus', { skus: call.skus.join(', ') }) }}</div>
              </li>
            </ul>
          </div>
        </v-card>
      </v-card-text>
    </v-card>
  </v-dialog>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../../api'
import AIProviderIcon from '../AIProviderIcon.vue'
import AIModelIcon from '../AIModelIcon.vue'
import BotWaiting from '../BotWaiting.vue'
import type { Team } from './types'
import { vAsciiReveal } from '../../utils/asciiReveal'

interface Brief { id: string, key: string, name: string }
interface ERPContext {
  type: 'customer' | 'group'
  id: string
  name: string
  customer_codes?: string[]
}
interface ERPContextItem extends ERPContext { title: string, key: string }
interface ConsoleResult {
  silent?: boolean
  agent?: Brief
  reason?: string
  router_reason?: string
  routed?: boolean
  candidates?: Brief[]
  reply?: string
  runtime?: string
  session_id?: string
  tool_calls?: { name: string, skus?: string[], status: 'ok' | 'error' | 'blocked' }[]
  usage?: {
    provider: string
    model: string
    input_tokens: number
    output_tokens: number
    estimated: boolean
    cost_usd: number
    cost_source?: 'reported' | 'estimated' | 'unavailable'
  }
  meter?: {
    feedback: boolean
    elapsed_ms: number
    model_rounds: number
    usage_rounds: number
    tool_calls: number
    tool_call_limit: number
    last_input_tokens?: number
  }
}

const props = defineProps<{ modelValue: boolean, tenantId: string, team: Team | null, canStaff: boolean }>()
const emit = defineEmits<{ (e: 'update:modelValue', v: boolean): void }>()
const { t, te } = useI18n()

const audience = ref<'customer' | 'staff'>('customer')
const currentAgent = ref('')
const message = ref('')
const reply = ref(false)
const budgetFeedback = ref(false)
const running = ref(false)
const error = ref('')
const result = ref<ConsoleResult | null>(null)
const sessionId = ref('')
const selectedContext = ref<ERPContextItem | null>(null)
const customerCode = ref('')
const contextSearch = ref('')
const contextItems = ref<ERPContextItem[]>([])
const contextsLoading = ref(false)
const contextsError = ref(false)
let conversationVersion = 0

function serves(a: { audience: string, is_active: boolean }, aud: string) {
  return a.is_active && (a.audience === aud || a.audience === 'all')
}

// The agents a chat with this sender could already be with.
const eligibleAgents = computed(() => {
  const team = props.team
  const enabled = new Set((team?.memberships || []).filter(m => m.enabled).map(m => m.agent_id))
  return (team?.members || []).filter(a => (!team?.memberships?.length || enabled.has(a.id)) && serves(a, audience.value))
})

const currentItems = computed(() => [
  { title: t('ag_test_current_none'), value: '' },
  ...eligibleAgents.value.map(a => ({ title: a.name, value: a.key })),
])
const canUseBudgetFeedback = computed(() => eligibleAgents.value.some(a => a.runtime === 'native' && a.tools?.includes('search_knowledge')))
const showERPContext = computed(() => props.canStaff && reply.value && audience.value === 'customer')
const contextNeedsCode = computed(() => showERPContext.value && (selectedContext.value?.customer_codes?.length ?? 0) > 1 && !customerCode.value)

function restart() {
  conversationVersion++
  running.value = false
  currentAgent.value = ''
  sessionId.value = ''
  result.value = null
  error.value = ''
}

function clearContext() {
  selectedContext.value = null
  customerCode.value = ''
  contextSearch.value = ''
}

function chooseContext(item: ERPContextItem | null) {
  if (selectedContext.value?.key === item?.key) return
  selectedContext.value = item
  const codes = item?.customer_codes ?? []
  customerCode.value = codes.length === 1 ? codes[0] ?? '' : ''
  restart()
}

function chooseCustomerCode(code: string) {
  if (customerCode.value === code) return
  customerCode.value = code
  restart()
}

watch(() => [props.modelValue, props.tenantId, props.team?.id], () => {
  clearContext()
  restart()
  if (props.modelValue) {
    message.value = ''
    audience.value = 'customer'
    budgetFeedback.value = false
  }
})
watch(audience, () => {
  clearContext()
  restart()
  budgetFeedback.value = false
})
watch(showERPContext, (enabled) => {
  if (enabled || !selectedContext.value) return
  clearContext()
  restart()
})

watch([() => props.modelValue, () => props.tenantId, showERPContext, contextSearch], ([open, tenantId, enabled, search], _, onCleanup) => {
  contextsError.value = false
  contextItems.value = []
  if (!open || !enabled) return

  const query = search === selectedContext.value?.title ? '' : search?.trim() || ''
  const request = new AbortController()
  contextsLoading.value = true
  const timer = setTimeout(async () => {
    try {
      const { data } = await api.get<{ items: ERPContext[] }>(`/tenants/${tenantId}/ai-agents/test-contexts`, {
        params: { search: query }, signal: request.signal,
      })
      if (request.signal.aborted) return
      contextItems.value = data.items.map(item => ({
        ...item,
        key: `${item.type}:${item.id}`,
        title: [
          t(item.type === 'group' ? 'ag_test_context_group' : 'ag_test_context_customer', { name: item.name }),
          item.customer_codes?.join(', '),
        ].filter(Boolean).join(' · '),
      }))
    } catch {
      if (!request.signal.aborted) contextsError.value = true
    } finally {
      if (!request.signal.aborted) contextsLoading.value = false
    }
  }, query ? 250 : 0)
  onCleanup(() => {
    clearTimeout(timer)
    request.abort()
    contextsLoading.value = false
  })
}, { immediate: true })

function reasonText(reason?: string) {
  const key = `ag_test_reason_${reason}`
  return reason && te(key) ? t(key) : reason || ''
}

async function run() {
  const text = message.value.trim()
  if (!text || !props.team || running.value || contextNeedsCode.value) return
  const version = conversationVersion
  const context = showERPContext.value && selectedContext.value
  running.value = true
  error.value = ''
  try {
    const { data } = await api.post<ConsoleResult>(`/tenants/${props.tenantId}/ai-agents/test`, {
      team_id: props.team.id,
      audience: audience.value,
      message: text,
      current_agent: currentAgent.value,
      reply: reply.value,
      ...(context ? {
        context_type: context.type, context_id: context.id,
        ...(customerCode.value ? { customer_code: customerCode.value } : {}),
      } : {}),
      ...(reply.value && canUseBudgetFeedback.value && budgetFeedback.value ? { budget_feedback: true } : {}),
      session_id: reply.value && result.value?.agent?.key === currentAgent.value ? sessionId.value : '',
    })
    if (version !== conversationVersion) return
    result.value = data
    if (data.agent) {
      // The next message continues the same chat with this agent.
      currentAgent.value = data.agent.key
      sessionId.value = data.session_id || ''
    }
  } catch (err) {
    if (version !== conversationVersion) return
    const resp = (err as { response?: { data?: { error?: string, routing?: ConsoleResult } } }).response?.data
    const code = resp?.error || ''
    error.value = te(`ag_test_err_${code}`) ? t(`ag_test_err_${code}`) : t('ag_test_err_generic')
    if (resp?.routing) result.value = resp.routing
  } finally {
    if (version === conversationVersion) running.value = false
  }
}

defineExpose({ run, result, currentAgent, audience, message, reply })
</script>

<style scoped>
.editor-header {
  padding: 16px 24px;
}
.header-icon {
  display: flex;
  align-items: center;
  justify-content: center;
  width: 36px;
  height: 36px;
  border-radius: 10px;
  background: rgba(var(--v-theme-primary), 0.1);
  flex-shrink: 0;
}
.editor-title {
  font-size: 1.125rem;
  font-weight: 600;
  line-height: 1.35;
  letter-spacing: -0.01em;
}
.test-body {
  padding: 20px 24px 24px;
}
.test-body :deep(.v-field__input) {
  font-size: 0.875rem;
  line-height: 1.5;
}
.test-body :deep(.v-label) {
  font-size: 0.875rem;
}
.test-body :deep(.v-input__details) {
  padding-top: 5px;
}
.test-body :deep(.v-messages__message) {
  font-size: 0.75rem;
  line-height: 1.45;
}
.test-intro {
  font-size: 0.875rem;
  line-height: 1.5;
  color: rgba(var(--v-theme-on-surface), 0.7);
}
.field-hint {
  font-size: 0.75rem;
  line-height: 1.45;
  color: rgba(var(--v-theme-on-surface), 0.62);
}
.test-controls {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 12px;
}
.segmented-toggle {
  display: inline-flex;
  flex-wrap: wrap;
  height: auto !important;
  min-height: 44px;
  padding: 4px;
  gap: 4px;
  border: 1px solid rgba(var(--v-border-color), var(--v-border-opacity));
  border-radius: 10px !important;
  background: rgba(var(--v-theme-on-surface), 0.035);
  overflow: visible;
  max-width: 100%;
}
.segmented-toggle :deep(.segmented-btn) {
  height: 34px !important;
  min-width: 0;
  padding: 0 13px !important;
  border: 1px solid transparent !important;
  border-radius: 7px !important;
  font-size: 0.84375rem;
  font-weight: 500;
  line-height: 1.2;
  letter-spacing: normal;
  text-transform: none;
  color: rgba(var(--v-theme-on-surface), 0.72);
  background: transparent;
  transition: background-color 0.15s ease, color 0.15s ease, border-color 0.15s ease, box-shadow 0.15s ease;
}
.segmented-toggle :deep(.segmented-btn:hover:not(.segmented-btn--active):not(:disabled)) {
  color: rgba(var(--v-theme-on-surface), 0.92);
  background: rgba(var(--v-theme-on-surface), 0.04);
}
.segmented-toggle :deep(.segmented-btn--active) {
  color: rgb(var(--v-theme-primary)) !important;
  font-weight: 600;
  background: rgb(var(--v-theme-surface)) !important;
  border-color: rgba(var(--v-theme-primary), 0.28) !important;
  box-shadow: 0 1px 3px rgba(0, 0, 0, 0.08);
}
.segmented-toggle :deep(.segmented-btn--active .v-btn__overlay) {
  opacity: 0 !important;
}
.current-select {
  flex: 1 1 240px;
  min-width: 220px;
}
.test-actions {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 12px;
}
.status-pill {
  display: inline-flex;
  align-items: center;
  min-height: 40px;
  padding: 0 14px;
  border: 1px solid rgba(var(--v-border-color), var(--v-border-opacity));
  border-radius: 10px;
  background: rgba(var(--v-theme-on-surface), 0.025);
  transition: border-color 0.15s ease, background-color 0.15s ease;
}
.status-pill--active {
  border-color: rgba(var(--v-theme-primary), 0.28);
  background: rgba(var(--v-theme-primary), 0.04);
}
.status-pill :deep(.v-label) {
  font-size: 0.875rem;
  font-weight: 500;
  opacity: 1;
}
.test-action-btns {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-left: auto;
}
.action-btn {
  min-height: 40px;
  min-width: 96px;
}
.result-card {
  border-radius: 10px;
  background: rgba(var(--v-theme-on-surface), 0.025);
}
.router-reason {
  border-left: 3px solid rgba(var(--v-theme-primary), 0.4);
  padding-left: 10px;
  color: rgba(var(--v-theme-on-surface), 0.82);
}
.reply-box {
  white-space: pre-wrap;
  word-break: break-word;
  padding: 12px 14px;
  border-radius: 8px;
  background: rgb(var(--v-theme-surface));
  border: 1px solid rgba(var(--v-border-color), var(--v-border-opacity));
  line-height: 1.6;
}
.tabular {
  font-variant-numeric: tabular-nums;
}
.test-context {
  display: flex;
  flex-wrap: wrap;
  gap: 12px;
}
.test-context > * {
  flex: 1 1 240px;
}
.test-trace {
  overflow-wrap: anywhere;
}
.tool-call-list {
  list-style: none;
  padding: 0;
}
@media (max-width: 600px) {
  .editor-header {
    padding: 14px 16px;
  }
  .test-body {
    padding: 16px;
  }
  .status-pill,
  .test-action-btns {
    width: 100%;
  }
  .test-action-btns {
    justify-content: flex-end;
  }
}
</style>
