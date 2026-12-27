// @vitest-environment happy-dom
import { flushPromises, shallowMount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { defineComponent, h } from 'vue'
import FirecrawlCard from '../components/FirecrawlCard.vue'

const mocks = vi.hoisted(() => ({ get: vi.fn(), put: vi.fn(), post: vi.fn() }))
vi.mock('../api', () => ({ default: mocks }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))

const saved = { has_key: true, enabled: true, assistants: false, app_chat: false }
const cleared = { has_key: false, enabled: false, assistants: false, app_chat: false }
const path = '/tenants/t1/knowledge/firecrawl'
const Switch = defineComponent({
  props: ['modelValue', 'disabled'],
  emits: ['update:modelValue'],
  setup: (props, { emit }) => () => h('button', { role: 'switch', disabled: props.disabled, 'aria-checked': props.modelValue, onClick: () => emit('update:modelValue', !props.modelValue) }),
})
const TextField = defineComponent({
  props: ['modelValue'],
  emits: ['update:modelValue'],
  setup: (props, { emit }) => () => h('input', {
    value: props.modelValue,
    onInput: (event: Event) => emit('update:modelValue', (event.target as HTMLInputElement).value),
  }),
})

function mountCard() {
  return shallowMount(FirecrawlCard, {
    props: { tenantId: 't1' },
    global: { stubs: { VTextField: TextField, VSwitch: Switch, ConnectionNotice: false, VAlert: { template: '<div><slot /></div>' } }, renderStubDefaultSlot: true },
  })
}

describe('FirecrawlCard', () => {
  beforeEach(() => {
    mocks.get.mockReset().mockResolvedValue({ data: saved })
    mocks.put.mockReset().mockResolvedValue({ data: saved })
    mocks.post.mockReset().mockResolvedValue({ data: { ok: true } })
  })

  it('shows only a placeholder for a saved key and clears a newly saved key from the field', async () => {
    const wrapper = mountCard()
    try {
      await flushPromises()
      expect(mocks.get).toHaveBeenCalledWith(path)
      const input = wrapper.get<HTMLInputElement>('[data-testid="firecrawl-key"]')
      expect(input.element.type).toBe('password')
      expect(input.element.value).toBe('')
      expect(input.element.placeholder).toBe('••••••••')
      await input.setValue('  fc-new-key  ')
      await wrapper.get('form').trigger('submit')
      await flushPromises()
      expect(mocks.put).toHaveBeenCalledWith(path, { api_key: 'fc-new-key' })
      expect(input.element.value).toBe('')
      expect(wrapper.get('[data-testid="connection-notice"]').text()).toBe('conn_notice_saved')
    } finally {
      wrapper.unmount()
    }
  })

  it('tests the saved key and clears it without sending any draft value', async () => {
    const wrapper = mountCard()
    try {
      await flushPromises()
      await wrapper.get('[data-testid="firecrawl-test"]').trigger('click')
      await flushPromises()
      expect(mocks.post).toHaveBeenCalledWith(`${path}/test`)
      expect(wrapper.get('[data-testid="connection-notice"]').text()).toBe('conn_notice_active')

      mocks.put.mockResolvedValueOnce({ data: cleared })
      await wrapper.get<HTMLInputElement>('[data-testid="firecrawl-key"]').setValue('fc-unsaved')
      expect(wrapper.find('[data-testid="connection-notice"]').exists()).toBe(false)
      expect(wrapper.get('[data-testid="firecrawl-save-first"]').text()).toBe('conn_save_before_test')
      await wrapper.get('[data-testid="firecrawl-clear"]').trigger('click')
      await flushPromises()
      expect(mocks.put).toHaveBeenCalledWith(path, { clear_key: true })
      expect(wrapper.find('[data-testid="firecrawl-clear"]').exists()).toBe(false)
      expect(wrapper.get('[data-testid="connection-notice"]').text()).toBe('conn_notice_saved')
    } finally {
      wrapper.unmount()
    }
  })

  it('lets personal assistants use the key, and shows what was saved', async () => {
    const wrapper = mountCard()
    try {
      await flushPromises()
      const control = wrapper.get('[data-testid="firecrawl-assistants"]')
      mocks.put.mockRejectedValueOnce(new Error('offline'))
      await control.trigger('click')
      await flushPromises()
      expect(control.attributes('aria-checked')).toBe('false')
      expect(wrapper.get('[data-testid="connection-notice"]').text()).toContain('conn_notice_save_failed')

      await wrapper.get<HTMLInputElement>('[data-testid="firecrawl-key"]').setValue('fc-draft')
      mocks.put.mockResolvedValueOnce({ data: { ...saved, assistants: true } })
      await control.trigger('click')
      await flushPromises()
      expect(mocks.put).toHaveBeenLastCalledWith(path, { assistants: true })
      expect(control.attributes('aria-checked')).toBe('true')
      expect(wrapper.get<HTMLInputElement>('[data-testid="firecrawl-key"]').element.value).toBe('fc-draft')
    } finally {
      wrapper.unmount()
    }
  })

  it('lets the in-app chat use the key by a switch of its own', async () => {
    const wrapper = mountCard()
    try {
      await flushPromises()
      mocks.put.mockResolvedValueOnce({ data: { ...saved, app_chat: true } })
      await wrapper.get('[data-testid="firecrawl-app-chat"]').trigger('click')
      await flushPromises()
      expect(mocks.put).toHaveBeenLastCalledWith(path, { app_chat: true })
      expect(wrapper.get('[data-testid="firecrawl-app-chat"]').attributes('aria-checked')).toBe('true')
      expect(wrapper.get('[data-testid="firecrawl-assistants"]').attributes('aria-checked')).toBe('false')
    } finally {
      wrapper.unmount()
    }
  })

  it('needs a key before assistants can be let in', async () => {
    mocks.get.mockResolvedValue({ data: cleared })
    const wrapper = mountCard()
    try {
      await flushPromises()
      expect(wrapper.get('[data-testid="firecrawl-assistants"]').attributes('disabled')).toBeDefined()
      expect(wrapper.get('[data-testid="firecrawl-app-chat"]').attributes('disabled')).toBeDefined()
    } finally {
      wrapper.unmount()
    }
  })
})
