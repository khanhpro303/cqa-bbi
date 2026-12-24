<template>
  <!-- Work for an agent, written where the page starts instead of in a dialog -->
  <form class="atc" novalidate data-testid="task-composer" @submit.prevent="submit">
    <textarea
      ref="goalField"
      v-model="form.goal"
      class="atc-goal"
      rows="3"
      :placeholder="$t('at_field_goal_hint')"
      :aria-label="$t('at_field_goal')"
      :disabled="saving || disabled"
      data-testid="task-create-goal"
      @keydown.enter="sendKey"
    />
    <v-expand-transition>
      <div v-if="options" class="atc-options">
        <v-textarea v-model="form.expected" :label="$t('at_field_expected')" :placeholder="$t('at_field_expected_hint')" rows="1" auto-grow max-rows="6"
          density="compact" hide-details data-testid="task-create-expected" @keydown.enter="sendKey" />
        <div class="atc-row">
          <v-text-field v-model="form.title" :label="$t('at_field_title')" density="compact" hide-details data-testid="task-create-title" @keydown.enter.prevent="sendKey" />
          <v-text-field v-model.number="form.budget_usd" type="number" min="0" :max="maxBudget" step="0.5" prefix="$" :label="$t('at_field_budget')"
            :hint="$t('at_field_budget_hint', { usd: agentBudget })" persistent-hint density="compact" data-testid="task-create-budget" @keydown.enter.prevent="sendKey" />
        </div>
      </div>
    </v-expand-transition>
    <div class="atc-bar">
      <!-- Who does it: a choice, unless the page has made it -->
      <v-menu v-if="!agentId" location="bottom start" max-height="360">
        <template #activator="{ props: menu }">
          <button v-bind="menu" type="button" class="atc-chip atc-chip--agent" :disabled="!agents.length" :aria-label="`${$t('at_field_agent')}: ${chosen?.name || ''}`" data-testid="task-create-agent">
            <AgentTile :name="chosen?.name" :size="22" />
            <span class="text-truncate">{{ chosen?.name || $t('at_field_agent') }}</span>
            <v-icon size="16">mdi-chevron-down</v-icon>
          </button>
        </template>
        <v-list density="compact" class="atc-menu" rounded="lg" :selected="[form.agent_id]" color="primary">
          <v-list-item v-for="agent in agents" :key="agent.id" :value="agent.id" :title="agent.name" :subtitle="about(agent)" lines="two"
            :data-testid="`task-create-agent-${agent.id}`" @click="form.agent_id = agent.id">
            <template #prepend><AgentTile :name="agent.name" :size="30" class="mr-3" /></template>
          </v-list-item>
        </v-list>
      </v-menu>
      <button type="button" class="atc-chip" :class="{ 'is-set': extras }" :aria-label="$t('at_options')" :aria-expanded="options" data-testid="task-create-options" @click="options = !options">
        <v-icon size="17">mdi-tune-variant</v-icon><span class="atc-label">{{ $t('at_options') }}</span><b v-if="extras">{{ extras }}</b>
      </button>
      <v-spacer />
      <span class="atc-hint"><span v-if="chosen" data-testid="task-create-cap">{{ $t('at_up_to', { usd: formatUSD(Number(form.budget_usd) || agentBudget) }) }}</span><span class="atc-keys"> · {{ $t('at_send_hint', { key: sendKeys }) }}</span></span>
      <button type="submit" class="atc-send" :class="{ 'is-ready': ready }" :disabled="!ready" :aria-label="$t('at_create_submit')" :title="$t('at_create_submit')"
        data-testid="task-create-submit">
        <v-progress-circular v-if="saving" indeterminate size="18" width="2" />
        <v-icon v-else size="20">mdi-arrow-up</v-icon>
      </button>
    </div>
    <v-expand-transition>
      <div v-if="error || tooLong" class="atc-error" role="alert" data-testid="task-create-error">{{ error || $t('at_goal_too_long', { n: form.goal.length, max: GOAL_MAX }) }}</div>
    </v-expand-transition>
  </form>
