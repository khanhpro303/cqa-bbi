/// <reference types="node" />
import { readFileSync, readdirSync, statSync } from 'node:fs'
import { join, resolve } from 'node:path'
import { describe, expect, it } from 'vitest'
import mainSource from '../main.ts?raw'

// Vuetify 4 dropped the Vuetify 3 text classes (text-caption, text-body-2,
// text-subtitle-2, text-h6...), so every caption and hint rendered at the
// body size (user report 2026-12-07). styles/typography-legacy.css brings
// them back; these checks keep every such class used in a template defined.

const root = resolve(process.cwd(), 'src')
const legacyCss = readFileSync(join(root, 'styles/typography-legacy.css'), 'utf8')
const vuetifyCss = readFileSync(resolve(process.cwd(), 'node_modules/vuetify/lib/styles/main.css'), 'utf8')

function vueFiles(dir: string): string[] {
  return readdirSync(dir).flatMap((name) => {
    const path = join(dir, name)
    if (statSync(path).isDirectory()) return name === '__tests__' ? [] : vueFiles(path)
    return name.endsWith('.vue') ? [path] : []
  })
}

const legacy = /^text-(?:(?:sm|md|lg|xl|xxl)-)?(?:h[1-6]|subtitle-[12]|body-[12]|caption|overline|button)$/

describe('Vuetify 3 typography classes', () => {
  it('defines every Vuetify 3 text class a template uses', () => {
    const used = new Set<string>()
    for (const file of vueFiles(root)) {
      const source = readFileSync(file, 'utf8')
      for (const match of source.matchAll(/\bclass="([^"]*)"/g)) {
        for (const token of match[1].split(/\s+/)) if (legacy.test(token)) used.add(token)
      }
      for (const match of source.matchAll(/'(text-[a-z0-9-]+)'/g)) if (legacy.test(match[1])) used.add(match[1])
    }
    expect(used.size).toBeGreaterThan(5)
    const missing = [...used].filter(c => !new RegExp(`\\.${c}\\b`).test(legacyCss))
    expect(missing).toEqual([])
  })

  it('does not clash with classes Vuetify itself defines', () => {
    const defined = [...legacyCss.matchAll(/\.(text-[a-z0-9-]+)\s*[{,]/g)].map(m => m[1])
    expect(defined).toContain('text-caption')
    expect(defined.filter(c => new RegExp(`\\.${c}[\\s{,:]`).test(vuetifyCss))).toEqual([])
  })

  it('sits in Vuetify typography layer and loads after Vuetify, which declares the layer order', () => {
    expect(legacyCss).toContain('@layer vuetify-utilities.typography')
    expect(vuetifyCss).toMatch(/@layer vuetify-utilities \{\s*@layer theme-base;\s*@layer typography;\s*@layer helpers;/)
    const vuetifyIdx = mainSource.indexOf("import vuetify from './plugins/vuetify'")
    const typographyIdx = mainSource.indexOf("import './styles/typography-legacy.css'")
    expect(vuetifyIdx).toBeGreaterThanOrEqual(0)
    expect(typographyIdx).toBeGreaterThan(vuetifyIdx)
  })
})
