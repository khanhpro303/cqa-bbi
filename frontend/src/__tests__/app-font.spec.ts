/// <reference types="node" />
import { existsSync, readFileSync, readdirSync, statSync } from 'node:fs'
import { dirname, join, relative, resolve } from 'node:path'
import { describe, expect, it } from 'vitest'

// The whole app uses one text font, Google Sans, set in one place
// (--cqa-font). These checks keep a new screen, chart or static page from
// falling back to another font.

const root = resolve(process.cwd(), 'src')
const read = (path: string) => readFileSync(resolve(process.cwd(), path), 'utf8')
const stylesheet = '/assets/fonts/google-sans-v14.css'

function sources(dir: string): string[] {
  return readdirSync(dir).flatMap((name) => {
    const path = join(dir, name)
    if (statSync(path).isDirectory()) return name === '__tests__' ? [] : sources(path)
    return /\.(vue|css|ts)$/.test(name) ? [path] : []
  })
}

describe('app font', () => {
  it('puts Google Sans first and hands it to Vuetify', () => {
    const css = read('src/styles/surfaces.css')
    expect(css).toMatch(/--cqa-font: 'Google Sans', /)
    expect(css).toContain('--v-font-body: var(--cqa-font);')
    expect(css).toContain('--v-font-heading: var(--cqa-font);')
  })

  it('ships every font file the stylesheet and the preload name', () => {
    const css = read(`public${stylesheet}`)
    const files = [...css.matchAll(/url\('([^']+)'\)/g)].map(m => join(dirname(`public${stylesheet}`), m[1]!))
    expect(files).toHaveLength(2)
    const preload = read('index.html').match(/rel="preload" href="([^"]+\.woff2)"[^>]*crossorigin/)?.[1]
    for (const file of [...files, `public${preload}`]) expect(existsSync(resolve(process.cwd(), file)), file).toBe(true)
  })

  it('is linked by the app and by the pages served outside it', () => {
    for (const page of ['index.html', 'public/privacy-policy.html', '../backend/mcp/oauth.go']) {
      expect(read(page), page).toContain(`<link rel="stylesheet" href="${stylesheet}"`)
    }
  })

  it('is not overridden by a component: only code and icons name another font', () => {
    const allowed = /^(inherit|var\(--cqa-font\)|var\(--v-font-(body|heading),.*|'Material Design Icons'|.*\bmonospace)$/
    const offenders = sources(root).flatMap(file =>
      [...readFileSync(file, 'utf8').matchAll(/^\s*(?:[^\n]*[{;]\s*)?font-family:\s*([^;}\n]+)/gm)]
        .map(m => m[1]!.trim())
        .filter(value => !allowed.test(value))
        .map(value => `${relative(root, file)}: ${value}`))
    expect(offenders).toEqual([])
  })

  it('reaches every chart, which draws its text on a canvas', () => {
    const charts = sources(root).filter(file =>
      !file.endsWith('chart-font.ts') && /from 'chart\.js'/.test(readFileSync(file, 'utf8')))
    expect(charts.length).toBeGreaterThan(0)
    expect(charts.filter(file => !/plugins\/chart-font'/.test(readFileSync(file, 'utf8')))
      .map(file => relative(root, file))).toEqual([])
  })
})
