import assert from 'node:assert/strict'
import { randomBytes } from 'node:crypto'
import { EventEmitter, once } from 'node:events'
import { access, mkdir, mkdtemp, rm, symlink, utimes, writeFile } from 'node:fs/promises'
import { createServer } from 'node:http'
import { createRequire } from 'node:module'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import test from 'node:test'
import { setTimeout as delay } from 'node:timers/promises'
import { launchPlaywright, remoteEnv } from './playwright.mjs'
import { createRunner, readConfig } from './server.mjs'

const token = randomBytes(32).toString('hex')

test('runner config requires explicit site origins and production egress proxy', () => {
  const config = {
    BROWSER_MCP_RUNNER_TOKEN: token,
    BROWSER_MCP_DATA_DIR: '/runner/data',
    BROWSER_MCP_ALLOWED_ORIGINS: 'https://crm.example.com, https://sso.example.com',
    BROWSER_MCP_PROXY_URL: 'http://browser-proxy:3128',
  }
  assert.deepEqual(readConfig(config).origins, ['https://crm.example.com', 'https://sso.example.com'])
  assert.equal(readConfig(config).retentionMs, 168 * 3600000)
  assert.equal(readConfig({ ...config, BROWSER_MCP_RETENTION_HOURS: '96' }).retentionMs, 96 * 3600000)
  assert.throws(() => readConfig({ ...config, BROWSER_MCP_RETENTION_HOURS: '48' }), /retention hours/)
  for (const origin of ['*', 'https://127.0.0.1', 'http://crm.example.com', 'https://crm.example.com/path']) {
    assert.throws(() => readConfig({ ...config, BROWSER_MCP_ALLOWED_ORIGINS: origin }))
  }
  assert.throws(() => readConfig({ ...config, BROWSER_MCP_PROXY_URL: '' }), /egress proxy/)
  const remote = readConfig({ BROWSER_MCP_RUNNER_TOKEN: token, BROWSER_MCP_DATA_DIR: '/runner/data', BROWSER_MCP_REMOTE_ONLY: '1' })
  assert.equal(remote.remoteOnly, true)
  assert.deepEqual(remote.origins, [])
})

