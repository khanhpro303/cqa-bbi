// @vitest-environment happy-dom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { defineComponent, h, ref } from 'vue'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import BannerManager from '../components/dashboard/BannerManager.vue'
import BannerCarousel from '../components/dashboard/BannerCarousel.vue'
import { bannerSlides, type TenantBanner } from '../components/dashboard/banners'

const mocks = vi.hoisted(() => ({ get: vi.fn(), post: vi.fn(), put: vi.fn(), delete: vi.fn(), prepare: vi.fn() }))
vi.mock('../api', () => ({ default: mocks }))
vi.mock('vuetify', () => ({ useDisplay: () => ({ smAndDown: ref(false) }) }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string, p?: any) => (p?.name ? `${key}:${p.name}` : key), te: (key: string) => key !== 'banner_err_undefined' }) }))
vi.mock('../components/dashboard/bannerPhotos', () => ({
  loadBannerPhoto: (path: string) => Promise.resolve(`blob:${path}`),
  prepareBannerUpload: mocks.prepare,
}))

const Box = defineComponent({ setup: (_, { slots }) => () => h('div', slots.default?.()) })
const stubs = {
  VDialog: Box, VCard: Box, VCardTitle: Box, VCardText: Box, VCardActions: Box, VSpacer: true, VIcon: true, VProgressCircular: true,
  VCarousel: Box, VCarouselItem: Box,
  VAlert: defineComponent({ setup: (_, { slots }) => () => h('div', { role: 'alert' }, slots.default?.()) }),
  VBtn: defineComponent({ props: ['disabled'], setup: (props, { slots }) => () => h('button', { disabled: props.disabled }, slots.default?.()) }),
  VSlider: defineComponent({
    props: ['modelValue'],
    emits: ['update:modelValue'],
    setup: (props, { emit }) => () => h('input', { class: 'slider', value: props.modelValue, onInput: (e: Event) => emit('update:modelValue', Number((e.target as HTMLInputElement).value)) }),
  }),
}
const photo = (id: string, offset = 50): TenantBanner => ({ id, offset, tiny: `data:${id}` })
const global = { stubs, mocks: { $t: (key: string, p?: any) => (p?.n ? `${key}:${p.n}` : key) } }

let wrapper: VueWrapper<any> | undefined
function open(images: TenantBanner[]) {
  wrapper = mount(BannerManager, {
    props: { modelValue: true, tenantId: 'co', images, 'onUpdate:images': (next: TenantBanner[]) => wrapper!.setProps({ images: next }) },
    global,
  })
  return wrapper
}
const button = (label: string) => wrapper!.findAll('button').find(b => b.attributes('aria-label') === label || b.text() === label)!
async function pick(...names: string[]) {
  const input = wrapper!.get('input[type="file"]')
  Object.defineProperty(input.element, 'files', { configurable: true, value: names.map(name => new File(['x'], name, { type: 'image/jpeg' })) })
  await input.trigger('change')
  await flushPromises()
}

beforeEach(() => {
  vi.clearAllMocks()
  mocks.prepare.mockResolvedValue(new Blob(['jpeg']))
})
afterEach(() => {
  wrapper?.unmount()
  wrapper = undefined
  vi.useRealTimers()
})

describe('banner slides', () => {
  it('shows only the photos of the company', () => {
    expect(bannerSlides('co', undefined)).toEqual([])
    expect(bannerSlides('co', [photo('a', 140)])).toEqual([
      { id: 'a', offset: 100, tiny: 'data:a', full: '/tenants/co/banners/a/full', card: '/tenants/co/banners/a/card' },
    ])
  })
})

