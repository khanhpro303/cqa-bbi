export type ZaloRecipient =
  | null
  | { kind: 'none' }
  | { kind: 'group' | 'staff'; id: string }

export function readZaloRecipient(value: unknown): ZaloRecipient {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return null
  const kind = (value as { kind?: unknown }).kind
  if (kind === 'none') return { kind }
  const id = (value as { id?: unknown }).id
  if ((kind === 'group' || kind === 'staff') && typeof id === 'string' && id.trim()) {
    return { kind, id: id.trim() }
  }
  return null
}

export function zaloRecipientValue(recipient: ZaloRecipient) {
  if (!recipient) return 'inherit'
  if (recipient.kind === 'none') return 'none'
  return `${recipient.kind}:${recipient.id}`
}

export function zaloRecipientFromValue(value: string | null): ZaloRecipient {
  if (!value || value === 'inherit') return null
  if (value === 'none') return { kind: 'none' }
  const separator = value.indexOf(':')
  if (separator < 1) return null
  return readZaloRecipient({ kind: value.slice(0, separator), id: value.slice(separator + 1) })
}
