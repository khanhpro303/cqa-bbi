import type { ChatAgent, ChatMention } from './types'

/** The "@…" the caret stands in: where it begins, and what was typed of the name. */
export interface Tag { from: number; query: string }

const LONGEST = 60

/** Finds the tag being typed. An "@" within a word is an address, not a tag. */
export function tagAt(text: string, caret: number, tagged: ChatMention[]): Tag | null {
  if (caret < 1) return null
  const from = text.lastIndexOf('@', caret - 1)
  if (from < 0 || (from > 0 && !/\s/.test(text[from - 1]!))) return null
  const query = text.slice(from + 1, caret)
  if (query.length > LONGEST || query.includes('\n')) return null
  // The name is there already; what follows is what the agent is asked to do.
  return tagged.some(m => query.startsWith(`${m.name} `)) ? null : { from, query }
}

const plain = (text: string) => text.normalize('NFD').replace(/\p{M}/gu, '').toLowerCase().replaceAll('đ', 'd')

/** The agents a query may mean, with or without its accents: by the beginning of any word of the name. */
export function agentsLike(agents: ChatAgent[], query: string): ChatAgent[] {
  const asked = plain(query)
  if (asked.startsWith(' ')) return []
  return agents.filter(({ name }) => ` ${plain(name)}`.includes(` ${asked}`))
}

/** Those of the mentions whose names are in the text still. */
export function taggedIn(text: string, mentions: ChatMention[]): ChatMention[] {
  const tags = tagPieces(text, mentions).filter(piece => piece.tag).map(piece => piece.text)
  return mentions.filter(m => tags.includes(`@${m.name}`))
}

/** A text in pieces: the names tagged in it stand out. */
export function tagPieces(text: string, mentions: ChatMention[] = []): { text: string; tag: boolean }[] {
  const names = mentions.map(m => `@${m.name}`).sort((a, b) => b.length - a.length)
  const pieces: { text: string; tag: boolean }[] = []
  for (let rest = text; rest;) {
    const next = names.map(name => ({ name, at: rest.indexOf(name) })).filter(({ at }) => at >= 0).sort((a, b) => a.at - b.at)[0]
    if (!next) { pieces.push({ text: rest, tag: false }); break }
    if (next.at) pieces.push({ text: rest.slice(0, next.at), tag: false })
    pieces.push({ text: next.name, tag: true })
    rest = rest.slice(next.at + next.name.length)
  }
  return pieces
}
