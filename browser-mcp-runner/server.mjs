import { randomBytes, randomUUID, timingSafeEqual } from 'node:crypto'
import { lstat, mkdir, opendir, readFile, rename, rm, utimes, writeFile } from 'node:fs/promises'
import { createServer, request as requestHTTP } from 'node:http'
import { isIP } from 'node:net'
import { isAbsolute, join } from 'node:path'
import { fileURLToPath } from 'node:url'
import { BrowserCleanupError, launchPlaywright } from './playwright.mjs'

const identifier = /^[a-zA-Z0-9][a-zA-Z0-9_-]{0,63}$/
const generation = /^[1-9][0-9]{0,18}$/
const hourMs = 3600000
const bearer = /^Bearer [\x21-\x7e]{1,512}$/
const mcpHeaders = ['content-type', 'content-length', 'accept', 'mcp-protocol-version', 'mcp-session-id', 'last-event-id']

// Each task may add this many websites to the runner's own list.
export const maxTaskOrigins = 16

// An exact HTTPS origin on a public name. A local fixture is accepted only in tests.
export function validOrigin(raw, allowLocalTest = false) {
  let url
  try {
    url = new URL(raw)
  } catch {
    return false
  }
  const fixture = allowLocalTest && url.protocol === 'http:' && url.hostname === '127.0.0.1'
  const publicName = url.hostname.includes('.') && !url.hostname.endsWith('.localhost') && !url.hostname.endsWith('.local') &&
    !url.hostname.endsWith('.internal')
  const httpsOrigin = url.protocol === 'https:' && publicName && !isIP(url.hostname)
  return url.origin === raw && (fixture || httpsOrigin)
}

// The DevTools address of a browser that runs somewhere else. CQA creates that
// browser and ends it: the runner only connects to it. Some vendors want the key
// in a header, or close a browser that gets no command for a while: that is what
// authorization and keep_alive are for. Returns null when the request is invalid.
function remoteBrowser(raw, allowLocalTest) {
  const { id, endpoint, expires_at: expiresAt, authorization, keep_alive: keepAlive } = raw ?? {}
  if (typeof id !== 'string' || !identifier.test(id) || typeof endpoint !== 'string' || endpoint.length > 4096 ||
      !Number.isSafeInteger(expiresAt) || expiresAt <= 0 ||
      authorization !== undefined && (typeof authorization !== 'string' || !bearer.test(authorization)) ||
      keepAlive !== undefined && typeof keepAlive !== 'boolean') return null
  let url
  try {
    url = new URL(endpoint)
  } catch {
    return null
  }
  const origin = url.protocol.replace(/^ws/, 'http') + '//' + url.host
  return /^wss?:$/.test(url.protocol) && !url.username && !url.password && validOrigin(origin, allowLocalTest)
    ? { id, endpoint, expiresAt, ...(authorization && { authorization }), ...(keepAlive && { keepAlive }) } : null
}

function authority(origin) {
  const url = new URL(origin)
  return url.hostname + ':' + (url.port || (url.protocol === 'https:' ? '443' : '80'))
}

