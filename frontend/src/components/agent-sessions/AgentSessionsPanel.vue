<template>
  <!-- Every run of the agents: the list beside the run that is open, the way a
       coding agent shows its sessions. On a phone, one at a time. -->
  <div ref="panel" class="as" data-testid="agent-sessions-panel">
    <div class="cqa-floating as-desk" :class="{ 'has-open': !!selectedId, 'is-phone': phone, 'is-single': single }">
      <section class="as-side" :aria-label="$t('as_list_label')" data-testid="sessions-list">
        <SessionListHead
          v-model:q="filters.q"
          v-model:source="filters.source"
          v-model:agent="filters.agent"
          v-model:state="filters.state"
          :tr="tr"
          :sources="sources"
          :agents="agents"
          :loading="loading"
          :can-edit="canEdit"
          :can-review="canReview"
          :can-create-browser="canCreateBrowser"
          :config-subtitle="configSubtitle"
          @create="openCreate"
          @refresh="reload"
          @select-mode="startSelect"
          @delete-matching="deleteMatchingDialog = true"
          @retention="retentionDialog = true"
          @load-grants="loadGrants()"
          @open-agent="(id: string) => $emit('open-agent', id)"
        />
        <SmoothFold :open="selecting">
          <div class="as-picking" data-testid="sessions-select-bar">
            <div class="as-picking-line">
              <strong>{{ $t('as_selected', { n: selected.length }) }}</strong>
              <v-btn size="small" variant="text" class="text-none" :disabled="!pickableIds.length" data-testid="sessions-select-all" @click="selectAll">
                {{ allSelected ? $t('as_select_none') : $t('as_select_all') }}
              </v-btn>
              <v-btn v-if="selectMode === 'review'" size="small" color="primary" variant="flat" class="text-none" :disabled="!selected.length || selected.length > MAX_REVIEW" data-testid="sessions-review-selected" @click="askReview(pickedSessions())">
                {{ $t('as_review') }}
              </v-btn>
              <v-btn v-else size="small" color="error" variant="flat" class="text-none" :disabled="!selected.length" data-testid="sessions-delete-selected" @click="askDelete(selected)">
                {{ $t('delete') }}
              </v-btn>
              <v-btn size="small" variant="text" icon="mdi-close" :aria-label="$t('cancel')" data-testid="sessions-select-stop" @click="stopSelect" />
            </div>
            <p v-if="selectMode === 'review'">{{ $t('as_review_hint', { n: MAX_REVIEW }) }}</p>
          </div>
        </SmoothFold>
        <v-alert v-if="error" type="error" variant="tonal" density="compact" class="ma-3" data-testid="sessions-error">
          {{ error }}
          <template #append><v-btn size="small" variant="text" @click="reload">{{ $t('retry') }}</v-btn></template>
        </v-alert>
        <v-skeleton-loader v-if="loading && !sessions.length" type="list-item-avatar-three-line@6" color="transparent" aria-hidden="true" />
        <div v-else-if="!sessions.length" class="cqa-empty" data-testid="sessions-empty">
          <v-icon size="32">mdi-robot-outline</v-icon>
          <span>{{ filtered ? $t('as_empty_filtered') : $t('as_empty') }}</span>
        </div>
        <SessionList
          v-else
          :sessions="sessions"
          :faces-of="facesOf"
          :open-id="selectedId"
          :now="now"
          :tr="tr"
          :locale="intlLocale"
          :picking="selecting"
          :picked="selected"
          :locked-of="lockedOf"
          :has-more="!!next"
          :loading-more="loadingMore"
          @pick="onRow"
          @more="loadMore"
        />
      </section>

      <section class="as-main" :aria-label="$t('as_timeline')" data-testid="sessions-detail">
        <!-- Without a loaded session (loading, gone) the list is still one tap away on a phone -->
        <v-btn v-if="selectedId && !detail" class="as-back ma-2" variant="text" size="small" prepend-icon="mdi-arrow-left" data-testid="sessions-back" @click="back">
          {{ $t('as_back') }}
        </v-btn>
        <v-alert v-if="detailError" type="warning" variant="tonal" density="compact" class="ma-4 flex-grow-0">
          {{ detailError }}
          <template v-if="!detail" #append><v-btn size="small" variant="text" @click="loadDetail(selectedId)">{{ $t('retry') }}</v-btn></template>
        </v-alert>
        <SessionDetail
          v-if="detail"
          :key="detail.session.id"
          class="as-run"
          fill
          :tenant-id="tenantId"
          :session="detail.session"
          :events="detail.events"
          :pending="!!detail.pending"
          :requester-photo="facesOf(detail.session).requester"
          :group-photo="facesOf(detail.session).group"
          :tr="tr"
          :locale="intlLocale"
          :loading="detailLoading"
          :acting="acting"
          :can-review="canReview"
          @review="askReview([detail.session])"
          @act="act"
          @refresh="refreshAll"
          @delete="askDelete([detail.session.id])"
          @open-agent="(id: string) => $emit('open-agent', id)"
          @back="back"
        />
        <v-progress-linear v-else-if="detailLoading" indeterminate color="primary" />
        <div v-else-if="!selectedId" class="as-blank">
          <v-icon size="40">mdi-timeline-text-outline</v-icon>
          <strong>{{ $t('as_pick') }}</strong>
          <p>{{ $t('as_intro') }}</p>
        </div>
      </section>
    </div>

    <BrowserTaskCreateDialog
      v-model="createDialog"
      :tenant-id="tenantId"
      :agents="agents"
      :grants="grants"
      :loading="grantsLoading"
      :unavailable="browserUnavailable"
      @created="onCreated"
      @notify="(text: string, color?: string) => $emit('notify', text, color)"
    />

    <!-- Delete one run or the ones picked: the server keeps what may not go -->
    <v-dialog :model-value="!!confirmIds.length" max-width="440" @update:model-value="(open: boolean) => { if (!open && !deleting) confirmIds = [] }">
      <v-card data-testid="sessions-confirm-delete">
        <v-card-title class="text-h6">{{ confirmIds.length === 1 ? $t('as_delete_one_title') : $t('as_delete_many_title', { n: confirmIds.length }) }}</v-card-title>
        <v-card-text>{{ $t('as_delete_confirm') }}</v-card-text>
        <v-card-actions>
          <v-spacer />
          <v-btn variant="text" :disabled="deleting" @click="confirmIds = []">{{ $t('cancel') }}</v-btn>
          <v-btn color="error" variant="flat" :loading="deleting" data-testid="sessions-confirm-delete-btn" @click="deleteIds">{{ $t('delete') }}</v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>

    <SessionReviewDialog
      v-if="canReview"
      v-model="reviewDialog"
      :tenant-id="tenantId"
      :sessions="reviewing"
      :can-edit-rules="canEditRules"
      @open="openReviewed"
      @notify="(text: string, color?: string) => $emit('notify', text, color)"
    />
    <SessionDeleteMatchingDialog
      v-if="canEdit"
      v-model="deleteMatchingDialog"
      :tenant-id="tenantId"
      :filters="filterParams()"
      :scope-labels="scopeLabels"
      @deleted="onDeletedMatching"
      @notify="(text: string, color?: string) => $emit('notify', text, color)"
    />
    <SessionRetentionDialog
      v-model="retentionDialog"
      :tenant-id="tenantId"
      :can-edit="canEditRetention ?? false"
      @notify="(text: string, color?: string) => $emit('notify', text, color)"
    />
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, reactive, ref, useTemplateRef, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import api from '../../api'
import { useElementWidth } from '../../composables/useElementWidth'
import { useTenantEventRefresh } from '../../composables/useTenantEvents'
import { useSessionPhotos } from './useSessionPhotos'
import type { Agent } from '../ai-agents/types'
import SessionDetail from './SessionDetail.vue'
import SessionList from './SessionList.vue'
import SessionListHead from './SessionListHead.vue'
import SmoothFold from './SmoothFold.vue'
import BrowserTaskCreateDialog from './BrowserTaskCreateDialog.vue'
import SessionDeleteMatchingDialog from './SessionDeleteMatchingDialog.vue'
import SessionReviewDialog from './SessionReviewDialog.vue'
import SessionRetentionDialog from './SessionRetentionDialog.vue'
import type { AgentSession, BrowserGrant, SessionAction, SessionCursor, SessionEvent, SessionPage, SessionSource } from './types'
import { isActive, reviewable, runtimeLabel, sourceMeta, type Translator } from './sessionFormat'

