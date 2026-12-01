// Parses QC evaluation evidence into chat messages.
//
// The AI quotes the transcript it was given (backend ai.FormatChatTranscript):
//   [2026-10-11T08:09:17+07:00] Bulldog Helmets (agent): Mũ Bulldog Dogo thanh lí còn 999k ạ
// Several lines often come back joined into one string, sometimes with a
// [message_id=...] tag after the time. Anything we cannot read as a transcript
// returns null so the caller shows the original text unchanged.

export type EvidenceRole = 'customer' | 'agent' | 'system' | 'unknown'

export interface TranscriptAttachment {
  type: string
  name?: string
  local_path?: string
  url?: string
}

export interface EvidenceMessage {
  at: string
  atMs: number | null
  name: string
  role: EvidenceRole
  text: string
  attachments?: readonly TranscriptAttachment[]
  notice?: boolean
}

export interface EvidenceParseHints {
  customerName?: string
  agentName?: string
}

const TIME = String.raw`\d{4}-\d{2}-\d{2}[T ]\d{2}:\d{2}(?::\d{2}(?:\.\d+)?)?(?:Z|[+-]\d{2}:?\d{2})?`
const MARKER = new RegExp(String.raw`\[(${TIME})\](?:\s*\[message_id=[^\]]*\])?\s*`, 'g')
const ROLE_WORDS = 'customer|agent|staff|page|oa|bot|chatbot|ai|assistant|system|khách|khach|nhân viên|nhan vien'
const ROLE_HEADER = new RegExp(String.raw`^([^\n]{0,160}?)\s*\((${ROLE_WORDS})\)\s*:\s*`, 'i')
const LINE_WITH_ROLE = new RegExp(String.raw`^([^\n]{1,160}?)\s*\((${ROLE_WORDS})\)\s*:\s*`, 'i')
const PLAIN_HEADER = /^([^:\n]{1,80}):\s+/
const WRAPPING_QUOTES = /^["“”'‘’«»]+|["“”'‘’«»]+$/g
const LEADING_FILLER = /^[\s.…\-–—"“”'‘’«»]*$/

function roleFromWord(word: string): EvidenceRole {
  const value = word.trim().toLowerCase()
  if (value === 'customer' || value === 'khách' || value === 'khach') return 'customer'
  if (value === 'system') return 'system'
  return 'agent'
}

function sameName(left: string, right?: string): boolean {
  if (!right) return false
  const normalize = (value: string) => value.normalize('NFC').trim().toLocaleLowerCase('vi')
  return normalize(left) !== '' && normalize(left) === normalize(right)
}

function roleFromName(name: string, hints: EvidenceParseHints): EvidenceRole {
  if (sameName(name, hints.customerName)) return 'customer'
  if (sameName(name, hints.agentName)) return 'agent'
  return 'unknown'
}

function parseTime(value: string): number | null {
  const ms = Date.parse(value.replace(' ', 'T'))
  return Number.isFinite(ms) ? ms : null
}

function parseBody(body: string, hints: EvidenceParseHints): Pick<EvidenceMessage, 'name' | 'role' | 'text'> {
  const withRole = body.match(ROLE_HEADER)
  if (withRole) {
    return { name: withRole[1].trim(), role: roleFromWord(withRole[2]), text: body.slice(withRole[0].length).trim() }
  }
  const plain = body.match(PLAIN_HEADER)
  if (plain) {
    const name = plain[1].trim()
    const role = roleFromName(name, hints)
    if (role !== 'unknown') return { name, role, text: body.slice(plain[0].length).trim() }
  }
  return { name: '', role: 'unknown', text: body.trim() }
}

function parseTimed(source: string, hints: EvidenceParseHints): EvidenceMessage[] | null {
  const markers = [...source.matchAll(MARKER)]
  if (!markers.length) return null
  if (!LEADING_FILLER.test(source.slice(0, markers[0].index))) return null

  const messages: EvidenceMessage[] = []
  markers.forEach((marker, index) => {
    const start = (marker.index ?? 0) + marker[0].length
    const end = index + 1 < markers.length ? markers[index + 1].index ?? source.length : source.length
    const body = source.slice(start, end).trim()
    const parsed = parseBody(body, hints)
    messages.push({ at: marker[1], atMs: parseTime(marker[1]), ...parsed })
  })
  // A bare list of times with no names or roles is not worth a chat view.
  if (!messages.some(message => message.role !== 'unknown')) return null
  return messages.filter(message => message.text || message.name)
}

function parseLines(source: string): EvidenceMessage[] | null {
  const lines = source.split(/\r?\n/).map(line => line.trim()).filter(Boolean)
  if (!lines.length) return null
  const messages: EvidenceMessage[] = []
  for (const line of lines) {
    const match = line.match(LINE_WITH_ROLE)
    if (!match) {
      if (!messages.length) return null
      messages[messages.length - 1].text += `\n${line}`
      continue
    }
    messages.push({ at: '', atMs: null, name: match[1].trim(), role: roleFromWord(match[2]), text: line.slice(match[0].length).trim() })
  }
  return messages
}

export function parseEvidenceTranscript(evidence: string | null | undefined, hints: EvidenceParseHints = {}): EvidenceMessage[] | null {
  if (typeof evidence !== 'string') return null
  const source = evidence.trim().replace(WRAPPING_QUOTES, '').trim()
  if (!source) return null
  // Text with transcript times is read only as a timed transcript, so a
  // sentence that merely quotes one line stays plain text.
  if (new RegExp(MARKER.source).test(source)) return parseTimed(source, hints)
  return parseLines(source)
}

const VN_TIME_ZONE = 'Asia/Ho_Chi_Minh'

function vnParts(ms: number): Record<string, string> {
  const parts = new Intl.DateTimeFormat('en-GB', {
    timeZone: VN_TIME_ZONE,
    year: 'numeric', month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', hourCycle: 'h23',
  }).formatToParts(new Date(ms))
  return Object.fromEntries(parts.map(part => [part.type, part.value]))
}

// Formats a message time in Vietnam time as "dd/MM HH:mm", adding the year
// when it is not the current year.
export function formatEvidenceTime(message: Pick<EvidenceMessage, 'at' | 'atMs'>, now: number = Date.now()): string {
  if (message.atMs == null) return message.at
  const parts = vnParts(message.atMs)
  const currentYear = vnParts(now).year
  const date = parts.year === currentYear ? `${parts.day}/${parts.month}` : `${parts.day}/${parts.month}/${parts.year.slice(-2)}`
  return `${date} ${parts.hour}:${parts.minute}`
}

// One-line text for tight spaces such as activity feeds: "Name: text · Name: text".
export function evidencePreview(evidence: string | null | undefined, hints: EvidenceParseHints = {}): string {
  const messages = parseEvidenceTranscript(evidence, hints)
  if (!messages) return (evidence || '').trim()
  return messages.map(message => (message.name ? `${message.name}: ${message.text}` : message.text)).join(' · ')
}

export function initialsOf(name: string): string {
  const words = name.normalize('NFC').trim().split(/\s+/).filter(word => /\p{L}|\p{N}/u.test(word))
  if (!words.length) return '?'
  const first = [...words[0]][0] || ''
  const last = words.length > 1 ? [...words[words.length - 1]][0] || '' : ''
  return (first + last).toLocaleUpperCase('vi')
}

const AVATAR_COLORS = ['#5C6BC0', '#26A69A', '#EF6C00', '#AB47BC', '#29B6F6', '#EC407A', '#7CB342', '#8D6E63']

export function avatarColorOf(name: string): string {
  let hash = 0
  for (const char of name) hash = (hash * 31 + (char.codePointAt(0) || 0)) >>> 0
  return AVATAR_COLORS[hash % AVATAR_COLORS.length]
}
