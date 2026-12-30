<!-- Agent editor: the tools the agent may call, by group, with what each one
     does; the websites it may open; and what the system brings by itself. -->
<template>
  <section class="cqa-section" aria-labelledby="agent-section-tools">
    <header class="cqa-section-head">
      <h3 id="agent-section-tools">{{ t('ag_field_tools') }}</h3>
      <p>{{ t('ag_tools_hint') }}</p>
    </header>

    <v-alert v-if="errors.tools" type="error" variant="tonal" density="compact" class="mb-3">{{ errors.tools }}</v-alert>
    <v-alert v-if="errors['options.sepay_lookup']" type="error" variant="tonal" density="compact" class="mb-3">{{ errors['options.sepay_lookup'] }}</v-alert>
    <v-alert v-if="tools.idleTaskTools.length" type="warning" variant="tonal" density="compact" class="mb-3" data-testid="agent-tools-idle">
      {{ t('ag_tools_idle', { tools: tools.idleTaskTools.map(toolLabel).join(', ') }) }}
    </v-alert>
    <v-alert v-if="!tools.selected.length" type="info" variant="tonal" density="compact" class="mb-3">{{ t('ag_tools_empty') }}</v-alert>
    <!-- A sales agent reads the customer's history and suggestions through these tools -->
    <v-alert v-if="missingSalesContext.length" type="info" variant="tonal" density="compact" class="mb-3" icon="mdi-account-search-outline" data-testid="agent-sales-context-tip">
      <div>{{ t('ag_sales_context_tip', { tools: missingSalesContext.map(toolLabel).join(', ') }) }}</div>
      <v-btn v-if="!readonly" size="small" variant="tonal" color="primary" class="mt-2" prepend-icon="mdi-check-all" data-testid="agent-sales-context-tick" @click="tools.setTools(missingSalesContext, true)">{{ t('ag_sales_context_tick') }}</v-btn>
    </v-alert>

    <div class="bar">
      <v-text-field
        v-model="tools.query"
        :placeholder="t('ag_tools_search')"
        :aria-label="t('ag_tools_search')"
        prepend-inner-icon="mdi-magnify"
        density="compact"
        hide-details
        clearable
        data-testid="tool-search"
      />
      <ViewModeToggle :model-value="tools.view" :label="t('ag_tools_view')" :options="views" data-testid="tool-view" @update:model-value="tools.show" />
    </div>
    <div class="bar-actions">
      <span class="cqa-state is-grey" data-testid="agent-tools-count">{{ t('ag_tools_count', { n: tools.selected.length }) }}</span>
      <v-spacer />
      <v-btn size="small" variant="text" :disabled="!listed" data-testid="tool-panels-toggle" @click="tools.toggleAllPanels">{{ tools.allOpen ? t('ag_tools_collapse_all') : t('ag_tools_expand_all') }}</v-btn>
      <template v-if="!readonly">
        <v-btn size="small" variant="text" data-testid="tools-select-all" @click="tools.selectAll">{{ t('ag_tools_all_listed') }}</v-btn>
        <v-btn size="small" variant="text" :disabled="!tools.selected.length" data-testid="tools-clear" @click="tools.clearAll">{{ t('ag_tools_clear_listed') }}</v-btn>
      </template>
    </div>

    <ToolAccordion v-show="listed" v-model:open="tools.open" :groups="tools.panels" :selected="tools.selected" :readonly="readonly" @set="tools.setTools">
      <!-- Website access has its own scope and version, saved by the same button.
           Bulk selection never changes it. -->
      <v-expansion-panel v-if="showBrowser" v-show="tools.visibleExtras.includes(BROWSER_PANEL)" :value="BROWSER_PANEL" elevation="0" class="tool-panel" data-testid="tool-group-browser">
        <v-expansion-panel-title class="tool-panel-title">
          <span class="tool-panel-icon"><v-icon size="18">mdi-web</v-icon></span>
          <span class="tool-panel-name"><strong>{{ t('ag_browser_title') }}</strong><small>{{ t('ag_browser_hint') }}</small></span>
        </v-expansion-panel-title>
        <v-expansion-panel-text eager>
          <BrowserAgentSettings ref="browser" :tenant-id="tenantId" :agent-id="agentId" :runtime="draft.runtime" :readonly="readonly" @grant-saved="emit('grant-saved')" />
        </v-expansion-panel-text>
      </v-expansion-panel>
    </ToolAccordion>
    <p v-if="!listed" class="none" data-testid="tool-search-empty">
      {{ tools.query ? t('ag_tools_search_empty', { q: tools.query }) : t('ag_tools_group_none') }}
    </p>

    <details v-if="builtin.length" class="cqa-panel cqa-fold mt-4" data-testid="agent-builtin-tools">
      <summary>
        <span class="cqa-fold-icon"><v-icon size="18">mdi-auto-fix</v-icon></span>
        <span class="cqa-fold-name"><strong>{{ t('ag_builtin_title') }}</strong><small>{{ t('ag_builtin_hint') }}</small></span>
        <v-icon size="20">mdi-chevron-down</v-icon>
      </summary>
      <div class="cqa-fold-body">
        <template v-for="group in builtin" :key="group.when">
          <h4>{{ t(`ag_builtin_${group.when}`) }}</h4>
          <dl :data-testid="`agent-builtin-${group.when}`">
            <div v-for="name in group.tools" :key="name">
              <dt>{{ toolLabel(name) }}</dt>
              <dd>{{ toolHelp(name) }}</dd>
            </div>
          </dl>
        </template>
      </div>
    </details>
    <p class="foot">{{ t('ag_tools_prompt_hint', { count: sharedRuleCount }) }}</p>
  </section>
