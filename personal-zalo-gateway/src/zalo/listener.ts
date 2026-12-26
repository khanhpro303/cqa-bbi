import { createRequire } from 'node:module';
import { logger } from '../logger.js';
import { isChatbotEligibleMessage } from '../chatbot/cqa-chatbot-client.js';
import type { GatewayStore } from '../store/file-store.js';
import type { IncomingGatewayMessage, ThreadType } from '../types.js';
import { zaloGlobalId } from './global-id.js';
import {
  customerDebtDeliveryFilenameFromContent,
  detectContentType,
  fileAttachmentsFromContent,
  fileLabelFromContent,
  imageAttachmentsFromContent,
  imageCaptionFromContent,
  isSePayReportImage,
  messageContentToString,
  reconciliationDeliveryFilenameFromContent,
  sePayReportImageCaption,
  videoAttachmentsFromContent,
  videoCaptionFromContent,
} from './helpers.js';

const require = createRequire(import.meta.url);
const { FriendEventType, GroupEventType } = require('zca-js') as {
  FriendEventType: { ADD: number; REMOVE: number };
  GroupEventType: { JOIN: string; JOIN_REQUEST: string };
};

interface FriendEvent {
  type: number;
  threadId: unknown;
}

interface GroupEvent {
  type: string;
  threadId: unknown;
  data?: unknown;
}

interface RecallEvent {
  threadId: string;
  isGroup: boolean;
  isSelf: boolean;
  data?: { content?: { globalMsgId?: number | string; deleteMsg?: number } };
}

const zaloID = /^\d{1,64}$/;
const zaloMessageID = /^\d{1,128}$/;
const nativeReplyTextChars = 500;

function nativeZaloMessageID(value: unknown): string | undefined {
  if (typeof value === 'string') {
    return zaloMessageID.test(value) && value !== '0' ? value : undefined;
  }
  return typeof value === 'number' && Number.isSafeInteger(value) && value > 0 ? String(value) : undefined;
}

function nativeZaloReply(quote: unknown, ownId: string): IncomingGatewayMessage['zaloReply'] {
  if (!quote || typeof quote !== 'object') return undefined;
  const native = quote as { globalMsgId?: unknown; ownerId?: unknown; msg?: unknown };
  const messageId = nativeZaloMessageID(native.globalMsgId);
  if (!messageId) return undefined;
  const ownerId = typeof native.ownerId === 'string' && zaloID.test(native.ownerId) ? native.ownerId : undefined;
  let text = typeof native.msg === 'string' ? native.msg.replace(/\s+/g, ' ').trim() : '';
  if (text) {
    try {
      if (typeof JSON.parse(text) === 'object') text = '';
    } catch {
      // Ordinary message text is not JSON.
    }
  }
  // A missing original sent by this account may be a private reconciliation
  // response. Only a stored, redacted transcript is safe to use later.
  if (ownerId === ownId) text = '';
  if (text) text = Array.from(text).slice(0, nativeReplyTextChars).join('');
  return {
    messageId,
    ...(text ? { text } : {}),
    ...(ownerId ? { ownerId } : {}),
  };
}

function joinedGroupForAccount(event: GroupEvent, ownId: string): { groupId: string; displayName?: string } | undefined {
  if (event.type !== GroupEventType.JOIN || typeof event.threadId !== 'string' || !zaloID.test(event.threadId)) {
    return undefined;
  }
  const data = event.data;
  if (!data || typeof data !== 'object' || !Array.isArray((data as { updateMembers?: unknown }).updateMembers)) {
    return undefined;
  }
  const { groupId, group_id: groupIdAlias } = data as { groupId?: unknown; group_id?: unknown };
  if (groupId !== undefined && groupIdAlias !== undefined && groupId !== groupIdAlias) return undefined;
  const payloadGroupId = groupId ?? groupIdAlias;
  if (typeof payloadGroupId !== 'string' || !zaloID.test(payloadGroupId) || payloadGroupId !== event.threadId) {
    return undefined;
  }
  const updateMembers = (data as { updateMembers: unknown[] }).updateMembers;
  const joinedSelf = updateMembers.some((member) => {
    if (!member || typeof member !== 'object') return false;
    const id = (member as { id?: unknown }).id;
    return typeof id === 'string' && zaloID.test(id) && id === ownId;
  });
  if (!joinedSelf) return undefined;
  const name = (data as { groupName?: unknown }).groupName;
  const normalizedName = typeof name === 'string' ? name.trim() : '';
  return {
    groupId: event.threadId,
    displayName: normalizedName ? Array.from(normalizedName).slice(0, 255).join('') : undefined,
  };
}