const PAGE = 30
const POLL_MS = 5000
const SEARCH_DEBOUNCE_MS = 350
// Runs one delete request takes (agentsession.MaxDeleteIDs).
const MAX_DELETE = 200
// Runs the AI reads in one review (agentreview.MaxRuns).
const MAX_REVIEW = 10
// Sent by the backend whenever a recorded run changes (agentsession writer).
const LIVE_EVENT = 'agent_sessions_updated'
// Below it the app is on a phone (Vuetify's md, styles/surfaces.css).
const PHONE = '(max-width: 839.98px)'
// The room the list and a run need side by side.
const TWO_PANES = 720

const props = defineProps<{ tenantId: string, agents: Agent[], canEdit: boolean, canEditRetention?: boolean, canReview?: boolean, canEditRules?: boolean }>()
const emit = defineEmits<{
  (event: 'open-agent', id: string): void
  (event: 'notify', text: string, color?: string): void
  /** On a phone, an open run takes the whole screen. */
  (event: 'reading', open: boolean): void
}>()

const route = useRoute()
const router = useRouter()
const { t, te, locale } = useI18n()
const tr: Translator = {
  t: (key, params) => (params ? t(key, params) : t(key)),
  te: key => te(key),
}
const intlLocale = computed(() => (locale?.value === 'en' ? 'en-US' : 'vi-VN'))

