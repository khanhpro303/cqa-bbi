<template>
  <div class="home-figures">
    <ul class="figures" role="list" :aria-busy="loading">
      <li v-for="(figure, index) in figures" :key="figure.label" class="figure" :class="{ 'figure--lead': index === 0 }"
        :style="{ '--tone': `var(--v-theme-${figure.tone})` }">
        <span class="figure__icon" aria-hidden="true"><v-icon size="20">{{ figure.icon }}</v-icon></span>
        <span class="figure__label">{{ $t(figure.label) }}</span>
        <strong v-if="loading" class="figure__value dash-skel-line" aria-hidden="true">
          <span class="dash-skel" style="width: 3.6em; max-width: 100%; height: 0.8em;" />
        </strong>
        <!-- A new number rolls in, so a refresh or another range is noticed (as in StatusTiles). -->
        <strong v-else class="figure__value"><span :key="figure.value">{{ figure.value }}</span></strong>

        <!-- Where the conversations came from: each kind of channel and its share. -->
        <ul v-if="index === 0 && (loading || channels.length)" class="channels" role="list">
          <template v-if="loading">
            <li v-for="n in 2" :key="n" class="channel" aria-hidden="true">
              <span class="dash-skel dash-skel--circle" style="width: 20px; height: 20px;" />
              <span class="dash-skel dash-skel--pill" style="width: 72px; height: 11px;" />
              <span class="channel__bar" />
              <span class="dash-skel dash-skel--pill" style="width: 34px; height: 11px;" />
            </li>
          </template>
          <template v-else>
            <li v-for="channel in channels" :key="channel.channel_type" class="channel">
              <img v-if="isZaloOaChannel(channel.channel_type)" :src="ZALO_LOGO_URL" alt="" width="20" height="20" />
              <v-icon v-else :color="channel.channel_type === 'facebook' ? 'blue' : 'teal'" size="20" aria-hidden="true">
                {{ channel.channel_type === 'facebook' ? 'mdi-facebook-messenger' : 'mdi-cellphone-link' }}
              </v-icon>
              <span class="channel__name">{{ channelName(channel.channel_type) }}</span>
              <span class="channel__bar" aria-hidden="true" :style="{ '--share': channel.count / channelTotal }" />
              <strong class="channel__count">{{ number(channel.count) }}</strong>
            </li>
          </template>
        </ul>
      </li>
    </ul>
  </div>
</template>

<script setup lang="ts">
/** The numbers at the top of the home page: conversations and where they came from, then the rest. */
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { ZALO_LOGO_URL, isZaloOaChannel } from '../../utils/channel'
import './dashboard-skeleton.css'

interface Stat { label: string; value: number; icon: string; color: string }

const props = defineProps<{
  /** Conversations, QC violations, running jobs, active channels: in this order. */
  stats: Stat[]
  channels: { channel_type: string; count: number }[]
  totalMessages: number
  /** What the AI cost in the chosen range, already in đồng. */
  cost: string
  loading: boolean
}>()
const { t } = useI18n()

const number = (value?: number) => (value ?? 0).toLocaleString('vi-VN')
const channelTotal = computed(() => props.channels.reduce((sum, channel) => sum + channel.count, 0) || 1)

const figures = computed(() => {
  const [conversations, violations, ...running] = props.stats.map(stat => ({
    label: stat.label, value: number(stat.value), icon: stat.icon, tone: stat.color,
  }))
  return [
    conversations,
    { label: 'total_messages', value: number(props.totalMessages), icon: 'mdi-email-multiple', tone: 'info' },
    violations,
    { label: 'ai_cost', value: props.cost, icon: 'mdi-currency-usd', tone: 'warning' },
    ...running,
  ]
})

function channelName(type: string) {
  if (type === 'facebook') return 'Facebook'
  return type === 'personal_zalo_import' ? t('channel_personal_zalo') : 'Zalo OA'
}
</script>

