<template>
  <div class="atp" data-testid="agent-tasks-panel">
    <v-alert v-if="limitsView && !limitsView.runner_ready" type="warning" variant="tonal" density="compact" class="mb-3" data-testid="tasks-runner-off">
      {{ $t('at_runner_off') }}
    </v-alert>
    <v-alert v-if="loadError || agentsError" type="error" variant="tonal" density="compact" class="mb-3" data-testid="tasks-load-error">{{ $t('at_load_failed') }}
      <template #append><v-btn size="small" variant="text" @click="refreshAll">{{ $t('as_refresh') }}</v-btn></template>
    </v-alert>

    <div class="atp-split" :class="{ 'atp-has-detail': !!selectedId }">
      <div class="atp-side">
        <!-- The page's own column head: the person's assistants -->
        <div v-if="$slots.agents" class="atp-agents"><slot name="agents" /></div>

        <!-- Trees: what needs the person first, then newest first -->
        <section ref="list" class="atp-list cqa-floating" tabindex="-1" :aria-label="$t(mine ? 'ma_tasks_title' : 'at_tab')" data-testid="tasks-list">
          <header class="atp-list-head">
            <ViewModeToggle v-if="!mine" v-model="shown" :label="$t('at_scope')" :options="scopes" data-testid="tasks-scope" />
            <h2 v-else class="atp-title">{{ $t('ma_tasks_title') }}</h2>
            <v-spacer />
            <v-btn icon="mdi-refresh" variant="text" size="small" :loading="loading" :aria-label="$t('as_refresh')" :title="$t('as_refresh')" data-testid="tasks-refresh" @click="refreshAll" />
            <v-btn v-if="!mine" icon="mdi-shield-check-outline" variant="text" size="small" :aria-label="$t('at_limits')" :title="$t('at_limits')" data-testid="tasks-limits" @click="limitsDialog = true" />
          </header>
          <button v-if="canGive && selectedId" type="button" class="atp-new" data-testid="tasks-create" @click="give">
            <v-icon size="18">mdi-plus</v-icon>{{ $t('at_new') }}
          </button>
          <div class="atp-filters" role="group" :aria-label="$t('at_filters')" data-testid="tasks-filter">
            <button v-for="f in FILTERS" :key="f" type="button" :aria-pressed="filter === f" :data-testid="`tasks-filter-${f}`" @click="filter = f">
              {{ $t(f === 'attention' && shown === 'personal' ? 'at_waiting_owner' : `at_filter_${f}`) }}<b v-if="f === 'attention' && !agentId && inbox.length">{{ inbox.length }}</b>
            </button>
          </div>

          <v-skeleton-loader v-if="loading && !tasks.length" type="list-item-avatar-two-line@3" color="transparent" aria-hidden="true" />
          <div v-else-if="!tasks.length" class="cqa-empty" data-testid="tasks-empty">
            <v-icon size="30">{{ filter === 'attention' ? 'mdi-hand-okay' : 'mdi-clipboard-text-outline' }}</v-icon>
            <span>{{ $t(emptyText) }}</span>
          </div>
          <TransitionGroup v-else tag="div" name="atp-row" class="atp-rows">
            <button v-for="task in rows" :key="task.id" type="button" class="atp-item" :class="{ 'is-active': task.id === selectedId }"
              :aria-current="task.id === selectedId || undefined" :data-testid="`tasks-row-${task.id}`" @click="select(task.id)">
              <AgentTile :name="nameOf(task.agent)" :status="stateOf(task)" />
              <span class="atp-item-body">
                <span class="atp-item-title">{{ task.title || $t(unnamedTask(task)) }}</span>
                <span class="atp-item-meta">
                  <span class="cqa-state" :class="`is-${STATUS_COLOR[stateOf(task)]}`">{{ $t(shown === 'personal' && stateOf(task) === 'waiting_human' ? 'at_waiting_owner' : `at_status_${stateOf(task)}`) }}</span>
                  <span :class="{ 'text-truncate': shown !== 'personal' }">· <template v-if="shown === 'personal'">{{ nameOf(task.assigner) }} · </template>{{ nameOf(task.agent) }}</span>
                </span>
              </span>
              <span class="atp-item-end"><span>{{ relative(task.updated_at) }}</span><span v-if="task.spent_usd">{{ formatUSD(task.spent_usd) }}</span></span>
            </button>
          </TransitionGroup>
          <div v-if="hasMore" class="atp-more">
            <v-btn variant="text" size="small" class="text-none" :loading="loadingMore" data-testid="tasks-more" @click="loadMore">{{ $t('at_more') }}</v-btn>
          </div>
          <!-- Everyone's list leaves the viewer's own out -->
          <footer v-if="shown === 'personal' && ownElsewhere" class="atp-own">
            {{ $t('at_own_elsewhere') }} <RouterLink :to="{ name: 'my-assistants', params: { tenantId } }">{{ $t('nav_my_assistants') }}</RouterLink>
          </footer>
        </section>
      </div>

      <!-- No task open: give one, and answer what agents ask. Kept while a task
           is open, so what the person was writing is still there. -->
      <section v-show="!selectedId" class="atp-main atp-home" data-testid="tasks-home">
        <slot name="agent" />
        <div v-if="canGive && !$slots.agent" class="atp-hello">
          <h2>{{ $t(mine ? 'at_home_title_mine' : 'at_home_title') }}</h2>
          <p>{{ $t(mine ? 'at_intro_mine' : 'at_intro') }}</p>
        </div>
        <v-alert v-if="canGive && agentsLoaded && !taskAgents.length && !$slots.agent" type="info" variant="tonal" density="compact" data-testid="tasks-no-agents">{{ $t(mine ? 'at_no_assistants' : 'at_no_agents') }}</v-alert>
        <!-- Hidden rather than gone where it does not apply: what is written stays -->
        <AgentTaskComposer v-if="canEdit" v-show="canGive && (agentsLoaded ? takers.length : !$slots.agent)" ref="composer"
          :tenant-id="tenantId" :agents="taskAgents" :agent-id="agentId" :max-budget="maxBudget" :disabled="paused" :draft="draft" :allow-files="mine" @created="created" @failed="text => selectedId && notify(text, 'error')" />
        <div v-if="!canGive && !inbox.length" class="cqa-empty atp-idle">
          <v-icon size="36">{{ shown === 'personal' ? 'mdi-account-eye-outline' : 'mdi-gesture-tap' }}</v-icon>
          <span>{{ $t(shown === 'personal' ? 'at_intro_personal' : 'at_pick') }}</span>
        </div>

        <div v-if="inbox.length" class="atp-inbox" data-testid="tasks-inbox">
          <h3><span class="atp-inbox-dot" aria-hidden="true" />{{ $t(mine ? 'at_inbox_mine' : 'at_inbox', { n: inbox.length }) }}</h3>
          <TransitionGroup name="atp-row">
            <article v-for="task in allAsks ? inbox : inbox.slice(0, ASKS)" :key="task.id" class="cqa-ask" :data-testid="`tasks-inbox-${task.id}`">
              <header>
                <AgentTile :name="nameOf(task.agent)" :size="28" />
                <span class="atp-ask-who"><button type="button" class="atp-link" @click="select(task.root_id)">{{ task.title }}</button><span>{{ nameOf(task.agent) }}</span></span>
                <span class="cqa-pill is-warning">{{ $t(`at_ask_${task.question?.kind || 'question'}`) }}</span>
              </header>
              <AgentTaskAnswer :tenant-id="tenantId" :task="task" :can-edit="canEdit" :max-budget="maxBudget" :mine="mine" @answered="answered" @stale="refreshAll" @notify="notify" @taught="emit('live')" />
            </article>
          </TransitionGroup>
          <v-btn v-if="!allAsks && inbox.length > ASKS" variant="text" size="small" class="text-none" data-testid="tasks-inbox-more" @click="allAsks = true">{{ $t('at_inbox_more', { n: inbox.length - ASKS }) }}</v-btn>
        </div>
      </section>

      <section v-if="selectedId" class="atp-main cqa-floating atp-detail">
        <!-- A narrow page (a phone, an open artifact) shows one side: the list is one tap away -->
        <AgentTaskSession v-if="session" :key="`${session.taskId}-${session.id}`" :tenant-id="tenantId" :task-id="session.taskId" :session-id="session.id"
          @back="session = null" @open-agent="emit('open-agent', $event)" />
        <template v-else>
          <v-btn ref="backButton" class="atp-back ma-2 mb-0 text-none" variant="text" size="small" prepend-icon="mdi-arrow-left" data-testid="tasks-back" @click="back">{{ $t('as_back') }}</v-btn>
          <AgentTaskDetail
            ref="detail"
            :tenant-id="tenantId"
            :task-id="selectedId"
            :can-edit="canEdit"
            :can-open-sessions="canOpenSessions || mine"
            :can-watch-live="mine"
            :takers="paused || composer?.sending ? [] : takers"
            :unsent="composer?.unsent"
            :mine="mine"
            :max-budget="maxBudget"
            @notify="notify"
            @changed="() => { loadList(); loadInbox() }"
            @answered="answered"
            @stale="refreshAll"
            @again="again"
            @taught="emit('live')"
            @deleted="removed"
            @open-session="openSession"
          />
        </template>
      </section>
    </div>

    <AgentTaskLimitsDialog v-model="limitsDialog" :tenant-id="tenantId" :view="limitsView" :can-edit="canEdit && canEditLimits" @saved="limitsSaved" />
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import api from '../../api'
import { useTenantEventRefresh } from '../../composables/useTenantEvents'
import { relativeTime } from '../agent-sessions/sessionFormat'
import ViewModeToggle from '../ViewModeToggle.vue'
import AgentTaskAnswer from './AgentTaskAnswer.vue'
import AgentTaskComposer from './AgentTaskComposer.vue'
import AgentTaskDetail from './AgentTaskDetail.vue'
import AgentTaskLimitsDialog from './AgentTaskLimitsDialog.vue'
import AgentTaskSession from './AgentTaskSession.vue'
import AgentTile from './AgentTile.vue'
import { STATUS_COLOR, formatUSD, unnamedTask } from './types'
import type { AgentTask, TaskAgent, TaskDraft, TaskLimitsView, TaskRef, TaskScope } from './types'

