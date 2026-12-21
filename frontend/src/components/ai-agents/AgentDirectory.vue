<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import AIProviderIcon from '../AIProviderIcon.vue'
import AIModelIcon from '../AIModelIcon.vue'
import ChannelAvatar from '../channels/ChannelAvatar.vue'
import { foldSearchText } from '../chat-memory/labels'
import type { Agent, Team, TeamChannel } from './types'

// The agent list in the same grouped, collapsible layout as the CRM group
// directory: filters on top, one section per audience, one row per agent.
const props = defineProps<{
  agents: Agent[]
  loaded: boolean
  teamsOf: (agentId: string) => Pick<Team, 'id' | 'name' | 'channels'>[]
  channelAvatarUrl: (channel: TeamChannel) => string
}>()
const emit = defineEmits<{ open: [id: string] }>()
const { t } = useI18n()

const search = ref<string | null>('')
const runtime = ref('all')
const status = ref('all')
const noTeam = ref(false)
const sort = ref('az')
const collapsed = ref(new Set<string>())

// One section per audience, in the order people meet them.
const sectionDefs = [
  { key: 'customer', icon: 'mdi-account-group-outline', tone: 'primary' },
  { key: 'staff', icon: 'mdi-shield-account-outline', tone: 'indigo' },
  { key: 'all', icon: 'mdi-account-multiple-outline', tone: 'teal' },
]
const runtimes = computed(() => [
  { value: 'all', title: t('ag_dir_runtime_all') },
  { value: 'langflow', title: 'Langflow' },
  { value: 'native', title: t('ag_runtime_native') },
])
const statuses = computed(() => [
  { value: 'all', title: t('ag_dir_status_all') },
  { value: 'active', title: t('ag_active') },
  { value: 'inactive', title: t('ag_inactive') },
])
const sorts = computed(() => [
  { value: 'az', title: t('ag_dir_sort_az') },
  { value: 'za', title: t('ag_dir_sort_za') },
  { value: 'tools', title: t('ag_dir_sort_tools') },
])

const collator = new Intl.Collator('vi', { numeric: true, sensitivity: 'base' })
const terms = computed(() => foldSearchText(search.value).split(/\s+/).filter(Boolean))
const filtered = computed(() => !!terms.value.length || noTeam.value || runtime.value !== 'all' || status.value !== 'all')

const rows = computed(() => props.agents.map(agent => {
  const teams = props.teamsOf(agent.id)
  const text = foldSearchText([agent.name, agent.key, agent.description, agent.provider, agent.model,
    agent.runtime, ...teams.map(team => team.name)].join(' '))
  return { agent, teams, text }
}))
const matches = computed(() => rows.value.filter(row =>
  (!noTeam.value || row.teams.length === 0) &&
  (runtime.value === 'all' || (runtime.value === 'native') === (row.agent.runtime === 'native')) &&
  (status.value === 'all' || (status.value === 'active') === row.agent.is_active) &&
  terms.value.every(term => row.text.includes(term)),
))
const sections = computed(() => {
  const sorted = [...matches.value].sort((a, b) => {
    if (sort.value === 'tools') {
      const diff = b.agent.tools.length - a.agent.tools.length
      if (diff) return diff
    }
    return collator.compare(a.agent.name, b.agent.name) * (sort.value === 'za' ? -1 : 1)
  })
  const known = new Set(sectionDefs.map(s => s.key))
  return sectionDefs.map(def => ({
    ...def,
    rows: sorted.filter(row => row.agent.audience === def.key || (def.key === 'customer' && !known.has(row.agent.audience))),
  })).filter(section => section.rows.length)
})
const allClosed = computed(() => sections.value.length > 0 && sections.value.every(s => collapsed.value.has(s.key)))

function toggleSection(key: string) {
  const next = new Set(collapsed.value)
  if (next.has(key)) next.delete(key)
  else next.add(key)
  collapsed.value = next
}
function resetFilters() {
  search.value = ''
  runtime.value = 'all'
  status.value = 'all'
  noTeam.value = false
}
watch([search, runtime, status, noTeam], () => { collapsed.value = new Set() })
</script>

