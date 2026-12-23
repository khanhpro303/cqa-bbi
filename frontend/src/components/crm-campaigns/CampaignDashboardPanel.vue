<template>
  <div class="campaign-stats" :aria-busy="loading">
    <v-progress-linear v-if="loading" indeterminate color="primary" height="2" class="busy" />
    <div class="range">
      <ViewModeToggle v-model="preset" :label="$t('dash_range')" :options="presets" />
      <div class="days">
        <v-text-field v-model="dateFrom" type="date" density="compact" variant="outlined" hide-details :aria-label="$t('date_from')" :max="dateTo || undefined" />
        <span aria-hidden="true">–</span>
        <v-text-field v-model="dateTo" type="date" density="compact" variant="outlined" hide-details :aria-label="$t('date_to')" :min="dateFrom || undefined" />
      </div>
    </div>

    <StatusTiles :items="tiles" :label="$t('dash_overview')" />

    <div v-if="failed" class="cqa-empty" role="alert">
      <v-icon size="34" aria-hidden="true">mdi-cloud-alert-outline</v-icon>
      <span>{{ $t('dash_load_failed') }}</span>
      <v-btn size="small" variant="tonal" class="text-none" prepend-icon="mdi-refresh" @click="emit('retry')">{{ $t('retry') }}</v-btn>
    </div>
    <div v-else class="body" :class="{ 'is-scoped': scoped }">
      <section class="block">
        <h3>{{ $t(`dash_by_${grouped.span}`) }}</h3>
        <p v-if="peak" class="hint">{{ $t('dash_peak', { count: peak.value.toLocaleString(locale), when: peak.title }) }}</p>
        <CountBars v-if="peak" :label="$t('dash_messages_sent')" :bars="bars" />
        <v-skeleton-loader v-else-if="!stats" type="image" />
        <div v-else class="cqa-empty">
          <v-icon size="34" aria-hidden="true">mdi-chart-bar</v-icon>
          <span>{{ $t('dash_no_chart_data') }}</span>
        </div>
      </section>

      <section class="block">
        <h3 v-if="!scoped">{{ $t('dash_recent') }}</h3>
        <ul v-if="stats?.recent.length" class="recent">
          <li v-for="row in stats.recent" :key="row.id" :style="{ '--share': row.sent / mostSent }">
            <div class="line">
              <strong :title="row.name">{{ row.name }}</strong>
              <span class="sent">{{ $t('dash_messages', { count: row.sent.toLocaleString(locale) }) }}</span>
            </div>
            <span v-if="!scoped" class="share" aria-hidden="true"></span>
            <div class="line">
              <CampaignStatusPill :status="row.status" />
              <span v-if="row.fail" class="fail"><v-icon size="14" aria-hidden="true">mdi-alert-circle-outline</v-icon>{{ $t('dash_fail_count', { count: row.fail.toLocaleString(locale) }) }}</span>
              <span class="last">{{ row.lastRunAt ? $t('dash_last_run_at', { time: formatRunTime(row.lastRunAt) }) : $t('dash_never_run') }}</span>
            </div>
          </li>
        </ul>
        <v-skeleton-loader v-else-if="!stats" type="list-item-two-line@4" />
        <div v-else class="cqa-empty">
          <v-icon size="34" aria-hidden="true">mdi-bullhorn-outline</v-icon>
          <span>{{ $t('campaign_empty') }}</span>
        </div>
      </section>
    </div>
  </div>
</template>

<script setup lang="ts">
/** Numbers of the campaigns over a range of days: tiles, messages over time and each campaign's share. */
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { formatDashboardDate, groupDays, type DaySum } from '../dashboard/chartDate'
import CountBars from '../dashboard/CountBars.vue'
import StatusTiles, { type StatusTile } from '../StatusTiles.vue'
import ViewModeToggle from '../ViewModeToggle.vue'
import CampaignStatusPill from './CampaignStatusPill.vue'
import { formatRunTime } from './campaigns'
import type { CampaignStats } from './types'
import { CAMPAIGN_DATE_PRESETS, type CampaignDatePreset } from './useCampaignDateRange'

const props = defineProps<{
  stats: CampaignStats | null
  loading: boolean
  failed?: boolean
  /** The numbers are of one campaign, not of all of them. */
  scoped?: boolean
}>()
const emit = defineEmits<{ retry: [] }>()
const preset = defineModel<CampaignDatePreset | ''>('preset', { required: true })
const dateFrom = defineModel<string>('dateFrom', { required: true })
const dateTo = defineModel<string>('dateTo', { required: true })

const { t, locale } = useI18n()
const presets = computed(() => CAMPAIGN_DATE_PRESETS.map(value => ({ value, label: t(`dash_range_${value}`) })))

