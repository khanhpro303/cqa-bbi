// @vitest-environment happy-dom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { defineComponent, h, nextTick } from 'vue'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import Tenants from '../views/Tenants.vue'
import TenantCard from '../components/tenants/TenantCard.vue'
import BannerPlaceholder from '../components/dashboard/BannerPlaceholder.vue'
import { useAuthStore } from '../stores/auth'

const mocks = vi.hoisted(() => ({ get: vi.fn(), post: vi.fn(), delete: vi.fn() }))
vi.mock('../api', () => ({ default: mocks }))
vi.mock('../components/dashboard/bannerPhotos', () => ({ loadBannerPhoto: (path: string) => Promise.resolve(`blob:${path}`) }))
vi.mock('vue-router', () => ({
  RouterLink: { props: ['to'], template: '<a :href="to"><slot /></a>' },
}))

const Box = defineComponent({ setup: (_, { slots }) => () => h('div', slots.default?.()) })
const Button = defineComponent({ setup: (_, { slots }) => () => h('button', slots.default?.()) })
const stubs = {
  VAlert: defineComponent({ setup: (_, { slots }) => () => h('div', { role: 'alert' }, [slots.default?.(), slots.append?.()]) }),
  VBtn: Button,
  VIcon: true,
  VMenu: defineComponent({ setup: (_, { slots }) => () => h('div', [slots.activator?.({ props: {} }), slots.default?.()]) }),
  VList: Box,
  VListItem: defineComponent({ props: ['title'], setup: props => () => h('button', props.title) }),
  VTextField: defineComponent({
    props: ['modelValue', 'label'],
    emits: ['update:modelValue'],
    setup: (props, { emit }) => () => h('input', {
      'aria-label': props.label,
      value: props.modelValue,
      onInput: (e: Event) => emit('update:modelValue', (e.target as HTMLInputElement).value),
    }),
  }),
  VDialog: defineComponent({ props: ['modelValue'], setup: (props, { slots }) => () => (props.modelValue ? h('div', { role: 'dialog' }, slots.default?.()) : null) }),
  VCard: Box, VCardTitle: Box, VCardText: Box, VCardActions: Box, VForm: Box, VSpacer: true, VSnackbar: true,
}
const t = (key: string, params?: Record<string, unknown>) => (params ? `${key}:${Object.values(params).join()}` : key)
const tenant = (id: string, extra = {}) => ({ id, name: `Name ${id}`, slug: id, channels_count: 2, jobs_count: 1, ...extra })

let wrapper: VueWrapper | undefined
async function mountPage(admin = true) {
  const pinia = createPinia()
  setActivePinia(pinia)
  useAuthStore().user = { id: 'u', email: 'u@example.test', name: 'U', is_admin: admin } as never
  wrapper = mount(Tenants, { global: { plugins: [pinia], stubs, mocks: { $t: t } } })
  await flushPromises()
  return wrapper
}

beforeEach(() => vi.clearAllMocks())
afterEach(() => {
  wrapper?.unmount()
  wrapper = undefined
  vi.useRealTimers()
})