<template>
  <div class="agent-directory cqa-directory">
    <div class="filters">
      <v-text-field v-model="search" class="directory-search" data-testid="agent-search"
        :placeholder="t('ag_dir_search')" :aria-label="t('ag_dir_search')"
        prepend-inner-icon="mdi-magnify" clearable single-line hide-details density="compact" />
      <v-select v-model="runtime" :items="runtimes" prepend-inner-icon="mdi-server-outline" single-line
        :aria-label="t('ag_dir_runtime')" hide-details density="compact" data-testid="agent-runtime-filter" />
      <v-select v-model="status" :items="statuses" prepend-inner-icon="mdi-toggle-switch-outline" single-line
        :aria-label="t('ag_dir_status')" hide-details density="compact" data-testid="agent-status-filter" />
      <v-select v-model="sort" :items="sorts" prepend-inner-icon="mdi-sort" single-line
        :aria-label="t('ag_dir_sort')" hide-details density="compact" data-testid="agent-sort" />
      <v-btn class="filter-toggle text-none" data-testid="agent-no-team" :title="t('ag_dir_no_team')" :aria-label="t('ag_dir_no_team')"
        :color="noTeam ? 'primary' : undefined" :variant="noTeam ? 'tonal' : 'outlined'" :aria-pressed="noTeam"
        prepend-icon="mdi-account-network-off-outline" @click="noTeam = !noTeam">
        <span>{{ t('ag_dir_no_team') }}</span>
      </v-btn>
    </div>

    <div class="list-meta">
      <span role="status">{{ matches.length }}<template v-if="filtered"> / {{ agents.length }}</template> {{ t('ag_dir_count') }}</span>
      <v-btn v-if="filtered" size="small" variant="text" color="primary" data-testid="agent-reset" @click="resetFilters">{{ t('ag_dir_reset') }}</v-btn>
      <v-spacer />
      <v-btn v-if="sections.length" size="small" variant="text"
        :prepend-icon="allClosed ? 'mdi-unfold-more-horizontal' : 'mdi-unfold-less-horizontal'"
        @click="collapsed = allClosed ? new Set() : new Set(sections.map(s => s.key))">
        {{ t(allClosed ? 'ag_dir_expand' : 'ag_dir_collapse') }}
      </v-btn>
    </div>

    <section v-for="section in sections" :key="section.key" class="category">
      <h2>
        <button type="button" class="section-toggle" :data-section="section.key"
          :aria-expanded="!collapsed.has(section.key)" :aria-controls="'agent-section-' + section.key"
          @click="toggleSection(section.key)">
          <v-icon size="20" :class="'tone-' + section.tone">{{ section.icon }}</v-icon>
          {{ t(`ag_audience_${section.key}`) }}
          <span class="count">{{ section.rows.length }}</span>
          <v-icon size="20" class="ms-auto">{{ collapsed.has(section.key) ? 'mdi-chevron-down' : 'mdi-chevron-up' }}</v-icon>
        </button>
      </h2>
      <div v-if="!collapsed.has(section.key)" :id="'agent-section-' + section.key">
        <article v-for="{ agent: a, teams } in section.rows" :key="a.id" class="agent-row"
          :class="{ inactive: !a.is_active }" :data-testid="`agent-row-${a.key}`">
          <h3 class="agent-name">
            <button type="button" class="row-toggle" :aria-label="t('ag_dir_open', { name: a.name })" @click="emit('open', a.id)">
              <span class="agent-avatar" :class="'tone-' + section.tone" aria-hidden="true">
                <v-icon size="18">{{ a.kind === 'sales' ? 'mdi-handshake-outline' : 'mdi-robot-outline' }}</v-icon>
              </span>
              <span class="min-w-0">
                <span class="name">{{ a.name }}</span>
                <span class="subtitle">
                  <code class="agent-key">{{ a.key }}</code>
                  <template v-if="a.description"> · {{ a.description }}</template>
                </span>
              </span>
            </button>
          </h3>
          <div class="agent-badges">
            <span v-if="a.tools.length" class="pill tabular">
              <v-icon size="14">mdi-wrench-outline</v-icon>{{ t('ag_dir_tools', { n: a.tools.length }) }}
            </span>
            <span v-else-if="!a.options.sepay_lookup" class="pill pill-muted">{{ t('ag_no_tools') }}</span>
            <span v-if="a.options.sepay_lookup" class="pill">SePay</span>
            <span v-if="a.kind === 'sales'" class="pill pill-sales" :data-testid="`agent-sales-${a.key}`">{{ t('ag_badge_sales') }}</span>
          </div>
          <div class="agent-runtime">
            <span class="runtime-name">{{ a.runtime === 'native' ? t('ag_runtime_native') : 'Langflow' }}</span>
            <span v-if="a.runtime === 'native'" class="runtime-meta">
              <span v-if="a.provider" class="d-inline-flex align-center ga-1">
                <AIProviderIcon :provider="a.provider" :size="14" variant="mark" />
                <span>{{ a.provider }}</span>
              </span>
              <span v-if="a.provider && a.model">/</span>
              <span v-if="a.model" class="d-inline-flex align-center ga-1 min-w-0">
                <AIModelIcon :model="a.model" :provider="a.provider" :size="14" />
                <span class="text-truncate">{{ a.model }}</span>
              </span>
              <span v-if="!a.provider && !a.model">—</span>
            </span>
            <span v-else class="runtime-meta">{{ a.langflow_flow_id ? t('ag_own_flow') : t('ag_engine_flow') }}</span>
          </div>
          <div class="agent-teams">
            <span v-for="team in teams" :key="team.id" class="team-chip">
              <span v-if="team.channels.length" class="team-chip-avatars">
                <span v-for="channel in team.channels" :key="channel.id" role="img" :aria-label="channel.name">
                  <ChannelAvatar :channel-type="channel.channel_type" :channel-id="channel.id"
                    :avatar-url="channelAvatarUrl(channel)" size="16" variant="bare" aria-hidden="true" />
                </span>
              </span>
              <span class="team-chip-name">{{ team.name }}</span>
            </span>
            <span v-if="teams.length === 0" class="no-team">
              <v-icon size="14">mdi-alert-outline</v-icon>{{ t('ag_not_in_team') }}
            </span>
          </div>
          <span class="agent-status" :class="{ on: a.is_active }">
            <span class="dot" aria-hidden="true" />{{ a.is_active ? t('ag_active') : t('ag_inactive') }}
          </span>
        </article>
      </div>
    </section>

    <div v-if="loaded && !matches.length" class="empty">
      <v-icon size="32" class="mb-2">{{ filtered ? 'mdi-magnify-close' : 'mdi-robot-outline' }}</v-icon>
      <div>{{ filtered ? t('ag_dir_none') : t('ag_agents_empty') }}</div>
    </div>
  </div>
