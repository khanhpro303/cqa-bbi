<template>
  <!-- One run, read from top to bottom: who asked, what the agent did, what it said -->
  <div class="sd" :class="{ 'is-fill': fill }" data-testid="session-detail">
    <header class="sd-head">
      <v-btn class="sd-back" icon="mdi-arrow-left" variant="text" size="small" :aria-label="$t('as_back')" :title="$t('as_back')" data-testid="session-back" @click="$emit('back')" />
      <SessionFace :session="session" :photo="requesterPhoto" :group-photo="groupPhoto" :tr="tr" :size="38" />
      <div class="sd-name">
        <h3 class="sd-title" :title="session.title">{{ session.title || source.label }}</h3>
        <div class="sd-sub">
          <span class="sd-state cqa-state" :class="`is-${status.color}`" aria-hidden="true">{{ status.label }}</span>
          <span class="sd-agent">{{ agentName(session) }}</span>
          <span v-if="session.tool_calls">{{ $t('as_tool_count', { n: session.tool_calls }) }}</span>
          <span v-if="session.tool_errors" class="cqa-state is-error">{{ $t('as_tool_error_count', { n: session.tool_errors }) }}</span>
          <span v-if="duration">{{ duration }}</span>
        </div>
      </div>
      <span class="cqa-pill sd-status" :class="[`is-${status.color}`, { 'is-live': session.status === 'running' }]" data-testid="session-status">{{ status.label }}</span>
      <div class="sd-tools">
        <v-btn icon="mdi-refresh" variant="text" size="small" :loading="loading && !pending" :aria-label="$t('as_refresh')" :title="$t('as_refresh')" @click="$emit('refresh')" />
        <v-btn v-if="canReview && reviewable(session)" icon="mdi-creation-outline" variant="text" size="small" color="primary" :aria-label="$t('as_review_one')" :title="$t('as_review_one')" data-testid="session-review" @click="$emit('review')" />
        <v-btn v-if="session.deletable" icon="mdi-delete-outline" variant="text" size="small" :aria-label="$t('as_delete')" :title="$t('as_delete')" data-testid="session-delete" @click="$emit('delete')" />
      </div>
    </header>

    <div class="sd-view">
      <div ref="scroller" class="sd-scroll" :tabindex="fill ? 0 : undefined">
        <div class="sd-column">
          <SessionFacts
            :tenant-id="tenantId"
            :session="session"
            :requester-photo="requesterPhoto"
            :group-photo="groupPhoto"
            :tr="tr"
            :locale="locale"
            @open-agent="(id: string) => $emit('open-agent', id)"
          />

          <!-- What the agent made: opened in the side panel, like a coding agent's artifacts -->
          <section v-if="artifacts.length" class="sd-made" :aria-label="$t('art_section')" data-testid="session-artifacts">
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
          </section>

          <v-alert v-if="session.steps_pruned" type="info" variant="tonal" density="compact" class="mb-3" data-testid="session-steps-pruned">
            {{ $t('as_steps_pruned') }}
          </v-alert>
          <v-skeleton-loader v-if="pending" type="list-item-avatar, paragraph, paragraph" color="transparent" :aria-label="$t('loading')" />
          <SessionTimeline v-else :session="session" :events="events" :requester-photo="requesterPhoto" :tr="tr" :locale="locale" :tenant-id="tenantId" :artifacts="artifacts" />
          <v-alert v-if="session.error" :type="session.status === 'needs_review' ? 'warning' : 'error'" variant="tonal" density="compact" class="mt-3" data-testid="session-error">
            {{ errorLabel(session.error, tr) }}
          </v-alert>
          <div v-if="working && !pending" class="sd-working"><BotWaiting>{{ status.label }}…</BotWaiting></div>
        </div>
      </div>
      <JumpToLatest v-if="fill" :scroller="scroller" :label="$t('as_jump_latest')" />
    </div>

    <SessionDock v-if="!pending" class="sd-dock" :session="session" :events="events" :tr="tr" :acting="acting" @act="(action: SessionAction, note: string) => $emit('act', action, note)" />
  </div>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { getActivePinia } from 'pinia'