const sessions = ref<AgentSession[]>([])
const sources = ref<SessionSource[]>([])
const next = ref<SessionCursor | null>(null)
// v-text-field's clear button sets q to null.
const filters = reactive<{ q: string | null, source: string, agent: string, state: string }>({ q: '', source: '', agent: '', state: '' })
const loading = ref(false)
const loadingMore = ref(false)
const error = ref('')
const selectedId = ref(typeof route.query?.session === 'string' ? route.query.session : '')
// `pending`: what its row on the list says, until its steps are read.
const detail = ref<{ session: AgentSession, events: SessionEvent[], pending?: boolean } | null>(null)
const { facesOf, askPage } = useSessionPhotos(() => props.tenantId, () => detail.value?.session)
const detailLoading = ref(false)
const detailError = ref('')
const acting = ref('')
const now = ref(Date.now())
const createDialog = ref(false)
const grants = ref<BrowserGrant[]>([])
const grantsLoading = ref(false)
const grantsLoaded = ref(false)
const browserUnavailable = ref(false)
// Picking runs to review or delete: rows toggle instead of opening.
const selectMode = ref<'' | 'review' | 'delete'>('')
const selecting = computed(() => selectMode.value !== '')
const selected = ref<string[]>([])
// The rows picked, as they were: a search may take them off the list.
const pickedRows = new Map<string, AgentSession>()
const confirmIds = ref<string[]>([])
const deleting = ref(false)
const deleteMatchingDialog = ref(false)
const retentionDialog = ref(false)
const reviewDialog = ref(false)
const reviewing = ref<AgentSession[]>([])

let listVersion = 0
let listLoadingVersion = 0
let detailVersion = 0
let detailLoadingVersion = 0
let stopped = false
let pollTimer: number | undefined
let clockTimer: number | undefined
let searchTimer: number | undefined