// Live event the server sends when any task of the tenant changes.
const LIVE_EVENT = 'agent_tasks_updated'
const FILTERS = ['open', 'attention', 'done', 'all'] as const
type Filter = typeof FILTERS[number]
const PAGE = 30
const PAGE_MAX = 100 // the most the server gives at once
// Questions in sight at first: the list must not end up far below them.
const ASKS = 3

const props = defineProps<{
  tenantId: string
  canEdit: boolean
  canEditLimits?: boolean
  canOpenSessions?: boolean
  // The viewer's own tasks with their personal assistants. Their runs open
  // here: the sessions page is for managers.
  mine?: boolean
  // The company's AI Agents switch is off: no work starts.
  paused?: boolean
  // Only the work given to this agent, and new work goes to it.
  agentId?: string
  // The viewer, when their own work with their assistants has its page
  // ("Trợ lý của tôi"): everyone's list leaves it out.
  ownElsewhere?: string
  // The task being written, held by a page that shows other things in between.
  draft?: TaskDraft
}>()
const emit = defineEmits<{
  (event: 'notify', text: string, color?: string): void
  (event: 'open-session', id: string): void
  (event: 'open-agent', id: string): void
  // Some task of the company moved, or an answer joined an assistant's prompt.
  (event: 'live'): void
}>()
const { t, locale } = useI18n()
const route = useRoute()
const router = useRouter()

