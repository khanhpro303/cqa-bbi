import { onBeforeUnmount, watch, type WatchSource } from 'vue'

/**
 * Applies a filter once its fields stop changing. Returns the same thing to do
 * at once, for Enter or a "clear" button: what was waiting is dropped.
 */
export function useAfterTyping(fields: WatchSource[], apply: () => void, pause = 400) {
  let waiting: ReturnType<typeof setTimeout> | undefined
  watch(fields, () => {
    clearTimeout(waiting)
    waiting = setTimeout(apply, pause)
  })
  onBeforeUnmount(() => clearTimeout(waiting))
  return () => {
    clearTimeout(waiting)
    apply()
  }
}
