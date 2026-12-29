/** A file as a message keeps it: one entry of the JSON in `attachments`. */
export interface MessageFile {
  type?: string
  name?: string
  url?: string
  local_path?: string
}

/** The files of a message; an empty list when it has none or they cannot be read. */
export function messageFiles(raw?: string | null): MessageFile[] {
  if (!raw) return []
  try {
    const files: unknown = JSON.parse(raw)
    return Array.isArray(files) ? files.filter(file => file && typeof file === 'object') : []
  } catch {
    return []
  }
}

export function isImageFile({ type }: MessageFile): boolean {
  const kind = String(type || '').toLowerCase()
  return kind.startsWith('image') || kind === 'photo' || kind === 'gif' || kind === 'sticker'
}

export function isVideoFile(file: MessageFile): boolean {
  const kind = String(file.type || '').toLowerCase()
  // A voice note can come in an .mp4 too.
  if (isImageFile(file) || kind.startsWith('audio') || kind === 'voice') return false
  if (kind.startsWith('video')) return true
  return [file.name, file.local_path, file.url?.split(/[?#]/)[0]].some(isVideoName)
}

export function isVideoName(name: unknown): boolean {
  return typeof name === 'string' && /\.(mp4|mov|webm)$/i.test(name)
}

/** Where the file is read from: our copy first, the original address otherwise. */
export function messageFileUrl(file: MessageFile): string {
  return file.local_path ? `/api/v1/files/${file.local_path}` : file.url || ''
}
