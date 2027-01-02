// @vitest-environment happy-dom
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import ChatIntakeCard from '../components/ai-agents/ChatIntakeCard.vue'

const mocks = vi.hoisted(() => ({ get: vi.fn(), put: vi.fn() }))
vi.mock('../api', () => ({ default: mocks }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))

const URL = '/tenants/t1/settings/chat-intake'
const noKeyword = [{ id: 'oa', name: 'OA trống', channel_type: 'zalo_oa' }]
const VBtn = { props: ['disabled', 'loading', 'value'], template: `<button type="button" :disabled="disabled || loading"><slot /></button>` }
const VBtnToggle = { name: 'VBtnToggle', props: ['modelValue', 'disabled'], emits: ['update:modelValue'], template: '<div><slot /></div>' }
const VDialog = { props: ['modelValue'], template: '<div v-if="modelValue"><slot /></div>' }

async function open(session = 'off', channels: unknown[] = [], canEdit = true) {
  mocks.get.mockResolvedValue({ data: { session, history: 'off', channels_without_keyword: channels } })
  const wrapper = mount(ChatIntakeCard, {
    props: { tenantId: 't1', canEdit },
    global: { stubs: { VBtn, VBtnToggle, VDialog, ChannelLabel: { template: '<span><slot /></span>' } } },
  })
  await flushPromises()
  return wrapper
}
type Wrapper = Awaited<ReturnType<typeof open>>
const toggle = (wrapper: Wrapper, part = 'session') => wrapper.getComponent(`[data-testid="chat-intake-${part}"]`) as any
const choose = async (wrapper: Wrapper, mode: string, part = 'session') => {
  toggle(wrapper, part).vm.$emit('update:modelValue', mode)
  await flushPromises()
}

beforeEach(() => {
  mocks.get.mockReset()
  mocks.put.mockReset().mockImplementation(async (_url: string, body: object) => ({ data: { session: 'off', history: 'off', channels_without_keyword: [], ...body } }))
})

describe('How the bot takes messages', () => {
  it('turns on for staff, and back off, at once', async () => {
    const wrapper = await open()
    await choose(wrapper, 'off')
    expect(mocks.put).not.toHaveBeenCalled()
    await choose(wrapper, 'staff')
    await choose(wrapper, 'off')
    expect(mocks.put.mock.calls).toEqual([[URL, { session: 'staff' }], [URL, { session: 'off' }]])
    expect(toggle(wrapper).props('modelValue')).toBe('off')
    expect(wrapper.emitted('notify')).toEqual([['ci_saved', 'success'], ['ci_saved', 'success']])
  })

  it('asks before everyone, and names the channels that would answer strangers', async () => {
    const wrapper = await open('staff')
    // A keyword was cleared on another page meanwhile.
    mocks.get.mockResolvedValue({ data: { session: 'staff', channels_without_keyword: noKeyword } })
    await choose(wrapper, 'all')
    expect(mocks.put).not.toHaveBeenCalled()
    expect(toggle(wrapper).props('modelValue')).toBe('staff')
    expect(wrapper.get('[data-testid="chat-intake-open-channels"]').text()).toContain('OA trống')
    await wrapper.get('[data-testid="chat-intake-confirm-all"]').trigger('click')
    await flushPromises()
    expect(mocks.put).toHaveBeenCalledExactlyOnceWith(URL, { session: 'all' })
    expect(wrapper.find('[data-testid="chat-intake-confirm"]').exists()).toBe(false)
    expect(toggle(wrapper).props('modelValue')).toBe('all')
  })

  it('does not warn when every channel has its keyword', async () => {
    const wrapper = await open('off')
    await choose(wrapper, 'all')
    expect(wrapper.find('[data-testid="chat-intake-confirm"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="chat-intake-open-channels"]').exists()).toBe(false)
  })

  it('turns reading the chat on by itself, and explains it before everyone', async () => {
    const wrapper = await open('staff', noKeyword)
    await choose(wrapper, 'staff', 'history')
    expect(mocks.put).toHaveBeenCalledExactlyOnceWith(URL, { history: 'staff' })
    expect(toggle(wrapper, 'history').props('modelValue')).toBe('staff')
    await choose(wrapper, 'all', 'history')
    expect(wrapper.get('[data-testid="chat-intake-confirm"]').text()).toContain('ci_history_all')
    // Who gets an answer does not change with this one.
    expect(wrapper.find('[data-testid="chat-intake-open-channels"]').exists()).toBe(false)
    await wrapper.get('[data-testid="chat-intake-confirm-all"]').trigger('click')
    await flushPromises()
    expect(mocks.put).toHaveBeenLastCalledWith(URL, { history: 'all' })
  })

  it('keeps the old choice when saving fails', async () => {
    const wrapper = await open('off')
    mocks.put.mockRejectedValue(new Error('down'))
    await choose(wrapper, 'staff')
    expect(toggle(wrapper).props('modelValue')).toBe('off')
    expect(wrapper.emitted('notify')).toEqual([['ci_save_failed', 'error']])
  })

  it('only shows it to who may not change it', async () => {
    const wrapper = await open('staff', [], false)
    expect(toggle(wrapper).props('disabled')).toBe(true)
    expect(wrapper.text()).toContain('ci_admin_only')
  })

  it('offers to read the setting again', async () => {
    mocks.get.mockRejectedValueOnce(new Error('down'))
    const wrapper = await open()
    mocks.get.mockRejectedValueOnce(new Error('down'))
    await wrapper.setProps({ tenantId: 't2' })
    await flushPromises()
    await wrapper.get('[data-testid="chat-intake-error"] button').trigger('click')
    await flushPromises()
    expect(wrapper.find('[data-testid="chat-intake-session"]').exists()).toBe(true)
  })
})
