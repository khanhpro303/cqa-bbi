// The checklist of tools of the agent editor: which tools it lists, what is
// ticked, and which groups are open while searching.
import { computed, ref, watch, type Ref } from 'vue'
import { useI18n } from 'vue-i18n'
import type { Agent, ToolInfo } from './types'
import { SALES_REQUIRED_TOOLS, SALES_TOOL_GROUP } from './types'
import { SEPAY_LOOKUP_TOOL, SEPAY_LOOKUP_TOOL_INFO, foldText, groupTools, type ToolGroup, type ToolPanel, type ToolRow } from './agentRules'
import { selectedTools, takesTasks, withTools } from './agentDraft'
import { useToolText } from './toolText'

export type ToolView = 'all' | 'on'

// extra: keys of panels that are not groups of tools (the browser's), with the
// words a search finds them by.
export function useAgentTools(draft: Ref<Agent>, catalog: () => ToolInfo[], extra: () => { key: string, words: string }[]) {
  const { t } = useI18n()
  const { toolLabel, groupLabel } = useToolText()

  const sales = computed(() => draft.value.kind === 'sales')
  const runsTasks = computed(() => takesTasks(draft.value))
  const selected = computed(() => selectedTools(draft.value))
  const isOn = (name: string) => selected.value.includes(name)
  // A Sales agent always has its mission tools, and never reads SePay.
  const isLocked = (name: string) => sales.value && SALES_REQUIRED_TOOLS.includes(name)
  const groups = computed(() => groupTools(
    sales.value ? catalog() : [...catalog(), SEPAY_LOOKUP_TOOL_INFO], selected.value, draft.value.audience,
  ).filter(group => sales.value || group.group !== SALES_TOOL_GROUP))

  function setTools(names: string[], on: boolean) {
    draft.value = withTools(draft.value, on ? names : names.filter(name => !isLocked(name)), on)
  }

  // Search finds a tool by its name, code or group, with or without diacritics.
  const query = ref<string | null>('')
  const folded = computed(() => foldText(query.value || ''))
  // "Ticked only" also keeps the tools that were on when it was chosen, so one
  // that is cleared by mistake is still there to tick again.
  const view = ref<ToolView>('all')
  const kept = ref<string[]>([])
  function show(next: ToolView) {
    kept.value = [...selected.value]
    view.value = next
  }
  const narrowed = computed(() => !!folded.value || view.value === 'on')
  const visibleGroups = computed<ToolGroup[]>(() => groups.value.map(group => {
    const wholeGroup = foldText(groupLabel(group.group)).includes(folded.value)
    return {
      ...group,
      tools: group.tools.filter(({ info }) => (view.value === 'all' || kept.value.includes(info.name) || isOn(info.name))
        && (wholeGroup || foldText(`${toolLabel(info.name)} ${info.name}`).includes(folded.value))),
    }
  }).filter(group => group.tools.length > 0))
  const visibleExtras = computed(() => view.value === 'on' && !folded.value ? []
    : extra().filter(panel => foldText(panel.words).includes(folded.value)).map(panel => panel.key))

  // The whole list starts closed. A narrowed one is short, so what is left of
  // it opens by itself, and can be closed again.
  const opened = ref<string[]>([])
  const closed = ref<string[]>([])
  watch([folded, view], () => { closed.value = [] })
  const panelKeys = computed(() => [...visibleGroups.value.map(group => group.group), ...visibleExtras.value])
  const open = computed<string[]>({
    get: () => narrowed.value ? panelKeys.value.filter(key => !closed.value.includes(key)) : opened.value,
    set: keys => {
      if (narrowed.value) closed.value = panelKeys.value.filter(key => !keys.includes(key))
      else opened.value = keys
    },
  })
  const allOpen = computed(() => panelKeys.value.length > 0 && panelKeys.value.every(key => open.value.includes(key)))
  function toggleAllPanels() {
    open.value = allOpen.value ? [] : [...panelKeys.value]
  }
  function openPanel(key: string) {
    query.value = ''
    view.value = 'all'
    if (!opened.value.includes(key)) opened.value = [...opened.value, key]
  }

  // "Select all" leaves out what this agent could not use: tools of another
  // audience, and tools for given tasks on an agent that takes none.
  const bulk = (tools: ToolGroup['tools']) => tools
    .filter(({ info, usable }) => usable && !isLocked(info.name) && (runsTasks.value || !info.tasks_only))
    .map(tool => tool.info.name)
  const rowOf = ({ info, usable }: ToolGroup['tools'][number]): ToolRow => ({
    name: info.name,
    code: info.name === SEPAY_LOOKUP_TOOL ? 'sepay_*' : info.name,
    locked: isLocked(info.name),
    blocked: !usable,
    pills: [
      ...(info.writes ? [{ text: t('ag_tool_writes'), tone: 'warning' as const }] : []),
      ...(info.tasks_only ? [{ text: t('ag_tool_tasks_only'), tone: 'info' as const }]
        : info.tasks && runsTasks.value ? [{ text: t('ag_tool_tasks'), tone: 'info' as const }] : []),
      ...(usable ? [] : [{ text: t('ag_tool_not_for_audience'), tone: 'error' as const }]),
      ...(isLocked(info.name) ? [{ text: t('ag_sales_tools_required'), tone: 'quiet' as const }] : []),
    ],
  })
  const panels = computed<ToolPanel[]>(() => visibleGroups.value.map(({ group, tools }) => {
    const whole = groups.value.find(item => item.group === group)?.tools ?? []
    return { group, names: whole.map(tool => tool.info.name), bulk: bulk(whole), tools: tools.map(rowOf) }
  }))
  function clearAll() {
    setTools(selected.value, false)
  }
  // Ticks the rest, and drops what the server would refuse.
  function selectAll() {
    const refused = groups.value.flatMap(group => group.tools).filter(tool => !tool.usable).map(tool => tool.info.name)
    setTools(refused, false)
    setTools(groups.value.flatMap(group => bulk(group.tools)), true)
  }

  // Ticked tools that wait for a given task, on an agent that takes none.
  const idleTaskTools = computed(() => runsTasks.value ? []
    : catalog().filter(tool => tool.tasks_only && isOn(tool.name)).map(tool => tool.name))

  return {
    sales, runsTasks, selected, isOn, setTools, selectAll, clearAll, idleTaskTools,
    query, view, show, panels, visibleExtras, open, allOpen, toggleAllPanels, openPanel,
  }
}
