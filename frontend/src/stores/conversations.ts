import { defineStore } from 'pinia'
import { computed, ref, shallowRef } from 'vue'
import axios from 'axios'
import api from '../api'
import { formWithFiles, UnreadableFile } from '../components/agent-tasks/giveTask'
import type { ChatMention } from '../components/app-chat/types'
import type { ZaloAccount } from '../utils/channel'
import type { MessageMention } from '../utils/mentions'

/** The last words of a conversation, as its row in the list says them: `words` where a message of Zalo's own says more than `text`. */
export interface LastMessage { sender_type: string; sender_name: string; text: string; content_type: string; words?: string }

export interface Conversation {
  id: string
  channel_id: string
  channel_name: string
  channel_type: string
  customer_name: string
  last_message_at: string | null
  message_count: number
  thread_type?: string
  /** Of a Zalo group. */
  group_kind?: GroupKind
  account_external_id?: string
  owner_user_id?: string
  owner_name?: string
  owner_email?: string
  /** Whose Zalo it is on, and the name of the colleague whose it is. */
  account?: ZaloAccount
  account_owner?: string
  created_at: string
  last_message?: LastMessage | null
  unread_count?: number
  /** The person's own threads beside it, by what they are at. */
  threads?: { total: number; working: number; waiting: number }
}

export interface Message {
  id: string
  sender_type: string
  sender_name: string
  sender_avatar_url?: string
  /** Tells the senders apart; only there when their channel can give a photo (see useSenderPhotos). */
  sender_key?: string
  content: string
  content_type: string
  attachments: string
  sent_at: string
  mentions?: MessageMention[]
  /** The message it answers; `id` is empty when that one is not kept here. */
  quote?: {
    id: string
    sender_name: string
    text: string
    /** What that message carried; `preview` is a picture of it. */
    file?: { kind: 'image' | 'video' | 'file'; name?: string; preview?: string }
  } | null
  /** The member of staff who wrote it here, in the name of the account. */
  sent_by?: { id: string; name: string } | null
  /** Given by the page that sent it: its bubble stays the same one from the first moment on. */
  client_id?: string
  /** On its way to the customer still (see OutgoingMessage). */
  status?: SendStatus
}

/** 'scheduled': it goes out by itself at `send_at`. */
export type SendStatus = 'queued' | 'sending' | 'failed' | 'unknown' | 'scheduled'
/** Written here and not yet a message of the conversation. */
export interface OutgoingMessage {
  id: string
  client_id: string
  text: string
  content_type: string
  attachments: { type: string; name: string; size: number; url?: string }[]
  status: SendStatus
  /** A code: why it did not go out. */
  error?: string
  created_at: string
  sent_by?: { id: string; name: string } | null
  /** The time someone chose for it, on the company's clock. */
  send_at?: string
  /** Only here so far: the server has not said that it has it. */
  local?: boolean
}

/** What can be sent to this customer, by the word of the server. */
export interface SendRules {
  allowed: boolean
  /** A code: why nothing can be sent. */
  reason: string
  max_text: number
  max_files: number
  max_file_mb: number
  /** For all files of one press of Send. */
  max_total_mb: number
  /** The kinds of files it takes, by extension: ".jpg". */
  accept: string[]
  /** The account the customer sees. */
  sender_name: string
  account?: ZaloAccount
  account_owner?: string
}

/** Another Zalo the person can write with to the same group: a conversation of its own. */
export interface OtherAccount { conversation_id: string; channel_id: string; sender_name: string; account: ZaloAccount }

export type WorkState = 'answering' | 'working' | 'waiting' | 'done' | 'failed' | 'idle'
/** A chat with an agent that stands beside a conversation. */
export interface WorkThread {
  id: string
  title: string
  anchor_message_id: string
  agent_names: string[]
  state: WorkState
  last_text: string
  updated_at: string
  /** It has something its owner has not seen. */
  news: boolean
  /** When words from it last went to the customer. */
  sent_at?: string | null
  owner?: { id: string; name: string } | null
  mine: boolean
}

/** What is being written to a customer, kept while other conversations are read. */
export interface ReplyDraft {
  text: string
  files: File[]
  mentions: ChatMention[]
  /** Meant for an agent: the customer will not see it. */
  internal: boolean
  /** The message the work is about; empty for the newest one of the customer. */
  anchor: string
  /** The thread the words came from. */
  thread: string
}
export const NO_REPLY: Readonly<ReplyDraft> = { text: '', files: [], mentions: [], internal: false, anchor: '', thread: '' }