describe('banner manager', () => {
  it('uploads several photos one by one and skips one it cannot read', async () => {
    open([])
    expect(wrapper!.text()).toContain('banner_empty')
    mocks.prepare.mockRejectedValueOnce(new Error('bad'))
    mocks.post.mockResolvedValueOnce({ data: { banners: [photo('a')] } }).mockResolvedValueOnce({ data: { banners: [photo('a'), photo('b')] } })
    await pick('broken.heic', 'one.jpg', 'two.jpg')
    expect(mocks.post).toHaveBeenCalledTimes(2)
    expect(mocks.post.mock.calls[0]![0]).toBe('/tenants/co/banners')
    expect((mocks.post.mock.calls[0]![1] as FormData).get('image')).toBeInstanceOf(Blob)
    expect(wrapper!.findAll('.banner-row')).toHaveLength(2)
    expect(wrapper!.get('[role="alert"]').text()).toBe('banner_err_invalid_image:broken.heic')
  })

  it('stops at the first refused upload and shows why', async () => {
    open([photo('a')])
    mocks.post.mockRejectedValueOnce({ response: { data: { error: 'too_many_banners' } } })
    await pick('one.jpg', 'two.jpg')
    expect(mocks.post).toHaveBeenCalledTimes(1)
    expect(wrapper!.get('[role="alert"]').text()).toBe('banner_err_too_many_banners:one.jpg')
    expect(wrapper!.findAll('.banner-row')).toHaveLength(1)
  })

  it('saves the crop once after the slider settles, and before closing', async () => {
    vi.useFakeTimers()
    open([photo('a'), photo('b')])
    mocks.put.mockImplementation((_: string, body: any) => Promise.resolve({ data: { banners: body.banners.map((b: any) => photo(b.id, b.offset)) } }))
    const slider = wrapper!.findAll('.slider')[1]!
    await slider.setValue('10')
    await slider.setValue('20')
    expect(mocks.put).not.toHaveBeenCalled()
    vi.advanceTimersByTime(600)
    await flushPromises()
    expect(mocks.put.mock.calls).toEqual([['/tenants/co/banners', { banners: [{ id: 'a', offset: 50 }, { id: 'b', offset: 20 }] }]])

    await wrapper!.findAll('.slider')[0]!.setValue('70')
    await wrapper!.findAll('button').at(-1)!.trigger('click')
    await flushPromises()
    expect(mocks.put).toHaveBeenCalledTimes(2)
    expect(wrapper!.emitted('update:modelValue')).toEqual([[false]])
    expect(wrapper!.props('images')[0].offset).toBe(70)
  })

  it('reorders, and catches up when someone else changed the list', async () => {
    open([photo('a'), photo('b')])
    mocks.put.mockRejectedValueOnce({ response: { data: { error: 'banners_changed', banners: [photo('a'), photo('b'), photo('c')] } } })
    await button('banner_move_down:1').trigger('click')
    await flushPromises()
    expect(mocks.put.mock.calls[0]![1].banners.map((b: any) => b.id)).toEqual(['b', 'a'])
    expect(wrapper!.findAll('.banner-row')).toHaveLength(3)
    expect(wrapper!.get('[role="alert"]').text()).toBe('banner_err_banners_changed')
  })

  it('asks before deleting, the last photo included', async () => {
    open([photo('a')])
    mocks.delete.mockResolvedValue({ data: { banners: [] } })
    await button('banner_delete:1').trigger('click')
    expect(mocks.delete).not.toHaveBeenCalled()
    await button('delete').trigger('click')
    await flushPromises()
    expect(mocks.delete).toHaveBeenCalledWith('/tenants/co/banners/a')
    expect(wrapper!.text()).toContain('banner_empty')
  })
})

describe('dashboard carousel', () => {
  it('shows the company photos and saves a dragged crop', async () => {
    mocks.put.mockResolvedValue({ data: { banners: [photo('a', 30)] } })
    wrapper = mount(BannerCarousel, { props: { tenantId: 'co', images: [photo('a', 30)], canEdit: true }, global })
    await flushPromises()
    expect(wrapper.findAll('.banner-img').map(img => img.attributes('src'))).toEqual(['blob:/tenants/co/banners/a/full'])
    await wrapper.get('.banner-frame').trigger('dblclick')
    await wrapper.get('.banner-frame').trigger('dblclick')
    await flushPromises()
    expect(mocks.put).toHaveBeenCalledWith('/tenants/co/banners', { banners: [{ id: 'a', offset: 30 }] })
    expect(wrapper.emitted('update:images')).toEqual([[[photo('a', 30)]]])
  })

  it('shows a placeholder without photos, with the upload only for editors', async () => {
    const show = (props = {}) => (wrapper = mount(BannerCarousel, { props: { tenantId: 'co', images: [], ...props }, global }))
    expect(show({ loading: true, canEdit: true }).text()).toBe('')
    wrapper!.unmount()
    expect(show().text()).toBe('banner_none')
    wrapper!.unmount()
    show({ canEdit: true })
    expect(wrapper!.findAll('button')).toHaveLength(1)
    await button('banner_upload').trigger('click')
    await vi.waitFor(() => expect(wrapper!.findComponent(BannerManager).exists()).toBe(true))
  })
})
