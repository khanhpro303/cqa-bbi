<template>
  <div class="atp" data-testid="agent-tasks-panel">
    <v-card class="pa-3 mb-3">
      <div v-if="!mine" class="text-body-2 text-medium-emphasis mb-3">{{ $t(shown === 'personal' ? 'at_intro_personal' : 'at_intro') }}</div>
      <div class="d-flex flex-wrap align-center ga-2">
        <v-btn-toggle v-if="!mine" v-model="shown" mandatory density="compact" variant="outlined" divided color="primary" data-testid="tasks-scope">
          <v-btn value="" size="small" class="text-none" data-testid="tasks-scope-company">{{ $t('at_scope_company') }}</v-btn>
          <v-btn value="personal" size="small" class="text-none" data-testid="tasks-scope-personal">{{ $t('at_scope_personal') }}</v-btn>
        </v-btn-toggle>
        <v-chip-group v-model="filter" mandatory selected-class="text-primary" data-testid="tasks-filter">
          <v-chip v-for="f in FILTERS" :key="f" :value="f" variant="outlined" size="small" :data-testid="`tasks-filter-${f}`">
            {{ $t(`at_filter_${f}`) }}
          </v-chip>
        </v-chip-group>
        <v-spacer />
        <v-btn icon="mdi-refresh" variant="text" :loading="loading" :aria-label="$t('as_refresh')" data-testid="tasks-refresh" @click="refreshAll" />
        <v-btn v-if="!mine" variant="outlined" prepend-icon="mdi-shield-check-outline" data-testid="tasks-limits" @click="limitsDialog = true">{{ $t('at_limits') }}</v-btn>
        <v-btn v-if="canEdit && shown !== 'personal'" color="primary" variant="flat" prepend-icon="mdi-clipboard-arrow-right-outline" data-testid="tasks-create"
          :disabled="!taskAgents.length" @click="give()">{{ $t('at_create') }}</v-btn>
      </div>
      <v-alert v-if="limitsView && !limitsView.runner_ready" type="warning" variant="tonal" density="compact" class="mt-3" data-testid="tasks-runner-off">
        {{ $t('at_runner_off') }}
      </v-alert>
      <v-alert v-if="!shown && agentsLoaded && !taskAgents.length" type="info" variant="tonal" density="compact" class="mt-3" data-testid="tasks-no-agents">
        {{ $t('at_no_agents') }}
      </v-alert>
      <v-alert v-if="loadError" type="error" variant="tonal" density="compact" class="mt-3">{{ loadError }}</v-alert>
    </v-card>

    <!-- What agents wait for from a person -->
    <v-card v-if="inbox.length" class="pa-3 mb-3 atp-inbox" data-testid="tasks-inbox">
      <div class="d-flex align-center mb-2">
        <v-icon color="warning" class="mr-2">mdi-account-question-outline</v-icon>
        <div class="text-subtitle-2 font-weight-bold">{{ $t('at_inbox', { n: inbox.length }) }}</div>
      </div>
      <div v-for="task in inbox" :key="task.id" class="atp-inbox-item" :data-testid="`tasks-inbox-${task.id}`">
        <div class="d-flex align-center ga-2 mb-1">
          <v-chip size="x-small" color="warning" variant="tonal">{{ $t(`at_ask_${task.question?.kind || 'question'}`) }}</v-chip>
          <a href="#" class="text-body-2 font-weight-medium text-truncate" @click.prevent="select(task.root_id)">{{ task.title }}</a>
          <span class="text-caption text-medium-emphasis text-no-wrap">· {{ task.agent.name || task.agent.id }}</span>
        </div>
        <AgentTaskAnswer :tenant-id="tenantId" :task="task" :can-edit="canEdit" :max-budget="maxBudget" :mine="mine" @answered="refreshAll" @notify="notify" @taught="emit('live')" />
      </div>
    </v-card>

    <div class="atp-split" :class="{ 'atp-has-detail': !!selectedId }">
      <!-- Trees, newest first -->
      <v-card class="atp-pane atp-list">
        <div v-if="!tasks.length && !loading" class="pa-6 text-center text-medium-emphasis" data-testid="tasks-empty">
          <v-icon size="36" class="mb-2">mdi-clipboard-text-outline</v-icon>
          <div>{{ $t(filter === 'open' ? 'at_empty_open' : 'at_empty') }}</div>
        </div>
        <div
          v-for="task in tasks"
          :key="task.id"
          class="atp-item"
          :class="{ 'atp-item-active': task.id === selectedId }"
          :data-testid="`tasks-row-${task.id}`"
          @click="select(task.id)"
        >
          <v-icon :color="STATUS_COLOR[task.status]" size="20">{{ STATUS_ICON[task.status] }}</v-icon>
          <div class="min-w-0">
            <div class="text-body-2 font-weight-medium text-truncate">{{ task.title }}</div>
            <div class="text-caption text-medium-emphasis text-truncate">
              <template v-if="shown === 'personal'">{{ task.assigner.name || task.assigner.id }} · </template>{{ task.agent.name || task.agent.id }} · {{ $t(`at_status_${task.status}`) }} · {{ formatUSD(task.spent_usd) }}
            </div>
          </div>
          <div class="text-caption text-medium-emphasis text-no-wrap">{{ relative(task.updated_at) }}</div>
        </div>
        <div v-if="hasMore" class="pa-2 text-center">
          <v-btn variant="text" size="small" :loading="loadingMore" data-testid="tasks-more" @click="loadMore">{{ $t('at_more') }}</v-btn>
        </div>
      </v-card>

      <v-card class="atp-pane atp-detail">
        <!-- A narrow page (a phone, an open artifact) shows one side: the list is one tap away -->
        <AgentTaskSession v-if="session" :key="`${session.taskId}-${session.id}`" :tenant-id="tenantId" :task-id="session.taskId" :session-id="session.id"
          @back="session = null" @open-agent="emit('open-agent', $event)" />
        <template v-else>
        <v-btn v-if="selectedId" class="atp-back ma-2 mb-0" variant="text" size="small" prepend-icon="mdi-arrow-left" data-testid="tasks-back" @click="select('')">
          {{ $t('as_back') }}
        </v-btn>
        <AgentTaskDetail
          v-if="selectedId"
          ref="detail"
          :tenant-id="tenantId"
          :task-id="selectedId"
          :can-edit="canEdit"
          :can-open-sessions="canOpenSessions || mine"
          :can-watch-live="mine"
          :max-budget="maxBudget"
          :mine="mine"
          @notify="notify"
          @changed="loadList"
          @deleted="removed"
          @open-session="openSession"
          @taught="emit('live')"
        />
        <div v-else class="pa-6 text-center text-medium-emphasis">{{ $t('at_pick') }}</div>
        </template>
      </v-card>
    </div>

    <AgentTaskCreateDialog v-model="createDialog" :tenant-id="tenantId" :agents="taskAgents" :agent-id="createFor" :max-budget="maxBudget" :allow-files="mine" @created="created" />
    <AgentTaskLimitsDialog v-model="limitsDialog" :tenant-id="tenantId" :view="limitsView" :can-edit="canEdit && canEditLimits" @saved="limitsSaved" />
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import api from '../../api'
import { useTenantEventRefresh } from '../../composables/useTenantEvents'
import { relativeTime } from '../agent-sessions/sessionFormat'
import AgentTaskAnswer from './AgentTaskAnswer.vue'
import AgentTaskCreateDialog from './AgentTaskCreateDialog.vue'
import AgentTaskDetail from './AgentTaskDetail.vue'
import AgentTaskLimitsDialog from './AgentTaskLimitsDialog.vue'
import AgentTaskSession from './AgentTaskSession.vue'
import { STATUS_COLOR, STATUS_ICON, formatUSD } from './types'
import type { AgentTask, TaskAgent, TaskLimitsView, TaskScope } from './types'

