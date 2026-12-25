import type { HeroGoal } from './goal'

/** Longest wait for the page to scroll back up to the scene. */
const PATIENCE = 1400
const WIND_UP = 260
const FLIGHT = 850
/** Between two things thrown together. */
const GAP = 140

export interface Throw {
  /** What is thrown, positioned at the top left of the window. Each one is hidden as it arrives. */
  things: () => (HTMLElement | null | undefined)[]
  /** Where it starts, in the window. */
  from: Pick<DOMRect, 'left' | 'top' | 'width' | 'height'>
  /** Its size in pixels, which becomes the size of the catch. */
  size: number
  /** Pixels between things that start side by side. */
  fan?: number
  /** Called once: all have landed, the scene has gone, or it was stopped. */
  done: () => void
}

/**
 * Throws things from the page into the scene at its top. Decoration only: it
 * waits for nothing and nothing waits for it. Returns what stops it.
 */
export function throwInto(goal: HeroGoal, { things, from, size, fan = 0, done }: Throw): () => void {
  const clamp = (v: number, hi: number) => Math.min(hi - size, Math.max(size, v))
  const x0 = clamp(from.left + from.width / 2, window.innerWidth)
  const y0 = clamp(from.top + from.height / 2, window.innerHeight)
  if (window.scrollY > 0) window.scrollTo({ top: 0, behavior: 'smooth' })

  const began = performance.now()
  const landed = new Set<number>()
  let frame = 0
  let thrown = 0
  let over = false
  const stop = () => {
    if (over) return
    over = true
    cancelAnimationFrame(frame)
    done()
  }
  const step = (now: number) => {
    const to = goal.place()
    const elements = things()
    if (!to || !elements.length || elements.includes(null)) return stop()
    const waited = now - began
    if (!thrown && waited > WIND_UP && (to.y > 0 || waited > PATIENCE)) {
      thrown = now
      goal.receive('reach')
    }
    // Lifted a little first, then up in an arc and down into the scene.
    const lift = Math.min(1, waited / WIND_UP)
    elements.forEach((element, i) => {
      if (!element || landed.has(i)) return
      const p = thrown ? Math.min(1, Math.max(0, (now - thrown - i * GAP) / FLIGHT)) : 0
      if (p === 1) {
        landed.add(i)
        element.style.visibility = 'hidden'
        goal.receive('land')
        return
      }
      const x1 = x0 + (i - (elements.length - 1) / 2) * fan * lift
      const y1 = y0 - 16 * lift * (2 - lift)
      const top = Math.max(size / 2, Math.min(y1, to.y) - 90)
      const x = x1 + (to.x - x1) * p
      const y = (1 - p) ** 2 * y1 + 2 * p * (1 - p) * top + p * p * to.y
      const scale = (1 + 0.18 * lift) * (1 - p) + (to.size / size) * p
      element.style.transform = `translate(${x}px, ${y}px) translate(-50%, -50%) rotate(${p * p * (3 - 2 * p) * 360}deg) scale(${scale})`
    })
    if (landed.size === elements.length) return stop()
    frame = requestAnimationFrame(step)
  }
  step(began)
  return stop
}
