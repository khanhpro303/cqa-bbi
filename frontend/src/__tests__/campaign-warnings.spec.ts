import { createPinia, setActivePinia } from 'pinia'
import { expect, it, vi } from 'vitest'
import { useCampaignWarningsStore } from '../stores/campaignWarnings'

const get = vi.hoisted(() => vi.fn())
vi.mock('../api', () => ({ default: { get } }))
vi.mock('../stores/auth', () => ({
  useAuthStore: () => ({ canView: () => true }),
}))
vi.mock('../stores/channels', () => ({
  useChannelStore: () => ({
    fetchChannels: vi.fn().mockResolvedValue(undefined),
    channels: [
      { id: 'oa', tenant_id: 'a', name: 'BBI', channel_type: 'zalo_oa', is_active: false },
      { id: 'personal', tenant_id: 'a', name: 'Bibiai', channel_type: 'personal_zalo_import', is_active: false },
      { id: 'on', tenant_id: 'a', name: 'Online', channel_type: 'zalo_oa', is_active: true },
      { id: 'other', tenant_id: 'a', name: 'Other', channel_type: 'messenger', is_active: false },
      { id: 'other-tenant', tenant_id: 'b', name: 'Other tenant', channel_type: 'zalo_oa', is_active: false },
    ],
  }),
}))

it('lists only active campaigns targeting disabled Zalo channels, scoped to the tenant', async () => {
  setActivePinia(createPinia())
  const store = useCampaignWarningsStore()
  get.mockResolvedValueOnce({ data: [
    ...['oa', 'personal', 'on', 'other'].map(channelId => ({
      id: 'job-' + channelId, name: 'Campaign ' + channelId, status: 'active', channelId,
    })),
    { id: 'job-other-tenant', name: 'Campaign other tenant', status: 'active', channelId: 'other-tenant' },
    ...['draft', 'paused', 'completed', 'archived'].map(status => ({ id: status, status, channelId: 'oa' })),
  ] })
  await store.fetchWarnings('a')
  expect(store.warnings).toEqual([
    { campaignId: 'job-oa', campaignName: 'Campaign oa', channelName: 'BBI', channelTypeKey: 'channel_zalo' },
    { campaignId: 'job-personal', campaignName: 'Campaign personal', channelName: 'Bibiai', channelTypeKey: 'channel_personal_zalo' },
  ])
  get.mockResolvedValueOnce({ data: [] })
  const next = store.fetchWarnings('b')
  expect(store.count).toBe(0)
  await next
})