// Live event the server sends when any task of the tenant changes.
const LIVE_EVENT = 'agent_tasks_updated'
const FILTERS = ['open', 'attention', 'done', 'all'] as const
type Filter = typeof FILTERS[number]
const PAGE = 30

const props = defineProps<{
  tenantId: string
  canEdit: boolean
  canEditLimits?: boolean
  canOpenSessions?: boolean
  // The viewer's own tasks with their personal assistants. Their runs open
  // here: the sessions page is for managers.
  mine?: boolean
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
const inbox = ref<AgentTask[]>([])
const taskAgents = ref<TaskAgent[]>([])
const agentsLoaded = ref(false)
const limitsView = ref<TaskLimitsView | null>(null)
const loading = ref(false)
const loadingMore = ref(false)
const hasMore = ref(false)
const loadError = ref('')
const selectedId = ref(typeof route.query?.task === 'string' ? route.query.task : '')
const maxBudget = ref(100)
const session = ref<{ taskId: string, id: string } | null>(null)
const createDialog = ref(false)
const createFor = ref('')
const limitsDialog = ref(false)
const detail = ref<InstanceType<typeof AgentTaskDetail> | null>(null)
const now = ref(Date.now())
let listVersion = 0
let clock: number | undefined
let stopped = false

function base() { return `/tenants/${props.tenantId}/agent-tasks` }
const scope = computed(() => (shown.value ? { scope: shown.value } : {}))
function notify(text: string, color?: string) { emit('notify', text, color) }
function relative(iso: string) { return relativeTime(iso, locale.value, now.value) }

async function loadList() {
  const id = ++listVersion
  loading.value = true
  try {
    const status = filter.value === 'all' ? '' : filter.value
    const { data } = await api.get<{ tasks: AgentTask[] }>(base(), { params: { status, limit: PAGE, ...scope.value } })
    if (id !== listVersion || stopped) return
    tasks.value = Array.isArray(data?.tasks) ? data.tasks : []
    hasMore.value = tasks.value.length >= PAGE
    loadError.value = ''
  } catch {
    if (id === listVersion) loadError.value = t('at_load_failed')
  } finally {
    if (id === listVersion) loading.value = false
  }
}

async function loadMore() {
  const last = tasks.value[tasks.value.length - 1]
  if (!last) return
  const id = listVersion
  loadingMore.value = true
  try {
    const status = filter.value === 'all' ? '' : filter.value
    const { data } = await api.get<{ tasks: AgentTask[] }>(base(), { params: { status, limit: PAGE, before: last.updated_at, ...scope.value } })
    if (id !== listVersion || stopped) return // another list is shown now
    const more = (Array.isArray(data?.tasks) ? data.tasks : []).filter(task => !tasks.value.some(x => x.id === task.id))
    tasks.value = [...tasks.value, ...more]
    hasMore.value = more.length >= PAGE
  } catch {
    notify(t('at_load_failed'), 'error')
  } finally {
    loadingMore.value = false
  }
}

async function loadInbox() {
  // Only the owner of a personal assistant answers it.
  if (shown.value === 'personal') {
    inbox.value = []
    return
  }
  const asked = shown.value
  try {
    const { data } = await api.get<{ tasks: AgentTask[] }>(`${base()}/inbox`, { params: scope.value })
    if (!stopped && asked === shown.value) inbox.value = Array.isArray(data?.tasks) ? data.tasks : []
  } catch {
    if (asked === shown.value) inbox.value = []
  }
}

async function loadAgents() {
  try {
    const { data } = await api.get<{ agents: TaskAgent[], max_budget_usd: number }>(`${base()}/agents`, { params: scope.value })
    taskAgents.value = Array.isArray(data?.agents) ? data.agents : []
    maxBudget.value = data?.max_budget_usd || 100
  } catch {
    taskAgents.value = []
  } finally {
    agentsLoaded.value = true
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
  await Promise.all([loadList(), loadInbox(), detail.value?.load()])
}

function select(id: string) {
  selectedId.value = id
}

function openSession(id: string, taskId: string) {
  if (props.mine) session.value = { taskId, id }
  else emit('open-session', id)
}

// Opens the form, for one agent when given.
function give(agentId = '') {
  createFor.value = agentId
  createDialog.value = true
}

function created(task: AgentTask) {
  notify(t('at_created'))
  filter.value = 'open'
  selectedId.value = task.id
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
})
watch(filter, () => { void loadList() })
watch(shown, () => {
  tasks.value = []
  selectedId.value = ''
  void Promise.all([loadList(), loadInbox()])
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

defineExpose({ tasks, inbox, taskAgents, selectedId, filter, shown, refreshAll, loadAgents, give, select })
</script>

<style scoped>
.atp-split {
  display: grid;
  grid-template-columns: minmax(260px, 380px) minmax(0, 1fr);
  gap: 12px;
  align-items: start;
}
/* The page's own width, not the screen's: an open artifact panel narrows it. */
.atp { container-type: inline-size; }
.atp-back { display: none; }
@container (max-width: 880px) {
  .atp-split { grid-template-columns: minmax(0, 1fr); }
  .atp-split.atp-has-detail .atp-list { display: none; }
  .atp-back { display: inline-flex; }
}
.atp-pane { max-height: calc(100vh - 220px); overflow-y: auto; }
.atp-item {
  display: grid;
  grid-template-columns: 20px minmax(0, 1fr) auto;
  gap: 10px;
  align-items: center;
  padding: 10px 12px;
  cursor: pointer;
  border-bottom: 1px solid rgba(var(--v-border-color), var(--v-border-opacity));
}
.atp-item:hover { background: rgba(var(--v-theme-on-surface), 0.04); }
.atp-item-active { background: rgba(var(--v-theme-primary), 0.08); }
.atp-inbox-item + .atp-inbox-item { border-top: 1px solid rgba(var(--v-border-color), var(--v-border-opacity)); margin-top: 10px; padding-top: 10px; }
.min-w-0 { min-width: 0; }
</style>
