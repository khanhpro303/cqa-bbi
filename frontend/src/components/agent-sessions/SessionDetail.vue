<template>
  <div class="sd" data-testid="session-detail">
    <!-- Header: status, source, title, agent line -->
    <header class="sd-head">
      <div class="d-flex align-center flex-wrap ga-2 mb-1">
        <v-btn class="sd-back" variant="text" size="small" prepend-icon="mdi-arrow-left" data-testid="session-back" @click="$emit('back')">
          {{ $t('as_back') }}
        </v-btn>
        <v-chip size="small" variant="tonal" :color="status.color" :prepend-icon="status.icon" data-testid="session-status">
          {{ status.label }}
        </v-chip>
        <v-chip size="small" variant="outlined" :prepend-icon="source.icon">{{ source.label }}</v-chip>
        <span v-if="active" class="sd-live"><span class="sd-pulse" />{{ $t('as_live') }}</span>
        <v-spacer />
        <v-btn icon="mdi-refresh" variant="text" size="small" :loading="loading" :aria-label="$t('as_refresh')" @click="$emit('refresh')" />
        <v-btn
          v-if="canReview && reviewable(session)"
          size="small"
          variant="text"
          color="primary"
          prepend-icon="mdi-creation-outline"
          data-testid="session-review"
          @click="$emit('review')"
        >
          {{ $t('as_review_one') }}
        </v-btn>
        <v-btn
          v-if="session.deletable"
          icon="mdi-delete-outline"
          variant="text"
          size="small"
          color="error"
          :aria-label="$t('as_delete')"
          :title="$t('as_delete')"
          data-testid="session-delete"
          @click="$emit('delete')"
        />
      </div>
      <h3 class="sd-title">{{ session.title || source.label }}</h3>
      <div class="sd-sub">
        <span>{{ agentName }}</span>
        <span v-if="session.runtime">· {{ runtimeLabel(session.runtime) }}</span>
        <span v-if="session.agent.model" class="sd-mono">· {{ session.agent.model }}</span>
        <span>· {{ formatTime(session.started_at, locale) }}</span>
        <span v-if="duration">· {{ duration }}</span>
      </div>
    </header>

    <v-alert v-if="session.error" :type="session.status === 'needs_review' ? 'warning' : 'error'" variant="tonal" density="compact" class="mb-3" data-testid="session-error">
      {{ errorLabel(session.error, tr) }}
    </v-alert>

    <!-- What the agent waits for from a person -->
    <v-card v-if="session.actions?.length" variant="outlined" color="warning" class="sd-ask mb-3" data-testid="session-actions">
      <div class="pa-3">
        <div class="d-flex align-center ga-2 mb-2">
          <v-icon color="warning">mdi-hand-back-right-outline</v-icon>
          <span class="font-weight-bold text-high-emphasis">{{ prompt }}</span>
        </div>
        <div v-if="pendingApproval" class="sd-approval text-high-emphasis mb-2">
          <div><strong>{{ toolLabel(pendingApproval.tool, tr) }}</strong> <code class="sd-mono">{{ pendingApproval.tool }}</code></div>
          <div v-if="pendingApproval.output">{{ $t(pendingApproval.tool === 'browser_navigate' ? 'as_approval_website' : 'as_approval_target') }}: <strong>{{ pendingApproval.output }}</strong></div>
          <div v-if="pendingApproval.text" class="text-truncate">{{ $t('as_approval_at') }}: {{ pendingApproval.text }}</div>
          <pre v-if="approvalArgs" class="sd-pre mt-1">{{ approvalArgs }}</pre>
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
            class="text-high-emphasis"
            :data-testid="`session-action-input-${action.key}`"
          />
        </template>
        <div class="d-flex flex-wrap ga-2">
          <v-btn
            v-for="action in session.actions"
            :key="action.key"
            size="small"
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
      </div>
    </v-card>

    <!-- Context: who asked, from where, for which work -->
    <dl class="sd-facts mb-3" data-testid="session-facts">
      <template v-for="fact in facts" :key="fact.key">
        <dt>{{ fact.label }}</dt>
        <dd :data-testid="`fact-${fact.key}`">
          <template v-if="fact.key === 'works'">
            <div class="d-flex flex-wrap ga-1">
              <v-chip
                v-for="work in session.works"
                :key="work.id"
                size="small"
                variant="tonal"
                :color="workMeta(work, tr).color"
                :prepend-icon="workMeta(work, tr).icon"
                :to="workLink(tenantId, work)"
                :data-testid="`session-work-${work.id}`"
              >
                <span class="sd-chip-text">{{ workMeta(work, tr).label }}<template v-if="work.code"> #{{ work.code }}</template> · {{ work.title }}</span>
              </v-chip>
            </div>
          </template>
          <template v-else-if="fact.key === 'agent'">
            <a v-if="session.agent.id" href="#" class="sd-link" @click.prevent="$emit('open-agent', session.agent.id)">{{ fact.value }}</a>
            <span v-else>{{ fact.value }}</span>
          </template>
          <ChannelLabel v-else-if="fact.key === 'channel'" :channel-id="session.channel?.id" :channel-type="session.source" :name="fact.value" />
          <span v-else-if="fact.key === 'requester'" class="sd-person">
            <IdentityAvatar :name="fact.value" :src="session.requester?.avatar" size="20" />
            {{ fact.value }}
            <v-chip v-if="fact.badge" size="x-small" variant="tonal">{{ fact.badge }}</v-chip>
          </span>
          <template v-else-if="fact.key === 'target'">
            <a :href="session.target?.url" target="_blank" rel="noopener noreferrer" class="sd-link">{{ fact.value }}</a>
          </template>
          <template v-else>
            {{ fact.value }}
            <v-chip v-if="fact.badge" size="x-small" variant="tonal" class="ml-1">{{ fact.badge }}</v-chip>
          </template>
        </dd>
      </template>
    </dl>

    <!-- Plan: a todo list, like a coding agent's checklist -->
    <section v-if="plan.length" class="sd-card mb-3" data-testid="session-plan">
      <div class="d-flex align-center ga-2 mb-2">
        <span class="sd-section">{{ $t('as_plan') }}</span>
        <span class="sd-count">{{ $t('as_plan_progress', progress) }}</span>
      </div>
      <v-progress-linear :model-value="progress.total ? progress.done * 100 / progress.total : 0" color="primary" height="4" rounded class="mb-2" />
      <ul class="sd-todo">
        <li v-for="item in plan" :key="item.key" :class="[`sd-todo-${item.status}`, { 'sd-todo-current': item.current }]">
          <v-icon size="16" :color="statusMeta(item.status, tr).color">{{ todoIcon(item.status, item.current) }}</v-icon>
          <div class="sd-todo-body">
            <div class="sd-todo-title">{{ item.title }}</div>
            <div v-if="todoNote(item)" class="sd-count">{{ todoNote(item) }}</div>
            <pre v-if="item.data !== undefined && item.data !== null" class="sd-pre mt-1" data-testid="session-plan-data">{{ pretty(item.data) }}</pre>
          </div>
        </li>
      </ul>
    </section>

    <!-- What the agent made: opened in the side panel, like a coding agent's artifacts -->
    <section v-if="artifacts.length" class="sd-card mb-3" data-testid="session-artifacts">
      <div class="d-flex align-center ga-2 mb-2">
        <span class="sd-section">{{ $t('art_section') }}</span>
        <span class="sd-count">{{ artifacts.length }}</span>
      </div>
      <div class="sd-artifacts">
        <button
          v-for="a in artifacts"
          :key="a.id"
          type="button"
          class="sd-artifact"
          :class="{ 'sd-artifact--open': openArtifactId === a.id }"
          :data-testid="`session-artifact-${a.id}`"
          @click="openArtifact(a)"
        >
          <v-icon size="18" color="primary">{{ artifactIcon(a) }}</v-icon>
          <span class="sd-artifact-name" :title="a.name">{{ a.name }}</span>
        </button>
      </div>
    </section>

    <!-- Transcript -->
    <section class="sd-card">
      <div class="d-flex align-center ga-2 mb-2">
        <span class="sd-section">{{ $t('as_timeline') }}</span>
        <span v-if="session.tool_calls" class="sd-count">
          {{ $t('as_tool_count', { n: session.tool_calls }) }}<template v-if="session.tool_errors"> · {{ $t('as_tool_error_count', { n: session.tool_errors }) }}</template>
        </span>
      </div>
      <v-alert v-if="session.steps_pruned" type="info" variant="tonal" density="compact" class="mb-2" data-testid="session-steps-pruned">
        {{ $t('as_steps_pruned') }}
      </v-alert>
      <v-progress-linear v-if="loading && !events.length" indeterminate color="primary" class="mb-2" />
      <SessionTimeline :session="session" :events="events" :tr="tr" :locale="locale" :tenant-id="tenantId" :artifacts="artifacts" />
      <div v-if="active" class="sd-working"><span class="sd-spinner">✻</span> {{ status.label }}…</div>
    </section>
  </div>
