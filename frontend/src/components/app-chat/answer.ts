/**
 * An answer as it is shown. The text is cleaned by the same markdown renderer
 * as the reports; what is added here is only built from it, never read as code.
 */
import { renderMarkdown } from '../artifacts/artifactKinds'

const KEPT = new Set(['href', 'src', 'alt', 'title', 'align', 'colspan', 'rowspan', 'start'])

export function renderAnswer(text: string, words: { copyTable: string }): string {
  const page = document.createElement('template')
  page.innerHTML = renderMarkdown(text)
  // HTML in an answer cannot dress up as a part of the app.
  for (const element of page.content.querySelectorAll('*')) {
    for (const { name } of [...element.attributes]) if (!KEPT.has(name)) element.removeAttribute(name)
  }
  for (const link of page.content.querySelectorAll('a')) {
    const url = target(link.getAttribute('href'))
    if (!url) { link.replaceWith(...link.childNodes); continue }
    if (inApp(url)) { link.setAttribute('href', url.pathname + url.search + url.hash); link.dataset.inApp = ''; continue }
    link.target = '_blank'
    link.rel = 'noopener noreferrer'
    // The words of a link can say anything: show where it leads.
    if (url.host && !link.textContent?.includes(url.host)) {
      const host = document.createElement('small')
      host.textContent = ` (${url.host})`
      link.append(host)
    }
  }
  for (const table of page.content.querySelectorAll('table')) {
    const frame = document.createElement('div'), scroll = document.createElement('div'), button = document.createElement('button')
    frame.className = 'answer-table'
    scroll.className = 'answer-table__scroll'
    scroll.tabIndex = 0
    button.type = 'button'
    button.dataset.copyTable = ''
    button.textContent = words.copyTable
    table.replaceWith(frame)
    scroll.append(table)
    frame.append(scroll, button)
  }
  return page.innerHTML
}

function target(href: string | null): URL | null {
  if (!href) return null
  try {
    const url = new URL(href, window.location.origin)
    return ['http:', 'https:', 'mailto:', 'tel:'].includes(url.protocol) ? url : null
  } catch {
    return null
  }
}
/** A page of this app, not a file or an address of its API. */
const inApp = (url: URL) => url.origin === window.location.origin && !url.pathname.startsWith('/api/')

/** Rows and columns as a spreadsheet takes them. */
export function tableText(table: HTMLTableElement): string {
  return [...table.rows].map(row => [...row.cells].map(cell => (cell.textContent ?? '').replace(/\s+/g, ' ').trim()).join('\t')).join('\n')
}
