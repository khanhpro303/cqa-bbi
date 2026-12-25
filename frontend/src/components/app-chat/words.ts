import { toolLabel, type Translator } from '../agent-sessions/sessionFormat'

/** A tool by the name it has in this chat. */
export function chatToolLabel(tool: string, tr: Translator): string {
  // "Create draft order (old)" is about the Zalo bots, which have a cart.
  return tool === 'draft_order_create' ? tr.t('apc_do_draft_order_create') : toolLabel(tool, tr)
}
export const chatError = (code: string, tr: Translator) => tr.t(tr.te(`apc_err_${code}`) ? `apc_err_${code}` : 'apc_failed')

export const clock = (iso: string, locale: string) => new Date(iso).toLocaleTimeString(locale, { hour: '2-digit', minute: '2-digit' })
export function dayAndTime(iso: string, locale: string): string {
  const at = new Date(iso)
  return at.toDateString() === new Date().toDateString() ? clock(iso, locale)
    : at.toLocaleString(locale, { day: '2-digit', month: '2-digit', hour: '2-digit', minute: '2-digit' })
}
