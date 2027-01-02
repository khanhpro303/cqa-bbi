import { randomUUID } from 'node:crypto';
import { personalZaloChatbotConfig, type PersonalZaloChatbotConfig } from '../config.js';
import { logger } from '../logger.js';
import { signInternalRequestBody } from '../sync/cqa-client.js';
import type {
  GatewayAccountRecord, GatewayAttachment, IncomingGatewayMessage, PersonalReconciliationDelivery,
  PersonalReconciliationReplyDelivery,
} from '../types.js';
import { isOversizedChatbotText, maxChatbotTextChars } from './internbot-turn.js';
import { fileAttachmentsFromContent, imageAttachmentsFromContent, imageCaptionFromContent, videoAttachmentsFromContent } from '../zalo/helpers.js';

const chatbotTimeoutMs = 55_000;
const deliveryReceiptTimeoutMs = 5_000;
const deliveryAuthorizationAttempts = 3;
const maxImageBytes = 1 << 20;
const maxEncodedImageLength = Math.ceil(maxImageBytes / 3) * 4;
const maxResponseBytes = 64 << 20;
const pngSignature = Buffer.from([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a]);
const friendSystemEvent = /^(bạn và .* đã trở thành bạn bè|các bạn đã trở thành bạn bè|hai bạn đã trở thành bạn bè|đã chấp nhận yêu cầu kết bạn|you are now connected with|đã trở thành bạn bè trên zalo)/i;
const zaloUID = /^\d{1,64}$/;
const zaloMessageID = /^\d{1,128}$/;
const receiptUUID = /^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/i;
const maxInboundImages = 4;
const maxSourceAttachments = 8;
const maxZaloReplyDepth = 8;

export interface SourceAttachment {
  message_id: string;
  type: 'image' | 'video' | 'file';
  url: string;
  name?: string;
}

export interface ZaloReplyContext {
  message_id: string;
  // Prevents the server from recovering content the gateway has already
  // rejected as recalled, deleted or inconsistent with the live reply.
  unavailable?: true;
  text?: string;
  sender_name?: string;
  sent_at?: string;
  image_attachments?: Array<{ url: string }>;
  source_attachments?: SourceAttachment[];
}

export interface ChatbotReplyImage {
  filename: `${string}.${string}`;
  width: number;
  height: number;
  data: Buffer;
  deliveryToken?: string;
  ephemeral?: true;
}

export interface PersonalZaloChatbotReply {
  reply: string;
  deliveryToken?: string;
  deliveryReceipt?: string;
  images?: ChatbotReplyImage[];
}

export interface PersonalZaloInternbotReply {
  groupId: string;
  text: string;
  token: string;
  workEventReceipt?: boolean;
  images?: Array<ChatbotReplyImage & { deliveryToken: string }>;
}

export type PersonalZaloChatbotResult =
  | { outcome: 'reply'; reply: PersonalZaloChatbotReply }
  | { outcome: 'internbot_reply'; reply: PersonalZaloInternbotReply }
  | { outcome: 'conversation_defer'; mode: 'chatbot' | 'internbot'; idleMs: number; maxWaitMs: number; immediateKeywords?: string[];
    // What the bot answers to, sent where it lets staff who write by hand go first.
    callNames?: string[] }
  | { outcome: 'no_reply' }
  | { outcome: 'retryable'; error: string }
  | { outcome: 'unknown'; error: string };

export type PersonalZaloDeliveryAuthorization = 'allowed' | 'denied' | 'retryable';
type PersonalZaloInternbotDeliveryAuthorization = PersonalZaloDeliveryAuthorization | 'refresh' | 'busy';

type DeliveryRequest =
  | { kind: 'delivery_receipt'; receipt: string; sentAt: number }
  | { kind: 'direct_authorization'; token: string; part: 'text' | 'image'; digest: string }
  | { kind: 'internbot_authorization'; groupId: string; token: string; part: 'text' | 'image'; digest: string; confirmWorkEvents?: boolean };

export function chatbotEndpoint(baseUrl: string): string | null {
  try {
    const url = new URL(baseUrl);
    if (url.protocol !== 'http:' && url.protocol !== 'https:') return null;
    if (url.username || url.password) return null;
    url.pathname = `${url.pathname.replace(/\/$/, '')}/api/internal/chatbot/personal-zalo`;
    url.search = '';
    url.hash = '';
    return url.toString();
  } catch {
    return null;
  }
}

export function isChatbotEligibleMessage(message: IncomingGatewayMessage, now = Date.now()): boolean {
  const text = message.content.trim();
  const ageMs = now - message.timestamp;
  const messageType = typeof message.rawData?.message_type === 'string' ? message.rawData.message_type : '';
  const images = inboundImageAttachments(message.attachments);
  const sourceAttachments = inboundSourceAttachments(message.msgId, message.attachments);
  const validText = message.contentType === 'text' && messageType === 'webchat' &&
    message.sourceContentIsString === true && text.length > 0 && !friendSystemEvent.test(text);
  const validImage = message.contentType === 'image' && /(?:photo|image)/i.test(messageType) && images.length > 0;
  const validVideo = message.contentType === 'video' && /video/i.test(messageType) &&
    sourceAttachments.some((attachment) => attachment.type === 'video');
  const validFile = message.contentType === 'file' && /(?:file|doc)/i.test(messageType) &&
    sourceAttachments.some((attachment) => attachment.type === 'file' || attachment.type === 'video');
  const validThread = message.threadType === 'user'
    ? message.threadId === message.senderUid
    : message.threadType === 'group' && message.threadId !== message.senderUid;
  return validThread &&
    !message.isSelf &&
    message.sourceTimestampIsValid === true &&
    (validText || validImage || validVideo || validFile) &&
    zaloUID.test(message.senderUid) &&
    zaloUID.test(message.threadId) &&
    zaloMessageID.test(message.msgId) &&
    (message.content.length <= maxChatbotTextChars || isOversizedChatbotText(message)) &&
    ageMs <= 120_000 &&
    ageMs >= -30_000;
}

function inboundSourceAttachments(messageID: string, attachments: GatewayAttachment[] | undefined): SourceAttachment[] {
  const out: SourceAttachment[] = [];
  const seen = new Set<string>();
  if (!zaloMessageID.test(messageID)) return out;
  for (const attachment of attachments ?? []) {
    if ((attachment.type !== 'image' && attachment.type !== 'video' && attachment.type !== 'file') ||
      typeof attachment.url !== 'string') continue;
    const url = attachment.url.trim();
    if (!url || url.length > 2_048) continue;
    try {
      const parsed = new URL(url);
      if (parsed.protocol !== 'https:' || parsed.username || parsed.password ||
          (parsed.port && parsed.port !== '443')) continue;
      parsed.hash = '';
      const normalized = parsed.toString();
      const key = `${attachment.type}\0${normalized}`;
      if (seen.has(key)) continue;
      seen.add(key);
      const name = attachment.name?.trim().replace(/\\/g, '/').split('/').at(-1)
        ?.replace(/[\u0000-\u001f\u007f]/g, '').trim().slice(0, 255).replace(/[\uD800-\uDBFF]$/, '');
      out.push({ message_id: messageID, type: attachment.type, url: normalized, ...(name ? { name } : {}) });
      if (out.length === maxSourceAttachments) break;
    } catch {
      continue;
    }
  }
  return out;
}

