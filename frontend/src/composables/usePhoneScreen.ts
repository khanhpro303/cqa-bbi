import { onBeforeUnmount, onMounted, ref, watch, type Ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useLayout } from 'vuetify'

const main = () => document.querySelector<HTMLElement>('.v-main')
/** The panels that cover the page now. One may open over another, so the page waits for the last. */
const covering = new Set<symbol>()

/** The keyboard of a phone covers the page without telling it: a style to stay in what is left. */
export function useKeyboardRoom() {
  const { mainRect } = useLayout()
  const keyboardRoom = ref<Record<string, string>>()
  function fitKeyboard() {
    const view = window.visualViewport
    keyboardRoom.value = view ? { maxHeight: `${view.offsetTop + view.height - mainRect.value.top}px` } : undefined
  }
  onMounted(() => {
    window.visualViewport?.addEventListener('resize', fitKeyboard)
    window.visualViewport?.addEventListener('scroll', fitKeyboard)
    fitKeyboard()
  })
  onBeforeUnmount(() => {
    window.visualViewport?.removeEventListener('resize', fitKeyboard)
    window.visualViewport?.removeEventListener('scroll', fitKeyboard)
  })
  return keyboardRoom
}

/**
 * A docked panel that is a screen of its own on a phone (the in-app chat, the test chat).
 * The page behind it cannot be reached, the phone's Back button closes the panel instead
 * of leaving the page, and the panel stays above the keyboard. `onPage` runs when the page
 * changes under it.
 */
export function usePhoneScreen(over: Readonly<Ref<boolean>>, close: () => void, onPage = close) {
  const route = useRoute()
  const router = useRouter()

  const me = Symbol('panel')
  function cover(value: boolean) {
    if (value) covering.add(me)
    else covering.delete(me)
    main()?.toggleAttribute('inert', covering.size > 0)
  }
  watch(over, cover, { flush: 'post' })
  watch(() => route.path, () => { if (over.value) onPage() })

  // The history tells of Back before any guard runs.
  let back = false
  const leave = [
    router.options.history.listen((_to, _from, { direction }) => { back = direction !== 'forward' }),
    router.beforeEach(() => {
      if (!back || !over.value) return
      close()
      return false
    }),
    router.afterEach(() => { back = false }),
  ]

  onMounted(() => { cover(over.value) })
  onBeforeUnmount(() => {
    leave.forEach(stop => stop())
    cover(false)
  })
  return { keyboardRoom: useKeyboardRoom() }
}
