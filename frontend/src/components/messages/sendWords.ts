import type { Translator } from '../agent-sessions/sessionFormat'
import { messageFiles, isImageFile } from './messageFiles'
import { archivedMediaCaption, parseImageMessagePayload, parseReminderPayload, parseStructuredMessageText, parseThirdPartyLinkMessagePayload } from '../../utils/message-render'
import type { LastMessage, Message } from '../../stores/conversations'

/** Why a message did not go out. */
export const sendError = (code: string, { t, te }: Translator): string => t(te(`msg_send_err_${code}`) ? `msg_send_err_${code}` : 'msg_send_err_rejected')

/** The words of a message, or what stands for them. */
export function messageWords(message: Pick<Message, 'content' | 'content_type' | 'attachments'>, t: Translator['t']): string {
  const { content = '', content_type: type, attachments } = message
  const caption = archivedMediaCaption(content, type, attachments)
  if (caption) return caption
  const files = messageFiles(attachments)
  if (caption === undefined) {
    const reminder = parseReminderPayload(content)
    if (reminder) return `${t('msg_reminder')}: ${reminder.description || reminder.title}`
    const link = parseThirdPartyLinkMessagePayload(content)
    if (link) return link.title || link.href
    if (parseImageMessagePayload(content)) return t('msg_image_note')
    const text = parseStructuredMessageText(content) || content
    if (text.trim()) return text
  }
  if (type === 'sticker') return t('msg_sticker_note')
  if (files.some(isImageFile)) return t('msg_image_note')
  return files[0]?.name || t('msg_file_note')
}

/** The same for the last message of a row in the list, which comes ready cut. */
export function lastWords({ text, content_type: type }: LastMessage, t: Translator['t']): string {
  if (text.trim()) return text
  return t(type === 'sticker' ? 'msg_sticker_note' : type.startsWith('image') || type === 'photo' ? 'msg_image_note' : 'msg_file_note')
}

/** An agent's answer the way it is written in a chat app, which knows no headings, tables or bold: plain lines. */
export function plainAnswer(markdown: string): string {
  return markdown
    .replace(/\r/g, '')
    .replace(/^```.*$/gm, '')
    .replace(/^\s{0,3}#{1,6}\s+/gm, '')
    .replace(/^\s{0,3}>\s?/gm, '')
    .replace(/^\s*[-*+]\s+/gm, '- ')
    .replace(/^\s*\|?[\s:|-]*-{3,}[\s:|-]*\|?\s*$\n?/gm, '')
    .replace(/^\s*\|(.+)\|\s*$/gm, (_, cells: string) => cells.split('|').map(cell => cell.trim()).filter(Boolean).join(' - '))
    .replace(/!\[([^\]]*)\]\([^)]*\)/g, '$1')
    .replace(/\[([^\]]+)\]\((https?:[^)\s]+)\)/g, (_, words: string, url: string) => (words === url ? url : `${words}: ${url}`))
    .replace(/\[([^\]]+)\]\([^)]*\)/g, '$1')
    .replace(/(\*\*|__)(?=\S)([\s\S]*?\S)\1/g, '$2')
    .replace(/(^|[^\w*])\*(?=\S)([^*\n]*\S)\*(?!\w)/g, '$1$2')
    .replace(/`([^`\n]+)`/g, '$1')
    .replace(/\n{3,}/g, '\n\n')
    .trim()
}
