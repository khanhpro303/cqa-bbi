<template>
  <!-- Phiên agent fills the window and scrolls in its own panes (DefaultLayout); the other tabs scroll as a page. -->
  <div class="agents-page" :class="{ 'is-fill': tab === 'sessions', 'is-screen': readingSession }">
    <!-- The agent on/off switch sits under the title; its notices wrap
         below it only when they have something to say. -->
    <ModuleHero :compact="tab === 'sessions'" :scene="salesPage ? 'sales-missions' : 'ai-agents'" :title="$t(salesPage ? 'ag_tab_missions' : 'nav_ai_agents')"
      :description="!salesPage && tab !== 'tasks' && tab !== 'sessions' ? $t('ag_page_desc') : undefined">
      <template v-if="loaded && canViewAgentsCore" #actions>
        <AgentSwitchCard
          v-model:settings="settings"
          :tenant-id="tenantId"
          :can-switch="canSwitch"
          :teams="teams"
          @changed="reloadData"
          @notify="showSnack"
        />
      </template>
    </ModuleHero>

    <v-alert v-if="loadError" type="error" variant="tonal" class="mb-4">
      {{ loadError }}
      <template #append><v-btn size="small" variant="text" @click="loadAll">{{ $t('retry') }}</v-btn></template>
    </v-alert>

    <v-tabs v-if="visibleTabs.length > 1" v-model="tab" color="primary" class="mb-4" show-arrows data-guide="agents-tabs">
      <v-tab v-if="canViewAgents" value="agents" data-testid="tab-agents">
        <v-icon start size="small">mdi-robot-outline</v-icon>{{ $t('ag_tab_agents') }}
        <v-chip size="x-small" class="ml-2" variant="tonal">{{ agents.length }}</v-chip>
      </v-tab>
      <v-tab v-if="canViewAgents" value="teams" data-testid="tab-teams">
        <v-icon start size="small">mdi-account-group-outline</v-icon>{{ $t('ag_tab_teams') }}
        <v-chip size="x-small" class="ml-2" variant="tonal">{{ teams.length }}</v-chip>
      </v-tab>
      <v-tab v-if="canViewAgentsCore" value="channels" data-testid="tab-channels">
        <v-icon start size="small">mdi-connection</v-icon>{{ $t('ag_tab_channels') }}
        <v-chip size="x-small" class="ml-2" variant="tonal">{{ channelRows.length }}</v-chip>
      </v-tab>
      <v-tab v-if="canViewAgentsCore" value="tasks" data-testid="tab-tasks">
        <v-icon start size="small">mdi-clipboard-arrow-right-outline</v-icon>{{ $t('at_tab') }}
      </v-tab>
      <v-tab v-if="canViewSessions" value="sessions" data-testid="tab-sessions">
        <v-icon start size="small">mdi-timeline-text-outline</v-icon>{{ $t('as_tab') }}
      </v-tab>
      <v-tab v-if="salesPage && canViewMissions" value="missions" data-testid="tab-missions">
        <v-icon start size="small">mdi-flag-checkered</v-icon>{{ $t('ag_tab_missions_list') }}
      </v-tab>
      <v-tab v-if="!salesPage && authStore.canView('ai_configuration')" value="models" data-testid="tab-models">
        <v-icon start size="small">mdi-tune-variant</v-icon>{{ $t('ag_tab_models') }}
      </v-tab>
    </v-tabs>

    <v-progress-linear v-if="loading && (loaded || tab !== 'teams')" indeterminate color="primary" class="mb-2" />

    <!-- Task models: also used by the AI Engine bot, so it works with agents off -->
    <TaskModelsPanel
      v-if="tab === 'models' && authStore.canView('ai_configuration')"
      :key="tenantId"
      :tenant-id="tenantId"
      :can-edit="authStore.canEdit('ai_configuration')"
      :agents="agents"
      @notify="showSnack"
      @open-agent="openAgent"
    />

    <!-- Sales missions: lots the bot negotiates for a manager -->
    <SalesMissionsPanel
      v-if="tab === 'missions' && canViewMissions"
      :key="tenantId"
      :tenant-id="tenantId"
      :can-edit="canEditMissions"
      @notify="showSnack"
    />

    <!-- Work given to agents on the app, and the sub-tasks they give each other -->
    <AgentTasksPanel
      v-if="tab === 'tasks' && canViewAgentsCore"
      :key="`tasks-${tenantId}`"
      :tenant-id="tenantId"
      :can-edit="canEdit"
      :can-edit-limits="isManager"
      :can-open-sessions="canViewSessions"
      :own-elsewhere="authStore.canView('personal_assistants') ? authStore.user?.id : undefined"
      :draft="taskDraft"
      @notify="showSnack"
      @open-session="openSession"
    />

    <!-- Every agent run (chat, console, browser) on one timeline -->
    <AgentSessionsPanel
      v-if="tab === 'sessions' && canViewSessions"
      :key="`sessions-${tenantId}-${browserTasksVersion}`"
      :tenant-id="tenantId"
      :agents="agents"
      :can-edit="canEdit"
      :can-edit-retention="canEdit && canEditSales"
      :can-review="canEdit && authStore.canView('ai_engines')"
      :can-edit-rules="authStore.canEdit('ai_engines')"
      @open-agent="openAgent"
      @notify="showSnack"
      @reading="reading = $event"
    />

    <!-- Agents that still answer through Langflow, until the last one is moved -->
    <NativeMoveCard
      v-if="tab === 'agents' && canViewAgents && langflowAgents.length"
      :key="`move-${tenantId}`"
      :tenant-id="tenantId"
      :count="langflowAgents.length"
      :version="browserTasksVersion"
      @open="openAgent"
      @moved="agentChanged"
      @notify="showSnack"
    />

    <!-- Agents -->
    <v-card v-if="tab === 'agents' && canViewAgents" class="cqa-floating" variant="flat" elevation="0" data-testid="panel-agents">
      <div class="cqa-floating-head">
        <p class="flex-grow-1" style="min-width: 240px">{{ $t('ag_agents_intro') }}</p>
        <v-btn v-if="createKinds.length" color="primary" variant="flat" prepend-icon="mdi-plus" class="text-none" data-testid="agent-create" :disabled="!loaded" data-guide="agents-create" @click="openAgent('')">{{ $t('ag_create_agent') }}</v-btn>
      </div>
      <AgentDirectory :agents="agents" :loaded="loaded" :teams-of="teamsOfAgent" :channel-avatar-url="channelAvatarUrl" @open="openAgent" />
    </v-card>

    <!-- Teams -->
    <TeamBoard
      v-if="tab === 'teams' && canViewAgents"
      data-testid="panel-teams"
      :teams="teams"
      :loading="loading"
      :loaded="loaded"
      :agents-off="canViewAgentsCore && loaded && !settings.enabled"
      :has-agents="agents.length > 0"
      :can-create="canEdit"
      :can-edit="canEditTeam"
      :can-test="canTestTeam"
      :members-of="memberStates"
      :channel-avatar-url="channelAvatarUrl"
      :setting-default="settingDefault"
      @create="openTeam(null)"
      @open="openTeam"
      @test="testTeam"
      @make-default="makeDefaultTeam"
    />

    <!-- Channels -->
    <ChatIntakeCard v-if="tab === 'channels' && canViewAgentsCore" :tenant-id="tenantId" :can-edit="canSwitch" @notify="showSnack" />
    <v-card v-if="tab === 'channels' && canViewAgentsCore" class="pa-4" data-testid="panel-channels">
      <div class="text-body-2 text-medium-emphasis mb-3">{{ $t('ag_channels_intro') }}</div>
      <v-alert v-if="!settings.enabled && channelRows.length" type="info" variant="tonal" density="compact" class="mb-3">{{ $t('ag_channels_off_note') }}</v-alert>
      <div style="overflow-x: auto; -webkit-overflow-scrolling: touch;">
        <v-table density="comfortable" style="min-width: 760px;">
          <thead>
            <tr>
              <th>{{ $t('ag_col_channel') }}</th>
              <th style="width: 340px">{{ $t('ag_col_team') }}</th>
              <th>{{ $t('ag_sender_customer') }}</th>
              <th>{{ $t('ag_sender_staff') }}</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="row in channelRows" :key="row.channel.id" :data-testid="`channel-row-${row.channel.id}`">
              <td class="py-2">
                <div class="d-flex align-center ga-2">
                  <ChannelAvatar :channel-type="row.channel.channel_type" :channel-id="row.channel.id" :avatar-url="channelAvatarUrl(row.channel)" size="28" variant="bare" class="flex-shrink-0" aria-hidden="true" />
                  <div>
                    <div class="font-weight-medium">{{ row.channel.name }}</div>
                    <div class="text-caption text-medium-emphasis">{{ $t(`ag_channel_type_${row.channel.channel_type}`) }}</div>
                  </div>
                </div>
              </td>
              <td>
                <v-select
                  :model-value="row.selectValue"
                  :items="teamItems"
                  density="compact"
                  hide-details
                  variant="outlined"
                  :disabled="!canEdit"
                  :loading="savingChannel === row.channel.id"
                  :data-testid="`channel-team-${row.channel.id}`"
                  @update:model-value="v => setChannelTeam(row.channel.id, v as string)"
                />
                <div v-if="settings.enabled && row.ownInactive && defaultTeam" class="text-caption text-warning mt-1">{{ $t('ag_channel_team_inactive') }}</div>
                <div v-if="settings.enabled && row.silentTeam" class="text-caption text-warning mt-1" :data-testid="`channel-silent-${row.channel.id}`">{{ $t('ag_channel_team_silent', { name: row.silentTeam }) }}</div>
              </td>
              <td>
                <span v-if="row.picks.customer">{{ row.picks.customer.name }}</span>
                <v-chip v-else size="x-small" color="warning" variant="tonal" prepend-icon="mdi-volume-off">{{ $t('ag_silent') }}</v-chip>
              </td>
              <td>
                <span v-if="row.picks.staff">{{ row.picks.staff.name }}</span>
                <v-chip v-else size="x-small" color="warning" variant="tonal" prepend-icon="mdi-volume-off">{{ $t('ag_silent') }}</v-chip>
              </td>
            </tr>
            <tr v-if="loaded && channelRows.length === 0">
              <td colspan="4" class="text-center text-medium-emphasis py-8">{{ teams.length ? $t('ag_channels_empty') : $t('ag_channels_no_teams') }}</td>
            </tr>
          </tbody>
        </v-table>
      </div>
    </v-card>

    <AgentEditorDialog
      :can-preview="authStore.canView('ai_engines')"
      v-model="agentDialog"
      :tenant-id="tenantId"
      :agent-id="editingAgentId"
      :catalog="catalog"
      :shared-rules="sharedRules"
      :builtin-guides="builtinGuides"
      :runtimes="runtimes"
      :new-agent="newAgent"
      :readonly="!canEditAgent(editingAgentId)"
      :kinds="createKinds"
      :team-names="editingAgentId ? teamsOfAgent(editingAgentId).map(team => team.name) : []"
      :user-names="userNames"
      :knowledge-tags="knowledgeTags"
      :teammates="agents"
      @saved="agentChanged"
      @deleted="agentChanged"
      @grant-saved="browserGrantSaved"
      @notify="showSnack"
    />

    <TeamEditorDialog
      v-model="teamDialog"
      :tenant-id="tenantId"
      :team="editingTeam"
      :agents="agents"
      :readonly="editingTeam ? !canEditTeam(editingTeam) : !canEdit"
      @saved="reloadData"
      @deleted="reloadData"
      @notify="showSnack"
    />


    <v-snackbar v-model="snackbar" :color="snackColor" timeout="3500">{{ snackText }}</v-snackbar>
  </div>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import api from '../api'
