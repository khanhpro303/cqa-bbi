import { readdirSync, readFileSync } from 'node:fs'
import { createRequire } from 'node:module'
import { join } from 'node:path'
import { fileURLToPath } from 'node:url'
import { expect, it } from 'vitest'

// An icon name the installed font lacks renders as an empty box, and a
// button with only that icon and text-variant styling looks broken (it
// happened to "Remove webhook"). Every literal mdi-* name in the dropship
// screens must exist in @mdi/font.
const css = readFileSync(createRequire(import.meta.url).resolve('@mdi/font/css/materialdesignicons.css'), 'utf8')
const known = new Set([...css.matchAll(/\.mdi-([a-z0-9-]+)::before/g)].map(match => match[1]))
// Font utility classes, not glyphs.
const utilities = new Set(['spin'])

function sources() {
  const dir = fileURLToPath(new URL('../components/dropship/', import.meta.url))
  return [
    fileURLToPath(new URL('../views/Dropship.vue', import.meta.url)),
    fileURLToPath(new URL('../components/CarrierLogo.vue', import.meta.url)),
    ...readdirSync(dir).filter(name => /\.(vue|ts)$/.test(name)).map(name => join(dir, name)),
  ]
}

it('uses only icons the installed MDI font has', () => {
  const missing = sources().flatMap(path => [...readFileSync(path, 'utf8').matchAll(/mdi-([a-z0-9]+(?:-[a-z0-9]+)*)/g)]
    .map(match => match[1])
    .filter(name => !known.has(name) && !utilities.has(name))
    .map(name => `${path.split('/src/')[1]}: mdi-${name}`))
  expect(known.size).toBeGreaterThan(1000)
  expect(missing).toEqual([])
})