test('session auth, path validation, capacity, and generation fencing', { timeout: 10000 }, async (t) => {
  const dataDir = await mkdtemp(join(tmpdir(), 'browser-runner-unit-'))
  const events = []
  const upstream = createServer((request, response) => {
    response.writeHead(200, {
      'content-type': 'application/json',
      'mcp-session-id': 'upstream-id',
      'set-cookie': 'private=1',
    }).end(JSON.stringify({
      url: request.url,
      authorization: request.headers.authorization,
      protocol: request.headers['mcp-protocol-version'],
    }))
  })
  upstream.listen(0, '127.0.0.1')
  await once(upstream, 'listening')
  const fakeLaunch = async (_config, paths) => {
    events.push(['launch', paths])
    let exited
    return {
      port: upstream.address().port,
      exited: new Promise((resolve) => { exited = resolve }),
      stop: async () => {
        events.push(['stop', paths])
        exited()
      },
    }
  }
  const config = { dataDir, token, maxSessions: 2, origins: ['https://crm.example.com'] }
  let runner = createRunner(config, fakeLaunch)
  t.after(async () => {
    await runner.close()
    await new Promise((resolve) => upstream.close(resolve))
    await rm(dataDir, { recursive: true, force: true })
  })

  async function start() {
    runner.server.listen(0, '127.0.0.1')
    await once(runner.server, 'listening')
    return 'http://127.0.0.1:' + runner.server.address().port
  }

  let url = await start()
  const auth = { authorization: 'Bearer ' + token }
  const session = (tenant, task, lease, headers = auth) => fetch(url + '/sessions', {
    method: 'POST',
    headers: { ...headers, 'content-type': 'application/json' },
    body: JSON.stringify({ tenant_id: tenant, task_id: task, lease_id: lease }),
  })
  assert.equal((await session('A', 'one', '1', {})).status, 401)
  assert.equal((await session('..', 'one', '1')).status, 400)
  assert.equal((await session('A', '../one', '1')).status, 400)
  assert.equal((await session('A', 'one', '0')).status, 400)

  const first = await session('A', 'one', '1')
  assert.equal(first.status, 201)
  const { session_id: initial } = await first.json()
  assert.equal((await (await session('A', 'one', '1')).json()).session_id, initial)

  const second = await session('B', 'one', '2')
  assert.equal(second.status, 201)
  assert.equal((await session('A', 'two', '1')).status, 429)
  assert.equal(events[0][1].profile, join(dataDir, 'profiles', 'A', 'one'))
  assert.equal(events[0][1].output, join(dataDir, 'artifacts', 'A', 'one'))
  assert.equal(events[1][1].profile, join(dataDir, 'profiles', 'B', 'one'))

  const replacement = await session('A', 'one', '3')
  assert.equal(replacement.status, 201)
  const { session_id: current } = await replacement.json()
  assert.notEqual(current, initial)
  assert.deepEqual(events.map(([event]) => event), ['launch', 'launch', 'stop', 'launch'])
  assert.equal((await session('A', 'one', '1')).status, 409)
  assert.equal((await fetch(url + '/sessions/' + initial + '/mcp', { headers: auth })).status, 404)

  await fetch(url + '/sessions/' + initial, { method: 'DELETE', headers: auth })
  const forwarded = await fetch(url + '/sessions/' + current + '/mcp?sample=1', {
    headers: { ...auth, 'mcp-protocol-version': '2025-03-26' },
  })
  assert.equal(forwarded.headers.get('mcp-session-id'), 'upstream-id')
  assert.equal(forwarded.headers.get('set-cookie'), null)
  assert.deepEqual(await forwarded.json(), { url: '/mcp?sample=1', protocol: '2025-03-26' })
  assert.equal((await fetch(url + '/sessions/' + current + '/mcp')).status, 401)

  await runner.close()
  runner = createRunner(config, fakeLaunch)
  url = await start()
  assert.equal((await session('A', 'one', '2')).status, 409)
  assert.equal((await session('A', 'one', '4')).status, 201)
})

test('parking does not wait for another task to start Chromium', { timeout: 10000 }, async (t) => {
  const dataDir = await mkdtemp(join(tmpdir(), 'browser-runner-park-'))
  const started = Promise.withResolvers()
  const resume = Promise.withResolvers()
  const runner = createRunner({ dataDir, token, maxSessions: 2 }, async (_, paths) => {
    if (paths.profile.endsWith('/slow')) {
      started.resolve()
      await resume.promise
    }
    return { exited: new Promise(() => {}), stop: async () => {} }
  })
  t.after(async () => {
    resume.resolve()
    await runner.close()
    await rm(dataDir, { recursive: true, force: true })
  })
  runner.server.listen(0, '127.0.0.1')
  await once(runner.server, 'listening')
  const url = 'http://127.0.0.1:' + runner.server.address().port + '/sessions'
  const headers = { authorization: 'Bearer ' + token, 'content-type': 'application/json' }
  const open = task => fetch(url, { method: 'POST', headers,
    body: JSON.stringify({ tenant_id: 'A', task_id: task, lease_id: '1' }) })
  const first = await (await open('first')).json()
  const slow = open('slow')
  await started.promise
  const parked = await fetch(url + '/' + first.session_id + '/park', {
    method: 'POST', headers, signal: AbortSignal.timeout(2000),
  })
  assert.equal(parked.status, 204)
  resume.resolve()
  assert.equal((await slow).status, 201)
})

