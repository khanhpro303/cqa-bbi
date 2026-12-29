<!--
  Where a Messenger customer came from and what happened since: one line above the
  conversation, and the whole story under it. The line never scrolls; the story does.
-->
<template>
  <div v-if="available" class="journey-panel" :class="{ 'is-open': expanded }">
    <div class="journey-head">
      <span class="journey-icon"><v-icon size="18" aria-hidden="true">mdi-map-marker-path</v-icon></span>
      <!-- The whole line is this button. -->
      <button :id="`${panelId}-title`" type="button" class="journey-toggle" :aria-expanded="expanded" :aria-controls="panelId" @click="expanded = !expanded">{{ t('journey_title') }}</button>
      <div v-if="hasTags" class="journey-tags" role="group" :aria-label="t('journey_summary')">
        <span v-if="summary.classification" class="cqa-pill" :class="`is-${classificationTone(summary.classification)}`">{{ classificationLabel(summary.classification) }}</span>
        <span v-if="summary.latest_referral?.ad_id" class="journey-tag" :title="summary.latest_referral.ad_id">{{ referralLabel(summary.latest_referral) }}</span>
        <span v-for="label in summary.labels" :key="label" class="journey-tag"><v-icon size="12" aria-hidden="true">mdi-tag-outline</v-icon><span>{{ label }}</span></span>
      </div>
      <time v-if="summary.last_observed_at" class="journey-updated" :datetime="summary.last_observed_at">{{ t('journey_updated', { time: formatTime(summary.last_observed_at) }) }}</time>
      <v-icon class="journey-chevron" size="18" aria-hidden="true">mdi-chevron-down</v-icon>
    </div>

    <v-expand-transition>
      <div v-show="expanded" :id="panelId" class="journey-detail" role="region" :aria-labelledby="`${panelId}-title`" tabindex="0">
        <div v-if="loading" class="journey-state" role="status">
          <v-progress-circular indeterminate size="18" width="2" color="primary" aria-hidden="true" />
          <span>{{ t('journey_loading') }}</span>
        </div>
        <div v-else-if="error" class="journey-state">
          <span role="alert">{{ t('journey_load_error') }}</span>
          <v-btn size="small" variant="tonal" class="text-none" prepend-icon="mdi-refresh" @click="load(true)">{{ t('retry') }}</v-btn>
        </div>
        <div v-else class="journey-body">
          <dl class="journey-facts">
            <div v-for="source in sources" :key="source.title">
              <dt>{{ t(source.title) }}</dt>
              <dd><strong :title="source.of?.ad_id || undefined">{{ referralLabel(source.of) }}</strong></dd>
              <dd v-if="referralTime(source.of)"><time :datetime="referralTime(source.of)">{{ formatTime(referralTime(source.of)) }}</time></dd>
            </div>
            <div v-if="summary.labels?.length">
              <dt>{{ t('journey_labels') }}</dt>
              <dd class="journey-labels"><span v-for="label in summary.labels" :key="label" class="cqa-pill is-quiet">{{ label }}</span></dd>
            </div>
          </dl>

          <div class="journey-story">
            <RunTimeline v-if="events.length" rising :label="t('journey_title')" :runs="runs">
              <template #default="{ index }">
                <div class="journey-event">
                  <strong>{{ eventTitle(story[index]!) }}</strong>
                  <span v-if="eventDetail(story[index]!)">{{ eventDetail(story[index]!) }}</span>
                </div>
              </template>
            </RunTimeline>
            <div v-else class="journey-state">
              <v-icon size="18" aria-hidden="true">mdi-timeline-outline</v-icon>
              <span>{{ t(canLoadMore ? 'journey_page_empty' : 'journey_empty') }}</span>
            </div>
            <div v-if="canLoadMore" class="journey-more">
              <span v-if="paginationError" role="alert">{{ t('journey_load_more_error') }}</span>
              <v-btn size="small" variant="tonal" class="text-none" :prepend-icon="paginationError ? 'mdi-refresh' : 'mdi-chevron-down'" :loading="loadingMore" @click="loadMore">
                {{ t(paginationError ? 'retry' : 'journey_load_more') }}
              </v-btn>
            </div>
          </div>
        </div>
      </div>
    </v-expand-transition>
  </div>
