/* Finding the element a guide step talks about, and the room around it. */

export interface Box { x: number; y: number; width: number; height: number }

const HOLE_PADDING = 8
const EDGE = 6
export const WINDOW_GAP = 14
export const WINDOW_MARGIN = 12

/**
 * The first shown element with this data-guide name. A page can carry a name
 * twice (the open menu, or the button that opens it on a phone): the one on
 * screen counts.
 */
export function findTarget(name: string, root: ParentNode = document): HTMLElement | null {
  for (const element of root.querySelectorAll<HTMLElement>(`[data-guide~="${name}"]`)) {
    const box = element.getBoundingClientRect()
    if (box.width > 0 && box.height > 0 && box.right > 0) return element
  }
  return null
}

/** Ancestors that cut the element off: scroll areas and clipped boxes. */
export function clippingAncestors(element: HTMLElement): HTMLElement[] {
  const found: HTMLElement[] = []
  for (let parent = element.parentElement; parent && parent !== document.body; parent = parent.parentElement) {
    const { overflowX, overflowY } = getComputedStyle(parent)
    if (overflowX !== 'visible' || overflowY !== 'visible') found.push(parent)
  }
  return found
}

/** The part of the element people can see, with a little room, inside the screen. */
export function holeFor(element: HTMLElement, clips: HTMLElement[], viewport: { width: number; height: number }): Box | null {
  const own = element.getBoundingClientRect()
  let left = own.left - HOLE_PADDING
  let top = own.top - HOLE_PADDING
  let right = own.right + HOLE_PADDING
  let bottom = own.bottom + HOLE_PADDING
  for (const clip of clips) {
    const box = clip.getBoundingClientRect()
    left = Math.max(left, box.left - HOLE_PADDING)
    top = Math.max(top, box.top - HOLE_PADDING)
    right = Math.min(right, box.right + HOLE_PADDING)
    bottom = Math.min(bottom, box.bottom + HOLE_PADDING)
  }
  left = Math.max(left, EDGE)
  top = Math.max(top, EDGE)
  right = Math.min(right, viewport.width - EDGE)
  bottom = Math.min(bottom, viewport.height - EDGE)
  return right - left > 4 && bottom - top > 4 ? { x: left, y: top, width: right - left, height: bottom - top } : null
}

const clamp = (value: number, low: number, high: number) => Math.max(low, Math.min(value, Math.max(low, high)))
const overlap = (a: Box, b: Box) =>
  Math.max(0, Math.min(a.x + a.width, b.x + b.width) - Math.max(a.x, b.x)) *
  Math.max(0, Math.min(a.y + a.height, b.y + b.height) - Math.max(a.y, b.y))

/**
 * Where the guide window goes: beside the lit area when there is room, else in
 * the corner that hides the least of it. On a phone it docks to the bottom, or
 * to the top when the lit area is down there.
 */
export function placeWindow(
  hole: Box | null,
  size: { width: number; height: number },
  viewport: { width: number; height: number },
  phone: boolean,
): { x: number; y: number } {
  const lastX = viewport.width - size.width - WINDOW_MARGIN
  const lastY = viewport.height - size.height - WINDOW_MARGIN
  const centerX = clamp((viewport.width - size.width) / 2, WINDOW_MARGIN, lastX)
  if (phone) {
    const bottom = { x: centerX, y: lastY }
    if (!hole) return bottom
    const top = { x: centerX, y: WINDOW_MARGIN }
    return overlap({ ...top, ...size }, hole) < overlap({ ...bottom, ...size }, hole) ? top : bottom
  }
  if (!hole) return { x: centerX, y: clamp((viewport.height - size.height) / 2, WINDOW_MARGIN, lastY) }

  const alongX = clamp(hole.x + hole.width / 2 - size.width / 2, WINDOW_MARGIN, lastX)
  const alongY = clamp(hole.y + hole.height / 2 - size.height / 2, WINDOW_MARGIN, lastY)
  const sides = [
    { x: alongX, y: hole.y + hole.height + WINDOW_GAP },
    { x: hole.x + hole.width + WINDOW_GAP, y: alongY },
    { x: hole.x - size.width - WINDOW_GAP, y: alongY },
    { x: alongX, y: hole.y - size.height - WINDOW_GAP },
  ]
  const beside = sides.find(({ x, y }) => x >= WINDOW_MARGIN && y >= WINDOW_MARGIN && x <= lastX && y <= lastY)
  if (beside) return beside
  const corners = [
    { x: lastX, y: lastY },
    { x: WINDOW_MARGIN, y: lastY },
    { x: lastX, y: WINDOW_MARGIN },
  ]
  return corners.reduce((best, corner) => overlap({ ...corner, ...size }, hole) < overlap({ ...best, ...size }, hole) ? corner : best)
}

/** How far to scroll the page so that the element sits in the free part of the screen. */
export function scrollOffset(element: { top: number; height: number }, free: { top: number; bottom: number }): number {
  const room = free.bottom - free.top
  if (element.top >= free.top && element.top + element.height <= free.bottom) return 0
  // Taller than the room: show its start.
  const wanted = element.height >= room ? free.top : free.top + (room - element.height) / 2
  return element.top - wanted
}

/** A screen-sized shape with a rounded hole, for an even-odd fill. */
export function scrimPath(viewport: { width: number; height: number }, hole: Box | null): string {
  const screen = `M0 0H${viewport.width}V${viewport.height}H0Z`
  if (!hole || hole.width < 1 || hole.height < 1) return screen
  const { x, y, width, height } = hole
  const r = Math.min(HOLE_RADIUS, width / 2, height / 2)
  return `${screen}M${x + r} ${y}H${x + width - r}A${r} ${r} 0 0 1 ${x + width} ${y + r}V${y + height - r}` +
    `A${r} ${r} 0 0 1 ${x + width - r} ${y + height}H${x + r}A${r} ${r} 0 0 1 ${x} ${y + height - r}V${y + r}A${r} ${r} 0 0 1 ${x + r} ${y}Z`
}
export const HOLE_RADIUS = 14

export function mixBox(from: Box, to: Box, amount: number): Box {
  const mix = (a: number, b: number) => a + (b - a) * amount
  return { x: mix(from.x, to.x), y: mix(from.y, to.y), width: mix(from.width, to.width), height: mix(from.height, to.height) }
}

/** Puts the keyboard on a button without drawing the focus ring: that one appears once the person uses Tab. */
export const focusQuietly = (element?: HTMLElement | null) => element?.focus({ preventScroll: true, focusVisible: false } as FocusOptions)