</template>

<script setup lang="ts">
import { computed, reactive, watch } from 'vue'
import { getActivePinia } from 'pinia'
import SessionTimeline from './SessionTimeline.vue'
import ChannelLabel from '../channels/ChannelLabel.vue'
import IdentityAvatar from '../channels/IdentityAvatar.vue'
import { useArtifactPanelStore, type ArtifactRef } from '../../stores/artifactPanel'
import { artifactIcon, artifactOfEvent } from '../artifacts/artifactKinds'
import type { AgentSession, SessionAction, SessionEvent, SessionPlanItem } from './types'
import {
  errorLabel, formatCost, formatNumber, formatTime, isActive, livePlan, personKind, personName, planProgress, pretty,
  reviewable, runtimeLabel, sessionDuration, sourceMeta, statusMeta, toolLabel, totalTokens, workLink, workMeta,
  type Translator,
} from './sessionFormat'

const props = defineProps<{
  tenantId: string
  session: AgentSession
  events: SessionEvent[]
  tr: Translator
  locale: string
  loading?: boolean
  acting?: string
  canReview?: boolean
}>()
defineEmits<{
  (event: 'act', action: SessionAction, note: string): void
  (event: 'open-agent', id: string): void
  (event: 'refresh'): void
  (event: 'back'): void
  (event: 'delete'): void
  (event: 'review'): void
}>()

