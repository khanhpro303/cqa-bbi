import api from '../../api'

// Uploaded photos need the sign-in header, which <img src> cannot send, so they
// are fetched once and shown from memory. Shared by every place that shows them.
const photos = new Map<string, Promise<string>>()

export function loadBannerPhoto(path: string): Promise<string> {
  let photo = photos.get(path)
  if (!photo) {
    photo = api.get<Blob>(path, { responseType: 'blob' }).then(({ data }) => URL.createObjectURL(data))
    photos.set(path, photo)
    photo.catch(() => photos.delete(path))
  }
  return photo
}

const UPLOAD_SIDE = 2560

/**
 * Shrinks a picked photo before upload. The browser also applies the rotation
 * phones store beside the pixels, and can read formats the server cannot.
 */
export async function prepareBannerUpload(file: Blob): Promise<Blob> {
  const bitmap = await createImageBitmap(file)
  try {
    const scale = Math.min(1, UPLOAD_SIDE / Math.max(bitmap.width, bitmap.height))
    const canvas = document.createElement('canvas')
    canvas.width = Math.max(1, Math.round(bitmap.width * scale))
    canvas.height = Math.max(1, Math.round(bitmap.height * scale))
    const context = canvas.getContext('2d')
    if (!context) throw new Error('canvas_unavailable')
    context.fillStyle = '#fff'
    context.fillRect(0, 0, canvas.width, canvas.height)
    context.drawImage(bitmap, 0, 0, canvas.width, canvas.height)
    return await new Promise((resolve, reject) => {
      canvas.toBlob(blob => (blob ? resolve(blob) : reject(new Error('encode_failed'))), 'image/jpeg', 0.9)
    })
  } finally {
    bitmap.close()
  }
}
