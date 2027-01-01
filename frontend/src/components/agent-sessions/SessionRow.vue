<template>
  <button
    type="button"
    class="sr cqa-glow"
    :class="{ 'is-open': open, 'is-picking': picking, 'is-checked': picking && picked, 'is-locked': picking && !!locked }"
    :aria-current="open ? 'true' : undefined"
    :aria-pressed="picking ? !!picked : undefined"
    :title="picking && locked ? locked : undefined"
    :data-testid="`session-${session.id}`"
    @click="$emit('pick')"
    @pointermove="glow"
  >
    <v-icon v-if="picking" size="20" class="sr-check" :color="picked ? 'primary' : undefined">{{ checkIcon }}</v-icon>
    <SessionFace :session="session" :photo="photo" :group-photo="groupPhoto" :tr="tr" :size="40" />
    <span class="sr-body">
      <span class="sr-line sr-head">
        <span class="sr-title">{{ session.title || sourceMeta(session.source, tr).label }}</span>
        <time class="sr-time" :datetime="session.updated_at">{{ relativeTime(session.updated_at, locale, now) }}</time>
      </span>
      <span class="sr-line sr-who">
        <IdentityAvatar v-if="session.in_group && who" :name="who" :src="session.requester?.avatar || photo" size="18" />
        <span class="sr-name">{{ who || $t('as_no_requester') }}</span>
        <span v-if="session.group?.name" class="sr-group"><v-icon size="13">mdi-account-group-outline</v-icon><span>{{ session.group.name }}</span></span>
      </span>
      <span class="sr-line sr-work">
        <AgentTile :name="agentName(session)" :size="16" />
        <span class="sr-agent">{{ agentName(session) }}</span>
        <span v-for="work in session.works.slice(0, 2)" :key="work.id" class="sr-tag" :class="`text-${workMeta(work, tr).color}`" :title="work.title">
          <v-icon size="12">{{ workMeta(work, tr).icon }}</v-icon>{{ work.code ? `#${work.code}` : workMeta(work, tr).label }}
        </span>
        <span v-if="session.tool_errors" class="sr-tag cqa-state is-error">{{ $t('as_tool_error_count', { n: session.tool_errors }) }}</span>
        <v-icon v-if="quiet" size="15" color="success" class="sr-state" :title="status.label">{{ status.icon }}</v-icon>
        <span v-if="quiet" class="d-sr-only">{{ status.label }}</span>
        <span v-else-if="moving" class="cqa-pill sr-state" :class="[`is-${status.color}`, { 'is-live': session.status === 'running' }]">{{ status.label }}</span>
        <span v-else class="cqa-state sr-state" :class="`is-${status.color}`">{{ status.label }}</span>
      </span>
    </span>
  </button>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import AgentTile from '../agent-tasks/AgentTile.vue'
import IdentityAvatar from '../channels/IdentityAvatar.vue'
import { glow } from '../../utils/glow'
import SessionFace from './SessionFace.vue'
import type { AgentSession } from './types'
import { agentName, isActive, personName, relativeTime, sourceMeta, statusMeta, workMeta, type Translator } from './sessionFormat'

const props = withDefaults(defineProps<{
  session: AgentSession
  tr: Translator
  locale: string
  now: number
  photo?: string
  groupPhoto?: string
  open?: boolean
  /** The rows are being picked, for a review or to delete. */
  picking?: boolean
  picked?: boolean
  /** Why it cannot be picked. */
  locked?: string
}>(), { photo: '', groupPhoto: '', locked: '' })
defineEmits<{ pick: [] }>()

const who = computed(() => personName(props.session.requester))
const status = computed(() => statusMeta(props.session.status, props.tr))
/** It ended well: most do, so it does not need words. */
const quiet = computed(() => status.value.color === 'success')
const moving = computed(() => isActive(props.session) || props.session.status === 'needs_review')
const checkIcon = computed(() => {
  if (props.locked) return 'mdi-checkbox-blank-off-outline'
  return props.picked ? 'mdi-checkbox-marked' : 'mdi-checkbox-blank-outline'
})
</script>

<style scoped>
.sr {
  display: grid;
  grid-template-columns: auto minmax(0, 1fr);
  gap: 12px;
  align-items: center;
  inline-size: 100%;
  padding: 10px 12px 10px 11px;
  border: 0;
  border-radius: 12px;
  background: none;
  color: inherit;
  font: inherit;
  text-align: start;
  cursor: pointer;
}
.sr.is-picking { grid-template-columns: auto auto minmax(0, 1fr); }
.sr:hover { background: var(--cqa-tint); }
.sr.is-open:hover { background: none; }
.sr:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: -2px; }
.sr.is-checked { background: rgba(var(--v-theme-primary), 0.08); }
.sr.is-locked { opacity: 0.5; cursor: not-allowed; }
.sr-body { display: grid; gap: 3px; min-inline-size: 0; }
.sr-line { display: flex; align-items: center; gap: 6px; min-inline-size: 0; }
.sr-head { align-items: baseline; }
/* A name is short: two lines hold all of it, also on a phone. */
.sr-title { display: -webkit-box; flex: 1; min-inline-size: 0; overflow: hidden; font-size: 0.875rem; font-weight: 600; line-height: 1.4; overflow-wrap: anywhere; -webkit-box-orient: vertical; -webkit-line-clamp: 2; }
.sr-time { flex: none; color: var(--cqa-muted); font-size: 0.75rem; }
.sr-who { font-size: 0.8125rem; line-height: 1.4; }
.sr-name { flex: 0 1 auto; min-inline-size: 48px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.sr-group { display: inline-flex; flex: 1 1 0; align-items: center; gap: 4px; min-inline-size: 0; color: var(--cqa-muted); }
.sr-group > span { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.sr-work { min-block-size: 20px; color: var(--cqa-muted); font-size: 0.75rem; }
.sr-agent { flex: 0 1 auto; min-inline-size: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.sr-tag { display: inline-flex; flex: none; align-items: center; gap: 3px; }
.sr-state { flex: none; margin-inline-start: auto; font-weight: 600; }
.sr-state.cqa-pill { min-block-size: 20px; padding: 0 8px; font-size: 0.7188rem; }
</style>
