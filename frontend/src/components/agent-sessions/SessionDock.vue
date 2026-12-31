<template>
  <!-- At the foot of a run, always in sight: how far its plan is, and what it
       waits for from a person. Nothing to say, no dock. -->
  <div v-if="plan.length || session.actions?.length" class="dock" data-testid="session-dock">
    <section v-if="plan.length" class="dock-plan" data-testid="session-plan">
      <button type="button" class="dock-plan-head" :aria-expanded="planOpen" @click="planOpen = !planOpen">
        <v-progress-circular :model-value="progress.total ? progress.done * 100 / progress.total : 0" color="primary" size="18" width="3" aria-hidden="true" />
        <strong>{{ $t('as_plan') }}</strong>
        <span class="dock-count">{{ $t('as_plan_progress', progress) }}</span>
        <span class="dock-now">{{ atWork?.title }}</span>
        <v-icon size="18" class="dock-chevron" :class="{ 'is-open': planOpen }">mdi-chevron-up</v-icon>
      </button>
      <SmoothFold :open="planOpen" keep>
        <ul class="dock-steps">
          <li v-for="item in plan" :key="item.key" :class="{ 'is-done': isDone(item), 'is-current': item.current }">
            <v-icon size="16" :color="statusMeta(item.status, tr).color">{{ stepIcon(item) }}</v-icon>
            <div class="dock-step">
              <div class="dock-step-title">{{ item.title }}</div>
              <div v-if="stepNote(item)" class="dock-count">{{ stepNote(item) }}</div>
              <pre v-if="item.data !== undefined && item.data !== null" class="dock-pre" data-testid="session-plan-data">{{ pretty(item.data) }}</pre>
            </div>
          </li>
        </ul>
      </SmoothFold>
    </section>

    <Transition name="ask">
      <section v-if="session.actions?.length" class="cqa-ask dock-ask" data-testid="session-actions">
        <header class="dock-ask-head">
          <span class="cqa-pill is-warning">{{ status.label }}</span>
          <strong>{{ prompt }}</strong>
        </header>
        <div v-if="approval" class="dock-approval">
          <div><strong>{{ toolLabel(approval.tool, tr) }}</strong> <code class="dock-code">{{ approval.tool }}</code></div>
          <div v-if="approval.output">{{ $t(approval.tool === 'browser_navigate' ? 'as_approval_website' : 'as_approval_target') }}: <strong>{{ approval.output }}</strong></div>
          <div v-if="approval.text" class="text-truncate" :title="approval.text">{{ $t('as_approval_at') }}: {{ approval.text }}</div>
          <pre v-if="approvalArgs" class="dock-pre">{{ approvalArgs }}</pre>
        </div>
        <template v-for="action in session.actions" :key="`input-${action.key}`">
          <v-textarea
            v-if="action.input"
            v-model="notes[action.key]"
            :label="$t('as_action_note')"
            :maxlength="action.input.max"
            :counter="action.input.max"
            rows="2"
            density="compact"
            variant="outlined"
            :data-testid="`session-action-input-${action.key}`"
          />
        </template>
        <div class="dock-buttons">
          <v-btn
            v-for="action in session.actions"
            :key="action.key"
            class="text-none"
            :color="actionColor(action.style)"
            :variant="action.style === 'danger' ? 'outlined' : 'flat'"
            :loading="acting === action.key"
            :disabled="!!acting || !inputReady(action)"
            :data-testid="`session-action-${action.key}`"
            @click="$emit('act', action, notes[action.key]?.trim() || '')"
          >
            {{ actionLabel(action.key) }}
          </v-btn>
        </div>
      </section>
    </Transition>
  </div>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import SmoothFold from './SmoothFold.vue'
import type { AgentSession, SessionAction, SessionEvent, SessionPlanItem } from './types'
import { livePlan, planProgress, pretty, statusMeta, toolLabel, type Translator } from './sessionFormat'

const props = defineProps<{
  session: AgentSession
  events: SessionEvent[]
  tr: Translator
  acting?: string
}>()
defineEmits<{ act: [action: SessionAction, note: string] }>()

const notes = ref<Record<string, string>>({})
const planOpen = ref(false)
watch(() => props.session.id, () => {
  notes.value = {}
  planOpen.value = false
})

const status = computed(() => statusMeta(props.session.status, props.tr))
const plan = computed(() => livePlan(props.session.plan))
const progress = computed(() => planProgress(props.session.plan))
const atWork = computed(() => plan.value.find(item => item.current))
const prompt = computed(() => {
  const key = `as_action_prompt_${props.session.status}`
  return props.tr.te(key) ? props.tr.t(key) : status.value.label
})
// The approval the buttons decide: the last request that carries its call.
const approval = computed(() => {
  if (props.session.status !== 'waiting') return undefined
  return [...props.events].reverse().find(event => event.kind === 'approval' && event.input !== undefined && event.input !== null)
})
const approvalArgs = computed(() => pretty(approval.value?.input))

