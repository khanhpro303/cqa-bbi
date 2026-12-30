import { describe, expect, it, vi } from 'vitest'
import { createPinia } from 'pinia'
import { useUserStore } from '../stores/users'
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
      expect(presetPermissions(preset.key)?.service_quality).toBe(preset.permissions.messages || '')
    }
  })
})


it('lets those who care for customers write as the company, and nobody who only looks', () => {
  expect(PERMISSION_GROUPS.find(g => g.key === 'company_zalo')).toMatchObject({ area: 'customers', logo: expect.stringMatching(/zalo/i) })
  for (const preset of PERMISSION_PRESETS) {
    expect(presetPermissions(preset.key)?.company_zalo).toBe(preset.permissions.messages === 'rw' ? 'rw' : '')
  }
})

const api = vi.hoisted(() => ({ get: vi.fn(), put: vi.fn() }))
vi.mock('../api', () => ({ default: api }))

it('keeps a delayed permission update out of the newly opened workspace', async () => {
  const user = { user_id: 'same-user', name: 'Test user', email: 'user@example.test', role: 'member', permissions: '' }
  api.get
    .mockResolvedValueOnce({ data: [{ ...user }] })
    .mockResolvedValueOnce({ data: [{ ...user }] })
  let finishSave!: (value: { data: { permissions: string } }) => void
  api.put.mockImplementationOnce(() => new Promise(resolve => { finishSave = resolve }))
  const store = useUserStore(createPinia())

  await store.fetchUsers('workspace-a')
  const savingA = store.updateRole('workspace-a', user.user_id, 'admin', '{"ai_engines":"rw"}')
  await store.fetchUsers('workspace-b')
  finishSave({ data: { permissions: '{"ai_engines":"rw"}' } })
  await savingA

  expect(store.users).toEqual([user])
})

it('leaves personal assistants off until the owner turns them on', () => {
  expect(PERMISSION_GROUPS.find(g => g.key === 'personal_assistants')?.protected).toBe(true)
  for (const preset of PERMISSION_PRESETS) expect(presetPermissions(preset.key)?.personal_assistants).toBe('')
})

it('gives a warehouse head shipping and nothing else', () => {
  expect(Object.entries(presetPermissions('warehouse_head')!).filter(([, grant]) => grant)).toEqual([['dropship', 'rw']])
  // The other jobs keep the shipping they had when it was part of Orders.
  for (const preset of PERMISSION_PRESETS.filter(p => p.key !== 'warehouse_head')) {
    expect(presetPermissions(preset.key)?.dropship).toBe(preset.permissions.orders)
  }
})