test('runner reaps a session whose caller never initializes MCP', { timeout: 10000 }, async (t) => {
  const dataDir = await mkdtemp(join(tmpdir(), 'browser-runner-idle-'))
  let stopped
  const launched = new Promise((resolve) => { stopped = resolve })
  const runner = createRunner({ dataDir, token, maxSessions: 1, idleMs: 100 }, async () => {
    let exited
    return {
      port: 1,
      exited: new Promise((resolve) => { exited = resolve }),
      stop: async () => { exited(true); stopped() },
    }
  })
  runner.server.listen(0, '127.0.0.1')
  await once(runner.server, 'listening')
  t.after(async () => {
    await runner.close()
    await rm(dataDir, { recursive: true, force: true })
  })
  const url = 'http://127.0.0.1:' + runner.server.address().port + '/sessions'
  const open = async (task) => fetch(url, {
    method: 'POST',
    headers: { authorization: 'Bearer ' + token, 'content-type': 'application/json' },
    body: JSON.stringify({ tenant_id: 'A', task_id: task, lease_id: '1' }),
  })
  assert.equal((await open('abandoned')).status, 201)
  await launched
  assert.equal((await open('replacement')).status, 201)
})

test('parallel sessions, parked forms and a failed cleanup stay isolated', async (t) => {
  const dataDir = await mkdtemp(join(tmpdir(), 'browser-capacity-'))
  let launches = 0
  const runner = createRunner({ dataDir, token, maxSessions: 2, maxParked: 2, origins: [] }, async () => {
    const fail = launches++ === 0
    let exited
    return {
      port: 1, exited: new Promise(resolve => { exited = resolve }),
      stop: async () => {
        exited(!fail)
        if (fail) throw new Error('fixture failed to stop')
      },
    }
  })
  runner.server.listen(0, '127.0.0.1')
  await once(runner.server, 'listening')
  t.after(async () => {
    await runner.close()
    await rm(dataDir, { recursive: true, force: true })
  })
  const base = 'http://127.0.0.1:' + runner.server.address().port
  const request = (path, method='GET', body) => fetch(base + path, {
    method, headers: { authorization: 'Bearer ' + token }, body,
  })
  const open = (task) => request('/sessions', 'POST', JSON.stringify({tenant_id:'A',task_id:task,lease_id:'1'}))
  const first = await (await open('one')).json()
  const second = await (await open('two')).json()
  for (const session of [first, second]) {
    assert.equal((await request('/sessions/' + session.session_id + '/park', 'POST')).status, 204)
  }
  const batch = await Promise.all(Array.from({length: 10}, (_, i) => open('batch-' + i)))
  const running = batch.filter(r => r.status === 201)
  assert.equal(running.length, 2)
  assert.equal(batch.filter(r => r.status === 429).length, 8)
  const health = await (await request('/health')).json()
  assert.equal(health.active, 2)
  assert.equal(health.parked, 2)
  assert.equal((await open('two')).status, 429)
  await request('/tasks/A/one/1', 'DELETE')
  for (const item of running) await request('/sessions/' + (await item.json()).session_id, 'DELETE')
  assert.equal((await (await open('two')).json()).session_id, second.session_id)
  assert.equal((await open('fresh')).status, 201)
  assert.equal((await open('one')).status, 503)
})