function inboundImageAttachments(attachments: IncomingGatewayMessage['attachments']): Array<{ url: string }> {
  const out: Array<{ url: string }> = [];
  const seen = new Set<string>();
  for (const attachment of attachments ?? []) {
    if (attachment.type !== 'image' || typeof attachment.url !== 'string') continue;
    const url = attachment.url.trim();
    if (!url || url.length > 2_048 || seen.has(url)) continue;
    try {
      const parsed = new URL(url);
      if (parsed.protocol !== 'https:' || parsed.username || parsed.password ||
        (parsed.port && parsed.port !== '443')) continue;
      parsed.hash = '';
      const normalized = parsed.toString();
      if (seen.has(normalized)) continue;
      seen.add(normalized);
      out.push({ url: normalized });
      if (out.length === maxInboundImages) break;
    } catch {
      continue;
    }
  }
  return out;
}

export interface ZaloPersonMention {
  user_id: string;
  display_name: string;
}

function groupMentionTurn(message: IncomingGatewayMessage, accountExternalId: string): {
  text: string;
  wakeText?: string;
  draftText?: string;
  botMentioned?: boolean;
  mentions?: ZaloPersonMention[];
} {
  const { content, mentions } = message;
  if (message.threadType !== 'group' || !Array.isArray(mentions) || mentions.length === 0) {
    return { text: content };
  }
  const spans = mentions.filter((mention) => mention && typeof mention.uid === 'string' &&
    Number.isInteger(mention.pos) && Number.isInteger(mention.len) &&
    mention.pos >= 0 && mention.len > 0 && mention.pos + mention.len <= content.length);
  if (spans.length === 0) return { text: content };

  // Visible names of other people still matter to the question and classifier.
  // Remove their tags only from the text used to look for typed bot aliases.
  let botMentioned = false;
  let text = '';
  let wakeText = '';
  let internbotText = '';
  let personMentioned = false;
  const personMentions: ZaloPersonMention[] = [];
  const mentionedUserIDs = new Set<string>();
  let end = 0;
  for (const { uid, pos, len } of [...spans].sort((a, b) => a.pos - b.pos)) {
    if (pos < end) continue;
    const ownTag = uid === accountExternalId;
    const beforeTag = content.slice(end, pos);
    const tag = content.slice(pos, pos + len);
    const visibleTag = ownTag ? ' ' : tag;
    const personTag = !ownTag && zaloUID.test(uid) && uid !== message.threadId && tag.startsWith('@') && tag.length > 1;
    wakeText += beforeTag + ' ';
    text += beforeTag + visibleTag;
    internbotText += beforeTag + (personTag ? `[tag Zalo: ${JSON.stringify(tag)}]` : visibleTag);
    personMentioned ||= personTag;
    if (personTag && !mentionedUserIDs.has(uid)) {
      const displayName = chatbotDisplayName(tag.slice(1));
      if (displayName) {
        personMentions.push({ user_id: uid, display_name: displayName });
        mentionedUserIDs.add(uid);
      }
    }
    botMentioned ||= ownTag;
    end = pos + len;
  }
  const tail = content.slice(end);
  wakeText = (wakeText + tail).trim();
  const draftText = personMentioned ? (internbotText + tail).trim() : undefined;
  const structuredMentions = personMentions.length ? personMentions : undefined;
  if (!botMentioned) return { text: content, wakeText, draftText, mentions: structuredMentions };
  return { botMentioned, text: wakeText ? (text + tail).trim() : '', draftText, mentions: structuredMentions };
}

