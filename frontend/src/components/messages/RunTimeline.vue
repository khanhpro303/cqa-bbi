<!--
  What happened around a conversation on a line of time, under the day it belongs to. The
  newest is on top; `rising` tells it from the beginning on, like the journey of a customer.
-->
<template>
  <div class="runs" role="group" :aria-label="label">
    <p v-if="runs.length > 1" class="runs__order">{{ rising ? t('msg_run_rising') : t('msg_run_order', { count: runs.length }) }}</p>
    <section v-for="day in days" :key="day.key" class="runs-day">
      <h3><strong v-if="day.near">{{ day.near }}</strong><span>{{ day.runs[0]?.at ? day.date : t('msg_run_undated') }}</span></h3>
      <ol>
        <li v-for="run in day.runs" :key="run.id" :class="[`is-${run.tone}`, { 'has-icon': run.icon }]">
          <span v-if="run.icon" class="runs-icon"><v-icon size="14" aria-hidden="true">{{ run.icon }}</v-icon></span>
          <div class="runs-when">
            <time v-if="run.at" :datetime="run.at">{{ clockTime(run.at, locale) }}</time>
            <span v-if="!rising && run.index === 0 && runs.length > 1" class="cqa-pill is-quiet">{{ t('msg_qc_latest') }}</span>
          </div>
          <slot :index="run.index" />
        </li>
      </ol>
    </section>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { clockTime, dayOf } from './messageTime'

export interface TimelineRun { id: string; at: string; tone: 'success' | 'error' | 'warning' | 'info' | 'primary' | 'quiet'; /** On the line, in place of the dot. */ icon?: string }

/** `runs`: the newest first, or the oldest with `rising`. The slot draws the one at `index`. */
const props = defineProps<{ label: string; runs: TimelineRun[]; rising?: boolean }>()
defineSlots<{ default(props: { index: number }): unknown }>()
const { t, locale } = useI18n()

const days = computed(() => {
  const found: (ReturnType<typeof dayOf> & { runs: (TimelineRun & { index: number })[] })[] = []
  props.runs.forEach((run, index) => {
    const day = dayOf(run.at, locale.value)
    let last = found[found.length - 1]
    if (last?.key !== day.key) found.push(last = { ...day, runs: [] })
    last.runs.push({ ...run, index })
  })
  return found
})
</script>

<style scoped>
.runs { display: grid; gap: 14px; }
.runs__order { margin: 0; color: var(--cqa-muted); font-size: 0.75rem; }
.runs-day { min-inline-size: 0; }
/* The day stays in view while its runs are read, at the very top: over the 14px that what scrolls it has as padding. */
.runs-day h3 { position: sticky; inset-block-start: -14px; z-index: 2; display: flex; align-items: baseline; gap: 8px; margin: 0; padding-block: 8px; background: rgb(var(--v-theme-surface)); font-size: 0.8125rem; font-weight: 400; line-height: 1.4; }
.runs-day h3::after { content: ''; flex: 1; align-self: center; block-size: 1px; background: var(--cqa-line); }
.runs-day h3 strong { font-weight: 650; }
.runs-day h3 span { color: var(--cqa-muted); font-variant-numeric: tabular-nums; }
.runs-day ol { display: grid; margin: 0; padding: 0; list-style: none; }
.runs-day li { --tone: var(--v-theme-on-surface); position: relative; min-inline-size: 0; padding: 6px 0 12px 22px; }
.runs-day li:last-child { padding-block-end: 0; }
.runs-day li.is-success { --tone: var(--v-theme-success); }
.runs-day li.is-error { --tone: var(--v-theme-error); }
.runs-day li.is-warning { --tone: var(--v-theme-warning); }
.runs-day li.is-info { --tone: var(--v-theme-info); }
.runs-day li.is-primary { --tone: var(--v-theme-primary); }
/* The line of time, and on it a dot in the color of what was found. */
.runs-day li::before { content: ''; position: absolute; inset: 0 auto 0 5px; inline-size: 2px; background: rgba(var(--v-theme-on-surface), 0.12); }
.runs-day li::after { content: ''; position: absolute; inset: 12px auto auto 0; box-sizing: border-box; inline-size: 12px; block-size: 12px; border: 3px solid rgb(var(--v-theme-surface)); border-radius: 50%; background: rgb(var(--tone)); box-shadow: 0 0 0 1.5px rgb(var(--tone)); }
.runs-day li.is-quiet::after { background: rgb(var(--v-theme-surface)); box-shadow: 0 0 0 1.5px rgba(var(--tone), 0.4); }
.runs-day li.has-icon { padding-inline-start: 34px; }
.runs-day li.has-icon::before { inset-inline-start: 11px; }
.runs-day li.has-icon::after { content: none; }
.runs-icon { position: absolute; inset: 6px auto auto 0; display: grid; place-items: center; inline-size: 24px; block-size: 24px; border-radius: 50%; background: color-mix(in srgb, rgb(var(--tone)) 14%, rgb(var(--v-theme-surface))); color: color-mix(in srgb, rgb(var(--tone)) 72%, rgb(var(--v-theme-on-surface))); }
.runs-when { display: flex; align-items: center; gap: 8px; min-block-size: 24px; margin-block-end: 6px; }
.runs-when time { font-size: 0.875rem; font-weight: 650; font-variant-numeric: tabular-nums; }
.runs-when .cqa-pill { min-height: 20px; padding: 1px 8px; font-size: 0.6875rem; }
</style>
