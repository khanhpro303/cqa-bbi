// @vitest-environment happy-dom
import { flushPromises, shallowMount } from '@vue/test-utils'
import { ref } from 'vue'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import Settings from '../views/Settings.vue'

const api = vi.hoisted(() => ({ get: vi.fn(), put: vi.fn(), post: vi.fn() }))
const auth = vi.hoisted(() => ({
  canEdit: () => true,
  canView: () => true,
  tenantPerms: { role: 'admin', permissions: {}, dropshipEnabled: false } as Record<string, unknown>,
  fetchTenantPermissions: vi.fn(),
}))
vi.mock('../api', () => ({ default: api }))
vi.mock('../stores/auth', () => ({ useAuthStore: () => auth }))
vi.mock('vue-router', () => ({
  useRoute: () => ({ params: { tenantId: 'tenant-1' }, query: { tab: 'general' } }),
  useRouter: () => ({ replace: vi.fn() }),
}))
vi.mock('vue-i18n', () => ({
  useI18n: () => ({ t: (key: string) => key, locale: ref('vi') }),
}))

type SettingsPage = { generalSettings: { dropshipEnabled: boolean }, saveGeneral: () => Promise<void> }

function mountSettings() {
  return shallowMount(Settings, {
    global: { renderStubDefaultSlot: true, mocks: { $t: (key: string) => key } },
  })
}

describe('Settings Dropship module switch', () => {
  beforeEach(() => {
    api.get.mockReset()
    api.put.mockReset().mockResolvedValue({ data: { message: 'saved' } })
    auth.fetchTenantPermissions.mockReset().mockResolvedValue({ role: 'admin', permissions: {}, dropshipEnabled: true })
    auth.tenantPerms = { role: 'admin', permissions: {}, dropshipEnabled: false }
  })

  it('saves the switch with the general settings and refreshes the menu', async () => {
    api.get.mockResolvedValue({ data: { settings: { dropship_enabled: 'false', dropship_locked: 'false' } } })
    const wrapper = mountSettings()
    await flushPromises()

    const page = wrapper.vm as unknown as SettingsPage
    expect(wrapper.get('[data-test="dropship-module-switch"]').attributes('disabled')).toBe('false')
    expect(page.generalSettings.dropshipEnabled).toBe(false)
    page.generalSettings.dropshipEnabled = true
    await page.saveGeneral()
    await flushPromises()

    expect(api.put).toHaveBeenCalledWith('/tenants/tenant-1/settings/general', expect.objectContaining({ dropship_enabled: true }))
    expect(auth.fetchTenantPermissions).toHaveBeenCalledWith('tenant-1')
    expect(auth.tenantPerms).toMatchObject({ dropshipEnabled: true })
    wrapper.unmount()
  })

  it('leaves a server-kept module alone', async () => {
    api.get.mockResolvedValue({ data: { settings: { dropship_enabled: 'true', dropship_locked: 'true' } } })
    const wrapper = mountSettings()
    await flushPromises()

    const page = wrapper.vm as unknown as SettingsPage
    expect(wrapper.get('[data-test="dropship-module-switch"]').attributes('disabled')).toBe('true')
    expect(page.generalSettings.dropshipEnabled).toBe(true)
    await page.saveGeneral()
    await flushPromises()

    expect(api.put.mock.calls[0][1]).not.toHaveProperty('dropship_enabled')
    wrapper.unmount()
  })
})
