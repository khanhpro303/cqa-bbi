<script setup lang="ts">
/** One program as a voucher: what it gives on the stub, what it is beside it. */
import { glow } from '../../utils/glow'
import { headlineOf, toneColors, type Category, type Program, type Timing } from './promotions'
import { computed } from 'vue'

const props = defineProps<{
  program: Program
  category: Category
  timing: Timing
  pending: boolean
  selected: boolean
}>()

const headline = computed(() => headlineOf(props.program))
const color = computed(() => toneColors[props.category.tone])
</script>

<template>
  <button type="button" class="promo-ticket cqa-glow" :class="{ 'is-selected': selected, 'is-ended': timing.phase === 'ended' }"
    :style="{ '--promo-tone': color, '--glow-tone': color }" :aria-current="selected || undefined" @pointermove="glow">
    <span class="stub">
      <span class="lead">{{ headline.lead }}</span>
      <strong v-if="headline.value">{{ headline.value }}</strong>
      <v-icon v-else size="26" aria-hidden="true">{{ category.icon }}</v-icon>
    </span>
    <span class="body">
      <span class="name">{{ program.program_name }}</span>
      <span class="about">
        <code>{{ program.program_code }}</code>
        <span>{{ category.label }}</span>
      </span>
      <span class="time" :class="{ 'is-urgent': timing.urgent }">
        <v-icon size="14" aria-hidden="true">{{ timing.phase === 'upcoming' ? 'mdi-calendar-start' : 'mdi-clock-outline' }}</v-icon>
        <span>{{ timing.text }}</span>
        <span v-if="pending" class="cqa-pill is-warning">Chờ duyệt</span>
      </span>
      <span v-if="timing.gone !== undefined" class="track" aria-hidden="true"><span :style="{ '--gone': timing.gone }" /></span>
    </span>
  </button>
</template>

<style scoped>
.promo-ticket {
  --accent: color-mix(in srgb, rgb(var(--promo-tone)) 78%, rgb(var(--v-theme-on-surface)));
  display: grid; grid-template-columns: 82px minmax(0, 1fr); width: 100%; min-height: 104px; padding: 0; overflow: hidden;
  border: 1px solid var(--cqa-line); border-radius: 14px; background: rgb(var(--v-theme-surface));
  color: inherit; font: inherit; text-align: start; cursor: pointer;
  transition: border-color .2s ease, box-shadow .25s ease, transform .25s cubic-bezier(.2, .8, .2, 1);
}
.promo-ticket:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: 2px; }
.stub {
  position: relative; display: flex; flex-direction: column; align-items: center; justify-content: center; gap: 1px; padding: 8px 6px;
  border-inline-end: 1.5px dashed rgba(var(--promo-tone), .4); background: rgba(var(--promo-tone), .11); color: var(--accent);
  text-align: center; transition: background-color .25s ease, color .25s ease;
}
/* Punched holes at both ends of the tear line; the ticket cuts off their outer half. */
.stub::before, .stub::after {
  content: ''; position: absolute; inset-inline-end: -8px; width: 14px; height: 14px; border-radius: 50%;
  border: 1px solid var(--cqa-line); background: var(--promo-pane); transition: border-color .2s ease;
}
.stub::before { top: -8px; }
.stub::after { bottom: -8px; }
.lead { font-size: .6875rem; font-weight: 600; line-height: 1.3; }
.stub strong { font-size: 1.375rem; font-weight: 800; line-height: 1.15; letter-spacing: -.02em; font-variant-numeric: tabular-nums; }
.body { display: flex; flex-direction: column; justify-content: center; gap: 5px; min-width: 0; padding: 11px 14px 12px 16px; }
.name {
  display: -webkit-box; overflow: hidden; -webkit-box-orient: vertical; -webkit-line-clamp: 2;
  font-size: .875rem; font-weight: 600; line-height: 1.35; overflow-wrap: anywhere;
}
.about { display: flex; align-items: baseline; gap: 6px; min-width: 0; font-size: .75rem; color: var(--cqa-muted); }
.about code { flex: none; font-size: .71875rem; font-weight: 600; color: rgba(var(--v-theme-on-surface), .86); }
.about span { min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.about span::before { content: '· '; }
.time { display: flex; align-items: center; gap: 5px; min-height: 20px; font-size: .75rem; color: var(--cqa-muted); font-variant-numeric: tabular-nums; }
.time.is-urgent { color: color-mix(in srgb, rgb(var(--v-theme-warning)) 55%, rgb(var(--v-theme-on-surface))); font-weight: 600; }
.time .cqa-pill { min-height: 20px; margin-inline-start: auto; padding: 1px 8px; font-size: .6875rem; }
.track { height: 3px; overflow: hidden; border-radius: 2px; background: rgba(var(--promo-tone), .16); }
.track > span {
  display: block; height: 100%; border-radius: inherit; background: rgb(var(--promo-tone));
  transform-origin: 0 50%; transform: scaleX(var(--gone)); animation: fill .7s cubic-bezier(.2, .8, .2, 1);
}
.is-urgent + .track > span { background: rgb(var(--v-theme-warning)); }
@keyframes fill { from { transform: scaleX(0); } }

@media (hover: hover) {
  .promo-ticket:hover { border-color: rgba(var(--promo-tone), .45); box-shadow: 0 8px 20px -12px rgba(var(--promo-tone), .6); transform: translateY(-1px); }
}
.promo-ticket:active { transform: scale(.99); }
.is-selected, .is-selected .stub::before, .is-selected .stub::after { border-color: rgb(var(--promo-tone)); }
.is-selected { box-shadow: 0 0 0 1px rgb(var(--promo-tone)), 0 10px 24px -14px rgba(var(--promo-tone), .75); }
/* Darkened, so white text on the stub reads in every tone. */
.is-selected .stub { background: color-mix(in srgb, rgb(var(--promo-tone)) 84%, #000); color: #fff; border-inline-end-color: rgba(255, 255, 255, .55); }
.is-ended .stub, .is-ended .name { opacity: .6; }
@media (prefers-reduced-motion: reduce) {
  .promo-ticket, .stub, .stub::before, .stub::after { transition: none; transform: none !important; }
  .track > span { animation: none; }
}
</style>