const filtered = computed(() => !!((filters.q || '').trim() || filters.source || filters.agent || filters.state))
const pickableIds = computed(() => sessions.value.filter(pickable).map(session => session.id))
const allSelected = computed(() => pickableIds.value.length > 0 && pickableIds.value.every(id => selected.value.includes(id)))
// The list's filters in words, for the delete-by-filter confirmation.
const scopeLabels = computed(() => {
  const q = (filters.q || '').trim()
  return [
    filters.source ? sourceMeta(filters.source, tr).label : '',
    filters.agent ? props.agents.find(agent => agent.id === filters.agent)?.name || filters.agent : '',
    filters.state ? t(`as_state_${filters.state}`) : '',
    q ? `“${q}”` : '',
  ].filter(Boolean)
})
const canCreateBrowser = computed(() => props.canEdit && sources.value.some(source => source.key === 'browser' && source.can_create))

function filterParams(): Record<string, string | undefined> {
  return {
    source: filters.source || undefined,
    state: filters.state || undefined,
    agent: filters.agent || undefined,
    q: (filters.q || '').trim() || undefined,
  }
}

function params(before?: SessionCursor | null, limit = PAGE) {
  return {
    ...filterParams(),
    limit,
    before: before?.at,
    before_id: before?.id,
  }
}

function base(): string {
  return `/tenants/${props.tenantId}/agent-sessions`
}

function status(cause: unknown): number | undefined {
  return (cause as { response?: { status?: number } })?.response?.status
}

// Reads the head of the list. A silent refresh keeps as many rows as shown.
async function loadList(silent = false) {
  const version = ++listVersion
  if (!silent) {
    listLoadingVersion = version
    loading.value = true
  }
  const limit = silent ? Math.min(Math.max(sessions.value.length, PAGE), 100) : PAGE
  try {
    const asked = params(null, limit)
    const { data } = await api.get<SessionPage>(base(), { params: asked })
    if (version !== listVersion || stopped) return
    const head = Array.isArray(data?.sessions) ? data.sessions : []
    sources.value = Array.isArray(data?.sources) ? data.sources : []
    // A refresh reads at most 100 rows: rows loaded past them stay, after
    // the fresh head, so "load more" pages are not lost. Only when the head
    // reaches back into what was shown (its oldest row was on screen):
    // otherwise runs between the two would be missing, and the API's cursor
    // takes over.
    const oldest = head[head.length - 1]
    const ids = new Set(head.map(session => session.id))
    const joins = !!oldest && sessions.value.some(session => session.id === oldest.id)
    const tail = silent && head.length >= limit && joins
      ? sessions.value.filter(session => !ids.has(session.id) && olderThan(session, oldest))
      : []
    sessions.value = [...head, ...tail]
    next.value = tail.length ? next.value : data?.next || null
    error.value = ''
    void askPage(head, asked)
  } catch {
    if (version === listVersion && !silent) error.value = t('as_load_failed')
  } finally {
    if (!silent && version === listLoadingVersion) loading.value = false
  }
}

// Newest first: updated_at, then id, descending (as the API pages).
function olderThan(a: AgentSession, b: AgentSession): boolean {
  const at = Date.parse(a.updated_at)
  const bt = Date.parse(b.updated_at)
  return at < bt || (at === bt && a.id < b.id)
}

async function loadMore() {
  if (!next.value || loadingMore.value) return
  const version = listVersion
  loadingMore.value = true
  try {
    const asked = params(next.value)
    const { data } = await api.get<SessionPage>(base(), { params: asked })
    if (version !== listVersion || stopped) return
    const seen = new Set(sessions.value.map(session => session.id))
    const more = (data?.sessions || []).filter(session => !seen.has(session.id))
    sessions.value = [...sessions.value, ...more]
    next.value = data?.next || null
    void askPage(more, asked)
  } catch {
    emit('notify', t('as_load_failed'), 'error')
  } finally {
    loadingMore.value = false
  }
}

