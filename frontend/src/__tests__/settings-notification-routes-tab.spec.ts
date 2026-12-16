// @vitest-environment happy-dom
import { flushPromises, shallowMount } from '@vue/test-utils'
import { ref } from 'vue'
import { describe, expect, it, vi } from 'vitest'
import Settings from '../views/Settings.vue'

const api = vi.hoisted(() => ({ get: vi.fn(), put: vi.fn(), post: vi.fn() }))
vi.mock('../api', () => ({ default: api }))
vi.mock('../stores/auth', () => ({ useAuthStore: () => ({ canEdit: () => false, canView: (key: string) => key === 'settings', tenantPerms: { role: 'member' } }) }))
vi.mock('vue-router', () => ({
  useRoute: () => ({ params: { tenantId: 'tenant-1' }, query: { tab: 'notifications' } }),
  useRouter: () => ({ replace: vi.fn() }),
}))
vi.mock('vue-i18n', () => ({
  useI18n: () => ({ t: (key: string) => key, locale: ref('vi') }),
}))

describe('Settings notification route deep link', () => {
  it('opens the centralized notification route settings from ?tab=notifications', async () => {
    api.get.mockResolvedValue({ data: { settings: {} } })
    const wrapper = shallowMount(Settings, {
      global: {
        renderStubDefaultSlot: true,
        mocks: { $t: (key: string) => key },
        stubs: {
          NotificationRoutesSettings: {
            props: ['tenantId'],
            template: '<div data-testid="notification-routes-tab">{{ tenantId }}</div>',
          },
        },
      },
    })
    await flushPromises()

    expect(wrapper.get('[data-testid="notification-routes-tab"]').text()).toBe('tenant-1')
    wrapper.unmount()
  })
})
