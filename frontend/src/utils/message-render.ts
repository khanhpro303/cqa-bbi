import { isVideoFile, isVideoName } from '../components/messages/messageFiles'

export interface ReminderMessageView {
  title?: string
  description?: string
  imageUrl?: string
}

export interface ImageMessageView {
  title?: string
  imageUrl: string
}

export interface ThirdPartyLinkMessageView {
  title?: string
  description?: string
  imageUrl?: string
  href: string
  source?: string
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value)
}

function parseJsonObject(value: unknown): Record<string, unknown> | null {
  if (isRecord(value)) return value
  if (typeof value !== 'string' || value.trim() === '') return null
  try {
    const parsed = JSON.parse(value)
    return isRecord(parsed) ? parsed : null
  } catch {
    return null
  }
}

function parseString(value: unknown): string {
  if (typeof value !== 'string') return ''
  return value.replace(/\r\n/g, '\n').trim()
}

function parseHttpUrl(value: unknown): string {
  const candidate = parseString(value)
  if (!candidate) return ''
  try {
    const url = new URL(candidate)
    if (url.protocol === 'http:' || url.protocol === 'https:') {
      return candidate
    }
    return ''
  } catch {
    return ''
  }
}

function isThirdPartyLinkAction(action: string): boolean {
  const normalized = action.toLowerCase()
  return normalized === 'recommened.link' || normalized === 'recommended.link'
}

function parseThirdPartyLinkRoot(root: Record<string, unknown>): ThirdPartyLinkMessageView | null {
  const action = parseString(root.action)
  if (!isThirdPartyLinkAction(action)) return null

  const params = parseJsonObject(root.params)
  const href = [root.href, root.description, params?.mediaTitle].map(parseHttpUrl).find(Boolean) || ''
  if (!href) return null

  const title = parseString(root.title) || (() => {
    const mediaTitle = parseString(params?.mediaTitle)
    return parseHttpUrl(mediaTitle) ? '' : mediaTitle
  })()

  const descriptionCandidate = parseString(root.description)
  const description = descriptionCandidate && descriptionCandidate !== href ? descriptionCandidate : ''

  const imageUrl = [root.thumb, params?.stream_icon].map(parseHttpUrl).find(Boolean) || ''
  const source = parseString(params?.src)

  return {
    title: title || undefined,
    description: description || undefined,
    imageUrl: imageUrl || undefined,
    href,
    source: source || undefined,
  }
}

/** What the button of a reminder opens or carries, on its card and on the lines about it. */
const REMINDER_BUTTONS = ['action.open.reminder', 'action.open.calendar.event', 'remind_topic']

/** What the buttons of a message of Zalo open, as text to look in. */
function buttonsOf(params: unknown): string {
  if (typeof params === 'string') return params
  const actions = isRecord(params) && Array.isArray(params.actions) ? params.actions : []
  return actions.map(action => isRecord(action) ? `${parseString(action.actionId)} ${parseString(action.actionType)}` : '').join(' ')
}

const noticeTime = new Intl.DateTimeFormat('vi-VN', { hour: '2-digit', minute: '2-digit', day: '2-digit', month: '2-digit', year: 'numeric', timeZone: 'Asia/Ho_Chi_Minh' })

/**
 * A line of Zalo about the chat ("A created the reminder B") that came without a title:
 * a sentence with a slot for each name, title or time, and those. The server reads it the
 * same way (backend/zaloimage/personal.go).
 */
function noticeSentence(params: Record<string, unknown> | null): string {
  for (const notice of [params, parseJsonObject(params?.customMsg)]) {
    const sentences = isRecord(notice?.msg) ? notice.msg : {}
    const sentence = parseString(sentences.vi) || parseString(sentences.en)
    if (!sentence) continue
    const parts = Array.isArray(notice?.highLightsV2) ? notice.highLightsV2 : []
    return sentence.replace(/%(\d+)\$s/g, (_, slot: string) => {
      const part: unknown = parts[Number(slot) - 1]
      if (!isRecord(part)) return ''
      const at = typeof part.ts === 'number' || typeof part.ts === 'string' ? Number(part.ts) : 0
      return parseString(part.dpn) || (at > 0 && at < 8.64e15 ? noticeTime.format(at) : '')
    }).trim()
  }
  return ''
}

/** A line of Zalo about the chat, which is a sentence and no card. */
function isNotice(root: Record<string, unknown>): boolean {
  return parseString(root.action) === 'msginfo.actionlist' || (!parseString(root.title) && !!noticeSentence(parseJsonObject(root.params)))
}

