/** A person tagged in a message: `tag` is the text as written, `name` is set when they are linked in CQA. */
export interface MessageMention {
  tag: string
  name?: string
  avatar_url?: string
}

export type MessagePart = { text: string, mention?: MessageMention }

/** Cuts a message at its tags. Mentions come in reading order; one that is not in the text is skipped. */
export function splitMentions(text: string, mentions: MessageMention[] = []): MessagePart[] {
  const parts: MessagePart[] = []
  let end = 0
  for (const mention of mentions) {
    const start = mention.tag ? text.indexOf(mention.tag, end) : -1
    if (start < 0) continue
    if (start > end) parts.push({ text: text.slice(end, start) })
    parts.push({ text: mention.tag, mention })
    end = start + mention.tag.length
  }
  if (end < text.length || !parts.length) parts.push({ text: text.slice(end) })
  return parts
}

/** "Sales Admin 2 (Bbi - Châu)" for a linked person, else the name on Zalo. */
export function mentionLabel({ tag, name }: MessageMention): string {
  const zaloName = tag.replace(/^@/, '')
  return name && name !== zaloName ? `${name} (${zaloName})` : zaloName
}
