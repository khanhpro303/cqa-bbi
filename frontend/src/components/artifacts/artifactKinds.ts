// How the artifact panel names, fetches and renders a file: an agent's
// artifact or an attachment of a message. The server reads every file into
// one of these preview kinds (package artifactview), so a new store of files
// needs no new renderer.
import { marked } from 'marked'
import DOMPurify, { type DOMPurify as Purifier } from 'dompurify'
import api from '../../api'
import type { ArtifactRef } from '../../stores/artifactPanel'

export type ArtifactKind = 'markdown' | 'text' | 'code' | 'table' | 'html' | 'image' | 'pdf' | 'docx' | 'binary'

export interface ArtifactTable {
  name?: string
  columns: string[]
  rows: string[][]
  total_rows: number
}

export interface ArtifactPreview {
  kind: ArtifactKind
  name: string
  content_type: string
  size: number
  language?: string
  text?: string
  tables?: ArtifactTable[]
  truncated?: boolean
  too_large?: boolean
}

// kindOf mirrors the server's artifactview.KindOf, for icons before the
// preview loads.
export function kindOf(name: string, contentType = ''): ArtifactKind {
  const media = contentType.split(';')[0].trim().toLowerCase()
  const dot = name.lastIndexOf('.')
  const ext = dot >= 0 ? name.slice(dot).toLowerCase() : ''
  if (media === 'text/markdown' || ext === '.md' || ext === '.markdown') return 'markdown'
  if (media === 'text/csv' || ext === '.csv' || ext === '.xlsx' || media.includes('spreadsheetml')) return 'table'
  if (media.includes('wordprocessingml.document') || ext === '.docx') return 'docx'
  if (media === 'application/pdf' || ext === '.pdf') return 'pdf'
  if (media === 'text/html' || ext === '.html' || ext === '.htm') return 'html'
  if (media === 'application/json' || ext === '.json') return 'code'
  if (media.startsWith('image/') || ['.png', '.jpg', '.jpeg', '.gif', '.webp'].includes(ext)) return 'image'
  if (media.startsWith('text/') || ext === '.txt' || ext === '.log') return 'text'
  return 'binary'
}

const icons: Record<ArtifactKind, string> = {
  markdown: 'mdi-file-document-outline',
  text: 'mdi-file-document-outline',
  code: 'mdi-code-json',
  table: 'mdi-table-large',
  html: 'mdi-file-chart-outline',
  image: 'mdi-file-image-outline',
  pdf: 'mdi-file-pdf-box',
  docx: 'mdi-file-word-outline',
  binary: 'mdi-file-outline',
}

export function artifactIcon(a: Pick<ArtifactRef, 'name' | 'contentType'>): string {
  return icons[kindOf(a.name, a.contentType)]
}

// The words for a kind: an i18n key (art_kind_*).
export function kindKey(a: Pick<ArtifactRef, 'name' | 'contentType'>): string {
  const ext = a.name.includes('.') ? a.name.slice(a.name.lastIndexOf('.') + 1).toLowerCase() : ''
  if (ext === 'xlsx') return 'art_kind_xlsx'
  if (ext === 'csv') return 'art_kind_csv'
  return `art_kind_${kindOf(a.name, a.contentType)}`
}

