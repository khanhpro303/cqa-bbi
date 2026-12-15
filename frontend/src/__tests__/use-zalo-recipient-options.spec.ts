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
    expect(options.defaultGroupOptions.value).toEqual([{ title: 'Điều phối', value: 'group-1' }, { title: 'Khách hàng', value: 'group-customer' }])
    expect(options.staffOptions.value).toEqual([])
    wrapper.unmount()
  })
})
