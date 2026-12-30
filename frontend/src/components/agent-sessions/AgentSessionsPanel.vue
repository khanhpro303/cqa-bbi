<template>
  <div class="as" data-testid="agent-sessions-panel">
    <!-- Toolbar: search, filters and the few things a manager starts from here -->
    <v-card class="as-toolbar pa-3 mb-3">
      <div class="text-body-2 text-medium-emphasis mb-3">{{ $t('as_intro') }}</div>
      <div class="d-flex flex-wrap align-center ga-2">
        <v-text-field
          v-model="filters.q"
          :placeholder="$t('as_search')"
          prepend-inner-icon="mdi-magnify"
          density="compact"
          variant="outlined"
          hide-details
          clearable
          class="as-search"
          data-testid="sessions-search"
        />
        <v-select
          v-model="filters.source"
          :items="sourceItems"
          density="compact"
          variant="outlined"
          hide-details
          class="as-filter"
          data-testid="sessions-source"
        />
        <v-select
          v-model="filters.agent"
          :items="agentItems"
          density="compact"
          variant="outlined"
          hide-details
          class="as-filter"
          data-testid="sessions-agent"
        />
        <v-spacer />
        <v-btn icon="mdi-refresh" variant="text" :loading="loading" :aria-label="$t('as_refresh')" data-testid="sessions-refresh" @click="reload" />
        <v-btn v-if="canReview" variant="outlined" prepend-icon="mdi-creation-outline" data-testid="sessions-review-mode" @click="startSelect('review')">{{ $t('as_review_mode') }}</v-btn>
        <v-menu location="bottom end">
          <template #activator="{ props: menu }">
            <v-btn v-bind="menu" variant="outlined" prepend-icon="mdi-broom" data-testid="sessions-cleanup">{{ $t('as_cleanup') }}</v-btn>
          </template>
          <v-list density="compact">
            <v-list-item v-if="canEdit" prepend-icon="mdi-checkbox-multiple-marked-outline" :title="$t('as_select_mode')" data-testid="sessions-select-mode" @click="startSelect('delete')" />
            <v-list-item v-if="canEdit" prepend-icon="mdi-filter-remove-outline" :title="$t('as_delete_matching')" data-testid="sessions-delete-matching" @click="deleteMatchingDialog = true" />
            <v-list-item prepend-icon="mdi-timer-sand" :title="$t('as_retention')" data-testid="sessions-retention" @click="retentionDialog = true" />
          </v-list>
        </v-menu>
        <v-menu v-if="agents.length" location="bottom end" @update:model-value="(open: boolean) => open && loadGrants()">
          <template #activator="{ props: menu }">
            <v-btn v-bind="menu" variant="outlined" prepend-icon="mdi-cog-outline" data-testid="sessions-config-agent">{{ $t('as_config_agent') }}</v-btn>
          </template>
          <v-list density="compact" max-height="360" class="as-menu">
            <v-list-item
              v-for="agent in agents"
              :key="agent.id"
              :title="agent.name"
              :subtitle="configSubtitle(agent)"
              :data-testid="`sessions-config-${agent.id}`"
              @click="$emit('open-agent', agent.id)"
            />
          </v-list>
        </v-menu>
        <v-btn v-if="canCreateBrowser" color="primary" variant="flat" prepend-icon="mdi-web-plus" data-testid="sessions-create-browser" @click="openCreate">
          {{ $t('as_new_browser') }}
        </v-btn>
      </div>
      <v-chip-group v-model="filters.state" selected-class="text-primary" class="mt-2" data-testid="sessions-state">
        <v-chip v-for="state in stateItems" :key="state.value" :value="state.value" filter variant="tonal" size="small">{{ state.title }}</v-chip>
      </v-chip-group>
    </v-card>

    <v-alert v-if="error" type="error" variant="tonal" density="compact" class="mb-3" data-testid="sessions-error">
      {{ error }}
      <template #append><v-btn size="small" variant="text" @click="reload">{{ $t('retry') }}</v-btn></template>
    </v-alert>

    <div class="as-split" :class="{ 'as-has-detail': !!selectedId }">
      <!-- Session list -->
      <v-card class="as-pane as-list" data-testid="sessions-list">
        <v-progress-linear v-if="loading" indeterminate color="primary" />
        <div v-if="selecting" class="as-select-bar" data-testid="sessions-select-bar">
          <span class="text-body-2">{{ $t('as_selected', { n: selected.length }) }}</span>
          <v-spacer />
          <v-btn size="small" variant="text" :disabled="!pickableIds.length" data-testid="sessions-select-all" @click="selectAll">
            {{ allSelected ? $t('as_select_none') : $t('as_select_all') }}
          </v-btn>
          <v-btn v-if="selectMode === 'review'" size="small" color="primary" variant="flat" :disabled="!selected.length || selected.length > MAX_REVIEW" data-testid="sessions-review-selected" @click="askReview(pickedSessions())">
            {{ $t('as_review') }}
          </v-btn>
          <v-btn v-else size="small" color="error" variant="flat" :disabled="!selected.length" data-testid="sessions-delete-selected" @click="askDelete(selected)">
            {{ $t('delete') }}
          </v-btn>
          <v-btn size="small" variant="text" icon="mdi-close" :aria-label="$t('cancel')" data-testid="sessions-select-stop" @click="stopSelect" />
        </div>
        <div v-if="selectMode === 'review'" class="px-3 py-2 text-caption text-medium-emphasis">{{ $t('as_review_hint', { n: MAX_REVIEW }) }}</div>
        <div v-if="!loading && !sessions.length" class="pa-8 text-center text-medium-emphasis" data-testid="sessions-empty">
          <v-icon size="36" class="mb-2">mdi-robot-outline</v-icon>
          <div>{{ filtered ? $t('as_empty_filtered') : $t('as_empty') }}</div>
        </div>
        <button
          v-for="session in sessions"
          :key="session.id"
          type="button"
          class="as-item"
          :class="{
            'as-item-selected': !selecting && session.id === selectedId,
            'as-item-selecting': selecting,
            'as-item-checked': selecting && selected.includes(session.id),
            'as-item-locked': selecting && !pickable(session),
          }"
          :title="selecting && !pickable(session) ? $t(selectMode === 'review' ? 'as_review_not_pickable' : 'as_not_deletable') : undefined"
          :data-testid="`session-${session.id}`"
          @click="onRow(session)"
        >
          <v-icon v-if="selecting" size="18" class="as-check" :color="selected.includes(session.id) ? 'primary' : undefined">{{ checkIcon(session) }}</v-icon>
          <span v-else class="as-dot" :class="[`bg-${statusMeta(session.status, tr).color}`, { 'as-dot-live': isActive(session) }]" />
          <span class="as-item-main">
            <span class="as-item-title">{{ session.title || sourceMeta(session.source, tr).label }}</span>
            <span class="as-item-meta">
              <v-icon size="13">{{ sourceMeta(session.source, tr).icon }}</v-icon>
              <span class="as-item-meta-text">{{ metaLine(session) }}</span>
            </span>
            <span v-if="session.works.length || session.tool_calls" class="as-item-tags">
              <span v-for="work in session.works.slice(0, 2)" :key="work.id" class="as-tag" :class="`text-${workMeta(work, tr).color}`">
                <v-icon size="12">{{ workMeta(work, tr).icon }}</v-icon>{{ work.code ? `#${work.code}` : workMeta(work, tr).label }}
              </span>
              <span v-if="session.tool_calls" class="as-tag">
                <v-icon size="12">mdi-wrench-outline</v-icon>{{ session.tool_calls }}
                <span v-if="session.tool_errors" class="text-error ml-1">· {{ $t('as_tool_error_count', { n: session.tool_errors }) }}</span>
              </span>
            </span>
          </span>
          <span class="as-item-side">
            <span class="as-time">{{ relativeTime(session.updated_at, intlLocale, now) }}</span>
            <span class="as-state" :class="`text-${statusMeta(session.status, tr).color}`">{{ statusMeta(session.status, tr).label }}</span>
          </span>
        </button>
        <div v-if="next" class="pa-3 text-center">
          <v-btn variant="text" size="small" :loading="loadingMore" data-testid="sessions-more" @click="loadMore">{{ $t('as_load_more') }}</v-btn>
        </div>
      </v-card>

      <!-- Session detail -->
      <v-card class="as-pane as-detail pa-4" data-testid="sessions-detail">
        <!-- Without a loaded session (loading, gone) the list is still one tap away on a phone -->
        <v-btn v-if="selectedId && !detail" class="as-back mb-2" variant="text" size="small" prepend-icon="mdi-arrow-left" data-testid="sessions-back" @click="back">
          {{ $t('as_back') }}
        </v-btn>
        <v-alert v-if="detailError" type="warning" variant="tonal" density="compact" class="mb-3">{{ detailError }}</v-alert>
        <SessionDetail
          v-if="detail"
          :tenant-id="tenantId"
          :session="detail.session"
          :events="detail.events"
          :requester-photo="requesterPhoto"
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
        <div v-else-if="!selectedId" class="as-pick text-medium-emphasis">
          <v-icon size="40" class="mb-2">mdi-text-box-search-outline</v-icon>
          <div>{{ $t('as_pick') }}</div>
        </div>
      </v-card>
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
import { computed, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import api from '../../api'
import { useTenantEventRefresh } from '../../composables/useTenantEvents'
import { useRequesterPhoto } from './useRequesterPhoto'
import type { Agent } from '../ai-agents/types'
import SessionDetail from './SessionDetail.vue'
import BrowserTaskCreateDialog from './BrowserTaskCreateDialog.vue'
import SessionDeleteMatchingDialog from './SessionDeleteMatchingDialog.vue'
import SessionReviewDialog from './SessionReviewDialog.vue'
import SessionRetentionDialog from './SessionRetentionDialog.vue'
import type { AgentSession, BrowserGrant, SessionAction, SessionCursor, SessionEvent, SessionPage, SessionSource } from './types'
import { isActive, reviewable, personName, relativeTime, runtimeLabel, sourceMeta, statusMeta, workMeta, type Translator } from './sessionFormat'

const PAGE = 30
const POLL_MS = 5000
const SEARCH_DEBOUNCE_MS = 350
// Runs one delete request takes (agentsession.MaxDeleteIDs).
const MAX_DELETE = 200
// Runs the AI reads in one review (agentreview.MaxRuns).
const MAX_REVIEW = 10
// Sent by the backend whenever a recorded run changes (agentsession writer).
const LIVE_EVENT = 'agent_sessions_updated'

const props = defineProps<{ tenantId: string, agents: Agent[], canEdit: boolean, canEditRetention?: boolean, canReview?: boolean, canEditRules?: boolean }>()
const emit = defineEmits<{
  (event: 'open-agent', id: string): void
  (event: 'notify', text: string, color?: string): void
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
const detail = ref<{ session: AgentSession, events: SessionEvent[] } | null>(null)
const requesterPhoto = useRequesterPhoto(() => props.tenantId, () => detail.value?.session)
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

const sourceItems = computed(() => [
  { title: t('as_source_all'), value: '' },
  ...sources.value.map(source => ({ title: sourceMeta(source.key, tr).label, value: source.key })),
])
const agentItems = computed(() => [
  { title: t('as_agent_all'), value: '' },
  ...props.agents.map(agent => ({ title: agent.name, value: agent.id })),
])
const stateItems = computed(() => ['active', 'attention', 'done', 'failed'].map(value => ({ title: t(`as_state_${value}`), value })))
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
    const { data } = await api.get<SessionPage>(base(), { params: params(null, limit) })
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
    const { data } = await api.get<SessionPage>(base(), { params: params(next.value) })
    if (version !== listVersion || stopped) return
    const seen = new Set(sessions.value.map(session => session.id))
    sessions.value = [...sessions.value, ...(data?.sessions || []).filter(session => !seen.has(session.id))]
    next.value = data?.next || null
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
    } else if (!silent) {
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
  const query = { ...(route.query || {}) } as Record<string, unknown>
  if (session) query.session = session
  else delete query.session
  if ((route.query?.session || '') !== session) void router.replace({ query: query as never })
}

async function select(id: string) {
  if (id === selectedId.value && detail.value) return
  selectedId.value = id
  detail.value = null
  setQuery(id)
  await loadDetail(id)
}

function back() {
  detailVersion++
  selectedId.value = ''
  detail.value = null
  detailError.value = ''
  setQuery('')
}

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

function checkIcon(session: AgentSession): string {
  if (!pickable(session)) return 'mdi-checkbox-blank-off-outline'
  return selected.value.includes(session.id) ? 'mdi-checkbox-marked' : 'mdi-checkbox-blank-outline'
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

// "Agent · requester · group" on one line that truncates at its end.
function metaLine(session: AgentSession): string {
  return [session.agent.name || session.agent.key || '—', personName(session.requester), session.group?.name || '']
    .filter(Boolean)
    .join(' · ')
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
.as-search { flex: 1 1 260px; min-width: 200px; }
.as-filter { flex: 1 1 150px; max-width: 220px; }
.as-split {
  display: grid;
  grid-template-columns: minmax(300px, 400px) minmax(0, 1fr);
  gap: 12px;
  align-items: start;
}
.as-pane {
  height: calc(100vh - 380px);
  min-height: 480px;
  overflow-y: auto;
}
.as-item {
  display: grid;
  grid-template-columns: 10px minmax(0, 1fr) auto;
  gap: 10px;
  width: 100%;
  padding: 10px 14px;
  border: 0;
  border-bottom: 1px solid rgba(var(--v-theme-on-surface), 0.07);
  background: none;
  color: inherit;
  font: inherit;
  text-align: left;
  cursor: pointer;
}
.as-item:hover { background: rgba(var(--v-theme-on-surface), 0.04); }
.as-item-selecting { grid-template-columns: 20px minmax(0, 1fr) auto; }
.as-item-checked { background: rgba(var(--v-theme-primary), 0.06); }
.as-item-locked { opacity: .5; cursor: not-allowed; }
.as-check { margin-top: 1px; }
.as-select-bar {
  position: sticky;
  top: 0;
  z-index: 1;
  display: flex;
  align-items: center;
  gap: 4px;
  padding: 6px 8px 6px 14px;
  background: rgb(var(--v-theme-surface));
  border-bottom: 1px solid rgba(var(--v-theme-on-surface), 0.12);
}
.as-item-selected {
  background: rgba(var(--v-theme-primary), 0.08);
  box-shadow: inset 3px 0 0 rgb(var(--v-theme-primary));
}
.as-item-selected:hover { background: rgba(var(--v-theme-primary), 0.1); }
.as-dot {
  width: 8px;
  height: 8px;
  margin-top: 7px;
  border-radius: 50%;
}
.as-dot-live { animation: as-pulse 1.4s ease-in-out infinite; }
@keyframes as-pulse { 0%, 100% { opacity: 1 } 50% { opacity: .3 } }
.as-item-main { min-width: 0; display: flex; flex-direction: column; gap: 2px; }
.as-item-title {
  font-size: 13.5px;
  font-weight: 600;
  line-height: 1.4;
  overflow: hidden;
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow-wrap: anywhere;
}
.as-item-meta {
  display: flex;
  align-items: center;
  gap: 4px;
  min-width: 0;
  font-size: 12px;
  color: rgba(var(--v-theme-on-surface), var(--v-medium-emphasis-opacity));
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.as-item-meta-text { min-width: 0; overflow: hidden; text-overflow: ellipsis; }
.as-item-tags { display: flex; flex-wrap: wrap; gap: 4px 10px; font-size: 11.5px; }
.as-tag {
  display: inline-flex;
  align-items: center;
  gap: 3px;
  color: rgba(var(--v-theme-on-surface), var(--v-medium-emphasis-opacity));
}
.as-item-side {
  display: flex;
  flex-direction: column;
  align-items: flex-end;
  gap: 2px;
  font-size: 11.5px;
  white-space: nowrap;
}
.as-time { color: rgba(var(--v-theme-on-surface), var(--v-medium-emphasis-opacity)); }
.as-state { font-weight: 600; }
.as-back { display: none; }
.as-pick {
  height: 100%;
  min-height: 320px;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  text-align: center;
}
/* The page's own width, not the screen's: an open artifact panel narrows it. */
.as { container-type: inline-size; }
@container (max-width: 880px) {
  .as-split { grid-template-columns: minmax(0, 1fr); }
  .as-pane { height: auto; min-height: 0; overflow: visible; }
  .as-split.as-has-detail .as-list { display: none; }
  .as-split:not(.as-has-detail) .as-detail { display: none; }
  .as-back { display: inline-flex; }
}
</style>
