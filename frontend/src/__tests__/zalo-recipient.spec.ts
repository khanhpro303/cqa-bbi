import { describe, expect, it } from 'vitest'
import {
  readZaloRecipient,
  zaloRecipientFromValue,
  zaloRecipientValue,
} from '../components/channels/zaloRecipient'

describe('Zalo recipient settings', () => {
  it('keeps inheritance, disabled delivery, groups and staff distinct', () => {
    expect(readZaloRecipient(undefined)).toBeNull()
    expect(readZaloRecipient({ kind: 'none' })).toEqual({ kind: 'none' })
    expect(readZaloRecipient({ kind: 'group', id: ' group-1 ' })).toEqual({ kind: 'group', id: 'group-1' })
    expect(readZaloRecipient({ kind: 'staff', id: 'staff-1' })).toEqual({ kind: 'staff', id: 'staff-1' })
    expect(readZaloRecipient({ kind: 'group', id: '' })).toBeNull()
    expect(readZaloRecipient({ kind: 'other', id: 'x' })).toBeNull()
  })

  it('round-trips select values used by the recipient picker', () => {
    for (const recipient of [
      null,
      { kind: 'none' } as const,
      { kind: 'group', id: 'support' } as const,
      { kind: 'staff', id: 'admin' } as const,
    ]) {
      expect(zaloRecipientFromValue(zaloRecipientValue(recipient))).toEqual(recipient)
    }
  })
})