const maxStoredMentions = 100;

// Who a group message tags, in reading order, with the tag exactly as written.
// Stored with the message so a transcript can show the person, not only a name.
export function messageMentions(text: string, mentions: unknown): { user_id: string; tag: string }[] {
  if (!Array.isArray(mentions)) return [];
  const spans = mentions.filter((mention): mention is { uid: string; pos: number; len: number } =>
    mention && typeof mention.uid === 'string' && zaloID.test(mention.uid) &&
    Number.isInteger(mention.pos) && Number.isInteger(mention.len) && mention.pos >= 0 && mention.len > 1);
  return spans.sort((a, b) => a.pos - b.pos).slice(0, maxStoredMentions)
    .map(({ uid, pos, len }) => ({ user_id: uid, tag: text.slice(pos, pos + len).trim() }))
    .filter(({ tag }) => tag.length > 1 && tag.startsWith('@'));
}

async function resolveSender(api: any, uid: string): Promise<{ zaloName: string; globalId: string }> {
  try {
    const result = await api.getUserInfo(uid);
    const profiles = result?.changed_profiles || {};
    const profile = profiles[uid] || profiles[`${uid}_0`];
    return {
      zaloName:
        profile?.zaloName ||
        profile?.zalo_name ||
        profile?.displayName ||
        profile?.display_name ||
        '',
      globalId: zaloGlobalId(profile),
    };
  } catch (error) {
    logger.warn(`[zalo] getUserInfo failed for ${uid}`, error);
    return { zaloName: '', globalId: '' };
  }
}

async function resolveGroup(api: any, groupId: string): Promise<{ name: string; globalId: string }> {
  try {
    const result = await api.getGroupInfo(groupId);
    const group = result?.gridInfoMap?.[groupId];
    return { name: group?.name || '', globalId: zaloGlobalId(group) };
  } catch (error) {
    logger.warn(`[zalo] getGroupInfo failed for ${groupId}`, error);
    return { name: '', globalId: '' };
  }
}

export interface ListenerContext {
  accountId: string;
  ownId: string;
  api: any;
  store: GatewayStore;
  // Global IDs of people, by the ID this account sees them under.
  globalIds?: Map<string, string>;
  onDisconnected: (accountId: string, code: number, reason: string) => Promise<void>;
  onConnected?: () => void;
  isCurrent?: () => boolean;
  onLiveMessage?: (message: IncomingGatewayMessage) => Promise<void>;
  onSelfMessage?: (threadId: string, threadType: ThreadType, message: ChatbotSelfMessage) => void | Promise<void>;
  onFriendAdded?: (friendId: string, observedAt: string) => void | Promise<void>;
  onGroupJoined?: (groupId: string, displayName: string | undefined, observedAt: string) => void | Promise<void>;
  onRosterEvent?: () => void | Promise<void>;
}

export interface ChatbotSelfMessage {
  id: string;
  contentType: string;
  text: string;
  description?: string;
}