const shown = ref<TaskScope>(props.mine ? 'mine' : '')
const filter = ref<Filter>('open')
const tasks = ref<AgentTask[]>([])
// What the agents ask the viewer, whichever agent the list is about.
const inbox = ref<AgentTask[]>([])
const taskAgents = ref<TaskAgent[]>([])
const agentsLoaded = ref(false)
const limitsView = ref<TaskLimitsView | null>(null)
const loading = ref(false)
const loadingMore = ref(false)
// Where the next page starts; none after the last.
const next = ref('')
const loadError = ref(false)
const agentsError = ref(false)
const selectedId = ref(typeof route.query?.task === 'string' ? route.query.task : '')
const maxBudget = ref(100)
const allAsks = ref(false)
const session = ref<{ taskId: string, id: string } | null>(null)
const limitsDialog = ref(false)
const composer = ref<InstanceType<typeof AgentTaskComposer> | null>(null)
const detail = ref<InstanceType<typeof AgentTaskDetail> | null>(null)
const list = ref<HTMLElement | null>(null)
const backButton = ref<{ $el: HTMLElement } | null>(null)
const now = ref(Date.now())
let listVersion = 0
let inboxVersion = 0
// How many trees the person asked to see, for a refresh to bring back.
let size = PAGE
let listed: Promise<void> | undefined
let clock: number | undefined
let stopped = false

