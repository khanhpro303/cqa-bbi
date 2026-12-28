/** The one curve of this page: quick to leave, soft to arrive. */
export const EASE = 'cubic-bezier(0.2, 0.8, 0.2, 1)'

export const still = () => !!window.matchMedia?.('(prefers-reduced-motion: reduce)').matches

/**
 * Carries words from one place of the page to another, so it is seen where they went
 * (an agent's answer into the reply box, a task into its thread). Decoration only.
 */
export function carry(words: string, from: DOMRect | undefined, to: DOMRect | undefined) {
  if (!from?.width || !to?.width || still() || !document.body.animate) return
  const ghost = document.createElement('div')
  ghost.className = 'cqa-carried'
  ghost.setAttribute('aria-hidden', 'true')
  ghost.textContent = words.trim().slice(0, 140)
  const width = Math.min(from.width, 320)
  ghost.style.width = `${width}px`
  // On the app's root, whose class carries the colors of the theme.
  ;(document.querySelector('.v-application') ?? document.body).append(ghost)
  const x0 = from.left + Math.min(12, (from.width - width) / 2), y0 = from.top
  const x1 = to.left + 14, y1 = to.top + 10
  const lift = Math.min(60, Math.abs(x1 - x0) * 0.12)
  ghost.animate([
    { transform: `translate(${x0}px, ${y0}px) scale(1)`, opacity: 0 },
    { transform: `translate(${x0 + (x1 - x0) * 0.12}px, ${y0 - 6}px) scale(1.02)`, opacity: 1, offset: 0.16 },
    { transform: `translate(${x0 + (x1 - x0) * 0.62}px, ${y0 + (y1 - y0) * 0.55 - lift}px) scale(0.94)`, opacity: 0.95, offset: 0.6 },
    { transform: `translate(${x1}px, ${y1}px) scale(0.86)`, opacity: 0 },
  ], { duration: 520, easing: 'cubic-bezier(0.45, 0.05, 0.25, 1)' }).onfinish = () => ghost.remove()
}
