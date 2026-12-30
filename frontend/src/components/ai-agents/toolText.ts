// The words the app shows for a tool and a group of tools. A tool without
// wording shows its own name (ai-agents-tool-help.spec keeps both complete).
import { useI18n } from 'vue-i18n'
import { toolHelpKey, toolLabelKey } from './agentRules'

export function useToolText() {
  const { t, te } = useI18n()
  const words = (key: string, fallback: string) => te(key) ? t(key) : fallback
  return {
    toolLabel: (name: string) => words(toolLabelKey(name), name),
    toolHelp: (name: string) => words(toolHelpKey(name), ''),
    groupLabel: (group: string) => words(`ag_group_${group}`, group),
    groupHint: (group: string) => words(`ag_group_${group}_hint`, ''),
  }
}