import { useAuthStore } from '../stores/auth'
import { useTestChatStore } from '../stores/testChat'
import NativeMoveCard from '../components/ai-agents/NativeMoveCard.vue'
import AgentSwitchCard from '../components/ai-agents/AgentSwitchCard.vue'
import ChatIntakeCard from '../components/ai-agents/ChatIntakeCard.vue'
import AgentDirectory from '../components/ai-agents/AgentDirectory.vue'
import AgentEditorDialog from '../components/ai-agents/AgentEditorDialog.vue'
import TeamBoard from '../components/ai-agents/TeamBoard.vue'
import TeamEditorDialog from '../components/ai-agents/TeamEditorDialog.vue'
import ChannelAvatar from '../components/channels/ChannelAvatar.vue'
import type { Agent, AgentKind, AgentSettings, BuiltinGuide, KnowledgeTag, NewAgentRuntime, Team, TeamChannel, ToolInfo, ToolRuleRef } from '../components/ai-agents/types'
import { pickAgent } from '../components/ai-agents/agentRules'
import TaskModelsPanel from '../components/ai-agents/TaskModelsPanel.vue'
import SalesMissionsPanel from '../components/ai-agents/SalesMissionsPanel.vue'
import AgentSessionsPanel from '../components/agent-sessions/AgentSessionsPanel.vue'
import AgentTasksPanel from '../components/agent-tasks/AgentTasksPanel.vue'
import { emptyDraft } from '../components/agent-tasks/types'
import { useChannelAvatarRefresh } from '../composables/useChannelAvatarRefresh'
import ModuleHero from '../components/module-hero/ModuleHero.vue'