async function loadDetail(id: string, silent = false) {
  const version = ++detailVersion
  if (!silent) {
    detailLoadingVersion = version
    detailLoading.value = true
    detailError.value = ''
  }
  try {
    const { data } = await api.get<{ session: AgentSession, events: SessionEvent[] }>(`${base()}/${encodeURIComponent(id)}`)
    if (version !== detailVersion || selectedId.value !== id || stopped) return
    detail.value = { session: data.session, events: Array.isArray(data.events) ? data.events : [] }
    detailError.value = ''
    // The list row follows the detail (status, counts) without a reload.
    const index = sessions.value.findIndex(session => session.id === id)
    if (index >= 0) sessions.value[index] = { ...sessions.value[index], ...data.session, plan: undefined, actions: undefined }
  } catch (cause) {
    if (version !== detailVersion || selectedId.value !== id) return
    if (status(cause) === 404) {
      detail.value = null
      detailError.value = t('as_not_found')
    } else if (!silent || detail.value?.pending) {
      if (detail.value?.pending) detail.value = null
      detailError.value = t('as_detail_failed')
    }
  } finally {
    if (!silent && version === detailLoadingVersion) detailLoading.value = false
  }
}

async function refreshAll() {
  await Promise.all([loadList(true), selectedId.value ? loadDetail(selectedId.value, true) : Promise.resolve()])
}

async function reload() {
  await Promise.all([loadList(), selectedId.value ? loadDetail(selectedId.value) : Promise.resolve()])
}

function setQuery(session: string) {
  if ((route.query?.session || '') === session) return
  const query = { ...(route.query || {}) } as Record<string, unknown>
  // On a phone an open run is a screen of its own: Back leads to the list.
  const opens = phone.value && !!session && !query.session
  if (session) query.session = session
  else delete query.session
  void (opens ? router.push({ query: query as never }) : router.replace({ query: query as never }))
}

/** The page before this one, as the router notes it in the history, is this list with no run open. */
function cameFromList() {
  const list = new URL(window.location.href)
  list.searchParams.delete('session')
  return window.history.state?.back === list.pathname + list.search
}

async function open(id: string) {
  selectedId.value = id
  const row = sessions.value.find(session => session.id === id)
  detail.value = row ? { session: row, events: [], pending: true } : null
  await loadDetail(id)
}

async function select(id: string) {
  if (id === selectedId.value && detail.value) return
  const opened = open(id)
  setQuery(id)
  await opened
}

function close() {
  detailVersion++
  selectedId.value = ''
  detail.value = null
  detailError.value = ''
}

/** On the way back already: a second tap must not leave the page. */
let leaving = false
function back() {
  if (leaving) return
  // The list then comes back as with the browser's own Back: the watch below
  // closes the run after the browser has put its old scroll position in place.
  if (phone.value && cameFromList()) {
    leaving = true
    return router.back()
  }
  close()
  setQuery('')
}

// The Back button of the browser, or a link to another run.
watch(() => route.query?.session, asked => {
  leaving = false
  const id = typeof asked === 'string' ? asked : ''
  if (id === selectedId.value) return
  if (id) return void open(id)
  close()
})

// ---------- Phone ----------
const phoneQuery = window.matchMedia?.(PHONE)
const phone = ref(!!phoneQuery?.matches)
const onPhone = (change: MediaQueryListEvent) => { phone.value = change.matches }
phoneQuery?.addEventListener?.('change', onPhone)
onBeforeUnmount(() => phoneQuery?.removeEventListener?.('change', onPhone))
// The list scrolls with the page there: a reader who comes back finds their place in it.
let listAt = 0
watch(() => phone.value && !!selectedId.value, (open, before) => {
  if (open) listAt = window.scrollY
  emit('reading', open)
  if (before && !open) void nextTick(() => window.scrollTo({ top: listAt, behavior: 'instant' }))
}, { immediate: true })

