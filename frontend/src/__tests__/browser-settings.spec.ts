// @vitest-environment happy-dom
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, shallowMount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import BrowserSettingsCard from '../components/ai-agents/BrowserSettingsCard.vue'
import BrowserAgentSettings from '../components/ai-agents/BrowserAgentSettings.vue'
import { useAuthStore } from '../stores/auth'

const api = vi.hoisted(() => ({ get: vi.fn(), put: vi.fn(), post: vi.fn() }))
vi.mock('../api', () => ({ default: api }))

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
      sites: tenantSettings.sites,
    })
    expect(vm.settings.health).toEqual(putHealth)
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
})
