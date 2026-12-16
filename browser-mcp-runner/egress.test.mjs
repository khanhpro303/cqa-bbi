import { once } from 'node:events'
import { request } from 'node:http'
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { createEgress, egressAuthorities, publicIPv4 } from './egress.mjs'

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
