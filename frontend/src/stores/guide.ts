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

  function open() { view.value = 'home' }
  function close() { view.value = 'closed' }

  return { view, open, close }
})