</template>

<script setup lang="ts">
import axios from 'axios'
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../api'
import {
  journeyPayloadLabels,
  journeyPayloadNumber,
  journeyPayloadText,
  normalizeMessengerJourneyPage,
  type MessengerJourneyEvent,
  type MessengerJourneyReferral,
  type MessengerJourneySummary,
} from '../utils/messenger-journey'
import { newestFirst } from '../utils/qc-evaluation'
import RunTimeline, { type TimelineRun } from './messages/RunTimeline.vue'

const props = defineProps<{ tenantId: string; conversationId: string }>()
const { t, locale } = useI18n()
const available = ref(true)
const expanded = ref(false)
const loading = ref(false)
const loadingMore = ref(false)
const error = ref(false)
const paginationError = ref(false)
const summary = ref<MessengerJourneySummary>({ labels: [] })
const events = ref<MessengerJourneyEvent[]>([])
const nextCursor = ref('')
const hasMore = ref(false)
let requestVersion = 0

const panelId = computed(() => `messenger-journey-${props.conversationId}`)
const canLoadMore = computed(() => hasMore.value && Boolean(nextCursor.value))
const looks: Record<string, Pick<TimelineRun, 'tone' | 'icon'>> = {
  referral: { icon: 'mdi-bullhorn-outline', tone: 'primary' },
  labels: { icon: 'mdi-tag-outline', tone: 'info' },
  classification: { icon: 'mdi-filter-outline', tone: 'warning' },
  order: { icon: 'mdi-package-variant-closed', tone: 'success' },
  deletion: { icon: 'mdi-delete-outline', tone: 'error' },
}
/** When it happened, which may be long before it was written down here. */
const happened = (event: MessengerJourneyEvent) => event.occurred_at || event.observed_at
/** From the beginning on. */
const story = computed(() => [...events.value].sort((left, right) => newestFirst(happened(right), happened(left))))
const runs = computed(() => story.value.map((event): TimelineRun => ({ id: event.event_id, at: happened(event), ...(looks[event.kind] ?? { icon: 'mdi-circle-small', tone: 'quiet' }) })))
const hasTags = computed(() => !!(summary.value.classification || summary.value.labels?.length || summary.value.latest_referral?.ad_id))
/** One source is not told twice. */
const sources = computed(() => {
  const { first_referral: first, latest_referral: latest } = summary.value
  if (referralLabel(first) === referralLabel(latest) && referralTime(first) === referralTime(latest)) return [{ title: 'journey_only_source', of: latest }]
  return [{ title: 'journey_first_source', of: first }, { title: 'journey_latest_source', of: latest }]
})

async function load(force = false) {
  if (!props.tenantId || !props.conversationId || (loading.value && !force)) return
  const version = ++requestVersion
  loading.value = true
  error.value = false
  try {
    const response = await api.get(`/tenants/${props.tenantId}/conversations/${props.conversationId}/journey`, { params: { limit: 20 } })
    if (version !== requestVersion) return
    const page = normalizeMessengerJourneyPage(response.data)
    available.value = true
    summary.value = page.summary
    events.value = page.events
    nextCursor.value = page.next_cursor
    hasMore.value = page.has_more
  } catch (cause) {
    if (version !== requestVersion) return
    if (axios.isAxiosError(cause) && cause.response?.status === 404) {
      available.value = false
      return
    }
    available.value = true
    error.value = true
  } finally {
    if (version === requestVersion) loading.value = false
  }
}