function isDone(item: SessionPlanItem): boolean {
  return item.status === 'succeeded' || item.status === 'reviewed'
}

function stepNote(item: SessionPlanItem): string {
  return [
    item.detail || '',
    item.attempts ? props.tr.t('as_attempts', { n: item.attempts }) : '',
    item.tool_calls ? props.tr.t('as_calls', { n: item.tool_calls }) : '',
  ].filter(Boolean).join(', ')
}

function stepIcon(item: SessionPlanItem): string {
  if (item.current || item.status === 'in_progress' || item.status === 'running') return 'mdi-checkbox-blank-circle'
  if (isDone(item)) return 'mdi-checkbox-marked-circle-outline'
  if (item.status === 'failed') return 'mdi-close-circle-outline'
  if (item.status === 'needs_review') return 'mdi-alert-circle-outline'
  return 'mdi-checkbox-blank-circle-outline'
}

function actionColor(style?: string): string {
  return style === 'danger' ? 'error' : style === 'warning' ? 'warning' : 'primary'
}

function actionLabel(key: string): string {
  const id = `as_action_${key}`
  return props.tr.te(id) ? props.tr.t(id) : key
}

function inputReady(action: SessionAction): boolean {
  if (!action.input?.required) return true
  const value = notes.value[action.key]?.trim() || ''
  return !!value && value.length <= action.input.max
}
</script>

<style scoped>
/* Without max-content rows a low window would squeeze the question to nothing instead of scrolling to it. */
.dock { display: grid; grid-auto-rows: max-content; gap: 10px; }
.dock-plan { border: 1px solid var(--cqa-line); border-radius: 14px; background: rgb(var(--v-theme-surface)); }
.dock-plan-head {
  display: flex;
  align-items: center;
  gap: 8px;
  inline-size: 100%;
  min-block-size: 42px;
  padding: 0 14px;
  border: 0;
  border-radius: inherit;
  background: none;
  color: inherit;
  font: inherit;
  font-size: 0.8438rem;
  text-align: start;
  cursor: pointer;
}
.dock-plan-head:hover { background: var(--cqa-tint); }
.dock-plan-head:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: -2px; }
.dock-plan-head strong { flex: none; font-weight: 600; }
.dock-count { flex: none; color: var(--cqa-muted); font-size: 0.75rem; }
.dock-now { flex: 1; min-inline-size: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.dock-chevron { flex: none; color: var(--cqa-muted); transition: rotate 0.2s ease; }
.dock-chevron.is-open { rotate: 180deg; }
.dock-steps { display: grid; gap: 8px; max-block-size: min(38dvh, 320px); margin: 0; padding: 4px 14px 14px; overflow-y: auto; list-style: none; }
.dock-steps li { display: flex; align-items: flex-start; gap: 8px; font-size: 0.8438rem; }
.dock-steps .v-icon { margin-block-start: 2px; }
.dock-step { flex: 1; min-inline-size: 0; }
.dock-step-title { overflow-wrap: anywhere; }
.is-done .dock-step-title { color: var(--cqa-muted); text-decoration: line-through; }
.is-current .dock-step-title { color: color-mix(in srgb, rgb(var(--v-theme-info)) 70%, rgb(var(--v-theme-on-surface))); font-weight: 600; }
.dock-ask { max-block-size: min(56dvh, 520px); overflow-y: auto; }
.dock-ask-head { display: flex; flex-wrap: wrap; align-items: center; gap: 6px 10px; margin-block-end: 8px; font-size: 0.9063rem; }
.dock-approval { display: grid; gap: 4px; margin-block-end: 12px; font-size: 0.8438rem; }
.dock-buttons { display: flex; flex-wrap: wrap; gap: 8px; }
.dock-code, .dock-pre { font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; font-size: 0.75rem; }
.dock-pre {
  max-block-size: 180px;
  margin: 4px 0 0;
  padding: 6px 8px;
  border-radius: 8px;
  background: rgba(var(--v-theme-on-surface), 0.05);
  overflow: auto;
  overflow-wrap: anywhere;
  white-space: pre-wrap;
}
.ask-enter-active { transition: opacity 0.25s ease, transform 0.35s cubic-bezier(0.2, 0.8, 0.2, 1); }
.ask-leave-active { transition: opacity 0.15s ease; }
.ask-enter-from { opacity: 0; transform: translateY(12px); }
.ask-leave-to { opacity: 0; }
@media (pointer: coarse) {
  .dock-plan-head { min-block-size: 48px; }
  .dock-buttons .v-btn { min-block-size: 44px; }
}
@media (prefers-reduced-motion: reduce) { .dock-chevron, .ask-enter-active, .ask-leave-active { transition: none; } }
</style>