/** One conversation as far as it was read: a stretch of its messages without gaps. */
interface OpenConversation {
  id: string
  conversation: { id: string; channel_id?: string; customer_name: string; message_count: number; thread_type?: string } | null
  messages: Message[]
  send: SendRules | null
  hasBefore: boolean
  hasAfter: boolean
}

export type InboxView = 'all' | 'unread' | 'waiting'
/** The kinds of Zalo groups, by what CRM says of them. */
export const GROUP_KINDS = ['internal', 'crm', 'other'] as const
export type GroupKind = typeof GROUP_KINDS[number]
type Query = Record<string, string | number>

const ROWS = 30
const PAGE = 50
/** How many conversations stay as they were read, to be there at once when the person comes back. */
const KEPT = 12

/** The code the API answered an error with; 'offline' when it was not the API that spoke: what was asked for may have been done. */
export function inboxErrorCode(error: unknown): string {
  if (error instanceof UnreadableFile) return 'file_unreadable'
  if (!axios.isAxiosError(error) || !error.response) return 'offline'
  const { error: code, reason } = (error.response.data ?? {}) as { error?: unknown; reason?: unknown }
  if (code === 'cannot_send' && typeof reason === 'string' && reason) return reason
  if (typeof code === 'string' && code) return code
  // The web server in front spoke: too much at once.
  if (error.response.status === 413) return 'file_too_large'
  return error.response.status >= 502 ? 'offline' : 'rejected'
}

