// A chat where the bot can write to a mission's customer first
// (GET /sales-missions/contacts).
export interface OpeningContact {
  key: string
  kind: 'oa' | 'personal' | 'group'
  channel_name: string
  channel_type: string
  name: string
  last_customer_at: string | null
  usable: boolean
  reason?: string
}

type T = (key: string, params?: Record<string, unknown>) => string

// contactLabel names a chat: "Zalo OA BBI · chat riêng", "Zalo cá nhân Sale Lan · nhóm S084".
export function contactLabel(c: OpeningContact, t: T): string {
  const kind = c.channel_type === 'personal_zalo_import' ? t('sm_open_channel_personal') : t('sm_open_channel_oa')
  const where = c.kind === 'group' ? t('sm_open_group', { name: c.name }) : t('sm_open_private')
  return `${kind} ${c.channel_name} · ${where}`
}
