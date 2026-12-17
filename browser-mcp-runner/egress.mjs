import { lookup } from 'node:dns/promises'
import { createServer } from 'node:http'
import { BlockList, connect, isIPv4 } from 'node:net'
import { fileURLToPath } from 'node:url'

const localAddresses = new BlockList()
for (const [address, bits] of [
  ['0.0.0.0', 8], ['10.0.0.0', 8], ['100.64.0.0', 10], ['127.0.0.0', 8],
  ['169.254.0.0', 16], ['172.16.0.0', 12], ['192.0.0.0', 24], ['192.0.2.0', 24],
  ['192.88.99.0', 24], ['192.168.0.0', 16], ['198.18.0.0', 15], ['198.51.100.0', 24],
  ['203.0.113.0', 24], ['224.0.0.0', 3],
]) localAddresses.addSubnet(address, bits, 'ipv4')

export function publicIPv4(address) {
  return isIPv4(address) && !localAddresses.check(address, 'ipv4')
}

export function egressAuthorities(origins) {
  return new Set(origins.split(',').map((raw) => {
    const origin = raw.trim()
    const url = new URL(origin)
    if (url.origin !== origin || url.protocol !== 'https:' ||
        isIPv4(url.hostname) || !url.hostname.includes('.')) throw new Error('invalid browser egress origin')
    return url.hostname + ':' + (url.port || '443')
  }))
}

const hostPort = /^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+:[1-9][0-9]{0,4}$/i
const askable = (target) => hostPort.test(target) && !isIPv4(target.split(':')[0])

// Ask the runner whether the connecting browser is approved for this website.
export function runnerCheck(runnerURL, token, fetcher = fetch) {
  const base = new URL(runnerURL)
  if (!['http:', 'https:'].includes(base.protocol) || base.origin !== runnerURL || Buffer.byteLength(token) < 32) {
    throw new Error('invalid browser runner for egress')
  }
  return async (target, proxyAuth) => {
    const url = new URL('/egress', base)
    url.searchParams.set('authority', target)
    const response = await fetcher(url, {
      headers: { authorization: 'Bearer ' + token, 'x-browser-proxy-authorization': proxyAuth }, redirect: 'error', signal: AbortSignal.timeout(3000),
    })
    return response.status === 204
  }
}

export function createEgress(allowed, resolve = lookup, check) {
  const server = createServer((_, response) => response.writeHead(405).end())
  server.on('connect', (request, socket, head) => {
    socket.on('error', () => socket.destroy())
    socket.setTimeout(60000, () => socket.destroy())
    const deny = () => socket.end('HTTP/1.1 403 Forbidden\r\nConnection: close\r\n\r\n')
    void (async () => {
      if (!allowed.has(request.url)) {
        if (!check || !askable(request.url)) return deny()
        const proxyAuth = request.headers['proxy-authorization']
        if (!proxyAuth) {
          return socket.end('HTTP/1.1 407 Proxy Authentication Required\r\nProxy-Authenticate: Basic realm="CQA browser"\r\nConnection: close\r\n\r\n')
        }
        if (!await check(request.url.toLowerCase(), proxyAuth)) return deny()
      }
      const [hostname, port] = request.url.split(':')
      const entries = await resolve(hostname, { family: 4, all: true })
      if (!entries.length || entries.some(({ address }) => !publicIPv4(address)) || socket.destroyed) return deny()
      // Use the checked numeric address so DNS cannot change between validation and dial.
      const upstream = connect({ host: entries[0].address, port: Number(port) })
      const close = () => upstream.destroy()
      socket.once('close', close)
      upstream.setTimeout(60000, close)
      upstream.once('error', () => socket.destroy())
      upstream.once('close', () => socket.destroy())
      upstream.once('connect', () => {
        socket.write('HTTP/1.1 200 Connection Established\r\n\r\n')
        if (head.length) upstream.write(head)
        upstream.pipe(socket)
        socket.pipe(upstream)
      })
    })().catch(deny)
  })
  return server
}

if (process.argv[1] === fileURLToPath(import.meta.url)) {
  const runnerURL = process.env.BROWSER_MCP_RUNNER_URL ?? ''
  const check = runnerURL ? runnerCheck(runnerURL, process.env.BROWSER_MCP_RUNNER_TOKEN ?? '') : undefined
  const server = createEgress(egressAuthorities(process.env.BROWSER_MCP_ALLOWED_ORIGINS ?? ''), lookup, check)
  server.listen(3128)
}
