import assert from 'node:assert/strict'
import { execFile } from 'node:child_process'
import { promisify } from 'node:util'
import { fileURLToPath } from 'node:url'
import { randomBytes } from 'node:crypto'
import { once } from 'node:events'
import { mkdtemp, rm } from 'node:fs/promises'
import { createServer } from 'node:http'
import { createRequire } from 'node:module'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import test from 'node:test'
import { createRunner } from './server.mjs'

test('Chromium headless isolates live and parked profiles and clicks after resume', { timeout: 60000 }, async (t) => {
  const dataDir = await mkdtemp(join(tmpdir(), 'browser-runner-smoke-'))
  const token = randomBytes(32).toString('hex')
  const auth = { authorization: 'Bearer ' + token }
  const fixture = createServer((request, response) => {
    const seen = request.url === '/set' || request.headers.cookie?.includes('task_fixture=present')
    if (request.url === '/click') {
      response.writeHead(200, { 'content-type': 'text/html; charset=utf-8' }).end(
        '<h1>Fixture ready</h1><button type="button" id="fixture-action" onclick="document.querySelector(\'h1\').textContent = \'Fixture clicked\'">Run fixture action</button>',
      )
      return
    }
    if (request.url === '/set') response.setHeader('Set-Cookie', 'task_fixture=present; Path=/; Max-Age=600; SameSite=Lax; HttpOnly')
    response.writeHead(200, { 'content-type': 'text/html; charset=utf-8' })
      .end('<h1>' + (request.url === '/go' ? 'Browser MCP fixture' : seen ? 'Fixture profile cookie present' : 'Fixture clean profile') + '</h1>')
  })
  fixture.listen(0, '127.0.0.1')
  await once(fixture, 'listening')
  const origin = 'http://127.0.0.1:' + fixture.address().port
  const runner = createRunner({
    dataDir, token, origins: [origin], maxSessions: 2, maxParked: 2,
    testExecutable: process.env.BROWSER_MCP_TEST_EXECUTABLE_PATH,
  })
  runner.server.listen(0, '127.0.0.1')
  await once(runner.server, 'listening')
  const base = 'http://127.0.0.1:' + runner.server.address().port
  t.after(async () => {
    await runner.close()
    await new Promise((resolve) => fixture.close(resolve))
    await rm(dataDir, { recursive: true, force: true })
  })

  async function open(task, lease) {
    const response = await fetch(base + '/sessions', {
      method: 'POST',
      headers: { ...auth, 'content-type': 'application/json' },
      body: JSON.stringify({ tenant_id: 'tenant', task_id: task, lease_id: lease }),
    })
    const created = await response.json()
    assert.equal(response.status, 201, JSON.stringify(created))
    const session = base + '/sessions/' + created.session_id
    let mcpID
    let protocolVersion = '2025-03-26'
    let id = 0
    async function rpc(method, params = {}, notification = false) {
      const result = await fetch(session + '/mcp', {
        method: 'POST',
        headers: {
          ...auth, 'content-type': 'application/json', accept: 'application/json, text/event-stream',
          ...(mcpID ? { 'mcp-session-id': mcpID, 'mcp-protocol-version': protocolVersion } : {}),
        },
        body: JSON.stringify({ jsonrpc: '2.0', method, params, ...(notification ? {} : { id: ++id }) }),
      })
      if (!mcpID) mcpID = result.headers.get('mcp-session-id')
      const body = await result.text()
      assert.ok(result.ok, body)
      if (notification) return
      const line = body.split('\n').map((value) => value.trim()).find((value) => value.startsWith('data: '))
      const parsed = JSON.parse(line ? line.slice(6) : body)
      assert.equal(parsed.error, undefined, JSON.stringify(parsed))
      assert.equal(parsed.result?.isError, undefined, JSON.stringify(parsed))
      return parsed.result
    }
    const initialized = await rpc('initialize', {
      protocolVersion, capabilities: {}, clientInfo: { name: 'cqa-runner-smoke', version: '1' },
    })
    protocolVersion = initialized.protocolVersion
    await rpc('notifications/initialized', {}, true)
    return {
      rpc,
      sessionID: created.session_id,
      park: async () => {
        const response = await fetch(session + '/park', { method: 'POST', headers: auth })
        assert.equal(response.status, 204, await response.text())
      },
      close: async () => {
        if (mcpID) {
          const response = await fetch(session + '/mcp', {
            method: 'DELETE', headers: { ...auth, 'mcp-session-id': mcpID, 'mcp-protocol-version': protocolVersion },
          })
          assert.ok(response.ok)
        }
        const response = await fetch(session, { method: 'DELETE', headers: auth })
        assert.equal(response.status, 204)
      },
    }
  }
  const [one, two] = await Promise.all([open('one', '1'), open('two', '1')])
  const listed = await one.rpc('tools/list')
  assert.ok(listed.tools.some((tool) => tool.name === 'browser_navigate'))
  const navigate = async (client, path) => {
    const navigated = await client.rpc('tools/call', { name: 'browser_navigate', arguments: { url: origin + path } })
    assert.ok(JSON.stringify(navigated).includes(origin + path))
    return JSON.stringify(await client.rpc('tools/call', { name: 'browser_snapshot', arguments: {} }))
  }
  assert.match(await navigate(one, '/set'), /Fixture profile cookie present/)
  assert.match(await navigate(two, '/check'), /Fixture clean profile/)
  assert.match(await navigate(one, '/click'), /Fixture ready/)
  await Promise.all([one.park(), two.park()])
  const [three, four] = await Promise.all([open('three', '1'), open('four', '1')])
  assert.match(await navigate(three, '/check'), /Fixture clean profile/)
  assert.match(await navigate(four, '/check'), /Fixture clean profile/)
  assert.deepEqual(await (await fetch(base + '/health', { headers: auth })).json(), {
    active: 2, parked: 2, capacity: 2, parked_capacity: 2, origins: [origin], task_origins: true,
    remote_browsers: true, remote_auth: true, remote_only: false,
  })
  await Promise.all([three.close(), four.close()])
  const [liveOne, liveTwo] = await Promise.all([open('one', '1'), open('two', '1')])
  assert.equal(liveOne.sessionID, one.sessionID)
  assert.equal(liveTwo.sessionID, two.sessionID)

  const before = await liveOne.rpc('tools/call', { name: 'browser_snapshot', arguments: {} })
  assert.match(JSON.stringify(before), /Fixture ready/)
  const target = before.content.map((part) => part.text).join(' ').match(/button "Run fixture action" \[ref=([^\]]+)\]/)?.[1]
  assert.ok(target, JSON.stringify(before))
  await liveOne.rpc('tools/call', {
    name: 'browser_click', arguments: { target, element: 'Run fixture action' },
  })
  assert.match(JSON.stringify(await liveOne.rpc('tools/call', {
    name: 'browser_snapshot', arguments: {},
  })), /Fixture clicked/)
  assert.match(await navigate(liveTwo, '/check'), /Fixture clean profile/)
  await Promise.all([liveOne.close(), liveTwo.close()])
  const resumed = await open('one', '2')
  assert.match(await navigate(resumed, '/check'), /Fixture profile cookie present/)
  await resumed.close()
  if (process.env.BROWSER_MCP_RUN_GO_SMOKE === '1') {
    await promisify(execFile)('go', ['test', './browseragent', './browseragent/playwright', '-run', '^TestPlaywrightRunner', '-count=1'], {
      cwd: fileURLToPath(new URL('../backend/', import.meta.url)),
      env: {
        ...process.env,
        BROWSER_MCP_TEST_RUNNER_URL: base,
        BROWSER_MCP_TEST_FIXTURE_URL: origin + '/go',
        BROWSER_MCP_TEST_TOKEN: token,
      },
    })
  }
})

