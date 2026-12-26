<!--
  Numbers of the Service Quality page side by side on one card, with no frame
  of their own. With `lead` the first one is larger and can show its share.
-->
<template>
  <div class="quality-figures">
    <ul class="figures" :class="lead ? 'has-lead' : 'is-even'" role="list">
      <template v-if="skeleton">
        <li v-for="n in skeleton" :key="n" class="figure" :class="{ 'figure--lead': lead && n === 1 }" aria-hidden="true">
          <span class="figure__label"><span class="sq-skel" style="width: 72%; height: 12px;" /></span>
          <span class="sq-skel" style="width: 32px; height: 32px; border-radius: 10px;" />
          <strong class="figure__value"><span class="sq-skel" style="width: 58%; height: .8em;" /></strong>
          <span class="figure__hint"><span class="sq-skel" style="width: 84%; height: 10px;" /></span>
        </li>
      </template>
      <li
        v-for="(figure, index) in skeleton ? [] : items"
        :key="figure.icon"
        class="figure cqa-glow"
        :class="{ 'figure--lead': lead && index === 0 }"
        :style="{ '--tone': toneOf(figure.color), '--glow-tone': toneOf(figure.color) }"
        @pointermove="glow"
      >
        <span class="figure__label">{{ figure.label }}</span>
        <span class="figure__icon" aria-hidden="true"><v-icon size="18" :icon="figure.icon" /></span>
        <!-- A new number rolls in, so a refresh is noticed (as in StatusTiles). -->
        <strong class="figure__value"><span :key="figure.value">{{ figure.value }}</span></strong>
        <span v-if="figure.share != null" class="figure__bar" :style="{ '--share': figure.share }" aria-hidden="true" />
        <span v-if="figure.hint" class="figure__hint">{{ figure.hint }}</span>
      </li>
    </ul>
  </div>
</template>

<script setup lang="ts">
import { glow } from '../../utils/glow'
import { toneOf } from './tones'
import './quality.css'

export interface QualityFigure {
  label: string
  /** Already written for the reader. */
  value: string
  hint?: string
  icon: string
  /** A Vuetify color name. */
  color: string
  /** 0 to 1: drawn as a bar under the number. */
  share?: number | null
}

withDefaults(defineProps<{
  items?: readonly QualityFigure[]
  lead?: boolean
  /** How many empty places to show while the numbers load. */
  skeleton?: number
}>(), { items: () => [], lead: false, skeleton: 0 })
</script>

<style scoped>
.quality-figures { container: quality-figures / inline-size; letter-spacing: normal; }
.figures { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 4px; margin: 0; padding: 8px; list-style: none; }
.figure {
  --tone: var(--v-theme-on-surface);
  display: grid;
  grid-template-columns: minmax(0, 1fr) auto;
  align-content: start;
  gap: 2px 8px;
  min-width: 0;
  padding: 12px;
  border-radius: 14px;
}
/* Two lines are kept for every name, so the numbers of a row stand on one line. */
.figure__label { display: flex; align-items: center; align-self: center; min-height: 2.7em; color: var(--cqa-muted); font-size: .8125rem; line-height: 1.35; }
.figure__icon {
  display: grid; place-items: center; align-self: start; width: 32px; height: 32px; border-radius: 10px;
  background: rgba(var(--tone), .12); color: color-mix(in srgb, rgb(var(--tone)) 74%, rgb(var(--v-theme-on-surface)));
}
.figure__value {
  grid-column: 1 / -1; overflow: hidden; font-size: 1.1875rem; font-weight: 700; line-height: 1.3; letter-spacing: -.01em;
  font-variant-numeric: tabular-nums; overflow-wrap: anywhere;
}
.figure__value > span:not(.sq-skel) { display: inline-block; animation: figure-roll .4s cubic-bezier(.2, .8, .2, 1); }
.figure__hint { grid-column: 1 / -1; color: var(--cqa-muted); font-size: .75rem; line-height: 1.45; }
.figure__bar { grid-column: 1 / -1; height: 8px; margin: 10px 0 8px; overflow: hidden; border-radius: 4px; background: rgba(var(--v-theme-on-surface), .08); }
.figure__bar::after {
  content: ''; display: block; height: 100%; border-radius: inherit; background: rgb(var(--tone));
  transform: scaleX(var(--share, 0)); transform-origin: left; transition: transform .7s cubic-bezier(.2, .8, .2, 1); animation: figure-grow .8s cubic-bezier(.2, .8, .2, 1);
}
.figure--lead { grid-column: 1 / -1; align-content: center; padding: 18px 20px; background: linear-gradient(135deg, rgba(var(--tone), .11), rgba(var(--tone), .03) 70%); }
.figure--lead .figure__label { min-height: 0; color: inherit; font-size: .9375rem; font-weight: 600; }
.figure--lead .figure__value { font-size: 2.5rem; line-height: 1.15; letter-spacing: -.025em; }
.figure--lead .figure__hint { font-size: .8125rem; font-variant-numeric: tabular-nums; }
@container quality-figures (max-width: 349px) {
  .figure:not(.figure--lead) .figure__value { font-size: 1rem; }
}
@container quality-figures (max-width: 719px) {
  /* An odd number left over takes the row instead of leaving a hole. */
  .has-lead > .figure:last-child:nth-child(even) { grid-column: 1 / -1; }
}
@container quality-figures (min-width: 720px) {
  .figure { padding: 14px 16px; }
  .is-even { grid-template-columns: repeat(4, minmax(0, 1fr)); }
  .has-lead { grid-template-columns: repeat(12, minmax(0, 1fr)); }
  .has-lead > .figure { grid-column: span 3; }
  .has-lead > .figure:nth-child(n + 6) { grid-column: span 4; }
  .has-lead > .figure--lead { grid-column: 1 / -1; padding: 20px 24px; }
}
@container quality-figures (min-width: 1060px) {
  .figures { gap: 6px; padding: 10px; }
  .figure { padding: 16px 18px; }
  .figure__value { font-size: 1.25rem; }
  .has-lead { grid-template-columns: minmax(270px, 4fr) repeat(12, minmax(0, 1fr)); }
  .has-lead > .figure--lead { grid-column: 1; grid-row: 1 / span 2; padding: 24px; }
  .figure--lead .figure__value { font-size: 3rem; }
}
@media (prefers-reduced-motion: reduce) {
  .figure__bar::after { transition: none; }
  .figure__value > span:not(.sq-skel), .figure__bar::after { animation: none; }
}
@keyframes figure-roll { from { transform: translateY(70%); opacity: 0; } }
@keyframes figure-grow { from { transform: scaleX(0); } }
</style>