test('retention removes old inactive task state and preserves live profiles and unsafe paths', { timeout: 10000 }, async (t) => {
  const dataDir = await mkdtemp(join(tmpdir(), 'browser-retention-'))
  const launch = async (_config, { profile }) => {
    let exited
    return {
      port: 1,
      exited: new Promise((resolve) => { exited = resolve }),
      stop: async () => {
        const clean = !profile.endsWith('/quarantined')
        exited(clean)
        if (!clean) throw new Error('fixture browser cleanup failed')
      },
    }
  }
  const runner = createRunner({
    dataDir, token, maxSessions: 3, retentionMs: 1000, retentionScanMs: 20,
  }, launch)
  runner.server.listen(0, '127.0.0.1')
  await once(runner.server, 'listening')
  t.after(async () => {
    await runner.close()
    await rm(dataDir, { recursive: true, force: true })
  })
  const url = 'http://127.0.0.1:' + runner.server.address().port
  const request = (path, method, body) => fetch(url + path, {
    method, headers: { authorization: 'Bearer ' + token }, body: body && JSON.stringify(body),
  })
  const open = async (task) => {
    const response = await request('/sessions', 'POST', { tenant_id: 'tenant', task_id: task, lease_id: '1' })
    assert.equal(response.status, 201)
    return (await response.json()).session_id
  }
  const lease = (task) => join(dataDir, 'leases', 'tenant', task)
  const artifact = (task) => join(dataDir, 'artifacts', 'tenant', task)
  const profile = (task) => join(dataDir, 'profiles', 'tenant', task)
  const aged = new Date('2000-01-01T00:00:00Z')
  const active = await open('active')
  const parked = await open('parked')
  const quarantined = await open('quarantined')
  assert.ok(active)
  assert.equal((await request('/sessions/' + parked + '/park', 'POST')).status, 204)
  assert.equal((await request('/sessions/' + quarantined, 'DELETE')).status, 204)
  for (const task of ['active', 'parked', 'quarantined']) {
    await utimes(lease(task), aged, aged)
  }

  await mkdir(profile('unsafe'))
  await writeFile(join(profile('unsafe'), 'keep'), 'keep')
  await symlink(profile('unsafe'), artifact('unsafe'))
  await writeFile(lease('unsafe'), '1')
  await utimes(lease('unsafe'), aged, aged)

  await mkdir(artifact('expired'))
  await mkdir(profile('expired'))
  await writeFile(join(profile('expired'), 'old-file'), 'old data')
  await writeFile(lease('expired'), '1')
  await utimes(lease('expired'), aged, aged)
  for (;;) {
    try {
      await access(lease('expired'))
      await delay(20)
    } catch (error) {
      assert.equal(error.code, 'ENOENT')
      break
    }
  }
  await Promise.all([lease('expired'), profile('expired'), artifact('expired')].map((path) =>
    assert.rejects(access(path), { code: 'ENOENT' })))
  await Promise.all([
    lease('active'), profile('active'), lease('parked'), profile('parked'), lease('quarantined'), profile('quarantined'),
    lease('unsafe'), join(profile('unsafe'), 'keep'),
  ].map((path) => access(path)))
})

test('a saturated process limit requests recovery only after every slot is quarantined', { timeout: 10000 }, async (t) => {
  const dataDir = await mkdtemp(join(tmpdir(), 'browser-runner-recovery-'))
  let recover
  const recovered = new Promise((resolve) => { recover = resolve })
  const runner = createRunner({ dataDir, token, maxSessions: 1, maxParked: 0, onExhausted: recover }, async () => ({
    port: 1,
    exited: new Promise(() => {}),
    stop: async () => { throw new Error('fixture cleanup failure') },
  }))
  runner.server.listen(0, '127.0.0.1')
  await once(runner.server, 'listening')
  t.after(async () => {
    await runner.close()
    await rm(dataDir, { recursive: true, force: true })
  })
  const url = 'http://127.0.0.1:' + runner.server.address().port
  const request = (path, method, body) => fetch(url + path, {
    method, headers: { authorization: 'Bearer ' + token }, body: body && JSON.stringify(body),
  })
  const open = (task) => request('/sessions', 'POST', { tenant_id: 'tenant', task_id: task, lease_id: '1' })
  for (const task of ['first', 'second']) {
    const response = await open(task)
    assert.equal(response.status, 201)
    const { session_id: id } = await response.json()
    assert.equal((await request('/sessions/' + id, 'DELETE')).status, 204)
  }
  await recovered
  assert.equal((await open('third')).status, 503)
})

