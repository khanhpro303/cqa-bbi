import { toolLabel, type Translator } from '../agent-sessions/sessionFormat'

/** A tool by the name it has in this chat. */
export function chatToolLabel(tool: string, tr: Translator): string {
  if (tr.te(`apc_tool_${tool}`)) return tr.t(`apc_tool_${tool}`)
  // "Create draft order (old)" is about the Zalo bots, which have a cart; a card here gives out the work.
  return ['draft_order_create', 'internal_work_plan'].includes(tool) ? tr.t(`apc_do_${tool}`) : toolLabel(tool, tr)
}
/** The provider a tool reads from, shown beside its name. */
export const chatToolLogo = (tool: string) => tool === 'search_drive' || tool.startsWith('second_brain_') ? 'mdi-google-drive' : undefined
/** Why something was not done; name is the file that is about. */
export function chatError(code: string, tr: Translator, name = ''): string {
  if (tr.te(`apc_err_${code}`)) return tr.t(`apc_err_${code}`)
  // A file is refused here for what it is refused for on the page of tasks.
  return code.startsWith('at_file_err_') && tr.te(code) ? tr.t(code, { name }) : tr.t('apc_failed')
}

export const clock = (iso: string, locale: string) => new Date(iso).toLocaleTimeString(locale, { hour: '2-digit', minute: '2-digit' })
export function dayAndTime(iso: string, locale: string): string {
  const at = new Date(iso)
  return at.toDateString() === new Date().toDateString() ? clock(iso, locale)
    : at.toLocaleString(locale, { day: '2-digit', month: '2-digit', hour: '2-digit', minute: '2-digit' })
}