function isLikelyImageUrl(url: string): boolean {
  const lower = url.toLowerCase()
  return (
    /\.(png|jpe?g|gif|webp|bmp|svg)(\?|#|$)/.test(lower) ||
    /\/(jpg|jpeg|png|gif|webp)\//.test(lower) ||
    (lower.includes('zdn.vn') && (lower.includes('/jpg/') || lower.includes('/jpeg/') || lower.includes('/png/') || lower.includes('/gif/') || lower.includes('/webp/')))
  )
}

export function archivedMediaCaption(content: string, contentType: string, attachments: string): string | undefined {
  if (contentType !== 'image' && contentType !== 'file' && contentType !== 'video') return undefined
  const payload = parseJsonObject(content)
  if (!payload) return undefined

  let files: unknown
  try {
    files = JSON.parse(attachments)
  } catch {
    return undefined
  }
  if (!Array.isArray(files)) return undefined

  // A video plays from the channel's address too, so it needs no copy of ours.
  if (contentType !== 'image' && files.some(file => isRecord(file) && isVideoFile(file))) {
    // Zalo titles a video sent as a file with its name, which is no caption.
    const caption = parseString(payload.description) || (contentType === 'video' ? parseString(payload.title) : '')
    return parseHttpUrl(caption) || isVideoName(caption) ? '' : caption
  }

  if (contentType === 'video' || !files.some(file =>
    isRecord(file) && file.type === contentType && parseString(file.local_path).split('/')[2] === 'personal-zalo',
  )) {
    return undefined
  }

  if (contentType === 'file') return ''
  const caption = parseString(payload.description) || parseString(payload.title)
  return parseHttpUrl(caption) ? '' : caption
}

/**
 * A message taken back on Zalo. The channel then holds what Zalo tells about it, the ids of
 * the message and nothing a person wrote (personal-zalo-gateway, listener `undo`).
 */
export function isRecalledMessage(content: string): boolean {
  if (!content.includes('"deleteMsg"')) return false
  const root = parseJsonObject(content)
  return !!root && 'globalMsgId' in root && 'cliMsgId' in root && 'deleteMsg' in root
}

/** The still picture Zalo sends with a video, when it sends one. */
export function videoPoster(content: string): string {
  const url = parseHttpUrl(parseJsonObject(content)?.thumb)
  return url.startsWith('https:') ? url : ''
}

export function parseImageMessagePayload(content: string): ImageMessageView | null {
  const root = parseJsonObject(content)
  if (!root) return null

  const action = parseString(root.action)
  if (action === 'rtf' || isNotice(root)) return null
  if (isThirdPartyLinkAction(action)) return null

  const messageType = typeof root.type === 'string' || typeof root.type === 'number'
    ? String(root.type).trim()
    : ''
  if (action === 'show.profile' && messageType === '8') return null

  const params = parseJsonObject(root.params)
  const candidates = [root.thumb, root.href, params?.hd].filter((value): value is string => typeof value === 'string' && value.trim().length > 0)
  const imageUrl = candidates.find((url) => isLikelyImageUrl(url.trim()))?.trim()
  if (!imageUrl) return null

  const title = typeof root.title === 'string' ? root.title.replace(/\r\n/g, '\n').trim() : ''
  return { title, imageUrl }
}

export function parseThirdPartyLinkMessagePayload(content: string): ThirdPartyLinkMessageView | null {
  const root = parseJsonObject(content)
  if (!root) return null
  return parseThirdPartyLinkRoot(root)
}

export function parseStructuredMessageText(content: string): string | null {
  const root = parseJsonObject(content)
  if (!root) return null

  const reminder = parseReminderPayload(content)
  if (reminder) return [reminder.title, reminder.description].filter(Boolean).join('\n') || null

  if (parseString(root.action) === 'rtf' || isNotice(root)) return parseString(root.title) || noticeSentence(parseJsonObject(root.params)) || null

  const thirdPartyLink = parseThirdPartyLinkRoot(root)
  if (thirdPartyLink) {
    if (thirdPartyLink.title && thirdPartyLink.title !== thirdPartyLink.href) {
      return `${thirdPartyLink.title}\n${thirdPartyLink.href}`
    }
    return thirdPartyLink.href
  }

  return null
}

/**
 * A reminder of Zalo: its card when it falls due, and the line that tells it was set,
 * changed or taken away. The card has what it is about as its title and the time below it;
 * a line says both in one sentence.
 */
export function parseReminderPayload(content: string): ReminderMessageView | null {
  const root = parseJsonObject(content)
  if (!root) return null

  if (isThirdPartyLinkAction(parseString(root.action))) return null
  const params = parseJsonObject(root.params)
  const title = parseString(root.title) || noticeSentence(params)
  const notice = isNotice(root)
  const buttons = buttonsOf(root.params)
  if (!REMINDER_BUTTONS.some(button => buttons.includes(button)) &&
    !(notice && (/nhắc hẹn|reminder/i.test(title) || /alarm|calendar/i.test(parseString(params?.iconUrl))))) return null

  const below = parseString(root.description)
  const description = title.includes(below) ? '' : below
  const imageUrl = notice ? '' : [root.thumb, root.href].map(parseHttpUrl).find(Boolean)
  if (!title && !description && !imageUrl) return null
  return { title: title || undefined, description: description || undefined, imageUrl: imageUrl || undefined }
}

/** A reminder in one line: what it is about, then when. */
export function reminderWords({ title, description }: ReminderMessageView): string {
  return [title, description].filter(Boolean).join(' · ')
}