</template>

<script setup lang="ts">
import { computed, nextTick, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import ViewModeToggle from '../ViewModeToggle.vue'
import BrowserAgentSettings from './BrowserAgentSettings.vue'
import type { Agent, ToolInfo } from './types'
import ToolAccordion from './ToolAccordion.vue'
import { builtinTools } from './agentRules'
import { useAgentTools } from './useAgentTools'
import { useToolText } from './toolText'

const BROWSER_PANEL = 'browser_mcp'
const BROWSER_WORDS = 'Trình duyệt MCP Browser MCP Steel Kitesurf Cloudflare Playwright website'
// Read tools that give a sales agent the customer's purchase history and
// product suggestions (also put in its prompt beforehand when ticked).
const SALES_CONTEXT_TOOLS = ['customer_purchase_history', 'recommend_products']

const props = defineProps<{
  tenantId: string
  agentId: string
  catalog: ToolInfo[]
  // AI Engine rules every agent reads, whatever its tools.
  sharedRuleCount: number
  errors: Record<string, string>
  // The person may see which websites the agent opens.
  showBrowser?: boolean
  readonly?: boolean
}>()
const draft = defineModel<Agent>({ required: true })
const emit = defineEmits<{ 'grant-saved': [] }>()
const { t } = useI18n()
const { toolLabel, toolHelp } = useToolText()

const tools = reactive(useAgentTools(draft, () => props.catalog, () => props.showBrowser ? [{ key: BROWSER_PANEL, words: BROWSER_WORDS }] : []))
const listed = computed(() => tools.panels.length + tools.visibleExtras.length > 0)
const views = computed(() => [
  { value: 'all' as const, label: t('ag_tools_view_all') },
  { value: 'on' as const, label: t('ag_tools_view_on') },
])
const missingSalesContext = computed(() => tools.sales
  ? SALES_CONTEXT_TOOLS.filter(name => props.catalog.some(tool => tool.name === name) && !tools.isOn(name)) : [])
const builtin = computed(() => builtinTools(props.catalog, {
  runsTasks: tools.runsTasks, chatsWithStaff: !tools.sales && draft.value.audience !== 'customer',
}))

const browser = ref<InstanceType<typeof BrowserAgentSettings> | null>(null)
// Opens the website panel and brings it into view: it holds what stopped a save.
async function openBrowser() {
  tools.openPanel(BROWSER_PANEL)
  await nextTick()
  browser.value?.$el?.scrollIntoView?.({ block: 'center' })
}

defineExpose({ browser, openBrowser, tools })
</script>

<style scoped>
.bar { display: flex; align-items: center; flex-wrap: wrap; gap: 8px 10px; }
.bar > .v-text-field { flex: 1 1 240px; min-width: 0; }
.bar-actions { display: flex; align-items: center; flex-wrap: wrap; gap: 2px 4px; margin: 6px 0; font-size: 0.8125rem; }
/* On a phone the count takes its own line, the buttons the next. */
@media (max-width: 599px) {
  .bar-actions > .cqa-state { flex: 1 0 100%; }
  .bar-actions > .v-spacer { display: none; }
}
.none { margin: 20px 0; color: var(--cqa-muted); font-size: 0.875rem; text-align: center; }
h4 { margin: 14px 0 4px; font-size: 0.8125rem; font-weight: 600; line-height: 1.4; }
dl { margin: 0; }
dl > div { padding: 6px 0; border-top: 1px solid var(--cqa-line); }
dt { font-size: 0.8125rem; font-weight: 550; line-height: 1.4; }
dd { margin: 0; color: var(--cqa-muted); font-size: 0.8125rem; line-height: 1.5; }
.foot { margin: 14px 0 0; color: var(--cqa-muted); font-size: 0.8125rem; line-height: 1.5; }
</style>
