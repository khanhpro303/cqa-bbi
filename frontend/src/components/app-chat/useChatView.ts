import { computed, nextTick, ref, watch, type Ref } from 'vue'
import { useI18n } from 'vue-i18n'
import type { AppChatStore } from '../../stores/appChat'
import { appNotice } from './types'

/**
 * Reading a chat with an agent, in the panel and beside a customer's conversation:
 * where the reader is, how new messages lead them on, and what is said about the
 * answer that is being written. `list` holds the messages; `inView` tells whether the
 * person sees it.
 */
export function useChatView(chat: AppChatStore, list: Readonly<Ref<HTMLElement | null>>, inView: () => boolean) {
  const { t } = useI18n()
  const newest = () => chat.messages.at(-1)

  /** A report came below what is being read. */
  const below = computed(() => !chat.atEnd && chat.news.some(n => n.id === chat.chat?.id))
  function onScroll() {
    const box = list.value
    // A report that waits below is read once all of it shows: the mascot under it need not.
    if (box) chat.atEnd = box.scrollHeight - box.scrollTop - box.clientHeight < (below.value ? 130 : 72)
  }
  function toEnd(smooth = false) {
    const box = list.value
    box?.scrollTo?.({ top: box.scrollHeight, behavior: smooth && !window.matchMedia?.('(prefers-reduced-motion: reduce)').matches ? 'smooth' : 'auto' })
  }
  /** To the newest message. An answer longer than the view is read from its question on. */
  function toNewest() {
    if (!chat.messages.length) return // the greeting is read from its top
    const box = list.value, shown = box?.querySelectorAll<HTMLElement>('.chat-message')
    // A report is asked by nobody just before it: it is read from its own top.
    const answer = shown?.[shown.length - 1], question = newest()?.role === 'report' ? answer : shown?.[shown.length - 2]
    if (box && question && answer && newest()?.status !== 'running' && answer.offsetHeight > box.clientHeight - 60) {
      box.scrollTo?.({ top: box.scrollTop + question.getBoundingClientRect().top - box.getBoundingClientRect().top - 12 })
    } else toEnd()
  }
  // Only what is new moves the view: a card that is confirmed stays where it was pressed.
  watch([() => newest()?.id, () => newest()?.status, () => newest()?.steps?.length, () => newest()?.charts?.length, () => chat.actions.length, inView, () => chat.called], async () => {
    if (!chat.atEnd || !inView()) return
    await nextTick()
    toNewest()
  })
  watch(() => chat.chat?.id, () => { chat.atEnd = true })

  const doing = computed(() => {
    const step = newest()?.steps?.at(-1)
    if (!step) return t('apc_thinking')
    return t(step.status === 'running' ? 'apc_looking' : 'apc_writing')
  })
  /** Read out once, when the whole answer is there. */
  const said = ref('')
  watch(() => chat.running, running => {
    if (running) said.value = ''
    else if (newest()?.status === 'done') said.value = t('apc_answered')
  })
  watch(() => newest()?.id, (_, before) => {
    const report = newest()?.report
    // Not in a chat that is just being opened.
    if (report && before) said.value = appNotice(report.kind) ? t(`apc_news_${report.kind}`, { work: report.title }) : t('apc_report_said', { agent: report.agent || t('apc_f_agent') })
  })

  /** The number of the newest answer: it alone can be asked for again. */
  const lastAnswer = computed(() => chat.messages.reduce((last, m, i) => (m.role === 'assistant' ? i : last), -1))
  /** Asks the question of this answer once more. */
  function again(index: number) {
    const question = chat.messages.slice(0, index).reverse().find(m => m.role === 'user')
    if (!question) return
    chat.editing = null
    chat.atEnd = true
    void chat.send(question.text, question.page, question.id, '', { mentions: question.mentions })
  }
  return { below, onScroll, toEnd, toNewest, doing, said, lastAnswer, again }
}