test('a remote browser stays on the task websites and keeps its page', { timeout: 60000 }, async (t) => {
  const dataDir = await mkdtemp(join(tmpdir(), 'browser-runner-remote-'))
  const token = randomBytes(32).toString('hex')
  const headers = { authorization: 'Bearer ' + token, 'content-type': 'application/json' }
  const visits = []
  async function site(body) {
    const server = createServer((request, response) => {
      visits.push(request.headers.host + request.url)
      body(request, response.setHeader('content-type', 'text/html; charset=utf-8'))
    })
    server.listen(0, '127.0.0.1')
    await once(server, 'listening')
    t.after(() => {
      server.close()
      server.closeAllConnections()
    })
    return 'http://127.0.0.1:' + server.address().port
  }
  const other = await site((_request, response) => response.end('<h1>Other website</h1>'))
  // A website whose service worker came with a saved sign-in: it can answer for
  // its pages without a request.
  const worker = await site((request, response) => {
    if (request.url !== '/worker.js') return response.end('<h1>Worker website</h1>')
    response.setHeader('content-type', 'text/javascript').end(`
      self.addEventListener('activate', (event) => event.waitUntil(clients.claim()))
      self.addEventListener('fetch', (event) => event.respondWith(new Response('<h1>Page of the worker</h1>', { headers: { 'content-type': 'text/html' } })))`)
  })
  const own = await site((request, response) => {
    if (request.url === '/redirect') return response.writeHead(302, { location: other + '/redirected' }).end()
    if (request.url === '/worker') return response.writeHead(302, { location: worker + '/page' }).end()
    if (request.url === '/frame') return response.end('<h1>With frame</h1><iframe src="' + other + '/framed"></iframe><script src="' + other + '/script"></script>')
    if (request.url === '/popup') return response.end('<h1>Popup page</h1><a href="/redirect" target="_blank">Open popup</a>')
    response.end('<h1>Own website</h1>')
  })

  // A Chromium outside the runner stands in for the vendor's browser.
  const { chromium } = createRequire(import.meta.url)('playwright-core')
  const probe = createServer().listen(0, '127.0.0.1')
  await once(probe, 'listening')
  const { port } = probe.address()
  await new Promise((resolve) => probe.close(resolve))
  const vendor = await chromium.launchPersistentContext(join(dataDir, 'vendor'), {
    executablePath: process.env.BROWSER_MCP_TEST_EXECUTABLE_PATH, args: ['--remote-debugging-port=' + port],
  })
  const person = vendor.pages()[0]
  await person.goto(worker + '/')
  await person.evaluate(async () => {
    await navigator.serviceWorker.register('/worker.js')
    await navigator.serviceWorker.ready
  })
  await person.goto(worker + '/again')
  assert.match(await person.content(), /Page of the worker/)
  await person.goto('about:blank')
  const { webSocketDebuggerUrl: endpoint } = await (await fetch('http://127.0.0.1:' + port + '/json/version')).json()
  const runner = createRunner({ dataDir, token, allowLocalTest: true, remoteOnly: true, origins: [], maxSessions: 1, maxParked: 1 })
  runner.server.listen(0, '127.0.0.1')
  await once(runner.server, 'listening')
  const base = 'http://127.0.0.1:' + runner.server.address().port
  t.after(async () => {
    await runner.close()
    await vendor.close()
    await rm(dataDir, { recursive: true, force: true })
  })

  async function open(origins) {
    const response = await fetch(base + '/sessions', {
      method: 'POST', headers, body: JSON.stringify({
        tenant_id: 'tenant', task_id: 'remote', lease_id: '1', origins,
        remote: { id: 'vendor-session', endpoint, expires_at: Date.now() + 600000 },
      }),
    })
    const created = await response.json()
    assert.equal(response.status, 201, JSON.stringify(created))
    assert.equal(created.remote, true)
    let mcpID
    async function rpc(method, params) {
      const result = await fetch(base + '/sessions/' + created.session_id + '/mcp', {
        method: 'POST',
        headers: { ...headers, accept: 'application/json, text/event-stream', ...(mcpID ? { 'mcp-session-id': mcpID } : {}) },
        body: JSON.stringify({ jsonrpc: '2.0', id: 1, method, params }),
      })
      mcpID ??= result.headers.get('mcp-session-id')
      return result.text()
    }
    await rpc('initialize', { protocolVersion: '2025-03-26', capabilities: {}, clientInfo: { name: 'cqa-runner-smoke', version: '1' } })
    return (name, args = {}) => rpc('tools/call', { name, arguments: args })
  }

  let call = await open([own])
  assert.match(await call('browser_navigate', { url: own + '/' }), /Own website|Page URL/)
  await call('browser_navigate', { url: own + '/redirect' })
  await call('browser_navigate', { url: other + '/direct' })
  await call('browser_navigate', { url: own + '/worker' })
  assert.doesNotMatch(await call('browser_snapshot'), /Page of the worker/)
  await call('browser_navigate', { url: own + '/frame' })
  assert.match(await call('browser_snapshot'), /With frame/)
  // A newly approved website restarts the connection, not the browser.
  await call('browser_navigate', { url: own + '/last' })
  call = await open([own, 'http://127.0.0.1:1'])
  assert.match(await call('browser_snapshot'), /Own website/)
  await call('browser_navigate', { url: own + '/popup' })
  const target = /link \\"Open popup\\" \[ref=([^\]]+)\]/.exec(await call('browser_snapshot'))?.[1]
  assert.ok(target)
  await call('browser_click', { target, element: 'Open popup' })
  assert.equal(visits.filter((visit) => visit.endsWith('/redirect')).length, 2)
  // Pages of the other website never load. A script of an approved page does.
  assert.deepEqual(visits.filter((visit) => 'http://' + visit.split('/')[0] === other), [other.slice(7) + '/script'])

  call = await open([own, other])
  await call('browser_navigate', { url: own + '/redirect' })
  assert.ok(visits.includes(other.slice(7) + '/redirected'))
})