import SessionDock from './SessionDock.vue'
import SessionFace from './SessionFace.vue'
import SessionFacts from './SessionFacts.vue'
import SessionTimeline from './SessionTimeline.vue'
import BotWaiting from '../BotWaiting.vue'
import JumpToLatest from '../messages/JumpToLatest.vue'
import { useArtifactPanelStore, type ArtifactRef } from '../../stores/artifactPanel'
import { artifactIcon, artifactOfEvent } from '../artifacts/artifactKinds'
import { useStickToEnd } from './useStickToEnd'
import type { AgentSession, SessionAction, SessionEvent } from './types'
import { agentName, errorLabel, isActive, reviewable, sessionDuration, sourceMeta, statusMeta, type Translator } from './sessionFormat'

const props = defineProps<{
  tenantId: string
  session: AgentSession
  events: SessionEvent[]
  /** For faces the run comes without; see useSessionPhotos. */
  requesterPhoto?: string
  groupPhoto?: string
  tr: Translator
  locale: string
  loading?: boolean
  /** Only what the list knows is here yet; its steps are being read. */
  pending?: boolean
  acting?: string
  canReview?: boolean
  /** It has the height of its parent and scrolls by itself. Without it, the page scrolls. */
  fill?: boolean
}>()
defineEmits<{
  (event: 'act', action: SessionAction, note: string): void
  (event: 'open-agent', id: string): void
  (event: 'refresh'): void
  (event: 'back'): void
  (event: 'delete'): void
  (event: 'review'): void
}>()

const status = computed(() => statusMeta(props.session.status, props.tr))
const source = computed(() => sourceMeta(props.session.source, props.tr))
const duration = computed(() => sessionDuration(props.session))
/** At work, not waiting for a person: that is what the dock is for. */
const working = computed(() => isActive(props.session) && props.session.status !== 'waiting')

// ---------- Artifacts ----------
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
watch(() => [props.session.id, !!props.pending], () => {
  if (!props.pending && panel?.isOpen && !artifacts.value.some(a => a.id === panel.activeId)) panel.close()
}, { immediate: true })
// What a live run makes opens as it is made; an open panel follows the run.
watch(() => [props.session.id, artifacts.value.map(a => a.id).join(','), !!props.pending] as const, ([run, now], before) => {
  if (!panel) return
  // The steps of a run just opened were there before: nothing was made just now.
  const sameRun = before !== undefined && before[0] === run && !before[2]
  const added = sameRun && now.length > before[1].length && now.startsWith(before[1])
  if (added && (isActive(props.session) || panel.isOpen)) {
    openArtifact(artifacts.value[artifacts.value.length - 1])
  } else if (panel.isOpen && artifacts.value.some(a => a.id === panel.activeId)) {
    panel.open(panel.active!, artifacts.value)
  }
})

// ---------- Scrolling ----------
const scroller = ref<HTMLElement | null>(null)
useStickToEnd(
  scroller,
  () => `${props.session.id}${props.pending ? '…' : ''}`,
  () => {
    const last = props.events[props.events.length - 1]
    return [props.events.length, last?.id, last?.status, props.session.status].join('|')
  },
  () => isActive(props.session),
)
</script>