async function loadMore() {
  if (!canLoadMore.value || loadingMore.value) return
  const version = requestVersion
  loadingMore.value = true
  paginationError.value = false
  try {
    const response = await api.get(`/tenants/${props.tenantId}/conversations/${props.conversationId}/journey`, {
      params: { limit: 20, after: nextCursor.value },
    })
    if (version !== requestVersion) return
    const page = normalizeMessengerJourneyPage(response.data)
    const seen = new Set(events.value.map(event => event.event_id))
    events.value.push(...page.events.filter(event => !seen.has(event.event_id)))
    nextCursor.value = page.next_cursor
    hasMore.value = page.has_more
  } catch {
    if (version === requestVersion) paginationError.value = true
  } finally {
    if (version === requestVersion) loadingMore.value = false
  }
}

function shortId(value: string): string {
  return value.length > 16 ? `${value.slice(0, 8)}…${value.slice(-4)}` : value
}

function formatTime(value?: string): string {
  if (!value) return ''
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return ''
  return new Intl.DateTimeFormat(locale.value, { dateStyle: 'short', timeStyle: 'short' }).format(date)
}

function referralTime(value?: MessengerJourneyReferral | null): string {
  return value?.occurred_at || value?.observed_at || ''
}

function referralLabel(value?: MessengerJourneyReferral | null): string {
  if (!value) return t('journey_unknown_source')
  if (value.ad_id) return `${t('journey_ad')} ${shortId(value.ad_id)}`
  return value.ref || value.source || t('journey_unknown_source')
}

function classificationLabel(value: string): string {
  const key = `journey_classification_${value}`
  const translated = t(key)
  return translated === key ? value : translated
}

function classificationTone(value: string): string {
  return { qualified: 'success', unqualified: 'error', potential: 'warning', conflict: 'warning' }[value] ?? 'quiet'
}

function eventTitle(event: MessengerJourneyEvent): string {
  const key = `journey_event_${event.kind}`
  const translated = t(key)
  return translated === key ? event.kind : translated
}

function eventDetail(event: MessengerJourneyEvent): string {
  const payload = event.payload
  switch (event.kind) {
    case 'referral': {
      const adId = journeyPayloadText(payload, 'ad_id')
      return adId ? `${t('journey_ad')} ${shortId(adId)}` : journeyPayloadText(payload, 'ref') || journeyPayloadText(payload, 'source')
    }
    case 'labels':
      return journeyPayloadLabels(payload).join(', ') || t('journey_no_labels')
    case 'classification':
      return classificationLabel(journeyPayloadText(payload, 'classification'))
    case 'order': {
      const status = journeyPayloadText(payload, 'status')
      const reference = journeyPayloadText(payload, 'order_ref')
      const value = journeyPayloadNumber(payload, 'value_vnd')
      const amount = value == null ? '' : new Intl.NumberFormat(locale.value, { style: 'currency', currency: 'VND', maximumFractionDigits: 0 }).format(value)
      return [reference, status, amount].filter(Boolean).join(' · ')
    }
    case 'deletion':
      return t('journey_deletion_detail')
    default:
      return ''
  }
}

watch(() => [props.tenantId, props.conversationId] as const, () => {
  requestVersion += 1
  loading.value = false
  loadingMore.value = false
  available.value = true
  expanded.value = false
  error.value = false
  paginationError.value = false
  summary.value = { labels: [] }
  events.value = []
  nextCursor.value = ''
  hasMore.value = false
  void load()
}, { immediate: true })
</script>

<style scoped>
.journey-panel {
  container: journey / inline-size;
  display: flex;
  flex-direction: column;
  min-block-size: 0;
  margin: 10px 14px;
  overflow: hidden;
  border: 1px solid var(--cqa-line);
  border-radius: 14px;
  background: rgb(var(--v-theme-surface));
  color: rgb(var(--v-theme-on-surface));
  transition: box-shadow 0.25s ease;
}
.journey-panel.is-open { box-shadow: var(--cqa-shadow-float); }

