<!-- Writing to a team of agents, to see which one answers, why, and with which tools. -->
<template>
  <div class="team-test">
    <details class="test-config" name="team-test" :open="!team || undefined">
      <summary><v-icon size="18" aria-hidden="true">mdi-tune-variant</v-icon><span>{{ summary }}</span><v-icon size="18" class="test-config__fold" aria-hidden="true">mdi-chevron-down</v-icon></summary>
      <div class="test-config__body">
        <v-select v-model="teamId" :items="teamItems" :label="t('tc_team')" :loading="teamsLoading" :no-data-text="t('tc_team_none')"
          density="compact" variant="outlined" hide-details="auto" data-testid="test-team" />
        <v-btn-toggle v-model="audience" mandatory density="compact" variant="outlined" divided color="primary" :aria-label="t('tc_sender')" data-testid="test-audience">
          <v-btn value="customer" size="small" class="text-none" prepend-icon="mdi-account-group-outline">{{ t('ag_sender_customer') }}</v-btn>
          <v-btn value="staff" size="small" class="text-none" prepend-icon="mdi-badge-account-outline" :disabled="!store.isManager">{{ t('ag_sender_staff') }}</v-btn>
        </v-btn-toggle>
        <v-select v-model="currentAgent" :items="currentItems" :label="t('ag_test_current')" density="compact" variant="outlined" hide-details data-testid="test-current" />
        <v-switch v-model="reply" :label="t('ag_test_reply')" color="primary" density="compact" hide-details inset data-testid="test-reply" />
        <template v-if="reply">
          <p>{{ t(selectedContext ? 'ag_test_erp_hint' : 'ag_test_reply_hint') }}</p>
          <template v-if="showERPContext">
            <div class="test-config__named">
            <ChannelAvatar channel-type="zalo_oa" size="24" aria-hidden="true" />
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
              density="compact"
              :label="t('ag_test_context_label')"
              :placeholder="t('ag_test_context_placeholder')"
              :loading="contextsLoading"
              :no-data-text="t('ag_test_context_empty')"
              :error-messages="contextsError ? [t('ag_test_context_load_failed')] : []"
              hide-details="auto"
              data-testid="test-context"
              @update:model-value="chooseContext"
            />
            </div>
            <v-select
              v-if="(selectedContext?.customer_codes?.length ?? 0) > 1"
              :model-value="customerCode"
              :items="selectedContext?.customer_codes"
              :label="t('ag_test_context_code')"
              variant="outlined"
              density="compact"
              hide-details="auto"
              data-testid="test-context-code"
              @update:model-value="chooseCustomerCode"
            />
          </template>
          <v-switch v-if="canUseBudgetFeedback" v-model="budgetFeedback" :label="t('ag_test_budget_feedback')" :disabled="running" color="primary" density="compact" hide-details inset data-testid="test-budget-feedback" />
        </template>
        <p>{{ t('ag_test_intro') }}</p>
      </div>
    </details>

    <v-alert v-if="teamsFailed" type="error" variant="tonal" density="compact" role="alert" class="ma-3" data-testid="test-teams-failed">
      {{ t('ag_load_failed') }}
      <template #append><v-btn size="small" variant="text" class="text-none" @click="loadTeams">{{ t('retry') }}</v-btn></template>
    </v-alert>

    <TestPhone
      ref="phone" v-model="message" testid="test" :platform="skin" :title="team?.name || t('tc_mode_team')" :bot-name="result?.agent?.name" :subtitle="t('tc_online')" :lines="lines"
      :typing="running" :busy="running || contextNeedsCode" :closed="!team || missed" :error="error" :hint="contextNeedsCode ? t('ag_test_context_code') : ''"
      :placeholder="t(skin === 'messenger' ? 'tc_write_messenger' : 'tc_write_zalo', { name: team?.name || '' })" @send="run"
    >
      <template #head>
        <v-btn icon="mdi-restart" variant="text" size="small" :disabled="!lines.length && !currentAgent" :aria-label="t('ag_test_restart')" :title="t('ag_test_restart')" data-testid="test-restart" @click="restart(); phone?.focus?.()" />
      </template>
      <template #empty><p class="team-empty">{{ t(team ? 'tc_team_start' : 'tc_team_pick') }}</p></template>
      <template #default>
        <details v-if="result && !result.silent" name="team-test" class="test-config team-last" data-testid="test-last">
          <summary><v-icon size="18" aria-hidden="true">mdi-timeline-text-outline</v-icon><span>{{ t('tc_last_turn', { name: result.agent?.name || '—' }) }}</span><v-icon size="18" class="test-config__fold" aria-hidden="true">mdi-chevron-down</v-icon></summary>
          <div class="team-last__body"><TeamTurn :result="result" :reason-text="reasonText" /></div>
        </details>
      </template>
    </TestPhone>
  </div>
