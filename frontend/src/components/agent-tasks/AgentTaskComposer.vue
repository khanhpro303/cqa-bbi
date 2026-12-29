<template>
  <!-- Work for an agent, written where the page starts instead of in a dialog -->
  <form class="atc" novalidate data-testid="task-composer" @submit.prevent="submit">
    <!-- Read-only while it is sent, so that the focus stays -->
    <v-textarea ref="goalField" v-model="form.goal" class="atc-goal" variant="plain" rows="3" auto-grow max-rows="14" hide-details
      :placeholder="$t('at_field_goal_hint')" :aria-label="$t('at_field_goal')" :readonly="form.sending" :disabled="disabled" data-testid="task-create-goal" @keydown.enter="sendKey" />
    <div v-if="form.conversation" class="atc-about" data-testid="task-create-conversation">
      <ChannelAvatar :channel-type="form.conversation.channel_type" size="18" :name="form.conversation.channel_name" />
      <span>{{ $t('at_about', { name: form.conversation.name || $t('at_about_nameless') }) }}</span>
      <v-btn icon="mdi-close" size="x-small" variant="text" :disabled="form.sending" :aria-label="$t('at_about_remove')" :title="$t('at_about_remove')" @click="form.conversation = null" />
    </div>
    <TaskAttachments v-if="allowFiles" :key="written" v-model="form.files" class="atc-files" :disabled="disabled || form.sending" />
    <v-expand-transition>
      <div v-if="options" class="atc-options">
        <v-textarea v-model="form.expected" :label="$t('at_field_expected')" :placeholder="$t('at_field_expected_hint')" rows="1" auto-grow max-rows="6"
          density="compact" hide-details :readonly="form.sending" data-testid="task-create-expected" @keydown.enter="sendKey" />
        <div class="atc-row">
          <v-text-field v-model="form.title" :label="$t('at_field_title')" density="compact" hide-details :readonly="form.sending" data-testid="task-create-title" @keydown.enter.prevent="sendKey" />
          <v-text-field v-model.number="form.budget_usd" type="number" min="0" :max="maxBudget" step="0.5" prefix="$" :label="$t('at_field_budget')"
            :hint="$t('at_field_budget_hint', { usd: agentBudget })" persistent-hint density="compact" :readonly="form.sending" data-testid="task-create-budget" @keydown.enter.prevent="sendKey" />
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
            :data-testid="`task-create-agent-${agent.id}`" @click="pick(agent.id)">
            <template #prepend><AgentTile :name="agent.name" :size="30" class="mr-3" /></template>
          </v-list-item>
        </v-list>
      </v-menu>
      <button type="button" class="atc-chip" :class="{ 'is-set': extras }" :aria-label="$t('at_options')" :aria-expanded="options" data-testid="task-create-options" @click="options = !options">
        <v-icon size="17">mdi-tune-variant</v-icon><span class="atc-label">{{ $t('at_options') }}</span><b v-if="extras">{{ extras }}</b>
      </button>
      <v-spacer />
      <span class="atc-hint"><span v-if="chosen" data-testid="task-create-cap">{{ $t('at_up_to', { usd: formatUSD(Number(form.budget_usd) || agentBudget) }) }}</span><span class="atc-keys"> · {{ $t('at_send_hint', { key: sendKeys }) }}</span></span>
      <v-btn type="submit" color="primary" variant="flat" icon="mdi-arrow-up" size="38" :loading="form.sending" :disabled="!ready" :aria-label="$t('at_create_submit')"
        :title="$t('at_create_submit')" data-testid="task-create-submit" />
    </div>
    <v-expand-transition>
      <div v-if="error || refused" class="atc-error" role="alert" data-testid="task-create-error">{{ error || refused }}</div>
    </v-expand-transition>
  </form>
</template>

