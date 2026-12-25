<template>
  <!-- What the assistants do by themselves at set times -->
  <section class="as cqa-floating" data-testid="assistant-schedules">
    <header>
      <div class="flex-grow-1 min-w-0">
        <h2>{{ $t('ma_schedules') }}</h2>
        <div class="as-sub">{{ $t(!max ? 'ma_schedules_off' : schedules.length ? 'ma_schedules_count' : 'ma_schedules_hint', { have: kept, max }) }}</div>
      </div>
      <v-btn v-if="canEdit && max" icon="mdi-plus" variant="tonal" color="primary" size="small" :disabled="kept >= max"
        :aria-label="$t('ma_schedule_add')" :title="$t('ma_schedule_add')" data-testid="schedule-add" @click="emit('edit', null)" />
    </header>
    <div v-if="shown.length" class="as-list">
      <div v-for="s in shown" :key="s.id" class="as-item" :class="{ 'is-off': !s.on }" :data-testid="`schedule-${s.id}`">
        <button type="button" class="as-open" @click="emit('edit', s)">
          <span class="as-name">{{ s.title }}</span>
          <span class="as-sub">{{ nameOf(s.assistant_id) }} · {{ scheduleText(s.when, t) }}</span>
          <span v-if="s.note" class="as-note">{{ s.note }}</span>
          <span v-else-if="s.over" class="as-sub">{{ $t('ma_schedule_over') }}</span>
          <span v-else-if="s.next_run_at" class="as-sub">{{ $t('ma_schedule_next', { at: scheduleTime(s.next_run_at, timeZone, locale) }) }}</span>
        </button>
        <v-switch :model-value="s.on" :readonly="!canEdit" :disabled="busy === s.id || s.over || (!max && !s.on)" color="primary" density="compact" hide-details
          :aria-label="$t('ma_schedule_on', { name: s.title })" :data-testid="`schedule-on-${s.id}`" @update:model-value="on => emit('switch', s, !!on)" />
      </div>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { scheduleText, scheduleTime, type Assistant, type AssistantSchedule } from './types'

const props = defineProps<{
  schedules: AssistantSchedule[]
  assistants: Assistant[]
  // Only the schedules of this assistant.
  assistantId?: string
  // How many the person may keep; 0 while the company has them off.
  max: number
  timeZone: string
  canEdit: boolean
  // The one being switched.
  busy?: string
}>()
const emit = defineEmits<{ edit: [schedule: AssistantSchedule | null], switch: [schedule: AssistantSchedule, on: boolean] }>()
const { t, locale } = useI18n()

// One that is over makes room for a new one.
const kept = computed(() => props.schedules.filter(s => !s.over).length)
const shown = computed(() => props.schedules.filter(s => !props.assistantId || s.assistant_id === props.assistantId))
function nameOf(id: string) { return props.assistants.find(a => a.id === id)?.name || '' }
</script>

<style scoped>
.as { margin: 12px 0 0; background: rgb(var(--v-theme-surface)); }
.as header { display: flex; align-items: center; gap: 8px; padding: 12px 10px 10px 14px; }
.as h2 { margin: 0; font-size: .9375rem; font-weight: 650; }
.as-sub { font-size: .77rem; line-height: 1.45; color: var(--cqa-muted); }
.as-list { display: grid; gap: 2px; max-height: min(260px, 30vh); padding: 0 8px 10px; overflow-y: auto; }
.as-item { display: flex; align-items: center; gap: 8px; min-width: 0; padding-right: 6px; border-radius: 12px; transition: background-color .15s; }
.as-item:hover { background: rgba(var(--v-theme-on-surface), .04); }
.as-open { flex: 1 1 auto; min-width: 0; padding: 8px; border: 0; border-radius: 12px; background: none; color: inherit; font: inherit; text-align: start; cursor: pointer; }
.as-open:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: -2px; }
.as-open > span { display: block; }
.as-name { overflow: hidden; font-size: .875rem; font-weight: 600; line-height: 1.4; text-overflow: ellipsis; white-space: nowrap; }
.as-note { font-size: .77rem; line-height: 1.45; color: rgb(var(--v-theme-warning)); overflow-wrap: anywhere; }
.is-off .as-name { color: var(--cqa-muted); }
.as-item > .v-switch { flex: none; }
</style>
