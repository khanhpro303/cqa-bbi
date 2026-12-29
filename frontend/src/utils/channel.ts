// Shared helpers for rendering a conversation/channel source by its `channel_type`.
// Valid types come from the backend Channel model: zalo_oa | facebook | personal_zalo_import | instagram | shopee.

type Translate = (key: string, named?: Record<string, unknown>) => string

export const ZALO_LOGO_URL = '/assets/brand/zalo-logo.svg'

// Some endpoints name a channel by the bot that runs on it instead of its stored type.
const TYPE_BY_KIND: Record<string, string> = {
  zalo: 'zalo_oa',
  personal_zalo: 'personal_zalo_import',
  internbot: 'personal_zalo_import',
}

/** The stored channel type for a type or bot kind ('personal_zalo' → 'personal_zalo_import'). */
export function normalizeChannelType(type?: string | null): string {
  const value = (type || '').trim()
  return TYPE_BY_KIND[value] ?? value
}

const LABEL_KEY_BY_TYPE: Record<string, string> = {
  facebook: 'channel_facebook',
  zalo_oa: 'channel_zalo',
  personal_zalo_import: 'channel_personal_zalo',
  instagram: 'channel_instagram',
  shopee: 'channel_shopee',
}

const COLOR_BY_TYPE: Record<string, string> = {
  facebook: 'blue',
  zalo_oa: 'green',
  personal_zalo_import: 'teal',
  instagram: 'pink',
  shopee: 'deep-orange',
}

const BARE_COLOR_BY_TYPE: Record<string, string> = {
  facebook: 'indigo',
  personal_zalo_import: 'teal',
  instagram: 'pink',
  shopee: 'deep-orange',
}

const ICON_BY_TYPE: Record<string, string> = {
  facebook: 'mdi-facebook-messenger',
  personal_zalo_import: 'mdi-cellphone-link',
  instagram: 'mdi-instagram',
  shopee: 'mdi-shopping-outline',
}

// Channels reached only through Pancake, with what the ID of such a Page begins with there.
const PANCAKE_PREFIX_BY_TYPE: Record<string, string> = { instagram: 'igo_', shopee: 'spo_' }

/** Those channels. */
export const PANCAKE_TYPES = Object.keys(PANCAKE_PREFIX_BY_TYPE)

/** Text keys for what the server says when such a Page cannot be connected. */
export const PANCAKE_ERRORS: Record<string, string> = {
  pancake_page_invalid: 'pancake_err_page',
  pancake_page_connected: 'pancake_err_connected',
  pancake_token_refused: 'pancake_err_refused',
  pancake_unavailable: 'pancake_err_unavailable',
  invalid_credentials: 'pancake_err_token',
}

/** What the Pancake Page ID of such a channel begins with, '' for a channel that has its own connection. */
export function pancakePagePrefix(type?: string): string {
  return PANCAKE_PREFIX_BY_TYPE[type || ''] ?? ''
}

/** Whether a channel type represents a Zalo OA channel (renders the Zalo brand logo). */
export function isZaloOaChannel(type?: string): boolean {
  return normalizeChannelType(type) === 'zalo_oa'
}

/** Normalize an optional channel avatar URL. */
export function normalizeAvatarUrl(url?: string | null): string {
  return (url || '').trim()
}

/** Reject unsafe schemes before binding an external avatar URL to an image element. */
export function isSupportedAvatarUrl(url: string): boolean {
  return /^(https?:\/\/|data:image\/|blob:|\/(?!\/))/i.test(url)
}

/** Cache key for tracking broken avatar loads per channel + URL pair. */
export function avatarFailureKey(channelId: string | undefined, avatarUrl?: string | null): string {
  return `${channelId || ''}:${normalizeAvatarUrl(avatarUrl)}`
}

/** Human-readable label for a channel type, translated via the provided `t`. */
export function channelTypeLabel(type: string, t: Translate): string {
  const key = LABEL_KEY_BY_TYPE[type]
  return key ? t(key) : type
}

/** Vuetify color token for a channel type's avatar/chip. */
export function channelTypeColor(type: string): string {
  return COLOR_BY_TYPE[type] ?? 'green'
}

/** Vuetify color token for a channel icon drawn without a colored background. */
export function channelTypeBareColor(type: string): string {
  return BARE_COLOR_BY_TYPE[type] ?? 'medium-emphasis'
}

/** MDI fallback icon for a channel type's avatar. */
export function channelTypeIcon(type: string): string {
  return ICON_BY_TYPE[type] ?? 'mdi-chat'
}

/** The owner's name when the channel is a staff member's own Zalo ('' when it has none), or null for the company's. */
export function readStaffZalo(channel: { external_id: string; metadata?: string }): { owner: string } | null {
  try {
    const { staff_account: staff, account_owners: owners } = JSON.parse(channel.metadata || '{}') as { staff_account?: boolean; account_owners?: { account_external_id?: string; user_name?: string }[] }
    return staff === true ? { owner: owners?.find(owner => (owner.account_external_id ?? '') === channel.external_id)?.user_name ?? '' } : null
  } catch { return null }
}

/** Whose Zalo a chat is on, for the person who looks at it: their own, a colleague's or the company's; '' on other channels. */
export type ZaloAccount = 'mine' | 'staff' | 'company' | ''

/** "Zalo của tôi", "Zalo công ty"; `owner` is the colleague's name. */
export function zaloAccountLabel(account: ZaloAccount | undefined, owner: string | undefined, t: Translate): string {
  if (account === 'staff') return owner ? t('msg_zalo_staff', { name: owner }) : t('msg_zalo_nobody')
  return account ? t(`msg_zalo_${account}`) : ''
}

/** Where a chat comes from, in a word or two. A fanpage goes by the name of its chat app, a linked Zalo by whose it is. */
export function chatSourceLabel(chat: { channel_type: string; account?: ZaloAccount; account_owner?: string }, t: Translate): string {
  if (chat.channel_type === 'facebook') return 'Messenger'
  return (chat.channel_type === 'personal_zalo_import' && zaloAccountLabel(chat.account, chat.account_owner, t)) || channelTypeLabel(chat.channel_type, t)
}
