// @vitest-environment happy-dom
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import ApprovalBell from '../components/ApprovalBell.vue'
import i18n from '../i18n'

const api = vi.hoisted(() => ({ get: vi.fn() }))
vi.mock('../api', () => ({ default: api }))
enableAutoUnmount(afterEach)

const slot = { template: '<div><slot /></div>' }
function show(props: { oaCount: number; personal: boolean }) {
  return mount(ApprovalBell, {
    props: { tenantId: 't1', ...props },
    global: { plugins: [i18n], stubs: {
      VMenu: { template: '<div><slot name="activator" :props="{}" /><slot /></div>' },
      VBtn: { template: '<button><slot /></button>' },
      VBadge: { props: ['content'], template: '<span><b data-testid="total">{{ content }}</b><slot /></span>' },
      VList: slot, VListSubheader: slot, VListItemTitle: slot, VListItemSubtitle: slot, VChip: slot, VIcon: true,
      VListItem: { template: '<div><slot /><slot name="append" /></div>' },
      ChannelLabel: { props: ['name'], template: '<span>{{ name }}</span>' },
    } },
  })
}

beforeEach(() => {
  api.get.mockReset().mockResolvedValue({ data: { channels: [{ channel_id: 'sales', name: 'Sales', count: 2 }] } })
  vi.stubGlobal('fetch', vi.fn(() => new Promise(() => {})))
})
afterEach(() => { vi.unstubAllGlobals() })

it('counts both kinds of approval in one icon', async () => {
  const wrapper = show({ oaCount: 3, personal: true })
  await flushPromises()
  expect(wrapper.get('[data-testid=total]').text()).toBe('5')
  await wrapper.get('[data-testid=approval-bell-oa]').trigger('click')
  expect(wrapper.emitted('reviewOa')).toHaveLength(1)
  expect(wrapper.get('[data-testid=approval-bell-personal]').text()).toContain('Sales')
})

it('asks nothing about personal Zalo of someone who may not review it, and hides with nothing waiting', async () => {
  const wrapper = show({ oaCount: 0, personal: false })
  await flushPromises()
  expect(api.get).not.toHaveBeenCalled()
  expect(wrapper.find('[data-testid=approval-bell]').exists()).toBe(false)
})