/** The list of conversations, the one that is open, and what is sent from it. */
export const useConversationStore = defineStore('conversations', () => {
  // ---------- The list ----------
  const conversations = ref<Conversation[]>([])
  const total = ref(0)
  const counts = ref({ unread: 0, waiting: 0 })
  /** The person has a Zalo of their own here, whose chats can be shown alone. */
  const ownZalo = ref(false)
  /** How many of each kind of group hold something unread; null when there are no groups. */
  const groupUnread = ref<Record<GroupKind, number> | null>(null)
  /** Where the next rows begin; '' when all are there. */
  const cursor = ref('')
  let listAsk = 0
  /** Rises with each request and each answer to a message sent: tells what a slow reading cannot know of. */
  let tick = 0
  /** When the person read a conversation. */
  const seenAt = new Map<string, number>()
  /** The rows of an answer. One that was asked for before the person read a conversation does not know that yet. */
  function rowsOf(data: { data?: Conversation[] | null; counts?: { unread: number; waiting: number }; own_zalo?: boolean; group_unread?: Record<GroupKind, number> }, asked: number): Conversation[] {
    if (data.own_zalo !== undefined) ownZalo.value = data.own_zalo
    const late = (c: Conversation) => !!c.unread_count && (seenAt.get(c.id) ?? 0) > asked
    const rows = data.data ?? []
    // Only the top of a list tells it, and says nothing when there are none.
    if (data.counts) groupUnread.value = data.group_unread ?? null
    if (data.counts) counts.value = { ...data.counts, unread: Math.max(0, data.counts.unread - rows.filter(late).length) }
    return rows.map(c => (late(c) ? { ...c, unread_count: 0 } : c))
  }

  async function fetchConversations(tenantId: string, params: Query = {}) {
    const ask = ++listAsk, asked = ++tick
    const { data } = await api.get(`/tenants/${tenantId}/conversations`, { params: { per_page: ROWS, ...params } })
    if (ask !== listAsk) return
    conversations.value = rowsOf(data, asked)
    total.value = data.total ?? 0
    cursor.value = data.next_cursor ?? ''
  }
  async function fetchMoreConversations(tenantId: string, params: Query = {}) {
    if (!cursor.value) return
    const ask = listAsk
    const { data } = await api.get(`/tenants/${tenantId}/conversations`, { params: { per_page: ROWS, ...params, cursor: cursor.value } })
    if (ask !== listAsk) return
    const there = new Set(conversations.value.map(c => c.id))
    conversations.value = [...conversations.value, ...(data.data as Conversation[] ?? []).filter(c => !there.has(c.id))]
    cursor.value = data.next_cursor ?? ''
  }
  /** Reads the top of the list again. What was loaded further down stays below it, and `keep` stays although it left this view. */
  async function refreshConversations(tenantId: string, params: Query = {}, keep = '') {
    const ask = listAsk, asked = ++tick
    const { data } = await api.get(`/tenants/${tenantId}/conversations`, { params: { per_page: ROWS, ...params } })
    if (ask !== listAsk) return
    const top = rowsOf(data, asked)
    const fresh = new Set(top.map(c => c.id))
    const oldest = top.at(-1)?.last_message_at ?? ''
    const left = conversations.value.filter(c => !fresh.has(c.id))
    const below = data.next_cursor ? left.filter(c => (c.last_message_at ?? '') <= oldest) : []
    const stays = left.find(c => c.id === keep && !below.includes(c))
    if (!below.length) cursor.value = data.next_cursor ?? ''
    conversations.value = stays ? [...top, stays, ...below].sort((a, b) => (b.last_message_at ?? '').localeCompare(a.last_message_at ?? '')) : [...top, ...below]
    total.value = data.total ?? 0
  }
  function changeRow(id: string, change: Partial<Conversation>) {
    conversations.value = conversations.value.map(c => (c.id === id ? { ...c, ...change } : c))
    if (linked.value?.id === id) linked.value = { ...linked.value, ...change }
  }
  /** The row of a conversation that a link led to, which the list may not hold. */
  const linked = ref<Conversation | null>(null)
  let linkedAsk = 0
  async function fetchLinked(tenantId: string, id: string) {
    const ask = ++linkedAsk, asked = ++tick
    const { data } = await api.get(`/tenants/${tenantId}/conversations`, { params: { conversation_id: id, per_page: 1 } })
    if (ask === linkedAsk) linked.value = rowsOf({ data: data.data }, asked).find(c => c.id === id) ?? null
  }

  // ---------- The open conversation ----------
  const open = shallowRef<OpenConversation | null>(null)
  const messages = computed(() => open.value?.messages ?? [])
  /** What was written here and is no message yet, by conversation: it stays until it arrived, or the person drops it. */
  const unsent = ref<Record<string, OutgoingMessage[]>>({})
  const written = computed(() => unsent.value[open.value?.id ?? ''] ?? [])
  const outgoing = computed(() => written.value.filter(o => o.status !== 'scheduled'))
  /** What waits for its time, the next one first. */
  const scheduled = computed(() => written.value.filter(o => o.status === 'scheduled').sort((a, b) => Date.parse(a.send_at ?? '') - Date.parse(b.send_at ?? '')))
  const send = computed(() => open.value?.send ?? null)
  const hasBefore = computed(() => open.value?.hasBefore ?? false)
  const hasAfter = computed(() => open.value?.hasAfter ?? false)
  const currentConversation = computed(() => open.value?.conversation ?? null)
  /** As they were read last, the newest one last. */
  const kept = new Map<string, OpenConversation>()
  /** The newest reading that is on screen, by conversation. */
  const readAt = new Map<string, number>()
  /** What was sent from here, by its id: the files to send again what never arrived, and when it was last heard of. */
  const sent = new Map<string, { files: File[]; thread: string; at: number }>()
  /** Being sent in this moment: no reading knows more about it. */
  const going = new Set<string>()
  const heardAt = (clientId: string) => (going.has(clientId) ? Infinity : sent.get(clientId)?.at ?? 0)
  /** The rules of a channel are the same for all of its conversations, or nearly: they stand until the server has spoken. */
  const rules = new Map<string, SendRules>()

  const path = (tenantId: string, id: string) => `/tenants/${tenantId}/conversations/${id}`

  function put(next: OpenConversation) {
    if (open.value?.id === next.id) open.value = next
    kept.delete(next.id)
    // Only the end of a conversation is kept: what comes back is its newest messages.
    if (!next.hasAfter) kept.set(next.id, next)
    if (kept.size > KEPT) kept.delete(kept.keys().next().value!)
  }
  const known = (id: string) => (open.value?.id === id ? open.value : kept.get(id))

  /** It arrived, or was dropped: its files and pictures are not needed any more. */
  function forget(gone: OutgoingMessage[]) {
    for (const { client_id: id, attachments } of gone) {
      sent.delete(id)
      for (const { url } of attachments) if (url?.startsWith('blob:')) URL.revokeObjectURL(url)
    }
  }
  function putUnsent(id: string, next: OutgoingMessage[]) {
    const { [id]: before = [], ...others } = unsent.value
    unsent.value = next.length ? { ...others, [id]: next } : others
    const left = new Set(next.map(o => o.client_id))
    forget(before.filter(o => !left.has(o.client_id)))
  }
  /** What is on its way: the server's word (none, when it read another stretch), and what it has not heard of or did not know when it was asked. */
  function settle(id: string, { messages, outgoing: told, has_before: more }: { messages?: Message[] | null; outgoing?: OutgoingMessage[] | null; has_before?: boolean }, asked: number) {
    const saved = messages ?? []
    const before = unsent.value[id] ?? []
    if (!before.length && !told?.length) return
    const newer = new Set(before.map(o => o.client_id).filter(clientId => heardAt(clientId) > asked && !saved.some(m => m.client_id === clientId)))
    const theirs = (told ?? []).filter(o => !newer.has(o.client_id))
    const there = new Set([...theirs, ...saved].map(m => m.client_id).filter(Boolean))
    // Nobody knew whether it had arrived. Read after that, the server has not heard of it; unless so much was written since that it may lie further up.
    const missed = (o: OutgoingMessage) => told && o.local && o.status === 'unknown' && !newer.has(o.client_id) && !(more && Date.parse(saved[0]?.sent_at ?? '') > Date.parse(o.created_at))
    const mine = before.filter(o => !there.has(o.client_id) && (!told || o.local || newer.has(o.client_id)))
      .map(o => (missed(o) ? { ...o, status: 'failed' as const } : o))
    // The picture that was chosen here is shown until the message is a real one.
    const pictures = new Map(before.map(o => [`${o.client_id}/${o.attachments[0]?.name}`, o.attachments]))
    putUnsent(id, [...theirs.map(o => ({ ...o, attachments: pictures.get(`${o.client_id}/${o.attachments?.[0]?.name}`) ?? o.attachments ?? [] })), ...mine])
  }
  /** False for a reading that is older than what is on screen. */
  function newest(id: string, asked: number) {
    if (asked < (readAt.get(id) ?? 0)) return false
    readAt.set(id, asked)
    return true
  }
  function learn(channelId: string | undefined, send: SendRules | undefined) { if (channelId && send) rules.set(channelId, send) }

  /** Opens a conversation: at its end, around the message a piece of work came from (`workId`), or around one message. */
  async function openConversation(tenantId: string, id: string, { workId = '', around = '', channelId = '', signal }: { workId?: string; around?: string; channelId?: string; signal?: AbortSignal } = {}): Promise<string[]> {
    const there = !workId && !around ? kept.get(id) : undefined
    if (open.value?.id !== id || !open.value.messages.length) open.value = there ?? { id, conversation: null, messages: [], send: rules.get(channelId) ?? null, hasBefore: false, hasAfter: false }
    if (there) { await refreshMessages(tenantId); return [] }
    const asked = ++tick
    const { data } = await api.get(`${path(tenantId, id)}/messages`, {
      params: { limit: PAGE, ...(workId ? { work_id: workId } : around ? { around } : {}) },
      signal,
    })
    if (signal?.aborted || open.value?.id !== id) return []
    // Something was read while this was on its way: the newest part is read once more.
    const late = !newest(id, asked)
    learn(data.conversation?.channel_id, data.send)
    settle(id, late ? { messages: data.messages } : data, asked)
    put({ id, conversation: data.conversation ?? null, messages: data.messages ?? [], send: data.send ?? open.value.send, hasBefore: !!data.has_before, hasAfter: !!data.has_after })
    if (late) again(tenantId, id)
    return data.work_message_ids ?? []
  }

  const again = (tenantId: string, id: string) => { refreshMessages(tenantId, id).catch(() => { /* Read with the next event. */ }) }
  /** Reads the newest messages of a conversation again and lays them over what is there. */
  async function refreshMessages(tenantId: string, id = open.value?.id) {
    if (!id) return
    const asked = ++tick
    const { data } = await api.get(`${path(tenantId, id)}/messages`, { params: { limit: PAGE } })
    if (!newest(id, asked)) return
    const read: Message[] = data.messages ?? []
    settle(id, data, asked)
    learn(data.conversation?.channel_id, data.send)
    const now = known(id)
    if (!now) return
    const rest = { conversation: data.conversation ?? now.conversation, send: data.send ?? now.send }
    // The person reads far above: what is new waits at the end.
    if (now.hasAfter) { put({ ...now, ...rest }); return }
    const fresh = new Set(read.map(m => m.id))
    const joined = now.messages.some(m => fresh.has(m.id))
    // So much came that there is a gap between the two: the older part is loaded again when it is asked for.
    if (!joined) { put({ ...now, ...rest, messages: read, hasBefore: !!data.has_before }); return }
    const older = now.messages.slice(0, now.messages.findIndex(m => fresh.has(m.id)))
    put({ ...now, ...rest, messages: [...older, ...read], hasBefore: older.length ? now.hasBefore : !!data.has_before })
  }

  async function fetchBefore(tenantId: string) {
    const now = open.value, first = now?.messages[0]
    if (!now?.hasBefore || !first) return
    const { data } = await api.get(`${path(tenantId, now.id)}/messages`, { params: { limit: PAGE, before: first.id } })
    const then = open.value
    if (then?.id !== now.id || then.messages[0]?.id !== first.id) return
    put({ ...then, messages: [...(data.messages ?? []), ...then.messages], hasBefore: !!data.has_before })
  }
  async function fetchAfter(tenantId: string) {
    const now = open.value, last = now?.messages.at(-1)
    if (!now?.hasAfter || !last) return
    const asked = ++tick
    const { data } = await api.get(`${path(tenantId, now.id)}/messages`, { params: { limit: PAGE, after: last.id } })
    const then = open.value
    if (then?.id !== now.id || then.messages.at(-1)?.id !== last.id) return
    const there = new Set(then.messages.map(m => m.id))
    put({ ...then, messages: [...then.messages, ...(data.messages as Message[] ?? []).filter(m => !there.has(m.id))], hasAfter: !!data.has_after })
    // What came in meanwhile stood behind a gap.
    if (!data.has_after && asked < (readAt.get(now.id) ?? 0)) again(tenantId, now.id)
  }
  function closeConversation() { open.value = null }

  /** The same group on the person's other accounts, as read for the conversation `of`. */
  const accounts = ref<{ of: string; list: OtherAccount[] }>({ of: '', list: [] })
  /** Those of the open conversation: a list that belongs to another one would lead to another customer. */
  const otherAccounts = computed(() => (accounts.value.of === open.value?.id ? accounts.value.list : []))
  let accountsAsk = 0
  /** `again`: although they were read for this conversation before. */
  async function fetchOtherAccounts(tenantId: string, id: string, again = false) {
    if (accounts.value.of === id && !again) return
    const ask = ++accountsAsk
    // Only a linked Zalo in a group has them.
    const { conversation, send } = known(id) ?? {}
    if (!send?.account || conversation?.thread_type !== 'group') return
    const { data } = await api.get<{ accounts?: OtherAccount[] | null }>(`${path(tenantId, id)}/accounts`)
    if (ask === accountsAsk) accounts.value = { of: id, list: data.accounts ?? [] }
  }

  /** Seen up to its last message. */
  async function markRead(tenantId: string, id: string, until: string) {
    seenAt.set(id, ++tick)
    const row = conversations.value.find(c => c.id === id)
    if (row?.unread_count) {
      counts.value = { ...counts.value, unread: Math.max(0, counts.value.unread - 1) }
      const kind = row.group_kind
      if (kind && groupUnread.value) groupUnread.value = { ...groupUnread.value, [kind]: Math.max(0, groupUnread.value[kind] - 1) }
      changeRow(id, { unread_count: 0 })
    }
    await api.post(`${path(tenantId, id)}/read`, { until })
  }

  // ---------- Writing ----------
  const drafts = ref<Record<string, ReplyDraft>>({})
  function writeDraft(id: string, change: Partial<ReplyDraft>) {
    const next = { ...NO_REPLY, ...drafts.value[id], ...change }
    const { [id]: _, ...others } = drafts.value
    drafts.value = next.text || next.files.length || next.internal ? { ...others, [id]: next } : others
  }

  /** An agent's answer goes behind what is written to the customer. What was meant for an agent makes room for it, its files too. */
  function takeWords(id: string, words: string, thread: string) {
    const { text, files, internal } = drafts.value[id] ?? NO_REPLY
    writeDraft(id, { text: internal || !text.trim() ? words : `${text.trimEnd()}\n${words}`, files: internal ? [] : files, internal: false, mentions: [], anchor: '', thread })
  }

  /** The person goes on with another account: what they wrote for the customer goes along, behind what stands there. Words for an agent stay on both sides, as does the thread some came from: they are about the conversation they stand in. */
  function moveDraft(from: string, to: string) {
    const mine = drafts.value[from], there = drafts.value[to] ?? NO_REPLY
    if (from === to || !mine || mine.internal || there.internal) return
    writeDraft(to, { text: [there.text.trimEnd(), mine.text].filter(Boolean).join('\n'), files: [...there.files, ...mine.files] })
    writeDraft(from, NO_REPLY)
  }

  function changeUnsent(id: string, clientId: string, change: (mine: OutgoingMessage[]) => OutgoingMessage[]) {
    const now = unsent.value[id] ?? []
    const at = now.findIndex(o => o.client_id === clientId)
    const others = now.filter(o => o.client_id !== clientId)
    others.splice(at < 0 ? others.length : at, 0, ...change(now.filter(o => o.client_id === clientId)))
    putUnsent(id, others)
  }

  async function post(tenantId: string, id: string, clientId: string, text: string, files: File[], thread: string) {
    const heard = () => { going.delete(clientId); const mine = sent.get(clientId); if (mine) mine.at = ++tick }
    // A reading that came first knows more: part of it may be with the customer already.
    const arrived = () => known(id)?.messages.some(m => m.client_id === clientId)
    going.add(clientId)
    const body = { client_id: clientId, text, ...(thread ? { thread_id: thread } : {}) }
    try {
      const { data } = await api.post<{ outgoing: OutgoingMessage[] }>(`${path(tenantId, id)}/messages`, ...(files.length
        ? [await formWithFiles('message', body, files), { headers: { 'Content-Type': 'multipart/form-data' } }] as const
        : [body] as const))
      heard()
      const told = data.outgoing ?? []
      if (!arrived()) changeUnsent(id, clientId, mine => told.map((o, i) => ({ ...o, attachments: mine[i]?.attachments.length ? mine[i]!.attachments : o.attachments ?? [] })))
    } catch (error) {
      const code = inboxErrorCode(error)
      heard()
      // Without an answer it may be with the server all the same: that is asked, now and whenever the line is back.
      changeUnsent(id, clientId, mine => mine.map(o => (o.status === 'sending' ? { ...o, status: code === 'offline' ? 'unknown' : 'failed', error: code } : o)))
      if (code === 'offline') await refreshMessages(tenantId, id).catch(() => { /* Still no line. */ })
    }
  }

  /** A message goes out in parts, its words first and then each file. */
  const partId = (clientId: string, at: number) => `${clientId}/${at}`
  /** Sends words and files to the customer of one conversation. They stand in it at once; what goes wrong is told there. */
  function reply(tenantId: string, id: string, { text, files, thread }: Pick<ReplyDraft, 'text' | 'files' | 'thread'>, by: { id: string; name: string }) {
    text = text.trim()
    if (!text && !files.length) return
    const clientId = crypto.randomUUID()
    const base = { client_id: clientId, status: 'sending' as const, created_at: new Date().toISOString(), sent_by: by, local: true }
    const parts: OutgoingMessage[] = [
      ...(text ? [{ ...base, id: partId(clientId, 0), text, content_type: 'text', attachments: [] }] : []),
      ...files.map((file, i) => {
        const image = file.type.startsWith('image/')
        return { ...base, id: partId(clientId, i + 1), text: '', content_type: image ? 'image' : 'file', attachments: [{ type: image ? 'image' : 'file', name: file.name, size: file.size, ...(image ? { url: URL.createObjectURL(file) } : {}) }] }
      }),
    ]
    sent.set(clientId, { files, thread, at: tick })
    putUnsent(id, [...unsent.value[id] ?? [], ...parts])
    // Its row says so at once, and rises to the top.
    const row = conversations.value.find(c => c.id === id)
    if (row) {
      const last = parts.at(-1)!
      conversations.value = [
        { ...row, last_message_at: base.created_at, last_message: { sender_type: 'agent', sender_name: by.name, text: last.text || last.attachments[0]?.name || '', content_type: last.content_type } },
        ...conversations.value.filter(c => c !== row),
      ]
    }
    return post(tenantId, id, clientId, text, files, thread)
  }

  /** Sends again what did not go out. The same id goes along, so nothing the customer has is sent twice. */
  function sendAgain(tenantId: string, id: string, clientId: string) {
    const mine = (unsent.value[id] ?? []).filter(o => o.client_id === clientId)
    if (!mine.length) return
    changeUnsent(id, clientId, all => all.map(o => (o.status === 'failed' || o.status === 'unknown' ? { ...o, status: 'sending', error: '' } : o)))
    const { files, thread } = sent.get(clientId) ?? { files: [], thread: '' }
    sent.set(clientId, { files, thread, at: tick })
    // The files are on the server already, unless they never got there. One that was dropped stays here.
    const local = files.filter((_, i) => mine.some(o => o.local && o.id === partId(clientId, i + 1)))
    return post(tenantId, id, clientId, mine.find(o => o.content_type === 'text')?.text ?? '', local, thread)
  }
  async function discard(tenantId: string, id: string, item: OutgoingMessage) {
    changeUnsent(id, item.client_id, mine => mine.filter(o => o.id !== item.id))
    if (item.local) return
    try { await api.delete(`${path(tenantId, id)}/outgoing/${item.id}`) } catch { /* It is there again with the next reading. */ }
  }

  /** Cancels a scheduled message. It stays until the server says that it will not go out. Returns why it could not, or ''. */
  async function unschedule(tenantId: string, id: string, item: OutgoingMessage): Promise<string> {
    try {
      await api.delete(`${path(tenantId, id)}/outgoing/${item.id}`)
      readAt.set(id, ++tick) // a reading that began before still has it
      changeUnsent(id, item.client_id, mine => mine.filter(o => o.id !== item.id))
      return ''
    } catch (error) {
      const code = inboxErrorCode(error)
      const read = await refreshMessages(tenantId, id).then(() => true, () => false)
      // Canceled elsewhere already, if it is gone.
      return code === 'not_found' && read && !unsent.value[id]?.some(o => o.id === item.id) ? '' : code
    }
  }

  // ---------- Threads with agents ----------
  const threads = ref<WorkThread[]>([])
  const threadsLoaded = ref(false)
  let threadsOf = ''
  async function fetchThreads(tenantId: string, id: string) {
    if (threadsOf !== id) {
      threadsOf = id
      threads.value = []
      threadsLoaded.value = false
    }
    const { data } = await api.get<{ threads?: WorkThread[] | null }>(`${path(tenantId, id)}/threads`)
    if (threadsOf !== id) return
    threads.value = data.threads ?? []
    threadsLoaded.value = true
  }

  let tenant = ''
  /** The page is opened anew. What never reached the server is only here: it stays, unless this is another company. */
  function reset(tenantId: string) {
    listAsk++
    linkedAsk++
    conversations.value = []
    total.value = 0
    counts.value = { unread: 0, waiting: 0 }
    ownZalo.value = false
    groupUnread.value = null
    accounts.value = { of: '', list: [] }
    accountsAsk++
    cursor.value = ''
    linked.value = null
    open.value = null
    kept.clear()
    readAt.clear()
    seenAt.clear()
    threads.value = []
    threadsOf = ''
    for (const id of Object.keys(unsent.value)) putUnsent(id, tenantId === tenant ? unsent.value[id]!.filter(o => o.local) : [])
    if (tenantId !== tenant) { drafts.value = {}; rules.clear() }
    tenant = tenantId
  }

  return {
    conversations, total, counts, ownZalo, groupUnread, cursor, fetchConversations, fetchMoreConversations, refreshConversations, changeRow, linked, fetchLinked,
    messages, outgoing, scheduled, send, hasBefore, hasAfter, currentConversation, openConversation, refreshMessages, fetchBefore, fetchAfter, closeConversation, markRead,
    otherAccounts, fetchOtherAccounts, moveDraft,
    drafts, writeDraft, takeWords, reply, sendAgain, discard, unschedule,
    threads, threadsLoaded, fetchThreads, reset,
  }
})