describe('company list', () => {
  it('links each card to its company and sizes the cards by how many there are', async () => {
    mocks.get.mockResolvedValue({ data: [tenant('a')] })
    let page = await mountPage()
    expect(page.find('.tenant-card--hero').exists()).toBe(true)
    expect(page.find('.tenant-card__link').attributes('href')).toBe('/a')
    expect(page.text()).toContain('channels_count:2')
    page.unmount()

    mocks.get.mockResolvedValue({ data: ['a', 'b', 'c'].map(id => tenant(id)) })
    page = await mountPage()
    expect(page.findAll('.tenant-card--regular')).toHaveLength(3)
  })

  it('searches without diacritics', async () => {
    mocks.get.mockResolvedValue({ data: [...'abcdef'].map(id => tenant(id)).concat(tenant('g', { name: 'Đồ bảo hộ' })) })
    const page = await mountPage()
    await page.find('input[aria-label="tenant_search"]').setValue('do bao')
    expect(page.findAllComponents(TenantCard)).toHaveLength(1)
    expect(page.findComponent(TenantCard).text()).toContain('Đồ bảo hộ')
    await page.find('input[aria-label="tenant_search"]').setValue('zzz')
    expect(page.text()).toContain('tenant_search_empty:zzz')
  })

  it('shows a retry instead of an empty list when loading fails', async () => {
    mocks.get.mockRejectedValueOnce(new Error('down'))
    const page = await mountPage()
    expect(page.find('[role="alert"]').text()).toContain('tenants_load_failed')
    expect(page.text()).not.toContain('tenants_empty_title')

    mocks.get.mockResolvedValue({ data: [tenant('a')] })
    await page.find('[role="alert"] button').trigger('click')
    await flushPromises()
    expect(page.find('[role="alert"]').exists()).toBe(false)
    expect(page.findAllComponents(TenantCard)).toHaveLength(1)
  })

  it('offers create and delete to admins only', async () => {
    mocks.get.mockResolvedValue({ data: [] })
    let page = await mountPage(false)
    expect(page.text()).toContain('tenants_empty_member')
    expect(page.text()).not.toContain('create_tenant')
    page.unmount()

    mocks.get.mockResolvedValue({ data: [tenant('a')] })
    page = await mountPage(false)
    expect(page.text()).not.toContain('tenant_delete')
    page.unmount()

    page = await mountPage()
    await page.findAll('button').find(b => b.text() === 'tenant_delete')!.trigger('click')
    expect(page.find('[role="dialog"]').text()).toContain('Name a')
    expect(mocks.delete).not.toHaveBeenCalled()
  })
})

describe('company card photos', () => {
  const banners = ['x', 'y', 'z'].map((id, i) => ({ id, offset: (i + 1) * 5, tiny: `data:${id}` }))
  const mountCard = (props = {}) => (wrapper = mount(TenantCard, {
    props: { tenant: tenant('a', { banners }), ...props },
    global: { stubs, mocks: { $t: t } },
  }))

  it('opens on the first photo, and offers editing to whoever may change it', async () => {
    const card = mountCard({ order: 2, tenant: tenant('a', { banners, can_edit_banners: true }) })
    await flushPromises()
    expect(card.findAll('img')).toHaveLength(1)
    expect(card.find('img').attributes('src')).toBe('blob:/tenants/a/banners/x/card')
    expect(card.find('img').attributes('style')).toContain('50% 5%')
    expect(card.findComponent(BannerPlaceholder).exists()).toBe(false)
    expect(card.text()).toContain('banner_manage')
    expect(card.text()).not.toContain('tenant_delete')
    card.unmount()
    expect(mountCard().text()).not.toContain('banner_manage')
  })

  it('shows a placeholder for a company without photos, also on hover', async () => {
    vi.useFakeTimers()
    const card = mountCard({ tenant: tenant('a') })
    await card.trigger('pointerenter', { pointerType: 'mouse' })
    vi.advanceTimersByTime(20000)
    await nextTick()
    expect(card.findAll('img')).toHaveLength(0)
    expect(card.findComponent(BannerPlaceholder).exists()).toBe(true)
  })

  it('plays the photos on hover, skips ones still loading, and returns to the cover', async () => {
    vi.useFakeTimers()
    const card = mountCard()
    const shown = () => card.findAll('img').findIndex(img => img.classes('is-shown'))
    expect(card.findAll('img')).toHaveLength(1)

    await card.trigger('pointerenter', { pointerType: 'mouse' })
    expect(card.findAll('img')).toHaveLength(banners.length)
    vi.advanceTimersByTime(1200)
    await nextTick()
    expect(shown()).toBe(0)

    await card.findAll('img')[1]!.trigger('load')
    vi.advanceTimersByTime(3000)
    await nextTick()
    expect(shown()).toBe(1)

    await card.trigger('pointerleave')
    expect(shown()).toBe(0)
    vi.advanceTimersByTime(20000)
    await nextTick()
    expect(shown()).toBe(0)
  })

  it('stays still for a tap', async () => {
    const card = mountCard()
    await card.trigger('pointerenter', { pointerType: 'touch' })
    expect(card.classes('is-active')).toBe(false)
  })
})
