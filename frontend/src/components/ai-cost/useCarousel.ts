import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'

/** How long each cut of the spend is shown. */
export const SLIDE_MS = 3000
/** A finger leaves no sign that it is done reading, so a touch holds the slide this long. */
export const TOUCH_HOLD_MS = 10_000

/**
 * Turns the card to its next slide by itself. It waits while a person points at
 * the card, has the focus in it or just touched it, while the page is not seen,
 * and while `ready` says no. It starts paused for who asked for less motion.
 * `next` is asked again every three seconds until the slide has changed.
 */
export function useCarousel({ ready, slide, next }: { ready: () => boolean; slide: () => string; next: () => void }) {
  const playing = ref(!window.matchMedia?.('(prefers-reduced-motion: reduce)').matches)
  const pointed = ref(false)
  const focused = ref(false)
  const touched = ref(false)
  const unseen = ref(document.hidden)
  const turning = computed(() => playing.value && ready() && !pointed.value && !focused.value && !touched.value && !unseen.value)

  let touchTimer: number | undefined
  const see = () => { unseen.value = document.hidden }
  onMounted(() => document.addEventListener('visibilitychange', see))
  onBeforeUnmount(() => {
    document.removeEventListener('visibilitychange', see)
    window.clearTimeout(touchTimer)
  })

  watch([turning, slide], ([on], _, onCleanup) => {
    if (!on) return
    const timer = window.setInterval(next, SLIDE_MS)
    onCleanup(() => window.clearInterval(timer))
  }, { immediate: true })

  /** For the card, by v-on. The button that pauses it does not hold it as well. */
  const onToggle = (event: Event) => !!(event.target as Element).closest?.('[data-carousel-toggle]')
  const holds = {
    pointerenter: (event: PointerEvent) => { if (event.pointerType !== 'touch') pointed.value = true },
    pointerleave: () => { pointed.value = false },
    focusin: (event: FocusEvent) => { focused.value = !onToggle(event) },
    focusout: () => { focused.value = false },
    touchstart: (event: TouchEvent) => {
      if (onToggle(event)) return
      touched.value = true
      window.clearTimeout(touchTimer)
      touchTimer = window.setTimeout(() => { touched.value = false }, TOUCH_HOLD_MS)
    },
  }
  return { playing, turning, holds }
}
