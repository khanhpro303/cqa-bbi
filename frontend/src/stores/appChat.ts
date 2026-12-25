import { defineStore } from 'pinia'
import { computed, ref } from 'vue'
import axios from 'axios'
import api from '../api'
import { readEventStream } from '../utils/eventStream'
import { readJsonStorage, writeJsonStorage } from '../utils/storage'
import type { Chat, ChatAbilities, ChatAction, ChatMessage, ChatStep, Mood } from '../components/app-chat/types'

const WIDTH_KEY = 'cqa_app_chat_width'
export const CHAT_MIN_WIDTH = 360
const CHAT_WIDTH = 420

/** What this browser remembers for one person in one company. */
interface Remembered { open?: boolean; chat?: string; plain?: boolean; greeted?: string }
type View = 'chat' | 'history' | 'abilities'

const wait = (ms: number, signal: AbortSignal) => new Promise<void>(resolve => {
  const timer = setTimeout(resolve, ms)
  signal.addEventListener('abort', () => { clearTimeout(timer); resolve() }, { once: true })
})

/** The code the API answered an error with. */
export function chatErrorCode(error: unknown): string {
  if (!axios.isAxiosError(error)) return 'app_chat_failed'
  if (!error.response) return 'offline'
  const code = (error.response.data as { error?: unknown } | undefined)?.error
  return typeof code === 'string' && code ? code : 'app_chat_failed'
}

/**
 * The in-app chat of the signed-in person in the open company. The panel, the
 * mascot and the side menu read it; the answer goes on when the panel is closed.
 */