const hasMore = computed(() => !!next.value)
const canGive = computed(() => props.canEdit && shown.value !== 'personal')
// The agents new work can go to here.
const takers = computed(() => (canGive.value ? taskAgents.value.map(agent => agent.id).filter(id => !props.agentId || id === props.agentId) : []))
const scopes = computed(() => [
  { value: '' as TaskScope, label: t('at_scope_company') },
  { value: 'personal' as TaskScope, label: t('at_scope_personal') },
])
const emptyText = computed(() => (shown.value === 'personal' ? 'at_empty_personal'
  : filter.value === 'attention' ? (inbox.value.length ? 'at_empty_elsewhere' : 'at_empty_attention') : filter.value === 'open' ? 'at_empty_open' : 'at_empty'))
// A tree whose sub-task asks something waits for the person, whatever its own
// status: it says so, and comes first.
const asking = computed(() => new Set(inbox.value.map(task => task.root_id)))
const rows = computed(() => [...tasks.value.filter(task => stateOf(task) === 'waiting_human'), ...tasks.value.filter(task => stateOf(task) !== 'waiting_human')])

function base() { return `/tenants/${props.tenantId}/agent-tasks` }
const scope = computed(() => (shown.value ? { scope: shown.value } : {}))
function notify(text: string, color?: string) { emit('notify', text, color) }
function relative(iso: string) { return relativeTime(iso, locale.value, now.value) }
function nameOf(who: TaskRef): string { return who.name || who.id }
function stateOf(task: AgentTask): string { return asking.value.has(task.id) ? 'waiting_human' : task.status }

// Trees from before, count of them if there are. It takes a few requests when
// the server gives fewer at once, or gives the viewer's own, which everyone's
// list leaves out.
async function read(before: string, count: number): Promise<{ rows: AgentTask[], next: string }> {
  const own = shown.value === 'personal' ? props.ownElsewhere : ''
  const params = { status: filter.value === 'all' ? '' : filter.value, ...(props.agentId ? { agent: props.agentId } : {}), ...scope.value }
  const rows: AgentTask[] = []
  for (let left = 5; left; left--) {
    const limit = own ? PAGE_MAX : Math.min(count - rows.length, PAGE_MAX)
    const { data } = await api.get<{ tasks: AgentTask[] }>(base(), { params: { ...params, limit, ...(before ? { before } : {}) } })
    const all = Array.isArray(data?.tasks) ? data.tasks : []
    rows.push(...all.filter(task => !own || task.assigner.id !== own))
    before = all.length >= limit ? all[all.length - 1].updated_at : ''
    if (!before || rows.length >= count) break
  }
  return { rows, next: before }
}

async function fetchList() {
  const id = ++listVersion
  loading.value = true
  try {
    const got = await read('', size)
    if (id !== listVersion || stopped) return
    tasks.value = got.rows
    next.value = got.next
    loadError.value = false
  } catch {
    if (id === listVersion) loadError.value = true
  } finally {
    if (id === listVersion) loading.value = false
  }
}

function loadList() {
  listed = fetchList()
  return listed
}

// Another list, from its start.
function startList() {
  size = PAGE
  return loadList()
}

async function loadMore() {
  loadingMore.value = true
  try {
    while (loading.value) await listed
    if (!next.value) return
    // A refresh that starts meanwhile brings these as well.
    size = tasks.value.length + PAGE
    const id = listVersion
    const got = await read(next.value, PAGE)
    if (id !== listVersion || stopped) return
    tasks.value = [...tasks.value, ...got.rows.filter(task => !tasks.value.some(x => x.id === task.id))]
    next.value = got.next
  } catch {
    notify(t('at_load_failed'), 'error')
  } finally {
    loadingMore.value = false
  }
}

