import { defineConfig } from 'vitest/config'
import vue from '@vitejs/plugin-vue'

// Node 25 and later have a localStorage of their own, empty without a file to
// keep it in, and it hides the one of happy-dom. Older versions lack the flag.
const noNodeStorage = '--no-experimental-webstorage'
const execArgv = process.allowedNodeEnvironmentFlags.has(noNodeStorage) ? [noNodeStorage] : []

export default defineConfig({ plugins: [vue()], test: { setupFiles: ['./src/__tests__/setup.ts'], execArgv } })
