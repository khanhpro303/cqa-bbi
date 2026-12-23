import { describe, expect, it } from 'vitest'
import { centerCrop, maxZoom, moveCrop, rotateCrop, zoomOf } from '../utils/avatarCrop'

const photo = { width: 1600, height: 1000 }
const middle = { x: 0.5, y: 0.5, spread: 1 }

describe('avatar crop', () => {
  it('starts with the largest square in the middle', () => {
    expect(centerCrop(photo)).toEqual({ x: 300, y: 0, size: 1000 })
    expect(zoomOf(photo, centerCrop(photo))).toBe(1)
  })

  it('moves the photo with the pointer and stops at its edges', () => {
    const start = centerCrop(photo)
    expect(moveCrop(photo, start, middle, { ...middle, x: 0.6 })).toEqual({ x: 200, y: 0, size: 1000 })
    expect(moveCrop(photo, start, middle, { ...middle, x: 5, y: -5 })).toEqual({ x: 0, y: 0, size: 1000 })
    expect(moveCrop(photo, start, middle, { ...middle, x: -5 })).toEqual({ x: 600, y: 0, size: 1000 })
  })

  it('keeps the held point under the pointer while zooming', () => {
    const start = { x: 300, y: 200, size: 500 }
    const at = { x: 0.25, y: 0.75, spread: 1 }
    const next = moveCrop(photo, start, at, { ...at, spread: 2 })
    expect(next.size).toBe(250)
    expect(next.x + at.x * next.size).toBeCloseTo(start.x + at.x * start.size)
    expect(next.y + at.y * next.size).toBeCloseTo(start.y + at.y * start.size)
  })

  it('never shows past the photo or zooms into a blur', () => {
    const start = centerCrop(photo)
    expect(moveCrop(photo, start, middle, { ...middle, spread: 0.1 })).toEqual(start)
    expect(zoomOf(photo, moveCrop(photo, start, middle, { ...middle, spread: 100 }))).toBeCloseTo(8)
    expect(maxZoom({ width: 192, height: 400 })).toBe(2)
    expect(maxZoom({ width: 40, height: 40 })).toBe(1)
  })

  it('keeps the same piece when the photo turns', () => {
    const crop = { x: 100, y: 50, size: 300 }
    const once = rotateCrop(photo, crop)
    expect(once).toEqual({ x: 650, y: 100, size: 300 })
    const turned = { width: photo.height, height: photo.width }
    const back = rotateCrop(turned, rotateCrop(photo, rotateCrop(turned, once)))
    expect(back).toEqual(crop)
  })
})