async function loadInbox() {
  const id = ++inboxVersion
  // Only the owner of a personal assistant answers it.
  if (shown.value === 'personal') {
    inbox.value = []
    return
  }
  try {
    const { data } = await api.get<{ tasks: AgentTask[] }>(`${base()}/inbox`, { params: scope.value })
    if (id === inboxVersion && !stopped) inbox.value = Array.isArray(data?.tasks) ? data.tasks : []
  } catch {
    // The questions known before stay: an answer may be half written.
  }
}

async function loadAgents() {
  try {
    const { data } = await api.get<{ agents: TaskAgent[], max_budget_usd: number }>(`${base()}/agents`, { params: scope.value })
    taskAgents.value = Array.isArray(data?.agents) ? data.agents : []
    maxBudget.value = data?.max_budget_usd || 100
    agentsLoaded.value = true
    agentsError.value = false
  } catch {
    // The agents known before stay; with none, the next refresh asks again.
    agentsError.value = !agentsLoaded.value
  }
}

async function loadLimits() {
  try {
    const { data } = await api.get<TaskLimitsView>(`${base()}/limits`)
    limitsView.value = data
  } catch {
    limitsView.value = null
  }
}

function limitsSaved(view: TaskLimitsView) {
  limitsView.value = view
  notify(t('at_limits_saved'))
  void loadAgents() // each comes with the budget it gets by default
}

async function refreshAll() {
  await Promise.all([loadList(), loadInbox(), detail.value?.load(), agentsLoaded.value || loadAgents()])
}

// The question goes at once: it takes no second answer.
function answered(id: string) {
  inbox.value = inbox.value.filter(task => task.id !== id)
  void refreshAll()
}

function select(id: string) {
  selectedId.value = id
}

function openSession(id: string, taskId: string) {
  if (props.mine) session.value = { taskId, id }
  else emit('open-session', id)
}

// Back to the start of the page, ready to write a task.
function give() {
  select('')
  void nextTick(() => composer.value?.focus())
}

// On a page of one column the list is further down.
function back() {
  select('')
  void nextTick(() => {
    list.value?.scrollIntoView?.({ block: 'start' })
    list.value?.focus({ preventScroll: true })
  })
}

function again(task: AgentTask) {
  select('')
  void nextTick(() => composer.value?.fill(task))
}

// It opens, unless the person has gone on to another task meanwhile.
function created(task: AgentTask) {
  notify(t('at_created'))
  if (!selectedId.value) {
    filter.value = 'open'
    selectedId.value = task.id
  }
  void loadList()
}

function removed(id: string) {
  tasks.value = tasks.value.filter(task => task.id !== id)
  if (selectedId.value === id) selectedId.value = ''
}

// Keep the open tree in the URL so a link opens it.
watch(selectedId, id => {
  session.value = null
  const query = { ...(route.query || {}) } as Record<string, unknown>
  if (id) query.task = id
  else delete query.task
  if ((route.query?.task || '') !== id) void router.replace({ query: query as never })
  // One column hides the list, and the row that had the focus.
  void nextTick(() => { if (id && list.value && !list.value.offsetParent) backButton.value?.$el?.focus?.() })
})
watch(filter, startList)
watch(() => props.agentId, () => {
  selectedId.value = ''
  void startList()
})
watch(shown, () => {
  tasks.value = []
  selectedId.value = ''
  void Promise.all([startList(), loadInbox()])
})

useTenantEventRefresh(() => props.tenantId, LIVE_EVENT, async () => {
  if (stopped) return
  emit('live')
  await refreshAll()
})

onMounted(async () => {
  clock = window.setInterval(() => { now.value = Date.now() }, 30000)
  await Promise.all([loadList(), loadInbox(), loadAgents(), loadLimits()])
})
onUnmounted(() => {
  stopped = true
  if (clock) window.clearInterval(clock)
})

defineExpose({ loadAgents, select })
</script>

