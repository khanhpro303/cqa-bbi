// @vitest-environment happy-dom
import { beforeEach, describe, expect, it } from 'vitest'
import {
  internalWorkReturnTarget, rememberInternalWorkReturnTarget, takeInternalWorkReturnTarget,
} from '../utils/internal-work-return'

const caseId = '1dd97edf-faba-4de2-bf51-9d2673d68602'
const attachmentId = '27d2a5ad8d384f4f93c3d0f7bc673b81'
const tenantId = '30753255-b6b4-4f67-a682-9bf944a0ea3e'
// Go's url.Values encoder sorts these keys alphabetically in staff notices.
const target = `/${tenantId}/chat-memory?attachment=${attachmentId}&case=${caseId}&tab=internal-work`

describe('internal work login return', () => {
  beforeEach(() => sessionStorage.clear())

  it('keeps one validated internal-work deep link until sign-in completes', () => {
    expect(internalWorkReturnTarget(target)).toBe(target)
    rememberInternalWorkReturnTarget(target)
    expect(takeInternalWorkReturnTarget()).toBe(target)
    expect(takeInternalWorkReturnTarget()).toBe('')
  })

  it('rejects unrelated and malformed return routes', () => {
    expect(internalWorkReturnTarget('/tenant-1/messages')).toBe('')
    expect(internalWorkReturnTarget(`/tenant-1/chat-memory?tab=cases&case=${caseId}`)).toBe('')
    expect(internalWorkReturnTarget('/tenant-1/chat-memory?tab=internal-work&case=../../settings')).toBe('')
    expect(internalWorkReturnTarget(`//evil.example/chat-memory?tab=internal-work&case=${caseId}`)).toBe('')
  })
})