export const useAppChatStore = defineStore('appChat', () => {
  const tenantId = ref('')
  const userId = ref('')
  const isOpen = ref(false)
  /** The panel is on screen (an open artifact takes its place). */
  const visible = ref(false)
  const view = ref<View>('chat')
  const width = ref(Math.max(CHAT_MIN_WIDTH, readJsonStorage<number>(WIDTH_KEY) || CHAT_WIDTH))
  /** The person asked for a plain button: no mascot steps out. */
  const plain = ref(false)

  const abilities = ref<ChatAbilities | null>(null)
  const chat = ref<Chat | null>(null)
  const messages = ref<ChatMessage[]>([])
  const actions = ref<ChatAction[]>([])
  const loading = ref(false)
  const loadFailed = ref(false)
  /** Texts not sent yet, by chat ('' is a new one). */
  const drafts = ref<Record<string, string>>({})
  /** Why the last message was not sent. */
  const problem = ref('')
  /** The answer being written, in any chat. */
  const turn = ref<{ chatId: string; messageId: string } | null>(null)
  /** Sent once the running answer is done. */
  const queued = ref<{ chatId: string; text: string; page: string } | null>(null)
  /** An answer came while the panel was closed. */
  const unread = ref(false)
  /** A moment the mascot reacts to. */
  const pulse = ref<{ mood: Mood; at: number } | null>(null)

  const base = computed(() => `/tenants/${encodeURIComponent(tenantId.value)}/app-chat`)
  const busy = computed(() => turn.value !== null)
  const running = computed(() => !!turn.value && turn.value.chatId === (chat.value?.id ?? ''))
  const draft = computed({
    get: () => drafts.value[chat.value?.id ?? ''] ?? '',
    set: text => { drafts.value = { ...drafts.value, [chat.value?.id ?? '']: text } },
  })

  let following: AbortController | null = null
  /** Rises when the company or the person changes: what was asked before then is dropped. */
  let visit = 0

  const memoryKey = () => `cqa_app_chat:${userId.value}:${tenantId.value}`
  const remembered = () => readJsonStorage<Remembered>(memoryKey()) ?? {}
  function remember(change: Remembered) {
    if (tenantId.value && userId.value) writeJsonStorage(memoryKey(), { ...remembered(), ...change })
  }
  const feel = (mood: Mood) => { pulse.value = { mood, at: Date.now() } }

  /** The layout says whose chat it is; '' when nobody's. */
  function enter(tenant: string, user: string, mayOpen: boolean) {
    if (tenant === tenantId.value && user === userId.value) return
    visit++
    following?.abort()
    following = null
    tenantId.value = tenant
    userId.value = user
    view.value = 'chat'
    abilities.value = null
    drafts.value = {}
    queued.value = null
    turn.value = null
    unread.value = false
    pulse.value = null
    clear()
    const saved = tenant && user ? remembered() : {}
    plain.value = saved.plain === true
    isOpen.value = saved.open === true && mayOpen
    if (saved.chat) void openChat(saved.chat)
    if (isOpen.value) void loadAbilities()
  }

  function clear() {
    chat.value = null
    messages.value = []
    actions.value = []
    loading.value = loadFailed.value = false
    problem.value = ''
  }

  function open() {
    isOpen.value = true
    unread.value = false
    remember({ open: true })
    void loadAbilities()
  }
  function close() {
    isOpen.value = false
    view.value = 'chat'
    remember({ open: false })
  }
  function setWidth(px: number) {
    width.value = Math.max(CHAT_MIN_WIDTH, Math.round(px))
    writeJsonStorage(WIDTH_KEY, width.value)
  }
  function setPlain(value: boolean) {
    plain.value = value
    remember({ plain: value })
  }
  /** True once a day: the mascot says hello with words. */
  function firstGreeting(): boolean {
    const today = new Date().toDateString()
    if (remembered().greeted === today) return false
    remember({ greeted: today })
    return true
  }

  async function loadAbilities() {
    const now = visit
    try {
      const { data } = await api.get<ChatAbilities>(base.value)
      if (now === visit) abilities.value = data
    } catch { /* The chat still works; sending says what is wrong. */ }
  }

  function newChat() {
    clear()
    view.value = 'chat'
    remember({ chat: '' })
  }

  async function openChat(id: string) {
    const now = visit
    view.value = 'chat'
    problem.value = ''
    loadFailed.value = false
    if (chat.value?.id !== id) {
      clear()
      chat.value = { id, title: '', created_at: '', updated_at: '' }
    }
    loading.value = messages.value.length === 0
    try {
      const { data } = await api.get<{ chat: Chat; messages: ChatMessage[]; actions: ChatAction[] }>(`${base.value}/chats/${encodeURIComponent(id)}`)
      if (now !== visit || chat.value?.id !== id) return
      chat.value = data.chat
      messages.value = data.messages ?? []
      actions.value = data.actions ?? []
      remember({ chat: id })
      const last = messages.value.at(-1)
      if (last?.status === 'running') void follow(id, last.id)
      else if (turn.value?.chatId === id) endTurn()
    } catch (error) {
      if (now !== visit || chat.value?.id !== id) return
      if (chatErrorCode(error) === 'not_found') newChat()
      else loadFailed.value = true
    } finally {
      if (now === visit && chat.value?.id === id) loading.value = false
    }
  }

  async function rename(id: string, title: string) {
    await api.patch(`${base.value}/chats/${encodeURIComponent(id)}`, { title })
    if (chat.value?.id === id) chat.value = { ...chat.value, title }
  }

  async function remove(id: string) {
    if (turn.value?.chatId === id) await stop()
    await api.delete(`${base.value}/chats/${encodeURIComponent(id)}`)
    if (chat.value?.id === id) newChat()
  }

  /**
   * Sends a message. While an answer is being written it waits for its turn.
   * `replaces` is an earlier message of this chat, asked again: it and what
   * followed it go.
   */
  async function send(text: string, page = '', replaces = ''): Promise<boolean> {
    text = text.trim()
    if (!text || !tenantId.value) return false
    const chatId = chat.value?.id ?? ''
    // What was written is not lost when it cannot be sent.
    const giveBack = () => { if (!replaces && !drafts.value[chatId]) drafts.value = { ...drafts.value, [chatId]: text } }
    if (busy.value) {
      if (replaces || (turn.value!.chatId !== chatId)) { problem.value = 'turn_running'; giveBack(); return false }
      queued.value = { chatId, text: queued.value ? `${queued.value.text}\n${text}` : text, page }
      return true
    }
    const now = visit
    problem.value = ''
    const before = messages.value, beforeActions = actions.value
    const kept = replaces ? before.slice(0, Math.max(0, before.findIndex(m => m.id === replaces))) : before
    const at = new Date().toISOString()
    const pending = (role: ChatMessage['role'], status: ChatMessage['status'], body: string): ChatMessage =>
      ({ id: `sending-${role}`, chat_id: chatId, role, status, text: body, page: role === 'user' ? page : undefined, created_at: at })
    messages.value = [...kept, pending('user', 'done', text), pending('assistant', 'running', '')]
    turn.value = { chatId, messageId: '' }
    const here = () => now === visit && (chat.value?.id ?? '') === chatId
    try {
      const { data } = await api.post<{ chat: Chat; question: ChatMessage; answer: ChatMessage }>(`${base.value}/messages`,
        { chat_id: chatId, replace: replaces, text, page })
      if (now !== visit) return true
      if (queued.value?.chatId === chatId) queued.value = { ...queued.value, chatId: data.chat.id }
      if (here()) {
        chat.value = data.chat
        messages.value = [...kept, data.question, data.answer]
        actions.value = actions.value.filter(a => kept.some(m => m.id === a.message_id))
        remember({ chat: data.chat.id })
      }
      void follow(data.chat.id, data.answer.id)
      return true
    } catch (error) {
      if (now !== visit) return false
      turn.value = null
      if (here()) {
        messages.value = before
        actions.value = beforeActions
        problem.value = chatErrorCode(error)
      }
      giveBack()
      return false
    }
  }

  /** Follows an answer to its end, over broken connections. */
  async function follow(chatId: string, messageId: string) {
    if (turn.value?.messageId === messageId && following) return
    following?.abort()
    const run = following = new AbortController()
    turn.value = { chatId, messageId }
    const now = visit
    for (let misses = 0; ; misses++) {
      let ended = false
      try {
        await readEventStream(`${base.value}/messages/${messageId}/events`, run.signal, (name, data) => {
          if (run.signal.aborted) return
          misses = 0
          if (name === 'step') setStep(messageId, data as { index: number; step: ChatStep })
          if (name === 'action' && chat.value?.id === chatId) setAction(data as ChatAction)
          if (name === 'end') { ended = true; settle(chatId, data as ChatMessage) }
          if (name === 'gone') ended = true
        })
      } catch (error) {
        const status = (error as { status?: number }).status
        if (status === 404 || status === 403) ended = true
      }
      if (run.signal.aborted || now !== visit) return
      if (ended) break
      await wait(Math.min(1000 * 2 ** misses, 15_000), run.signal)
      if (run.signal.aborted) return
    }
    if (following === run) following = null
    // "end" has settled it already; what is gone is read again.
    if (turn.value?.messageId === messageId) {
      endTurn()
      if (chat.value?.id === chatId) void openChat(chatId)
    }
  }

  function setStep(messageId: string, { index, step }: { index: number; step: ChatStep }) {
    messages.value = messages.value.map(m => {
      if (m.id !== messageId) return m
      const steps = [...(m.steps ?? [])]
      steps[index] = step
      return { ...m, steps }
    })
  }
  function setAction(action: ChatAction) {
    const known = actions.value.some(a => a.id === action.id)
    actions.value = known ? actions.value.map(a => (a.id === action.id ? action : a)) : [...actions.value, action]
  }

  /** The answer as it was saved. */
  function settle(chatId: string, message: ChatMessage) {
    if (chat.value?.id === chatId) messages.value = messages.value.map(m => (m.id === message.id ? message : m))
    if (!visible.value) unread.value = true
    if (message.status === 'failed') feel('sad')
    else if (message.status === 'done') feel('happy')
    // After a failure or a stop the person decides again.
    const next = message.status === 'done' && queued.value?.chatId === chat.value?.id ? queued.value : null
    if (next) queued.value = null
    endTurn()
    if (next) void send(next.text, next.page)
  }
  function endTurn() {
    turn.value = null
    const left = queued.value
    queued.value = null
    if (left) drafts.value = { ...drafts.value, [left.chatId]: [left.text, drafts.value[left.chatId]].filter(Boolean).join('\n') }
  }

  async function stop() {
    const id = turn.value?.messageId
    if (!id) return
    try { await api.post(`${base.value}/messages/${id}/stop`) } catch { /* It ended by itself, or the stream says so. */ }
  }

  /** Carries out what is on a card. Returns an error code, or ''. */
  async function confirm(id: string): Promise<string> {
    const now = visit
    const shown = actions.value.find(a => a.id === id)
    if (shown) setAction({ ...shown, status: 'executing' })
    try {
      const { data } = await api.post<{ action: ChatAction }>(`${base.value}/actions/${id}/confirm`)
      if (now !== visit) return ''
      show(data.action)
      feel(data.action.status === 'done' ? 'happy' : 'sad')
      return ''
    } catch (error) {
      if (now !== visit) return ''
      const saved = axios.isAxiosError(error) ? (error.response?.data as { action?: ChatAction } | undefined)?.action : undefined
      const code = chatErrorCode(error)
      // No answer: it may have been done. The server knows.
      if (saved) show(saved)
      else if (chat.value) void openChat(chat.value.id)
      return code
    }
  }

  async function dismiss(id: string): Promise<string> {
    const now = visit
    try {
      const { data } = await api.post<{ action: ChatAction }>(`${base.value}/actions/${id}/dismiss`)
      if (now === visit) show(data.action)
      return ''
    } catch (error) {
      const saved = axios.isAxiosError(error) ? (error.response?.data as { action?: ChatAction } | undefined)?.action : undefined
      if (saved && now === visit) show(saved)
      return chatErrorCode(error)
    }
  }
  /** Updates a card if its chat is still the open one. */
  function show(action: ChatAction) {
    if (actions.value.some(a => a.id === action.id)) setAction(action)
  }

  async function findChats(query: string, before = ''): Promise<{ chats: Chat[]; more: boolean }> {
    const { data } = await api.get<{ chats: Chat[] | null; more: boolean }>(`${base.value}/chats`, { params: { q: query || undefined, before: before || undefined } })
    return { chats: data.chats ?? [], more: data.more }
  }

  return {
    tenantId, userId, isOpen, visible, view, width, plain, abilities, chat, messages, actions, loading, loadFailed, draft, problem, turn, queued,
    unread, pulse, busy, running,
    enter, open, close, setWidth, setPlain, firstGreeting, loadAbilities, newChat, openChat, rename, remove, send, stop, confirm, dismiss, findChats, feel,
  }
})
