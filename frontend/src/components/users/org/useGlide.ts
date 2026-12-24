import { onBeforeUnmount, shallowRef, watch } from 'vue'
import type { Point, Spot } from './chart'

const LASTS = 460

/**
 * Moves cards to their new places instead of jumping: `at` is where each card
 * is right now. A new card comes out of the card it hangs from.
 */
export function useGlide(target: () => Map<string, Spot>) {
  const at = shallowRef<Map<string, Spot>>(target())
  let frame = 0

  function go() {
    cancelAnimationFrame(frame)
    const from = at.value, to = target()
    const moved = [...to].some(([id, spot]) => { const now = from.get(id); return !now || now.x !== spot.x || now.y !== spot.y })
    if (!moved || !from.size || matchMedia('(prefers-reduced-motion: reduce)').matches) { at.value = to; return }
    const starts = new Map([...to].map(([id, spot]) => [id, from.get(id) || (spot.from && from.get(spot.from)) || spot]))
    const begin = performance.now()
    const step = (now: number) => {
      const t = Math.min(1, Math.max(0, (now - begin) / LASTS)), eased = 1 - (1 - t) ** 4
      at.value = t === 1 ? to : new Map([...to].map(([id, spot]) => {
        const start = starts.get(id)!
        return [id, { ...spot, x: start.x + (spot.x - start.x) * eased, y: start.y + (spot.y - start.y) * eased }]
      }))
      if (t < 1) frame = requestAnimationFrame(step)
    }
    frame = requestAnimationFrame(step)
  }
  watch(target, go)
  onBeforeUnmount(() => cancelAnimationFrame(frame))

  /** Cards let go away from their place start their way back from there. */
  function release(ids: Iterable<string>, by: Point) {
    const next = new Map(at.value)
    for (const id of ids) { const spot = next.get(id); if (spot) next.set(id, { ...spot, x: spot.x + by.x, y: spot.y + by.y }) }
    at.value = next
    go()
  }
  return { at, release }
}
