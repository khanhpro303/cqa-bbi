// @vitest-environment happy-dom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { defineComponent, h, nextTick } from 'vue'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import Tenants from '../views/Tenants.vue'
import TenantCard from '../components/tenants/TenantCard.vue'
import { banners, parseBannerOffsets } from '../components/dashboard/banners'
import { useAuthStore } from '../stores/auth'

const mocks = vi.hoisted(() => ({ get: vi.fn(), post: vi.fn(), delete: vi.fn() }))
vi.mock('../api', () => ({ default: mocks }))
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
    // Neighbours open on different photos.
    const covers = page.findAll('.tenant-card__img').map(img => img.attributes('src'))
    expect(new Set(covers).size).toBe(3)
  })

  it('searches without diacritics and keeps each card on its own photo', async () => {
    mocks.get.mockResolvedValue({ data: [...'abcdef'].map(id => tenant(id)).concat(tenant('g', { name: 'Đồ bảo hộ' })) })
    const page = await mountPage()
    const before = page.findAll('.tenant-card__img').at(-1)!.attributes('src')
    await page.find('input[aria-label="tenant_search"]').setValue('do bao')
    expect(page.findAllComponents(TenantCard)).toHaveLength(1)
    expect(page.find('.tenant-card__img').attributes('src')).toBe(before)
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
  const mountCard = (props = {}) => (wrapper = mount(TenantCard, {
    props: { tenant: tenant('a', { banner_offsets: '[10,20,30]' }), ...props },
    global: { stubs, mocks: { $t: t } },
  }))

  it('crops each photo with the offset saved for that photo', async () => {
    const card = mountCard({ order: 1 })
    expect(card.find('img').attributes('src')).toBe(banners[1]!.card)
    expect(card.find('img').attributes('style')).toContain('50% 20%')
    expect(parseBannerOffsets('[0,"x",140]')).toEqual([0, 50, 100])
    expect(parseBannerOffsets('not json')).toEqual([50, 50, 50])
  })

  it('opens on the company photo, and offers editing to whoever may change it', () => {
    const own = { banners: [{ id: 'x', offset: 5, tiny: 'data:x' }], can_edit_banners: true }
    const card = mountCard({ order: 2, tenant: tenant('a', own) })
    expect(card.findAll('img')).toHaveLength(1)
    expect(card.find('img').attributes('style')).toContain('50% 5%')
    expect(card.text()).toContain('banner_manage')
    expect(card.text()).not.toContain('tenant_delete')
    card.unmount()
    expect(mountCard().text()).not.toContain('banner_manage')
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