// ---------- One pane at a time ----------
const panel = useTemplateRef('panel')
const width = useElementWidth(panel)
/** The open run takes the place of the list: on a phone, and where both do not fit. */
const single = computed(() => phone.value || (width.value > 0 && width.value < TWO_PANES))
// The focus leaves the pane that hides: for the way back, and from there for the
// row. Elsewhere it stays, as in a note being written while the page narrows.
watch(() => (single.value ? selectedId.value : ''), async (id, before) => {
  const at = document.activeElement
  const hides = panel.value?.querySelector(id ? '.as-side' : '.as-main')
  const loose = !at || at === document.body || !!hides?.contains(at)
  await nextTick()
  if (!loose || !single.value || !!id === !!before) return
  const target = id ? '.sd-back, .as-back' : `[data-testid="session-${CSS.escape(before)}"]`
  panel.value?.querySelector<HTMLElement>(target)?.focus({ preventScroll: phone.value })
})

// Runs an action the backend offered for this session (approve, reject,
// confirm a review...). The session says what to call; nothing is hardcoded.
async function act(action: SessionAction, note: string) {
  if (acting.value) return
  const body: Record<string, unknown> = { ...(action.body || {}) }
  if (action.input) {
    if (action.input.required && !note) return
    body[action.input.field] = note
  }
  acting.value = action.key
  try {
    await api.request({ method: action.method, url: `/tenants/${props.tenantId}${action.path}`, data: body })
    emit('notify', t('as_action_done'), 'success')
  } catch (cause) {
    if (status(cause) === 409) emit('notify', t('as_action_conflict'), 'warning')
    else emit('notify', t('as_action_failed'), 'error')
  } finally {
    acting.value = ''
    await refreshAll()
  }
}

function startSelect(mode: 'review' | 'delete') {
  selectMode.value = mode
  selected.value = []
}

function stopSelect() {
  selectMode.value = ''
  selected.value = []
}

// What the mode can take: the server says which runs may be deleted, and
// the AI reviews recorded runs that have ended.
function pickable(session: AgentSession): boolean {
  return selectMode.value === 'review' ? reviewable(session) : !!session.deletable
}

function pickedSessions(): AgentSession[] {
  return selected.value.map(id => pickedRows.get(id)).filter((row): row is AgentSession => !!row)
}

function onRow(session: AgentSession) {
  if (!selecting.value) {
    void select(session.id)
    return
  }
  if (!pickable(session)) return
  pickedRows.set(session.id, session)
  selected.value = selected.value.includes(session.id)
    ? selected.value.filter(id => id !== session.id)
    : [...selected.value, session.id]
}

// Why a row cannot be picked, '' when it can.
function lockedOf(session: AgentSession): string {
  return pickable(session) ? '' : t(selectMode.value === 'review' ? 'as_review_not_pickable' : 'as_not_deletable')
}

function selectAll() {
  for (const session of sessions.value) pickedRows.set(session.id, session)
  // Only the rows on the list: picks from an earlier search stay.
  const shown = new Set(pickableIds.value)
  const others = selected.value.filter(id => !shown.has(id))
  selected.value = allSelected.value ? others : [...others, ...shown]
}

function askReview(picked: AgentSession[]) {
  if (!picked.length || picked.length > MAX_REVIEW) return
  reviewing.value = picked
  reviewDialog.value = true
}

function openReviewed(id: string) {
  stopSelect()
  void select(id)
}

function askDelete(ids: string[]) {
  if (ids.length) confirmIds.value = [...ids]
}

// Takes deleted runs off the page; an open one closes.
function removeDeleted(ids: string[]) {
  if (!ids.length) return
  const gone = new Set(ids)
  sessions.value = sessions.value.filter(session => !gone.has(session.id))
  selected.value = selected.value.filter(id => !gone.has(id))
  if (gone.has(selectedId.value)) back()
}

