import api from '../api'

/**
 * Reads one Server-Sent Events stream of the API until it ends or `signal`
 * aborts it. Uses fetch rather than EventSource so the Bearer token can be sent.
 * Rejects when the stream cannot be opened or breaks.
 */
export async function readEventStream(path: string, signal: AbortSignal, onEvent: (name: string, data: unknown) => void): Promise<void> {
  const open = () => {
    const token = localStorage.getItem('cqa_access_token')
    return fetch(`/api/v1${path}`, { headers: { Accept: 'text/event-stream', ...(token ? { Authorization: `Bearer ${token}` } : {}) }, signal })
  }
  let response = await open()
  if (response.status === 401) {
    // The axios interceptor renews the access token.
    await api.get('/profile')
    response = await open()
  }
  if (!response.ok || !response.body) throw Object.assign(new Error(`stream_failed_${response.status}`), { status: response.status })

  const reader = response.body.getReader()
  const decoder = new TextDecoder()
  let buffer = ''
  for (;;) {
    const { value, done } = await reader.read()
    if (done) return
    buffer += decoder.decode(value, { stream: true })
    for (let end = buffer.indexOf('\n\n'); end >= 0; end = buffer.indexOf('\n\n')) {
      const lines = buffer.slice(0, end).split('\n')
      buffer = buffer.slice(end + 2)
      const name = lines.find(line => line.startsWith('event:'))?.slice(6).trim()
      if (!name) continue // a heartbeat
      const data = lines.filter(line => line.startsWith('data:')).map(line => line.slice(5).trimStart()).join('\n')
      onEvent(name, data ? JSON.parse(data) : null)
    }
  }
}
