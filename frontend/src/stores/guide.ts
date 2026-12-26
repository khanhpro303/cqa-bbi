import { defineStore } from 'pinia'
import { ref } from 'vue'

/**
 * The guide for new users. Any page opens it; the layout shows it.
 *   home    the window that lists the chapters
 *   tour    one step at a time, lighting up the real page
 *   paused  folded to a small button while the person tries things
 */
export type GuideView = 'closed' | 'home' | 'tour' | 'paused'

export const useGuideStore = defineStore('guide', () => {
  const view = ref<GuideView>('closed')

  // A guide step can show a chat tab without changing the user's saved panel or tab.
  const chatPanel = ref<'chat' | 'abilities' | null>(null)

  function open() { chatPanel.value = null; view.value = 'home' }
  function close() { chatPanel.value = null; view.value = 'closed' }

  return { view, chatPanel, open, close }
})
