// Geometry of the avatar cropper. The frame is a square of side 1; a crop is the
// square of the photo, in photo pixels, that fills it.

export interface Photo { width: number; height: number }
export interface Crop { x: number; y: number; size: number }
/** Where fingers or the mouse are, in frame units, and how far apart they are. */
export interface Grip { x: number; y: number; spread: number }

const MAX_ZOOM = 8
const MIN_CROP = 96 // pixels: a smaller piece only shows blur

const clamp = (value: number, low: number, high: number) => Math.min(high, Math.max(low, value))

/** Zoom 1 shows the largest square the photo has. */
export function maxZoom({ width, height }: Photo): number {
  return clamp(Math.min(width, height) / MIN_CROP, 1, MAX_ZOOM)
}

export function zoomOf(photo: Photo, crop: Crop): number {
  return Math.min(photo.width, photo.height) / crop.size
}

export function centerCrop({ width, height }: Photo): Crop {
  const size = Math.min(width, height)
  return { x: (width - size) / 2, y: (height - size) / 2, size }
}

/**
 * Drag, pinch, wheel and slider are one move: the point of the photo held at
 * `from` goes to `to`, and spreading the fingers zooms in. The frame always
 * stays full of photo.
 */
export function moveCrop(photo: Photo, crop: Crop, from: Grip, to: Grip): Crop {
  const largest = Math.min(photo.width, photo.height)
  const size = clamp(crop.size * (from.spread / to.spread), largest / maxZoom(photo), largest)
  return {
    x: clamp(crop.x + from.x * crop.size - to.x * size, 0, photo.width - size),
    y: clamp(crop.y + from.y * crop.size - to.y * size, 0, photo.height - size),
    size,
  }
}

/** The same piece of the photo after the photo is turned a quarter clockwise. */
export function rotateCrop(photo: Photo, crop: Crop): Crop {
  return { x: photo.height - crop.y - crop.size, y: crop.x, size: crop.size }
}