const tiles = computed<StatusTile[]>(() => {
  const stats = props.stats
  // The server says 100% when nothing was sent, which reads as a success that never was.
  const sent = !!stats && (stats.messagesSentThisMonth > 0 || stats.successRate < 100)
  return [
    { value: 'campaigns', label: t(props.scoped ? 'dash_segments' : 'dash_campaigns_month'), icon: props.scoped ? 'mdi-calendar-sync-outline' : 'mdi-bullhorn-outline', count: stats?.campaignsThisMonth },
    { value: 'sent', label: t('dash_messages_sent'), icon: 'mdi-send-check-outline', tone: 'primary', count: stats?.messagesSentThisMonth },
    { value: 'success', label: t('dash_success_rate'), icon: 'mdi-check-decagram-outline', tone: 'success', count: sent ? `${stats.successRate.toLocaleString(locale.value, { maximumFractionDigits: 1 })}%` : undefined },
    { value: 'upcoming', label: t('dash_upcoming'), icon: 'mdi-calendar-clock-outline', tone: 'info', count: stats?.upcomingRuns },
  ]
})

const grouped = computed(() => groupDays((props.stats?.byDay ?? []).map(day => ({ date: day.date, value: day.sent }))))
const bars = computed(() => grouped.value.bars.map(bar => ({ name: barName(bar), title: barTitle(bar), value: bar.value })))
/** The tallest bar in words. None when every bar is zero: then there is nothing to draw. */
const peak = computed(() => bars.value.reduce<typeof bars.value[number] | undefined>((best, bar) => bar.value > (best?.value ?? 0) ? bar : best, undefined))
const mostSent = computed(() => Math.max(1, ...(props.stats?.recent ?? []).map(row => row.sent)))

const barName = (bar: DaySum) => grouped.value.span === 'month' ? `${bar.from.slice(5, 7)}/${bar.from.slice(0, 4)}` : formatDashboardDate(bar.from)
const barTitle = (bar: DaySum) => bar.from === bar.to ? formatDashboardDate(bar.from, true) : `${formatDashboardDate(bar.from)} – ${formatDashboardDate(bar.to, true)}`
</script>

<style scoped>
.campaign-stats { position: relative; container: campaign-stats / inline-size; letter-spacing: normal; }
.busy { position: absolute; inset: 0 0 auto; z-index: 1; }
.range { display: flex; align-items: center; justify-content: space-between; flex-wrap: wrap; gap: 10px 16px; padding: 14px 20px; border-bottom: 1px solid var(--cqa-line); }
.days { display: flex; align-items: center; gap: 8px; color: var(--cqa-muted); }
.days > .v-text-field { width: 150px; }
.days :deep(.v-field) { border-radius: 10px; font-size: .875rem; --v-field-padding-start: 12px; --v-field-padding-end: 8px; }
.days :deep(input::-webkit-calendar-picker-indicator) { opacity: .65; cursor: pointer; }

.body { display: grid; grid-template-columns: minmax(0, 1.65fr) minmax(300px, 1fr); }
.block { display: flex; flex-direction: column; min-width: 0; padding: 18px 20px 20px; }
.block + .block { border-inline-start: 1px solid var(--cqa-line); }
h3 { margin: 0; font-size: .9375rem; font-weight: 650; line-height: 1.4; }
.hint { margin: 2px 0 12px; color: var(--cqa-muted); font-size: .8125rem; }
.block > .cqa-empty { flex: 1; justify-content: center; min-height: 220px; }

.recent { display: grid; margin: 6px 0 0; padding: 0; list-style: none; }
.recent li { display: grid; gap: 7px; padding: 12px 0; }
.recent li + li { border-top: 1px solid var(--cqa-line); }
.recent li:last-child { padding-bottom: 0; }
.line { display: flex; align-items: center; gap: 6px 10px; min-width: 0; color: var(--cqa-muted); font-size: .8125rem; font-variant-numeric: tabular-nums; }
.line strong { flex: 1; min-width: 0; overflow: hidden; color: rgb(var(--v-theme-on-surface)); font-size: .875rem; font-weight: 600; text-overflow: ellipsis; white-space: nowrap; }
.sent { flex: none; color: rgb(var(--v-theme-on-surface)); font-weight: 600; }
.fail { display: inline-flex; align-items: center; gap: 3px; color: color-mix(in srgb, rgb(var(--v-theme-error)) 78%, rgb(var(--v-theme-on-surface))); }
.last { margin-inline-start: auto; text-align: end; }
/* How much of the biggest sender this campaign sent. */
.share { height: 4px; overflow: hidden; border-radius: 2px; background: rgba(var(--v-theme-on-surface), .07); }
.share::after {
  content: ''; display: block; height: 100%; border-radius: inherit; background: rgb(var(--v-theme-primary));
  transform: scaleX(var(--share)); transform-origin: left; transition: transform .5s cubic-bezier(.2, .8, .2, 1);
}

/* One campaign: its line sits under the chart, across the whole width. */
.body.is-scoped { grid-template-columns: minmax(0, 1fr); }
.is-scoped .block + .block { border-inline-start: 0; border-top: 1px solid var(--cqa-line); padding-block: 6px 16px; }
.is-scoped .recent { margin: 0; }

@container campaign-stats (max-width: 860px) {
  .body { grid-template-columns: minmax(0, 1fr); }
  .block + .block { border-inline-start: 0; border-top: 1px solid var(--cqa-line); }
}
@container campaign-stats (max-width: 600px) {
  .range { padding: 14px; }
  .days { width: 100%; }
  .days > .v-text-field { width: 0; flex: 1; }
  .block { padding-inline: 14px; }
}
@media (prefers-reduced-motion: reduce) { .share::after { transition: none; } }
</style>
