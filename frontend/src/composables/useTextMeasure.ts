import { onBeforeUnmount, ref, shallowRef, watch, type Ref } from 'vue'
import type { MeasureText } from '../utils/treemap'

/**
 * Measures text with the font the element really renders. The web font may
 * arrive after the first paint, so `measure` is replaced once it is ready and
 * whatever was computed from it updates.
 */
export function useTextMeasure(element: Ref<HTMLElement | null>, sample: () => string): Readonly<Ref<MeasureText>> {
  const context = document.createElement('canvas').getContext?.('2d') || null
  const family = ref('sans-serif')

  function create(): MeasureText {
    const cache = new Map<string, number>()
    // Measured once at 100px and scaled; the margin absorbs glyph rounding.
    return (text, fontSize, bold) => {
      const key = `${bold ? 'b' : 'r'}${text}`
      let width = cache.get(key)
      if (width === undefined) {
        if (context) {
          context.font = `${bold ? 700 : 400} 100px ${family.value}`
          width = context.measureText(text).width
        } else {
          width = text.length * 62
        }
        cache.set(key, width)
      }
      return width * fontSize / 100 + 0.5
    }
  }
  const measure = shallowRef(create())
  const refresh = () => { measure.value = create() }

  watch([element, sample], async ([target, text]) => {
    if (!target) return
    const current = getComputedStyle(target).fontFamily || 'sans-serif'
    if (current !== family.value) {
      family.value = current
      refresh()
    }
    if (!document.fonts?.load) return
    // The page may paint with a fallback font first; wait for the real one.
    await Promise.allSettled([400, 700].map(weight => document.fonts.load(`${weight} 13px ${current}`, text)))
    refresh()
  }, { flush: 'post' })

  document.fonts?.addEventListener?.('loadingdone', refresh)
  onBeforeUnmount(() => document.fonts?.removeEventListener?.('loadingdone', refresh))
  return measure
}