</template>

<style scoped>
.filters { grid-template-columns: minmax(0, 1fr) 170px 175px 180px auto; }
.agent-row {
  position: relative;
  display: grid;
  grid-template-columns: minmax(0, 1fr) 150px minmax(150px, 17%) minmax(0, 24%) 96px;
  gap: 12px;
  align-items: center;
  padding: 0 22px 0 20px;
  transition: background-color 120ms ease-out;
}
.agent-row:hover { background-color: rgba(var(--v-theme-on-surface), .035); }
.agent-row:hover .name { color: rgb(var(--v-theme-primary)); }
.agent-row.inactive .name, .agent-row.inactive .agent-avatar { opacity: .6; }
.row-toggle { padding: 12px 0; gap: 12px; }
/* The name button covers the whole row, so any spot opens the agent. */
.row-toggle::after { content: ""; position: absolute; inset: 0; }
.name { display: block; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.subtitle { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.agent-key {
  font-size: .75rem;
  padding: 0 6px;
  border-radius: 5px;
  background: rgba(var(--v-theme-on-surface), .06);
  color: rgba(var(--v-theme-on-surface), .72);
}
.agent-avatar {
  flex: 0 0 auto;
  display: grid;
  place-items: center;
  width: 34px;
  height: 34px;
  border-radius: 10px;
  background: color-mix(in srgb, currentColor 12%, transparent);
}
.agent-avatar.tone-primary { color: rgb(var(--v-theme-primary)); }
.agent-avatar.tone-indigo { color: #657bb8; }
.agent-avatar.tone-teal { color: #26897b; }
.agent-badges, .agent-teams { display: flex; flex-wrap: wrap; gap: 6px; min-width: 0; }
.agent-teams { padding-block: 10px; }
.pill, .team-chip {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  padding: 0 9px;
  border-radius: 999px;
  font-size: .75rem;
  font-weight: 550;
}
.pill { height: 24px; white-space: nowrap; background: rgba(var(--v-theme-primary), .08); color: rgb(var(--v-theme-primary)); }
.pill-muted { background: rgba(var(--v-theme-on-surface), .06); color: var(--cqa-muted); }
.pill-sales { background: rgba(244, 81, 30, .1); color: #d84315; }
.tabular { font-variant-numeric: tabular-nums; }
.team-chip {
  min-height: 24px;
  max-width: 100%;
  gap: 6px;
  padding-block: 3px;
  line-height: 1.3;
  border: 1px solid var(--cqa-line);
  background: rgb(var(--v-theme-surface));
  color: rgba(var(--v-theme-on-surface), .8);
  font-weight: 500;
}
.team-chip-avatars { display: flex; flex-wrap: wrap; flex: 0 0 auto; gap: 3px; max-width: 54px; }
.team-chip-avatars > span { display: flex; }
.team-chip-name { min-width: 0; overflow-wrap: anywhere; }
.no-team { display: inline-flex; align-items: center; gap: 4px; font-size: .75rem; color: #986009; }
.v-theme--dark .no-team { color: #ffbd56; }
.agent-runtime { display: flex; flex-direction: column; min-width: 0; }
.runtime-name { font-weight: 550; font-size: .8125rem; }
.runtime-meta { display: flex; align-items: center; gap: 4px; min-width: 0; font-size: .75rem; color: var(--cqa-muted); }
.agent-status { display: inline-flex; align-items: center; justify-content: flex-end; gap: 6px; font-size: .8125rem; color: var(--cqa-muted); }
.agent-status .dot { width: 8px; height: 8px; border-radius: 50%; background: rgba(var(--v-theme-on-surface), .3); }
.agent-status.on { color: rgb(var(--v-theme-success)); font-weight: 550; }
.agent-status.on .dot { background: rgb(var(--v-theme-success)); box-shadow: 0 0 0 3px rgba(var(--v-theme-success), .16); }

@container directory (max-width: 980px) {
  .filters { grid-template-columns: minmax(0, 1fr) minmax(0, 1fr) minmax(0, 1fr) auto; }
  .directory-search { grid-column: 1 / -1; }
  .agent-row { grid-template-columns: minmax(0, 1fr) minmax(140px, 22%) 96px; gap: 0 12px; }
  .agent-badges { grid-row: 2; grid-column: 1; padding: 0 0 12px 46px; }
  .agent-teams { grid-row: 2; grid-column: 2 / -1; padding-block: 0 12px; }
}
@container directory (max-width: 640px) {
  .filters { grid-template-columns: repeat(3, minmax(0, 1fr)) 40px; gap: 8px; }
  .filters :deep(.v-select .v-field__prepend-inner) { display: none; }
  .filter-toggle { padding: 0; min-width: 0; }
  .filter-toggle :deep(.v-btn__prepend) { margin: 0; }
  .filter-toggle :deep(.v-btn__content) { display: none; }
  .agent-row { display: flex; flex-wrap: wrap; gap: 6px 10px; padding: 0 12px 12px; }
  .agent-name { width: 100%; }
  .agent-badges, .agent-teams { padding: 0; }
  .agent-badges { margin-inline-start: 46px; }
  .agent-teams { flex: 0 0 calc(100% - 46px); margin-inline-start: 46px; order: 1; }
  .agent-runtime { display: none; }
  .agent-status { margin-inline-start: auto; }
  .section-toggle { padding: 12px; }
}
@media (max-width: 640px) {
  .filters { padding: 0 12px; }
}
</style>
