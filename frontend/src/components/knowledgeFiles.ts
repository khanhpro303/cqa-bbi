/** How a document looks before it is read: the icon and color of its kind. */
export interface FileKind { icon: string; color: string }

const kinds: [RegExp, FileKind][] = [
  [/\.pdf$/i, { icon: 'mdi-file-pdf-box', color: '#e0474c' }],
  [/\.(docx?|odt|rtf)$/i, { icon: 'mdi-file-word-box', color: '#3a78d8' }],
  [/\.(xlsx?|csv|ods)$/i, { icon: 'mdi-file-excel-box', color: '#2b9a5b' }],
  [/\.(pptx?|odp)$/i, { icon: 'mdi-file-powerpoint-box', color: '#e27a33' }],
  [/\.(png|jpe?g|tiff?|bmp|heic|webp|gif)$/i, { icon: 'mdi-file-image', color: '#9257d6' }],
  [/\.html?$/i, { icon: 'mdi-language-html5', color: '#d9622b' }],
]
const text: FileKind = { icon: 'mdi-text-box-outline', color: '#64748b' }
const sources: Record<string, FileKind> = {
  url: { icon: 'mdi-web', color: '#1593a8' },
  text: { icon: 'mdi-note-text-outline', color: '#8a63d2' },
}

export function fileKind(name: string, source = 'upload'): FileKind {
  return sources[source] ?? kinds.find(([ending]) => ending.test(name))?.[1] ?? text
}

export function fileSize(bytes: number, locale?: string): string {
  const mb = bytes / 1024 ** 2
  return mb >= 1
    ? `${mb.toLocaleString(locale, { maximumFractionDigits: 1 })} MB`
    : `${Math.max(1, Math.round(bytes / 1024)).toLocaleString(locale)} KB`
}
