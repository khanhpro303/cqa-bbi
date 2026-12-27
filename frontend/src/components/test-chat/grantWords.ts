import { useI18n } from 'vue-i18n'
import type { Grant } from './useSalesConsole'

/** Whose ERP data the bot may read in a test, in words. */
export function useGrantWords() {
  const { t, te } = useI18n()
  const named = (prefix: string, key: string) => (te(prefix + key) ? t(prefix + key) : key)

  function grantUsable(g: Grant): boolean {
    return g.erp_token && g.source !== 'none' && !!g.resources?.length
  }
  function grantText(g: Grant): string {
    if (!g.erp_token) return t('sc_grant_no_token')
    if (g.source === 'none') return t('sc_grant_none')
    const who = g.source === 'group' ? t('sc_grant_group', { name: g.name || '' }) : t('sc_grant_customer', { name: g.name || '' })
    const data = (g.resources || []).map(r => named('sc_res_', r)).join(', ')
    return data ? t('sc_grant_line', { who, data }) : t('sc_grant_line_empty', { who })
  }
  const grantIcon = (g: Grant) => (grantUsable(g) ? 'mdi-shield-key-outline' : 'mdi-shield-alert-outline')
  const toolName = (name: string) => named('ag_tool_', name)

  return { grantUsable, grantText, grantIcon, toolName }
}