test('a task adds its approved websites to its own browser and to egress', { timeout: 10000 }, async (t) => {
  const dataDir = await mkdtemp(join(tmpdir(), 'browser-runner-origins-'))
  const launches = []
  const runner = createRunner({
    dataDir, token, maxSessions: 2, origins: ['https://crm.example.com'], proxyURL: 'http://egress:3128',
  }, async (config) => {
    const url = new URL(config.proxyURL)
    const auth = 'Basic ' + Buffer.from(url.username + ':' + url.password).toString('base64')
    launches.push({ origins: config.origins, auth })
    let exited
    return { port: 1, exited: new Promise((resolve) => { exited = resolve }), stop: async () => exited(true) }
  })
  runner.server.listen(0, '127.0.0.1')
  await once(runner.server, 'listening')
  t.after(async () => {
    await runner.close()
    await rm(dataDir, { recursive: true, force: true })
  })
  const base = 'http://127.0.0.1:' + runner.server.address().port
  const headers = { authorization: 'Bearer ' + token, 'content-type': 'application/json' }
  const open = (task, origins, tenant = 'A') => fetch(base + '/sessions', {
    method: 'POST', headers, body: JSON.stringify({ tenant_id: tenant, task_id: task, lease_id: '1', origins }),
  })
  const egress = (authority, credential, serverAuth = headers) =>
    fetch(base + '/egress?authority=' + encodeURIComponent(authority), {
      headers: { ...serverAuth, ...(credential && { 'x-browser-proxy-authorization': credential }) },
    })

  const health = await (await fetch(base + '/health', { headers })).json()
  assert.equal(health.task_origins, true)
  for (const origins of [['http://vendor.example.com'], ['https://10.0.0.1'], ['https://printer.local'], ['*'], 'https://vendor.example.com',
    Array.from({ length: 17 }, (_, i) => 'https://s' + i + '.example.com')]) {
    assert.equal((await open('bad', origins)).status, 400)
  }
  assert.equal(launches.length, 0)

  assert.equal((await egress('vendor.example.com:443')).status, 403)
  const first = await (await open('one', ['https://crm.example.com'])).json()
  assert.deepEqual(launches.at(-1).origins, ['https://crm.example.com'])
  assert.equal((await (await open('one', ['https://crm.example.com'])).json()).session_id, first.session_id)
  assert.equal(launches.length, 1)

  const second = await (await open('one', ['https://crm.example.com', 'https://vendor.example.com'])).json()
  assert.notEqual(second.session_id, first.session_id)
  assert.deepEqual(launches.at(-1).origins, ['https://crm.example.com', 'https://vendor.example.com'])
  const approved = launches.at(-1).auth
  const prior = launches[0].auth
  assert.equal((await open('other', ['https://other.example.com'], 'B')).status, 201)
  const unrelated = launches.at(-1).auth
  assert.equal((await egress('vendor.example.com:443', approved)).status, 204)
  assert.equal((await egress('vendor.example.com:443', unrelated)).status, 403)
  assert.equal((await egress('vendor.example.com:443', prior)).status, 403)
  assert.equal((await egress('other.example.com:443', unrelated)).status, 204)
  assert.equal((await egress('other.example.com:443', approved)).status, 403)
  assert.equal((await egress('vendor.example.com:443', approved, {})).status, 401)
  assert.equal((await egress('vendor.example.com:443')).status, 403)
  assert.equal((await fetch(base + '/sessions/' + second.session_id + '/park', { method: 'POST', headers })).status, 204)
  assert.equal((await egress('vendor.example.com:443', approved)).status, 403)
  assert.equal((await fetch(base + '/sessions/' + second.session_id, { method: 'DELETE', headers })).status, 204)
  assert.equal((await egress('vendor.example.com:443', approved)).status, 403)
})

