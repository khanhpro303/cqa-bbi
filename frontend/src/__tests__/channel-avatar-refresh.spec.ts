// @vitest-environment happy-dom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { computed, defineComponent, h } from 'vue'
import { channelAvatarRefreshIntervalMs, useChannelAvatarRefresh } from '../composables/useChannelAvatarRefresh'

const mocks = vi.hoisted(() => ({ get: vi.fn() }))
vi.mock('../api', () => ({ default: { get: mocks.get } }))

function harness(source: 'channels' | 'ai-teams' = 'channels', initiallyEnabled = true) {
  return defineComponent({
    props: {
      tenantId: { type: String, required: true },
      enabled: { type: Boolean, default: initiallyEnabled },
    },
    setup(props) {
      const channelAvatarUrl = useChannelAvatarRefresh(
        computed(() => props.tenantId),
        computed(() => props.enabled),
        source,
      )
      return () => h('img', { src: channelAvatarUrl('pz', 'old') })
    },
  })
}

describe('channel avatar refresh', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    mocks.get.mockReset().mockResolvedValue({ data: [] })
    Object.defineProperty(document, 'hidden', { configurable: true, value: false })
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  it('refreshes only while visible and refreshes immediately when returning to the tab', async () => {
    const wrapper = mount(harness(), { props: { tenantId: 'tenant-visible' } })
    await flushPromises()
    expect(mocks.get).not.toHaveBeenCalled()

    await vi.advanceTimersByTimeAsync(channelAvatarRefreshIntervalMs)
    expect(mocks.get).toHaveBeenCalledExactlyOnceWith('/tenants/tenant-visible/channels')

    Object.defineProperty(document, 'hidden', { configurable: true, value: true })
    document.dispatchEvent(new Event('visibilitychange'))
    await vi.advanceTimersByTimeAsync(channelAvatarRefreshIntervalMs * 2)
    expect(mocks.get).toHaveBeenCalledTimes(1)

    Object.defineProperty(document, 'hidden', { configurable: true, value: false })
    document.dispatchEvent(new Event('visibilitychange'))
    await flushPromises()
    expect(mocks.get).toHaveBeenCalledTimes(2)

    wrapper.unmount()
    await vi.advanceTimersByTimeAsync(channelAvatarRefreshIntervalMs)
    expect(mocks.get).toHaveBeenCalledTimes(2)
  })

  it('keeps omitted avatars, applies explicit removal, and supports the AI teams endpoint', async () => {
    const first = { id: 'pz', channel_type: 'personal_zalo_import', avatar_url: ' https://cdn.example.com/new.jpg ' }
    mocks.get.mockResolvedValueOnce({ data: { teams: [{ channels: [first] }] } })
    const wrapper = mount(harness('ai-teams'), { props: { tenantId: 'tenant-ai' } })
    await vi.advanceTimersByTimeAsync(channelAvatarRefreshIntervalMs)
    expect(mocks.get).toHaveBeenCalledExactlyOnceWith('/tenants/tenant-ai/ai-teams')
    expect(wrapper.get('img').attributes('src')).toBe('https://cdn.example.com/new.jpg')

    mocks.get.mockResolvedValueOnce({ data: { teams: [{ channels: [{ id: 'pz', channel_type: 'personal_zalo_import' }] }] } })
    await vi.advanceTimersByTimeAsync(channelAvatarRefreshIntervalMs)
    expect(wrapper.get('img').attributes('src')).toBe('https://cdn.example.com/new.jpg')

    mocks.get.mockResolvedValueOnce({ data: { teams: [{ channels: [{ id: 'pz', channel_type: 'personal_zalo_import', avatar_url: '' }] }] } })
    await vi.advanceTimersByTimeAsync(channelAvatarRefreshIntervalMs)
    expect(wrapper.get('img').attributes('src')).toBe('')
    wrapper.unmount()
  })

  it('does not poll until the avatar source is enabled', async () => {
    const wrapper = mount(harness('channels', false), {
      props: { tenantId: 'tenant-gated', enabled: false },
    })
    await vi.advanceTimersByTimeAsync(channelAvatarRefreshIntervalMs)
    expect(mocks.get).not.toHaveBeenCalled()

    await wrapper.setProps({ enabled: true })
    await vi.advanceTimersByTimeAsync(channelAvatarRefreshIntervalMs)
    expect(mocks.get).toHaveBeenCalledExactlyOnceWith('/tenants/tenant-gated/channels')
    wrapper.unmount()
  })
})
