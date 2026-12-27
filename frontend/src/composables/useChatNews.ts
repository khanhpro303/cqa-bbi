import { onBeforeUnmount, onMounted, watch } from 'vue'
import type { useAppChatStore } from '../stores/appChat'

/** How often the server is asked while an agent works, and after a while of it. */
const SOON = 15_000
const LATER = 60_000
const LONG = 10 * 60_000

/**
 * Hears of the reports agents write into the chats: asks when the person comes
 * (back) to the app, and again and again only while work given in a chat is
 * not done and the window is looked at.
 */
export function useChatNews(chat: ReturnType<typeof useAppChatStore>) {
  let timer = 0
  let since = 0
  function plan() {
    clearTimeout(timer)
    if (!chat.awaited || document.hidden) return
    since ||= Date.now()
    timer = window.setTimeout(() => { void ask() }, Date.now() - since < LONG ? SOON : LATER)
  }
  async function ask() {
    clearTimeout(timer)
    if (!chat.tenantId || document.hidden) return
    await chat.checkNews()
    plan()
  }
  const back = () => { if (document.hidden) clearTimeout(timer); else void ask() }

  watch(() => [chat.tenantId, chat.userId], () => { since = 0; void ask() }, { immediate: true })
  // More work was given, or some ended: soon again.
  watch(() => chat.awaited, () => { since = 0; plan() })
  // What is on screen by now is no news.
  watch(() => [chat.visible, chat.view, chat.chat?.id, chat.running, chat.loading, chat.atEnd, chat.messages.length], () => { void chat.lookAtNews() })
  onMounted(() => { document.addEventListener('visibilitychange', back) })
  onBeforeUnmount(() => {
    clearTimeout(timer)
    document.removeEventListener('visibilitychange', back)
  })
}
