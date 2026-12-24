// @vitest-environment happy-dom

import { defineComponent, ref } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import { useZaloRecipientOptions } from '../components/channels/useZaloRecipientOptions'

const api = vi.hoisted(() => ({ get: vi.fn() }))
vi.mock('../api', () => ({ default: api }))

describe('Zalo recipient options', () => {
  it('keeps groups when the independent staff lookup fails', async () => {
    api.get.mockImplementation((url: string) => {
      if (url.endsWith('/crm/groups')) {
        return Promise.resolve({ data: [{
          id: 'group-1', channel_id: 'oa-1', name: 'Điều phối', zalo_group_id: '100',
          channel: { channel_type: 'zalo_oa', is_active: true, name: 'BBI OA' },
        }, {
          id: 'group-customer', channel_id: 'oa-1', name: 'Khách hàng', zalo_group_id: '101', owner_count: 1,
          channel: { channel_type: 'zalo_oa', is_active: true, name: 'BBI OA' },
        }] })
      }
      if (url.endsWith('/zalo-whitelist')) return Promise.reject(new Error('unavailable'))
      return Promise.resolve({ data: [{ id: 'oa-1', channel_type: 'zalo_oa', is_active: true }] })
    })

    let options!: ReturnType<typeof useZaloRecipientOptions>
    const wrapper = mount(defineComponent({
      setup() {
        options = useZaloRecipientOptions(ref('tenant-1'), ref('oa-1'))
        return () => null
      },
    }))
    await flushPromises()

    expect(options.loading.value).toBe(false)
    expect(options.loadFailed.value).toBe(true)
    expect(options.groupOptions.value).toEqual([{ title: 'Điều phối · BBI OA', value: 'group-1' }])
    expect(options.defaultGroupOptions.value).toEqual([{ title: 'Điều phối', value: 'group-1' }])
    expect(options.staffOptions.value).toEqual([])
    wrapper.unmount()
  })
  it('offers the same personal recipients for all internal alerts', async () => {
    const oa = { id: 'oa-1', name: 'BBI OA', channel_type: 'zalo_oa', is_active: true }
    const personal = { id: 'personal-1', name: 'Bibiai', channel_type: 'personal_zalo_import', is_active: true }
    api.get.mockImplementation((url: string) => {
      if (url.endsWith('/crm/groups')) {
        return Promise.resolve({ data: [{ id: 'internal-personal', channel_id: personal.id, name: 'Hỗ trợ', zalo_group_id: '101', channel: personal }] })
      }
      if (url.endsWith('/zalo-whitelist')) {
        return Promise.resolve({ data: [
          { id: 'legacy', name: 'BB', status: 'active', zalo_user_id: '102' },
          { id: 'lan', name: 'Lan', status: 'active', zalo_user_id: '103', channel_id: personal.id, channel: personal },
        ] })
      }
      return Promise.resolve({ data: [oa, personal] })
    })

    let options!: ReturnType<typeof useZaloRecipientOptions>
    const wrapper = mount(defineComponent({
      setup() {
        options = useZaloRecipientOptions(ref('tenant-1'))
        return () => null
      },
    }))
    await flushPromises()

    expect(options.staffOptions.value.map(({ value }) => value)).toEqual(['legacy', 'lan'])
    expect(options.groupOptions.value).toEqual([{ title: 'Hỗ trợ · Bibiai', value: 'internal-personal' }])
    expect(options.defaultGroupOptions.value).toEqual(options.groupOptions.value)
    expect(options.staffRequestOptions.value).toMatchObject([
      { title: 'BB · 102', value: 'legacy' },
      { title: 'Lan · 103 · Bibiai', value: 'lan' },
    ])
    expect(options.staffRequestGroupOptions.value).toEqual([{ title: 'Hỗ trợ · Bibiai', value: 'internal-personal' }])
    wrapper.unmount()
  })

})
