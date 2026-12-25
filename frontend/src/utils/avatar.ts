// Shared rules for drawing a person (staff, customer, system user) without a
// component-specific copy: which photo is safe, which letters and which color.

const mascotFiles = import.meta.glob<string>('../assets/mascots/*.webp', {
  eager: true, import: 'default', query: '?url&no-inline',
})

/** The ready-made avatars: name (saved in the account) and picture. */
export const mascots = Object.entries(mascotFiles).map(([path, url]) => ({
  name: path.slice(path.lastIndexOf('/') + 1, -'.webp'.length), url,
}))
const mascotUrls = new Map(mascots.map(({ name, url }) => [`mascot:${name}`, url]))

/**
 * The picture of an avatar, or '' when it cannot be shown. A system user can have
 * `mascot:<name>` or `photo:<uuid>` (uploaded); everyone else has a plain https
 * photo, the same rule the backend applies to stored avatars.
 */
export function safeAvatarUrl(raw?: string | null): string {
  const value = (raw || '').trim()
  if (!value || value.length > 2048) return ''
  if (value.startsWith('mascot:')) return mascotUrls.get(value) || ''
  if (/^photo:[0-9a-f-]{36}$/.test(value)) return `/api/v1/avatars/${value.slice('photo:'.length)}`
  try {
    const url = new URL(value)
    return url.protocol === 'https:' && url.hostname && !url.username && !url.password ? value : ''
  } catch {
    return ''
  }
}

/** Who speaks for the app when a person has not picked a mascot. */
export const DEFAULT_MASCOT = 'robot'

/** The mascot a person picked as their avatar, or the app's own. */
export function mascotOf(raw?: string | null): string {
  const value = (raw || '').trim()
  return mascotUrls.has(value) ? value.slice('mascot:'.length) : DEFAULT_MASCOT
}

/** First and last word initials ("Nguyễn Mạnh Cường" → "NC"); one letter for tiny avatars; '' when the name has none. */
export function avatarInitials(name?: string | null, max: 1 | 2 = 2): string {
  const letters = (name || '').normalize('NFC').trim().split(/\s+/)
    .map(word => word.match(/[\p{L}\p{N}]/u)?.[0] || '')
    .filter(Boolean)
  const last = letters[letters.length - 1] || ''
  // Vietnamese given names come last; a trailing number ("Kế toán 2") says little on its own.
  const single = [...letters].reverse().find(letter => /\p{L}/u.test(letter)) || last
  return (max === 1 || letters.length < 2 ? single : letters[0] + last).toLocaleUpperCase('vi')
}

export const AVATAR_TONES = ['#0F766E', '#1D4ED8', '#7C3AED', '#BE185D', '#B45309', '#15803D', '#0369A1', '#9333EA']

/** A stable color per name, so people without a photo are still easy to tell apart. */
export function avatarTone(name?: string | null): string {
  let hash = 0
  for (const char of (name || '').trim()) hash = (hash * 31 + char.codePointAt(0)!) >>> 0
  return AVATAR_TONES[hash % AVATAR_TONES.length]
}