<script setup lang="ts">
import { computed, nextTick, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import ChannelAvatar from '../channels/ChannelAvatar.vue'
import AgentTile from './AgentTile.vue'
import TaskAttachments from './TaskAttachments.vue'
import { giveTask, giveTaskError } from './giveTask'
import { emptyDraft, formatUSD } from './types'
import type { AgentTask, TaskAgent, TaskDraft } from './types'

const GOAL_MAX = 8000

const props = withDefaults(defineProps<{
  tenantId: string
  agents: TaskAgent[]
  // The most a person may set on a task.
  maxBudget?: number
  // The agent the page has chosen; none lets the person choose.
  agentId?: string
  disabled?: boolean
  // Held by a page that takes this box away and brings it back.
  draft?: TaskDraft
  // Files may go along: the agents are the person's own assistants.
  allowFiles?: boolean
}>(), { maxBudget: 100, agentId: '' })
const emit = defineEmits<{ (event: 'created', task: AgentTask): void, (event: 'failed', text: string): void }>()
const { t } = useI18n()

const form = props.draft ?? reactive(emptyDraft())
const options = ref(false)
const error = ref('')
// Counts the tasks begun: the files' part starts anew with each.
const written = ref(0)
const goalField = ref<{ focus: () => void } | null>(null)
const sendKeys = /Mac|iPhone|iPad/.test(navigator.platform || '') ? '⌘ Enter' : 'Ctrl Enter'

const chosen = computed(() => props.agents.find(a => a.id === form.agent_id))
const agentBudget = computed(() => chosen.value?.budget_usd ?? 0)
const extras = computed(() => [form.expected.trim(), form.title.trim(), Number(form.budget_usd)].filter(Boolean).length)
const unsent = computed(() => !!form.goal.trim() || extras.value > 0 || form.files.length > 0)
// Why it cannot be sent as it is written.
const refused = computed(() => {
  const budget = Number(form.budget_usd) || 0
  if (form.goal.length > GOAL_MAX) return t('at_goal_too_long', { n: form.goal.length, max: GOAL_MAX })
  return budget < 0 || budget > props.maxBudget ? t('at_err_budget', { usd: props.maxBudget }) : ''
})
const ready = computed(() => !props.disabled && !!chosen.value && !!form.goal.trim() && !refused.value && !form.sending)

function about(agent: TaskAgent): string {
  const text = agent.description || agent.key
  return agent.delegates.length ? `${text} · ${t('at_agent_delegates', { n: agent.delegates.length })}` : text
}

// The chosen agent stays while it takes work; what is written always stays.
watch(() => [props.agentId, props.agents] as const, () => {
  if (!props.agents.length) return // not loaded yet, or none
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

function pick(id: string) {
  form.agent_id = id
  focus()
}

// The same work once more, to change before it is given. The page offers it
// only while the agent takes work.
function fill(task: AgentTask) {
  Object.assign(form, emptyDraft(), { agent_id: task.agent.id, goal: task.goal, expected: task.expected || '', again_of: task.id, conversation: task.conversation || null })
  written.value++
  error.value = ''
  focus()
}

async function submit() {
  if (!ready.value) return
  form.sending = true
  error.value = ''
  try {
    const task = await giveTask(props.tenantId, {
      agent_id: form.agent_id, title: form.title.trim(), goal: form.goal.trim(), expected: form.expected.trim(), budget_usd: Number(form.budget_usd) || 0,
      ...(form.again_of && { again_of: form.again_of }),
      ...(form.conversation && { conversation_id: form.conversation.id }),
    }, props.allowFiles ? form.files : [])
    Object.assign(form, emptyDraft(), { agent_id: form.agent_id })
    written.value++
    options.value = false
    emit('created', task)
  } catch (err) {
    const [key, values] = giveTaskError(err)
    error.value = t(key, values)
    emit('failed', error.value)
  } finally {
    form.sending = false
  }
}

defineExpose({ unsent, sending: computed(() => form.sending), focus, fill })
</script>

<style scoped>
.atc {
  container: atc / inline-size;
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
.atc-goal { padding: 0 6px 8px; }
.atc-goal :deep(.v-field) { font-size: .975rem; }
.atc-goal :deep(textarea) { padding-top: 2px; line-height: 1.55; mask: none; }
.atc-goal :deep(textarea::placeholder) { color: rgb(var(--v-theme-on-surface)); opacity: .62; }
.atc-files { padding: 0 6px 10px; }
.atc-about { display: flex; align-items: center; gap: 8px; min-width: 0; padding: 0 6px 8px; font-size: .8125rem; color: var(--cqa-muted); }
.atc-about span { min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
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
.atc-chip:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: 2px; }
.atc-hint { flex: none; padding-right: 6px; font-size: .75rem; color: var(--cqa-muted); }
.atc-error { padding: 8px 6px 2px; font-size: .8125rem; color: rgb(var(--v-theme-error)); }
.atc-menu :deep(.v-list-item-subtitle) { max-width: 380px; }
@media (max-width: 599.98px) {
  .atc-label { display: none; }
  .atc-row { grid-template-columns: minmax(0, 1fr); }
}
/* The agent's name needs the room more. */
@container atc (max-width: 600px) { .atc-keys { display: none; } }
@container atc (max-width: 300px) { .atc-hint { display: none; } }
@media (hover: none) { .atc-keys { display: none; } }
@media (prefers-reduced-motion: reduce) { .atc, .atc-chip { transition: none; } }
</style>
