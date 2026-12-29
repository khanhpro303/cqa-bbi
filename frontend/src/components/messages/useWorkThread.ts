import { computed, onBeforeUnmount, provide, ref, watch } from 'vue'
import { CHAT_HERE, useThreadChatStore } from '../../stores/appChat'
import { useConversationStore, type ReplyDraft, type WorkState } from '../../stores/conversations'
import { atWork } from './workState'

/** The open thread while it has no id yet: it gets one with its first message. */
export const NEW_THREAD = 'new'

/**
 * The thread with an agent that is open beside the conversation. Every thread is a chat
 * like those of the in-app chat, with the conversation as its place; the open one is
 * held by the chat store of this page, and what shows it (ThreadChat.vue) takes it from there.
 */
export function useWorkThread(tenantId: () => string, conversationId: () => string) {
  const store = useConversationStore()
  const chat = useThreadChatStore()
  provide(CHAT_HERE, chat)

  /** '' while the list of threads is shown. */
  const threadId = ref('')
  /** The message a new thread begins at. */
  const newAnchor = ref('')

  const listed = computed(() => store.threads.find(thread => thread.id === threadId.value))
  const anchorId = computed(() => (threadId.value === NEW_THREAD ? newAnchor.value : listed.value?.anchor_message_id || chat.chat?.anchor_message_id || ''))
  /** What the open thread is at. The page knows of its own answer before the list does. */
  const state = computed<WorkState>(() => {
    if (chat.running) return 'answering'
    if (chat.actions.some(action => action.status === 'pending')) return 'waiting'
    const last = chat.messages.at(-1)
    if (last?.status === 'failed') return 'failed'
    const told = listed.value?.state
    return told && told !== 'answering' ? told : last?.role === 'assistant' && last.status === 'done' ? 'done' : 'idle'
  })

  /** What was being written to an agent goes on in the open thread. */
  function keep({ text, files, mentions }: ReplyDraft) {
    const { text: there, files: others, mentions: named } = chat.writing
    chat.write({ text: [there.trim(), text.trim()].filter(Boolean).join('\n'), files: [...others, ...files], mentions: [...named, ...mentions.filter(m => !named.some(old => old.id === m.id))] })
  }
  function leave() {
    if (!threadId.value) return
    threadId.value = newAnchor.value = ''
    chat.place = null
    chat.newChat()
  }
  function open(id: string) {
    if (id === threadId.value) return
    if (!id) { leave(); return }
    newAnchor.value = ''
    chat.place = null
    threadId.value = id
    void chat.openChat(id)
  }
  /** Begins a thread at a message; without one, at the newest message of the customer. */
  function begin(messageId = '') {
    const newest = () => (store.hasAfter ? undefined : [...store.messages].reverse().find(m => m.sender_type !== 'agent' && m.sender_type !== 'system'))
    newAnchor.value = messageId || newest()?.id || ''
    chat.newChat()
    chat.place = { conversation_id: conversationId(), ...(newAnchor.value ? { anchor_message_id: newAnchor.value } : {}) }
    threadId.value = NEW_THREAD
  }
  /** What was written to an agent in the reply box begins a thread. */
  function give({ text, files, mentions, anchor }: ReplyDraft) {
    begin(anchor)
    chat.atEnd = true
    return chat.send(text, '', '', '', { files, mentions })
  }

  // It got its id: from now on it is one of the list.
  watch(() => chat.chat?.id, id => { if (id && threadId.value === NEW_THREAD) threadId.value = id })
  // It was deleted, or is not the person's to read.
  watch(() => [threadId.value, chat.chat] as const, ([id, open]) => { if (id && id !== NEW_THREAD && !open) leave() }, { flush: 'post' })
  const refresh = async () => { if (conversationId()) await store.fetchThreads(tenantId(), conversationId()).catch(() => { /* Asked again with the next event. */ }) }
  // The list says it too, without waiting for the server to tell of it.
  watch(() => [chat.running, chat.chat?.title, chat.actions.map(action => action.status).join()], () => { if (threadId.value) void refresh() })
  /** A report came, or an agent went on: the open thread is read again if it is its own. */
  const news = () => (threadId.value && threadId.value !== NEW_THREAD ? chat.checkNews() : Promise.resolve())

  onBeforeUnmount(() => {
    leave()
    chat.visible = false
  })
  const busy = computed(() => atWork(state.value))
  return { chat, threadId, newAnchor, anchorId, listed, state, busy, open, begin, give, keep, leave, refresh, news }
}
