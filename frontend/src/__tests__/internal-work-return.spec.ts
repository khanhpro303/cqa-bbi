// @vitest-environment happy-dom
import { beforeEach, describe, expect, it } from 'vitest'
import {
  internalWorkReturnTarget, rememberReturnTarget, takeReturnTarget,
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
    rememberReturnTarget(target)
    expect(takeReturnTarget()).toBe(target)
    expect(takeReturnTarget()).toBe('')
  })

  it('keeps the links of the bot to a person\'s assistants', () => {
    for (const link of [`/bbi/my-assistants?zalo=${caseId}`, `/${tenantId}/my-assistants?task=${caseId}`]) {
      rememberReturnTarget(link)
      expect(takeReturnTarget()).toBe(link)
    }
    for (const link of ['/bbi/my-assistants', '/bbi/my-assistants?zalo=1', `//evil.example/my-assistants?zalo=${caseId}`,
      `/bbi/my-assistants?zalo=${caseId}&next=//evil.example`, `/bbi/settings?zalo=${caseId}`]) {
      rememberReturnTarget(link)
      expect(takeReturnTarget()).toBe('')
    }
  })

  it('keeps the link that asks whose a Zalo account is, on the home page', () => {
    for (const link of [`/bbi?confirm_zalo=${caseId}`, `/${tenantId}?confirm_zalo=${caseId}`]) {
      rememberReturnTarget(link)
      expect(takeReturnTarget()).toBe(link)
    }
    for (const link of ['/bbi', '/bbi?confirm_zalo=1', `/?confirm_zalo=${caseId}`, `//evil.example?confirm_zalo=${caseId}`,
      `/bbi?confirm_zalo=${caseId}&next=//evil.example`, `/bbi/settings?confirm_zalo=${caseId}`, `/bbi?zalo=${caseId}`]) {
      rememberReturnTarget(link)
      expect(takeReturnTarget()).toBe('')
    }
  })

  it('keeps the link to a note that was drafted on Zalo', () => {
    rememberReturnTarget(`/bbi?note_draft=${caseId}`)
    expect(takeReturnTarget()).toBe(`/bbi?note_draft=${caseId}`)
    rememberReturnTarget('/bbi?chat=suggestions') // from Telegram's own browser, which is not signed in
    expect(takeReturnTarget()).toBe('/bbi?chat=suggestions')
    for (const link of ['/bbi?chat=history', '/bbi?chat=suggestions&next=//evil.example', '/bbi?note_draft=1', `/bbi/settings?note_draft=${caseId}`, `/bbi?note_draft=${caseId}&next=//evil.example`]) {
      rememberReturnTarget(link)
      expect(takeReturnTarget()).toBe('')
    }
  })

  it('rejects unrelated and malformed return routes', () => {
    expect(internalWorkReturnTarget('/tenant-1/messages')).toBe('')
    expect(internalWorkReturnTarget(`/tenant-1/chat-memory?tab=cases&case=${caseId}`)).toBe('')
    expect(internalWorkReturnTarget('/tenant-1/chat-memory?tab=internal-work&case=../../settings')).toBe('')
    expect(internalWorkReturnTarget(`//evil.example/chat-memory?tab=internal-work&case=${caseId}`)).toBe('')
  })
})
