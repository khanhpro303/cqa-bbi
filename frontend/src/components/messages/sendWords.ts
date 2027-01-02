import type { Translator } from '../agent-sessions/sessionFormat'
import { messageFiles, isImageFile, isVideoFile } from './messageFiles'
import { archivedMediaCaption, isRecalledMessage, parseImageMessagePayload, parseReminderPayload, parseStructuredMessageText, parseThirdPartyLinkMessagePayload, reminderWords } from '../../utils/message-render'
import type { LastMessage, Message } from '../../stores/conversations'

/** Why a message did not go out, in the words of its channel where that has its own. */
export const sendError = (code: string, channelType: string, { t, te }: Translator): string =>
  t([`msg_send_err_${code}_${channelType}`, `msg_send_err_${code}`].find(key => te(key)) ?? 'msg_send_err_rejected')

/** The words of a message, or what stands for them. */
export function messageWords(message: Pick<Message, 'content' | 'content_type' | 'attachments'>, t: Translator['t']): string {
  const { content = '', content_type: type, attachments } = message
  if (isRecalledMessage(content)) return t('msg_recalled_note')
  const caption = archivedMediaCaption(content, type, attachments)
  if (caption) return caption
  const files = messageFiles(attachments)
  if (caption === undefined) {
    const reminder = parseReminderPayload(content)
    if (reminder) return `${t('msg_reminder')}: ${reminderWords(reminder)}`
    const link = parseThirdPartyLinkMessagePayload(content)
    if (link) return link.title || link.href
    if (parseImageMessagePayload(content)) return t('msg_image_note')
    const text = parseStructuredMessageText(content) || content
    if (text.trim()) return text
  }
  if (type === 'sticker') return t('msg_sticker_note')
  if (files.some(isImageFile)) return t('msg_image_note')
  if (files[0] && isVideoFile(files[0]) && !files[0].name) return t('msg_video_note')
  return files[0]?.name || t('msg_file_note')
}

/**
 * The same for words that come cut short: the last message of a row in the list, a quoted
 * one. Some channels keep a picture or a link as JSON, and half of that can only be
 * searched for its title; a message without words comes as its kind, "[image]".
 */
export function lastWords({ text, words, content_type: type = '' }: Pick<LastMessage, 'text' | 'words'> & { content_type?: string }, t: Translator['t']): string {
  if (words) return words
  // Cut short it is no JSON any more, but it begins the same.
  if (/^\s*\{\s*"globalMsgId"/.test(text)) return t('msg_recalled_note')
  const kind = /^\[(\w+)\]$/.exec(text.trim())?.[1] ?? type
  if (/^\s*\{\s*"/.test(text)) {
    const titles = [...text.matchAll(/"(?:title|description)"\s*:\s*("(?:[^"\\]|\\.)+")/g)].map(([, title]) => { try { return String(JSON.parse(title!)) } catch { return '' } })
    const title = titles.find(words => words.trim() && !/^https?:/.test(words))
    if (title) return title
  } else if (text.trim() && !/^\[\w+\]$/.test(text.trim())) return text
  return t(kind === 'sticker' ? 'msg_sticker_note' : kind.startsWith('image') || kind === 'photo' ? 'msg_image_note' : kind.startsWith('video') ? 'msg_video_note' : 'msg_file_note')
}

/** The words beside a quoted message's picture: what it was when it said nothing of its own. */
export function quoteWords({ text, file }: NonNullable<Message['quote']>, t: Translator['t']): string {
  if (file && text !== '[sticker]' && (/^(\[\w+\])?$/.test(text.trim()) || text === file.name)) {
    if (file.kind === 'video') return t('msg_video_note')
    if (file.kind === 'image') return t('msg_image_note')
    return file.name || t('msg_file_note')
  }
  return lastWords({ text }, t)
}

/** An agent's answer the way it is written in a chat app, which knows no headings, tables or bold: plain lines. */
export function plainAnswer(markdown: string): string {
  return markdown
    .replace(/\r/g, '')
    .replace(/^```.*$/gm, '')
    .replace(/^[ \t]{0,3}#{1,6}[ \t]+/gm, '')
    .replace(/^[ \t]{0,3}>[ \t]?/gm, '')
    .replace(/^[ \t]*[-*+][ \t]+/gm, '- ')
    .replace(/^[ \t]*\|?[ \t:|-]*-{3,}[ \t:|-]*\|?[ \t]*$\n?/gm, '')
    .replace(/^[ \t]*\|(.+)\|[ \t]*$/gm, (_, cells: string) => cells.split('|').map(cell => cell.trim()).filter(Boolean).join(' - '))
    .replace(/!\[([^\]]*)\]\([^)]*\)/g, '$1')
    .replace(/\[([^\]]+)\]\((https?:[^)\s]+)\)/g, (_, words: string, url: string) => (words === url ? url : `${words}: ${url}`))
    .replace(/\[([^\]]+)\]\([^)]*\)/g, '$1')
    .replace(/(\*\*|__)(?=\S)([\s\S]*?\S)\1/g, '$2')
    .replace(/(^|[^\w*])\*(?=\S)([^*\n]*\S)\*(?!\w)/g, '$1$2')
    .replace(/`([^`\n]+)`/g, '$1')
    .replace(/\n{3,}/g, '\n\n')
    .trim()
}
