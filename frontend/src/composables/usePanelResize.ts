import { onBeforeUnmount, ref } from 'vue'

/**
 * Drags the inner edge of a panel on the right. The handle captures the
 * pointer while it drags, so a frame under the pointer (an html report)
 * cannot swallow the move or the release.
 */
export function usePanelResize(setWidth: (px: number) => void) {
  const resizing = ref(false)
  let handle: HTMLElement | null = null

  function onMove(e: PointerEvent) {
    setWidth(window.innerWidth - e.clientX)
  }

  function stopResize(e?: PointerEvent) {
    resizing.value = false
    if (handle) {
      handle.removeEventListener('pointermove', onMove)
      handle.removeEventListener('pointerup', stopResize)
      handle.removeEventListener('pointercancel', stopResize)
      if (e && handle.hasPointerCapture?.(e.pointerId)) handle.releasePointerCapture(e.pointerId)
    }
    handle = null
  }

  function startResize(e: PointerEvent) {
    e.preventDefault()
    stopResize()
    handle = e.currentTarget as HTMLElement
    handle.setPointerCapture?.(e.pointerId)
    resizing.value = true
    handle.addEventListener('pointermove', onMove)
    handle.addEventListener('pointerup', stopResize)
    handle.addEventListener('pointercancel', stopResize)
  }

  onBeforeUnmount(() => stopResize())
  return { resizing, startResize }
}
