import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { describe, expect, it } from 'vitest'

describe('floating labels at the top of a tab', () => {
  it('lets every tab window show them and only clips the sideways slide', () => {
    const css = readFileSync(resolve(process.cwd(), 'src/styles/surfaces.css'), 'utf8')
    expect(css).toMatch(/\.v-window:not\(\.v-carousel\) \{ overflow: visible; overflow-x: clip; \}/)
  })
})
