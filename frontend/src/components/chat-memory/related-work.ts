// The line a new work opens with when the bot thinks it repeats an open one.
// It is written by withRelatedWork in backend/engine/internal_work.go.
const relatedLine = /^Có thể trùng với #([A-Za-z0-9-]+)(?:: (.*?))?\.?$/

export interface RelatedWork { ref: string; title: string }

/** Separates that line from the words of the work. */
export function splitRelatedWork(detail?: string): { related: RelatedWork | null; rest: string } {
  const text = (detail || '').trim()
  const [first = '', ...rest] = text.split(/\r?\n/)
  const found = first.trim().match(relatedLine)
  if (!found) return { related: null, rest: text }
  return { related: { ref: found[1]!, title: found[2] || '' }, rest: rest.join('\n').trim() }
}
