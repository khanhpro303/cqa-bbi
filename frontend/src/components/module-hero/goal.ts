/** A scene that can catch something thrown from its page. */
export interface HeroGoal {
  /** The middle of the catch in the window, and its size in pixels. Null when nothing can be caught. */
  place: () => { x: number; y: number; size: number } | null
  receive: (step: 'reach' | 'land') => void
}
