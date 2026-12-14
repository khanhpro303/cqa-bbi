// @vitest-environment happy-dom
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { defineComponent, h } from 'vue'
import { createI18n } from 'vue-i18n'
import { createPinia, setActivePinia } from 'pinia'
import router, { clearTenantCache } from '../router'
import SePayConnectionCard from '../components/settings/SePayConnectionCard.vue'

const { get, post, remove } = vi.hoisted(() => ({ get: vi.fn(), post: vi.fn(), remove: vi.fn() }))
vi.mock('../api', () => ({ default: { get, post, delete: remove } }))

const Button = defineComponent({
  setup: (_, { slots }) => () => h('button', slots.default?.()),
})
const TextField = defineComponent({
  props: { modelValue: String },
  setup: () => () => h('input'),
})
const endpoint = '/tenants/tenant-a/ai-agents/sepay'
const issuer = 'https://my.sepay.vn/oauth'
let wrapper: VueWrapper | undefined
const endpointCalls = () => get.mock.calls.filter(([path]) => path === endpoint)

beforeEach(async () => {
  vi.resetAllMocks()
  vi.stubGlobal('localStorage', {
    getItem: (key: string) => key === 'cqa_access_token' ? 'local-test-token' : null,
  })
  setActivePinia(createPinia())
  clearTenantCache()
  get.mockImplementation(async (path: string) => {
    if (path === '/setup/status') return { data: { needs_setup: false } }
    if (path === '/tenants/tenant-a/me') return { data: { role: 'owner', permissions: '{}' } }
    if (path === endpoint) return { data: { connected: false } }
    return { data: {} }
  })
  await router.replace('/tenant-a')
})

afterEach(() => {
  wrapper?.unmount()
  vi.unstubAllGlobals()
  clearTenantCache()
})

async function render() {
  wrapper = mount(SePayConnectionCard, {
    props: { tenantId: 'tenant-a' },
    global: {
      plugins: [router, createI18n({ legacy: false, locale: 'en', messages: { en: { loading: 'Loading', retry: 'Retry' } } })],
      stubs: { VCard: true, VChip: true, VBtn: Button, VAlert: true, VProgressLinear: true, VTextField: TextField },
      renderStubDefaultSlot: true,
    },
  })
  await flushPromises()
  return wrapper
}

it('removes OAuth fields before posting the callback and displays the company', async () => {
  await router.push(`/tenant-a/ai-agents?code=code-a&state=state-a&iss=${encodeURIComponent(issuer)}&keep=yes#tools`)
  expect(router.currentRoute.value.name).toBe('ai-engines')
  expect(router.currentRoute.value.query).toEqual({ code: 'code-a', state: 'state-a', iss: issuer, keep: 'yes' })
  post.mockImplementation(async () => {
    expect(router.currentRoute.value.fullPath).toBe('/tenant-a/ai-engines?keep=yes#tools')
    expect(window.location.search).toBe('?keep=yes')
    expect(window.location.hash).toBe('#tools')
    return { data: { connected: true, company: 'BBI' } }
  })

  const view = await render()
  expect(post).toHaveBeenCalledExactlyOnceWith(`${endpoint}/callback`, { code: 'code-a', state: 'state-a', iss: issuer })
  expect(endpointCalls()).toHaveLength(0)
  expect(view.text()).toContain('SePay company BBI')
})

it('routes a cancelled legacy callback to AI Engines and clears its private details', async () => {
  await router.push('/tenant-a/ai-agents?error=access_denied&state=state-a&error_description=private-detail')
  expect(router.currentRoute.value.name).toBe('ai-engines')

  const view = await render()
  expect(router.currentRoute.value.fullPath).toBe('/tenant-a/ai-engines')
  expect(window.location.search).toBe('')
  expect(post).not.toHaveBeenCalled()
  expect(endpointCalls()).toHaveLength(1)
  expect(view.text()).toContain('SePay authorization was cancelled.')
  expect(view.text()).not.toContain('private-detail')
})

it('rejects duplicate callback fields and reloads connection status', async () => {
  await router.push(`/tenant-a/ai-agents?code=code-a&state=state-a&state=state-b&iss=${encodeURIComponent(issuer)}`)
  expect(router.currentRoute.value.name).toBe('ai-engines')

  const view = await render()
  expect(router.currentRoute.value.fullPath).toBe('/tenant-a/ai-engines')
  expect(window.location.search).toBe('')
  expect(post).not.toHaveBeenCalled()
  expect(endpointCalls()).toHaveLength(1)
  expect(view.text()).toContain('Could not complete the connection.')
})

it('does not exchange the code when clearing OAuth fields is interrupted', async () => {
  await router.push(`/tenant-a/ai-agents?code=code-a&state=state-a&iss=${encodeURIComponent(issuer)}`)
  const removeGuard = router.beforeEach((to, from) => {
    if (from.name === 'ai-engines' && 'code' in from.query &&
        to.name === 'ai-engines' && !('code' in to.query)) return false
  })

  try {
    const view = await render()
    expect(post).not.toHaveBeenCalled()
    expect(endpointCalls()).toHaveLength(1)
    expect(router.currentRoute.value.query.code).toBe('code-a')
    expect(view.text()).toContain('Could not complete the connection.')
  } finally {
    removeGuard()
  }
})

it('leaves an ordinary Agents AI URL on the Agents AI page', async () => {
  await router.push('/tenant-a/ai-agents?tab=agents#tools')

  expect(router.currentRoute.value.name).toBe('ai-agents')
  expect(router.currentRoute.value.fullPath).toBe('/tenant-a/ai-agents?tab=agents#tools')
})

it('keeps the callback registration URL on the legacy Agents AI path', async () => {
  await router.push('/tenant-a/ai-engines')
  const view = await render()

  expect(view.getComponent(TextField).props('modelValue'))
    .toBe(`${window.location.origin}/tenant-a/ai-agents`)
})

it('can clear a connection that requires reconnection', async () => {
  await router.push('/tenant-a/ai-engines')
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