test('a remote-only runner needs a remote browser and lets go of an expired one', { timeout: 10000 }, async (t) => {
  const dataDir = await mkdtemp(join(tmpdir(), 'browser-runner-remote-unit-'))
  const launches = []
  let stops = 0
  const runner = createRunner({ dataDir, token, maxSessions: 1, maxParked: 1, remoteOnly: true, idleMs: 60 }, async (config) => {
    launches.push([config.remote, config.origins])
    return { exited: new Promise(() => {}), stop: async () => { stops++ } }
  })
  t.after(async () => {
    await runner.close()
    await rm(dataDir, { recursive: true, force: true })
  })
  runner.server.listen(0, '127.0.0.1')
  await once(runner.server, 'listening')
  const url = 'http://127.0.0.1:' + runner.server.address().port
  const headers = { authorization: 'Bearer ' + token, 'content-type': 'application/json' }
  const origins = ['https://erp.example.com']
  const open = async (remote) => {
    const response = await fetch(url + '/sessions', {
      method: 'POST', headers, body: JSON.stringify({ tenant_id: 'A', task_id: 'one', lease_id: '1', origins, remote }),
    })
    return [response.status, await response.json()]
  }
  const remote = { id: 'browser-1', endpoint: 'wss://connect.vendor.example/?token=1', expires_at: Date.now() + 250 }
  assert.deepEqual(await open(), [400, { error: 'remote_browser_required' }])
  for (const invalid of [
    null, { ...remote, id: '../x' }, { ...remote, expires_at: '1' }, { ...remote, endpoint: 'ws://connect.vendor.example/' },
    { ...remote, endpoint: 'wss://10.0.0.1/' }, { ...remote, endpoint: 'https://connect.vendor.example/' },
    { ...remote, authorization: 'Basic abc' }, { ...remote, authorization: 'Bearer a\r\nX: 1' }, { ...remote, authorization: 7 },
    { ...remote, keep_alive: 'yes' },
  ]) {
    assert.deepEqual(await open(invalid), [400, { error: 'invalid_remote_browser' }])
  }
  const [status, first] = await open(remote)
  assert.equal(status, 201)
  assert.equal(first.remote, true)
  assert.deepEqual(launches, [[{ id: 'browser-1', endpoint: remote.endpoint, expiresAt: remote.expires_at }, origins]])
  // The same browser may come back with a new address.
  assert.equal((await open({ ...remote, endpoint: 'wss://connect.vendor.example/?token=2' }))[1].session_id, first.session_id)
  assert.equal((await fetch(url + '/sessions/' + first.session_id + '/park', { method: 'POST', headers })).status, 204)
  const health = async () => (await fetch(url + '/health', { headers })).json()
  assert.deepEqual(await health(), {
    active: 0, parked: 1, capacity: 1, parked_capacity: 1, task_origins: true, remote_browsers: true, remote_auth: true, remote_only: true,
  })
  while ((await health()).parked) await delay(30)
  assert.ok(Date.now() >= remote.expires_at)
  assert.equal(stops, 1)
})

test('a remote browser may need a key in a header and regular commands', async (t) => {
  const dataDir = await mkdtemp(join(tmpdir(), 'browser-runner-remote-auth-'))
  const launches = []
  const runner = createRunner({ dataDir, token, maxSessions: 1, maxParked: 1, remoteOnly: true }, async (config) => {
    launches.push(config.remote)
    let exit
    const exited = new Promise((resolve) => { exit = resolve })
    return { port: 1, exited, stop: async () => exit(true) }
  })
  t.after(async () => {
    await runner.close()
    await rm(dataDir, { recursive: true, force: true })
  })
  await new Promise((resolve) => runner.server.listen(0, '127.0.0.1', resolve))
  const remote = { id: 'ks-1', endpoint: 'wss://api.vendor.example/browser?browser=kitesurf', expires_at: Date.now() + 60000 }
  const response = await fetch('http://127.0.0.1:' + runner.server.address().port + '/sessions', {
    method: 'POST',
    headers: { authorization: 'Bearer ' + token, 'content-type': 'application/json' },
    body: JSON.stringify({
      tenant_id: 'A', task_id: 'one', lease_id: '1', origins: ['https://erp.example.org'],
      remote: { ...remote, authorization: 'Bearer test-only-key', keep_alive: true },
    }),
  })
  assert.equal(response.status, 201)
  assert.doesNotMatch(await response.text(), /test-only-key/)
  assert.deepEqual(launches, [{
    id: remote.id, endpoint: remote.endpoint, expiresAt: remote.expires_at, authorization: 'Bearer test-only-key', keepAlive: true,
  }])
})