const notes = reactive<Record<string, string>>({})
watch(() => props.session.id, () => { for (const key of Object.keys(notes)) delete notes[key] })

// The run's artifacts, oldest first.
const artifacts = computed(() => props.events
  .map(e => artifactOfEvent(e, props.tenantId))
  .filter((a): a is ArtifactRef => a !== null)
  .filter((a, i, all) => all.findIndex(b => b.id === a.id) === i))
// The panel's store, when the app has one (a bare detail renders without).
const panel = getActivePinia() ? useArtifactPanelStore() : null
const openArtifactId = computed(() => panel?.activeId || '')

function openArtifact(a: ArtifactRef) {
  panel?.open(a, artifacts.value)
}

// Another run's artifact does not stay open beside this one.
watch(() => props.session.id, () => {
  if (panel?.isOpen && !artifacts.value.some(a => a.id === panel.activeId)) panel.close()
})
// What a live run makes opens as it is made; an open panel follows the run.
watch(() => [props.session.id, artifacts.value.map(a => a.id).join(',')] as const, ([run, now], before) => {
  if (!panel) return
  const sameRun = before !== undefined && before[0] === run
  const added = sameRun && now.length > before[1].length && now.startsWith(before[1])
  if (added && (isActive(props.session) || panel.isOpen)) {
    openArtifact(artifacts.value[artifacts.value.length - 1])
  } else if (panel.isOpen && artifacts.value.some(a => a.id === panel.activeId)) {
    panel.open(panel.active!, artifacts.value)
  }
})