export function buildChatbotRequest(
  account: GatewayAccountRecord,
  message: IncomingGatewayMessage,
  deployment: PersonalZaloChatbotConfig,
  now = Date.now(),
  deliveryRequest?: DeliveryRequest,
  internbotOnly = false,
  internbotTurnMessages: IncomingGatewayMessage[] = [],
  trustedQueued = false,
  collectionMode?: 'chatbot' | 'internbot',
): {
  url: string;
  requestId: string;
  timestamp: string;
  signature: string;
  chatbotSignature: string;
  body: string;
} | null {
  // A receipt follows a turn that already passed the freshness check. Keep
  // signing it at the current time while retaining the original sent_at.
  const grouped = internbotTurnMessages.length > 0;
  if (grouped !== trustedQueued || (grouped && (!collectionMode || deliveryRequest ||
      now - message.timestamp > internbotCollectedMaxAgeMs))) return null;
  const eligibilityNow = deliveryRequest || trustedQueued ? message.timestamp : now;
  if (!isChatbotEligibleMessage(message, eligibilityNow)) return null;
  const url = chatbotEndpoint(deployment.baseUrl);
  const accountExternalId = account.accountExternalId || account.zaloUid || '';
  if (!url || deployment.secret.length < 32 || !zaloUID.test(accountExternalId)) return null;
  const oversized = isOversizedChatbotText(message);
  if (oversized && grouped) return null;
  const mentionTurn = groupMentionTurn(oversized
    // Over the limit still, so that a CQA which does not know the mark below
    // turns it down as it always did.
    ? { ...message, content: message.content.trim().slice(0, maxChatbotTextChars).replace(/[\uD800-\uDBFF]$/, '').padEnd(maxChatbotTextChars + 1, '…') }
    : message, accountExternalId);
  const botMentioned = mentionTurn.botMentioned;
  const text = mentionTurn.text.trim();
  const wakeText = mentionTurn.wakeText?.trim();
  const draftText = mentionTurn.draftText;
  const anchorImages = inboundImageAttachments(message.attachments);
  const anchorSources = inboundSourceAttachments(message.msgId, message.attachments);
  if (!botMentioned && !(wakeText ?? text).trim() && anchorImages.length === 0 && anchorSources.length === 0) return null;

  const requestId = randomUUID();
  if (deliveryRequest?.kind === 'delivery_receipt' &&
      (!receiptUUID.test(deliveryRequest.receipt) || !Number.isFinite(deliveryRequest.sentAt))) return null;
  if (deliveryRequest?.kind === 'direct_authorization' &&
      (message.threadType !== 'user' || deliveryRequest.token.length < 16 || deliveryRequest.token.length > 4_096 ||
       !/^[a-f0-9]{64}$/.test(deliveryRequest.digest))) return null;
  if (deliveryRequest?.kind === 'internbot_authorization' &&
      (!validInternbotTarget(deliveryRequest.groupId, account, message) || !validDeliveryToken(deliveryRequest.token) ||
       !/^[a-f0-9]{64}$/.test(deliveryRequest.digest))) return null;
  const payload: Record<string, unknown> = {
    schema_version: internbotOnly ? 'personal-zalo-internbot-v1' :
      message.threadType === 'group' ? 'personal-zalo-chatbot-v2' : 'personal-zalo-chatbot-v3',
    request_id: requestId,
    tenant_id: account.tenantId,
    channel_id: account.channelId,
    account_external_id: accountExternalId,
    thread_id: message.threadId,
    thread_type: message.threadType,
    sender_id: message.senderUid,
    message_id: message.msgId,
    sent_at: new Date(message.timestamp).toISOString(),
    text,
    ...(oversized ? { text_too_long: true } : {}),
  };
  if (message.senderChannelId) {
    payload.sender_channel_id = message.senderChannelId;
    if (message.senderAccountId) payload.sender_account_id = message.senderAccountId;
  }
  if (anchorImages.length && !deliveryRequest) payload.image_attachments = anchorImages;
  if (anchorSources.length && !deliveryRequest) payload.source_attachments = anchorSources;
  if (!deliveryRequest) {
    payload.supports_internbot = true;
    payload.supports_turn_collection = true;
    if (message.threadType === 'group') payload.supports_internbot_collection = true;
    if (draftText) payload.internbot_text = draftText;
    if (mentionTurn.mentions?.length) payload.mentions = mentionTurn.mentions;
    const senderName = chatbotDisplayName(message.senderName);
    const sourceName = message.threadType === 'group' ? chatbotDisplayName(message.groupName) : senderName;
    if (senderName) payload.sender_name = senderName;
    if (sourceName) payload.source_name = sourceName;
    if (message.threadType === 'user') {
      payload.multiple_images = true;
      if (!internbotOnly) payload.ephemeral_images = true;
      // CQA lets a staff member who has just written by hand go first.
      const manualReplyAt = account.manualChatbotRepliesAt?.[`user:${message.threadId}`];
      if (manualReplyAt) payload.manual_reply_at = manualReplyAt;
    }
    const zaloReply = resolvedZaloReply(account, message);
    if (zaloReply) payload.zalo_reply = zaloReply;
    const zaloReplyChain = resolvedZaloReplyChain(account, message);
    if (zaloReplyChain.length) payload.zalo_reply_chain = zaloReplyChain;
    if (grouped) {
      payload.turn_collection_mode = collectionMode;
      const collected = collectedTurnMessages(
        account, internbotTurnMessages, message.msgId, text, anchorImages.length, accountExternalId,
      );
      payload.turn_messages = collected;
      // The server normalizes turn_messages into the legacy Internbot field.
      // Avoid duplicating long signed photo URLs in the 32 KiB request body.
      if (!anchorImages.length && !collected.some((member) => member.image_attachments?.length)) {
        payload.internbot_turn_messages = collected;
      }
    }
    const memberIDs = new Set(internbotTurnMessages.map((member) => member.msgId));
    const catalogImageTenantID = (process.env.CATALOG_IMAGE_TENANT_ID || '').trim();
    const recent = recentThreadMessages(
      account,
      message,
      memberIDs,
      grouped ? now : message.timestamp,
      catalogImageTenantID.length > 0 && catalogImageTenantID === account.tenantId,
    );
    if (recent.length) payload.recent_messages = recent;
  }
  if (botMentioned || (grouped && internbotTurnMessages.some((member) => groupMentionTurn(member, accountExternalId).botMentioned))) {
    payload.bot_mentioned = true;
  }
  if (wakeText !== undefined) payload.group_wake_text = wakeText;
  if (deliveryRequest?.kind === 'delivery_receipt') {
    payload.delivery_receipt = deliveryRequest.receipt;
    payload.delivery_sent_at = new Date(deliveryRequest.sentAt).toISOString();
  }
  if (deliveryRequest?.kind === 'direct_authorization' || deliveryRequest?.kind === 'internbot_authorization') {
    payload.delivery_token = deliveryRequest.token;
    payload.delivery_part = deliveryRequest.part;
    payload.delivery_digest = deliveryRequest.digest;
  }
  if (deliveryRequest?.kind === 'internbot_authorization') {
    payload.supervisor_group_id = deliveryRequest.groupId;
    if (deliveryRequest.confirmWorkEvents) payload.confirm_work_events = true;
  }
  const stripReplyDetails = (reply: ZaloReplyContext | undefined) => {
    if (!reply) return;
    delete reply.text;
    delete reply.sender_name;
    delete reply.sent_at;
    delete reply.image_attachments;
    delete reply.source_attachments;
  };
  const omitReplyChains = () => {
    let omitted = Object.hasOwn(payload, 'zalo_reply_chain');
    delete payload.zalo_reply_chain;
    for (const member of (payload.turn_messages as RecentThreadMessage[] | undefined) || []) {
      omitted ||= Object.hasOwn(member, 'zalo_reply_chain');
      delete member.zalo_reply_chain;
    }
    return omitted;
  };
  let body = JSON.stringify(payload);
  // The signed endpoint caps the conversation at 32 KiB. Keep the collected messages
  // intact and trim the oldest optional context first if escaped text is large.
  if (grouped && Buffer.byteLength(body) > 32 * 1024) {
    delete payload.internbot_turn_messages;
    delete payload.internbot_text;
    const recent = payload.recent_messages as RecentThreadMessage[] | undefined;
    stripReplyDetails(payload.zalo_reply as ZaloReplyContext | undefined);
    for (const reply of (payload.zalo_reply_chain as ZaloReplyContext[] | undefined) || []) {
      stripReplyDetails(reply);
    }
    for (const member of (payload.turn_messages as RecentThreadMessage[] | undefined) || []) {
      stripReplyDetails(member.zalo_reply);
      for (const reply of member.zalo_reply_chain || []) stripReplyDetails(reply);
    }
    body = JSON.stringify(payload);
    while (recent?.length && Buffer.byteLength(body) > 32 * 1024) {
      recent.shift();
      body = JSON.stringify(payload);
    }
    if (Buffer.byteLength(body) > 32 * 1024 && omitReplyChains()) {
      body = JSON.stringify(payload);
    }
    if (Buffer.byteLength(body) > 32 * 1024) return null;
  }
  if (!grouped && Buffer.byteLength(body) > 32 * 1024) {
    const chain = (payload.zalo_reply_chain as ZaloReplyContext[] | undefined) || [];
    for (let index = chain.length - 1; index >= 0 && Buffer.byteLength(body) > 32 * 1024; index--) {
      stripReplyDetails(chain[index]);
      body = JSON.stringify(payload);
    }
    if (Buffer.byteLength(body) > 32 * 1024) {
      stripReplyDetails(payload.zalo_reply as ZaloReplyContext | undefined);
      body = JSON.stringify(payload);
    }
    if (Buffer.byteLength(body) > 32 * 1024 && omitReplyChains()) {
      body = JSON.stringify(payload);
    }
    if (Buffer.byteLength(body) > 32 * 1024) return null;
  }
  if (grouped) {
    // Who each collected message calls. Added after the trimming above, in room
    // the endpoint keeps for it, so it never costs the turn any of its content.
    const calls = internbotTurnMessages.flatMap((member) => {
      const { botMentioned, wakeText } = groupMentionTurn(member, accountExternalId);
      return botMentioned || wakeText !== undefined
        ? [{ message_id: member.msgId.slice(0, 128), bot_mentioned: botMentioned, wake_text: wakeText }] : [];
    });
    if (calls.length) body = JSON.stringify({ ...payload, turn_calls: calls });
  }
  const signed = signInternalRequestBody(account.importSecret, body, requestId, now);
  const chatbotSignature = signInternalRequestBody(deployment.secret, body, requestId, now).signature;
  return { url, body, ...signed, chatbotSignature };
}

// The conversation so far, as it really happened: what the customer and other
// members wrote and what the shop's account answered (staff included), so an
// Internbot draft follows the thread rather than only its own earlier drafts.
const recentMessageLimit = 15;
const recentMessageChars = 500;
// Keep room for the current message, collected turn and signed request envelope.
const recentMessagesBytes = 6_000;
const recentMessageWindowMs = 24 * 60 * 60 * 1000;
const recentImageWindowMs = 10 * 60 * 1000;
const catalogImageWindowMs = 6 * 60 * 60 * 1000;
const internbotCollectedMaxAgeMs = 8 * 60_000;

export interface RecentThreadMessage {
  message_id: string;
  sender_id: string;
  sender_name: string;
  from_account: boolean;
  text: string;
  sent_at: string;
  image_attachments?: Array<{ url: string }>;
  source_attachments?: SourceAttachment[];
  catalog_image_attachments?: Array<{ url: string }>;
  mentions?: ZaloPersonMention[];
  zalo_reply?: ZaloReplyContext;
  zalo_reply_chain?: ZaloReplyContext[];
  reply_to?: string;
}

