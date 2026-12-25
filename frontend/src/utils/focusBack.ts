import { watch } from 'vue'

/**
 * Remembers what had the focus when a dialog opened. The function it returns
 * gives the focus back: call it when the dialog has left (`@after-leave`).
 */
export function useFocusBack(open: () => boolean): () => void {
  let opener: Element | null = null
  watch(open, (now) => { if (now) opener = document.activeElement }, { flush: 'sync' })
  return () => {
    if (!open() && opener instanceof HTMLElement && opener.isConnected) opener.focus({ preventScroll: true })
  }
}
