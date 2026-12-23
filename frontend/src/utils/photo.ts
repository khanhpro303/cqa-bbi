// Preparing a photo picked from the device, before it is uploaded.

/**
 * Decodes a photo onto a canvas, at most `maxSide` pixels long. The browser also
 * applies the rotation phones store beside the pixels, and can read formats the
 * server cannot. Rejects when the file is not a readable image.
 */
export async function photoToCanvas(file: Blob, maxSide: number): Promise<HTMLCanvasElement> {
  const bitmap = await createImageBitmap(file)
  try {
    const scale = Math.min(1, maxSide / Math.max(bitmap.width, bitmap.height))
    const width = Math.max(1, Math.round(bitmap.width * scale))
    const height = Math.max(1, Math.round(bitmap.height * scale))
    return paint(width, height, context => context.drawImage(bitmap, 0, 0, width, height))
  } finally {
    bitmap.close()
  }
}

/** A new canvas with `draw` on white, since JPEG has no transparency. */
export function paint(width: number, height: number, draw: (context: CanvasRenderingContext2D) => void): HTMLCanvasElement {
  const canvas = document.createElement('canvas')
  canvas.width = width
  canvas.height = height
  const context = canvas.getContext('2d')
  if (!context) throw new Error('canvas_unavailable')
  context.fillStyle = '#fff'
  context.fillRect(0, 0, width, height)
  context.imageSmoothingQuality = 'high'
  draw(context)
  return canvas
}

export function canvasToJpeg(canvas: HTMLCanvasElement): Promise<Blob> {
  return new Promise((resolve, reject) => {
    canvas.toBlob(blob => (blob ? resolve(blob) : reject(new Error('encode_failed'))), 'image/jpeg', 0.9)
  })
}