// CQA reads this text to tell a wrong key from a full account
// (backend/browseragent/kitesurf). It needs no Chromium.
test('a refused remote browser names the HTTP status and never the key', { timeout: 20000 }, async (t) => {
  const base = await mkdtemp(join(tmpdir(), 'browser-runner-refused-'))
  let supplied
  const vendor = createServer()
  vendor.on('upgrade', (request, socket) => {
    supplied = request.headers.authorization
    const reason = 'Browser time limit exceeded for today'
    socket.end('HTTP/1.1 429 Too Many Requests\r\nContent-Length: ' + reason.length + '\r\nConnection: close\r\n\r\n' + reason)
  })
  vendor.listen(0, '127.0.0.1')
  await once(vendor, 'listening')
  const child = await launchPlaywright({
    origins: ['https://erp.example.org'],
    remote: { id: 'ks-1', endpoint: 'ws://127.0.0.1:' + vendor.address().port + '/browser?browser=kitesurf', authorization: 'Bearer test-only-key', keepAlive: true },
  }, { profile: base, output: base })
  t.after(async () => {
    await child.stop()
    vendor.close()
    await rm(base, { recursive: true, force: true })
  })
  const headers = { 'content-type': 'application/json', accept: 'application/json, text/event-stream' }
  const send = (message) => fetch('http://127.0.0.1:' + child.port + '/mcp', {
    method: 'POST', headers, body: JSON.stringify({ jsonrpc: '2.0', ...message }),
  })
  const started = await send({
    id: 1, method: 'initialize', params: { protocolVersion: '2025-06-18', capabilities: {}, clientInfo: { name: 'test', version: '1' } },
  })
  headers['mcp-session-id'] = started.headers.get('mcp-session-id')
  await started.text()
  await (await send({ method: 'notifications/initialized' })).text()
  const answer = await (await send({ id: 2, method: 'tools/call', params: { name: 'browser_snapshot', arguments: {} } })).text()
  assert.match(answer, /WebSocket error: \S+ 429\b.*?Browser time limit exceeded for today/)
  assert.match(answer, /"isError":true/)
  assert.doesNotMatch(answer, /test-only-key/)
  assert.equal(supplied, 'Bearer test-only-key')
})

test('the guard keeps a remote browser busy only on request, until it disconnects', async (t) => {
  const names = ['BROWSER_MCP_REMOTE_ORIGINS', 'BROWSER_MCP_REMOTE_KEEP_ALIVE_MS']
  t.after(() => names.forEach((name) => delete process.env[name]))
  process.env.BROWSER_MCP_REMOTE_ORIGINS = '["https://erp.example.org"]'
  const guard = createRequire(import.meta.url)('./remote-guard.cjs').default

  async function open(keepAliveMs) {
    process.env.BROWSER_MCP_REMOTE_KEEP_ALIVE_MS = keepAliveMs
    const sent = []
    const browser = Object.assign(new EventEmitter(), {
      newBrowserCDPSession: async () => Object.assign(new EventEmitter(), { send: async (method) => { sent.push(method) } }),
    })
    const context = { browser: () => browser, newCDPSession: async () => ({ send: async () => {} }) }
    const page = { context: () => context }
    // A second tab must not start a second timer.
    await guard({ page })
    await guard({ page })
    return { browser, beats: () => sent.filter((method) => method === 'Browser.getVersion').length }
  }
  const quiet = await open('')
  const busy = await open('20')
  while (busy.beats() < 3) await delay(5)
  assert.equal(quiet.beats(), 0)
  busy.browser.emit('disconnected')
  const beats = busy.beats()
  await delay(80)
  assert.equal(busy.beats(), beats)
})

test('a remote browser gets its key and regular commands only when it asks for them', () => {
  const origins = ['https://erp.example.org']
  const remote = { id: 'ks-1', endpoint: 'wss://vendor.example/browser' }
  const plain = remoteEnv({ origins, remote })
  assert.deepEqual(plain, { PLAYWRIGHT_MCP_CDP_ENDPOINT: remote.endpoint, BROWSER_MCP_REMOTE_ORIGINS: JSON.stringify(origins) })
  const { PLAYWRIGHT_MCP_CDP_HEADERS: header, BROWSER_MCP_REMOTE_KEEP_ALIVE_MS: every, ...rest } =
    remoteEnv({ origins, remote: { ...remote, authorization: 'Bearer test-only-key', keepAlive: true } })
  assert.deepEqual(rest, plain)
  assert.equal(header, 'Authorization: Bearer test-only-key')
  // Cloudflare ends a browser after a minute without a command.
  assert.ok(Number(every) > 0 && Number(every) <= 30000, every)
})
