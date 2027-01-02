import { defineStore } from 'pinia'
import { computed, inject, ref, type InjectionKey } from 'vue'
import axios from 'axios'
import api from '../api'
import { readEventStream } from '../utils/eventStream'
import { readJsonStorage, writeJsonStorage } from '../utils/storage'
import { ATTACH_MAX_FILES, formWithFiles, giveTaskError, sameFile } from '../components/agent-tasks/giveTask'
import { taggedIn } from '../components/app-chat/tagging'
import type { Chart, Chat, ChatAbilities, ChatAction, ChatAgent, ChatFile, ChatMention, ChatMessage, ChatNews, ChatStep, Mood, TelegramStatus } from '../components/app-chat/types'

const WIDTH_KEY = 'cqa_app_chat_width'
export const CHAT_MIN_WIDTH = 360
const CHAT_WIDTH = 420

/** What this browser remembers for one person in one company. */
interface Remembered { open?: boolean; chat?: string; plain?: boolean; greeted?: string }
type View = 'chat' | 'history' | 'abilities' | 'telegram' | 'suggestions'

/** What goes along with a text. */
interface Along { files: File[]; mentions: ChatMention[] }
/** Something written and not sent yet. */
export interface ChatDraft extends Along {
  text: string
  /** Some of it was spoken: worth reading again before it is sent. */
  heard?: boolean
}
/** An earlier question being written anew. */
interface Edited extends ChatDraft {
  id: string
  page: string
  /** Its files that stay with it. */
  keep: ChatFile[]
}
const EMPTY: ChatDraft = { text: '', files: [], mentions: [] }
/** What was being written when somebody began to speak: a draft, or the question being written anew. */
export interface HeldPlace { visit: number; key: string; edited: string }

/** The new chat whose first message is on its way while the person has moved on: it has no id yet. */
const NAMELESS = 'nameless'

const wait = (ms: number, signal?: AbortSignal) => new Promise<void>(resolve => {
  const timer = setTimeout(resolve, ms)
  signal?.addEventListener('abort', () => { clearTimeout(timer); resolve() }, { once: true })
})

/** The code the API answered an error with. */
export function chatErrorCode(error: unknown): string {
  if (axios.isCancel(error)) return 'cancelled'
  if (!axios.isAxiosError(error)) return 'app_chat_failed'
  if (!error.response) return 'offline'
  const code = (error.response.data as { error?: unknown } | undefined)?.error
  return typeof code === 'string' && code ? code : 'app_chat_failed'
}

/** The customer's conversation a chat stands beside, and the message it was opened from. */
export interface ChatPlace { conversation_id: string; anchor_message_id?: string }

