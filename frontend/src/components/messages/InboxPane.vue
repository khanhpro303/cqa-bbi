<!--
  The conversations of every channel, newest first. The bar with the views says how many
  wait; rows glide to their new place when something comes in, and the mark of the open
  one glides from row to row. Folded, only the faces stay; resting the pointer on them
  brings the rest back over the conversation.
-->
<template>
  <section class="inbox" :class="{ 'is-folded': folded && !peeking, 'is-peeking': folded && peeking }" data-guide="messages" :aria-label="t('msg_inbox')" @pointerenter="arrive" @pointerleave="depart" @focusin="onFocus" @focusout="onBlur">
    <div class="inbox-body">
      <header class="inbox-head">
        <v-btn v-if="folded" class="inbox-unfold" icon variant="text" size="40" :aria-label="t('msg_inbox_show')" :title="t('msg_inbox_show')" :aria-expanded="peeking" @click="peeking = !peeking"><v-icon size="22">mdi-forum-outline</v-icon></v-btn>
        <!-- What the bar with the views says, in the room that is left. -->
        <div v-if="folded" class="inbox-sums" aria-hidden="true">
          <span v-if="store.counts.unread"><v-icon size="16">mdi-email-outline</v-icon>{{ store.counts.unread > 99 ? '99+' : store.counts.unread }}</span>
          <span v-if="store.counts.waiting"><v-icon size="16">mdi-reply-outline</v-icon>{{ store.counts.waiting > 99 ? '99+' : store.counts.waiting }}</span>
        </div>
        <nav v-if="store.groupUnread || filters.group" class="inbox-groups" :aria-label="t('msg_groups')">
          <button v-for="group in groups" :key="group.value" type="button" :title="group.hint" :aria-pressed="filters.group === group.value" :data-testid="`inbox-group-${group.value || 'all'}`" @click="chooseGroup(group.value)">
            {{ group.title }}<span v-if="group.unread" :aria-label="t('msg_group_unread', { count: group.unread })">{{ group.unread > 99 ? '99+' : group.unread }}</span>
          </button>
        </nav>
        <div class="cqa-tools inbox-tools">
          <v-text-field v-model="search" :placeholder="t('msg_search')" :aria-label="t('msg_search')" prepend-inner-icon="mdi-magnify" clearable density="compact" variant="outlined" hide-details />
          <v-btn class="inbox-tool" :class="{ 'is-on': showFilters }" icon variant="outlined" rounded="lg" aria-controls="messages-filters" :aria-expanded="showFilters" :aria-label="folding ? `${t('filter')} (${folding})` : t('filter')" :title="t('filter')" data-testid="messages-filter-toggle" @click="showFilters = !showFilters">
            <v-icon size="20">mdi-filter-variant</v-icon>
            <span v-if="folding" class="inbox-tool__count" aria-hidden="true">{{ folding }}</span>
          </v-btn>
          <v-btn v-if="canExport" class="inbox-tool" icon variant="outlined" rounded="lg" :aria-label="t('msg_export')" :title="t('msg_export')" data-testid="messages-export" @click="emit('export')"><v-icon size="20">mdi-export</v-icon></v-btn>
        </div>
        <div class="inbox-views" role="group" :aria-label="t('msg_views')" :style="{ '--at': views.findIndex(v => v.value === filters.view) }">
          <button v-for="view in views" :key="view.value" type="button" :aria-pressed="filters.view === view.value" :data-testid="`inbox-view-${view.value}`" @click="set({ view: view.value })">
            {{ view.title }}<span v-if="view.count" class="inbox-views__count">{{ view.count > 99 ? '99+' : view.count }}</span>
          </button>
        </div>
        <div class="inbox-kinds" role="group" :aria-label="t('channel_type')">
          <button v-if="store.ownZalo || filters.own" type="button" class="inbox-kind" :title="t('msg_zalo_mine_hint')" :aria-pressed="filters.own" data-testid="inbox-own" @click="set({ own: !filters.own, kind: '', channel: '' })">
            <ChannelAvatar channel-type="zalo_oa" size="18" aria-hidden="true" />
            <span class="inbox-kind__name">{{ t('msg_zalo_mine') }}</span>
          </button>
          <button v-for="kind in shownKinds" :key="kind.value" type="button" class="inbox-kind" :title="kind.title" :aria-pressed="filters.kind === kind.value" @click="set({ kind: filters.kind === kind.value ? '' : kind.value, own: false, channel: '' })">
            <ChannelAvatar :channel-type="kind.value" size="18" aria-hidden="true" />
            <span class="inbox-kind__name">{{ kind.title }}</span>
          </button>
        </div>
        <v-expand-transition>
          <div v-show="showFilters" id="messages-filters">
            <div class="inbox-filters">
              <ChannelSelect :model-value="filters.channel || null" :items="channels" :label="t('msg_channel')" clearable density="compact" variant="outlined" hide-details @update:model-value="set({ channel: $event || '', own: filters.own && !$event })" />
              <v-select :model-value="filters.verdict || null" :items="verdicts" :label="t('evaluate')" clearable density="compact" variant="outlined" hide-details @update:model-value="set({ verdict: $event || '' })" />
            </div>
          </div>
        </v-expand-transition>
      </header>

      <div ref="scroller" class="inbox-list" :aria-busy="loading" @scroll.passive="onScroll">
        <v-progress-linear v-if="loading && rows.length" class="inbox-progress" indeterminate color="primary" height="2" />
        <p v-if="offline" class="inbox-offline" role="status"><v-icon size="15" aria-hidden="true">mdi-wifi-off</v-icon>{{ t('msg_offline') }}</p>
        <div v-if="rows.length" class="inbox-rows">
          <span v-if="mark" class="inbox-mark" :class="{ 'is-still': !gliding }" :style="{ height: `${mark.height}px`, transform: `translateY(${mark.top}px)` }" aria-hidden="true" />
          <TransitionGroup :name="gliding ? 'row' : 'still'" tag="ul" @keydown.down.prevent="step(1)" @keydown.up.prevent="step(-1)" @after-enter="place" @after-leave="place">
            <li v-for="row in rows" :key="row.id">
              <InboxRow :row="row" :open="row.id === openId" :avatar-url="avatarOf(row)" :photo="photoOf?.(row.id)" :verdict="evaluated[row.id]" :draft="store.drafts[row.id]" :folded="folded && !peeking" @open="emit('open', row.id, $event)" />
            </li>
          </TransitionGroup>
          <div v-if="store.cursor" class="inbox-more"><BotWaiting v-if="loadingMore" /></div>
          <p v-else-if="rows.length > 12" class="inbox-end">{{ t('msg_list_end') }}</p>
        </div>
        <div v-else-if="loading" class="inbox-ghosts" role="status"><span v-for="n in 8" :key="n" aria-hidden="true"><i /><b /><b /></span><span class="d-sr-only">{{ t('loading') }}</span></div>
        <div v-else-if="failed" class="cqa-empty">
          <v-icon size="36" aria-hidden="true">mdi-cloud-off-outline</v-icon>
          <span>{{ t('msg_list_failed') }}</span>
          <v-btn variant="tonal" size="small" class="text-none" @click="emit('reload')">{{ t('retry') }}</v-btn>
        </div>
        <div v-else class="cqa-empty">
          <v-icon size="36" aria-hidden="true">{{ empty.icon }}</v-icon>
          <span>{{ t(empty.text, { name: filters.search }) }}</span>
          <v-btn v-if="empty.connect" variant="tonal" color="primary" size="small" class="text-none" :to="channelsPage">{{ t('go_to_channels') }}</v-btn>
        </div>
      </div>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, useTemplateRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { GROUP_KINDS, useConversationStore, type Conversation, type GroupKind, type InboxView } from '../../stores/conversations'
