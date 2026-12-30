// @vitest-environment happy-dom
import { describe, expect, it, vi } from 'vitest'
import { defineComponent, h } from 'vue'
import { mount } from '@vue/test-utils'
import SourceBar, { type Source } from '../components/messages/SourceBar.vue'

vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string, named?: { name?: string }) => (named?.name ? `${key}:${named.name}` : key) }) }))

/** The bubble as it is while open. */
const VMenu = defineComponent({
  props: ['modelValue'],
  setup: (props, { slots }) => () => [slots.activator?.({ props: { 'aria-expanded': String(!!props.modelValue) } }), h('div', { class: 'bubble' }, slots.default?.())],
})
const ChannelAvatar = defineComponent({ props: ['channelType', 'avatarUrl'], setup: props => () => h('i', { 'data-type': props.channelType, 'data-photo': props.avatarUrl }) })

const page = (value: string) => ({ value, title: `Trang ${value}`, avatar_url: `https://cdn.test/${value}.jpg` })
const sources: Source[] = [
  { title: 'Messenger', value: 'facebook', state: 'on', pages: [page('spid'), page('gara')] },
  { title: 'Zalo OA', value: 'zalo_oa', state: 'on', pages: [page('oa')] },
  { title: 'Shopee', value: 'shopee', state: 'off', pages: [] },
  { title: 'TikTok', value: 'tiktok', state: 'soon', pages: [] },
]
const bar = (props: Partial<{ kind: string; channel: string; own: boolean }> = {}) => mount(SourceBar, {
  props: { sources, kind: '', channel: '', own: false, showOwn: false, ...props },
  global: { stubs: { VMenu, ChannelAvatar, VIcon: true } },
})

describe('SourceBar', () => {
  it('lets the page scroll at the end of the source strip', () => {
    const track = bar().get('.side-track').element as HTMLElement
    Object.defineProperties(track, {
      scrollWidth: { value: 400 },
      clientWidth: { value: 200 },
    })
    track.scrollLeft = 200

    const outward = new WheelEvent('wheel', { deltaY: 30, cancelable: true })
    track.dispatchEvent(outward)
    expect(outward.defaultPrevented).toBe(false)
    expect(track.scrollLeft).toBe(200)

    const inward = new WheelEvent('wheel', { deltaY: -30, cancelable: true })
    track.dispatchEvent(inward)
    expect(inward.defaultPrevented).toBe(true)
    expect(track.scrollLeft).toBe(170)
  })

  it('opens the pages of an app that has several, each with its photo', () => {
    const wrapper = bar()
    expect(wrapper.findAll('.bubble')).toHaveLength(1)
    const pages = wrapper.findAll('[data-testid="source-page"]')
    expect(pages.map(item => item.text())).toEqual(['Trang spid', 'Trang gara'])
    expect(pages.map(item => item.get('i').attributes('data-photo'))).toEqual(['https://cdn.test/spid.jpg', 'https://cdn.test/gara.jpg'])
  })

  it('filters by one page, and shows that page on the pill', async () => {
    const wrapper = bar()
    await wrapper.findAll('[data-testid="source-page"]')[1]!.trigger('click')
    expect(wrapper.emitted('choose')).toEqual([[{ kind: 'facebook', channel: 'gara', own: false }]])

    await wrapper.setProps({ kind: 'facebook', channel: 'gara' })
    const pill = wrapper.get('[data-testid="source-facebook"]')
    expect(pill.text()).toBe('Trang gara')
    expect(pill.get('i').attributes('data-photo')).toBe('https://cdn.test/gara.jpg')
    expect(pill.attributes('aria-pressed')).toBe('true')
    await wrapper.get('.source-page.is-all').trigger('click')
    expect(wrapper.emitted('choose')!.at(-1)).toEqual([{ kind: 'facebook', channel: '', own: false }])
  })

  it('opens with a press where there is no pointer to rest, and lets go with the next', async () => {
    const wrapper = bar()
    const pill = wrapper.get('[data-testid="source-facebook"]')
    await pill.trigger('click')
    expect(wrapper.emitted('choose')).toEqual([[{ kind: 'facebook', channel: '', own: false }]])
    expect(pill.attributes('aria-expanded')).toBe('true')
    await wrapper.setProps({ kind: 'facebook' })
    await pill.trigger('click')
    expect(wrapper.emitted('choose')!.at(-1)).toEqual([{ kind: '', channel: '', own: false }])
    expect(pill.attributes('aria-expanded')).toBe('false')
  })

  it('shows the pages of a chosen app again before it lets go of it', async () => {
    const wrapper = bar({ kind: 'facebook', channel: 'gara' })
    const pill = wrapper.get('[data-testid="source-facebook"]')
    await pill.trigger('click')
    expect(pill.attributes('aria-expanded')).toBe('true')
    expect(wrapper.emitted('choose')).toBeUndefined()
    expect(wrapper.emitted('bubble')).toEqual([[true]])
    await pill.trigger('click')
    expect(wrapper.emitted('choose')).toEqual([[{ kind: '', channel: '', own: false }]])
    expect(wrapper.emitted('bubble')).toEqual([[true], [false]])
  })

  it('marks the app of a page that a link chose', () => {
    expect(bar({ channel: 'oa' }).get('[data-testid="source-zalo_oa"]').attributes('aria-pressed')).toBe('true')
  })

  it('leads to the channels for an app that is not connected, and does nothing for one to come', async () => {
    const wrapper = bar()
    await wrapper.get('[data-testid="source-shopee"]').trigger('click')
    expect(wrapper.emitted('connect')).toHaveLength(1)
    const soon = wrapper.get('[data-testid="source-tiktok"]')
    expect(soon.attributes('aria-disabled')).toBe('true')
    expect(soon.text()).toContain('msg_source_soon_tag')
    await soon.trigger('click')
    expect(wrapper.emitted('connect')).toHaveLength(1)
    expect(wrapper.emitted('choose')).toBeUndefined()
  })
})