function storedZaloReplyID(rawData: Record<string, unknown> | undefined): string | undefined {
  const reply = rawData?.zalo_reply;
  if (!reply || typeof reply !== 'object') return undefined;
  const messageId = (reply as { message_id?: unknown }).message_id;
  return typeof messageId === 'string' && zaloMessageID.test(messageId) && messageId !== '0' ? messageId : undefined;
}

function replyText(content: string, contentType: string): string {
  if (contentType === 'text' || contentType === 'link') return content.replace(/\s+/g, ' ').trim();
  if (contentType === 'image') {
    try {
      const parsed = JSON.parse(content);
      const caption = imageCaptionFromContent(parsed).replace(/\s+/g, ' ').trim();
      return caption || '[ảnh]';
    } catch {
      return '[ảnh]';
    }
  }
  return recentMediaLabels[contentType] || '';
}

function resolvedZaloReply(
  account: GatewayAccountRecord,
  message: IncomingGatewayMessage,
  storedReplyID = storedZaloReplyID(message.rawData),
): ZaloReplyContext | undefined {
  const messageId = message.zaloReply?.messageId || storedReplyID;
  if (!messageId || !zaloMessageID.test(messageId) || messageId === '0' || messageId === message.msgId) return undefined;
  const thread = account.threads?.[`${message.threadType}:${message.threadId}`];
  const original = thread?.messages[messageId];
  const recalled = thread?.messages[`recall:${message.threadId}:${messageId}`];
  if (recalled || original?.rawData?.deleted === true) return { message_id: messageId };
  if (original) {
    const originalAt = Date.parse(original.sentAt);
    const ownerId = message.zaloReply?.ownerId;
    const storedSenderId = typeof original.rawData?.sender_uid === 'string' ? original.rawData.sender_uid : '';
    const unsafe = Boolean(original.deletedAt) || !Number.isFinite(originalAt) || originalAt > message.timestamp ||
      Boolean(ownerId && storedSenderId && ownerId !== storedSenderId);
    if (unsafe) return { message_id: messageId };
    let text = replyText(original.content, original.contentType);
    if (text.length > recentMessageChars) text = `${text.slice(0, recentMessageChars).replace(/[\uD800-\uDBFF]$/, '')}…`;
    const senderName = chatbotDisplayName(original.senderName);
    return {
      message_id: messageId,
      ...(text ? { text } : {}),
      ...(senderName ? { sender_name: senderName } : {}),
    };
  }
  const previewAllowed = Boolean(message.zaloReply?.ownerId) &&
    message.zaloReply?.ownerId !== account.accountExternalId &&
    message.zaloReply?.ownerId !== account.zaloUid;
  const text = previewAllowed ? message.zaloReply?.text?.replace(/\s+/g, ' ').trim() : '';
  return {
    message_id: messageId,
    ...(text ? { text: text.slice(0, recentMessageChars) } : {}),
  };
}

function storedRecordAttachments(record: GatewayAccountRecord['threads'][string]['messages'][string]): GatewayAttachment[] {
  if (record.attachments?.length) return record.attachments;
  if (record.contentType === 'video') return videoAttachmentsFromContent(record.content);
  if (record.contentType !== 'image' && record.contentType !== 'file') return [];
  try {
    const media = JSON.parse(record.content);
    return record.contentType === 'image'
      ? imageAttachmentsFromContent(media)
      : fileAttachmentsFromContent(media);
  } catch {
    return [];
  }
}

function resolvedZaloReplyChain(
  account: GatewayAccountRecord,
  message: IncomingGatewayMessage,
): ZaloReplyContext[] {
  const direct = resolvedZaloReply(account, message);
  if (!direct) return [];
  const thread = account.threads?.[`${message.threadType}:${message.threadId}`];
  if (!thread) return [direct];

  const chain: ZaloReplyContext[] = [];
  const seen = new Set<string>([message.msgId]);
  let messageID: string | undefined = direct.message_id;
  let childAt = message.timestamp;
  let first = true;
  let remainingImages = maxInboundImages;
  let remainingSources = maxSourceAttachments;
  while (messageID && chain.length < maxZaloReplyDepth && !seen.has(messageID)) {
    seen.add(messageID);
    const original = thread.messages[messageID];
    const recalled = thread.messages[`recall:${message.threadId}:${messageID}`];
    if (recalled) {
      chain.push({ message_id: messageID, unavailable: true });
      break;
    }
    if (!original) {
      chain.push(first ? direct : { message_id: messageID });
      break;
    }
    if (original.deletedAt || original.rawData?.deleted === true) {
      chain.push({ message_id: messageID, unavailable: true });
      break;
    }
    const originalAt = Date.parse(original.sentAt);
    const senderID = typeof original.rawData?.sender_uid === 'string' ? original.rawData.sender_uid : '';
    const directOwner = first ? message.zaloReply?.ownerId : undefined;
    if (!Number.isFinite(originalAt) || originalAt > childAt ||
        (directOwner && senderID && directOwner !== senderID)) {
      chain.push({ message_id: messageID, unavailable: true });
      break;
    }

    let text = replyText(original.content, original.contentType);
    if (text.length > recentMessageChars) {
      text = `${text.slice(0, recentMessageChars).replace(/[\uD800-\uDBFF]$/, '')}…`;
    }
    const attachments = storedRecordAttachments(original);
    const images = inboundImageAttachments(attachments).slice(0, remainingImages);
    remainingImages -= images.length;
    const sources = inboundSourceAttachments(messageID, attachments).slice(0, remainingSources);
    remainingSources -= sources.length;
    const senderName = chatbotDisplayName(original.senderName);
    chain.push({
      message_id: messageID,
      ...(text ? { text } : {}),
      ...(senderName ? { sender_name: senderName } : {}),
      sent_at: new Date(originalAt).toISOString(),
      ...(images.length ? { image_attachments: images } : {}),
      ...(sources.length ? { source_attachments: sources } : {}),
    });
    messageID = storedZaloReplyID(original.rawData);
    childAt = originalAt;
    first = false;
  }
  return chain;
}

