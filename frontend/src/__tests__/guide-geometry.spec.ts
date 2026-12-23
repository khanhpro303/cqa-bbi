// @vitest-environment happy-dom
import { afterEach, describe, expect, it } from 'vitest'
import { findTarget, holeFor, placeWindow, scrimPath, scrollOffset, WINDOW_MARGIN, type Box } from '../components/guide/geometry'

const screen = { width: 1440, height: 900 }
const size = { width: 420, height: 260 }
const phone = { width: 390, height: 844 }
const covers = (at: { x: number; y: number }, hole: Box, card = size) =>
  at.x < hole.x + hole.width && at.x + card.width > hole.x && at.y < hole.y + hole.height && at.y + card.height > hole.y

function element(box: Partial<DOMRect>, name = '') {
  const node = document.createElement('div')
  node.dataset.guide = name
  const full = { left: 0, top: 0, width: 100, height: 40, ...box }
  node.getBoundingClientRect = () => ({ ...full, x: full.left, y: full.top, right: full.left + full.width, bottom: full.top + full.height }) as DOMRect
  document.body.append(node)
  return node
}
afterEach(() => { document.body.innerHTML = '' })

describe('guide window', () => {
  it.each<[string, Box]>([
    ['a button in the top right', { x: 1200, y: 80, width: 180, height: 50 }],
    ['the side menu', { x: 6, y: 100, width: 257, height: 416 }],
    ['a tall side menu', { x: 6, y: 6, width: 257, height: 880 }],
    ['the profile box at the bottom', { x: 6, y: 840, width: 245, height: 54 }],
    ['a table at the bottom', { x: 272, y: 600, width: 1152, height: 286 }],
  ])('stays on screen and beside %s', (_name, hole) => {
    const at = placeWindow(hole, size, screen, false)
    expect(at.x).toBeGreaterThanOrEqual(WINDOW_MARGIN)
    expect(at.y).toBeGreaterThanOrEqual(WINDOW_MARGIN)
    expect(at.x + size.width).toBeLessThanOrEqual(screen.width - WINDOW_MARGIN)
    expect(at.y + size.height).toBeLessThanOrEqual(screen.height - WINDOW_MARGIN)
    expect(covers(at, hole)).toBe(false)
  })

  it('hides as little as it can of an area that fills the screen', () => {
    expect(placeWindow({ x: 272, y: 176, width: 1152, height: 700 }, size, screen, false)).toEqual({ x: WINDOW_MARGIN, y: 900 - 260 - WINDOW_MARGIN })
  })

  it('docks to the bottom of a phone, or to the top when the lit area is down there', () => {
    const card = { width: 374, height: 260 }
    expect(placeWindow({ x: 8, y: 120, width: 374, height: 200 }, card, phone, true).y).toBe(844 - 260 - WINDOW_MARGIN)
    expect(placeWindow({ x: 8, y: 600, width: 374, height: 200 }, card, phone, true).y).toBe(WINDOW_MARGIN)
  })
})

describe('lit element', () => {
  it('is the one on screen when a page names two', () => {
    element({ width: 0, height: 0 }, 'menu')
    element({ left: -300, width: 256 }, 'menu')
    const shown = element({}, 'menu profile')
    expect(findTarget('menu')).toBe(shown)
    expect(findTarget('profile')).toBe(shown)
    expect(findTarget('missing')).toBeNull()
  })

  it('is cut to its scroll area and to the screen', () => {
    const area = element({ left: 0, top: 100, width: 256, height: 400 })
    expect(holeFor(element({ left: 8, top: 60, width: 240, height: 900 }), [area], screen)).toEqual({ x: 6, y: 92, width: 250, height: 416 })
    expect(holeFor(element({ top: 2000 }), [], screen)).toBeNull()
  })

  it('scrolls only when it is outside the free part of the screen', () => {
    const free = { top: 60, bottom: 560 }
    expect(scrollOffset({ top: 100, height: 200 }, free)).toBe(0)
    expect(scrollOffset({ top: 900, height: 100 }, free)).toBe(640)
    expect(scrollOffset({ top: 300, height: 900 }, free)).toBe(240)
  })

  it('is a hole in the shade', () => {
    expect(scrimPath(screen, null)).toBe('M0 0H1440V900H0Z')
    expect(scrimPath(screen, { x: 10, y: 10, width: 100, height: 40 })).toContain('M24 10H96')
  })
})
