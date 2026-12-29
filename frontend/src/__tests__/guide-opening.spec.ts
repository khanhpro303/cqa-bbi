// @vitest-environment happy-dom
import { flushPromises, shallowMount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { reactive } from 'vue'
import DefaultLayout from '../layouts/DefaultLayout.vue'
import { useAuthStore } from '../stores/auth'
import { useGuideStore } from '../stores/guide'

const api = vi.hoisted(() => ({ get: vi.fn(), put: vi.fn(), post: vi.fn(), defaults: { headers: { common: {} } } }))
const route = reactive({ name: 'dashboard', path: '/c1', params: { tenantId: 'c1' }, query: {} as Record<string, string> })
vi.mock('../api', () => ({ default: api }))
vi.mock('../router', () => ({ clearTenantCache: vi.fn(), clearPermissionDeniedMsg: vi.fn(), permissionDeniedMsg: { value: '' } }))
vi.mock('vue-router', () => ({ useRoute: () => route, useRouter: () => ({ push: vi.fn(), replace: vi.fn() }) }))
// The layout loads these two on demand. Nothing here waits for them, so a slow
// machine could still be importing them after the last test and fail the run.
vi.mock('../components/guide/GuideHost.vue', () => ({ __esModule: true, default: { name: 'GuideHost', template: '<div />' } }))
vi.mock('../components/test-chat/TestChat.vue', () => ({ __esModule: true, default: { name: 'TestChat', template: '<div />' } }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))
vi.mock('vuetify', () => ({
  useDisplay: () => ({ mdAndUp: { value: true } }),
  useTheme: () => ({ global: { name: { value: 'light' }, current: { value: { dark: false } } } }),
}))

async function signIn(user: { guide_seen?: boolean }, name = 'dashboard') {
  Object.assign(route, { name })
  const auth = useAuthStore()
  auth.user = { id: 'u1', email: 'a@b.c', name: 'A', ...user } as never
  auth.tenantPerms = { role: 'member', permissions: {} } as never
  const wrapper = shallowMount(DefaultLayout, { global: { mocks: { $t: (key: string) => key }, stubs: { RouterView: true } } })
  await flushPromises()
  return wrapper
}

beforeEach(() => {
  setActivePinia(createPinia())
  api.get.mockReset().mockResolvedValue({ data: [] })
})
// The layout loads the guide on demand: a load still running when the file
// ends fails the whole run.
afterEach(() => vi.dynamicImportSettled())

describe('guide for new users opens by itself', () => {
  it('on the home page for a person who has not seen it', async () => {
    const wrapper = await signIn({ guide_seen: false })
    expect(useGuideStore().view).toBe('home')
    wrapper.unmount()
    expect(useGuideStore().view).toBe('closed')
  })

  it.each([
    ['who has seen it', { guide_seen: true }, 'dashboard'],
    ['while the server does not say', {}, 'dashboard'],
    ['who came through a link to another page', { guide_seen: false }, 'messages'],
  ])('but not for a person %s', async (_name, user, page) => {
    const wrapper = await signIn(user, page)
    expect(useGuideStore().view).toBe('closed')
    wrapper.unmount()
  })
})