// Deletes the runs asked for: one by its own route (it says why it may
// not), many in the chunks the API takes. The server decides what may go
// (ended, the viewer's to manage) and says which it removed.
async function deleteIds() {
  const ids = confirmIds.value
  if (!ids.length || deleting.value) return
  deleting.value = true
  const deleted: string[] = []
  try {
    if (ids.length === 1) {
      await api.delete(`${base()}/${encodeURIComponent(ids[0])}`)
      deleted.push(ids[0])
    } else {
      for (let i = 0; i < ids.length; i += MAX_DELETE) {
        const { data } = await api.post<{ deleted?: string[] }>(`${base()}/delete`, { ids: ids.slice(i, i + MAX_DELETE) })
        deleted.push(...(Array.isArray(data?.deleted) ? data.deleted : []))
      }
    }
    const kept = ids.length - deleted.length
    if (kept) emit('notify', t('as_deleted_kept', { n: deleted.length, kept }), 'warning')
    else emit('notify', t('as_deleted', { n: deleted.length }), 'success')
  } catch (cause) {
    if (status(cause) === 409) {
      emit('notify', t('as_delete_not_allowed'), 'warning')
    } else if (status(cause) === 404) {
      deleted.push(ids[0])
      emit('notify', t('as_not_found'), 'warning')
    } else {
      emit('notify', t('as_delete_failed'), 'error')
    }
  } finally {
    deleting.value = false
    confirmIds.value = []
    removeDeleted(deleted)
  }
  await loadList(true)
}

async function onDeletedMatching(count: number, more: boolean) {
  emit('notify', more ? t('as_deleted_more', { n: count }) : t('as_deleted', { n: count }), 'success')
  selected.value = []
  await reload()
}

async function loadGrants(force = false) {
  if ((grantsLoaded.value && !force) || grantsLoading.value) return
  grantsLoading.value = true
  try {
    const { data } = await api.get(`/tenants/${props.tenantId}/browser-tasks`)
    grants.value = Array.isArray(data?.agents) ? data.agents : []
    browserUnavailable.value = false
    grantsLoaded.value = true
  } catch (cause) {
    grants.value = []
    browserUnavailable.value = status(cause) === 404
    grantsLoaded.value = browserUnavailable.value
  } finally {
    grantsLoading.value = false
  }
}

function configSubtitle(agent: Agent): string {
  const parts = [runtimeLabel(agent.runtime)]
  if (grantsLoaded.value && !browserUnavailable.value) {
    parts.push(grants.value.some(grant => grant.agent_id === agent.id) ? t('as_config_granted') : t('as_config_not_granted'))
  }
  return parts.join(' · ')
}

function openCreate() {
  createDialog.value = true
  void loadGrants(true)
}

async function onCreated(id: string) {
  await loadList(true)
  await select(`browser:${id}`)
}

// While anything on screen is still moving, read it again every few seconds
// (browser tasks have no push signal; recorded runs also push one).
function schedulePoll() {
  if (stopped) return
  pollTimer = window.setTimeout(async () => {
    const moving = sessions.value.some(isActive) || (detail.value && isActive(detail.value.session))
    if (moving && document.visibilityState !== 'hidden') await refreshAll()
    schedulePoll()
  }, POLL_MS)
}

watch(() => [filters.source, filters.agent, filters.state], () => {
  selected.value = []
  void loadList()
})
watch(() => filters.q, () => {
  if (searchTimer !== undefined) window.clearTimeout(searchTimer)
  searchTimer = window.setTimeout(() => { void loadList() }, SEARCH_DEBOUNCE_MS)
})

useTenantEventRefresh(() => props.tenantId, LIVE_EVENT, async () => {
  if (!stopped) await refreshAll()
})

onMounted(async () => {
  clockTimer = window.setInterval(() => { now.value = Date.now() }, 30000)
  await Promise.all([loadList(), selectedId.value ? loadDetail(selectedId.value) : Promise.resolve()])
  schedulePoll()
})

