import type { IncomingGatewayMessage } from '../types.js';

const maxMembers = 15;
const maxTextBytes = 6_000;
const maxAttachmentBytes = 12_000;
const maxCollectionMs = 7 * 60_000;

export const maxChatbotTextChars = 2_000;

// A 1:1 text that CQA cannot take whole. CQA gets its start with a mark and
// answers only staff who train the second brain, to say that it is too long.
// It is a turn of its own: it neither joins nor ends the one being collected.
export function isOversizedChatbotText(message: IncomingGatewayMessage): boolean {
  return message.threadType === 'user' && message.contentType === 'text' && message.content.length > maxChatbotTextChars;
}

export function fitsInternbotTurn(members: readonly IncomingGatewayMessage[], message: IncomingGatewayMessage): boolean {
  return members.length < maxMembers &&
    members.every((member) => Math.abs(member.timestamp - message.timestamp) <= maxCollectionMs) &&
    members.reduce((bytes, member) => bytes + Buffer.byteLength(member.content.trim()), 0) +
      Buffer.byteLength(message.content.trim()) <= maxTextBytes &&
    members.reduce((bytes, member) => bytes + Buffer.byteLength(JSON.stringify(member.attachments ?? [])), 0) +
      Buffer.byteLength(JSON.stringify(message.attachments ?? [])) <= maxAttachmentBytes;
}

// mentionsName reports whether text holds one of the names as whole words, as
// CQA's own intake.CallsBot does.
export function mentionsName(text: string, names: readonly string[] = []): boolean {
  const said = text.normalize('NFC').toLowerCase();
  return names.some((name) => {
    const word = name.trim().normalize('NFC').toLowerCase().replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
    return word !== '' && new RegExp(`(?:^|[^\\p{L}\\p{Nd}\\p{Mn}])${word}(?:$|[^\\p{L}\\p{Nd}\\p{Mn}])`, 'u').test(said);
  });
}

// Flush the current collection for an explicit request to speak with staff.
// The backend still decides how to route and handle the collected messages.
export function requestsPersonalZaloStaff(text: string): boolean {
  const normalized = text.normalize('NFC').toLowerCase().trim().replace(/\s+/g, ' ');
  if (normalized.replace(/^[ .!?]+|[ .!?]+$/g, '') === 'nhân viên') return true;
  return /(?:^|[^\p{L}\p{N}])(?:gặp|nói chuyện với|kết nối với|chuyển(?: tiếp)?(?: cho| sang| tới)?|nhờ|gọi) (?:em |mình |tôi |anh |chị )?(?:đến |cho |với )?(?:nhân viên|người hỗ trợ|tư vấn viên)(?:$|[^\p{L}\p{N}])/u.test(normalized);
}