const route = useRoute()
const router = useRouter()
const { t } = useI18n()
const authStore = useAuthStore()
const testChat = useTestChatStore()
const tenantId = computed(() => route.params.tenantId as string)

const salesPage = computed(() => route.name === 'sales-missions')
const canEdit = computed(() => !salesPage.value && authStore.canEdit('ai_agent_management'))
const isManager = computed(() => ['owner', 'admin'].includes(authStore.tenantPerms.role))
const canSwitch = computed(() => isManager.value && canEdit.value && authStore.canView('ai_engines'))
// Sales agents and sales missions have their own permissions: a sales lead
// may run them without seeing the other agents.
const canViewAgentsCore = computed(() => !salesPage.value && authStore.canView('ai_agent_management'))
// Agent sessions show every run's requester and tools: managers only, as the API.
const canViewSessions = computed(() => canViewAgentsCore.value && isManager.value)
const canEditSales = computed(() => !salesPage.value && authStore.canEdit('sales_agent_management'))
const canViewAgents = computed(() => !salesPage.value && (canViewAgentsCore.value || authStore.canView('sales_agent_management')))
const canViewMissions = computed(() => authStore.canView('sales_missions'))
const canEditMissions = computed(() => authStore.canEdit('sales_missions'))
// The bots are tried in the panel every page shares (components/test-chat).
const canTestSales = computed(() => testChat.modes.includes('sales'))
const createKinds = computed<AgentKind[]>(() => [...(canEdit.value ? [''] as AgentKind[] : []), ...(canEditSales.value ? ['sales'] as AgentKind[] : [])])
function canEditAgent(id: string): boolean {
  if (!id) return createKinds.value.length > 0
  const a = agents.value.find(x => x.id === id)
  return a?.kind === 'sales' ? canEditSales.value : canEdit.value
}
function canEditTeam(team: Team): boolean {
  return team.kind === 'sales' ? canEditSales.value : canEdit.value
}
function canTestTeam(team: Team): boolean {
  return team.members.length > 0 && (team.kind === 'sales' ? canTestSales.value : canEdit.value)
}
function testTeam(team: Team) {
  if (team.kind === 'sales') testChat.open('sales')
  else testChat.open('team', team.id)
}