import { useAfterTyping } from '../../composables/useAfterTyping'
import BotWaiting from '../BotWaiting.vue'
import ChannelAvatar from '../channels/ChannelAvatar.vue'
import ChannelSelect from '../channels/ChannelSelect.vue'
import InboxRow from './InboxRow.vue'

export interface InboxFilters { view: InboxView; kind: string; /** Only the chats of the person's own Zalo. */ own: boolean; /** Only the Zalo groups of one kind. */ group: GroupKind | ''; channel: string; verdict: string; search: string }

const props = defineProps<{
  openId: string
  /** The open conversation, when the list does not hold it (a link led there). */
  extra?: Conversation
  kinds: { title: string; value: string }[]
  channels: { title: string; value: string; channel_type: string; avatar_url: string }[]
  evaluated: Record<string, string>
  avatarOf: (row: Conversation) => string
  /** The photo of who a conversation is with; '' when there is none. */
  photoOf?: (id: string) => string
  loading: boolean
  loadingMore: boolean
  failed: boolean
  /** Nothing new can come in: the line to the server is cut. */
  offline: boolean
  /** Only the faces fit. */
  folded: boolean
  canExport: boolean
  /** Where channels are connected; '' for who may not. */
  channelsPage: string
}>()
const emit = defineEmits<{ open: [id: string, keys: boolean]; more: []; reload: []; export: [] }>()
const filters = defineModel<InboxFilters>('filters', { required: true })
const { t } = useI18n()
const store = useConversationStore()

