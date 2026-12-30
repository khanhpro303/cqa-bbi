<!-- A message has work beside it: the sign of its threads, right under it. The red thread to an open one begins here. -->
<template>
  <div class="work-chip-row" :class="{ 'is-outgoing': outgoing }">
    <button type="button" class="work-chip" :class="[first && `is-${first.state}`, { 'is-open': open, 'is-live': first && atWork(first.state) }]" :aria-pressed="open" :data-work-anchor="messageId" data-testid="work-chip" @click="first?.mine ? emit('open', first.id) : emit('list')">
      <v-icon size="15" aria-hidden="true">mdi-source-branch</v-icon>
      <span class="work-chip__name">{{ name }}</span>
      <span v-if="first" class="work-chip__state">{{ t(`msg_work_${first.state}`) }}</span>
      <i v-if="first?.news" class="work-chip__new"><span class="d-sr-only">{{ t('msg_work_news') }}</span></i>
    </button>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { WorkThread } from '../../stores/conversations'
import { atWork, foremost } from './workState'

const props = defineProps<{ messageId: string; threads: readonly WorkThread[]; openId: string; outgoing?: boolean }>()
const emit = defineEmits<{ open: [id: string]; list: [] }>()
const { t } = useI18n()

const shown = computed(() => props.threads.find(thread => thread.id === props.openId))
const first = computed(() => shown.value ?? foremost(props.threads.filter(thread => thread.mine)) ?? foremost(props.threads))
/** The thread being written has no id and no place in the list yet. */
const open = computed(() => !!shown.value || (props.openId === 'new' && !props.threads.length))
const name = computed(() => {
  if (!props.threads.length) return t('msg_work_new')
  if (props.threads.length > 1) return t('msg_work_count', { count: props.threads.length })
  const { mine, owner, agent_names: names, title } = props.threads[0]!
  return mine ? names.join(', ') || title || t('msg_work_one') : t('msg_work_of', { name: owner?.name || '' })
})
</script>

<style scoped>
.work-chip-row { display: flex; margin: 5px 0 6px calc(var(--face) + 8px); }
.work-chip-row.is-outgoing { justify-content: flex-end; margin-inline-start: 0; }
.work-chip {
  --tone: var(--v-theme-on-surface);
  display: inline-flex;
  align-items: center;
  gap: 6px;
  max-inline-size: min(340px, 100%);
  min-block-size: 28px;
  padding: 3px 11px 3px 9px;
  border: 1px solid rgba(var(--v-theme-primary), 0.28);
  border-radius: 14px;
  background: rgb(var(--v-theme-surface));
  color: rgb(var(--v-theme-on-surface));
  font: inherit;
  font-size: 0.7813rem;
  line-height: 1.3;
  cursor: pointer;
  transition: border-color 0.2s ease, box-shadow 0.25s ease, background-color 0.25s ease;
}
.work-chip:hover { border-color: rgba(var(--v-theme-primary), 0.6); }
.work-chip:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: 2px; }
.work-chip.is-open { border-color: rgb(var(--v-theme-primary)); box-shadow: 0 0 0 3px rgba(var(--v-theme-primary), 0.14); }
.work-chip > .v-icon { flex: none; color: rgb(var(--v-theme-primary)); }
.work-chip__name { min-inline-size: 0; overflow: hidden; font-weight: 600; text-overflow: ellipsis; white-space: nowrap; }
.work-chip__state { flex: none; color: color-mix(in srgb, rgb(var(--tone)) 62%, rgb(var(--v-theme-on-surface))); }
.is-answering, .is-working { --tone: var(--v-theme-info); }
.is-waiting { --tone: var(--v-theme-warning); }
.is-done { --tone: var(--v-theme-success); }
.is-failed { --tone: var(--v-theme-error); }
.is-live .work-chip__state::before, .is-waiting .work-chip__state::before {
  display: inline-block;
  inline-size: 6px;
  block-size: 6px;
  margin-inline-end: 5px;
  border-radius: 50%;
  background: rgb(var(--tone));
  content: '';
  vertical-align: 1px;
}
.is-live .work-chip__state::before { animation: cqa-beat 1.8s ease-out infinite; }
.work-chip__new { inline-size: 7px; block-size: 7px; border-radius: 50%; background: rgb(var(--v-theme-primary)); }
@media (pointer: coarse) { .work-chip { min-block-size: 40px; border-radius: 20px; } }
@media (prefers-reduced-motion: no-preference) {
  .work-chip-row { animation: chip-in 0.34s cubic-bezier(0.2, 0.8, 0.2, 1) backwards; animation-delay: calc((var(--late, 1) - 1) * 26ms); transform-origin: 24px 0; }
}
@media (prefers-reduced-motion: reduce) { .is-live .work-chip__state::before { animation: none; } .work-chip { transition: none; } }
@keyframes chip-in { from { opacity: 0; transform: translateY(-8px) scale(0.9); } }
</style>
