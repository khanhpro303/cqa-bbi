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

/** Where the file is read from: our copy first, the original address otherwise. */
export function messageFileUrl(file: MessageFile): string {
  return file.local_path ? `/api/v1/files/${file.local_path}` : file.url || ''
}
