const returnKey = 'cqa_internal_work_return'
const uuidPathPart = '[0-9a-f]{8}-[0-9a-f]{4}-[1-8][0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}'
const internalWorkPath = new RegExp(`^/[^/?#]{1,128}/chat-memory\\?(?:[^#]*&)?tab=internal-work(?:&[^#]*)?$`, 'i')
const uuid = new RegExp(`^${uuidPathPart}$`, 'i')
// A company's first address segment: its short name or its ID.
const tenantSegment = /^[a-z0-9](?:[a-z0-9-]*[a-z0-9])$/i
const attachmentID = /^[0-9a-f]{32}$/i

export function internalWorkReturnTarget(fullPath: string): string {
  if (!internalWorkPath.test(fullPath) || fullPath.startsWith('//')) return ''
  try {
    const parsed = new URL(fullPath, window.location.origin)
    if (parsed.origin !== window.location.origin || parsed.searchParams.get('tab') !== 'internal-work') return ''
    const path = parsed.pathname.split('/').filter(Boolean)
    const caseId = parsed.searchParams.get('case') || ''
    const attachmentId = parsed.searchParams.get('attachment') || ''
    if (path.length !== 2 || !tenantSegment.test(path[0]) || path[1] !== 'chat-memory' ||
        !uuid.test(caseId) || (attachmentId && !attachmentID.test(attachmentId))) return ''
    return parsed.pathname + parsed.search
  } catch {
    return ''
  }
}

// What the bot links staff to: on "Trợ lý của tôi" a Zalo account to confirm or
// a task, and on the home page the account of someone who has no such page, a
// note to save in the second brain, or the suggestions of the day in the chat.
const botLink = new RegExp(`^/[a-z0-9](?:[a-z0-9-]*[a-z0-9])(?:(?:/my-assistants\\?(?:zalo|task)|\\?(?:confirm_zalo|note_draft))=${uuidPathPart}|\\?chat=suggestions)$`, 'i')

// The links staff open from a message, kept over the sign-in.
function returnTarget(fullPath: string): string {
  return botLink.test(fullPath) ? fullPath : internalWorkReturnTarget(fullPath)
}

export function rememberReturnTarget(fullPath: string) {
  const target = returnTarget(fullPath)
  if (target) sessionStorage.setItem(returnKey, target)
}

export function takeReturnTarget(): string {
  const stored = sessionStorage.getItem(returnKey) || ''
  sessionStorage.removeItem(returnKey)
  return returnTarget(stored)
}
