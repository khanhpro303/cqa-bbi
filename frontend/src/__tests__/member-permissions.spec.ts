import { describe, expect, it } from 'vitest'
import { PERMISSION_GROUPS, PERMISSION_PRESETS, completePermissions, matchingPreset, parsePermissions, presetPermissions } from '../utils/memberPermissions'

describe('member permission presets', () => {
  it('only uses known groups', () => {
    const keys = new Set(PERMISSION_GROUPS.map(g => g.key))
    for (const preset of PERMISSION_PRESETS) {
      for (const [key, value] of Object.entries(preset.permissions)) {
        expect(keys.has(key)).toBe(true)
        expect(['', 'r', 'rw']).toContain(value)
      }
      expect(preset.permissions.settings).toBeUndefined()
    }
  })

  it('round-trips a preset through matchingPreset', () => {
    for (const preset of PERMISSION_PRESETS) {
      expect(matchingPreset(presetPermissions(preset.key)!)).toBe(preset.key)
    }
    expect(matchingPreset({ ...presetPermissions('cs_staff')!, settings: 'r' })).toBe('')
  })

  it('fills every group when parsing stored JSON', () => {
    const parsed = parsePermissions('{"messages":"rw"}')
    expect(Object.keys(parsed)).toEqual(PERMISSION_GROUPS.map(g => g.key))
    expect(parsed.messages).toBe('rw')
    expect(parsed.crm).toBe('')
    expect(parsePermissions('{')).toEqual(completePermissions())
  })

  it('keeps Hội thoại and Chất lượng CSKH independently configurable', () => {
    expect(parsePermissions('{"messages":"rw","service_quality":""}')).toMatchObject({ messages: 'rw', service_quality: '' })
    expect(parsePermissions('{"messages":"","service_quality":"r"}')).toMatchObject({ messages: '', service_quality: 'r' })
    for (const preset of PERMISSION_PRESETS) {
      expect(presetPermissions(preset.key)?.service_quality).toBe(preset.permissions.messages)
    }
  })
})