export function recentThreadMessages(
  account: GatewayAccountRecord,
  message: IncomingGatewayMessage,
  excludedMessageIDs: ReadonlySet<string> = new Set(),
  through = message.timestamp,
  catalogImageEnabled = false,
): RecentThreadMessage[] {
  const thread = account.threads?.[`${message.threadType}:${message.threadId}`];
  if (!thread) return [];
  const since = message.timestamp - recentMessageWindowMs;
  // The store appends reconnect history in arrival order, not sent order.
  const currentIndex = thread.messageOrder.indexOf(message.msgId);
  const candidates = thread.messageOrder.flatMap((id, index) => {
    const record = thread.messages[id];
    if (!record || id === message.msgId || excludedMessageIDs.has(id) || record.deletedAt) return [];
    const sentAt = Date.parse(record.sentAt);
    if (!Number.isFinite(sentAt) || sentAt < since || sentAt > through) return [];
    if (through === message.timestamp && sentAt === message.timestamp && currentIndex >= 0 && index > currentIndex) return [];
    return [{ id, index, record, sentAt }];
  });
  candidates.sort((a, b) => b.sentAt - a.sentAt || b.index - a.index);

  const out: RecentThreadMessage[] = [];
  let total = 0;
  let remainingRecentImages = maxInboundImages;
  let remainingSourceAttachments = maxSourceAttachments;
  let remainingCatalogImages = maxInboundImages;
  for (const { id, record, sentAt } of candidates) {
    let text = recentMessageText(record.content, record.contentType);
    if (!text) continue;
    if (text.length > recentMessageChars) text = `${text.slice(0, recentMessageChars).replace(/[\uD800-\uDBFF]$/, '')}…`;
    const senderId = typeof record.rawData?.sender_uid === 'string' ? record.rawData.sender_uid : '';
    const entry: RecentThreadMessage = {
      message_id: id.slice(0, 128),
      sender_id: zaloUID.test(senderId) ? senderId : '',
      sender_name: chatbotDisplayName(record.senderName),
      from_account: record.senderType === 'agent',
      text,
      sent_at: new Date(sentAt).toISOString(),
    };
    // The message this one replies to (id only), so the bot can follow who
    // answered what, such as a customer replying to a staff photo. Not a
    // zalo_reply: history replies are context, not quoted work.
    const replyID = storedZaloReplyID(record.rawData);
    if (replyID) entry.reply_to = replyID;
    const ordinaryImageEligible = !entry.from_account && senderId === message.senderUid &&
      sentAt >= message.timestamp - recentImageWindowMs && sentAt <= message.timestamp && remainingRecentImages > 0;
    const catalogImageEligible = catalogImageEnabled &&
      (entry.from_account || senderId === message.senderUid) &&
      sentAt >= message.timestamp - catalogImageWindowMs && sentAt <= message.timestamp && remainingCatalogImages > 0;
    let catalogImages: RecentThreadMessage['catalog_image_attachments'];
    if (record.contentType === 'image' && (ordinaryImageEligible || catalogImageEligible)) {
      let attachments = record.attachments;
      if (!attachments?.some((attachment) => attachment.type === 'image')) {
        try {
          attachments = imageAttachmentsFromContent(JSON.parse(record.content));
        } catch {
          attachments = [];
        }
      }
      const images = inboundImageAttachments(attachments);
      if (ordinaryImageEligible) {
        const ordinaryImages = images.slice(0, remainingRecentImages);
        if (ordinaryImages.length) {
          entry.image_attachments = ordinaryImages;
          remainingRecentImages -= ordinaryImages.length;
        }
      }
      if (catalogImageEligible && images.length) {
        catalogImages = images.slice(0, remainingCatalogImages);
      }
    }
    if (!entry.from_account && remainingSourceAttachments > 0 &&
        (record.contentType === 'image' || record.contentType === 'file')) {
      let attachments = record.attachments;
      if (!attachments?.some((attachment) => attachment.type === record.contentType)) {
        try {
          const media = JSON.parse(record.content);
          attachments = record.contentType === 'image'
            ? imageAttachmentsFromContent(media)
            : fileAttachmentsFromContent(media);
        } catch {
          attachments = [];
        }
      }
      const sources = inboundSourceAttachments(id, attachments).slice(0, remainingSourceAttachments);
      if (sources.length) {
        entry.source_attachments = sources;
        remainingSourceAttachments -= sources.length;
      }
    }
    const size = Buffer.byteLength(JSON.stringify(entry)) + 1;
    if (total + size > recentMessagesBytes) break;
    total += size;
    if (catalogImages?.length) {
      const catalogFieldBytes = Buffer.byteLength(JSON.stringify({ catalog_image_attachments: catalogImages })) - 1;
      if (total + catalogFieldBytes <= recentMessagesBytes) {
        entry.catalog_image_attachments = catalogImages;
        remainingCatalogImages -= catalogImages.length;
        total += catalogFieldBytes;
      }
    }
    out.push(entry);
    if (out.length === recentMessageLimit) break;
  }
  return out.reverse();
}

function internbotTurnMessage(
  account: GatewayAccountRecord,
  message: IncomingGatewayMessage,
  text: string,
  accountExternalId: string,
): RecentThreadMessage {
  const entry: RecentThreadMessage = {
    message_id: message.msgId.slice(0, 128),
    sender_id: zaloUID.test(message.senderUid) ? message.senderUid : '',
    sender_name: chatbotDisplayName(message.senderName),
    from_account: false,
    text,
    sent_at: new Date(message.timestamp).toISOString(),
  };
  const mentions = groupMentionTurn(message, accountExternalId).mentions;
  if (mentions?.length) entry.mentions = mentions;
  const images = inboundImageAttachments(message.attachments);
  if (images.length) entry.image_attachments = images;
  const sources = inboundSourceAttachments(message.msgId, message.attachments);
  if (sources.length) entry.source_attachments = sources;
  const reply = resolvedZaloReply(account, message);
  if (reply) entry.zalo_reply = reply;
  const replyChain = resolvedZaloReplyChain(account, message);
  if (replyChain.length) entry.zalo_reply_chain = replyChain;
  return entry;
}

function collectedTurnMessages(
  account: GatewayAccountRecord,
  members: IncomingGatewayMessage[],
  anchorMessageID: string,
  anchorText: string,
  anchorImageCount: number,
  accountExternalId: string,
): RecentThreadMessage[] {
  let remainingImages = Math.max(0, maxInboundImages - anchorImageCount);
  const anchor = members.find((member) => member.msgId === anchorMessageID);
  let remainingSources = Math.max(0, maxSourceAttachments -
    inboundSourceAttachments(anchorMessageID, anchor?.attachments).length);
  return members.flatMap((member) => {
    const entry = internbotTurnMessage(
      account,
      member,
      member.msgId === anchorMessageID ? anchorText.trim() : member.content.trim(),
      accountExternalId,
    );
    if (member.msgId === anchorMessageID || !entry.image_attachments?.length || remainingImages === 0) {
      delete entry.image_attachments;
      if (member.msgId !== anchorMessageID && entry.source_attachments?.length) {
        entry.source_attachments = entry.source_attachments.slice(0, remainingSources);
        remainingSources -= entry.source_attachments.length;
        if (entry.source_attachments.length === 0) delete entry.source_attachments;
      }
      // Once the four-photo budget is full, an empty photo-only member has no
      // usable vision context left. Source media still keeps the member useful.
      return entry.text || entry.source_attachments?.length || member.msgId === anchorMessageID ? [entry] : [];
    }
    entry.image_attachments = entry.image_attachments.slice(0, remainingImages);
    remainingImages -= entry.image_attachments.length;
    if (entry.source_attachments?.length) {
      entry.source_attachments = entry.source_attachments.slice(0, remainingSources);
      remainingSources -= entry.source_attachments.length;
      if (entry.source_attachments.length === 0) delete entry.source_attachments;
    }
    return [entry];
  });
}

const recentMediaLabels: Record<string, string> = {
  image: '[ảnh]', sticker: '[sticker]', video: '[video]', voice: '[tin nhắn thoại]', gif: '[ảnh động]',
  file: '[tệp]', location: '[vị trí]', contact_card: '[danh thiếp]',
};

function recentMessageText(content: string, contentType: string): string {
  if (recentMediaLabels[contentType]) {
    const caption = (content || '').replace(/\s+/g, ' ').trim();
    if (contentType === 'image' && caption) {
      try {
        const legacyMedia = JSON.parse(caption);
        if (!legacyMedia || typeof legacyMedia !== 'object') return caption;
        const description = imageCaptionFromContent(legacyMedia);
        if (description.trim()) {
          return description.replace(/\s+/g, ' ').trim();
        }
      } catch {
        return caption;
      }
    }
    return recentMediaLabels[contentType]!;
  }
  if (contentType && contentType !== 'text' && contentType !== 'link') return '';
  return (content || '').replace(/\s+/g, ' ').trim();
}

function chatbotDisplayName(value: string | undefined): string {
  return (value?.replace(/\s+/g, ' ').trim().slice(0, 128) ?? '').replace(/[\uD800-\uDBFF]$/, '');
}

function validDeliveryToken(value: unknown): value is string {
  return typeof value === 'string' && value.length >= 16 && value.length <= 4_096;
}