.journey-head { position: relative; display: grid; flex: none; grid-template: 'icon title chevron' auto 'icon time chevron' auto 'tags tags tags' auto / auto minmax(0, 1fr) auto; align-items: center; column-gap: 10px; padding: 8px 12px; transition: background-color 0.2s ease; }
.journey-head:hover { background: var(--cqa-tint); }
.is-open .journey-head { border-block-end: 1px solid var(--cqa-line); }
.journey-icon { grid-area: icon; display: grid; place-items: center; inline-size: 32px; block-size: 32px; border-radius: 10px; background: rgba(var(--v-theme-primary), 0.1); color: rgb(var(--v-theme-primary)); }
.journey-toggle { grid-area: title; justify-self: start; padding: 0; border: 0; background: none; color: inherit; font: inherit; font-size: 0.875rem; font-weight: 650; line-height: 1.4; text-align: start; white-space: nowrap; cursor: pointer; }
.journey-toggle::after { content: ''; position: absolute; inset: 0; border-radius: 13px; }
.journey-toggle:focus-visible { outline: none; }
.journey-toggle:focus-visible::after, .journey-detail:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: -2px; }
.journey-updated { grid-area: time; color: var(--cqa-muted); font-size: 0.75rem; font-variant-numeric: tabular-nums; }
.journey-chevron { grid-area: chevron; color: var(--cqa-muted); transition: rotate 0.25s ease; }
.is-open .journey-chevron { rotate: 180deg; }
/* One line of them; what does not fit is in the story below. */
.journey-tags { grid-area: tags; display: flex; flex-wrap: wrap; gap: 6px; max-block-size: 24px; margin-block-start: 8px; overflow: hidden; }
.journey-tag { display: inline-flex; align-items: center; gap: 4px; max-inline-size: 100%; block-size: 24px; padding-inline: 9px; border: 1px solid var(--cqa-line); border-radius: 12px; color: var(--cqa-muted); font-size: 0.75rem; font-weight: 500; white-space: nowrap; }
.journey-tag > span { min-inline-size: 0; overflow: hidden; text-overflow: ellipsis; }
@container journey (min-width: 620px) {
  .journey-head { grid-template: 'icon title tags time chevron' auto / auto auto minmax(0, 1fr) auto auto; column-gap: 12px; }
  .journey-tags { margin-block-start: 0; }
}

.journey-detail { flex: 0 1 auto; min-block-size: 0; padding: 14px; overflow-y: auto; overscroll-behavior: contain; }
.journey-body { display: grid; gap: 16px; }
.journey-facts { display: grid; grid-template-columns: repeat(auto-fit, minmax(min(100%, 160px), 1fr)); align-content: start; gap: 14px; margin: 0; padding: 12px 14px; border-radius: 12px; background: var(--cqa-tint); }
.journey-facts > div { min-inline-size: 0; }
.journey-facts dt { margin-block-end: 2px; color: var(--cqa-muted); font-size: 0.75rem; }
.journey-facts dd { margin: 0; font-size: 0.875rem; line-height: 1.45; overflow-wrap: anywhere; }
.journey-facts strong { font-weight: 600; }
.journey-facts time { color: var(--cqa-muted); font-size: 0.75rem; font-variant-numeric: tabular-nums; }
.journey-facts .journey-labels { display: flex; flex-wrap: wrap; gap: 6px; margin-block-start: 4px; }
.journey-story { display: grid; align-content: start; gap: 12px; min-inline-size: 0; }
.journey-event { display: grid; gap: 2px; font-size: 0.875rem; line-height: 1.45; overflow-wrap: anywhere; }
.journey-event strong { font-weight: 600; }
.journey-event span { color: var(--cqa-muted); }
/* What is known of the customer stays beside the story. */
@container journey (min-width: 620px) {
  .journey-body { grid-template-columns: minmax(200px, 260px) minmax(0, 1fr); gap: 24px; }
  .journey-facts { position: sticky; inset-block-start: 0; grid-template-columns: minmax(0, 1fr); align-self: start; }
}

.journey-state, .journey-more { display: flex; flex-wrap: wrap; align-items: center; gap: 10px; color: var(--cqa-muted); font-size: 0.8125rem; }
@media (prefers-reduced-motion: reduce) { .journey-panel, .journey-head, .journey-chevron { transition: none; } }
</style>
