// @vitest-environment happy-dom
import { flushPromises, shallowMount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { reactive } from 'vue'
import NoteDraftDialog from '../components/app-chat/NoteDraftDialog.vue'
import ConfirmZaloDialog from '../components/my-assistants/ConfirmZaloDialog.vue'
import DefaultLayout from '../layouts/DefaultLayout.vue'
import { useAuthStore } from '../stores/auth'
import { useGuideStore } from '../stores/guide'

const api = vi.hoisted(() => ({ get: vi.fn(), put: vi.fn(), post: vi.fn(), defaults: { headers: { common: {} } } }))
const replace = vi.hoisted(() => vi.fn())
const route = reactive({ name: 'dashboard', path: '/c1', params: { tenantId: 'c1' } as Record<string, string>, query: {} as Record<string, string | undefined> })
vi.mock('../api', () => ({ default: api }))
vi.mock('../router', () => ({ clearTenantCache: vi.fn(), clearPermissionDeniedMsg: vi.fn(), permissionDeniedMsg: '' }))
vi.mock('vue-router', () => ({ useRoute: () => route, useRouter: () => ({ push: vi.fn(), replace }) }))
vi.mock('../components/guide/GuideHost.vue', () => ({ __esModule: true, default: { name: 'GuideHost', template: '<div />' } }))
vi.mock('../components/test-chat/TestChat.vue', () => ({ __esModule: true, default: { name: 'TestChat', template: '<div />' } }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))
const display = vi.hoisted(() => ({ mdAndUp: { value: true } }))
vi.mock('vuetify', () => ({
  useDisplay: () => display,
  useTheme: () => ({ global: { name: { value: 'light' }, current: { value: { dark: false } } } }),
}))

function open(query: Record<string, string>, guideSeen = true) {
  route.query = query
  const auth = useAuthStore()
  auth.user = { id: 'u1', email: 'a@b.c', name: 'A', guide_seen: guideSeen } as never
  // Trains the second brain and has no assistants: the page of those is shut to them.
  auth.tenantPerms = { role: 'member', permissions: { second_brain: 'rw' } } as never
  return shallowMount(DefaultLayout, { global: { mocks: { $t: (key: string) => key }, stubs: { RouterView: true } } })
}

beforeEach(() => {
  setActivePinia(createPinia())
  replace.mockReset()
  api.get.mockReset().mockResolvedValue({ data: [] })
  route.params = { tenantId: 'c1' }
})

describe('the link that asks whose a Zalo account is', () => {
  it.each([['a computer', true], ['a phone', false]])('opens the question over the home page on %s, and leaves the address on close', async (_name, wide) => {
    display.mdAndUp.value = wide
    const wrapper = open({ confirm_zalo: 'chat-1', tab: 'x' })
    await flushPromises()
    const dialog = wrapper.findComponent(ConfirmZaloDialog)
    expect(dialog.props()).toMatchObject({ tenantId: 'c1', chatId: 'chat-1' })
    dialog.vm.$emit('close')
    expect(replace).toHaveBeenCalledWith({ query: { tab: 'x', confirm_zalo: undefined } })
    route.query = { tab: 'x' }
    await flushPromises()
    expect(wrapper.findComponent(ConfirmZaloDialog).props('chatId')).toBe('')
    wrapper.unmount()
    display.mdAndUp.value = true
  })

  it('comes before the guide of a new user', async () => {
    const wrapper = open({ confirm_zalo: 'chat-1' }, false)
    await flushPromises()
    expect(useGuideStore().view).toBe('closed')
    route.query = {}
    await flushPromises()
    expect(useGuideStore().view).toBe('home')
    wrapper.unmount()
  })

  it('asks nothing outside a company', async () => {
    route.params = {}
    const wrapper = open({ confirm_zalo: 'chat-1' })
    await flushPromises()
    expect(wrapper.findComponent(ConfirmZaloDialog).exists()).toBe(false)
    wrapper.unmount()
  })
})

describe('the link to a note that was drafted on Zalo', () => {
  it('opens over the home page, before the guide of a new user, and leaves the address on close', async () => {
    const wrapper = open({ note_draft: 'note-1', tab: 'x' }, false)
    await flushPromises()
    expect(useGuideStore().view).toBe('closed')
    const dialog = wrapper.findComponent(NoteDraftDialog)
    expect(dialog.props()).toMatchObject({ tenantId: 'c1', draftId: 'note-1' })
    dialog.vm.$emit('close')
    expect(replace).toHaveBeenCalledWith({ query: { tab: 'x', note_draft: undefined } })
    route.query = { tab: 'x' }
    await flushPromises()
    expect(wrapper.findComponent(NoteDraftDialog).exists()).toBe(false)
    wrapper.unmount()
  })
})
