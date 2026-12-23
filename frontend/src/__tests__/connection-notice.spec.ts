// @vitest-environment happy-dom
import { flushPromises, mount, shallowMount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { ref } from 'vue'
import { createI18n } from 'vue-i18n'
import { createVuetify } from 'vuetify'
import ConnectionNotice from '../components/ConnectionNotice.vue'
import ConnectionCard from '../components/dropship/ConnectionCard.vue'
import { useConnectionNotice } from '../composables/connectionNotice'
import en from '../i18n/en'
import vi_ from '../i18n/vi'
import AIEngines from '../views/AIEngines.vue'

const mocks = vi.hoisted(() => ({ get: vi.fn(), patch: vi.fn(), put: vi.fn(), post: vi.fn() }))
vi.mock('../api', () => ({ default: mocks }))
vi.mock('../stores/auth', () => ({ useAuthStore: () => ({ tenantPerms: { role: 'owner' }, canEdit: () => true, canView: () => true }) }))
vi.mock('vue-router', () => ({ useRouter: () => ({ replace: vi.fn() }), useRoute: () => ({ params: { tenantId: 't1' }, query: {} }) }))

const i18n = (locale = 'vi') => createI18n({ legacy: false, locale, messages: { vi: vi_, en }, missingWarn: false, fallbackWarn: false })

describe('useConnectionNotice', () => {
  it('says whether the tested details are the ones in use', () => {
    const key = ref('')
    const { notice, dirty, markSaved, start } = useConnectionNotice(() => [key.value])
    key.value = 'first'
    start().passed()
    expect(notice.value?.status).toBe('unsaved')
    markSaved(true)
    start().passed()
    expect(notice.value?.status).toBe('active')
    key.value = 'second'
    expect(notice.value).toBeNull()
    expect(dirty.value).toBe(true)
    start().passed()
    expect(notice.value?.status).toBe('replace')
  })

  it('drops a result that arrives after the details were edited', () => {
    const key = ref('first')
    const { notice, start } = useConnectionNotice(() => [key.value])
    const request = start()
    key.value = 'second'
    request.testFailed('late')
    expect(notice.value).toBeNull()
  })
})

it.each(['vi', 'en'])('names the service and the save button in %s', locale => {
  const text = (status: 'replace' | 'test_failed') => mount(ConnectionNotice, {
    props: { notice: { status, detail: 'why' }, name: 'Cloudify', saveLabel: 'SAVE' },
    global: { plugins: [i18n(locale), createVuetify()], stubs: { VAlert: { template: '<div><slot /></div>' } } },
  }).text()
  expect(text('replace')).toContain('Cloudify')
  expect(text('replace')).toContain('“SAVE”')
  expect(text('test_failed')).toContain('why')
})

describe('AI Engines connections', () => {
  beforeEach(() => {
    mocks.get.mockReset().mockResolvedValue({ data: { settings: {
      ai_engine_langflow_url: 'https://flow.test', ai_engine_langflow_flow_id: 'flow', ai_engine_langflow_token: '••••',
      erp_api_url: 'https://erp.test', erp_api_username: 'owner', erp_api_password: '••••',
    } } })
    mocks.patch.mockReset().mockResolvedValue({ data: {} })
    mocks.put.mockReset().mockResolvedValue({ data: {} })
    mocks.post.mockReset().mockResolvedValue({ data: { status: 'ok' } })
  })

  it('tracks the Langflow and Cloudify forms separately', async () => {
    const wrapper = shallowMount(AIEngines, { global: { plugins: [i18n()] } })
    await flushPromises()
    const vm = wrapper.vm as any
    await vm.testConnection()
    await vm.testERPConnection()
    expect([vm.langflowNotice.status, vm.erpNotice.status]).toEqual(['active', 'active'])

    vm.langflow.token = 'new'
    expect(vm.langflowNotice).toBeNull()
    expect(vm.erpNotice.status).toBe('active')
    await vm.testConnection()
    expect(vm.langflowNotice.status).toBe('replace')
    await vm.save('langflow')
    expect(vm.langflowNotice.status).toBe('saved')
    await vm.testConnection()
    expect(vm.langflowNotice.status).toBe('active')

    vm.erp.username = ''
    await vm.testERPConnection()
    expect(vm.erpNotice.status).toBe('test_failed')
    expect(mocks.post.mock.calls.filter(([url]) => url.endsWith('/erp/test'))).toHaveLength(1)
    wrapper.unmount()
  })
})

it('holds shipping actions back while a typed token is unsaved', async () => {
  const wrapper = shallowMount(ConnectionCard, {
    props: {
      profile: { key: 'ghn', name: 'GHN', kind: 'direct', can_create: true, actions: ['test'], statuses: [], fields: [{ key: 'token', label: 'Token', secret: true }] } as any,
      connection: { provider: 'ghn', available: true, configured: true, enabled: true, sandbox: false } as any,
      result: { ok: true, message: 'works', registered: false },
    },
    global: { plugins: [i18n()], renderStubDefaultSlot: true },
  })
  const vm = wrapper.vm as any
  expect(vm.unsaved).toBe(false)
  expect(wrapper.text()).toContain('works')
  vm.values.token = 'new-token'
  await flushPromises()
  expect(vm.unsaved).toBe(true)
  expect(wrapper.text()).not.toContain('works')
  wrapper.unmount()
})
