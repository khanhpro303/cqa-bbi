// @vitest-environment happy-dom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, shallowMount } from '@vue/test-utils'
import { reactive } from 'vue'
import CustomerMemoryCard from '../components/chat-memory/CustomerMemoryCard.vue'
import customerMemoryCardSource from '../components/chat-memory/CustomerMemoryCard.vue?raw'
import ChatMemory from '../views/ChatMemory.vue'

const mocks = vi.hoisted(() => ({
  get: vi.fn(),
  post: vi.fn(),
  delete: vi.fn(),
  push: vi.fn(),
}))

vi.mock('../api', () => ({ default: mocks }))
vi.mock('../stores/auth', async (importOriginal) => ({
  ...await importOriginal<typeof import('../stores/auth')>(),
  useAuthStore: () => ({
    tenantPerms: { role: 'owner', permissions: {} },
    canView: () => true,
  }),
}))
const routeParams = reactive({ tenantId: 'tenant-1' })
vi.mock('vue-router', () => ({
  useRoute: () => ({ params: routeParams, query: {} }),
  useRouter: () => ({ push: mocks.push }),
}))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))

describe('CustomerMemoryCard', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    mocks.get.mockReset().mockResolvedValue({ data: { data: [], total: 0 } })
  })

  afterEach(() => {
    vi.useRealTimers()
    vi.unstubAllGlobals()
  })

  it('renders the thermal card heading, aura layers, and trimmed brief', () => {
    const wrapper = shallowMount(CustomerMemoryCard, {
      props: { card: '  Nhóm cửa hàng Gsports: gọi chị - xưng em.  \n' },
      global: { mocks: { $t: (k: string) => k }, renderStubDefaultSlot: true },
    })

    const section = wrapper.find('section.cm-thermal-card')
    expect(section.exists()).toBe(true)
    expect(section.classes()).not.toContain('cm-thermal-card--empty')
    expect(wrapper.find('.cm-thermal-aura').attributes('aria-hidden')).toBe('true')
    expect(wrapper.findAll('.cm-thermal-orb')).toHaveLength(4)

    const title = wrapper.find('.cm-thermal-title')
    expect(title.text()).toBe('cm_card')
    expect(section.attributes('aria-labelledby')).toBe(title.attributes('id'))
    expect(wrapper.find('.cm-thermal-body').text()).toBe('Nhóm cửa hàng Gsports: gọi chị - xưng em.')
    expect(wrapper.find('button.cm-thermal-copy').exists()).toBe(true)
  })

  it('shows the calm empty state and hides the copy button when card text is blank', () => {
    const wrapper = shallowMount(CustomerMemoryCard, {
      props: { card: '   ' },
      global: { mocks: { $t: (k: string) => k }, renderStubDefaultSlot: true },
    })

    expect(wrapper.find('section.cm-thermal-card').classes()).toContain('cm-thermal-card--empty')
    expect(wrapper.find('.cm-thermal-body--empty').text()).toBe('cm_card_empty')
    expect(wrapper.find('button.cm-thermal-copy').exists()).toBe(false)
  })

  it('copies the customer card text and resets copied state after timeout or card change', async () => {
    const writeText = vi.fn().mockResolvedValue(undefined)
    vi.stubGlobal('navigator', { clipboard: { writeText } })

    const wrapper = shallowMount(CustomerMemoryCard, {
      props: { card: 'Thích mũ FF805' },
      global: { mocks: { $t: (k: string) => k }, renderStubDefaultSlot: true },
    })

    const btn = wrapper.find('button.cm-thermal-copy')
    await btn.trigger('click')
    await flushPromises()

    expect(writeText).toHaveBeenCalledWith('Thích mũ FF805')
    expect(btn.classes()).toContain('cm-thermal-copy--done')
    expect(btn.text()).toContain('cm_card_copied')

    vi.advanceTimersByTime(2000)
    await flushPromises()
    expect(btn.classes()).not.toContain('cm-thermal-copy--done')
    expect(btn.text()).toContain('cm_card_copy')

    await btn.trigger('click')
    await flushPromises()
    expect(btn.classes()).toContain('cm-thermal-copy--done')

    await wrapper.setProps({ card: 'Khách mới' })
    expect(btn.classes()).not.toContain('cm-thermal-copy--done')
  })

  it('wires selectedProfile.card into CustomerMemoryCard in ChatMemory profile dialog', async () => {
    const wrapper = shallowMount(ChatMemory, {
      global: { mocks: { $t: (k: string) => k }, renderStubDefaultSlot: true },
    })
    await flushPromises()

    const vm = wrapper.vm as any
    await vm.openProfile({
      id: 'p1',
      channel_id: 'ch-1',
      subject_type: 'group',
      subject_id: 'g1',
      customer_name: 'S062 - BBI',
      customer_code: 'S062',
      profile: '{}',
      card: 'Nhóm cửa hàng Gsports',
      sessions_count: 2,
      last_session_id: 's1',
      last_session_at: null,
    })
    await flushPromises()

    const memoryCard = wrapper.findComponent(CustomerMemoryCard)
    expect(memoryCard.exists()).toBe(true)
    expect(memoryCard.props('card')).toBe('Nhóm cửa hàng Gsports')
  })

  it('includes dark-mode tokens, animated thermal orbs, hairline rim, and reduced-motion guard', () => {
    expect(customerMemoryCardSource).toContain('@property --cm-thermal-angle')
    expect(customerMemoryCardSource).toContain('.v-theme--dark .cm-thermal-card')
    expect(customerMemoryCardSource).toContain('@media (prefers-reduced-motion: reduce)')
    expect(customerMemoryCardSource).toContain('cm-orb-warm')
    expect(customerMemoryCardSource).toContain('cm-orb-cool')
  })
})
