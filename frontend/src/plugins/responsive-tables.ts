/*
 * Gives every plain <v-table> what the mobile card layout in styles/mobile.css
 * needs: a data-label on each cell (copied from its column header) and the
 * cqa-card-table class on the table. One observer for the whole app, so pages
 * do not have to opt in, and tables that Vue re-renders are labelled again.
 * A table with .cqa-keep-table is left alone.
 */
const TABLE_SELECTOR = '.v-table:not(.cqa-keep-table)'

function headerLabels(table: HTMLTableElement): string[] {
  const headRows = table.querySelectorAll(':scope > thead > tr')
  const head = headRows[headRows.length - 1]
  if (!head) return []
  const labels: string[] = []
  for (const th of Array.from(head.children) as HTMLTableCellElement[]) {
    const span = Math.max(1, th.colSpan || 1)
    const text = (th.textContent || '').replace(/\s+/g, ' ').trim()
    for (let i = 0; i < span; i++) labels.push(i === 0 ? text : '')
  }
  return labels
}

export function labelTable(root: Element) {
  const table = root.querySelector<HTMLTableElement>(':scope > .v-table__wrapper > table')
  if (!table) return
  const labels = headerLabels(table)
  if (!labels.length) return
  for (const row of Array.from(table.querySelectorAll(':scope > tbody > tr'))) {
    let col = 0
    for (const cell of Array.from(row.children) as HTMLTableCellElement[]) {
      const span = Math.max(1, cell.colSpan || 1)
      if (span === 1) {
        const label = labels[col] || ''
        if (cell.dataset.label !== label) cell.dataset.label = label
      } else if (cell.dataset.label !== undefined) {
        delete cell.dataset.label
      }
      col += span
    }
  }
  if (!root.classList.contains('cqa-card-table')) root.classList.add('cqa-card-table')
}

function tablesIn(node: Node, out: Set<Element>) {
  if (!(node instanceof Element)) return
  const own = node.closest(TABLE_SELECTOR)
  if (own) out.add(own)
  node.querySelectorAll(TABLE_SELECTOR).forEach(el => out.add(el))
}

export function installResponsiveTables(doc: Document = document) {
  const pending = new Set<Element>()
  let scheduled = false
  const flush = () => {
    scheduled = false
    const batch = Array.from(pending)
    pending.clear()
    for (const el of batch) if (el.isConnected) labelTable(el)
  }
  const schedule = () => {
    if (scheduled) return
    scheduled = true
    requestAnimationFrame(flush)
  }
  const observer = new MutationObserver((mutations) => {
    for (const m of mutations) {
      if (m.type === 'characterData') {
        if (m.target.parentNode) tablesIn(m.target.parentNode, pending)
      } else {
        // attribute writes made by labelTable itself (data-label, class) must not loop
        if (m.type === 'attributes') continue
        m.addedNodes.forEach(n => tablesIn(n, pending))
        if (m.target instanceof Element) tablesIn(m.target, pending)
      }
    }
    if (pending.size) schedule()
  })
  observer.observe(doc.body, { childList: true, subtree: true, characterData: true })
  doc.querySelectorAll(TABLE_SELECTOR).forEach(el => pending.add(el))
  if (pending.size) schedule()
  return () => observer.disconnect()
}
