import type { KnowledgeImage } from '../../api/knowledgeImages'

/** One message of a test chat. `me` is the person who tries, `bot` the bot, `system` a line between them. */
export interface TestLine {
  id: string
  from: 'me' | 'bot' | 'system'
  text: string
  at: string
  /** What this message is, said above it: the real app shows no such line. */
  label?: string
  /** Who speaks for the bot, in a group. */
  name?: string
  images?: KnowledgeImage[]
}

let count = 0
export function testLine(from: TestLine['from'], text: string, more: Partial<TestLine> = {}): TestLine {
  count += 1
  return { id: `test-${count}`, from, text, at: new Date().toISOString(), ...more }
}

/** Motion tells who gets the message next. Without it the messages come at once. */
export const calm = () => typeof window.matchMedia === 'function' && window.matchMedia('(prefers-reduced-motion: reduce)').matches
export const pause = (ms: number) => (calm() ? Promise.resolve() : new Promise<void>(resolve => { setTimeout(resolve, ms) }))