const set = (change: Partial<InboxFilters>) => { filters.value = { ...filters.value, ...change } }
const search = ref<string | null>(filters.value.search)
useAfterTyping([search], () => { set({ search: search.value?.trim() ?? '' }) }, 300)
const folding = computed(() => [filters.value.channel, filters.value.verdict].filter(Boolean).length)
/** The channel and the evaluation are folded behind a button, open when a link comes with one. */
const showFilters = ref(!!filters.value.channel)

const views = computed(() => [
  { value: 'all' as const, title: t('all'), count: 0 },
  { value: 'unread' as const, title: t('msg_view_unread'), count: store.counts.unread },
  { value: 'waiting' as const, title: t('msg_view_waiting'), count: store.counts.waiting },
])
const groups = computed(() => [
  { value: '' as const, title: t('msg_group_all'), hint: t('msg_group_all_hint'), unread: 0 },
  ...GROUP_KINDS.map(value => ({ value, title: t(`msg_group_${value}`), hint: t(`msg_group_${value}_hint`), unread: store.groupUnread?.[value] ?? 0 })),
])
/** Only Zalo has groups here. */
const hasGroups = (kind: string) => kind === 'zalo_oa' || kind === 'personal_zalo_import'
const shownKinds = computed(() => (filters.value.group ? props.kinds.filter(kind => hasGroups(kind.value)) : props.kinds))
function chooseGroup(group: GroupKind | '') {
  const { kind, channel } = filters.value
  const type = kind || props.channels.find(item => item.value === channel)?.channel_type
  // A choice that leaves no group would leave an empty list.
  set({ group, ...(group && type && !hasGroups(type) ? { kind: '', channel: '' } : {}) })
}
const verdicts = computed(() => [
  { title: t('filter_evaluated'), value: 'evaluated' },
  { title: t('filter_not_evaluated'), value: 'not_evaluated' },
  { title: t('filter_pass'), value: 'PASS' },
  { title: t('filter_fail'), value: 'FAIL' },
])
const rows = computed(() => (props.extra ? [props.extra, ...store.conversations] : store.conversations))
const empty = computed(() => {
  const { view, kind, own, group, search: words } = filters.value
  if (group && view === 'all' && !kind && !own && !words && !folding.value) return { icon: 'mdi-account-group-outline', text: `msg_empty_${group}`, connect: false }
  if (group || kind || own || words || folding.value) return { icon: 'mdi-text-box-search-outline', text: words && !group && !kind && !own && !folding.value ? 'msg_empty_search' : 'msg_empty_filtered', connect: false }
  if (view !== 'all') return { icon: 'mdi-check-circle-outline', text: `msg_empty_${view}`, connect: false }
  return { icon: 'mdi-message-text-outline', text: 'msg_empty_desc', connect: !!props.channelsPage }
})

// ---------- Moving ----------
const scroller = useTemplateRef('scroller')
/** Rows glide only when the list changed under the reader, not when they asked for another one. */
const gliding = ref(false)
watch(filters, () => { gliding.value = false })
const mark = ref<{ top: number; height: number } | null>(null)
function place() {
  const row = scroller.value?.querySelector<HTMLElement>('.inbox-row.is-open')?.parentElement
  mark.value = row ? { top: row.offsetTop, height: row.offsetHeight } : null
}
watch(() => [rows.value, props.openId], () => {
  place()
  // Only once the rows are there: the first ones simply appear.
  requestAnimationFrame(() => { gliding.value = !props.loading && rows.value.length > 0 })
}, { flush: 'post' })
watch(() => props.loading, loading => { if (!loading) requestAnimationFrame(() => { gliding.value = rows.value.length > 0 }) })
onMounted(() => { void nextTick(place) })