export function readConfig(env) {
  const allowLocalTest = env.BROWSER_MCP_ALLOW_LOCAL_TEST === '1'
  // CQA starts this mode beside itself, on loopback and without Chromium.
  const remoteOnly = env.BROWSER_MCP_REMOTE_ONLY === '1'
  const token = env.BROWSER_MCP_RUNNER_TOKEN ?? ''
  const dataDir = env.BROWSER_MCP_DATA_DIR ?? ''
  const port = Number(env.BROWSER_MCP_RUNNER_PORT ?? 8080)
  const maxSessions = Number(env.BROWSER_MCP_MAX_SESSIONS ?? 2)
  const maxParked = Number(env.BROWSER_MCP_MAX_PARKED_SESSIONS ?? 4)
  const retentionHours = Number(env.BROWSER_MCP_RETENTION_HOURS ?? 168)
  if (Buffer.byteLength(token) < 32 || !isAbsolute(dataDir)) throw new Error('runner token and absolute data directory required')
  if (!Number.isInteger(port) || port < 1 || port > 65535 || !Number.isInteger(maxSessions) || maxSessions < 1 || maxSessions > 32 ||
      !Number.isInteger(maxParked) || maxParked < 0 || maxParked > 32) {
    throw new Error('invalid runner port or session limit')
  }
  if (!Number.isInteger(retentionHours) || retentionHours < 72 || retentionHours > 8760) {
    throw new Error('invalid browser retention hours (must be 72 to 8760)')
  }

  const origins = (env.BROWSER_MCP_ALLOWED_ORIGINS ?? '').split(',').map((value) => value.trim()).filter(Boolean)
  if (!origins.length && !remoteOnly || origins.length > 64) throw new Error('runner requires exact allowlisted browser origins')
  for (const raw of origins) {
    if (!validOrigin(raw, allowLocalTest)) throw new Error('invalid allowed browser origin')
  }

  const proxyURL = env.BROWSER_MCP_PROXY_URL ?? ''
  if (!proxyURL && !allowLocalTest && !remoteOnly) throw new Error('runner requires a browser egress proxy')
  if (proxyURL) {
    const proxy = new URL(proxyURL)
    if (!['http:', 'https:'].includes(proxy.protocol) || proxy.origin !== proxyURL) throw new Error('invalid egress proxy origin')
  }
  const testExecutable = allowLocalTest ? env.BROWSER_MCP_TEST_EXECUTABLE_PATH : undefined
  if (testExecutable && !isAbsolute(testExecutable)) throw new Error('test executable must be an absolute path')
  return { allowLocalTest, remoteOnly, token, dataDir, port, maxSessions, maxParked, retentionMs: retentionHours * hourMs, origins, proxyURL, testExecutable }
}

function authorized(request, token) {
  const supplied = Buffer.from(request.headers.authorization ?? '')
  return supplied.length === token.length && timingSafeEqual(supplied, token)
}

function respond(response, status, body) {
  if (body === undefined) return response.writeHead(status).end()
  return response.writeHead(status, { 'content-type': 'application/json', 'cache-control': 'no-store' }).end(JSON.stringify(body))
}

async function readBody(request, maxBytes) {
  let size = 0
  const parts = []
  for await (const part of request) {
    size += part.length
    if (size > maxBytes) return null
    parts.push(part)
  }
  return Buffer.concat(parts)
}

async function readLease(file) {
  try {
    const raw = await readFile(file, 'utf8')
    const released = raw.startsWith('released:')
    const value = released ? raw.slice('released:'.length) : raw
    if (!generation.test(value)) throw new Error('invalid stored browser lease')
    return { lease: BigInt(value), released }
  } catch (error) {
    if (error.code !== 'ENOENT') throw error
    return { lease: 0n, released: false }
  }
}

async function writeLease(file, value) {
  const temp = file + '.' + randomUUID() + '.tmp'
  await writeFile(temp, value, { mode: 0o600, flag: 'wx' })
  await rename(temp, file)
}

async function safeStat(path, isDirectory) {
  try {
    const stat = await lstat(path)
    if (isDirectory ? stat.isDirectory() : stat.isFile()) return stat
    throw new Error('unsafe retention path')
  } catch (error) {
    if (error.code === 'ENOENT') return null
    throw error
  }
}

async function* scanLeases(dataDir) {
  const leases = join(dataDir, 'leases')
  if (!await safeStat(leases, true)) return
  for await (const tenant of await opendir(leases)) {
    if (!tenant.isDirectory() || !identifier.test(tenant.name)) {
      yield null
      continue
    }
    for await (const task of await opendir(join(leases, tenant.name))) {
      yield task.isFile() && identifier.test(task.name) ? [tenant.name, task.name] : null
    }
    // Bound work even when many tenants have no remaining leases.
    yield null
  }
}

