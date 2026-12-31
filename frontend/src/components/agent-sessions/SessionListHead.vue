<template>
  <!-- What a manager starts from here, then what narrows the list below -->
  <div class="slh">
    <div v-if="canCreateBrowser || canReview" class="slh-start">
      <button v-if="canCreateBrowser" type="button" class="slh-new" data-testid="sessions-create-browser" @click="$emit('create')">
        <v-icon size="18">mdi-web-plus</v-icon>{{ $t('as_new_browser') }}
      </button>
      <button
        v-if="canReview"
        type="button"
        class="slh-new"
        :class="{ 'is-icon': canCreateBrowser }"
        :aria-label="$t('as_review_mode')"
        :title="$t('as_review_mode')"
        data-testid="sessions-review-mode"
        @click="$emit('select-mode', 'review')"
      >
        <v-icon size="18">mdi-creation-outline</v-icon><span v-if="!canCreateBrowser">{{ $t('as_review_mode') }}</span>
      </button>
    </div>

    <div class="slh-tools">
      <v-text-field
        v-model="q"
        :placeholder="$t('as_search')"
        :aria-label="$t('as_search')"
        prepend-inner-icon="mdi-magnify"
        density="compact"
        variant="outlined"
        hide-details
        clearable
        class="slh-search"
        data-testid="sessions-search"
      />
      <v-badge :model-value="narrowed > 0" :content="narrowed" color="primary" offset-x="6" offset-y="6">
        <v-btn
          icon="mdi-tune-variant"
          variant="text"
          size="small"
          :color="filtersOpen || narrowed ? 'primary' : undefined"
          :aria-label="$t('filter')"
          :title="$t('filter')"
          :aria-expanded="filtersOpen"
          data-testid="sessions-filters"
          @click="filtersOpen = !filtersOpen"
        />
      </v-badge>
      <v-menu location="bottom end">
        <template #activator="{ props: menu }">
          <v-btn v-bind="menu" icon="mdi-dots-horizontal" variant="text" size="small" :loading="loading" :aria-label="$t('more_actions')" :title="$t('more_actions')" data-testid="sessions-cleanup" />
        </template>
        <v-list density="compact" class="slh-menu">
          <v-list-item prepend-icon="mdi-refresh" :title="$t('as_refresh')" data-testid="sessions-refresh" @click="$emit('refresh')" />
          <v-list-item v-if="agents.length" prepend-icon="mdi-cog-outline" append-icon="mdi-chevron-right" :title="$t('as_config_agent')" data-testid="sessions-config-agent">
            <v-menu activator="parent" submenu open-on-click @update:model-value="(open: boolean) => open && $emit('load-grants')">
              <v-list density="compact" max-height="360" class="slh-menu">
                <v-list-item
                  v-for="agent in agents"
                  :key="agent.id"
                  :title="agent.name"
                  :subtitle="configSubtitle(agent)"
                  :data-testid="`sessions-config-${agent.id}`"
                  @click="$emit('open-agent', agent.id)"
                >
                  <template #prepend><AgentTile :name="agent.name" :size="28" class="mr-3" /></template>
                </v-list-item>
              </v-list>
            </v-menu>
          </v-list-item>
          <v-divider class="my-1" />
          <v-list-item v-if="canEdit" prepend-icon="mdi-checkbox-multiple-marked-outline" :title="$t('as_select_mode')" data-testid="sessions-select-mode" @click="$emit('select-mode', 'delete')" />
          <v-list-item v-if="canEdit" prepend-icon="mdi-filter-remove-outline" :title="$t('as_delete_matching')" data-testid="sessions-delete-matching" @click="$emit('delete-matching')" />
          <v-list-item prepend-icon="mdi-timer-sand" :title="$t('as_retention')" data-testid="sessions-retention" @click="$emit('retention')" />
        </v-list>
      </v-menu>
    </div>

    <SmoothFold :open="filtersOpen" keep>
      <div class="slh-filters">
        <v-select v-model="source" :items="sourceItems" density="compact" variant="outlined" hide-details data-testid="sessions-source" />
        <v-select v-model="agent" :items="agentItems" density="compact" variant="outlined" hide-details data-testid="sessions-agent" />
      </div>
    </SmoothFold>

    <div class="slh-states" role="group" :aria-label="$t('filter')" data-testid="sessions-state">
      <button v-for="item in states" :key="item.value" type="button" :aria-pressed="(state || '') === item.value" :data-testid="`sessions-state-${item.value || 'all'}`" @click="state = item.value">
        {{ item.title }}
      </button>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import AgentTile from '../agent-tasks/AgentTile.vue'