type Tab = 'agents' | 'teams' | 'channels' | 'tasks' | 'sessions' | 'models' | 'missions'
const tab = ref<Tab>('agents')
// On a phone an open run is a screen of its own (DefaultLayout looks for `is-screen`).
const reading = ref(false)
const readingSession = computed(() => reading.value && tab.value === 'sessions')
const loading = ref(false)
const loaded = ref(false)
const loadError = ref('')

const settings = ref<AgentSettings>({ enabled: false, has_agents: false })
const catalog = ref<ToolInfo[]>([])
const sharedRules = ref<ToolRuleRef[]>([])
const builtinGuides = ref<BuiltinGuide[]>([])
const runtimes = ref<string[]>(['native'])
const newAgent = ref<NewAgentRuntime>()
const agents = ref<Agent[]>([])
const teams = ref<Team[]>([])
const refreshChannelAvatars = computed(() =>
  canViewAgentsCore.value && teams.value.some(team => team.channels.some(channel => channel.channel_type === 'personal_zalo_import')),
)
const refreshedChannelAvatarUrl = useChannelAvatarRefresh(tenantId, refreshChannelAvatars, 'ai-teams')
const userNames = ref<Record<string, string>>({})
// null until the server lists document tags (older servers have no list).
const knowledgeTags = ref<KnowledgeTag[] | null>(null)

