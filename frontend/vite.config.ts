import { readdirSync, readFileSync } from 'node:fs'
import { join } from 'node:path'
import { fileURLToPath } from 'node:url'
import { defineConfig, type Plugin } from 'vite'
import vue from '@vitejs/plugin-vue'
import vuetify from 'vite-plugin-vuetify'

// pdf.js fetches its image decoders, fonts and character maps by URL while it
// draws. They are served from the app itself, in a folder named by version
// because /assets is cached for good.
function pdfjsAssets(): Plugin {
  const root = fileURLToPath(new URL('./node_modules/pdfjs-dist/', import.meta.url))
  const { version } = JSON.parse(readFileSync(join(root, 'package.json'), 'utf8')) as { version: string }
  const base = `assets/pdfjs-${version}/`
  const dirs = ['wasm', 'cmaps', 'standard_fonts', 'iccs']
  // quickjs runs scripts inside a PDF; previews run none.
  const files = dirs.flatMap(dir => readdirSync(join(root, dir)).filter(f => !f.startsWith('quickjs')).map(f => `${dir}/${f}`))
  const id = 'virtual:pdfjs-assets'
  return {
    name: 'pdfjs-assets',
    resolveId: source => source === id ? `\0${id}` : undefined,
    load: source => source === `\0${id}` ? `export const PDFJS_ASSETS = ${JSON.stringify(`/${base}`)}` : undefined,
    generateBundle() {
      for (const file of files) this.emitFile({ type: 'asset', fileName: base + file, source: readFileSync(join(root, file)) })
    },
    configureServer(server) {
      server.middlewares.use(`/${base}`, (req, res, next) => {
        const file = files.find(f => `/${f}` === decodeURIComponent((req.url || '').split('?')[0]))
        if (!file) return next()
        const type = file.endsWith('.js') ? 'text/javascript' : file.endsWith('.wasm') ? 'application/wasm' : 'application/octet-stream'
        res.setHeader('Content-Type', type)
        res.end(readFileSync(join(root, file)))
      })
    },
  }
}

export default defineConfig({
  plugins: [
    pdfjsAssets(),
    vue(),
    vuetify({ autoImport: true }),
  ],
  server: {
    port: 3000,
    proxy: {
      '/api': {
        target: 'http://localhost:8080',
        changeOrigin: true,
      },
      '/oauth': {
        target: 'http://localhost:8080',
        changeOrigin: true,
      },
      '/mcp': {
        target: 'http://localhost:8080',
        changeOrigin: true,
      },
    },
  },
})