</template>

<script setup lang="ts">
import { computed, ref, useTemplateRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../../api'
import { useTestChatStore, type TestSkin } from '../../stores/testChat'
import type { Team } from '../ai-agents/types'
import ChannelAvatar from '../channels/ChannelAvatar.vue'
import TeamTurn from './TeamTurn.vue'
import TestPhone from './TestPhone.vue'
import type { ConsoleResult } from './teamResult'
import { testLine, type TestLine } from './types'

interface ERPContext {
  type: 'customer' | 'group'
  id: string
  name: string
  customer_codes?: string[]
}
interface ERPContextItem extends ERPContext { title: string, key: string }

const props = defineProps<{ tenantId: string, skin: TestSkin }>()
const { t, te } = useI18n()
const store = useTestChatStore()
const phone = useTemplateRef('phone')

// ---------- The team ----------
const teams = ref<Team[]>([])
const teamsLoading = ref(false)
const teamsFailed = ref(false)
const teamId = ref('')
const team = computed(() => teams.value.find(({ id }) => id === teamId.value))
const teamItems = computed(() => teams.value.map(({ id, name, is_active }) => ({ title: is_active ? name : `${name} (${t('ag_inactive').toLowerCase()})`, value: id })))
/** The team a page asked for did not load: what is written would go to another one. */
const missed = computed(() => teamsFailed.value && !!store.teamId && store.teamId !== teamId.value)
let teamsSeq = 0
async function loadTeams() {
  const seq = ++teamsSeq
  const wanted = store.teamId
  teamsLoading.value = true
  teamsFailed.value = false
  try {
    const { data } = await api.get<{ teams?: Team[] }>(`/tenants/${props.tenantId}/ai-teams`)
    if (seq !== teamsSeq) return
    // A Sales team is tried with a mission, in the Sales tab.
    teams.value = (data.teams || []).filter(({ kind, members }) => kind !== 'sales' && members?.length)
  } catch {
    if (seq === teamsSeq) teamsFailed.value = true
  } finally {
    if (seq === teamsSeq) teamsLoading.value = false
  }
  if (seq !== teamsSeq) return
  const has = (id: string) => teams.value.some(({ id: other }) => other === id)
  if (!teamsFailed.value || has(wanted)) store.teamId = ''
  if (has(wanted)) {
    teamId.value = wanted
    // Asked for by a page: a new test, of the team as it is now.
    restart()
  } else if (!has(teamId.value)) teamId.value = (teams.value.find(({ is_default }) => is_default) ?? teams.value[0])?.id ?? ''
  // The agent this chat is with may have left the team meanwhile.
  if (currentAgent.value && !eligibleAgents.value.some(({ key }) => key === currentAgent.value)) restart()
}
watch(() => store.asked, loadTeams, { immediate: true })

// ---------- Who writes ----------
const audience = ref<'customer' | 'staff'>('customer')
const currentAgent = ref('')
const message = ref('')
const reply = ref(false)
const budgetFeedback = ref(false)
const running = ref(false)
const error = ref('')
const lines = ref<TestLine[]>([])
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
  const memberships = team.value?.memberships || []
  const enabled = new Set(memberships.filter(m => m.enabled).map(m => m.agent_id))
  return (team.value?.members || []).filter(a => (!memberships.length || enabled.has(a.id)) && serves(a, audience.value))
})

