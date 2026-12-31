import { nextTick, watch, type Ref } from 'vue'

/** This close to the end, the reader is following what comes. */
const NEAR = 120

/**
 * A run opens at its newest step while it works, and at its start once it is
 * over. What then comes in keeps a reader who is at the end there; one who
 * scrolled back is left where they are.
 */
export function useStickToEnd(scroller: Ref<HTMLElement | null>, run: () => string, content: () => unknown, live: () => boolean) {
  let follows = false
  let last = 0

  function start() {
    const box = scroller.value
    if (!box) return
    follows = live()
    box.scrollTop = follows ? box.scrollHeight : 0
    last = box.scrollTop
  }

  // Only a scroll back by the reader stops it: while it glides to the end, more
  // can come in than NEAR.
  watch(scroller, (box, _, onCleanup) => {
    if (!box) return
    const look = () => {
      if (box.scrollHeight - box.scrollTop - box.clientHeight < NEAR) follows = true
      else if (box.scrollTop < last) follows = false
      last = box.scrollTop
    }
    box.addEventListener('scroll', look, { passive: true })
    onCleanup(() => box.removeEventListener('scroll', look))
    start()
  }, { flush: 'post', immediate: true })

  watch([run, content], async ([now], [before]) => {
    await nextTick()
    if (now !== before) {
      start()
    } else if (follows) {
      const still = document.hidden || window.matchMedia?.('(prefers-reduced-motion: reduce)').matches
      scroller.value?.scrollTo({ top: scroller.value.scrollHeight, behavior: still ? 'instant' : 'smooth' })
    }
  })
}
