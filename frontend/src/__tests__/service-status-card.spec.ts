// @vitest-environment happy-dom
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { defineComponent, h } from 'vue'
import ServiceStatusCard from '../components/dashboard/ServiceStatusCard.vue'

const mocks = vi.hoisted(() => ({ get: vi.fn() }))
vi.mock('../api', () => ({ default: { get: mocks.get } }))

const Slot = defineComponent({ setup: (_, { slots }) => () => h('div', slots.default?.()) })
const global = {
  mocks: { $t: (key: string) => key },
  stubs: { VCard: Slot, VIcon: Slot, VBtn: { template: '<button />' }, RouterLink: { props: ['to'], template: '<a :href="to"><slot /></a>' } },
}
const answer = (services: object[]) => ({ data: { services, checked: '2026-12-29T03:00:00Z' } })

async function open(props = {}) {
  const wrapper = mount(ServiceStatusCard, { props: { tenantId: 'a', canViewAiEngines: true, canViewChannels: true, ...props }, global })
  await flushPromises()
  return wrapper
}

beforeEach(() => { mocks.get.mockReset() })

describe('service status card', () => {
  it('shows the state the server checked, with a way to the page that explains it', async () => {
    mocks.get.mockResolvedValue(answer([{ key: 'worker', status: 'error' }, { key: 'channels', status: 'warn', failed: 1, total: 3 }]))
    const wrapper = await open()
    expect(mocks.get).toHaveBeenCalledWith('/tenants/a/dashboard/services', { timeout: 10_000 })
    expect(wrapper.findAll('li .cqa-pill').map(p => p.classes()[1])).toEqual(['is-error', 'is-warning'])
    expect(wrapper.text()).toContain('service_channels_failed')
    expect(wrapper.findAll('a').map(a => a.attributes('href'))).toEqual(['/a/ai-engines', '/a/channels'])
    wrapper.unmount()
  })

  it('offers no link to a page the member may not open', async () => {
    mocks.get.mockResolvedValue(answer([{ key: 'queue', status: 'error' }, { key: 'channels', status: 'error' }]))
    const wrapper = await open({ canViewAiEngines: false, canViewChannels: false })
    expect(wrapper.findAll('a')).toHaveLength(0)
    wrapper.unmount()
  })

  it('never keeps a green answer once the server stops answering', async () => {
    mocks.get.mockResolvedValueOnce(answer([{ key: 'api', status: 'ok' }])).mockRejectedValue(new Error('down'))
    const wrapper = await open()
    expect(wrapper.find('.is-success').exists()).toBe(true)
    await wrapper.get('button').trigger('click')
    await flushPromises()
    expect(wrapper.find('.is-success').exists()).toBe(false)
    expect(wrapper.text()).toContain('service_check_failed')
    wrapper.unmount()
  })
})
