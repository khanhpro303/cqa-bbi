// @vitest-environment happy-dom
import { describe, expect, it } from 'vitest'
import { labelTable } from '../plugins/responsive-tables'

function tableRoot(html: string) {
  const root = document.createElement('div')
  root.className = 'v-table'
  root.innerHTML = `<div class="v-table__wrapper"><table>${html}</table></div>`
  document.body.appendChild(root)
  return root
}

describe('labelTable', () => {
  it('copies each column header onto the cells below it and marks the table as cards', () => {
    const root = tableRoot(`
      <thead><tr><th>Tên</th><th>Email</th><th></th></tr></thead>
      <tbody><tr><td>An</td><td>an@bbi.vn</td><td><button>x</button></td></tr></tbody>`)
    labelTable(root)
    const cells = Array.from(root.querySelectorAll('td'))
    expect(cells.map(c => c.dataset.label)).toEqual(['Tên', 'Email', ''])
    expect(root.classList.contains('cqa-card-table')).toBe(true)
  })

  it('keeps labels aligned after a colspan cell and leaves spanning cells unlabelled', () => {
    const root = tableRoot(`
      <thead><tr><th>A</th><th>B</th><th>C</th></tr></thead>
      <tbody>
        <tr><td colspan="2">Chi tiết</td><td>c1</td></tr>
        <tr><td colspan="3">Không có dữ liệu</td></tr>
      </tbody>`)
    labelTable(root)
    const [spanA, last, empty] = Array.from(root.querySelectorAll('td'))
    expect(spanA.dataset.label).toBeUndefined()
    expect(last.dataset.label).toBe('C')
    expect(empty.dataset.label).toBeUndefined()
  })

  it('does nothing for a table without a header', () => {
    const root = tableRoot('<tbody><tr><td>x</td></tr></tbody>')
    labelTable(root)
    expect(root.classList.contains('cqa-card-table')).toBe(false)
  })
})