async function persistMessage(
  store: GatewayStore,
  accountId: string,
  ownId: string,
  api: any,
  globalIds: Map<string, string>,
  message: any,
  queueChatbotTurn = false,
  isCurrent = () => true,
  historyOnly = false,
): Promise<{ inserted: boolean; message: IncomingGatewayMessage }> {
  const isGroup = message.type === 1;
  const threadType: ThreadType = isGroup ? 'group' : 'user';
  const senderUid = String(message.data?.uidFrom || '');
  let senderName = message.data?.dName || '';
  let senderGlobalId = '';

  if (!message.isSelf && senderUid && api.getUserInfo) {
    const sender = await resolveSender(api, senderUid);
    if (sender.zaloName) {
      senderName = sender.zaloName;
    }
    if (sender.globalId) globalIds.set(senderUid, sender.globalId);
    // Zalo can leave the global ID out, or not answer at all.
    senderGlobalId = globalIds.get(senderUid) ?? '';
  }

  let group: { name: string; globalId: string } | undefined;
  if (isGroup && message.threadId) {
    group = await resolveGroup(api, message.threadId);
  }

  const rawContent = message.data?.content;
  const contentType = detectContentType(message.data?.msgType, rawContent);
  // Keep private financial attachments out of live transcripts and history backfills.
  let privateReport = '';
  if (message.isSelf && contentType === 'file') {
    if (customerDebtDeliveryFilenameFromContent(rawContent)) privateReport = '[Tệp công nợ]';
    else if (reconciliationDeliveryFilenameFromContent(rawContent)) privateReport = '[Tệp đối soát]';
  }
  const imageCaption = contentType === 'image' ? imageCaptionFromContent(rawContent) : '';
  if (message.isSelf && message.type === 0 && contentType === 'image' && isSePayReportImage(rawContent)) {
    privateReport = '[Ảnh báo cáo SePay]';
  }
  const attachments = privateReport ? [] : contentType === 'image' ? imageAttachmentsFromContent(rawContent) :
    contentType === 'video' ? videoAttachmentsFromContent(rawContent) :
    contentType === 'file' ? fileAttachmentsFromContent(rawContent) : [];
  const content = privateReport ? privateReport : contentType === 'image'
    ? imageCaption
    : contentType === 'video'
      ? videoCaptionFromContent(rawContent)
    : contentType === 'file'
      ? fileLabelFromContent(rawContent)
    : messageContentToString(rawContent);
  const persistedContent = !privateReport && (contentType === 'image' || contentType === 'video' || contentType === 'file')
    ? messageContentToString(rawContent)
    : undefined;
  const zaloReply = nativeZaloReply(message.data?.quote, ownId);
  // Zalo counts tag positions in the text people read: the caption of a photo,
  // the title of a formatted message.
  const taggedText = contentType === 'rich' && typeof rawContent?.title === 'string' ? rawContent.title : content;
  const zaloMentions = isGroup && !privateReport ? messageMentions(taggedText, message.data?.mentions) : [];

  const explicitTimestamp = parseExplicitZaloTimestamp(message.data?.ts);
  let fallbackTimestamp = Number(message.data?.time || message.timestamp || message.time ||
    String(message.data?.cliMsgId || '').split('_')[0]);
  if (fallbackTimestamp > 0 && fallbackTimestamp < 100_000_000_000) fallbackTimestamp *= 1000;

  const incomingMessage: IncomingGatewayMessage = {
    senderUid,
    senderName,
    content,
    contentType,
    msgId: String(message.data?.msgId || ''),
    timestamp: explicitTimestamp ?? (Number.isFinite(fallbackTimestamp) && fallbackTimestamp > 0 &&
      fallbackTimestamp <= 8.64e15 ? fallbackTimestamp : Date.now()),
    isSelf: Boolean(message.isSelf),
    threadId: String(message.threadId || ''),
    threadType,
    groupName: group?.name,
    senderGlobalId: senderGlobalId || undefined,
    groupGlobalId: group?.globalId || undefined,
    mentions: queueChatbotTurn && isGroup && Array.isArray(message.data?.mentions) ? message.data.mentions : undefined,
    attachments,
    rawData: {
      message_type: message.data?.msgType || '',
      ...(zaloReply ? { zalo_reply: { message_id: zaloReply.messageId } } : {}),
      ...(zaloMentions.length ? { zalo_mentions: zaloMentions } : {}),
    },
    sourceContentIsString: typeof rawContent === 'string',
    sourceTimestampIsValid: explicitTimestamp !== null,
    persistedContent,
    zaloReply,
  };
  if (!isCurrent()) return { inserted: false, message: incomingMessage };
  const inserted = await store.recordIncomingMessage(
    accountId,
    incomingMessage,
    queueChatbotTurn && isChatbotEligibleMessage(incomingMessage),
    historyOnly,
  );
  return { inserted, message: incomingMessage };
}

function parseExplicitZaloTimestamp(value: unknown): number | null {
  const raw = typeof value === 'number' ? String(value) : value;
  if (typeof raw !== 'string' || !/^\d+$/.test(raw)) return null;
  const parsed = Number(raw);
  if (!Number.isSafeInteger(parsed) || parsed <= 0) return null;
  const milliseconds = parsed < 100_000_000_000 ? parsed * 1000 : parsed;
  return milliseconds <= 8.64e15 ? milliseconds : null;
}

