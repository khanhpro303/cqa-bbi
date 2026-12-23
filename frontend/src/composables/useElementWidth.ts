import { onBeforeUnmount, ref, watch, type Ref } from 'vue'

/** Live content width of an element in pixels; 0 until it is on screen and measured. */
export function useElementWidth(element: Ref<HTMLElement | null | undefined>): Readonly<Ref<number>> {
  const width = ref(0)
  const observer = typeof ResizeObserver === 'undefined'
    ? undefined
    : new ResizeObserver(([entry]) => { if (entry) width.value = entry.contentRect.width })
  watch(element, (target, previous) => {
    if (previous) observer?.unobserve(previous)
    if (target) observer?.observe(target)
  }, { immediate: true, flush: 'post' })
  onBeforeUnmount(() => observer?.disconnect())
  return width
}