const agentDialog = ref(false)
const editingAgentId = ref('')
const teamDialog = ref(false)
const editingTeamId = ref('')
const editingTeam = computed(() => teams.value.find(team => team.id === editingTeamId.value) || null)
const savingChannel = ref('')
const browserTasksVersion = ref(0)
const langflowAgents = computed(() => agents.value.filter(a => a.runtime !== 'native' && canEditAgent(a.id)))

function channelAvatarUrl(channel: TeamChannel): string {
  return refreshedChannelAvatarUrl(
    channel.id,
    channel.avatar_url || '',
  )
}

const snackbar = ref(false)
const snackText = ref('')
const snackColor = ref('success')

function showSnack(text: string, color = 'success') {
  snackText.value = text
  snackColor.value = color
  snackbar.value = true
}

const defaultTeam = computed(() => teams.value.find(team => team.is_default && team.is_active) || null)

function teamsOfAgent(agentId: string): Team[] {
  return teams.value.filter(team => (team.memberships || []).some(m => m.agent_id === agentId) || team.members.some(a => a.id === agentId))
}

// Members in team order with whether they can answer (membership on and
// agent active). Fresh agent data comes from the agent list.
function memberStates(team: Team) {
  const enabled = new Map((team.memberships || []).map(m => [m.agent_id, m.enabled]))
  return team.members.map(a => {
    const agent = agents.value.find(x => x.id === a.id) || a
    return { agent, enabled: enabled.get(a.id) ?? true }
  })
}
function orderedMembers(team: Team) {
  return memberStates(team).map(m => ({ agent: m.agent, on: m.enabled && m.agent.is_active }))
}
function pickFor(team: Team | null, audience: 'customer' | 'staff') {
  if (!team) return null
  return pickAgent(memberStates(team), team.default_agent_id, audience)
}

interface ChannelRow {
  channel: TeamChannel
  selectValue: string
  ownInactive: boolean
  // Name of the team the channel answers through when no agent in it
  // answers anyone, so the channel stays silent.
  silentTeam: string
  picks: { customer: Agent | null, staff: Agent | null }
}

// Every chat channel appears under exactly one team: its own, or the
// default team when it follows the default.
const channelRows = computed<ChannelRow[]>(() => {
  const rows: ChannelRow[] = []
  for (const team of teams.value) {
    for (const ch of team.channels) {
      const own = ch.ai_team_id ? teams.value.find(x => x.id === ch.ai_team_id) || null : null
      const effective = own && own.is_active ? own : defaultTeam.value
      const picks = { customer: pickFor(effective, 'customer'), staff: pickFor(effective, 'staff') }
      rows.push({
        channel: ch,
        selectValue: own && !own.is_default ? own.id : '',
        ownInactive: !!own && !own.is_active,
        silentTeam: effective && !picks.customer && !picks.staff ? effective.name : '',
        picks,
      })
    }
  }
  return rows.sort((a, b) => a.channel.name.localeCompare(b.channel.name, 'vi'))
})

