<template>
  <!-- The person's assistants, each with what it is on now. Choosing one shows
       only its work; choosing it again shows everyone's. -->
  <section class="ar cqa-floating" data-testid="assistant-rail">
    <header>
      <h2>{{ $t('ma_rail_title') }}</h2>
      <span class="ar-count" :title="$t('ma_limits', { have: assistants.length, max: limits.agents, open: limits.open_tasks })" data-testid="assistants-limits">{{ assistants.length }}/{{ limits.agents }}</span>
      <v-spacer />
      <v-btn v-if="canEdit" icon="mdi-plus" variant="tonal" color="primary" size="small" :disabled="assistants.length >= limits.agents"
        :aria-label="$t('ma_create')" :title="$t('ma_create')" data-testid="assistant-create" @click="emit('create')" />
    </header>
    <div class="ar-list">
      <button v-for="a in assistants" :key="a.id" type="button" class="ar-item" :aria-pressed="chosen === a.id" :data-testid="`assistant-${a.id}`" @click="chosen = chosen === a.id ? '' : a.id">
        <AgentTile :name="a.name" :size="34" :status="a.is_active ? workOf(a)?.status : 'off'" />
        <span class="min-w-0">
          <span class="ar-name">{{ a.name }}</span>
          <span class="ar-sub">
            <template v-if="!a.is_active">{{ $t('ma_paused') }}</template>
            <template v-else-if="workOf(a)"><b :class="statusMotion(workOf(a)!.status) === 'working' ? 'cqa-shimmer' : `cqa-state is-${STATUS_COLOR[workOf(a)!.status]}`">{{ $t(`at_status_${workOf(a)!.status}`) }}</b>: {{ workOf(a)!.title }}</template>
            <template v-else>{{ a.description || $t('ma_idle') }}</template>
          </span>
        </span>
      </button>
    </div>
  </section>
</template>

<script setup lang="ts">
import AgentTile from '../agent-tasks/AgentTile.vue'
import { STATUS_COLOR, statusMotion } from '../agent-tasks/types'
import { currentWork, type Assistant, type AssistantOptions, type AssistantWork } from './types'

const props = defineProps<{ assistants: Assistant[], work: AssistantWork[], limits: AssistantOptions['limits'], canEdit: boolean }>()
const emit = defineEmits<{ create: [] }>()
const chosen = defineModel<string>({ required: true })

function workOf(a: Assistant) { return currentWork(props.work, a.id) }
</script>

<style scoped>
.ar { container-type: inline-size; margin-bottom: 0; background: rgb(var(--v-theme-surface)); }
.ar header { display: flex; align-items: center; gap: 8px; padding: 12px 10px 8px 14px; }
.ar h2 { margin: 0; font-size: .9375rem; font-weight: 650; }
.ar-count { font-size: .78rem; color: var(--cqa-muted); font-variant-numeric: tabular-nums; }
/* About five in sight; the rest scroll. */
.ar-list { display: grid; gap: 2px; max-height: 296px; padding: 2px 8px 10px; overflow-y: auto; }
.ar-item {
  display: flex;
  align-items: center;
  gap: 12px;
  width: 100%;
  min-width: 0;
  padding: 9px 8px;
  border: 0;
  border-radius: 12px;
  background: none;
  color: inherit;
  font: inherit;
  text-align: start;
  cursor: pointer;
  transition: background-color .15s, box-shadow .15s;
}
.ar-item:hover { background: rgba(var(--v-theme-on-surface), .04); }
.ar-item[aria-pressed='true'] { background: rgba(var(--v-theme-primary), .07); box-shadow: inset 0 0 0 1px rgba(var(--v-theme-primary), .3); }
.ar-item:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: -2px; }
.ar-name, .ar-sub { display: block; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.ar-name { font-size: .875rem; font-weight: 600; line-height: 1.4; }
.ar-sub { font-size: .77rem; line-height: 1.45; color: var(--cqa-muted); }
/* A page of one column: they stand side by side and slide. */
@container (min-width: 361px) {
  .ar-list { grid-auto-flow: column; grid-auto-columns: minmax(208px, 1fr); overflow-x: auto; scroll-snap-type: x proximity; scrollbar-width: none; }
  .ar-item { scroll-snap-align: start; }
}
</style>
