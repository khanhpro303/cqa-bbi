<template>
  <div class="tl" data-testid="session-timeline">
    <div v-if="!blocks.length" class="text-body-2 text-medium-emphasis py-4">{{ $t('as_timeline_empty') }}</div>
    <template v-for="block in blocks" :key="block.key">
      <SessionEventRow v-if="block.type === 'event'" :event="block.event" :tr="tr" :locale="locale" :tenant-id="tenantId" :artifacts="artifacts" />
      <section v-else class="tl-step" :class="{ 'tl-step-current': block.item?.current }" :data-testid="`tl-step-${block.events[0].step}`">
        <header class="tl-step-head">
          <v-icon size="16" :color="stepMeta(block).color">{{ stepMeta(block).icon }}</v-icon>
          <span class="tl-step-number">{{ $t('as_step', { n: block.number }) }}</span>
          <span class="tl-step-title">{{ block.item?.title || '' }}</span>
          <span v-if="block.item?.status === 'superseded'" class="tl-step-note">· {{ $t('as_step_old') }}</span>
        </header>
        <div class="tl-step-body">
          <SessionEventRow v-for="event in block.events" :key="event.id" :event="event" :tr="tr" :locale="locale" :tenant-id="tenantId" :artifacts="artifacts" nested />
        </div>
      </section>
    </template>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import SessionEventRow from './SessionEventRow.vue'
import type { AgentSession, SessionEvent } from './types'
import { groupTimeline, statusMeta, transcript, type StepBlock, type Translator } from './sessionFormat'
import type { ArtifactRef } from '../../stores/artifactPanel'

const props = defineProps<{
  session: AgentSession
  events: SessionEvent[]
  tr: Translator
  locale: string
  tenantId?: string
  // The run's artifacts: an artifact step opens the panel on them.
  artifacts?: ArtifactRef[]
}>()

const blocks = computed(() => groupTimeline(transcript(props.session, props.events), props.session.plan))

function stepMeta(block: StepBlock) {
  return statusMeta(block.item?.status || 'queued', props.tr)
}
</script>

<style scoped>
.tl { display: flex; flex-direction: column; }
.tl-step {
  margin: 6px 0;
  padding: 8px 10px 6px;
  border-radius: 10px;
  border: 1px solid rgba(var(--v-theme-on-surface), 0.08);
}
.tl-step-current { border-color: rgba(var(--v-theme-info), 0.5); background: rgba(var(--v-theme-info), 0.04); }
.tl-step-head {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: 13px;
  margin-bottom: 2px;
}
.tl-step-number { font-weight: 700; white-space: nowrap; }
.tl-step-title { font-weight: 500; min-width: 0; overflow-wrap: anywhere; }
.tl-step-note { color: rgba(var(--v-theme-on-surface), var(--v-medium-emphasis-opacity)); font-size: 12px; white-space: nowrap; }
.tl-step-body {
  margin-left: 7px;
  padding-left: 12px;
  border-left: 1px dashed rgba(var(--v-theme-on-surface), 0.18);
}
</style>
