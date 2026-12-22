const internalWorkReturnKey = 'cqa_internal_work_return'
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

export function rememberInternalWorkReturnTarget(fullPath: string) {
  const target = internalWorkReturnTarget(fullPath)
  if (target) sessionStorage.setItem(internalWorkReturnKey, target)
}

export function takeInternalWorkReturnTarget(): string {
  const stored = sessionStorage.getItem(internalWorkReturnKey) || ''
  sessionStorage.removeItem(internalWorkReturnKey)
  return internalWorkReturnTarget(stored)
}
