import { ZALO_LOGO_URL } from './channel'

export type NotificationBrandKind = 'smtp' | 'resend' | 'telegram' | 'zalo' | 'zalo_oa' | 'email'

export const TELEGRAM_LOGO_URL = '/assets/brand/telegram-logo.svg'
export const RESEND_LOGO_URL = '/assets/brand/resend-logo.svg'

export interface NotificationBrandMeta {
  kind: NotificationBrandKind
  label: string
  color: string
  logoUrl?: string
  icon?: string
  shape: 'circle' | 'rounded'
}

const BRAND_META: Record<NotificationBrandKind, NotificationBrandMeta> = {
  smtp: {
    kind: 'smtp',
    label: 'SMTP',
    color: 'blue',
    icon: 'mdi-email-fast-outline',
    shape: 'rounded',
  },
  resend: {
    kind: 'resend',
    label: 'Resend',
    color: 'grey-darken-3',
    logoUrl: RESEND_LOGO_URL,
    shape: 'rounded',
  },
  telegram: {
    kind: 'telegram',
    label: 'Telegram',
    color: 'info',
    logoUrl: TELEGRAM_LOGO_URL,
    shape: 'circle',
  },
  zalo: {
    kind: 'zalo',
    label: 'Nhóm Zalo',
    color: 'blue',
    logoUrl: ZALO_LOGO_URL,
    shape: 'rounded',
  },
  zalo_oa: {
    kind: 'zalo_oa',
    label: 'Zalo (chiến dịch)',
    color: 'blue',
    logoUrl: ZALO_LOGO_URL,
    shape: 'rounded',
  },
  email: {
    kind: 'email',
    label: 'Email',
    color: 'teal',
    icon: 'mdi-email-outline',
    shape: 'rounded',
  },
}

/** Normalize a provider or channel_type string into a known notification brand key. */
export function normalizeNotificationBrand(value?: string | null): NotificationBrandKind {
  const normalized = (value || '').trim().toLowerCase()
  switch (normalized) {
    case 'personal_zalo_import': return 'zalo'
    case 'smtp':
    case 'resend':
    case 'telegram':
    case 'zalo':
    case 'zalo_oa':
    case 'email':
      return normalized
    default:
      return 'email'
  }
}

/** Return visual metadata (logo/icon, label, color) for a notification provider or channel type. */
export function notificationBrandMeta(value?: string | null): NotificationBrandMeta {
  return BRAND_META[normalizeNotificationBrand(value)]
}

/** Resolve the exact provider brand for a configured output item using loaded tenant routes when available. */
export function resolveOutputBrand(
  output: { type?: string; route_id?: string },
  routes: Array<{ id: string; name?: string; provider: string }> = [],
): NotificationBrandMeta & { routeName?: string } {
  if (output.type === 'zalo') {
    return BRAND_META.zalo
  }
  if (output.route_id) {
    const matched = routes.find(route => route.id === output.route_id)
    if (matched) {
      return {
        ...notificationBrandMeta(matched.provider),
        routeName: matched.name,
      }
    }
  }
  if (output.type === 'telegram') {
    return BRAND_META.telegram
  }
  return BRAND_META.email
}