/** `keeps`: the one chat of the panel, whose answer goes on being followed when another is read; this browser remembers which was open. */
const chatSetup = (keeps: boolean) => () => {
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
  /** Not sent yet, by chat ('' is a new one). */
  const drafts = ref<Record<string, ChatDraft>>({})
  /** An earlier question being written anew; the draft of the chat waits meanwhile. */
  const editing = ref<Edited | null>(null)
  /** Why the last message was not sent, and the file that is about. */
  const problem = ref('')
  const problemFile = ref('')
  /** The answer being written, in any chat. */
  const turn = ref<{ chatId: string; messageId: string } | null>(null)
  /** Sent once the running answer is done. */
  const queued = ref<(ChatDraft & { chatId: string; /** Where it goes when it is taken back. */ key: string; page: string }) | null>(null)
  /** An answer came while the panel was closed. */
  const unread = ref(false)
  /** Chats in which an agent reported something the person has not seen, newest first. */
  const news = ref<ChatNews[]>([])
  /** When the last suggestions were told of, for the list to be read again. */
  const suggestionsAt = ref('')
  /** All of them are on screen, as read since this news of them; '' when they are not. */
  const suggestionsRead = ref('')
  /** News up to this moment were waved away: a dot is enough for them. */
  const hushed = ref(0)
  /** News to tell of in words. */
  const tidings = computed(() => news.value.filter(n => Date.parse(n.news_at) > hushed.value && !(visible.value && view.value === 'chat' && n.id === shownId.value)))
  function hush() { hushed.value = Math.max(hushed.value, ...news.value.map(n => Date.parse(n.news_at))) }
  /** How many works given in chats are not done yet: news may come. */
  const awaited = ref(0)
  /** The person reads the end of the chat on screen: what comes is seen as it comes. */
  const atEnd = ref(true)
  /** Rises when they came for news: the panel goes to it, wherever they were reading. */
  const called = ref(0)
  let calling = ''
  /** Whom the person can tag; null until asked for. */
  const agents = ref<ChatAgent[] | null>(null)
  /** Where a new chat begins, when it is a thread of a customer's conversation. */
  const place = ref<ChatPlace | null>(null)
  /** A moment the mascot reacts to. */
  const pulse = ref<{ mood: Mood; at: number } | null>(null)

  const base = computed(() => `/tenants/${encodeURIComponent(tenantId.value)}/app-chat`)
  const busy = computed(() => turn.value !== null)
  /** The id of the chat on screen, '' for a new one. */
  const shownId = computed(() => chat.value?.id ?? '')
  const running = computed(() => turn.value?.chatId === shownId.value)
  /** What waits for its turn in the chat on screen. */
  const waiting = computed(() => (queued.value?.chatId === shownId.value ? queued.value : null))
  /** Where the draft of a chat lies. A new one has no id yet: beside a customer's conversation it is of that conversation, so nothing written about one customer turns up at another. */
  const draftKey = (chatId: string) => chatId || (place.value ? `new:${place.value.conversation_id}` : '')
  const draft = computed({
    get: () => drafts.value[draftKey(shownId.value)]?.text ?? '',
    set: text => { setDraft(draftKey(shownId.value), { text }) },
  })
  const setDraft = (key: string, change: Partial<ChatDraft>) => {
    drafts.value = { ...drafts.value, [key]: { ...EMPTY, ...drafts.value[key], ...change } }
  }
  /** What is being written: the question written anew, else the draft of the chat on screen. */
  const writing = computed<ChatDraft & { keep?: ChatFile[] }>(() => editing.value ?? drafts.value[draftKey(shownId.value)] ?? EMPTY)
  function write(change: Partial<ChatDraft & { keep: ChatFile[] }>) {
    if (editing.value) editing.value = { ...editing.value, ...change }
    else setDraft(draftKey(shownId.value), change)
  }
  // ---------- Words that come later: spoken ones (stores/voice.ts) ----------
  const held = new Set<HeldPlace>()
  function holdPlace(): HeldPlace {
    const now = { visit, key: draftKey(shownId.value), edited: editing.value?.id ?? '' }
    held.add(now)
    return now
  }
  const letGo = (at: HeldPlace) => { held.delete(at) }
  /** It is what is being written on screen now. */
  const isHere = (at: HeldPlace) => at.visit === visit && at.key === draftKey(shownId.value) && at.edited === (editing.value?.id ?? '')
  /** Writes words after what is written there; nowhere once the chats are somebody else's. */
  function fill(at: HeldPlace, words: string) {
    if (at.visit !== visit) return
    const after = (text: string) => [text.trimEnd(), words].filter(Boolean).join(' ')
    if (at.edited && isHere(at)) editing.value = { ...editing.value!, text: after(editing.value!.text), heard: true }
    else setDraft(at.key, { text: after(drafts.value[at.key]?.text ?? ''), heard: true })
  }
  /** What a recording says. */
  const hear = async (wav: ArrayBuffer, signal: AbortSignal) =>
    (await api.post<{ text: string }>(`${base.value}/voice`, wav, { headers: { 'Content-Type': 'audio/wav' }, signal, timeout: 60000 })).data.text

  /** There is something new to look at, in any chat. */
  const alert = computed(() => unread.value || news.value.length > 0)

  let following: AbortController | null = null
  /** The message on its way: Stop ends it while its files go up, or the answer as soon as it has an id. */
  let sending: { cancel: AbortController; sent: boolean; stopped: boolean } | null = null
  /** Rises when the company or the person changes: what was asked before then is dropped. */
  let visit = 0
  /** Rises when another chat comes on screen, or a new one. */
  let page = 0
  /** Rises with each reading of a chat and each message sent: an older reading that comes late is dropped. */
  let reading = 0
  let readAgain = 0

  const memoryKey = () => `cqa_app_chat:${userId.value}:${tenantId.value}`
  const remembered = () => (keeps && readJsonStorage<Remembered>(memoryKey())) || {}
  function remember(change: Remembered) {
    if (keeps && tenantId.value && userId.value) writeJsonStorage(memoryKey(), { ...remembered(), ...change })
  }
  const feel = (mood: Mood) => { pulse.value = { mood, at: Date.now() } }

  /** The layout says whose chat it is; '' when nobody's. */
  function enter(tenant: string, user: string, mayOpen: boolean) {
    if (tenant === tenantId.value && user === userId.value) return
    visit++
    following?.abort()
    following = null
    sending?.cancel.abort()
    sending = null
    tenantId.value = tenant
    userId.value = user
    view.value = 'chat'
    abilities.value = null
    drafts.value = {}
    queued.value = null
    turn.value = null
    unread.value = false
    news.value = []
    awaited.value = 0
    hushed.value = 0
    agents.value = null
    pulse.value = null
    clear()
    const saved = tenant && user ? remembered() : {}
    plain.value = saved.plain === true
    isOpen.value = saved.open === true && mayOpen
    if (saved.chat) void openChat(saved.chat)
    if (isOpen.value) void loadAbilities()
  }

  function clear() {
    page++
    reading++
    clearTimeout(readAgain)
    // Threads run side by side: one that is left goes on by itself, and is followed again when it is read.
    if (!keeps && turn.value?.messageId) {
      following?.abort()
      following = null
      endTurn()
    }
    editing.value = null
    if (turn.value?.chatId === '') turn.value = { ...turn.value, chatId: NAMELESS }
    if (queued.value?.chatId === '') queued.value = { ...queued.value, chatId: NAMELESS }
    chat.value = null
    messages.value = []
    actions.value = []
    loading.value = loadFailed.value = false
    problem.value = problemFile.value = ''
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

  function openChat(id: string) {
    view.value = 'chat'
    problem.value = ''
    calling = news.value.some(n => n.id === id) ? id : ''
    return read(id)
  }

  /** Brings a chat on screen as the server has it; what the person is looking at otherwise stays. */
  async function read(id: string) {
    loadFailed.value = false
    if (chat.value?.id !== id) {
      clear()
      chat.value = { id, title: '', created_at: '', updated_at: '' }
    }
    loading.value = messages.value.length === 0
    clearTimeout(readAgain)
    const now = ++reading
    let again = true
    try {
      const { data } = await api.get<{ chat: Chat; messages: ChatMessage[]; actions: ChatAction[] }>(`${base.value}/chats/${encodeURIComponent(id)}`)
      if (now !== reading) return
      chat.value = data.chat
      actions.value = data.actions ?? []
      remember({ chat: id })
      const saved = data.messages ?? []
      const asking = turn.value?.chatId === id ? turn.value : null
      const answer = asking && saved.find(m => m.id === asking.messageId)
      // Read before the message that is on its way: what is on screen is newer.
      if (asking && !answer && messages.value.length) return
      messages.value = saved
      loading.value = false
      if (calling === id) {
        calling = ''
        atEnd.value = true
        called.value++
      }
      const last = messages.value.find(m => m.status === 'running')
      if (last) {
        // From its first step: what was read has none of them yet.
        following?.abort()
        following = null
        void follow(id, last.id)
      } else if (answer) {
        following?.abort()
        following = null
        settle(id, answer)
      }
    } catch (error) {
      if (now !== reading) return
      const code = chatErrorCode(error)
      again = code === 'offline'
      if (code === 'not_found') newChat()
      // What is on screen already is worth more than a line about the network, unless it waits for an answer nobody follows.
      else loadFailed.value = !messages.value.length || (!turn.value && messages.value.some(m => m.status === 'running'))
    } finally {
      if (now === reading) {
        loading.value = false
        if (again) lookAgain()
      }
    }
  }
  /** A card is being carried out and nobody here hears of its outcome (a reload, a lost answer, another window): the chat is read again soon. */
  function lookAgain() {
    clearTimeout(readAgain)
    const id = chat.value?.id
    if (id && actions.value.some(a => a.status === 'executing')) readAgain = window.setTimeout(() => { void read(id) }, 4000)
  }

  async function rename(id: string, title: string) {
    await api.patch(`${base.value}/chats/${encodeURIComponent(id)}`, { title })
    if (chat.value?.id === id) chat.value = { ...chat.value, title }
  }

  async function remove(id: string) {
    // A stopped answer takes a moment to end, and one just asked for has no id to stop yet.
    for (let tries = 1; ; tries++) {
      if (turn.value?.chatId === id) await stop()
      try {
        await api.delete(`${base.value}/chats/${encodeURIComponent(id)}`)
        break
      } catch (error) {
        if (tries === 5 || chatErrorCode(error) !== 'turn_running') throw error
        await wait(300 * tries)
      }
    }
    const { [id]: _, ...others } = drafts.value
    drafts.value = others
    news.value = news.value.filter(n => n.id !== id)
    if (chat.value?.id !== id) return
    clear()
    remember({ chat: '' })
  }

  /**
   * Sends a message to the chat on screen, or to the one it `waited` in, which
   * may be another by now. While an answer is being written it waits for its
   * turn. `replaces` is an earlier message, asked again: it and what followed
   * it go, but for the reports of agents; `keep` are those of its files that
   * stay with it, all of them when it is left out. `suggestion` is what a new
   * chat is to do (startSuggestion).
   */
  async function send(text: string, from = '', replaces = '', waited = '', { files = [], mentions = [], keep, suggestion = '' }: Partial<Along> & { keep?: ChatFile[]; suggestion?: string } = {}): Promise<boolean> {
    text = text.trim()
    const chatId = waited || shownId.value
    const key = draftKey(chatId)
    const ready = !loading.value && !loadFailed.value
    const onScreen = ready && chatId === shownId.value
    const now = visit, mine = page
    const before = messages.value
    const here = () => now === visit && onScreen && mine === page
    const asked = before.find(m => m.id === replaces)
    const kept = keep ?? asked?.files ?? []
    if (!text && !files.length && !kept.length || !tenantId.value) return false
    // Someone tagged whose name is no longer in the text is not meant.
    mentions = taggedIn(text, mentions)
    const written: ChatDraft = { text, files, mentions }
    // What was written is not lost when it cannot be sent. A question asked again as it was is still there.
    const giveBack = () => {
      if (suggestion) return // it still stands among the suggestions
      if (!replaces) addDraft(key, written)
      else if (asked?.text === text && !files.length && kept.length === (asked.files?.length ?? 0)) return
      else if (asked && here()) editing.value ??= { id: replaces, page: from, ...written, keep: kept }
      else addDraft(key, written)
    }
    if (!ready && !waited) { giveBack(); return false }
    if (busy.value) {
      if (replaces || turn.value!.chatId !== chatId) { problem.value = 'turn_running'; giveBack(); return false }
      const all = queued.value ? join(queued.value, written) : written
      if (all.files.length > ATTACH_MAX_FILES) { problem.value = 'too_many_files'; giveBack(); return false }
      queued.value = { chatId, key, ...all, page: from }
      return true
    }
    const cut = replaces ? before.findIndex(m => m.id === replaces) : before.length
    const stay = before.filter((m, i) => i < cut || m.role === 'report')
    if (onScreen) {
      reading++
      problem.value = problemFile.value = ''
      const at = new Date().toISOString()
      const pending = (role: ChatMessage['role'], status: ChatMessage['status'], more: Partial<ChatMessage>): ChatMessage =>
        ({ id: `sending-${role}`, chat_id: chatId, role, status, text: '', created_at: at, ...more })
      messages.value = [...stay, pending('user', 'done', { text, page: from, mentions, files: [...kept, ...files.map(f => ({ id: '', name: f.name, size: f.size }))] }), pending('assistant', 'running', {})]
    }
    turn.value = { chatId, messageId: '' }
    const own = turn.value
    const way = sending = { cancel: new AbortController(), sent: !files.length, stopped: false }
    try {
      const ask = {
        chat_id: chatId, replace: replaces, text, page: from,
        ...(!chatId && place.value ? place.value : {}),
        ...(!chatId && suggestion ? { suggestion_id: suggestion } : {}),
        ...(mentions.length ? { mentions: mentions.map(m => m.id) } : {}),
        ...(keep && asked?.files?.length ? { keep_files: keep.map(f => f.id) } : {}),
      }
      const { data } = await api.post<{ chat: Chat; question: ChatMessage; answer: ChatMessage }>(`${base.value}/messages`, ...(files.length
        ? [await formWithFiles('message', ask, files), {
            headers: { 'Content-Type': 'multipart/form-data' }, signal: way.cancel.signal,
            onUploadProgress: ({ progress }: { progress?: number }) => { way.sent = progress === 1 },
          }] as const
        : [ask] as const))
      if (now !== visit) return true
      const { id } = data.chat
      if (queued.value) queued.value = { ...queued.value, chatId: id, key: id }
      if (here()) {
        // What was written meanwhile belongs to the chat that now has an id.
        if (!chatId && drafts.value[key]) drafts.value = { ...drafts.value, [key]: EMPTY, [id]: drafts.value[key]! }
        if (!chatId) for (const at of held) if (at.key === key) at.key = id
        chat.value = data.chat
        messages.value = [...stay, data.question, data.answer]
        // What was done already stands under the new answer, as on the server.
        const undone = ['pending', 'dismissed', 'expired']
        actions.value = actions.value.flatMap(a => (stay.some(m => m.id === a.message_id) ? [a] : undone.includes(a.status) ? [] : [{ ...a, message_id: data.answer.id }]))
        remember({ chat: id })
        if (!chatId) void awaitName(data.chat)
      }
      if (!keeps && !here() && !way.stopped) endTurn()
      else void follow(id, data.answer.id)
      if (way.stopped) void stop()
      // The person came back to it while the message was on its way.
      if (!here() && chat.value?.id === id) void read(id)
      return true
    } catch (error) {
      if (now !== visit) return false
      const code = chatErrorCode(error)
      // It may have arrived all the same: the server knows, or the chat as it was read meanwhile.
      let answer: ChatMessage | undefined
      if (chatId && ['offline', 'turn_running'].includes(code)) {
        const saved = await api.get<{ messages: ChatMessage[] | null }>(`${base.value}/chats/${encodeURIComponent(chatId)}`)
          .then(({ data }) => data.messages ?? [], () => (!here() && chat.value?.id === chatId ? messages.value : []))
        if (now !== visit) return false
        answer = saved.find((m, i) => m.role === 'assistant' && saved[i - 1]?.text === text &&
          (onScreen ? !before.some(old => old.id === m.id) : i === saved.length - 1))
      }
      // Coming back to a chat meanwhile, the person may be following an answer there already: this one or another.
      const free = turn.value === own
      if (answer) {
        if (free) {
          void follow(chatId, answer.id)
          if (chat.value?.id === chatId) void read(chatId)
        }
        return true
      }
      if (free) endTurn()
      if (here()) {
        if (free) messages.value = before
        const [key, { name = '' }] = giveTaskError(error)
        problem.value = code === 'cancelled' ? '' : key === 'at_file_err_count' ? 'too_many_files' : key.startsWith('at_file_err_') ? key : code
        problemFile.value = name
      }
      giveBack()
      // The answer the other window waits for.
      if (code === 'turn_running' && chat.value?.id === chatId) void read(chatId)
      return false
    } finally {
      if (sending === way) sending = null
    }
  }
  /** Opens a new chat that does a suggestion (stores/workSuggestions). False when it was not sent. */
  async function startSuggestion(id: string, text: string): Promise<boolean> {
    if (busy.value) return false
    newChat()
    open()
    return send(text, '', '', '', { suggestion: id })
  }
  /** Takes back what waits for its turn, to write on. */
  function unqueue() {
    const left = queued.value
    queued.value = null
    if (left) addDraft(left.key, left)
  }
  /** One thing written after another. */
  const join = (a: ChatDraft, b: ChatDraft): ChatDraft => ({
    text: [a.text, b.text].filter(Boolean).join('\n'),
    files: [...a.files, ...b.files.filter(f => !a.files.some(old => sameFile(old, f)))],
    mentions: [...a.mentions, ...b.mentions.filter(m => !a.mentions.some(old => old.id === m.id))],
  })
  /** Puts something before what is being written in a chat. */
  const addDraft = (key: string, { text, files, mentions }: ChatDraft) => { setDraft(key, join({ text, files, mentions }, drafts.value[key] ?? EMPTY)) }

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
          if (name === 'chart') setChart(messageId, data as { index: number; chart: Chart })
          // The stream tells everything again when it is joined again; the card on screen may be further.
          // One that no longer waits was taken back for a newer card.
          if (name === 'action' && chat.value?.id === chatId && ((data as ChatAction).status !== 'pending' || !actions.value.some(a => a.id === (data as ChatAction).id))) setAction(data as ChatAction)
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
      if (chat.value?.id === chatId) void read(chatId)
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
  /** By its number: a stream joined again tells of it again. */
  function setChart(messageId: string, { index, chart }: { index: number; chart: Chart }) {
    messages.value = messages.value.map(m => {
      if (m.id !== messageId) return m
      const charts = [...(m.charts ?? [])]
      charts[index] = chart
      return { ...m, charts }
    })
  }
  /** A new chat gets its name a moment after its first message, before or after the answer. Until then the server is asked, for as long as naming can take. */
  async function awaitName({ id, title: was }: Chat) {
    const unnamed = () => chat.value?.id === id && chat.value.title === was
    const now = visit
    for (const pause of [2000, 3000, 5000, 11_000]) {
      await wait(pause)
      if (now !== visit) return
      // Another chat is on screen, or this one is loading again: the person may come back to it.
      if (chat.value?.id !== id || !chat.value.title) continue
      if (!unnamed()) return
      const named = await api.get<{ chat?: Chat }>(`${base.value}/chats/${encodeURIComponent(id)}`).then(({ data }) => data.chat?.title, () => '')
      if (named && unnamed()) chat.value = { ...chat.value!, title: named }
    }
  }
  function setAction(action: ChatAction) {
    const known = actions.value.some(a => a.id === action.id)
    actions.value = known ? actions.value.map(a => (a.id === action.id ? action : a)) : [...actions.value, action]
  }

  /** The answer as it was saved. */
  function settle(chatId: string, message: ChatMessage) {
    if (turn.value?.messageId !== message.id) return
    if (chat.value?.id === chatId) messages.value = messages.value.map(m => (m.id === message.id ? message : m))
    if (!visible.value) unread.value = true
    if (message.status === 'failed') feel('sad')
    else if (message.status === 'done') feel('happy')
    // After a failure or a stop the person decides again.
    const next = message.status === 'done' && queued.value?.chatId !== NAMELESS ? queued.value : null
    if (next) queued.value = null
    endTurn()
    if (next) void send(next.text, next.page, '', next.chatId, next)
  }
  function endTurn() {
    turn.value = null
    const left = queued.value
    queued.value = null
    if (left) addDraft(left.key, left)
  }

  async function stop() {
    const id = turn.value?.messageId
    if (!id) {
      if (!sending) return
      sending.stopped = true
      // Once the server has it all, it answers in a moment with the id to stop.
      if (!sending.sent) sending.cancel.abort()
      return
    }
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
      // What has news of its own later: an agent's work, a message that is scheduled.
      if (['my_assistant_work', 'give_agent_work'].includes(data.action.tool) || data.action.card.action === 'message_send') void checkNews()
      return ''
    } catch (error) {
      if (now !== visit) return ''
      const saved = axios.isAxiosError(error) ? (error.response?.data as { action?: ChatAction } | undefined)?.action : undefined
      const code = chatErrorCode(error)
      // No answer: it may have been done. The server knows.
      if (saved) show(saved)
      else if (shown && chat.value) {
        show(shown)
        void read(chat.value.id)
      }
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
    lookAgain()
  }

  /** Asks which chats have news, and brings what is new in the chat on screen. */
  async function checkNews() {
    if (!tenantId.value) return
    const now = visit
    try {
      const { data } = await api.get<{ chats?: ChatNews[] | null; waiting?: number }>(`${base.value}/news`)
      if (now !== visit) return
      news.value = data.chats ?? []
      suggestionsAt.value = news.value.find(n => n.kind === 'suggestions')?.news_at ?? suggestionsAt.value
      awaited.value = data.waiting ?? 0
      brought = ''
      // A question that was answered elsewhere waits no more: its report says so once read again.
      const id = shownId.value
      if (!await lookAtNews() && id && looksAt(id) && messages.value.some(m => m.report?.open)) await read(id)
    } catch { /* Asked again soon. */ }
  }
  /** The news the chat was last read for. */
  let brought = ''
  /** The person has this chat before them, and no answer is on its way. */
  const looksAt = (id: string) => shownId.value === id && visible.value && view.value === 'chat' && !document.hidden && !running.value && !loading.value
  /** News of the chat the person looks at is shown to them, then it is none any more. True when it read the chat for that. */
  async function lookAtNews(): Promise<boolean> {
    // That there are new suggestions is told in a chat; who reads the suggestions themselves knows.
    if (suggestionsRead.value && visible.value && !document.hidden) news.value.filter(n => n.kind === 'suggestions' && n.news_at === suggestionsRead.value).forEach(seen)
    const item = news.value.find(n => n.id === shownId.value)
    if (!item || !looksAt(item.id)) return false
    if (!messages.value.some(m => m.role === 'report' && Date.parse(m.created_at) >= Date.parse(item.news_at))) {
      if (brought === item.id + item.news_at) return false
      brought = item.id + item.news_at
      await read(item.id)
      return true
    }
    // It came below what they are reading.
    if (!atEnd.value) return false
    await seen(item)
    return false
  }
  async function seen(item: ChatNews) {
    news.value = news.value.filter(n => n !== item)
    await api.post(`${base.value}/chats/${encodeURIComponent(item.id)}/seen`, { until: item.news_at }).catch(() => { /* The next look at the news brings it back. */ })
  }
  /** Goes to what the news are about. */
  async function openNews(id: string) {
    if (news.value.find(n => n.id === id)?.kind === 'suggestions') view.value = 'suggestions'
    else await openChat(id)
  }

  /** Reads whom the person can tag. */
  async function loadAgents() {
    const now = visit
    try {
      const { data } = await api.get<{ agents?: ChatAgent[] | null }>(`${base.value}/agents`)
      if (now === visit) agents.value = data.agents ?? []
    } catch { /* Asked again with the next "@". */ }
  }

  async function findChats(query: string, before = ''): Promise<{ chats: Chat[]; more: boolean }> {
    const { data } = await api.get<{ chats: Chat[] | null; more: boolean }>(`${base.value}/chats`, { params: { q: query || undefined, before: before || undefined } })
    return { chats: data.chats ?? [], more: data.more }
  }

  // The person's own Telegram bot.
  const telegramStatus = async () => (await api.get<TelegramStatus>(`${base.value}/telegram`)).data
  const connectTelegram = async (token: string) => (await api.post<TelegramStatus>(`${base.value}/telegram`, { token })).data
  const renewTelegram = async () => (await api.post<TelegramStatus>(`${base.value}/telegram/pair`)).data
  const disconnectTelegram = async () => (await api.delete<TelegramStatus>(`${base.value}/telegram`)).data

  return {
    tenantId, userId, isOpen, visible, view, width, plain, abilities, chat, messages, actions, loading, loadFailed, draft, editing, writing, problem, problemFile, turn, queued, waiting,
    unread, news, suggestionsAt, suggestionsRead, tidings, awaited, alert, atEnd, called, agents, place, pulse, busy, running,
    enter, open, close, write, checkNews, lookAtNews, openNews, hush, loadAgents, holdPlace, letGo, isHere, fill, hear, unqueue, setWidth, setPlain, firstGreeting, loadAbilities, newChat, openChat, rename, remove, send, startSuggestion, stop, confirm, dismiss, findChats, feel,
    telegramStatus, connectTelegram, renewTelegram, disconnectTelegram,
  }
}

/**
 * The in-app chat of the signed-in person in the open company. The panel, the
 * mascot and the side menu read it; the answer goes on when the panel is closed.
 */
export const useAppChatStore = defineStore('appChat', chatSetup(true))
/** The thread open beside a customer's conversation (components/messages): the same chat, in a place of its own. */
export const useThreadChatStore = defineStore('threadChat', chatSetup(false))
/** What the two have in common: all but what Pinia adds under a name of its own. */
export type AppChatStore = Omit<ReturnType<typeof useAppChatStore>, `$${string}`>

/** What shows a thread provides its chat; everything else belongs to the in-app chat. */
export const CHAT_HERE: InjectionKey<AppChatStore> = Symbol('chat')
/** The chat the calling component is a part of. */
export const useChatHere = (): AppChatStore => inject(CHAT_HERE, null) ?? useAppChatStore()
