// @vitest-environment happy-dom
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { config, flushPromises, shallowMount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import BrowserSettingsCard from '../components/ai-agents/BrowserSettingsCard.vue'
import BrowserAgentSettings from '../components/ai-agents/BrowserAgentSettings.vue'
import BrowserSteelCard from '../components/ai-agents/BrowserSteelCard.vue'
import i18n from '../i18n'
import { useAuthStore } from '../stores/auth'

const api = vi.hoisted(() => ({ get: vi.fn(), put: vi.fn(), post: vi.fn(), delete: vi.fn() }))
vi.mock('../api', () => ({ default: api }))

config.global.plugins = [i18n]

const tenantSettings = {
  version: 'v1',
  enabled: true,
  max_tokens: 30000,
  max_seconds: 300,
  sites: [{
    entry_url: 'https://portal.example.com/reports?tab=all#today',
    actions: {
      'https://sso.example.com/login?return=reports#form': ['browser_type', 'browser_click'],
    },
  }],
  health: { active: 1, parked: 2, capacity: 3, parked_capacity: 4 },
}

beforeEach(() => {
  vi.stubGlobal('localStorage', { getItem: () => null, setItem: vi.fn(), removeItem: vi.fn() })
  vi.stubGlobal('sessionStorage', { getItem: () => null, setItem: vi.fn(), removeItem: vi.fn() })
  setActivePinia(createPinia())
  useAuthStore().tenantPerms = { role: 'owner', permissions: {} }
  api.get.mockReset()
  api.put.mockReset()
  api.post.mockReset()
  api.delete.mockReset()
})

describe('Browser tenant settings', () => {
  it('keeps exact HTTPS action URLs, query, hash and the optimistic version', async () => {
    api.get.mockResolvedValue({ data: tenantSettings })
    const putHealth = { active: 2, parked: 0, capacity: 3, parked_capacity: 4 }
    api.put.mockImplementation(async (_url: string, body: any) => ({ data: { ...body, health: putHealth } }))
    const wrapper = shallowMount(BrowserSettingsCard, { props: { tenantId: 't1' } })
    await flushPromises()
    const vm = wrapper.vm as any

    expect(vm.settings.health).toEqual(tenantSettings.health)
    expect(vm.validate()).toBe(true)
    await vm.save()

    expect(api.put).toHaveBeenCalledWith('/tenants/t1/browser-tasks/settings', {
      version: 'v1',
      enabled: true,
      max_tokens: 30000,
      max_seconds: 300,
      open_sites: false,
      sites: tenantSettings.sites,
    })
    expect(vm.settings.health).toEqual(putHealth)
    expect(wrapper.emitted('saved')).toHaveLength(1)
  })

  it('turns on open websites without a saved start page', async () => {
    api.get.mockResolvedValue({ data: { ...tenantSettings, enabled: false, sites: [], health: { ...tenantSettings.health, task_origins: true } } })
    api.put.mockImplementation(async (_url: string, body: any) => ({ data: { ...body, version: 'v2' } }))
    const wrapper = shallowMount(BrowserSettingsCard, { props: { tenantId: 't1' } })
    await flushPromises()
    const vm = wrapper.vm as any
    vm.settings.enabled = true
    expect(vm.validate()).toBe(false)
    vm.settings.open_sites = true
    expect(vm.dirty).toBe(true)
    expect(vm.validate()).toBe(true)
    await vm.save()
    expect(api.put.mock.calls[0][1]).toMatchObject({ enabled: true, open_sites: true, sites: [] })
    expect(wrapper.find('[data-testid="browser-open-sites-runner"]').exists()).toBe(false)
  })

  it('rejects non-HTTPS URLs, duplicate pages and invalid limits before saving', async () => {
    api.get.mockResolvedValue({ data: tenantSettings })
    const wrapper = shallowMount(BrowserSettingsCard, { props: { tenantId: 't1' } })
    await flushPromises()
    const vm = wrapper.vm as any
    vm.settings.max_tokens = 999
    vm.settings.sites[0].entry_url = 'http://portal.example.com'
    vm.settings.sites[0].pages.push({ key: 99, url: vm.settings.sites[0].pages[0].url, tools: [] })

    expect(vm.validate()).toBe(false)
    expect(vm.fieldErrors.max_tokens).toContain('1.000')
    expect(vm.fieldErrors.site_0).toContain('HTTPS')
    expect(vm.fieldErrors.page_0_1).toContain('trùng')
    expect(vm.fieldErrors.tools_0_1).toContain('thao tác')
    await vm.save()
    expect(api.put).not.toHaveBeenCalled()
  })

  it('accepts valid numeric field values even when the UI component supplies strings', async () => {
    api.get.mockResolvedValue({ data: tenantSettings })
    const wrapper = shallowMount(BrowserSettingsCard, { props: { tenantId: 't1' } })
    await flushPromises()
    const vm = wrapper.vm as any
    vm.settings.max_tokens = '12000'
    vm.settings.max_seconds = '90'

    expect(vm.validate()).toBe(true)
  })

  it('shows a clear unavailable state when the runner feature is disabled', async () => {
    api.get.mockRejectedValue({ response: { status: 404, data: { error: 'not_found' } } })
    const wrapper = shallowMount(BrowserSettingsCard, { props: { tenantId: 't1' } })
    await flushPromises()
    expect((wrapper.vm as any).unavailable).toBe(true)
    expect(wrapper.text()).toContain('Browser MCP chưa được bật')
  })

  it('asks for a Steel key first when the server has no Chromium of its own', async () => {
    api.get.mockResolvedValue({ data: { ...tenantSettings, steel: { has_key: false, required: true } } })
    const wrapper = shallowMount(BrowserSettingsCard, { props: { tenantId: 't1' } })
    await flushPromises()
    const vm = wrapper.vm as any
    expect(vm.validate()).toBe(false)
    expect(vm.error).toContain('Steel')
    wrapper.getComponent(BrowserSteelCard).vm.$emit('key-changed', true)
    expect(vm.validate()).toBe(true)
    // The key is saved by its own form, so this form has nothing to save.
    expect(vm.dirty).toBe(false)
  })

  it('keeps the editor disabled after a non-404 load failure', async () => {
    api.get.mockRejectedValue({ response: { status: 503, data: { message: 'Tạm thời không tải được' } } })
    const wrapper = shallowMount(BrowserSettingsCard, { props: { tenantId: 't1' } })
    await flushPromises()
    expect((wrapper.vm as any).loadFailed).toBe(true)
    expect(wrapper.text()).toContain('Tạm thời không tải được')
  })
})

describe('Browser agent settings', () => {
  const grant = {
    version: 'g1',
    enabled: true,
    runtime: 'langflow',
    entries: [tenantSettings.sites[0].entry_url],
    tools: ['browser_click'],
    flow_id: 'browser-decision-flow',
    sites: tenantSettings.sites,
    tenant_enabled: true,
  }

  it('saves only the agent grant contract and tests the saved entry', async () => {
    api.get.mockResolvedValue({ data: grant })
    api.put.mockResolvedValue({ data: { version: 'g2' } })
    api.post.mockResolvedValue({ data: { ok: true, page: grant.entries[0], interaction_allowed: true } })
    const wrapper = shallowMount(BrowserAgentSettings, {
      props: { tenantId: 't1', agentId: 'a1', runtime: 'langflow' },
    })
    await flushPromises()
    const vm = wrapper.vm as any

    await vm.save()
    expect(api.put).toHaveBeenCalledWith('/tenants/t1/browser-tasks/agents/a1', {
      version: 'g1',
      enabled: true,
      runtime: 'langflow',
      entries: grant.entries,
      tools: ['browser_click'],
      flow_id: 'browser-decision-flow',
      logins: [],
    })
    expect(wrapper.emitted('grant-saved')).toHaveLength(1)
    await vm.testConnection()
    expect(api.post).toHaveBeenCalledWith('/tenants/t1/browser-tasks/agents/a1/test', { entry_url: grant.entries[0] })
    expect(wrapper.text()).toContain('Agent có thể xin duyệt')
  })

  it('blocks grant updates until a changed runtime is saved on the agent', async () => {
    api.get.mockResolvedValue({ data: grant })
    const wrapper = shallowMount(BrowserAgentSettings, {
      props: { tenantId: 't1', agentId: 'a1', runtime: 'native' },
    })
    await flushPromises()
    const vm = wrapper.vm as any
    expect(vm.runtimeChanged).toBe(true)
    await vm.save()
    expect(api.put).not.toHaveBeenCalled()
    expect(wrapper.text()).toContain('Runtime đang sửa khác runtime đã lưu')
  })

  it('keeps members read-only even if a parent accidentally enables editing', async () => {
    useAuthStore().tenantPerms = { role: 'member', permissions: { ai_agent_management: 'rw' } }
    api.get.mockResolvedValue({ data: grant })
    const wrapper = shallowMount(BrowserAgentSettings, {
      props: { tenantId: 't1', agentId: 'a1', runtime: 'langflow', readonly: false },
    })
    await flushPromises()
    await (wrapper.vm as any).save()
    expect(api.put).not.toHaveBeenCalled()
  })

  it('allows revoking a saved grant while the tenant feature is disabled', async () => {
    api.get.mockResolvedValue({ data: { ...grant, tenant_enabled: false } })
    api.put.mockResolvedValue({ data: { version: 'g2' } })
    const wrapper = shallowMount(BrowserAgentSettings, {
      props: { tenantId: 't1', agentId: 'a1', runtime: 'langflow' },
    })
    await flushPromises()
    const vm = wrapper.vm as any
    vm.grant.enabled = false

    await vm.save()

    expect(api.put).toHaveBeenCalledWith('/tenants/t1/browser-tasks/agents/a1', expect.objectContaining({
      version: 'g1',
      enabled: false,
    }))
  })

  it('requires saving changes before testing and keeps the selected test entry valid', async () => {
    const secondEntry = 'https://portal.example.com/other'
    api.get.mockResolvedValue({ data: {
      ...grant,
      entries: [...grant.entries, secondEntry],
      sites: [...grant.sites, { entry_url: secondEntry, actions: {} }],
    } })
    api.put.mockResolvedValue({ data: { version: 'g2' } })
    const wrapper = shallowMount(BrowserAgentSettings, {
      props: { tenantId: 't1', agentId: 'a1', runtime: 'langflow' },
    })
    await flushPromises()
    const vm = wrapper.vm as any
    vm.testEntry = secondEntry
    vm.grant.entries = [grant.entries[0]]
    await flushPromises()

    expect(vm.testEntry).toBe(grant.entries[0])
    expect(vm.grantDirty).toBe(true)
    await vm.testConnection()
    expect(api.post).not.toHaveBeenCalled()
  })

  it('shows shared tenant setup only to managers who can view AI Engines', async () => {
    useAuthStore().tenantPerms = {
      role: 'admin',
      permissions: { ai_agent_management: 'rw', ai_engines: '' },
    }
    api.get.mockResolvedValue({ data: grant })
    const wrapper = shallowMount(BrowserAgentSettings, {
      props: { tenantId: 't1', agentId: 'a1', runtime: 'langflow' },
    })
    await flushPromises()
    expect(wrapper.findComponent(BrowserSettingsCard).exists()).toBe(false)

    useAuthStore().tenantPerms = {
      role: 'admin',
      permissions: { ai_agent_management: 'rw', ai_engines: 'r' },
    }
    await flushPromises()
    expect(wrapper.findComponent(BrowserSettingsCard).exists()).toBe(true)
    expect(wrapper.findComponent(BrowserSettingsCard).props('readonly')).toBe(true)
  })

  it('refreshes tenant choices after shared setup is saved without losing unsaved grant edits', async () => {
    const refreshedSite = 'https://portal.example.com/new'
    api.get.mockResolvedValueOnce({ data: grant })
    const wrapper = shallowMount(BrowserAgentSettings, {
      props: { tenantId: 't1', agentId: 'a1', runtime: 'langflow' },
    })
    await flushPromises()
    const vm = wrapper.vm as any
    vm.grant.tools = ['browser_click', 'browser_type']
    vm.grant.flow_id = 'unsaved-flow'

    wrapper.findComponent(BrowserSettingsCard).vm.$emit('saved', 'g1', {
      ...tenantSettings, version: 'g2', enabled: true,
      sites: [...grant.sites, { entry_url: refreshedSite, actions: {} }],
    })
    await flushPromises()

    expect(vm.sites.map((site: any) => site.entry_url)).toContain(refreshedSite)
    expect(vm.tenantEnabled).toBe(true)
    expect(vm.grant.tools).toEqual(['browser_click', 'browser_type'])
    expect(vm.grant.flow_id).toBe('unsaved-flow')
    expect(vm.grantDirty).toBe(true)
    api.put.mockResolvedValueOnce({ data: { version: 'g3' } })
    await vm.save()
    expect(api.put).toHaveBeenCalledWith('/tenants/t1/browser-tasks/agents/a1', expect.objectContaining({
      version: 'g2', flow_id: 'unsaved-flow',
    }))
  })

  it('keeps an unsaved enable choice while a manager adds the first entry for this agent', async () => {
    api.get.mockResolvedValueOnce({ data: { ...grant, entries: [], enabled: false } })
    const view = shallowMount(BrowserAgentSettings, {
      props: { tenantId: 't1', agentId: 'a1', runtime: 'langflow' },
    })
    await flushPromises()
    const vm = view.vm as any
    vm.grant.enabled = true
    view.getComponent(BrowserSettingsCard).vm.$emit('saved', 'g1', { ...tenantSettings, version: 'g2' })
    expect(vm.grant.enabled).toBe(true)
    expect(vm.grantDirty).toBe(true)
    view.unmount()
  })

  it('serializes grant and shared writes, including a delayed initial shared settings response', async () => {
    let finishLoad!: (value: unknown) => void
    let finishSave!: (value: unknown) => void
    api.get.mockImplementation(async (url: string) => url.endsWith('/settings')
      ? new Promise(resolve => { finishLoad = resolve })
      : { data: grant })
    api.put.mockImplementationOnce(() => new Promise(resolve => { finishSave = resolve }))
    const view = shallowMount(BrowserAgentSettings, {
      props: { tenantId: 't1', agentId: 'a1', runtime: 'langflow' },
      global: { stubs: { BrowserSettingsCard: false }, renderStubDefaultSlot: true },
    })
    await flushPromises()
    const vm = view.vm as any
    const shared = view.getComponent(BrowserSettingsCard).vm
    void vm.save()
    expect(api.put).not.toHaveBeenCalled()
    finishLoad({ data: { ...tenantSettings, version: 'g1' } })
    await flushPromises()
    shared.settings.max_seconds = 180
    const saving = vm.save()
    await flushPromises()
    await shared.save()
    expect(api.put).toHaveBeenCalledTimes(1)
    finishSave({ data: { version: 'g2' } })
    await saving
    expect(shared.settings.version).toBe('g2')
    expect(shared.settings.max_seconds).toBe(180)
    expect(shared.dirty).toBe(true)
    api.put.mockResolvedValueOnce({ data: { ...tenantSettings, version: 'g3', max_seconds: 180 } })
    await shared.save()
    expect(shared.dirty).toBe(false)
    expect(vm.grant.version).toBe('g3')
    view.unmount()
  })

  it('lets an agent work without saved start pages when open websites are on', async () => {
    api.get.mockResolvedValueOnce({ data: { ...grant, enabled: true, entries: [], open_sites: true } })
    const wrapper = shallowMount(BrowserAgentSettings, {
      props: { tenantId: 't1', agentId: 'a1', runtime: 'langflow' },
    })
    await flushPromises()
    const vm = wrapper.vm as any
    expect(vm.validate()).toBe(true)
    wrapper.findComponent(BrowserSettingsCard).vm.$emit('saved', vm.grant.version, {
      ...tenantSettings, version: 'g2', open_sites: false, sites: [],
    })
    await flushPromises()
    expect(vm.grant.enabled).toBe(false)
    expect(vm.grantDirty).toBe(false)
  })

  it('reflects site revocation when the shared policy removes a granted entry', async () => {
    api.get.mockResolvedValueOnce({ data: grant })
    const wrapper = shallowMount(BrowserAgentSettings, {
      props: { tenantId: 't1', agentId: 'a1', runtime: 'langflow' },
    })
    await flushPromises()
    const vm = wrapper.vm as any
    wrapper.findComponent(BrowserSettingsCard).vm.$emit('saved', 'g1', {
      ...tenantSettings, version: 'g2', enabled: false, sites: [],
    })
    await flushPromises()
    expect(vm.grant.entries).toEqual([])
    expect(vm.grant.enabled).toBe(false)
    expect(vm.grantDirty).toBe(false)
    await vm.testConnection()
    expect(api.post).not.toHaveBeenCalled()
  })
})

describe('Agent website sign-ins', () => {
  const erp = { id: 'l1', name: 'ERP', site: 'https://erp.example.com', state: 'ready' }
  const erpBackup = { ...erp, id: 'l2', name: 'ERP phụ', state: 'needed' }
  const grant = { version: 'g1', enabled: true, runtime: 'native', entries: [], tools: [], flow_id: '', sites: [], tenant_enabled: true, open_sites: true }

  it('saves one sign-in per website and drops a deleted one without losing edits', async () => {
    api.get.mockResolvedValue({ data: { ...grant, logins: ['l1'], login_options: [erp, erpBackup] } })
    api.put.mockResolvedValue({ data: { version: 'g2' } })
    const wrapper = shallowMount(BrowserAgentSettings, { props: { tenantId: 't1', agentId: 'a1', runtime: 'native' } })
    await flushPromises()
    const vm = wrapper.vm as any
    vm.grant.logins = ['l1', 'l2']
    await vm.save()
    expect(api.put).not.toHaveBeenCalled()
    expect(vm.errors.logins).toContain('Mỗi website')

    vm.grant.logins = ['l1']
    vm.grant.tools = ['browser_click']
    api.get.mockResolvedValue({ data: { ...grant, logins: [], login_options: [erpBackup] } })
    wrapper.getComponent(BrowserSettingsCard).vm.$emit('logins-changed')
    await flushPromises()
    expect(vm.grant.logins).toEqual([])
    expect(vm.grant.tools).toEqual(['browser_click'])
    await vm.save()
    expect(api.put).toHaveBeenCalledWith('/tenants/t1/browser-tasks/agents/a1', expect.objectContaining({ logins: [], tools: ['browser_click'] }))
  })
})

describe('Steel browsers', () => {
  const base = '/tenants/t1/browser-tasks/settings'
  const login = { id: 'l1', name: 'ERP', site: 'https://erp.example.com', state: 'needed' }
  const mountCard = async (props = {}) => {
    const wrapper = shallowMount(BrowserSteelCard, { props: { tenantId: 't1', hasKey: true, ...props }, global: { renderStubDefaultSlot: true } })
    await flushPromises()
    return wrapper
  }

  it('saves the key without keeping it in the form', async () => {
    api.get.mockResolvedValue({ data: { logins: [] } })
    api.put.mockResolvedValue({ data: { has_key: true } })
    const wrapper = await mountCard({ hasKey: false })
    const vm = wrapper.vm as any
    expect(wrapper.find('img').exists()).toBe(true)
    vm.apiKey = ' ste-key '
    await vm.saveKey(false)
    expect(api.put).toHaveBeenCalledWith(`${base}/steel`, { api_key: 'ste-key' })
    expect(vm.apiKey).toBe('')
    expect(wrapper.emitted('key-changed')).toEqual([[true]])
  })

  it('signs in through a window opened by the click and waits for Steel to save it', async () => {
    vi.useFakeTimers()
    try {
      const view = { opener: {}, location: { replace: vi.fn() }, close: vi.fn() }
      const open = vi.fn(() => view)
      vi.stubGlobal('open', open)
      window.open = open as any
      api.get.mockResolvedValue({ data: { logins: [login] } })
      const wrapper = await mountCard()
      const vm = wrapper.vm as any

      let answer!: (value: unknown) => void
      api.post.mockImplementationOnce(() => new Promise(resolve => { answer = resolve }))
      api.get.mockResolvedValue({ data: { logins: [{ ...login, state: 'signing_in', mine: true }] } })
      const opening = vm.signIn(login)
      expect(open).toHaveBeenCalledTimes(1)
      answer({ data: { view_url: 'https://view.steel.example/1' } })
      await opening
      expect(api.post).toHaveBeenCalledWith(`${base}/logins/l1/session`)
      expect(view.location.replace).toHaveBeenCalledWith('https://view.steel.example/1')
      expect(view.opener).toBeNull()
      expect(wrapper.get('[data-testid="login-view"]').attributes('href')).toBe('https://view.steel.example/1')

      api.post.mockResolvedValue({ data: {} })
      api.get.mockResolvedValue({ data: { logins: [{ ...login, state: 'saving' }] } })
      await vm.finish(vm.logins[0])
      expect(vm.viewURLs).toEqual({})
      api.get.mockResolvedValue({ data: { logins: [{ ...login, state: 'ready' }] } })
      await vi.advanceTimersByTimeAsync(3000)
      expect(vm.logins[0].state).toBe('ready')
      const calls = api.get.mock.calls.length
      await vi.advanceTimersByTimeAsync(10000)
      expect(api.get).toHaveBeenCalledTimes(calls)
      wrapper.unmount()
    } finally {
      vi.useRealTimers()
    }
  })

  it('closes the empty window and shows the reason when Steel refuses', async () => {
    const view = { close: vi.fn() }
    window.open = vi.fn(() => view) as any
    api.get.mockResolvedValue({ data: { logins: [login] } })
    api.post.mockRejectedValue({ response: { status: 400, data: { error: 'steel_no_credit', message: 'Tài khoản Steel đã hết tiền.' } } })
    const wrapper = await mountCard()
    await (wrapper.vm as any).signIn(login)
    expect(view.close).toHaveBeenCalled()
    expect((wrapper.vm as any).error).toBe('Tài khoản Steel đã hết tiền.')
  })

  it('leaves the key to the owner and an open window to the person who opened it', async () => {
    useAuthStore().tenantPerms = { role: 'admin', permissions: { ai_engines: 'rw' } }
    api.get.mockResolvedValue({ data: { logins: [{ ...login, state: 'signing_in', mine: false }] } })
    const wrapper = await mountCard()
    expect(wrapper.find('[data-testid="steel-key"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="login-finish"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="login-cancel"]').exists()).toBe(true)
    expect(wrapper.text()).toContain('Người khác đang đăng nhập')
    await wrapper.setProps({ hasKey: false })
    expect(wrapper.get('[data-testid="steel-owner-only"]').text()).toContain('Chỉ Owner')
  })

  it('offers no changes to a reader', async () => {
    api.get.mockResolvedValue({ data: { logins: [login] } })
    const wrapper = await mountCard({ readonly: true })
    expect(wrapper.text()).toContain('ERP')
    for (const id of ['steel-key', 'steel-save', 'login-add', 'login-open']) expect(wrapper.find(`[data-testid="${id}"]`).exists()).toBe(false)
  })
})