import type { Agent } from '../ai-agents/types'
import SmoothFold from './SmoothFold.vue'
import { sourceMeta, type Translator } from './sessionFormat'
import type { SessionSource } from './types'

const STATES = ['', 'active', 'attention', 'done', 'failed']

const props = defineProps<{
  tr: Translator
  sources: SessionSource[]
  agents: Agent[]
  loading?: boolean
  canEdit?: boolean
  canReview?: boolean
  canCreateBrowser?: boolean
  configSubtitle: (agent: Agent) => string
}>()
defineEmits<{
  create: []
  refresh: []
  'select-mode': [mode: 'review' | 'delete']
  'delete-matching': []
  retention: []
  'load-grants': []
  'open-agent': [id: string]
}>()
// The clear button of the search box sets it to null.
const q = defineModel<string | null>('q', { default: '' })
const source = defineModel<string>('source', { default: '' })
const agent = defineModel<string>('agent', { default: '' })
const state = defineModel<string>('state', { default: '' })

const narrowed = computed(() => [source.value, agent.value].filter(Boolean).length)
const filtersOpen = ref(narrowed.value > 0)
const sourceItems = computed(() => [
  { title: props.tr.t('as_source_all'), value: '' },
  ...props.sources.map(item => ({ title: sourceMeta(item.key, props.tr).label, value: item.key })),
])
const agentItems = computed(() => [
  { title: props.tr.t('as_agent_all'), value: '' },
  ...props.agents.map(item => ({ title: item.name, value: item.id })),
])
const states = computed(() => STATES.map(value => ({ value, title: props.tr.t(`as_state_${value || 'all'}`) })))
</script>

<style scoped>
.slh { flex: none; padding: 12px 12px 0; border-block-end: 1px solid var(--cqa-line); }
.slh-start { display: flex; gap: 8px; margin-block-end: 10px; }
.slh-new {
  display: flex;
  flex: 1;
  align-items: center;
  justify-content: center;
  gap: 8px;
  min-inline-size: 0;
  min-block-size: 40px;
  padding: 0 12px;
  border: 1px dashed rgba(var(--v-theme-primary), 0.45);
  border-radius: 12px;
  background: rgba(var(--v-theme-primary), 0.04);
  color: color-mix(in srgb, rgb(var(--v-theme-primary)) 72%, rgb(var(--v-theme-on-surface)));
  font: inherit;
  font-size: 0.875rem;
  font-weight: 600;
  cursor: pointer;
  transition: background-color 0.15s ease, border-color 0.15s ease;
}
.slh-new.is-icon { flex: none; inline-size: 40px; padding: 0; border-style: solid; border-color: var(--cqa-line); background: none; }
.slh-new:hover { border-color: rgb(var(--v-theme-primary)); background: rgba(var(--v-theme-primary), 0.09); }
.slh-tools { display: flex; align-items: center; gap: 2px; }
.slh-search { flex: 1; min-inline-size: 0; margin-inline-end: 4px; }
.slh-search :deep(.v-field) { border-radius: 10px; font-size: 0.875rem; }
.slh-tools .v-btn { inline-size: 36px; block-size: 36px; color: var(--cqa-muted); }
.slh-filters { display: grid; grid-template-columns: repeat(auto-fit, minmax(140px, 1fr)); gap: 8px; padding-block-start: 10px; }
.slh-filters > * { min-inline-size: 0; }
.slh-filters :deep(.v-field) { border-radius: 10px; font-size: 0.8125rem; }
.slh-states { display: flex; gap: 2px; margin-inline: -4px; padding-block: 8px; overflow-x: auto; scrollbar-width: none; }
.slh-states button {
  flex: none;
  min-block-size: 30px;
  padding: 0 9px;
  border: 0;
  border-radius: 9px;
  background: none;
  color: var(--cqa-muted);
  font: inherit;
  font-size: 0.8125rem;
  font-weight: 500;
  cursor: pointer;
  transition: background-color 0.18s ease, color 0.18s ease;
}
.slh-states button:hover { color: rgb(var(--v-theme-on-surface)); }
.slh-states button[aria-pressed='true'] { background: rgba(var(--v-theme-on-surface), 0.075); color: rgb(var(--v-theme-on-surface)); font-weight: 600; }
.slh-new:focus-visible, .slh-states button:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: -2px; }
@media (pointer: coarse) {
  .slh-new { min-block-size: 44px; }
  .slh-new.is-icon { inline-size: 44px; }
  .slh-tools .v-btn { inline-size: 44px; block-size: 44px; }
  .slh-states button { min-block-size: 40px; }
}
</style>