function validInternbotTarget(value: unknown, account: GatewayAccountRecord, message: IncomingGatewayMessage): value is string {
  return typeof value === 'string' && zaloUID.test(value) && value !== (account.accountExternalId || account.zaloUid) &&
    (message.threadType !== 'group' || value !== message.threadId);
}

export async function requestPersonalZaloChatbotReply(
  account: GatewayAccountRecord,
  message: IncomingGatewayMessage,
): Promise<PersonalZaloChatbotReply | null> {
  const result = await requestPersonalZaloChatbotTurn(account, message);
  return result.outcome === 'reply' ? result.reply : null;
}

export async function authorizePersonalZaloReconciliation(
  account: GatewayAccountRecord,
  delivery: PersonalReconciliationDelivery | PersonalReconciliationReplyDelivery,
  sentAt: string,
): Promise<boolean> {
  const deployment = personalZaloChatbotConfig();
  const endpoint = deployment && chatbotEndpoint(deployment.baseUrl);
  const now = Date.now();
  const timeout = Math.min(3_000, delivery.expiresAt - now);
  if (!deployment || !endpoint || timeout <= 0) return false;

  const requestId = randomUUID();
  const body = JSON.stringify({
    schema_version: 'personal-zalo-chatbot-v3', request_id: requestId,
    tenant_id: delivery.tenantId, channel_id: delivery.channelId, account_external_id: delivery.accountExternalId,
    thread_type: delivery.threadType, thread_id: delivery.threadId, sender_id: delivery.senderId,
    message_id: delivery.messageId, sent_at: sentAt, reconciliation_proof: delivery.grantId,
  });
  const { timestamp, signature } = signInternalRequestBody(account.importSecret, body, requestId, now);
  const chatbotSignature = signInternalRequestBody(deployment.secret, body, requestId, now).signature;
  try {
    const response = await fetch(endpoint, {
      method: 'POST', body, redirect: 'error', signal: AbortSignal.timeout(timeout),
      headers: {
        'Content-Type': 'application/json', 'X-CQA-Request-Id': requestId, 'X-CQA-Timestamp': timestamp,
        'X-CQA-Signature': signature, 'X-CQA-Chatbot-Signature': chatbotSignature,
      },
    });
    if (response.status === 204) return true;
    void response.body?.cancel().catch(() => undefined);
  } catch {
    // A timeout does not authorize delivery, and the proof is never logged.
  }
  return false;
}

export async function requestPersonalZaloChatbotTurn(
  account: GatewayAccountRecord,
  message: IncomingGatewayMessage,
  internbotOnly = false,
  internbotTurnMessages: IncomingGatewayMessage[] = [],
  trustedQueued = false,
  collectionMode?: 'chatbot' | 'internbot',
): Promise<PersonalZaloChatbotResult> {
  const deployment = personalZaloChatbotConfig();
  if (!deployment) return { outcome: 'no_reply' };
  const request = buildChatbotRequest(
    account, message, deployment, Date.now(), undefined, internbotOnly, internbotTurnMessages, trustedQueued, collectionMode,
  );
  if (!request) return { outcome: 'no_reply' };

  const controller = new AbortController();
  const timer = setTimeout(() => controller.abort(), chatbotTimeoutMs);
  try {
    const response = await fetch(request.url, {
      method: 'POST',
      headers: {
        'Content-Type': 'application/json',
        'X-CQA-Request-Id': request.requestId,
        'X-CQA-Timestamp': request.timestamp,
        'X-CQA-Signature': request.signature,
        'X-CQA-Chatbot-Signature': request.chatbotSignature,
      },
      body: request.body,
      signal: controller.signal,
      redirect: 'error',
    });
    if (response.status === 204 || (internbotOnly && response.status === 400)) return { outcome: 'no_reply' };
    if (response.status === 202) {
      const payload = await readReplyPayload(response);
      const deferred = decodeConversationDefer(payload?.conversation_defer) ?? decodeLegacyInternbotDefer(payload?.internbot_defer);
      return deferred ?? { outcome: 'unknown', error: 'invalid_cqa_conversation_defer' };
    }
    if (internbotTurnMessages.length > 0 && response.status === 503) {
      return { outcome: 'retryable', error: 'cqa_internbot_unavailable' };
    }
    if (response.status === 503) {
      // CQA marks a turn it could not finish for a passing fault (storage,
      // a group recheck that could not run) and that sent nothing: ask again.
      const payload = await response.json().catch(() => null) as { error?: unknown; retry?: unknown } | null;
      if (payload?.retry === true) {
        return { outcome: 'retryable', error: `cqa_${typeof payload.error === 'string' ? payload.error : 'unavailable'}` };
      }
      logger.warn('[chatbot] CQA rejected personal Zalo turn with HTTP 503');
      return { outcome: 'unknown', error: 'cqa_http_503' };
    }
    if (!response.ok) {
      logger.warn(`[chatbot] CQA rejected personal Zalo turn with HTTP ${response.status}`);
      return { outcome: 'unknown', error: `cqa_http_${response.status}` };
    }
    const payload = await readReplyPayload(response);
    if (payload && Object.hasOwn(payload, 'internbot_delivery')) {
      const delivery = decodeInternbotReply(payload.internbot_delivery, account, message);
      if (!delivery || Object.hasOwn(payload, 'reply')) return { outcome: 'unknown', error: 'invalid_cqa_internbot_reply' };
      return { outcome: 'internbot_reply', reply: delivery };
    }
    if (internbotOnly) return { outcome: 'no_reply' };
    if (typeof payload?.reply !== 'string' || payload.reply.trim() === '' || payload.reply.length > 2_000) {
      return { outcome: 'unknown', error: 'invalid_cqa_reply' };
    }
    const reply: PersonalZaloChatbotReply = { reply: payload.reply };
    if (typeof payload.delivery_token !== 'string' || payload.delivery_token.length < 16 || payload.delivery_token.length > 4_096) {
      return { outcome: 'unknown', error: 'invalid_cqa_delivery_token' };
    }
    reply.deliveryToken = payload.delivery_token;
    if (typeof payload.delivery_receipt === 'string' && receiptUUID.test(payload.delivery_receipt)) {
      reply.deliveryReceipt = payload.delivery_receipt;
    }
    if (message.threadType === 'user') {
      if (!Array.isArray(payload.images)) return { outcome: 'reply', reply };
      const images = payload.images.flatMap((value) => {
        const image = decodeReplyImage(value);
        return image ? [image] : [];
      });
      if (images.length > 0) reply.images = images;
    }
    return { outcome: 'reply', reply };
  } catch (error) {
    logger.warn('[chatbot] CQA personal Zalo request failed', error);
    if (isDefinitelyUnsentTransportError(error)) {
      return { outcome: 'retryable', error: String(error) };
    }
    return { outcome: 'unknown', error: String(error) };
  } finally {
    clearTimeout(timer);
  }
}

function decodeConversationDefer(value: unknown): Extract<PersonalZaloChatbotResult, { outcome: 'conversation_defer' }> | null {
  if (!value || typeof value !== 'object') return null;
  const idleMs = Reflect.get(value, 'idle_ms');
  const maxWaitMs = Reflect.get(value, 'max_wait_ms');
  const mode = Reflect.get(value, 'mode');
  if (!Number.isInteger(idleMs) || !Number.isInteger(maxWaitMs) ||
      (mode !== 'chatbot' && mode !== 'internbot') || idleMs < 1_000 || idleMs > 240_000 || maxWaitMs < idleMs || maxWaitMs > 600_000) return null;
  const words = (raw: unknown) => Array.isArray(raw)
    ? raw.filter((item): item is string => typeof item === 'string' && item.length <= 255).slice(0, 256)
    : undefined;
  const immediateKeywords = words(Reflect.get(value, 'immediate_keywords'));
  const callNames = words(Reflect.get(value, 'call_names'));
  return {
    outcome: 'conversation_defer', mode, idleMs, maxWaitMs,
    ...(immediateKeywords?.length ? { immediateKeywords } : {}), ...(callNames ? { callNames } : {}),
  };
}

