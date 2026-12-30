import { spawn } from 'node:child_process'
import { once } from 'node:events'
import { createRequire } from 'node:module'
import { dirname, join } from 'node:path'
import { createInterface } from 'node:readline'
import { setTimeout as delay } from 'node:timers/promises'
import { fileURLToPath } from 'node:url'

const require = createRequire(import.meta.url)
const cli = join(dirname(require.resolve('@playwright/mcp/package.json')), 'cli.js')
const keepAliveMs = 20000
const remoteGuard = fileURLToPath(new URL('./remote-guard.cjs', import.meta.url))

export class BrowserCleanupError extends Error {}

// Arguments for a Chromium that runs beside this process.
function localBrowser(config, profile) {
  const args = [
    '--browser', 'chromium',
    '--headless',
    '--sandbox',
    '--user-data-dir', profile,
    '--allowed-origins', config.origins.join(';'),
  ]
  if (config.proxyURL) {
    args.push('--proxy-server', config.proxyURL, '--proxy-bypass', '<-loopback>')
  }
  if (config.testExecutable) {
    args.push('--executable-path', config.testExecutable)
  }
  return args
}

// The address grants control of the browser, and so does the key, so keep both
// out of the process list. The egress proxy can't see this browser:
// remote-guard.cjs applies the same websites inside it.
export function remoteEnv({ origins, remote }) {
  return {
    PLAYWRIGHT_MCP_CDP_ENDPOINT: remote.endpoint,
    BROWSER_MCP_REMOTE_ORIGINS: JSON.stringify(origins),
    ...(remote.authorization ? { PLAYWRIGHT_MCP_CDP_HEADERS: 'Authorization: ' + remote.authorization } : {}),
    ...(remote.keepAlive ? { BROWSER_MCP_REMOTE_KEEP_ALIVE_MS: String(keepAliveMs) } : {}),
  }
}

export async function launchPlaywright(config, { profile, output }) {
  const args = [
    cli,
    '--host', '127.0.0.1',
    '--port', '0',
    '--output-dir', output,
    '--output-max-size', '16777216',
    '--ignore-roots',
    '--block-service-workers',
    '--no-webmcp',
    '--shared-browser-context',
    '--image-responses', 'omit',
    '--codegen', 'none',
    '--redact-url-params', 'code,token,access_token,id_token,refresh_token,api_key,key,session,password',
    '--timeout-navigation', '15000',
    '--timeout-action', '5000',
    '--idle-timeout', '0',
    ...(config.remote ? ['--init-page', remoteGuard] : localBrowser(config, profile)),
  ]

  // Every child needs its profile and Docker's fixed browser installation. Keep
  // application credentials and launcher authentication outside its environment.
  const env = Object.fromEntries(
    ['PATH', 'LANG', 'LC_ALL', 'TMPDIR', 'PLAYWRIGHT_BROWSERS_PATH'].flatMap((key) =>
      process.env[key] === undefined ? [] : [[key, process.env[key]]],
    ),
  )
  env.HOME = profile
  if (config.remote) Object.assign(env, remoteEnv(config))
  const child = spawn(process.execPath, args, {
    cwd: output,
    detached: true,
    env,
    stdio: ['ignore', 'ignore', 'pipe'],
  })
  const exited = new Promise((resolve) => {
    child.once('error', () => resolve(true))
    // A remote browser leaves no process or profile lock behind.
    child.once('exit', (code, signal) => resolve(!!config.remote || code === 0 && !signal))
  })
  const killGroup = (signal) => {
    if (child.pid) {
      try {
        process.kill(-child.pid, signal)
      } catch (error) {
        if (error.code !== 'ESRCH') throw error
      }
    }
  }
  let closing
  const stop = () => closing ??= (async () => {
    killGroup('SIGTERM')
    const graceful = await Promise.race([exited, delay(5000, false, { ref: false })])
    if (!graceful) {
      killGroup('SIGKILL')
      if (config.remote) return
      throw new BrowserCleanupError('Playwright MCP did not complete browser cleanup')
    }
  })()

  const lines = createInterface({ input: child.stderr })
  async function waitForPort() {
    for await (const line of lines) {
      const match = /^Listening on http:\/\/(?:localhost|127\.0\.0\.1):(\d+)\s*$/.exec(line)
      if (match && Number(match[1]) > 0) return Number(match[1])
    }
    throw new Error('Playwright MCP did not announce its HTTP endpoint')
  }
  try {
    const port = await Promise.race([
      waitForPort(),
      once(child, 'error').then(() => { throw new Error('Playwright MCP failed to start') }),
      delay(10000, undefined, { ref: false }).then(() => { throw new Error('Playwright MCP startup timed out') }),
    ])
    return { port, stop, exited }
  } catch (error) {
    await stop()
    throw error
  } finally {
    lines.close()
    child.stderr.resume()
  }
}