const status = computed(() => statusMeta(props.session.status, props.tr))
const source = computed(() => sourceMeta(props.session.source, props.tr))
const active = computed(() => isActive(props.session))
const duration = computed(() => sessionDuration(props.session))
const agentName = computed(() => props.session.agent.name || props.session.agent.key || props.session.agent.id || '—')
const plan = computed(() => livePlan(props.session.plan))
const progress = computed(() => planProgress(props.session.plan))
const prompt = computed(() => {
  const key = `as_action_prompt_${props.session.status}`
  return props.tr.te(key) ? props.tr.t(key) : status.value.label
})
// The approval the buttons decide: the last request that carries its call.
const pendingApproval = computed(() => {
  if (props.session.status !== 'waiting') return undefined
  return [...props.events].reverse().find(e => e.kind === 'approval' && e.input !== undefined && e.input !== null)
})
const approvalArgs = computed(() => pretty(pendingApproval.value?.input))

interface Fact { key: string, label: string, value: string, badge?: string }
const facts = computed<Fact[]>(() => {
  const s = props.session
  const t = props.tr.t
  const tokens = totalTokens(s)
  const rows: Fact[] = [
    { key: 'requester', label: t('as_ctx_requester'), value: personName(s.requester), badge: personKind(s.requester, props.tr) },
    { key: 'group', label: t('as_ctx_group'), value: s.group?.name || s.group?.id || '' },
    { key: 'channel', label: t('as_ctx_channel'), value: s.channel?.name || s.channel?.id || '' },
    { key: 'customer', label: t('as_ctx_customer'), value: s.customer_code || '' },
    { key: 'works', label: t('as_ctx_works'), value: s.works?.length ? String(s.works.length) : '' },
    { key: 'target', label: t('as_ctx_target'), value: s.target?.url || '' },
    { key: 'agent', label: t('as_ctx_agent'), value: [agentName.value, runtimeLabel(s.runtime)].filter(Boolean).join(' · ') },
    { key: 'setup', label: t('as_ctx_setup'), value: s.agent.setup?.slice(0, 8) || '' },
    { key: 'usage', label: t('as_ctx_usage'), value: tokens ? formatNumber(tokens, props.locale) : '' },
    { key: 'cost', label: t('as_ctx_cost'), value: formatCost(s.usage?.cost_usd) },
  ]
  return rows.filter(row => row.value)
})

function todoNote(item: SessionPlanItem): string {
  return [
    item.detail || '',
    item.attempts ? props.tr.t('as_attempts', { n: item.attempts }) : '',
    item.tool_calls ? props.tr.t('as_calls', { n: item.tool_calls }) : '',
  ].filter(Boolean).join(' · ')
}

function todoIcon(status: string, current?: boolean): string {
  if (current || status === 'in_progress' || status === 'running') return 'mdi-checkbox-blank-circle'
  if (status === 'succeeded' || status === 'reviewed') return 'mdi-checkbox-marked-circle-outline'
  if (status === 'failed') return 'mdi-close-circle-outline'
  if (status === 'needs_review') return 'mdi-alert-circle-outline'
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
  const value = notes[action.key]?.trim() || ''
  return !!value && value.length <= action.input.max
}
</script>