function decodeLegacyInternbotDefer(value: unknown) {
  if (!value || typeof value !== 'object') return null;
  return decodeConversationDefer({ ...value, mode: 'internbot' });
}

function isDefinitelyUnsentTransportError(error: unknown): boolean {
  const code = (error as { cause?: { code?: unknown } })?.cause?.code;
  return code === 'ECONNREFUSED' || code === 'ENETUNREACH' || code === 'EHOSTUNREACH' || code === 'EAI_AGAIN';
}

async function readReplyPayload(response: Response): Promise<{
  reply?: unknown;
  delivery_token?: unknown;
  images?: unknown;
  delivery_receipt?: unknown;
  internbot_delivery?: unknown;
  internbot_defer?: unknown;
  conversation_defer?: unknown;
} | null> {
  const reader = response.body?.getReader();
  if (!reader) return null;
  const chunks: Uint8Array[] = [];
  let size = 0;
  try {
    while (true) {
      const { done, value } = await reader.read();
      if (done) break;
      size += value.byteLength;
      if (size > maxResponseBytes) {
        await reader.cancel();
        return null;
      }
      chunks.push(value);
    }
    const payload: unknown = JSON.parse(Buffer.concat(chunks, size).toString('utf8'));
    return payload && typeof payload === 'object' && !Array.isArray(payload) ? payload : null;
  } finally {
    reader.releaseLock();
  }
}

function decodeInternbotReply(
  value: unknown,
  account: GatewayAccountRecord,
  message: IncomingGatewayMessage,
): PersonalZaloInternbotReply | null {
  if (!value || typeof value !== 'object') return null;
  const { group_id, text, token, images, work_event_receipt } = value as Record<string, unknown>;
  if (!validInternbotTarget(group_id, account, message) || !validDeliveryToken(token) ||
      typeof text !== 'string' || !text.trim() || text.length > 2_000) return null;
  const deliveries = Array.isArray(images) ? images.flatMap((value) => {
    const image = decodeReplyImage(value);
    if (!image?.deliveryToken || image.ephemeral) return [];
    return [{ ...image, deliveryToken: image.deliveryToken }];
  }) : [];
  return { groupId: group_id, text, token, images: deliveries, ...(work_event_receipt === true && { workEventReceipt: true }) };
}

export async function authorizePersonalZaloInternbotDelivery(
  account: GatewayAccountRecord,
  message: IncomingGatewayMessage,
  groupId: string,
  token: string,
  part: 'text' | 'image',
  digest: string,
  confirmWorkEvents = false,
): Promise<PersonalZaloInternbotDeliveryAuthorization> {
  const deployment = personalZaloChatbotConfig();
  if (!deployment) return 'denied';
  for (let attempt = 0; attempt < deliveryAuthorizationAttempts; attempt++) {
    const request = buildChatbotRequest(account, message, deployment, Date.now(), {
      kind: 'internbot_authorization', groupId, token, part, digest, confirmWorkEvents,
    });
    if (!request) return 'denied';
    const controller = new AbortController();
    const timer = setTimeout(() => controller.abort(), deliveryReceiptTimeoutMs);
    try {
      const response = await fetch(`${request.url}/internbot/delivery`, {
        method: 'POST',
        headers: {
          'Content-Type': 'application/json',
          'X-CQA-Request-Id': request.requestId,
          'X-CQA-Timestamp': request.timestamp,
          'X-CQA-Signature': request.signature,
          'X-CQA-Chatbot-Signature': request.chatbotSignature,
        },
        body: request.body,
        signal: controller.signal,
        redirect: 'error',
      });
      if (response.status === 200) return 'allowed';
      if (!confirmWorkEvents && part === 'text') {
        if (response.status === 409) return 'refresh';
        if (response.status === 425) return 'busy';
      }
      if (response.status < 500) return 'denied';
    } catch (error) {
      logger.warn('[chatbot] CQA Internbot delivery authorization failed', error);
    } finally {
      clearTimeout(timer);
    }
    if (attempt + 1 < deliveryAuthorizationAttempts) await new Promise((resolve) => setTimeout(resolve, 250 * (attempt + 1)));
  }
  return 'retryable';
}

export async function authorizePersonalZaloChatbotDelivery(
  account: GatewayAccountRecord,
  message: IncomingGatewayMessage,
  deliveryToken: string,
  part: 'text' | 'image',
  digest: string,
): Promise<PersonalZaloDeliveryAuthorization> {
  const deployment = personalZaloChatbotConfig();
  if (!deployment || message.threadType !== 'user') return 'denied';

  for (let attempt = 0; attempt < deliveryAuthorizationAttempts; attempt++) {
    const request = buildChatbotRequest(account, message, deployment, Date.now(), {
      kind: 'direct_authorization', token: deliveryToken, part, digest,
    });
    if (!request) return 'denied';
    const controller = new AbortController();
    const timer = setTimeout(() => controller.abort(), deliveryReceiptTimeoutMs);
    try {
      const response = await fetch(request.url, {
        method: 'POST',
        headers: {
          'Content-Type': 'application/json',
          'X-CQA-Request-Id': request.requestId,
          'X-CQA-Timestamp': request.timestamp,
          'X-CQA-Signature': request.signature,
          'X-CQA-Chatbot-Signature': request.chatbotSignature,
        },
        body: request.body,
        signal: controller.signal,
        redirect: 'error',
      });
      if (response.status === 204) return 'denied';
      if (response.ok) {
        const payload = await response.json().catch(() => null) as { allowed?: unknown } | null;
        return payload?.allowed === true ? 'allowed' : 'denied';
      }
      if (response.status < 500) return 'denied';
    } catch (error) {
      logger.warn('[chatbot] CQA personal Zalo delivery authorization failed', error);
    } finally {
      clearTimeout(timer);
    }
    if (attempt + 1 < deliveryAuthorizationAttempts) await new Promise((resolve) => setTimeout(resolve, 250 * (attempt + 1)));
  }
  return 'retryable';
}

export async function authorizePersonalZaloGroupAccess(
  account: GatewayAccountRecord,
  message: IncomingGatewayMessage,
  sentAt: string,
  deliveryToken: string,
  deliveryDigest: string,
): Promise<PersonalZaloDeliveryAuthorization> {
  const deployment = personalZaloChatbotConfig();
  if (!deployment || message.threadType !== 'group' || !/^\d{1,64}$/.test(message.threadId)) return 'denied';
  const url = chatbotEndpoint(deployment.baseUrl);
  const accountExternalId = account.accountExternalId || account.zaloUid || '';
  if (!url || !/^\d{1,64}$/.test(accountExternalId)) return 'denied';
  const endpoint = `${url}/thread-access`;
  for (let attempt = 0; attempt < deliveryAuthorizationAttempts; attempt++) {
    const requestId = randomUUID();
    const body = JSON.stringify({ request_id: requestId, tenant_id: account.tenantId, channel_id: account.channelId,
      account_external_id: accountExternalId, thread_type: 'group', thread_id: message.threadId,
      sender_id: message.senderUid, message_id: message.msgId, sent_at: sentAt,
      delivery_token: deliveryToken, delivery_part: 'text', delivery_digest: deliveryDigest });
    const now = Date.now();
    const signed = signInternalRequestBody(account.importSecret, body, requestId, now);
    const chatbotSignature = signInternalRequestBody(deployment.secret, body, requestId, now).signature;
    const controller = new AbortController();
    const timer = setTimeout(() => controller.abort(), deliveryReceiptTimeoutMs);
    try {
      const response = await fetch(endpoint, { method: 'POST', headers: {
        'Content-Type': 'application/json', 'X-CQA-Request-Id': requestId, 'X-CQA-Timestamp': signed.timestamp,
        'X-CQA-Signature': signed.signature, 'X-CQA-Chatbot-Signature': chatbotSignature,
      }, body, signal: controller.signal, redirect: 'error' });
      if (response.status === 204) return 'denied';
      if (response.status === 200) {
        // Older backends returned an empty 200 after checking approval alone.
        const payload = await response.json().catch(() => null) as { allowed?: unknown } | null;
        return payload?.allowed === true ? 'allowed' : 'denied';
      }
      if (response.status < 500) return 'denied';
    } catch (error) {
      logger.warn('[chatbot] CQA personal Zalo group authorization failed', error);
    } finally { clearTimeout(timer); }
    if (attempt + 1 < deliveryAuthorizationAttempts) await new Promise((resolve) => setTimeout(resolve, 250 * (attempt + 1)));
  }
  return 'retryable';
}

