import { once } from 'node:events'
import { request } from 'node:http'
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { createEgress, egressAuthorities, publicIPv4, runnerCheck } from './egress.mjs'

test('browser egress rejects off-policy CONNECT authorities and DNS to private addresses', async (t) => {
  assert.deepEqual([...egressAuthorities('https://example.org,https://fixture.example:8443')], ['example.org:443', 'fixture.example:8443'])
  for (const address of ['127.0.0.1', '100.64.0.1', '169.254.169.254', '172.20.1.4', '192.168.2.1', '2606:4700::1']) {
    assert.equal(publicIPv4(address), false)
  }
  let lookups = 0
  const server = createEgress(new Set(['example.org:443']), async () => {
    lookups++
    return [{ address: '127.0.0.1' }]
  })
  server.listen(0, '127.0.0.1')
  await once(server, 'listening')
  t.after(() => server.close())
  const requestConnect = (path) => new Promise((resolve, reject) => {
    const outgoing = request({ method: 'CONNECT', host: '127.0.0.1', port: server.address().port, path })
    outgoing.once('connect', (response, socket) => {
      socket.destroy()
      resolve(response.statusCode)
    })
    outgoing.once('error', reject)
    outgoing.end()
  })
  assert.equal(await requestConnect('other.example:443'), 403)
  assert.equal(lookups, 0)
  assert.equal(await requestConnect('example.org:443'), 403)
  assert.equal(lookups, 1)
})

test('browser egress asks the runner about a website outside its own list', async (t) => {
  const asked = []
  const server = createEgress(new Set(['example.org:443']), async () => [{ address: '10.0.0.8' }], async (authority, proxyAuth) => {
    asked.push([authority, proxyAuth])
    return authority === 'vendor.example.com:443'
  })
  server.listen(0, '127.0.0.1')
  await once(server, 'listening')
  t.after(() => server.close())
  const credential = 'Basic ' + Buffer.from('session:fixture').toString('base64')
  const status = (path, supplied = credential) => new Promise((resolve, reject) => {
    const headers = supplied ? { 'proxy-authorization': supplied } : {}
    const outgoing = request({ method: 'CONNECT', host: '127.0.0.1', port: server.address().port, path, headers })
    outgoing.once('connect', (response, socket) => {
      socket.destroy()
      resolve(response.statusCode)
    })
    outgoing.once('error', reject)
    outgoing.end()
  })
  assert.equal(await status('vendor.example.com:443', ''), 407)
  // An approved website still resolves only to public addresses.
  assert.equal(await status('Vendor.Example.com:443'), 403)
  assert.equal(await status('other.example.com:443'), 403)
  assert.equal(await status('10.0.0.8:443'), 403)
  assert.equal(await status('bad_host:443'), 403)
  assert.deepEqual(asked, [['vendor.example.com:443', credential], ['other.example.com:443', credential]])

  const seen = []
  const check = runnerCheck('http://browser-mcp-runner:8080', 'x'.repeat(32), async (url, options) => {
    seen.push([String(url), options.headers.authorization, options.headers['x-browser-proxy-authorization']])
    return { status: 204 }
  })
  assert.equal(await check('vendor.example.com:443', credential), true)
  assert.deepEqual(seen, [['http://browser-mcp-runner:8080/egress?authority=vendor.example.com%3A443', 'Bearer ' + 'x'.repeat(32), credential]])
  assert.throws(() => runnerCheck('http://browser-mcp-runner:8080/', 'x'.repeat(32)))
  assert.throws(() => runnerCheck('http://browser-mcp-runner:8080', 'short'))
})
