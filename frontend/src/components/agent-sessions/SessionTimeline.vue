<template>
  <div class="tl" data-testid="session-timeline">
    <div v-if="!blocks.length" class="tl-empty">{{ $t('as_timeline_empty') }}</div>
    <TransitionGroup :key="session.id" name="tl" tag="div" class="tl-rows">
      <div v-for="(block, i) in blocks" :key="block.key" :class="{ 'tl-again': i > 0 && isRequest(block) }">
        <SessionRequest v-if="block.type === 'event' && isRequest(block)" :event="block.event" :session="session" :photo="requesterPhoto" :locale="locale" />
        <template v-else>
          <!-- Who answers, once for each request -->
          <div v-if="i === 0 || isRequest(blocks[i - 1])" class="tl-agent" data-testid="tl-agent">
            <AgentTile :name="agentName(session)" :size="28" :status="tileStatus(session.status)" />
            <span class="tl-agent-name">{{ agentName(session) }}</span>
            <span v-if="session.agent.model" class="tl-agent-model">{{ session.agent.model }}</span>
          </div>
          <section v-if="block.type === 'step'" class="tl-step" :class="{ 'tl-step-current': block.item?.current }" :data-testid="`tl-step-${block.events[0].step}`">
            <header class="tl-step-head">
              <v-icon size="16" :color="stepMeta(block).color">{{ stepMeta(block).icon }}</v-icon>
              <span class="tl-step-number">{{ $t('as_step', { n: block.number }) }}</span>
              <span class="tl-step-title">{{ block.item?.title || '' }}</span>
              <span v-if="block.item?.status === 'superseded'" class="tl-step-note">{{ $t('as_step_old') }}</span>
            </header>
            <div class="tl-step-body">
              <template v-for="row in block.blocks" :key="row.key">
                <SessionWork v-if="row.type === 'work'" :events="row.events" :tr="tr" :live="isNewest(row)">
                  <SessionEventRow v-for="event in row.events" :key="event.id" :event="event" v-bind="rowProps" nested />
                </SessionWork>
                <SessionEventRow v-else :event="row.event" v-bind="rowProps" nested />
              </template>
            </div>
          </section>
          <SessionWork v-else-if="block.type === 'work'" :events="block.events" :tr="tr" :live="isNewest(block)">
            <SessionEventRow v-for="event in block.events" :key="event.id" :event="event" v-bind="rowProps" />
          </SessionWork>
          <SessionEventRow v-else :event="block.event" v-bind="rowProps" />
        </template>
      </div>
    </TransitionGroup>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import AgentTile from '../agent-tasks/AgentTile.vue'
import SessionEventRow from './SessionEventRow.vue'
import SessionRequest from './SessionRequest.vue'
import SessionWork from './SessionWork.vue'
import type { AgentSession, SessionEvent } from './types'
import {
  agentName, isActive, sessionView, statusMeta, tileStatus, transcript,
  type StepBlock, type Translator, type ViewBlock, type WorkBlock,
} from './sessionFormat'
import type { ArtifactRef } from '../../stores/artifactPanel'

const props = defineProps<{
  session: AgentSession
  events: SessionEvent[]
  requesterPhoto?: string
  tr: Translator
  locale: string
  tenantId?: string
  // The run's artifacts: an artifact step opens the panel on them.
  artifacts?: ArtifactRef[]
}>()

const rows = computed(() => transcript(props.session, props.events))
const blocks = computed(() => sessionView(rows.value, props.session.plan))
const rowProps = computed(() => ({ tr: props.tr, locale: props.locale, tenantId: props.tenantId, artifacts: props.artifacts }))

function isRequest(block: ViewBlock): boolean {
  return block.type === 'event' && block.event.kind === 'request'
}

// The calls the run is at now: they stay open while they come in.
function isNewest(block: WorkBlock): boolean {
  return isActive(props.session) && block.events[block.events.length - 1] === rows.value[rows.value.length - 1]
}

function stepMeta(block: StepBlock) {
  return statusMeta(block.item?.status || 'queued', props.tr)
}
</script>

<style scoped>
.tl-empty { padding-block: 16px; color: var(--cqa-muted); font-size: 0.875rem; }
/* The person speaks again. */
.tl-again { margin-block-start: 26px; }
.tl-agent { display: flex; align-items: center; gap: 10px; margin-block: 2px 8px; min-inline-size: 0; font-size: 0.875rem; }
.tl-agent-name { min-inline-size: 0; overflow: hidden; font-weight: 600; text-overflow: ellipsis; white-space: nowrap; }
.tl-agent-model { min-inline-size: 0; overflow: hidden; color: var(--cqa-muted); font-size: 0.75rem; text-overflow: ellipsis; white-space: nowrap; }
.tl-step { margin-block: 8px; padding: 10px 12px 8px; border: 1px solid var(--cqa-line); border-radius: 12px; transition: border-color 0.25s ease, background-color 0.25s ease; }
.tl-step-current { border-color: rgba(var(--v-theme-info), 0.5); background: rgba(var(--v-theme-info), 0.04); }
.tl-step-head { display: flex; align-items: center; gap: 6px; margin-block-end: 4px; font-size: 0.8125rem; }
.tl-step-number { font-weight: 700; white-space: nowrap; }
.tl-step-title { min-inline-size: 0; font-weight: 500; overflow-wrap: anywhere; }
.tl-step-note { color: var(--cqa-muted); font-size: 0.75rem; white-space: nowrap; }
.tl-step-body { margin-inline-start: 7px; padding-inline-start: 12px; border-inline-start: 1px solid var(--cqa-line); }
/* A step that comes in while the run works. */
.tl-enter-active { transition: opacity 0.3s ease, transform 0.35s cubic-bezier(0.2, 0.8, 0.2, 1); }
.tl-enter-from { opacity: 0; transform: translateY(8px); }
.tl-leave-active { display: none; }
@media (prefers-reduced-motion: reduce) { .tl-enter-active, .tl-step { transition: none; } }
</style>