/** The arrows go from row to row. */
function step(by: number) {
  const all = [...scroller.value?.querySelectorAll<HTMLElement>('.inbox-row') ?? []]
  all[all.indexOf(document.activeElement as HTMLElement) + by]?.focus()
}

function onScroll() {
  const box = scroller.value
  if (box && store.cursor && !props.loadingMore && box.scrollHeight - box.scrollTop - box.clientHeight < 600) emit('more')
}

// ---------- Folded ----------
const peeking = ref(false)
let timer = 0
function arrive(event: PointerEvent) {
  clearTimeout(timer)
  // The pointer must mean it: passing by unfolds nothing.
  if (props.folded && event.pointerType === 'mouse') timer = window.setTimeout(() => { peeking.value = true }, 160)
}
function depart(event: PointerEvent) {
  clearTimeout(timer)
  if (event.pointerType === 'mouse') timer = window.setTimeout(() => { if (!document.querySelector('.v-overlay--active')) peeking.value = false }, 240)
}
function onFocus(event: FocusEvent) { if (props.folded && (event.target as HTMLElement).matches('input, :focus-visible')) peeking.value = true }
function onBlur(event: FocusEvent) { if (event.relatedTarget && !(event.currentTarget as HTMLElement).contains(event.relatedTarget as Node)) peeking.value = false }
watch(() => [props.folded, props.openId], () => { peeking.value = false })
onBeforeUnmount(() => clearTimeout(timer))
</script>

<style scoped>
.inbox { --inbox-ease: cubic-bezier(0.2, 0.8, 0.2, 1); position: relative; z-index: 3; flex: none; inline-size: var(--inbox-width); min-block-size: 0; transition: inline-size 0.42s var(--inbox-ease); }
/* What it holds keeps its width while the pane folds, so nothing in it wraps anew. */
.inbox-body { position: absolute; inset: 0 auto 0 0; display: flex; flex-direction: column; inline-size: var(--inbox-wide); max-inline-size: 100%; overflow: hidden; border-inline-end: 1px solid var(--cqa-line); background: rgb(var(--v-theme-surface)); transition: max-inline-size 0.42s var(--inbox-ease), box-shadow 0.3s ease; }
.is-peeking .inbox-body { max-inline-size: var(--inbox-wide); box-shadow: 18px 0 40px -24px rgba(15, 23, 42, 0.45); }

.inbox-head { container: inbox-head / inline-size; position: relative; flex: none; inline-size: var(--inbox-wide); border-block-end: 1px solid var(--cqa-line); }
.inbox-head > :not(.inbox-unfold, .inbox-sums) { transition: opacity 0.22s ease; }
.is-folded .inbox-head > :not(.inbox-unfold, .inbox-sums) { opacity: 0; visibility: hidden; transition: opacity 0.18s ease, visibility 0s 0.18s; }
.inbox-unfold { position: absolute; inset: 14px auto auto 18px; opacity: 0; visibility: hidden; transition: opacity 0.2s ease; }
.is-folded .inbox-unfold { z-index: 1; opacity: 1; visibility: visible; transition-delay: 0.14s; }
.inbox-sums { position: absolute; inset: 66px auto auto 0; display: grid; justify-items: center; gap: 6px; inline-size: 75px; color: var(--cqa-muted); font-size: 0.8125rem; font-weight: 650; font-variant-numeric: tabular-nums; opacity: 0; pointer-events: none; transition: opacity 0.2s ease; }
.inbox-sums span { display: flex; align-items: center; gap: 5px; }
.is-folded .inbox-sums { opacity: 1; transition-delay: 0.2s; }
.inbox-tools { gap: 8px; padding: 14px 14px 10px; }
.inbox-tool.v-btn { position: relative; flex: none; inline-size: 40px; color: var(--cqa-muted); }
.inbox-tool.is-on { border-color: rgba(var(--v-theme-primary), 0.4); background: rgba(var(--v-theme-primary), 0.08); color: rgb(var(--v-theme-primary)); }
.inbox-tool__count { position: absolute; inset-block-start: -7px; inset-inline-end: -7px; min-inline-size: 18px; padding-inline: 5px; border-radius: 9px; background: rgb(var(--v-theme-primary)); color: rgb(var(--v-theme-on-primary)); font-size: 0.6875rem; font-weight: 700; line-height: 18px; }