// Teams can share a name (an old "Mặc định" left over from an earlier
// copy), so each option also says how many agents answer through it.
function teamLabel(team: Team): string {
  const answering = orderedMembers(team).filter(m => m.on).length
  const parts = [answering ? t('ag_team_n_agents', { n: answering }) : t('ag_team_empty_short')]
  if (!team.is_active) parts.push(t('ag_inactive').toLowerCase())
  return `${team.name} · ${parts.join(', ')}`
}

const teamItems = computed(() => {
  const explicitTeams = teams.value.filter(team => !team.is_default && team.kind !== 'sales')
    .map(team => ({ title: teamLabel(team), value: team.id }))
  const followDefault = { title: t('ag_channel_follow_default', { name: defaultTeam.value ? teamLabel(defaultTeam.value) : '—' }), value: '' }
  const items = [followDefault, ...explicitTeams]
  return items.map(item => {
    if (!item.value) return item
    const matches = items.filter(other => other !== item && other.title === item.title)
    if (!matches.length) return item
    const shortId = item.value.slice(0, 8)
    const id = matches.some(other => other.value.startsWith(shortId)) ? item.value : shortId
    return { ...item, title: `${item.title} · ${id}` }
  })
})

function openAgent(id: string) {
  editingAgentId.value = id
  agentDialog.value = true
}
function openTeam(team: Team | null) {
  editingTeamId.value = team?.id || ''
  teamDialog.value = true
}

const settingDefault = ref('')
async function makeDefaultTeam(team: Team) {
  if (settingDefault.value || team.is_default || !team.is_active) return
  settingDefault.value = team.id
  try {
    await api.post(`/tenants/${tenantId.value}/ai-teams/${team.id}/default`)
    await loadTeams()
    showSnack(t('ag_team_default_set', { name: team.name }), 'success')
  } catch {
    showSnack(t('ag_save_failed'), 'error')
  } finally {
    settingDefault.value = ''
  }
}

async function setChannelTeam(channelId: string, teamId: string) {
  savingChannel.value = channelId
  try {
    await api.put(`/tenants/${tenantId.value}/channels/${channelId}/ai-team`, { team_id: teamId || '' })
    await loadTeams()
    showSnack(t('ag_channel_saved'), 'success')
  } catch {
    showSnack(t('ag_save_failed'), 'error')
  } finally {
    savingChannel.value = ''
  }
}

async function loadSettings() {
  const { data } = await api.get(`/tenants/${tenantId.value}/settings/ai-agents`)
  settings.value = { enabled: !!data.enabled, has_agents: !!data.has_agents }
}
async function loadCatalog() {
  const { data } = await api.get(`/tenants/${tenantId.value}/ai-agent-tools`)
  catalog.value = data.tools || []
  sharedRules.value = data.shared_rules || []
  builtinGuides.value = data.builtin_guides || []
  runtimes.value = data.runtimes || ['native']
  newAgent.value = data.new_agent
}
async function loadAgents() {
  const { data } = await api.get(`/tenants/${tenantId.value}/ai-agents`)
  agents.value = (data.agents || []).map((a: Agent) => ({ ...a, tools: a.tools || [], knowledge_tags: a.knowledge_tags || [] }))
}
let teamsRequest = 0
let appliedTeamsRequest = 0
async function loadTeams() {
  const tenant = tenantId.value
  const request = ++teamsRequest
  const { data } = await api.get(`/tenants/${tenant}/ai-teams`)
  // A reload started before a promotion may finish after its refresh.
  if (request < appliedTeamsRequest || tenant !== tenantId.value) return
  appliedTeamsRequest = request
  teams.value = (data.teams || []).map((team: Team) => ({
    ...team, members: team.members || [], memberships: team.memberships || [], channels: team.channels || [], silent: team.silent || [], options: team.options || {},
  }))
}
async function loadUsers() {
  try {
    const { data } = await api.get(`/tenants/${tenantId.value}/users`)
    userNames.value = Object.fromEntries((data || []).map((u: { user_id: string, name?: string, email?: string }) => [u.user_id, u.name || u.email || u.user_id]))
  } catch {
    // Names are only used to label revisions.
  }
}