<style scoped>
/* The page's own width, not the screen's: an open artifact panel narrows it. */
.atp { container: atp / inline-size; }
.atp-split { display: grid; grid-template-columns: minmax(280px, 352px) minmax(0, 1fr); gap: 20px; align-items: start; }
/* Both parts fit in the window together; what does not fit scrolls inside. */
.atp-side { display: flex; flex-direction: column; gap: 14px; min-width: 0; max-height: calc(100dvh - var(--v-layout-top, 0px) - 32px); position: sticky; top: calc(var(--v-layout-top, 0px) + 16px); }
.atp-agents { flex: none; }
.atp-split .cqa-floating { margin-bottom: 0; background: rgb(var(--v-theme-surface)); }

/* ---------- List ---------- */
.atp-list { display: flex; flex-direction: column; min-height: 0; outline: 0; }
.atp-list > * { flex: none; }
.atp-list > .atp-rows { flex: 0 1 auto; min-height: 0; overflow-y: auto; }
.atp-more { padding: 6px; border-top: 1px solid var(--cqa-line); text-align: center; }
.atp-list-head { display: flex; align-items: center; gap: 2px; padding: 12px 8px 8px 14px; }
.atp-title { margin: 0; font-size: .9375rem; font-weight: 650; }
.atp-new {
  display: flex;
  align-items: center;
  gap: 8px;
  margin: 0 12px 10px;
  padding: 8px 12px;
  border: 1px dashed rgba(var(--v-theme-primary), .45);
  border-radius: 12px;
  background: rgba(var(--v-theme-primary), .04);
  color: color-mix(in srgb, rgb(var(--v-theme-primary)) 72%, rgb(var(--v-theme-on-surface)));
  font: inherit;
  font-size: .875rem;
  font-weight: 600;
  cursor: pointer;
  transition: background-color .15s, border-color .15s;
}
.atp-new:hover { background: rgba(var(--v-theme-primary), .09); border-color: rgb(var(--v-theme-primary)); }
.atp-filters { display: flex; gap: 2px; padding: 0 10px 10px; border-bottom: 1px solid var(--cqa-line); overflow-x: auto; scrollbar-width: none; }
.atp-filters button {
  flex: none;
  display: inline-flex;
  align-items: center;
  gap: 6px;
  height: 30px;
  padding: 0 10px;
  border: 0;
  border-radius: 9px;
  background: none;
  color: var(--cqa-muted);
  font: inherit;
  font-size: .8125rem;
  font-weight: 550;
  cursor: pointer;
  transition: background-color .15s, color .15s;
}
.atp-filters button:hover { color: rgb(var(--v-theme-on-surface)); }
.atp-filters button[aria-pressed='true'] { background: rgba(var(--v-theme-on-surface), .075); color: rgb(var(--v-theme-on-surface)); }
.atp-filters b {
  min-width: 18px;
  padding: 0 5px;
  border-radius: 9px;
  background: rgb(var(--v-theme-warning));
  color: #2b1a00;
  font-size: .7rem;
  line-height: 18px;
  text-align: center;
}
.atp-item {
  position: relative;
  display: grid;
  grid-template-columns: auto minmax(0, 1fr) auto;
  gap: 12px;
  width: 100%;
  padding: 12px 14px;
  border: 0;
  background: none;
  color: inherit;
  font: inherit;
  text-align: start;
  cursor: pointer;
  transition: background-color .15s;
}
.atp-item + .atp-item { border-top: 1px solid var(--cqa-line); }
.atp-item::before {
  content: '';
  position: absolute;
  inset: 10px auto 10px 0;
  width: 3px;
  border-radius: 0 3px 3px 0;
  background: rgb(var(--v-theme-primary));
  transform: scaleY(0);
  transition: transform .25s cubic-bezier(.2, .8, .2, 1);
}
.atp-item:hover { background: rgba(var(--v-theme-on-surface), .035); }
.atp-item.is-active { background: rgba(var(--v-theme-primary), .055); }
.atp-item.is-active::before { transform: none; }
.atp-item-body { min-width: 0; }
.atp-item-title { display: -webkit-box; -webkit-line-clamp: 2; -webkit-box-orient: vertical; overflow: hidden; overflow-wrap: anywhere; font-size: .875rem; font-weight: 550; line-height: 1.4; }
.atp-item-meta { display: flex; gap: 4px; margin-top: 3px; font-size: .77rem; line-height: 1.4; color: var(--cqa-muted); }
.atp-item-meta > :first-child { flex: none; font-weight: 600; }
.atp-item-end { display: grid; align-content: space-between; justify-items: end; gap: 4px; font-size: .73rem; line-height: 1.5; color: var(--cqa-muted); font-variant-numeric: tabular-nums; white-space: nowrap; }
.atp-own { padding: 10px 14px; border-top: 1px solid var(--cqa-line); font-size: .78rem; color: var(--cqa-muted); }
.atp-own a { color: rgb(var(--v-theme-primary)); font-weight: 600; text-decoration: none; }
.atp-own a:hover { text-decoration: underline; }