const currentItems = computed(() => [
  { title: t('ag_test_current_none'), value: '' },
  ...eligibleAgents.value.map(a => ({ title: a.name, value: a.key })),
])
const canUseBudgetFeedback = computed(() => eligibleAgents.value.some(a => a.runtime === 'native' && a.tools?.includes('search_knowledge')))
const showERPContext = computed(() => store.isManager && reply.value && audience.value === 'customer')
const contextNeedsCode = computed(() => showERPContext.value && (selectedContext.value?.customer_codes?.length ?? 0) > 1 && !customerCode.value)
const summary = computed(() => [team.value?.name || t('tc_team_pick'), t(`ag_sender_${audience.value}`), selectedContext.value?.name].filter(Boolean).join(' · '))

function restart() {
  conversationVersion++
  running.value = false
  currentAgent.value = ''
  sessionId.value = ''
  result.value = null
  lines.value = []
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

watch(teamId, () => {
  clearContext()
  restart()
  message.value = ''
  audience.value = 'customer'
  budgetFeedback.value = false
})
watch(audience, () => {
  clearContext()
  restart()
  budgetFeedback.value = false
})
watch(() => store.isManager, manager => { if (!manager) audience.value = 'customer' })
watch(showERPContext, (enabled) => {
  if (enabled || !selectedContext.value) return
  clearContext()
  restart()
})

watch([showERPContext, contextSearch], ([enabled, search], _, onCleanup) => {
  contextsError.value = false
  contextItems.value = []
  if (!enabled) return

  const query = search === selectedContext.value?.title ? '' : search?.trim() || ''
  const request = new AbortController()
  contextsLoading.value = true
  const timer = setTimeout(async () => {
    try {
      const { data } = await api.get<{ items: ERPContext[] }>(`/tenants/${props.tenantId}/ai-agents/test-contexts`, {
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

// ---------- The chat ----------
function reasonText(reason?: string) {
  const key = `ag_test_reason_${reason}`
  return reason && te(key) ? t(key) : reason || ''
}
/** What came back, as the chat shows it: the answer, or only who would have given it. */
function show(data: ConsoleResult) {
  result.value = data
  const name = data.agent?.name || ''
  const chosen = [name, reasonText(data.reason)].filter(Boolean).join(' · ')
  if (data.silent) lines.value.push(testLine('system', t(`ag_silent_warning_${audience.value}`)))
  else if (data.reply !== undefined) lines.value.push(testLine('bot', data.reply || t('ag_test_empty_reply'), { label: chosen, name }))
  else lines.value.push(testLine('system', `${t('ag_test_answered_by')} ${chosen}`))
}

async function run() {
  const text = message.value.trim()
  if (!text || !team.value || running.value || contextNeedsCode.value) return
  const version = conversationVersion
  const context = showERPContext.value && selectedContext.value
  running.value = true
  error.value = ''
  message.value = ''
  lines.value.push(testLine('me', text))
  try {
    const { data } = await api.post<ConsoleResult>(`/tenants/${props.tenantId}/ai-agents/test`, {
      team_id: team.value.id,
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
    show(data)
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
    if (resp?.routing) show({ ...resp.routing, reply: undefined })
    else lines.value.pop()
    // Unanswered: it goes back to the box, before anything written since.
    message.value = [text, message.value].filter(Boolean).join('\n')
  } finally {
    if (version === conversationVersion) running.value = false
  }
}

defineExpose({ run, result, lines, currentAgent, audience, message, reply, teamId })
</script>

<style scoped>
.team-test { display: flex; flex: 1 1 0; flex-direction: column; min-height: 0; }
.team-empty { max-width: 300px; margin: 0; font-size: 0.875rem; line-height: 1.5; text-align: center; }
.team-last { border-top: 1px solid var(--cqa-line); border-bottom: 0; }
.team-last__body { padding: 4px 16px 14px; }
@media (max-width: 380px) {
  .team-test :deep(.v-btn-toggle) { width: 100%; }
  .team-test :deep(.v-btn-toggle .v-btn) { flex: 1 1 auto; min-width: 0; padding-inline: 6px; letter-spacing: 0; }
  .team-test :deep(.v-btn-toggle .v-btn__prepend) { display: none; }
}
</style>
<style src="./config.css"></style>