/* Which chats: with colleagues, with customers, or not sorted yet. */
.inbox-groups { display: flex; padding: 6px 8px 0; border-block-end: 1px solid var(--cqa-line); }
.inbox-groups button { position: relative; display: flex; flex: 1 0 auto; align-items: center; justify-content: center; gap: 4px; block-size: 40px; padding: 0 5px; border: 0; background: none; color: var(--cqa-muted); font: inherit; font-size: 0.8125rem; font-weight: 600; white-space: nowrap; cursor: pointer; transition: color 0.2s ease; }
.inbox-groups button::after { content: ''; position: absolute; inset: auto 5px 0; block-size: 3px; border-radius: 3px 3px 0 0; background: rgb(var(--v-theme-primary)); scale: 0 1; transition: scale 0.28s var(--inbox-ease); }
.inbox-groups button:hover, .inbox-groups button[aria-pressed='true'] { color: rgb(var(--v-theme-on-surface)); }
.inbox-groups button[aria-pressed='true']::after { scale: 1; }
.inbox-groups button:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: -3px; border-radius: 10px; }
.inbox-groups span { min-inline-size: 17px; padding-inline: 4px; border-radius: 9px; background: rgb(var(--v-theme-primary)); color: rgb(var(--v-theme-on-primary)); font-size: 0.6563rem; font-weight: 700; line-height: 17px; text-align: center; font-variant-numeric: tabular-nums; }
/* All four stay in sight: closer together, then two by two. */
@container inbox-head (max-width: 350px) {
  .inbox-groups { padding-inline: 4px; }
  .inbox-groups button { gap: 3px; padding-inline: 3px; font-size: 0.75rem; }
  .inbox-groups button::after { inset-inline: 3px; }
}
@container inbox-head (max-width: 300px) { .inbox-groups { display: grid; grid-template-columns: 1fr 1fr; } }

/* Three views; the plate under the chosen one slides. */
.inbox-views { position: relative; display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); margin-inline: 14px; padding: 3px; border-radius: 12px; background: var(--cqa-tint); }
.inbox-views::before { content: ''; position: absolute; inset: 3px auto 3px 3px; inline-size: calc((100% - 6px) / 3); border-radius: 9px; background: rgb(var(--v-theme-surface)); box-shadow: 0 1px 4px rgba(15, 23, 42, 0.13); transform: translateX(calc(var(--at) * 100%)); transition: transform 0.32s var(--inbox-ease); }
.v-theme--dark .inbox-views::before { background: rgba(var(--v-theme-on-surface), 0.12); }
.inbox-views button { position: relative; display: flex; align-items: center; justify-content: center; gap: 5px; min-inline-size: 0; block-size: 32px; padding: 0 2px; border: 0; border-radius: 9px; background: none; color: var(--cqa-muted); font: inherit; font-size: 0.8125rem; font-weight: 600; white-space: nowrap; cursor: pointer; transition: color 0.2s ease; }
.inbox-views button[aria-pressed='true'] { color: rgb(var(--v-theme-on-surface)); }
.inbox-views button:focus-visible, .inbox-kind:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: -1px; }
.inbox-views__count { min-inline-size: 18px; padding-inline: 5px; border-radius: 9px; background: rgba(var(--v-theme-on-surface), 0.09); color: rgb(var(--v-theme-on-surface)); font-size: 0.6875rem; font-weight: 700; line-height: 18px; font-variant-numeric: tabular-nums; }
.inbox-views button[aria-pressed='true'] .inbox-views__count { background: rgba(var(--v-theme-primary), 0.12); }