async function loadKnowledgeTags() {
  try {
    const { data } = await api.get(`/tenants/${tenantId.value}/knowledge/tags`)
    knowledgeTags.value = Array.isArray(data?.tags) ? data.tags : null
  } catch {
    knowledgeTags.value = null
  }
}

async function reloadData() {
  if (!canViewAgents.value) return
  try {
    await Promise.all([loadAgents(), loadTeams(), ...(canViewAgentsCore.value ? [loadSettings()] : [])])
  } catch {
    showSnack(t('ag_load_failed'), 'error')
  }
}

async function agentChanged() {
  await reloadData()
  browserTasksVersion.value++
}

function browserGrantSaved() {
  browserTasksVersion.value++
}

async function loadAll() {
  loading.value = true
  loadError.value = ''
  try {
    await Promise.all([
      ...(canViewAgentsCore.value ? [loadSettings()] : []),
      ...(canViewAgents.value ? [loadCatalog(), loadAgents(), loadTeams()] : []),
    ])
    loaded.value = true
  } catch {
    loadError.value = t('ag_load_failed')
  } finally {
    loading.value = false
  }
  if (!canViewAgents.value) return
  loadUsers()
  if (canViewAgentsCore.value) loadKnowledgeTags()
}

// Tabs this page shows, in order. The tab bar, the URL and the panels all
// follow this list, so a tab from the other page is never written back.
const visibleTabs = computed<Tab[]>(() => [
  ...(!salesPage.value && canViewAgents.value ? ['agents', 'teams'] as Tab[] : []),
  ...(canViewAgentsCore.value ? ['channels', 'tasks'] as Tab[] : []),
  ...(canViewSessions.value ? ['sessions'] as Tab[] : []),
  ...(salesPage.value && canViewMissions.value ? ['missions'] as Tab[] : []),
  ...(!salesPage.value && authStore.canView('ai_configuration') ? ['models'] as Tab[] : []),
])

// The task being written stays while the person looks at other tabs.
const taskDraft = ref(emptyDraft())
watch(tenantId, () => { taskDraft.value = emptyDraft() })

// A task's run opens on the sessions tab.
function openSession(id: string) {
  router.replace({ query: { ...route.query, tab: 'sessions', session: id, task: undefined } })
}

// Keep the selected tab in the URL so a link opens the same tab.
watch(tab, v => {
  if (visibleTabs.value.includes(v) && route.query?.tab !== v) router.replace({ query: { ...route.query, tab: v } })
})

watch(() => [route.query?.tab, visibleTabs.value.join()], () => {
  // Old links to the Sales test tab open the panel, over the first tab.
  if (route.query?.tab === 'sales-test' && canTestSales.value) {
    testChat.open('sales')
    router.replace({ query: { ...route.query, tab: visibleTabs.value[0] } })
  }
  // Old links to the browser task tab open the sessions tab, which holds them.
  const q = (route.query?.tab === 'browser-tasks' ? 'sessions' : route.query?.tab) as Tab | undefined
  tab.value = q && visibleTabs.value.includes(q) ? q : visibleTabs.value[0] || 'agents'
}, { immediate: true })
watch(() => [route.name, canViewAgents.value, canViewAgentsCore.value], loadAll, { immediate: true })

defineExpose({ settings, agents, teams, channelRows, teamItems, setChannelTeam, openAgent, openTeam, reloadData, agentChanged, browserGrantSaved, browserTasksVersion, tab })
</script>

<style scoped>
.agents-page.is-fill { display: flex; flex: 1 1 0; flex-direction: column; min-block-size: 0; }
.agents-page.is-fill > * { flex-shrink: 0; }
@media (max-width: 839.98px) { .agents-page.is-fill:not(.is-screen) { display: block; } }
/* Over the padding of the page, from the top bar to the bottom one. */
.agents-page.is-screen { margin: -16px; }
.agents-page.is-screen > :not([data-testid='agent-sessions-panel']) { display: none; }
</style>
