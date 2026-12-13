// @vitest-environment happy-dom
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { defineComponent, h } from 'vue'
import { createI18n } from 'vue-i18n'
import SePayConnectionCard from '../components/ai-agents/SePayConnectionCard.vue'

const { get, post, remove } = vi.hoisted(() => ({ get: vi.fn(), post: vi.fn(), remove: vi.fn() }))
vi.mock('../api', () => ({ default: { get, post, delete: remove } }))

const Button = defineComponent({
  setup: (_, { slots }) => () => h('button', slots.default?.()),
})
const endpoint = '/tenants/tenant-a/ai-agents/sepay'
const issuer = 'https://my.sepay.vn/oauth'
let wrapper: VueWrapper | undefined

beforeEach(() => {
  vi.resetAllMocks()
  get.mockResolvedValue({ data: { connected: false } })
  window.history.replaceState({}, '', '/tenant-a/ai-agents')
})

afterEach(() => {
  wrapper?.unmount()
  vi.unstubAllGlobals()
})

async function render() {
  wrapper = mount(SePayConnectionCard, {
    props: { tenantId: 'tenant-a' },
    global: {
      plugins: [createI18n({ legacy: false, locale: 'en', messages: { en: { loading: 'Loading', retry: 'Retry' } } })],
      stubs: { VCard: true, VChip: true, VBtn: Button, VAlert: true, VProgressLinear: true, VTextField: true },
      renderStubDefaultSlot: true,
    },
  })
  await flushPromises()
  return wrapper
}

it('removes OAuth fields before posting the callback and displays the company', async () => {
  window.history.replaceState({ position: 1 }, '', `/tenant-a/ai-agents?code=code-a&state=state-a&iss=${encodeURIComponent(issuer)}&keep=yes#tools`)
  post.mockImplementation(async () => {
    expect(window.location.search).toBe('?keep=yes')
    expect(window.location.hash).toBe('#tools')
    expect(window.history.state).toEqual({ position: 1 })
    return { data: { connected: true, company: 'BBI' } }
  })

  const view = await render()
  expect(view.emitted('callback')).toHaveLength(1)
  expect(post).toHaveBeenCalledExactlyOnceWith(`${endpoint}/callback`, { code: 'code-a', state: 'state-a', iss: issuer })
  expect(get).not.toHaveBeenCalled()
  expect(view.text()).toContain('SePay company BBI')
})

it('clears a cancelled callback and notifies the Agents page without exchanging a code', async () => {
  window.history.replaceState({}, '', '/tenant-a/ai-agents?error=access_denied&state=state-a&error_description=private-detail')

  const view = await render()
  expect(view.emitted('callback')).toHaveLength(1)
  expect(window.location.search).toBe('')
  expect(post).not.toHaveBeenCalled()
  expect(get).toHaveBeenCalledExactlyOnceWith(endpoint)
  expect(view.text()).toContain('SePay authorization was cancelled.')
  expect(view.text()).not.toContain('private-detail')
})

it('rejects duplicate callback fields and reloads connection status', async () => {
  window.history.replaceState({}, '', `/tenant-a/ai-agents?code=code-a&state=state-a&state=state-b&iss=${encodeURIComponent(issuer)}`)

  const view = await render()
  expect(window.location.search).toBe('')
  expect(post).not.toHaveBeenCalled()
  expect(get).toHaveBeenCalledExactlyOnceWith(endpoint)
  expect(view.text()).toContain('Could not complete the connection.')
})

it('can clear a connection that requires reconnection', async () => {
  get.mockResolvedValue({ data: { connected: false, reconnect_required: true } })
  remove.mockResolvedValue({ status: 204 })
  vi.stubGlobal('confirm', vi.fn(() => true))
  const view = await render()

  expect(view.text()).toContain('Reconnection required')
  const disconnect = view.findAll('button').find(button => button.text() === 'Disconnect')
  expect(disconnect).toBeDefined()
  await disconnect!.trigger('click')
  await flushPromises()

  expect(remove).toHaveBeenCalledExactlyOnceWith(endpoint)
  expect(view.text()).toContain('Disconnected')
})
