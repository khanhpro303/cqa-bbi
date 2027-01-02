// @vitest-environment happy-dom
import { resolve } from 'node:path'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { AxiosError } from 'axios'
import { createPinia, setActivePinia } from 'pinia'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import ChatHistory from '../components/app-chat/ChatHistory.vue'
import ChatTelegram from '../components/app-chat/ChatTelegram.vue'
import i18n from '../i18n'
import words from '../i18n/vi'
import { useAppChatStore } from '../stores/appChat'

const mocks = vi.hoisted(() => ({ api: { get: vi.fn(), post: vi.fn(), delete: vi.fn() } }))
vi.mock('../api', () => ({ default: mocks.api }))
enableAutoUnmount(afterEach)
afterEach(() => { vi.useRealTimers() })

/** What the server says in the words of the chat panel, in the member's Telegram bot and of what a suggestion rests on: cards, reports, errors, names of tools and pages. */
const SAID = /^(apc_(a|do|e|f|m|pf|v|act|err|report|tool)_|ag_tool_|as_tool_|at_file_err_|apc_untitled$)/

describe('the words of the Telegram bot', () => {
  // After changing one of them: npx vitest run src/__tests__/app-chat-telegram.spec.ts -u
  it('are those of the app', async () => {
    const said = Object.fromEntries(Object.entries(words as Record<string, unknown>)
      .filter(([key, text]) => SAID.test(key) && typeof text === 'string')
      .map(([key, text]) => [key, (text as string).replace(/\{'([^']*)'\}/g, '$1')])
      .sort(([a], [b]) => (a! < b! ? -1 : 1)))
    expect(Object.keys(said).length).toBeGreaterThan(200)
    await expect(`${JSON.stringify(said, null, 2)}\n`).toMatchFileSnapshot(resolve(__dirname, '../../../backend/api/handlers/app_chat_words.json'))
  })
})

describe('the connection to Telegram', () => {
  const find = (id: string) => `[data-testid=${id}]`
  const waiting = { username: 'lan_bot', name: 'Trợ lý Lan', paired: false, account: '', link: 'https://t.me/lan_bot?start=abc', until: '2999-01-01T00:00:00Z' }
  const paired = { ...waiting, paired: true, account: 'Lan (@lan)', link: 'https://t.me/lan_bot', until: undefined }
  const answer = (bot: unknown, allowed = true) => Promise.resolve({ data: { allowed, bot } })
  const global = { plugins: [i18n], stubs: {
    VBtn: { props: ['href', 'disabled'], template: '<a v-if="href" :href="href"><slot /></a><button v-else :disabled="disabled"><slot /></button>' },
    VTextField: { props: ['modelValue', 'type'], emits: ['update:modelValue'], template: '<input :type="type" :value="modelValue" @input="$emit(\'update:modelValue\', $event.target.value)">' },
    VIcon: true, VSkeletonLoader: true,
  } }
  async function show() {
    const wrapper = mount(ChatTelegram, { global })
    await flushPromises()
    return wrapper
  }
  beforeEach(() => {
    setActivePinia(createPinia())
    i18n.global.locale.value = 'vi'
    useAppChatStore().tenantId = 't1'
    Object.values(mocks.api).forEach(call => call.mockReset())
  })

  it('goes from the token to the bot that answers', async () => {
    vi.useFakeTimers()
    mocks.api.get.mockReturnValue(answer(null))
    const wrapper = await show()
    expect(wrapper.get(find('telegram-botfather')).attributes('href')).toBe('https://t.me/BotFather')
    expect(wrapper.get(find('telegram-token')).attributes('type')).toBe('password')
    expect(wrapper.find(find('telegram-end')).exists()).toBe(false)

    mocks.api.post.mockRejectedValueOnce(new AxiosError('x', undefined, undefined, undefined, { data: { error: 'telegram_bot_taken' }, status: 409 } as never))
    await wrapper.get(find('telegram-token')).setValue('12345:AA')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(wrapper.get('.chat-telegram__problem').text()).toContain('thành viên khác')

    mocks.api.post.mockReturnValue(answer(waiting))
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(mocks.api.post).toHaveBeenLastCalledWith('/tenants/t1/app-chat/telegram', { token: '12345:AA' })
    expect(wrapper.find('.chat-telegram__problem').exists()).toBe(false)
    expect(wrapper.get(find('telegram-start')).attributes('href')).toBe(waiting.link)
    expect(wrapper.text()).toContain('Mở @lan_bot')

    // It looks until the bot was opened, then no more.
    mocks.api.get.mockReturnValue(answer(paired))
    await vi.advanceTimersByTimeAsync(3100)
    await flushPromises()
    expect(wrapper.text()).toContain('Lan (@lan)')
    expect(wrapper.text()).toContain('/lichsu')
    const asked = mocks.api.get.mock.calls.length
    await vi.advanceTimersByTimeAsync(9000)
    expect(mocks.api.get.mock.calls.length).toBe(asked)

    mocks.api.delete.mockReturnValue(answer(null))
    await wrapper.get(find('telegram-end')).trigger('click')
    expect(mocks.api.delete).not.toHaveBeenCalled()
    await wrapper.get(find('telegram-end-confirm')).trigger('click')
    await flushPromises()
    expect(wrapper.find(find('telegram-token')).exists()).toBe(true)
  })

  it('makes a new link when the old one is out of time', async () => {
    mocks.api.get.mockReturnValue(answer({ ...waiting, until: undefined }))
    const wrapper = await show()
    expect(wrapper.find(find('telegram-start')).exists()).toBe(false)
    mocks.api.post.mockReturnValue(answer(waiting))
    await wrapper.get(find('telegram-renew')).trigger('click')
    await flushPromises()
    expect(mocks.api.post).toHaveBeenCalledWith('/tenants/t1/app-chat/telegram/pair')
    expect(wrapper.find(find('telegram-start')).exists()).toBe(true)
  })

  it('says why a bot is silent, and lets it be disconnected without the right', async () => {
    mocks.api.get.mockReturnValue(answer({ ...paired, problem: 'blocked' }))
    expect((await show()).text()).toContain('chặn bot')
    mocks.api.get.mockReturnValue(answer(paired, false))
    const wrapper = await show()
    expect(wrapper.text()).toContain('Tạm dừng')
    expect(wrapper.text()).toContain('chưa được cấp quyền')
    expect(wrapper.find(find('telegram-end')).exists()).toBe(true)
  })

  it('marks its chats in the history', async () => {
    const chat = { id: 'k1', title: 'Đơn', created_at: '2026-12-25T01:00:00Z', updated_at: '2026-12-25T01:00:00Z' }
    mocks.api.get.mockResolvedValue({ data: { chats: [{ ...chat, telegram: true }, { ...chat, id: 'k2' }], more: false } })
    const wrapper = mount(ChatHistory, { global })
    await flushPromises()
    expect(wrapper.findAll(find('chat-history-telegram'))).toHaveLength(1)
    expect(wrapper.get('[data-chat=k1]').find(find('chat-history-telegram')).exists()).toBe(true)
  })
})