function forward(request, response, port, body, query) {
  const headers = {}
  for (const name of mcpHeaders) {
    if (request.headers[name] !== undefined) headers[name] = request.headers[name]
  }
  return new Promise((resolve) => {
    const upstream = requestHTTP({
      hostname: '127.0.0.1',
      port,
      method: request.method,
      path: '/mcp' + query,
      headers,
    }, (incoming) => {
      const filtered = {}
      for (const name of ['content-type', 'mcp-session-id', 'mcp-protocol-version', 'cache-control']) {
        if (incoming.headers[name] !== undefined) filtered[name] = incoming.headers[name]
      }
      response.writeHead(incoming.statusCode, filtered)
      incoming.on('error', () => response.destroy())
      incoming.pipe(response)
    })
    upstream.on('error', () => {
      if (response.headersSent) response.destroy()
      else respond(response, 502, { error: 'mcp_unavailable' })
    })
    response.once('close', () => {
      upstream.destroy()
      resolve()
    })
    upstream.end(body)
  })
}

export function createRunner(config, launch = launchPlaywright) {
  const token = Buffer.from('Bearer ' + config.token)
  const byTask = new Map()
  const bySession = new Map()
  let transition = Promise.resolve()
  let shuttingDown = false
  const quarantined = new Set()
  const idleMs = config.idleMs ?? 300000
  const parkedTTL = config.parkedTTL ?? 86400000
  const maxParked = config.maxParked ?? 4
  const retentionMs = config.retentionMs ?? 168 * hourMs
  const retentionScanMs = config.retentionScanMs ?? 30000
  // Reserve one slot for a failed cleanup so a stranded child can't stop
  // unrelated work. Quarantined children still count toward this hard limit.
  const processLimit = config.maxSessions + maxParked + 1

  function serialize(run) {
    const next = transition.then(run)
    transition = next.catch(() => {})
    return next
  }

  function recoverSaturatedRunner() {
    if (shuttingDown || bySession.size || quarantined.size < processLimit || !config.onExhausted) return
    shuttingDown = true
    config.onExhausted()
  }

  function forget(session) {
    bySession.delete(session.id)
    if (byTask.get(session.taskKey) === session) byTask.delete(session.taskKey)
    recoverSaturatedRunner()
  }

  function countSessions() {
    let parked = 0
    for (const session of bySession.values()) {
      if (session.parkedAt !== null) parked++
    }
    return { active: bySession.size - parked, parked }
  }

  function quarantine(taskKey) {
    if (quarantined.has(taskKey)) return
    quarantined.add(taskKey)
    console.error('[browser-mcp] browser cleanup failed for task ' + taskKey + '; profile quarantined')
    recoverSaturatedRunner()
  }

  async function finishSession(session) {
    const now = new Date()
    try {
      await utimes(join(config.dataDir, 'leases', session.taskKey), now, now)
    } catch {
      console.error('[browser-mcp] could not update browser retention timestamp for task ' + session.taskKey)
    }
    forget(session)
  }

  async function remove(session) {
    // Block requests before signalling the old browser, and wait for exit
    // before any new browser opens the persistent profile.
    session.closing = true
    try {
      await session.child.stop()
    } catch {
      // Chromium can have its own process group. Reuse other profiles and
      // keep this profile fenced until the runner process is restarted.
      quarantine(session.taskKey)
    } finally {
      await finishSession(session)
    }
  }

  const ownOrigins = config.origins ?? []

  // The runner's own websites, plus the websites CQA approved for this task.
  function sessionOrigins(requested) {
    if (requested === undefined || requested === null) return [...ownOrigins]
    if (!Array.isArray(requested) || requested.length > maxTaskOrigins ||
        !requested.every((origin) => typeof origin === 'string' && validOrigin(origin, config.allowLocalTest))) return null
    return [...new Set([...ownOrigins, ...requested])]
  }

  function sameOrigins(left, right) {
    return left.length === right.length && left.every((origin) => right.includes(origin))
  }

  // Dynamic egress is scoped to the browser that owns this credential.
  function egressAllows(target, proxyAuth) {
    const encoded = /^Basic ([A-Za-z0-9+/=]{1,160})$/i.exec(proxyAuth)?.[1]
    if (!encoded) return false
    const credential = Buffer.from(encoded, 'base64').toString()
    const separator = credential.indexOf(':')
    if (separator < 0) return false
    const session = bySession.get(credential.slice(0, separator))
    if (!session || session.closing || session.parkedAt !== null) return false
    const supplied = Buffer.from(credential.slice(separator + 1))
    return supplied.length === session.proxySecret.length && timingSafeEqual(supplied, session.proxySecret) &&
      session.origins.some((origin) => authority(origin) === target)
  }

  async function open(body) {
    if (shuttingDown) return [503, { error: 'runner_unavailable' }]
    const { tenant_id: tenantID, task_id: taskID, lease_id: leaseID } = body ?? {}
    if (![tenantID, taskID].every((value) => typeof value === 'string' && identifier.test(value)) ||
        typeof leaseID !== 'string' || !generation.test(leaseID)) {
      return [400, { error: 'invalid_task_lease' }]
    }
    const origins = sessionOrigins(body.origins)
    if (!origins) return [400, { error: 'invalid_task_origins' }]
    const remote = body.remote === undefined ? undefined : remoteBrowser(body.remote, config.allowLocalTest)
    if (remote === null) return [400, { error: 'invalid_remote_browser' }]
    if (!remote && config.remoteOnly) return [400, { error: 'remote_browser_required' }]

    const taskKey = tenantID + '/' + taskID
    const lease = BigInt(leaseID)
    const existing = byTask.get(taskKey)
    if (quarantined.has(taskKey)) return [503, { error: 'browser_profile_quarantined' }]
    if (existing?.lease > lease) return [409, { error: 'stale_task_lease' }]

    const { active } = countSessions()
    if ((!existing || existing.parkedAt !== null) && active >= config.maxSessions) {
      return [429, { error: 'runner_capacity' }]
    }
    // A newly approved website needs a browser started with it. The profile
    // keeps the task's sign-ins across that restart.
    if (existing?.lease === lease && !existing.closing && sameOrigins(existing.origins, origins) && existing.remote?.id === remote?.id) {
      existing.parkedAt = null
      existing.activity = Date.now()
      return [201, { session_id: existing.id, remote: !!remote }]
    }
    if (!existing && bySession.size + quarantined.size >= processLimit) {
      return [429, { error: 'runner_process_capacity' }]
    }

    const profile = join(config.dataDir, 'profiles', taskKey)
    const output = join(config.dataDir, 'artifacts', taskKey)
    const leaseDir = join(config.dataDir, 'leases', tenantID)
    await mkdir(leaseDir, { mode: 0o700, recursive: true })
    const leaseFile = join(leaseDir, taskID)
    const lastLease = await readLease(leaseFile)
    if (lastLease.lease > lease || (lastLease.lease === lease && lastLease.released)) {
      return [409, { error: 'stale_task_lease' }]
    }
    if (existing) {
      await remove(existing)
      if (quarantined.has(taskKey)) return [503, { error: 'browser_profile_quarantined' }]
    }
    if (lastLease.lease < lease) await writeLease(leaseFile, leaseID)
    else {
      const now = new Date()
      await utimes(leaseFile, now, now)
    }
    await mkdir(profile, { mode: 0o700, recursive: true })
    await mkdir(output, { mode: 0o700, recursive: true })
    const id = randomUUID()
    const proxySecret = Buffer.from(randomBytes(32).toString('hex'))
    let proxyURL = config.proxyURL
    if (proxyURL) {
      const proxy = new URL(proxyURL)
      proxy.username = id
      proxy.password = proxySecret.toString()
      proxyURL = proxy.href
    }
    let child
    try {
      child = await launch({ ...config, origins, proxyURL, remote }, { profile, output })
    } catch (error) {
      if (error instanceof BrowserCleanupError) quarantine(taskKey)
      throw error
    }
    const session = {
      id, proxySecret, child, taskKey, lease, origins, remote, closing: false, activity: Date.now(), parkedAt: null, inFlight: 0,
    }
    byTask.set(taskKey, session)
    bySession.set(session.id, session)
    void child.exited.then((clean) => serialize(async () => {
      if (bySession.get(session.id) !== session) return
      if (clean === false) quarantine(taskKey)
      await finishSession(session)
    }))
    return [201, { session_id: session.id, remote: !!remote }]
  }

  function park(id) {
    const session = bySession.get(id)
    if (!session || session.closing) return [404, { error: 'no_session' }]
    if (session.parkedAt !== null) return [204]
    if (session.inFlight) return [409, { error: 'mcp_request_in_flight' }]
    if (countSessions().parked >= maxParked) return [429, { error: 'runner_parked_capacity' }]
    session.parkedAt = Date.now()
    return [204]
  }

  async function release(tenantID, taskID, leaseID) {
    const session = byTask.get(tenantID + '/' + taskID)
    if (session?.lease !== BigInt(leaseID) || session.parkedAt === null) return
    await writeLease(join(config.dataDir, 'leases', tenantID, taskID), 'released:' + leaseID)
    await remove(session)
  }

  let scan
  async function sweepRetention() {
    scan ??= scanLeases(config.dataDir)
    for (let visited = 0; visited < 32; visited++) {
      const { done, value } = await scan.next()
      if (done) {
        scan = undefined
        return
      }
      if (!value) continue
      const [tenantID, taskID] = value
      const taskKey = tenantID + '/' + taskID
      if (byTask.has(taskKey) || quarantined.has(taskKey)) continue
      const lease = join(config.dataDir, 'leases', taskKey)
      try {
        const stat = await safeStat(lease, false)
        if (!stat || Date.now() - stat.mtimeMs < retentionMs) continue
        const directories = []
        for (const name of ['profiles', 'artifacts']) {
          const root = join(config.dataDir, name)
          if (!await safeStat(root, true) || !await safeStat(join(root, tenantID), true)) continue
          const taskDir = join(root, taskKey)
          if (await safeStat(taskDir, true)) directories.push(taskDir)
        }
        for (const path of directories) await rm(path, { recursive: true, force: true })
        await rm(lease, { force: true })
      } catch (error) {
        console.error('[browser-mcp] retention cleanup failed for task ' + taskKey + ' (' + (error.code ?? 'unsafe_path') + ')')
      }
    }
  }

  async function handle(request, response) {
    if (!authorized(request, token)) return respond(response, 401, { error: 'unauthorized' })
    const { pathname: path, search } = new URL(request.url, 'http://runner.invalid')
    if (request.method === 'GET' && path === '/health') {
      return respond(response, 200, {
        ...countSessions(), capacity: config.maxSessions, parked_capacity: maxParked, origins: config.origins, task_origins: true,
        remote_browsers: true, remote_auth: true, remote_only: !!config.remoteOnly,
      })
    }
    if (request.method === 'GET' && path === '/egress') {
      const target = new URL(request.url, 'http://runner.invalid').searchParams.get('authority') ?? ''
      return respond(response, egressAllows(target, request.headers['x-browser-proxy-authorization']) ? 204 : 403)
    }
    const taskRoute = /^\/tasks\/([a-zA-Z0-9_-]+)\/([a-zA-Z0-9_-]+)\/([0-9]+)$/.exec(path)
    if (request.method === 'DELETE' && taskRoute) {
      const [, tenantID, taskID, leaseID] = taskRoute
      if (!identifier.test(tenantID) || !identifier.test(taskID) || !generation.test(leaseID)) {
        return respond(response, 400, { error: 'invalid_task_lease' })
      }
      await serialize(() => release(tenantID, taskID, leaseID))
      return respond(response, 204)
    }
    if (request.method === 'POST' && path === '/sessions') {
      const raw = await readBody(request, 16384)
      let body
      try {
        if (raw) body = JSON.parse(raw)
      } catch {
        return respond(response, 400, { error: 'invalid_session_request' })
      }
      const opened = await serialize(() => response.destroyed ? null : open(body))
      if (opened) respond(response, ...opened)
      return
    }

    const match = /^\/sessions\/([a-f0-9-]{36})(?:\/(mcp|park))?$/.exec(path)
    if (!match) return respond(response, 404, { error: 'not_found' })
    const [, id, action] = match
    // Parking is synchronous and only decreases active usage. It must not
    // queue behind an unrelated Chromium launch or a retention sweep.
    if (action === 'park' && request.method === 'POST') {
      if (!response.destroyed) respond(response, ...park(id))
      return
    }
    if (!action && request.method === 'DELETE') {
      await serialize(async () => {
        const session = bySession.get(id)
        if (session) await remove(session)
      })
      return respond(response, 204)
    }

    if (action !== 'mcp' || !['GET', 'POST', 'DELETE'].includes(request.method)) return respond(response, 405, { error: 'method_not_allowed' })
    const session = bySession.get(id)
    if (!session || session.closing) return respond(response, 404, { error: 'no_session' })
    if (session.parkedAt !== null) return respond(response, 409, { error: 'session_parked' })
    const body = request.method === 'POST' ? await readBody(request, 262144) : undefined
    if (body === null) return respond(response, 413, { error: 'mcp_request_too_large' })
    if (session.closing || bySession.get(id) !== session) return respond(response, 404, { error: 'no_session' })
    if (session.parkedAt !== null) return respond(response, 409, { error: 'session_parked' })
    const tracksRequest = request.method !== 'GET'
    if (tracksRequest) session.inFlight++
    session.activity = Date.now()
    try {
      await forward(request, response, session.child.port, body, search)
    } finally {
      session.activity = Date.now()
      if (tracksRequest) session.inFlight--
    }
  }

  const server = createServer((request, response) => {
    void handle(request, response).catch(() => {
      if (response.headersSent) response.destroy()
      else respond(response, 503, { error: 'browser_runner_unavailable' })
    })
  })
  server.requestTimeout = 30000
  // A worker may disconnect before it receives the session ID. This timer
  // covers children that did not receive an MCP initialization or tool call.
  let reapPending = false
  const idleReaper = setInterval(() => {
    if (reapPending) return
    reapPending = true
    void serialize(async () => {
      const now = Date.now()
      const expired = [...bySession.values()].filter((session) => {
        if (session.closing || session.inFlight) return false
        if (session.remote && now >= session.remote.expiresAt) return true
        return session.parkedAt === null ? now - session.activity >= idleMs : now - session.parkedAt >= parkedTTL
      })
      await Promise.all(expired.map(remove))
    }).finally(() => { reapPending = false })
  }, Math.min(idleMs, parkedTTL, 30000))
  idleReaper.unref()

  let retentionPending = false
  const retentionTimer = setInterval(() => {
    if (retentionPending) return
    retentionPending = true
    void serialize(sweepRetention).catch(() => {
      scan = undefined
      console.error('[browser-mcp] could not scan retention directory')
    }).finally(() => { retentionPending = false })
  }, retentionScanMs)
  retentionTimer.unref()

  async function close() {
    shuttingDown = true
    clearInterval(idleReaper)
    clearInterval(retentionTimer)
    const closed = new Promise((resolve) => server.close(resolve))
    await serialize(async () => {
      await scan?.return()
      await Promise.all([...bySession.values()].map(remove))
    })
    await closed
  }

  return { server, close }
}

if (process.argv[1] === fileURLToPath(import.meta.url)) {
  const config = readConfig(process.env)
  const runner = createRunner({
    ...config,
    onExhausted: () => {
      console.error('[browser-mcp] all process slots quarantined; restarting runner')
      void runner.close().finally(() => process.exit(1))
    },
  })
  runner.server.listen(config.port, config.allowLocalTest || config.remoteOnly ? '127.0.0.1' : '0.0.0.0')
  for (const signal of ['SIGINT', 'SIGTERM']) {
    process.once(signal, () => void runner.close().catch(() => {
      process.exitCode = 1
      runner.server.closeAllConnections()
    }))
  }
}