<style scoped>
.sd { display: flex; flex-direction: column; }
.sd-head { margin-bottom: 12px; }
.sd-back { display: none; }
.sd-title {
  font-size: 17px;
  font-weight: 600;
  line-height: 1.4;
  overflow-wrap: anywhere;
  margin: 2px 0 2px;
}
.sd-sub {
  display: flex;
  flex-wrap: wrap;
  gap: 0 6px;
  font-size: 12.5px;
  color: rgba(var(--v-theme-on-surface), var(--v-medium-emphasis-opacity));
}
.sd-mono, .sd-pre { font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; }
.sd-live {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-size: 12px;
  color: rgb(var(--v-theme-info));
}
.sd-pulse {
  width: 8px;
  height: 8px;
  border-radius: 50%;
  background: rgb(var(--v-theme-info));
  animation: sd-pulse 1.4s ease-in-out infinite;
}
@keyframes sd-pulse { 0%, 100% { opacity: 1 } 50% { opacity: .25 } }
.sd-facts {
  display: grid;
  grid-template-columns: max-content minmax(0, 1fr);
  gap: 6px 16px;
  margin: 0;
  font-size: 13px;
}
.sd-facts dt { color: rgba(var(--v-theme-on-surface), var(--v-medium-emphasis-opacity)); white-space: nowrap; }
.sd-facts dd { margin: 0; min-width: 0; overflow-wrap: anywhere; }
.sd-link { color: rgb(var(--v-theme-primary)); text-decoration: none; }
.sd-person { display: inline-flex; align-items: center; gap: 6px; min-width: 0; }
.sd-link:hover { text-decoration: underline; }
.sd-chip-text { max-width: 320px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.sd-card {
  padding: 12px 14px;
  border-radius: 12px;
  border: 1px solid rgba(var(--v-theme-on-surface), 0.1);
}
.sd-section { font-size: 13px; font-weight: 700; letter-spacing: .01em; }
.sd-count { font-size: 12px; color: rgba(var(--v-theme-on-surface), var(--v-medium-emphasis-opacity)); }
.sd-todo { list-style: none; margin: 0; padding: 0; display: flex; flex-direction: column; gap: 6px; }
.sd-todo li { display: flex; gap: 8px; align-items: flex-start; font-size: 13.5px; }
.sd-todo li .v-icon { margin-top: 2px; }
.sd-todo-body { min-width: 0; flex: 1; }
.sd-todo-title { overflow-wrap: anywhere; }
.sd-todo-succeeded .sd-todo-title, .sd-todo-reviewed .sd-todo-title {
  color: rgba(var(--v-theme-on-surface), var(--v-medium-emphasis-opacity));
  text-decoration: line-through;
}
.sd-todo-current .sd-todo-title { font-weight: 600; color: rgb(var(--v-theme-info)); }
.sd-pre {
  max-height: 200px;
  overflow: auto;
  margin: 0;
  padding: 6px 8px;
  border-radius: 6px;
  font-size: 12px;
  background: rgba(var(--v-theme-on-surface), 0.05);
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}
.sd-artifacts { display: flex; flex-wrap: wrap; gap: 8px; }
.sd-artifact {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  max-width: 100%;
  padding: 6px 12px;
  border-radius: 8px;
  border: 1px solid rgba(var(--v-theme-on-surface), 0.14);
  font-size: 13px;
  cursor: pointer;
  transition: border-color .15s, background-color .15s;
}
.sd-artifact:hover, .sd-artifact:focus-visible { border-color: rgba(var(--v-theme-primary), 0.6); background: rgba(var(--v-theme-primary), 0.03); }
.sd-artifact--open { border-color: rgb(var(--v-theme-primary)); background: rgba(var(--v-theme-primary), 0.06); }
.sd-artifact-name { white-space: nowrap; overflow: hidden; text-overflow: ellipsis; max-width: 280px; font-weight: 500; }
.sd-approval { font-size: 13px; display: flex; flex-direction: column; gap: 2px; }
.sd-working {
  margin-top: 6px;
  font-size: 13px;
  color: rgba(var(--v-theme-on-surface), var(--v-medium-emphasis-opacity));
}
.sd-spinner { display: inline-block; color: rgb(var(--v-theme-info)); animation: sd-spin 2.4s linear infinite; }
@keyframes sd-spin { to { transform: rotate(360deg) } }
@container (max-width: 880px) {
  .sd-back { display: inline-flex; }
}
</style>