const sessionNoticeCheckTimeoutMs = 3_000;

/**
 * The last check before a delayed notice (scope-wait acknowledgement,
 * idle-session goodbye) leaves the rate limiter: CQA runs the notice's own
 * rule again from its signed recheck token. Only an explicit yes sends.
 * One short attempt: the account's limiter is held meanwhile, and CQA
 * retries the whole notice when the check cannot run ('retryable').
 * textDigest is the sha256 of the text exactly as CQA sent it.
 */
export async function authorizePersonalZaloSessionNotice(
  account: GatewayAccountRecord,
  notice: { threadType: 'user' | 'group'; threadId: string; textDigest: string; recheckToken: string },
): Promise<PersonalZaloDeliveryAuthorization> {
  const deployment = personalZaloChatbotConfig();
  const url = deployment && chatbotEndpoint(deployment.baseUrl);
  const accountExternalId = account.accountExternalId || account.zaloUid || '';
  if (!/^\d{1,64}$/.test(notice.threadId) || !/^[0-9a-f]{64}$/.test(notice.textDigest)) return 'denied';
  // A gateway that cannot call CQA cannot tell: CQA retries the notice.
  if (!deployment || !url || deployment.secret.length < 32 || !/^\d{1,64}$/.test(accountExternalId)) return 'retryable';
  const requestId = randomUUID();
  const body = JSON.stringify({ request_id: requestId, tenant_id: account.tenantId, channel_id: account.channelId,
    account_external_id: accountExternalId, thread_type: notice.threadType, thread_id: notice.threadId,
    text_digest: notice.textDigest, notice_token: notice.recheckToken });
  const now = Date.now();
  const signed = signInternalRequestBody(account.importSecret, body, requestId, now);
  const chatbotSignature = signInternalRequestBody(deployment.secret, body, requestId, now).signature;
  try {
    const response = await fetch(`${url}/session-notice`, { method: 'POST', headers: {
      'Content-Type': 'application/json', 'X-CQA-Request-Id': requestId, 'X-CQA-Timestamp': signed.timestamp,
      'X-CQA-Signature': signed.signature, 'X-CQA-Chatbot-Signature': chatbotSignature,
    }, body, signal: AbortSignal.timeout(sessionNoticeCheckTimeoutMs), redirect: 'error' });
    // CQA answers 204 for a notice it no longer wants and 200
    // {"allowed":true} to send it. Anything else (an auth failure from clock
    // skew, a missing route, a server error, a body cut by the timeout)
    // says nothing about the notice: CQA retries it.
    if (response.status === 204) return 'denied';
    if (response.status === 200) {
      const payload = await response.json() as { allowed?: unknown } | null;
      return payload?.allowed === true ? 'allowed' : 'retryable';
    }
    void response.body?.cancel().catch(() => undefined);
    if (response.status === 400) return 'denied';
  } catch (error) {
    logger.warn('[chatbot] CQA session notice check failed', error);
  }
  return 'retryable';
}

function decodeReplyImage(value: unknown): ChatbotReplyImage | null {
  if (!value || typeof value !== 'object') return null;
  const { filename, media_type, width, height, data_base64, delivery_token, ephemeral } = value as Record<string, unknown>;
  if (typeof filename !== 'string' || filename.trim() !== filename || !/^[a-z\d_-]{1,80}\.(?:jpe?g|png)$/i.test(filename) ||
      typeof width !== 'number' || !Number.isSafeInteger(width) || width <= 0 ||
      typeof height !== 'number' || !Number.isSafeInteger(height) || height <= 0 ||
      width * height > 20_000_000 ||
      typeof data_base64 !== 'string' || data_base64.length > maxEncodedImageLength ||
      data_base64.length % 4 !== 0 || !/^[A-Za-z0-9+/]+={0,2}$/.test(data_base64)) {
    return null;
  }

  const data = Buffer.from(data_base64, 'base64');
  if (data.length > maxImageBytes || data.toString('base64') !== data_base64) return null;
  const isPNG = /\.png$/i.test(filename) && media_type === 'image/png' &&
    data.subarray(0, pngSignature.length).equals(pngSignature);
  const isJPEG = /\.jpe?g$/i.test(filename) && media_type === 'image/jpeg' &&
    data[0] === 0xff && data[1] === 0xd8 && data[2] === 0xff;
  if (!isPNG && !isJPEG) return null;
  if (delivery_token !== undefined &&
      (typeof delivery_token !== 'string' || delivery_token.length < 16 || delivery_token.length > 4_096)) return null;
  if (ephemeral === true && (!isPNG || typeof delivery_token !== 'string')) return null;
  return { filename: filename as ChatbotReplyImage['filename'], width, height, data,
    ...(typeof delivery_token === 'string' ? { deliveryToken: delivery_token } : {}),
    ...(ephemeral === true ? { ephemeral } : {}) };
}

export async function acknowledgePersonalZaloChatbotDelivery(
  account: GatewayAccountRecord,
  message: IncomingGatewayMessage,
  deliveryReceipt: string,
  sentAt: number,
): Promise<void> {
  const deployment = personalZaloChatbotConfig();
  if (!deployment) return;
  // Acknowledge only a successful send. Keep its attempt time across retries
  // because Zalo can display the draft before the SDK returns.
  for (let attempt = 0; attempt < deliveryAuthorizationAttempts; attempt++) {
    const request = buildChatbotRequest(account, message, deployment, Date.now(), {
      kind: 'delivery_receipt', receipt: deliveryReceipt, sentAt,
    });
    if (!request) return;
    const controller = new AbortController();
    const timer = setTimeout(() => controller.abort(), deliveryReceiptTimeoutMs);
    try {
      const response = await fetch(request.url, {
        method: 'POST',
        headers: {
          'Content-Type': 'application/json',
          'X-CQA-Request-Id': request.requestId,
          'X-CQA-Timestamp': request.timestamp,
          'X-CQA-Signature': request.signature,
          'X-CQA-Chatbot-Signature': request.chatbotSignature,
        },
        body: request.body,
        signal: controller.signal,
        redirect: 'error',
      });
      if (response.status === 204) return;
      logger.warn('CQA rejected personal Zalo delivery receipt', response.status);
      if (response.status < 500) return;
    } catch (error) {
      logger.warn('[chatbot] CQA personal Zalo delivery receipt failed', error);
    } finally {
      clearTimeout(timer);
    }
  }
}
