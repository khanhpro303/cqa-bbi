import api from '../../api'
import { canvasToJpeg, photoToCanvas } from '../../utils/photo'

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

/** Shrinks a picked photo before upload. */
export async function prepareBannerUpload(file: Blob): Promise<Blob> {
  return canvasToJpeg(await photoToCanvas(file, UPLOAD_SIDE))
}