</template>

<script setup lang="ts">
import { computed, nextTick, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../../api'
import AgentTile from './AgentTile.vue'
import { formatUSD } from './types'
import type { AgentTask, TaskAgent } from './types'

const GOAL_MAX = 8000
const CREATE_ERRORS: Record<string, string> = { ai_agents_off: 'ag_off_error', agent_cannot_run_tasks: 'at_err_agent', agent_task_too_many_open: 'at_err_too_many_open' }

const props = withDefaults(defineProps<{
  tenantId: string
  agents: TaskAgent[]
  // The most a person may set on a task.
  maxBudget?: number
  // The agent the page has chosen; none lets the person choose.
  agentId?: string
  disabled?: boolean
}>(), { maxBudget: 100, agentId: '' })
const emit = defineEmits<{ (event: 'created', task: AgentTask): void, (event: 'failed', text: string): void }>()
const { t } = useI18n()

const form = reactive({ agent_id: '', title: '', goal: '', expected: '', budget_usd: '' as number | '' })
const options = ref(false)
const saving = ref(false)
const error = ref('')
const goalField = ref<HTMLTextAreaElement | null>(null)
const sendKeys = /Mac|iPhone|iPad/.test(navigator.platform || '') ? '⌘ Enter' : 'Ctrl Enter'

const chosen = computed(() => props.agents.find(a => a.id === form.agent_id))
const agentBudget = computed(() => chosen.value?.budget_usd ?? 0)
const extras = computed(() => [form.expected.trim(), form.title.trim(), Number(form.budget_usd)].filter(Boolean).length)
const tooLong = computed(() => form.goal.length > GOAL_MAX)
const ready = computed(() => !props.disabled && !!chosen.value && !!form.goal.trim() && !tooLong.value && (Number(form.budget_usd) || 0) <= props.maxBudget && !saving.value)

function about(agent: TaskAgent): string {
  const text = agent.description || agent.key
  return agent.delegates.length ? `${text} · ${t('at_agent_delegates', { n: agent.delegates.length })}` : text
}

// The chosen agent stays while it takes work; what is written always stays.
watch(() => [props.agentId, props.agents] as const, () => {
  const known = [props.agentId, form.agent_id].find(id => props.agents.some(a => a.id === id))
  form.agent_id = known || props.agents[0]?.id || ''
}, { immediate: true })

// Enter alone gives nothing: a task has several lines, and it costs money.
function sendKey(event: KeyboardEvent) {
  if (!(event.ctrlKey || event.metaKey) || event.isComposing) return
  event.preventDefault()
  void submit()
}

function focus() { void nextTick(() => goalField.value?.focus()) }

// The same work once more, to change before it is given.
function fill(task: AgentTask) {
  if (!props.agentId && props.agents.some(a => a.id === task.agent.id)) form.agent_id = task.agent.id
  Object.assign(form, { title: '', goal: task.goal, expected: task.expected || '', budget_usd: '' })
  error.value = ''
  focus()
}

async function submit() {
  if (!ready.value) return
  saving.value = true
  error.value = ''
  try {
    const { data } = await api.post<{ task: AgentTask }>(`/tenants/${props.tenantId}/agent-tasks`, {
      agent_id: form.agent_id, title: form.title.trim(), goal: form.goal.trim(), expected: form.expected.trim(), budget_usd: Number(form.budget_usd) || 0,
    })
    Object.assign(form, { title: '', goal: '', expected: '', budget_usd: '' })
    options.value = false
    emit('created', data.task)
  } catch (err) {
    const code = (err as { response?: { data?: { error?: string } } })?.response?.data?.error
    error.value = t(CREATE_ERRORS[code || ''] || 'at_err_create')
    emit('failed', error.value)
  } finally {
    saving.value = false
  }
}

defineExpose({ form, options, ready, error, submit, focus, fill })
</script>

<style scoped>
.atc {
  position: relative;
  padding: 14px 14px 10px;
  border: 1px solid rgba(var(--v-theme-on-surface), .14);
  border-radius: 20px;
  background: rgb(var(--v-theme-surface));
  box-shadow: 0 1px 2px rgba(15, 23, 42, .04), 0 16px 40px -24px rgba(15, 23, 42, .28);
  transition: border-color .2s, box-shadow .25s;
}
.atc:focus-within {
  border-color: rgba(var(--v-theme-primary), .55);
  box-shadow: 0 0 0 4px rgba(var(--v-theme-primary), .09), 0 18px 44px -22px rgba(var(--v-theme-primary), .35);
}
/* Grows with the text where the browser can; elsewhere it scrolls. */
.atc-goal {
  display: block;
  width: 100%;
  min-height: 76px;
  max-height: 42vh;
  padding: 2px 6px 8px;
  border: 0;
  outline: 0;
  resize: none;
  field-sizing: content;
  background: none;
  color: inherit;
  font: inherit;
  font-size: .975rem;
  line-height: 1.55;
}
.atc-goal::placeholder { color: rgba(var(--v-theme-on-surface), .45); }
.atc-options { display: grid; gap: 10px; padding: 8px 4px 12px; }
.atc-options :deep(.v-field) { border-radius: 10px; font-size: .875rem; }
.atc-row { display: grid; grid-template-columns: minmax(0, 1fr) 180px; align-items: start; gap: 10px; }
.atc-bar { display: flex; align-items: center; gap: 6px; min-width: 0; }
.atc-chip {
  display: inline-flex;
  align-items: center;
  gap: 7px;
  flex: none;
  height: 34px;
  padding: 0 10px 0 7px;
  border: 1px solid transparent;
  border-radius: 11px;
  background: rgba(var(--v-theme-on-surface), .045);
  color: inherit;
  font: inherit;
  font-size: .8125rem;
  font-weight: 550;
  white-space: nowrap;
  cursor: pointer;
  transition: background-color .15s, transform .15s;
}
.atc-chip--agent { flex: 0 1 auto; min-width: 0; }
.atc-chip:hover:not(:disabled) { background: rgba(var(--v-theme-on-surface), .085); }
.atc-chip:active:not(:disabled) { transform: scale(.97); }
.atc-chip.is-set { color: rgb(var(--v-theme-primary)); }
.atc-chip b { padding: 0 6px; border-radius: 9px; background: rgba(var(--v-theme-primary), .13); font-size: .72rem; line-height: 18px; }
.atc-chip:focus-visible, .atc-send:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: 2px; }
.atc-hint { flex: none; padding-right: 6px; font-size: .75rem; color: var(--cqa-muted); }
.atc-send {
  display: grid;
  place-items: center;
  flex: none;
  width: 36px;
  height: 36px;
  border: 0;
  border-radius: 12px;
  background: rgba(var(--v-theme-on-surface), .09);
  color: rgba(var(--v-theme-on-surface), .4);
  transition: background-color .2s, color .2s, transform .25s cubic-bezier(.3, 1.6, .5, 1), box-shadow .2s;
}
.atc-send.is-ready {
  background: rgb(var(--v-theme-primary));
  color: rgb(var(--v-theme-on-primary));
  box-shadow: 0 8px 18px -8px rgba(var(--v-theme-primary), .8);
  cursor: pointer;
  transform: scale(1.04);
}
.atc-send.is-ready:hover { transform: scale(1.1); }
.atc-send.is-ready:active { transform: scale(.96); }
.atc-error { padding: 8px 6px 2px; font-size: .8125rem; color: rgb(var(--v-theme-error)); }
.atc-menu :deep(.v-list-item-subtitle) { max-width: 380px; }
@media (max-width: 599.98px) {
  .atc-label, .atc-keys { display: none; }
  .atc-row { grid-template-columns: minmax(0, 1fr); }
}
@media (hover: none) { .atc-keys { display: none; } }
@media (prefers-reduced-motion: reduce) { .atc, .atc-chip, .atc-send { transition: none; } }
</style>
