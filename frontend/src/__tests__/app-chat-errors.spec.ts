import { expect, it } from 'vitest'
import { chatError } from '../components/app-chat/words'
import en from '../i18n/app-chat-en'
import vi from '../i18n/app-chat-vi'

it('explains the saved ai_refused code as a service error in both languages', () => {
  for (const messages of [vi, en]) {
    const words: Record<string, string> = messages
    const label = chatError('ai_refused', { te: key => key in words, t: key => words[key] ?? key })
    expect(label).toBe(messages.apc_err_ai_refused)
    expect(label).toMatch(/model/i)
    expect(label).not.toMatch(/từ chối trả lời|declined to answer/i)
  }
})
