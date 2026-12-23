/** Tells a `.cqa-glow` surface where the pointer is, so its light follows. */
export function glow(event: PointerEvent) {
  const surface = event.currentTarget as HTMLElement
  const box = surface.getBoundingClientRect()
  surface.style.setProperty('--glow-x', `${event.clientX - box.left}px`)
  surface.style.setProperty('--glow-y', `${event.clientY - box.top}px`)
}