export function formatSize(bytes?: number): string {
  if (!bytes) return ''
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`
  return `${(bytes / 1024 / 1024).toFixed(1)} MB`
}

function url(a: ArtifactRef): string {
  return `/tenants/${encodeURIComponent(a.tenantId)}${a.href}`
}

export async function loadPreview(a: ArtifactRef): Promise<ArtifactPreview> {
  const { data } = await api.get<ArtifactPreview>(url(a), { params: { view: 1 } })
  return data
}

export async function loadBlob(a: ArtifactRef): Promise<Blob> {
  const { data } = await api.get<Blob>(url(a), { responseType: 'blob' })
  return data
}

export async function downloadArtifact(a: ArtifactRef): Promise<void> {
  const blob = await loadBlob(a)
  const link = document.createElement('a')
  link.href = URL.createObjectURL(blob)
  link.download = a.name
  link.click()
  setTimeout(() => URL.revokeObjectURL(link.href), 1000)
}

// safeHref is the server's rule (agentsession.SafeHref): a path under the
// tenant API with no scheme, host or query, and no segment that is, or
// decodes to, "." or ".." or holds a slash (a URL parser reads %2e%2e as "..").
export function safeHref(href: string): boolean {
  if (!/^\/[A-Za-z0-9._~%-]+(\/[A-Za-z0-9._~%-]+)*$/.test(href)) return false
  return href.slice(1).split('/').every(seg => {
    let dec: string
    try {
      dec = decodeURIComponent(seg)
    } catch {
      return false
    }
    return dec !== '.' && dec !== '..' && !/[/\\]/.test(dec)
  })
}

// A stored attachment of a message as an artifact. localPath is
// {tenant}/{conversation}/…/{file}; the server serves it to people who may
// read messages. Null for a path of another shape or a kind with no preview.
export function artifactOfMessageFile(name: string, localPath = ''): ArtifactRef | null {
  const segments = localPath.split('/')
  if (segments.length < 3 || segments.some(s => !s || s === '.' || s === '..')) return null
  if (kindOf(name) === 'binary') return null
  const [tenantId, ...rest] = segments
  return { id: localPath, name, tenantId, href: `/message-files/${rest.map(encodeURIComponent).join('/')}` }
}

// A session step of kind "artifact" carries the artifact in its input.
export function artifactOfEvent(
  event: { id: string, kind: string, at?: string, name?: string, input?: unknown },
  tenantId: string,
): ArtifactRef | null {
  if (event.kind !== 'artifact' || !event.input || typeof event.input !== 'object') return null
  const raw = event.input as Record<string, unknown>
  const href = typeof raw.href === 'string' ? raw.href : ''
  const id = typeof raw.id === 'string' ? raw.id : ''
  if (!id || !safeHref(href)) return null
  return {
    id,
    name: typeof raw.name === 'string' && raw.name ? raw.name : event.name || id,
    contentType: typeof raw.content_type === 'string' ? raw.content_type : undefined,
    size: typeof raw.size === 'number' ? raw.size : undefined,
    href,
    tenantId,
    at: event.at,
  }
}

// The frame of an html artifact: no script runs and no form sends
// (sandbox), nothing loads from outside and no <base> redirects its links
// (CSP), so a report reaches neither the app nor the web by itself. A link
// opens only when the person clicks it, in a new tab, as in a document.
export const HTML_CSP = "default-src 'none'; style-src 'unsafe-inline'; img-src data:; font-src data:; form-action 'none'; base-uri 'none'"

// The policy goes in a head of our own, ahead of anything the report holds:
// a policy outside the first head is ignored, and the parser folds the
// report's own <html>/<head> into this document (its styles still apply).
// A frame does not get the app's scrollbar, so it brings its own, in a gray that
// reads on a light and on a dark report.
const FRAME_SCROLLBAR = '::-webkit-scrollbar{width:8px;height:8px}::-webkit-scrollbar-track,::-webkit-scrollbar-corner{background:transparent}'
  + '::-webkit-scrollbar-thumb{background:rgba(128,128,128,.4) padding-box;border:2px solid transparent;border-radius:999px}'
  + '::-webkit-scrollbar-thumb:hover{background-color:rgba(128,128,128,.65)}'
  + '@supports not selector(::-webkit-scrollbar){*{scrollbar-width:thin;scrollbar-color:rgba(128,128,128,.4) transparent}}'

export function framedHTML(html: string): string {
  const meta = `<meta http-equiv="Content-Security-Policy" content="${HTML_CSP}"><meta charset="utf-8"><base target="_blank"><style>${FRAME_SCROLLBAR}</style>`
  return `<!doctype html><html><head>${meta}</head><body>${html}</body></html>`
}

// A sanitizer of its own: its hook leaves other uses of DOMPurify alone.
let purifier: Purifier | null = null

function sanitizer(): Purifier {
  if (!purifier) {
    purifier = DOMPurify(window)
    purifier.addHook('afterSanitizeAttributes', node => {
      // Links in a document open outside the app.
      if (node.tagName === 'A' && node.getAttribute('href')) {
        node.setAttribute('target', '_blank')
        node.setAttribute('rel', 'noopener noreferrer')
      }
      // Opening a document loads nothing from outside: an image is inline
      // (data:) or not shown, so a document cannot call home with what it read.
      if (node.tagName === 'IMG' && !/^data:image\//i.test(node.getAttribute('src') || '')) node.remove()
    })
  }
  return purifier
}

// renderMarkdown is a markdown artifact as safe HTML: no script, no style,
// no form.
export function renderMarkdown(text: string): string {
  const html = marked.parse(text, { async: false, gfm: true, breaks: true }) as string
  return sanitizer().sanitize(html, {
    USE_PROFILES: { html: true },
    // Nothing that fetches on its own: no media, frames or styles (a style
    // attribute can load url(...)), and no attribute that names a resource
    // besides <a href> and an inline <img src>.
    FORBID_TAGS: ['style', 'form', 'input', 'button', 'textarea', 'select', 'video', 'audio', 'source', 'track', 'picture', 'iframe', 'object', 'embed', 'link', 'meta', 'base'],
    FORBID_ATTR: ['style', 'srcset', 'poster', 'background', 'ping', 'action', 'formaction', 'xlink:href'],
  })
}
