// @vitest-environment happy-dom
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { shallowMount, flushPromises } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { reactive } from 'vue'
import Dashboard from '../views/Dashboard.vue'
import AgentSwitchDialog from '../components/ai-agents/AgentSwitchDialog.vue'
import { useAuthStore } from '../stores/auth'
import { useChatbotStore } from '../stores/chatbot'

const mocks = vi.hoisted(() => ({ get: vi.fn(), put: vi.fn() }))
const route = reactive({ params: { tenantId: 'tenant-1' } })
vi.mock('../api', () => ({ default: mocks }))
vi.mock('vue-router', () => ({ useRoute: () => route, useRouter: () => ({ push: vi.fn() }) }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))
vi.mock('vue-chartjs', () => ({ Line: { template: '<div />' } }))
vi.mock('../components/dashboard/BannerCarousel.vue', () => ({ default: { template: '<div />' } }))
vi.mock('../components/dashboard/AiCostCarousel.vue', () => ({ default: { template: '<div />' } }))

function mountDashboard(role = '') {
  const pinia = createPinia()
  const auth = useAuthStore(pinia)
  auth.tenantPerms = { role, permissions: {} }
  const wrapper = shallowMount(Dashboard, {
    global: { plugins: [pinia], mocks: { $t: (key: string) => key } },
  })
  return { wrapper, auth, chatbot: useChatbotStore(pinia) }
}

const settingsCalls = () => mocks.get.mock.calls.filter(([url]) => url.endsWith('/chatbot/status'))

describe('Dashboard chatbot status lifecycle', () => {
  beforeEach(() => {
    vi.stubGlobal('localStorage', { getItem: () => null })
    route.params.tenantId = 'tenant-1'
    mocks.get.mockReset().mockImplementation(async (url: string) => ({
      data: url.endsWith('/chatbot/status') ? { active: false } : {},
    }))
  })

  it('loads when the AI Engines grant arrives after mounting without remounting', async () => {
    const { wrapper, auth, chatbot } = mountDashboard()
    await flushPromises()
    expect(settingsCalls()).toHaveLength(0)
    auth.tenantPerms = { role: 'admin', permissions: {} }
    await flushPromises()
    expect(settingsCalls()).toHaveLength(0)
    auth.tenantPerms = { role: 'admin', permissions: { ai_engines: 'r' } }
    await flushPromises()
    expect(settingsCalls()).toEqual([['/tenants/tenant-1/chatbot/status']])
    expect(chatbot.isLoaded('tenant-1')).toBe(true)
    expect(chatbot.isActive('tenant-1')).toBe(false)
    expect(chatbot.isLoading('tenant-1')).toBe(false)
    wrapper.unmount()
  })

  it('loads once for an owner and refreshes when the tenant changes', async () => {
    const { wrapper, chatbot } = mountDashboard('owner')
    await flushPromises()
    expect(settingsCalls()).toEqual([['/tenants/tenant-1/chatbot/status']])
    route.params.tenantId = 'tenant-2'
    await flushPromises()
    expect(settingsCalls()).toEqual([['/tenants/tenant-1/chatbot/status'], ['/tenants/tenant-2/chatbot/status']])
    expect(chatbot.isLoaded('tenant-2')).toBe(true)
    wrapper.unmount()
  })

  it('does not fetch settings for a non-admin', async () => {
    const { wrapper, auth } = mountDashboard()
    auth.tenantPerms = { role: 'member', permissions: {} }
    await flushPromises()
    expect(settingsCalls()).toHaveLength(0)
    wrapper.unmount()
  })

  it('asks before stopping every bot, then flips the shared switch', async () => {
    mocks.get.mockImplementation(async (url: string) => ({
      data: url.endsWith('/chatbot/status') ? { active: true, channels: [] } : {},
    }))
    mocks.put.mockReset().mockResolvedValue({ data: {} })
    const { wrapper, chatbot } = mountDashboard('owner')
    await flushPromises()
    ;(wrapper.vm as any).askToggleChatbot(false)
    await flushPromises()
    expect(mocks.put).not.toHaveBeenCalled()
    const dialog = wrapper.getComponent(AgentSwitchDialog)
    expect(dialog.props()).toMatchObject({ modelValue: true, turnOn: false, tenantId: 'tenant-1' })
    dialog.vm.$emit('confirm')
    await flushPromises()
    expect(mocks.put).toHaveBeenCalledWith('/tenants/tenant-1/settings', { key: 'chatbot_active', value: 'false' })
    expect(chatbot.isActive('tenant-1')).toBe(false)
    expect(dialog.props('modelValue')).toBe(false)
    wrapper.unmount()
  })

  it('lets an AI Engines editor stop the agents but not start them', async () => {
    let active = true
    mocks.get.mockImplementation(async (url: string) => ({
      data: url.endsWith('/chatbot/status') ? { active, channels: [] } : {},
    }))
    const opens = async (role: string, permissions: Record<string, string>) => {
      const { wrapper, auth } = mountDashboard()
      auth.tenantPerms = { role, permissions }
      await flushPromises()
      ;(wrapper.vm as any).askToggleChatbot(!active)
      await flushPromises()
      const open = wrapper.getComponent(AgentSwitchDialog).props('modelValue')
      wrapper.unmount()
      return open
    }
    expect(await opens('member', { ai_engines: 'rw' })).toBe(true)
    active = false
    expect(await opens('member', { ai_engines: 'rw', ai_agent_management: 'rw' })).toBe(false)
    expect(await opens('admin', { ai_engines: 'rw' })).toBe(false)
    expect(await opens('admin', { ai_engines: 'rw', ai_agent_management: 'rw' })).toBe(true)
  })
})