<style scoped>
.home-figures { container: home-figures / inline-size; }
.figures, .channels { margin: 0; padding: 0; list-style: none; }
/* The gaps are the lines, so the numbers are divided however many rows they take. */
.figures { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 1px; background: var(--cqa-line); }
.figure {
  display: grid;
  grid-template-columns: auto minmax(0, 1fr);
  grid-template-rows: auto auto;
  align-content: center;
  column-gap: 12px;
  min-width: 0;
  padding: 14px;
  background: rgb(var(--v-theme-surface));
}
.figure__icon {
  grid-row: 1 / span 2;
  align-self: center;
  display: grid;
  place-items: center;
  width: 38px;
  height: 38px;
  border-radius: 11px;
  background: rgba(var(--tone), 0.12);
  color: color-mix(in srgb, rgb(var(--tone)) 78%, rgb(var(--v-theme-on-surface)));
}
.figure__value {
  grid-area: 1 / 2;
  overflow: hidden;
  font-size: clamp(1.125rem, 2.1cqi, 1.5rem);
  font-weight: 700;
  line-height: 1.25;
  letter-spacing: -0.01em;
  font-variant-numeric: tabular-nums;
  overflow-wrap: anywhere;
}
.figure__value > span:not(.dash-skel) { display: inline-block; animation: roll-in 0.35s cubic-bezier(0.2, 0.8, 0.2, 1); }
.figure__label { grid-area: 2 / 2; color: var(--cqa-muted); font-size: 0.8125rem; line-height: 1.4; }

/* Conversations: the number the page opens with. */
.figure--lead { grid-column: 1 / -1; grid-template-rows: auto; padding: 18px 16px; }
.figure--lead .figure__icon { grid-row: 1; }
.figure--lead .figure__label { grid-area: 1 / 2; align-self: center; color: inherit; font-size: 0.9375rem; font-weight: 600; }
.figure--lead .figure__value { grid-area: 2 / 1 / auto / -1; margin-top: 8px; font-size: 2.5rem; line-height: 1.15; letter-spacing: -0.025em; }
.channels { grid-area: 3 / 1 / auto / -1; display: grid; gap: 10px; margin-top: 14px; }
.channel { display: grid; grid-template-columns: 20px 5.75rem minmax(0, 1fr) auto; align-items: center; gap: 10px; font-size: 0.8125rem; }
.channel img { border-radius: 5px; object-fit: cover; }
.channel__name { color: var(--cqa-muted); }
.channel__count { min-width: 2.5rem; font-weight: 650; font-variant-numeric: tabular-nums; text-align: end; }
.channel__bar { height: 6px; overflow: hidden; border-radius: 3px; background: rgba(var(--v-theme-on-surface), 0.07); }
.channel__bar::after {
  content: '';
  display: block;
  height: 100%;
  border-radius: inherit;
  background: rgb(var(--v-theme-primary));
  transform: scaleX(var(--share, 0));
  transform-origin: left;
  transition: transform 0.5s cubic-bezier(0.2, 0.8, 0.2, 1);
}
/* Phone: the cost, the longest number, gets a row of its own between two pairs. */
.figure:nth-child(4) { grid-column: 1 / -1; }

@container home-figures (max-width: 330px) {
  .figure:not(.figure--lead) { column-gap: 8px; padding: 12px; }
  .figure:not(.figure--lead) .figure__icon { width: 32px; height: 32px; }
  .figure:not(.figure--lead) .figure__value { font-size: 1rem; }
}
@container home-figures (min-width: 640px) {
  .figures { grid-template-columns: repeat(6, minmax(0, 1fr)); }
  .figure { padding: 16px 20px; }
  .figure:nth-child(n + 2) { grid-column: span 2; }
  .figure:nth-child(n + 5) { grid-column: span 3; }
  /* The channels sit beside the big number. */
  .figure--lead { grid-template-columns: auto minmax(0, 1fr) minmax(0, 1.5fr); padding: 20px; }
  .figure--lead .figure__value { grid-area: 2 / 1 / auto / span 2; }
  .channels { grid-area: 1 / 3 / span 2; align-self: center; margin-top: 0; }
}
@container home-figures (min-width: 980px) {
  .figures { grid-template-columns: minmax(300px, 1.6fr) repeat(6, minmax(0, 1fr)); grid-template-rows: 1fr 1fr; }
  .figure { padding-block: 22px; }
  .figure--lead { grid-column: 1; grid-row: 1 / span 2; grid-template-columns: auto minmax(0, 1fr); }
  .figure--lead .figure__value { grid-area: 2 / 1 / auto / -1; }
  .channels { grid-area: 3 / 1 / auto / -1; align-self: auto; margin-top: 16px; }
}
@media (prefers-reduced-motion: reduce) {
  .figure__value > span:not(.dash-skel) { animation: none; }
  .channel__bar::after { transition: none; }
}
@keyframes roll-in { from { transform: translateY(70%); opacity: 0; } }
</style>