export function attachZaloListener(ctx: ListenerContext): void {
  const {
    accountId, ownId, api, store, onConnected, onDisconnected, onLiveMessage, onSelfMessage, onFriendAdded,
    onGroupJoined, onRosterEvent,
  } = ctx;
  const listener = api.listener;
  const isCurrent = ctx.isCurrent ?? (() => true);
  const globalIds = ctx.globalIds ?? new Map<string, string>();

  listener.on('connected', () => {
    if (!isCurrent()) return;
    onConnected?.();
    logger.info(`[zalo:${accountId}] listener connected`);
    setTimeout(() => {
      try {
        if (!isCurrent()) return;
        listener.requestOldMessages(0);
        listener.requestOldMessages(1);
      } catch (error) {
        logger.warn(`[zalo:${accountId}] requestOldMessages failed`, error);
      }
    }, 1000);
  });

  listener.on('message', async (message: any) => {
    try {
      if (!isCurrent()) return;
      if (onSelfMessage && message.isSelf && (message.type === 0 || message.type === 1)) {
        const content = message.data?.content;
        const contentType = detectContentType(message.data?.msgType, content);
        const sePayReport = message.type === 0 && contentType === 'image' && isSePayReportImage(content);
        await onSelfMessage(String(message.threadId || ''), message.type === 1 ? 'group' : 'user', {
          id: String(message.data?.msgId ?? ''),
          contentType,
          text: sePayReport ? sePayReportImageCaption : messageContentToString(content),
          description: sePayReport ? sePayReportImageCaption : typeof content?.description === 'string' ? content.description : undefined,
        });
      }
      const persisted = await persistMessage(store, accountId, ownId, api, globalIds, message, Boolean(onLiveMessage), isCurrent);
      if (persisted.inserted && !persisted.message.isSelf && onLiveMessage) {
        return onLiveMessage(persisted.message).catch((error) => {
          logger.error(`[zalo:${accountId}] live chatbot dispatch failed`, error);
        });
      }
    } catch (error) {
      logger.error(`[zalo:${accountId}] message listener failed`, error);
    }
  });

  listener.on('friend_event', (event: FriendEvent) => {
    if (!isCurrent()) return;
    if (event.type === FriendEventType.ADD) {
      const observedAt = new Date().toISOString();
      if (typeof event.threadId === 'string' && zaloID.test(event.threadId)) {
        void onFriendAdded?.(event.threadId, observedAt);
      }
      return;
    }
    // REQUEST only announces an invitation, not a friendship. REMOVE still
    // reconciles from the authoritative roster so revocations are preserved.
    if (event.type === FriendEventType.REMOVE) void onRosterEvent?.();
  });
  listener.on('group_event', (event: GroupEvent) => {
    if (!isCurrent()) return;
    const joined = joinedGroupForAccount(event, ownId);
    if (joined) {
      void onGroupJoined?.(joined.groupId, joined.displayName, new Date().toISOString());
      return;
    }
    // JOIN for another member (including when sourceId/isSelf points at this
    // account) and JOIN_REQUEST do not change this account's membership.
    // Malformed JOIN payloads are recovered by bounded periodic reconciliation.
    if (event.type === GroupEventType.JOIN || event.type === GroupEventType.JOIN_REQUEST) return;
    void onRosterEvent?.();
  });

  listener.on('old_messages', async (messages: any[]) => {
    try {
      for (const message of messages) {
        if (!isCurrent()) return;
        await persistMessage(store, accountId, ownId, api, globalIds, message, false, isCurrent, true);
      }
      logger.info(`[zalo:${accountId}] bootstrapped ${messages.length} old messages`);
    } catch (error) {
      logger.error(`[zalo:${accountId}] old_messages listener failed`, error);
    }
  });

  listener.on('undo', async (event: RecallEvent) => {
    const target = String(event?.data?.content?.globalMsgId ?? '');
    if (!isCurrent() || !/^\d+$/.test(target) || target === '0' || !event.threadId) return;
    try {
      await store.markMessageDeleted(accountId, target);
      await persistMessage(store, accountId, ownId, api, globalIds, {
        ...event,
        type: event.isGroup ? 1 : 0,
        data: { ...event.data, msgId: `recall:${event.threadId}:${target}`, msgType: 'recall' },
      }, false, isCurrent);
    } catch (error) {
      logger.error(`[zalo:${accountId}] undo listener failed`, error);
    }
  });

  listener.on('closed', (code: number, reason: string) => {
    logger.warn(`[zalo:${accountId}] listener closed code=${code} reason=${reason}`);
    return onDisconnected(accountId, code, reason).catch((error) => {
      logger.error(`[zalo:${accountId}] failed to record listener closure`, error);
    });
  });

  listener.on('error', (error: unknown) => {
    logger.error(`[zalo:${accountId}] listener error`, error);
  });

  // AccountPool owns reconnect scheduling so a manual reconnect or QR login
  // can invalidate an older timer without racing zca-js' internal retry loop.
  listener.start({ retryOnClose: false });
}