onBeforeUnmount(() => {
  stopped = true
  listVersion++
  detailVersion++
  if (pollTimer !== undefined) window.clearTimeout(pollTimer)
  if (clockTimer !== undefined) window.clearInterval(clockTimer)
  if (searchTimer !== undefined) window.clearTimeout(searchTimer)
})

defineExpose({
  sessions, sources, next, filters, selectedId, detail, detailError, error, createDialog, grants, browserUnavailable,
  loadList, loadMore, loadDetail, refreshAll, select, back, act, openCreate, onCreated, loadGrants, configSubtitle,
  selecting, selectMode, selected, confirmIds, deleteMatchingDialog, retentionDialog, scopeLabels, filterParams,
  startSelect, stopSelect, onRow, selectAll, askReview, openReviewed, reviewDialog, reviewing, askDelete, deleteIds, onDeletedMatching,
})
</script>

<style scoped>
/* The height the window has left (`is-fill` of the page); each pane scrolls on its own. */
.as { display: flex; flex: 1 1 0; flex-direction: column; min-block-size: 0; }
.as-desk {
  position: relative;
  display: grid;
  grid-template-columns: clamp(290px, 31%, 360px) minmax(0, 1fr);
  grid-template-rows: minmax(0, 1fr);
  flex: 1 1 0;
  /* In a window too low for the list, the page scrolls after all. */
  min-block-size: 340px;
  margin-block-end: 0;
  background: rgb(var(--v-theme-surface));
  isolation: isolate;
}
.as-side { display: flex; flex-direction: column; min-inline-size: 0; min-block-size: 0; border-inline-end: 1px solid var(--cqa-line); }
.as-main { display: flex; flex-direction: column; min-inline-size: 0; min-block-size: 0; }
.as-picking { padding: 6px 8px 6px 16px; border-block-end: 1px solid var(--cqa-line); background: rgba(var(--v-theme-primary), 0.05); }
.as-picking-line { display: flex; align-items: center; gap: 4px; font-size: 0.8125rem; }
.as-picking-line strong { flex: 1; min-inline-size: 0; font-weight: 600; }
.as-picking p { margin: 2px 8px 4px 0; color: var(--cqa-muted); font-size: 0.75rem; line-height: 1.45; }
.as-blank { display: grid; place-content: center; justify-items: center; gap: 8px; block-size: 100%; padding: 32px; color: var(--cqa-muted); text-align: center; }
.as-blank strong { color: rgb(var(--v-theme-on-surface)); font-weight: 600; }
.as-blank p { max-inline-size: 46ch; margin: 0; font-size: 0.875rem; line-height: 1.55; }
.as-back { display: none; align-self: flex-start; }

/* No room for both: the open run takes the place of the list. */
.is-single { grid-template-columns: minmax(0, 1fr); }
.is-single > .as-side { border-inline-end: 0; }
.is-single > .as-main, .is-single.has-open > .as-side { display: none; }
.is-single.has-open > .as-main { display: flex; }
.is-single .as-back { display: inline-flex; }
.is-single :deep(.sd-back) { display: inline-grid; }
/* Rows that were hidden have no place to glide from. */
.is-single :deep(.row-move) { transition: none; }
/* On a phone the list is as long as it is, and the page scrolls. */
.as-desk.is-phone:not(.has-open) { flex: none; min-block-size: 240px; }
.is-phone:not(.has-open) .as-side :deep(.sl) { flex: none; overflow: visible; }
.as-desk.is-phone.has-open { min-block-size: 0; border-width: 0 !important; border-radius: 0 !important; }
@media (prefers-reduced-motion: no-preference) {
  .as-run { animation: run-in 0.34s cubic-bezier(0.2, 0.8, 0.2, 1) backwards; }
  .is-phone .as-run { animation-name: run-over; }
}
@keyframes run-in { from { opacity: 0; } }
@keyframes run-over { from { opacity: 0.4; transform: translateX(56px); } }
</style>