/* ---------- Start of the page ---------- */
.atp-main { min-width: 0; }
.atp-home { display: grid; grid-template-columns: minmax(0, 1fr); gap: 18px; width: 100%; max-width: 820px; margin-inline: auto; padding-top: 6px; }
.atp-hello { padding: 18px 4px 0; text-align: center; }
.atp-hello h2 { margin: 0; font-size: 1.625rem; font-weight: 600; letter-spacing: -.012em; line-height: 1.3; }
.atp-hello p { max-width: 560px; margin: 6px auto 0; font-size: .875rem; line-height: 1.55; color: var(--cqa-muted); }
.atp-idle { min-height: 260px; justify-content: center; }
.atp-idle span { max-width: 420px; }
.atp-inbox { display: grid; grid-template-columns: minmax(0, 1fr); gap: 12px; }
.atp-inbox h3 { display: flex; align-items: center; gap: 9px; margin: 6px 4px 0; font-size: .875rem; font-weight: 650; }
.atp-inbox-dot { width: 8px; height: 8px; border-radius: 50%; background: rgb(var(--v-theme-warning)); box-shadow: 0 0 0 4px rgba(var(--v-theme-warning), .2); }
.atp-inbox header { display: flex; align-items: center; gap: 10px; margin-bottom: 8px; }
.atp-ask-who { flex: 1; min-width: 0; font-size: .77rem; line-height: 1.4; color: var(--cqa-muted); }
.atp-ask-who > * { display: block; }
.atp-link { padding: 0; border: 0; background: none; color: rgb(var(--v-theme-on-surface)); font: inherit; font-size: .9rem; font-weight: 600; text-align: start; overflow-wrap: anywhere; cursor: pointer; }
.atp-link:hover { color: rgb(var(--v-theme-primary)); }
.atp-new:focus-visible, .atp-filters button:focus-visible, .atp-item:focus-visible, .atp-link:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: -2px; }
.atp-detail { overflow: clip !important; min-height: 320px; }
.atp-back { display: none; }

/* A row that joins, leaves or moves up does so in sight. */
.atp-row-move, .atp-row-enter-active { transition: transform .35s cubic-bezier(.2, .8, .2, 1), opacity .25s; }
.atp-row-leave-active { transition: opacity .15s; }
.atp-row-enter-from { opacity: 0; transform: translateY(-8px); }
.atp-row-leave-to { opacity: 0; }

@container atp (max-width: 880px) {
  .atp-split { grid-template-columns: minmax(0, 1fr); gap: 14px; }
  .atp-side { display: contents; }
  .atp-agents { order: 1; min-width: 0; }
  .atp-main { order: 2; }
  .atp-list { order: 3; scroll-margin-top: calc(var(--v-layout-top, 0px) + 12px); }
  .atp-list > .atp-rows { overflow-y: visible; }
  .atp-has-detail .atp-list, .atp-has-detail .atp-agents { display: none; }
  .atp-back { display: inline-flex; }
  .atp-hello { padding-top: 0; }
  .atp-hello h2 { font-size: 1.375rem; }
  .atp-idle { min-height: 0; }
}
@media (prefers-reduced-motion: reduce) {
  .atp-row-move, .atp-row-enter-active, .atp-row-leave-active, .atp-item::before { transition: none; }
}
</style>