.inbox-kinds { display: flex; flex-wrap: wrap; gap: 6px; padding: 10px 14px 11px; }
.inbox-kind { display: inline-flex; flex: none; align-items: center; gap: 5px; block-size: 28px; padding: 0 9px 0 5px; border: 1px solid var(--cqa-line); border-radius: 14px; background: none; color: var(--cqa-muted); font: inherit; font-size: 0.75rem; cursor: pointer; transition: background-color 0.2s ease, border-color 0.2s ease, color 0.2s ease; }
.inbox-kind:hover { background: var(--cqa-tint); }
.inbox-kind[aria-pressed='true'] { border-color: rgba(var(--v-theme-primary), 0.45); background: rgba(var(--v-theme-primary), 0.08); color: rgb(var(--v-theme-on-surface)); font-weight: 600; }
.inbox-kind__name { white-space: nowrap; }
.inbox-filters { display: grid; gap: 10px; padding: 4px 14px 14px; }
.inbox-filters > * { min-inline-size: 0; }

.inbox-list { position: relative; flex: 1 1 0; inline-size: var(--inbox-wide); max-inline-size: 100%; min-block-size: 0; overflow: hidden auto; overscroll-behavior: contain; }
.is-folded .inbox-list { scrollbar-width: none; }
.is-folded .inbox-list::-webkit-scrollbar { display: none; }
.inbox-progress.v-progress-linear { position: sticky; inset-block-start: 0; z-index: 2; margin-block-end: -2px; }
.inbox-offline { display: flex; align-items: center; justify-content: center; gap: 6px; margin: 0; padding: 6px 12px; background: rgba(var(--v-theme-warning), 0.14); font-size: 0.7813rem; }
.inbox-rows { position: relative; inline-size: calc(var(--inbox-wide) - 1px); padding: 6px 4px; }
.inbox-rows ul { margin: 0; padding: 0; list-style: none; }
.inbox-rows li { padding-block: 1px; }
.inbox-mark { position: absolute; inset: 0 4px auto; border-radius: 12px; background: rgba(var(--v-theme-primary), 0.09); transition: transform 0.36s var(--inbox-ease), height 0.2s ease; }
.inbox-mark.is-still { transition: none; }
.is-folded .inbox-mark { inline-size: 68px; }
.inbox-more { display: grid; place-items: center; block-size: 52px; }
.inbox-end { margin: 0; padding: 14px; color: var(--cqa-muted); font-size: 0.7813rem; text-align: center; }

.inbox-ghosts { display: grid; gap: 4px; padding: 10px 4px; }
.inbox-ghosts > span:not(.d-sr-only) { display: grid; grid-template: 1fr 1fr / 46px 1fr; gap: 7px 12px; align-items: center; padding: 10px 12px 10px 11px; }
.inbox-ghosts i { grid-row: 1 / -1; block-size: 46px; border-radius: 50%; background: rgba(var(--v-theme-on-surface), 0.08); }
.inbox-ghosts b { block-size: 10px; inline-size: 62%; border-radius: 5px; background: rgba(var(--v-theme-on-surface), 0.08); }
.inbox-ghosts b:last-child { inline-size: 88%; }

.row-move { transition: transform 0.42s var(--inbox-ease); }
.row-enter-active { transition: opacity 0.3s ease, transform 0.42s var(--inbox-ease); }
.row-enter-from { opacity: 0; transform: translateY(-14px); }
.row-leave-active { position: absolute; inset-inline: 4px; opacity: 0; }
@media (pointer: coarse) {
  .inbox-tool.v-btn { inline-size: 44px; block-size: 44px; }
  .inbox-views button { block-size: 40px; }
  .inbox-groups button { block-size: 44px; }
  /* One line, however many channels there are: the rest is a swipe away. */
  .inbox-kinds { flex-wrap: nowrap; overflow-x: auto; overscroll-behavior-x: contain; scrollbar-width: none; }
  .inbox-kinds::-webkit-scrollbar { display: none; }
  .inbox-kind { block-size: 38px; border-radius: 19px; padding-inline: 9px 13px; }
}
@media (prefers-reduced-motion: no-preference) {
  .inbox-ghosts > span { animation: inbox-ghost 1.1s ease-in-out infinite alternate; }
  .inbox-ghosts > span:nth-child(even) { animation-delay: 0.25s; }
}
@keyframes inbox-ghost { to { opacity: 0.45; } }
@media (prefers-reduced-motion: reduce) {
  .inbox, .inbox-body, .inbox-head > *, .inbox-views::before, .inbox-groups button::after, .inbox-mark, .row-move, .row-enter-active { transition: none !important; }
}
</style>