<style scoped>
/* The end of the text keeps clear of the round buttons in the corner (ChatLauncher.vue). */
.sd { --sd-side: 20px; --sd-corner: 52px; display: flex; flex-direction: column; min-inline-size: 0; container: run / inline-size; }
.sd.is-fill { flex: 1 1 0; min-block-size: 0; }
.sd-head { display: flex; flex: none; align-items: center; gap: 12px; min-block-size: 62px; padding: 10px 12px 10px 18px; border-block-end: 1px solid var(--cqa-line); }
/* AgentSessionsPanel shows it where the run takes the place of the list. */
.sd-back { display: none; flex: none; }
.sd-name { flex: 1; min-inline-size: 0; }
.sd-title { display: -webkit-box; margin: 0; overflow: hidden; font-size: 1rem; font-weight: 650; line-height: 1.35; letter-spacing: normal; overflow-wrap: anywhere; -webkit-box-orient: vertical; -webkit-line-clamp: 2; }
.sd-sub { display: flex; gap: 0 12px; overflow: hidden; color: var(--cqa-muted); font-size: 0.7813rem; line-height: 1.5; white-space: nowrap; }
.sd-sub > * { flex: none; }
.sd-sub > .sd-agent { flex: 0 1 auto; min-inline-size: 0; overflow: hidden; text-overflow: ellipsis; }
.sd-status { flex: none; }
.sd-sub > .sd-state { display: none; font-weight: 600; }
.sd-tools { display: flex; flex: none; }
.sd-view { position: relative; }
.is-fill > .sd-view { flex: 1 1 0; min-block-size: 0; }
.is-fill .sd-scroll { block-size: 100%; overflow: hidden auto; overscroll-behavior: contain; }
.sd-scroll:focus-visible { outline: 2px solid rgba(var(--v-theme-primary), 0.5); outline-offset: -2px; }
.sd-column, .sd-dock {
  inline-size: min(100% - var(--sd-side) - var(--sd-corner), 780px);
  margin-inline: max(var(--sd-side), min((100% - 780px) / 2, 100% - 780px - var(--sd-corner))) 0;
}
.sd-column { padding-block: 18px 28px; }
.sd-made { display: flex; flex-wrap: wrap; gap: 8px; margin-block-end: 16px; }
.sd-artifact {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  max-inline-size: 100%;
  min-block-size: 36px;
  padding: 4px 12px;
  border: 1px solid var(--cqa-line);
  border-radius: 10px;
  background: none;
  color: inherit;
  font: inherit;
  font-size: 0.8125rem;
  cursor: pointer;
  transition: border-color 0.15s ease, background-color 0.15s ease;
}
.sd-artifact:hover { border-color: rgba(var(--v-theme-primary), 0.6); background: rgba(var(--v-theme-primary), 0.03); }
.sd-artifact:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: 1px; }
.sd-artifact--open { border-color: rgb(var(--v-theme-primary)); background: rgba(var(--v-theme-primary), 0.06); }
.sd-artifact-name { max-inline-size: 280px; overflow: hidden; font-weight: 500; text-overflow: ellipsis; white-space: nowrap; }
.sd-working { margin-block-start: 10px; color: var(--cqa-muted); font-size: 0.8125rem; }
/* What it waits for stays in sight, whether the run scrolls or the page. */
.sd-dock { position: sticky; inset-block-end: 12px; z-index: 1; flex: none; margin-block-end: 14px; border-radius: 14px; background: rgb(var(--v-theme-surface)); }
/* In a low window it scrolls, so that its buttons can be reached and the run is still seen. */
.is-fill > .sd-dock { flex: 0 1 auto; max-block-size: 72%; overflow-y: auto; }

/* On a phone those buttons are in the top bar. */
@media (max-width: 839.98px) { .sd { --sd-side: 14px; --sd-corner: 14px; } }

@container run (max-width: 560px) {
  .sd-head { gap: 10px; padding-inline: 8px 6px; }
  .sd-tools .v-btn { inline-size: 36px; }
}
/* No room for the pill beside the title: the state goes under it, in words. */
@container run (max-width: 480px) {
  .sd-status { position: absolute; inline-size: 1px; block-size: 1px; overflow: hidden; clip-path: inset(50%); }
  .sd-sub > .sd-state { display: inline; }
}
</style>
