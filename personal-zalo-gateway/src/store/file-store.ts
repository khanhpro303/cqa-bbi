import fs from 'node:fs/promises';
import path from 'node:path';
import { createHash, randomUUID } from 'node:crypto';
import { fitsInternbotTurn, isOversizedChatbotText, mentionsName, requestsPersonalZaloStaff } from '../chatbot/internbot-turn.js';
import { logger } from '../logger.js';
import { isAccountOwner } from '../zalo/global-id.js';
import type {
  AccountSyncBatch,
  GatewayAccountRecord,
  GatewayChatbotReply,
  GatewayChatbotTurnRecord,
  GatewayChatbotTurnStatus,
  GatewayConversationRecord,
  GatewayInternbotReply,
  GatewayMessageRecord,
  GatewayStoreShape,
  IncomingGatewayMessage,
  PersonalReconciliationDelivery,
  PersonalReconciliationReplyDelivery,
  SyncBatchConversation,
  UpsertAccountInput,
} from '../types.js';

function nowISO(): string {
  return new Date().toISOString();
}

const orderDraftRetentionMs = 2 * 24 * 60 * 60_000;
const scheduledFileRetentionMs = 14 * 24 * 60 * 60_000;
const manualChatbotReplyRetentionMs = 2 * 24 * 60 * 60_000;

function buildThreadKey(threadType: string, externalId: string): string {
  return `${threadType}:${externalId}`;
}

function reconciliationReplyDigest(text: string): string {
  return createHash('sha256').update(text.replace(/\r\n?/g, '\n').normalize('NFC').trim()).digest('hex');
}

function safeZaloReplyReference(rawData: Record<string, unknown> | undefined): { zalo_reply: { message_id: string } } | undefined {
  const reply = rawData?.zalo_reply;
  if (!reply || typeof reply !== 'object') return undefined;
  const messageId = (reply as { message_id?: unknown }).message_id;
  return typeof messageId === 'string' && /^\d{1,128}$/.test(messageId) && messageId !== '0'
    ? { zalo_reply: { message_id: messageId } }
    : undefined;
}

export class GatewayStore {
  private filePath: string;
  private writeChain: Promise<void> = Promise.resolve();

  constructor(filePath: string) {
    this.filePath = filePath;
  }

  async init(): Promise<void> {
    await fs.mkdir(path.dirname(this.filePath), { recursive: true });
    try {
      await fs.access(this.filePath);
    } catch {
      await this.writeState({ accounts: {} });
    }
  }

  async listAccounts(): Promise<GatewayAccountRecord[]> {
    const state = await this.readState();
    return Object.values(state.accounts).sort((a, b) => a.createdAt.localeCompare(b.createdAt));
  }

  async getAccount(accountId: string): Promise<GatewayAccountRecord | null> {
    const state = await this.readState();
    return state.accounts[accountId] || null;
  }

  async saveAccount(input: UpsertAccountInput, accountId?: string): Promise<GatewayAccountRecord> {
    return this.updateState((state) => {
      const id = accountId || randomUUID();
      const existing = state.accounts[id];
      const now = nowISO();
      if (existing && (input.tenantId !== existing.tenantId || input.channelId !== existing.channelId ||
          (input.accountExternalId && existing.accountExternalId && input.accountExternalId !== existing.accountExternalId))) {
        throw new Error('account_binding_immutable');
      }

      const next: GatewayAccountRecord = {
        id,
        tenantId: input.tenantId,
        channelId: input.channelId,
        importEndpoint: input.importEndpoint,
        importSecret: input.importSecret,
        accountExternalId: input.accountExternalId || existing?.accountExternalId || '',
        status: existing?.status || 'disconnected',
        displayName: input.displayName || existing?.displayName || '',
        avatarUrl: existing?.avatarUrl,
        zaloUid: existing?.zaloUid,
        zaloGlobalId: existing?.zaloGlobalId,
        qrImage: existing?.qrImage,
        qrGeneratedAt: existing?.qrGeneratedAt,
        sessionData: existing?.sessionData,
        lastError: existing?.lastError,
        lastImportedAt: existing?.lastImportedAt,
        // Saving re-points the account at a channel CQA just validated.
        syncBlockedReason: undefined,
        syncBlockedAt: undefined,
        createdAt: existing?.createdAt || now,
        updatedAt: now,
        threads: existing?.threads || {},
        chatbotTurns: existing?.chatbotTurns || {},
        manualChatbotRepliesAt: existing?.manualChatbotRepliesAt || {},
        orderDraftDeliveries: existing?.orderDraftDeliveries || {},
        scheduledFileDeliveries: existing?.scheduledFileDeliveries || {},
      };

      state.accounts[id] = next;
      return next;
    });
  }

  async deleteAccount(accountId: string): Promise<boolean> {
    return this.updateState((state) => {
      if (!state.accounts[accountId]) return false;
      delete state.accounts[accountId];
      return true;
    });
  }

  async setAccountRuntime(
    accountId: string,
    changes: Partial<GatewayAccountRecord>,
  ): Promise<GatewayAccountRecord | null> {
    return this.updateState((state) => {
      const account = state.accounts[accountId];
      if (!account) return null;
      if ((changes.tenantId !== undefined && changes.tenantId !== account.tenantId) ||
          (changes.channelId !== undefined && changes.channelId !== account.channelId) ||
          (changes.accountExternalId !== undefined && account.accountExternalId && changes.accountExternalId !== account.accountExternalId) ||
          (changes.zaloUid !== undefined && account.zaloUid && changes.zaloUid !== account.zaloUid) ||
          (changes.accountExternalId !== undefined && account.zaloUid && changes.accountExternalId !== account.zaloUid) ||
          (changes.zaloUid !== undefined && account.accountExternalId && changes.zaloUid !== account.accountExternalId)) {
        throw new Error('account_binding_immutable');
      }
      const next: GatewayAccountRecord = {
        ...account,
        ...changes,
        updatedAt: nowISO(),
      };
      // An import failure can arrive while the connection is being recovered.
      if (changes.syncBlockedReason && account.status !== 'connected' &&
          account.lastError && account.lastError !== account.syncBlockedReason) {
        next.lastError = account.lastError;
      }
      state.accounts[accountId] = next;
      return next;
    });
  }

  async setAccountProfile(accountId: string, ownId: string, profile: { avatarUrl?: string; zaloGlobalId?: string }): Promise<void> {
    await this.updateState((state) => {
      const account = state.accounts[accountId];
      if (account?.status === 'connected' && account.zaloUid === ownId && account.accountExternalId === ownId) {
        // The CRM uses updatedAt to select the latest account binding for a channel.
        Object.assign(account, profile);
      }
    });
  }

  async reserveOrderDraftDelivery(
    accountId: string,
    deliveryId: string,
    digest: string,
    attemptOwner: string,
  ): Promise<'reserved' | 'sent' | 'in_progress' | 'unknown' | 'conflict' | 'account_not_found'> {
    return this.updateState((state) => {
      const account = state.accounts[accountId];
      if (!account) return 'account_not_found';
      account.orderDraftDeliveries ??= {};
      const existing = account.orderDraftDeliveries[deliveryId];
      if (existing) {
        if (existing.digest !== digest) return 'conflict';
        if (existing.status === 'sent') return 'sent';
        if (existing.status === 'unknown' || existing.attemptOwner !== attemptOwner) return 'unknown';
        return 'in_progress';
      }
      const now = nowISO();
      const cutoff = new Date(Date.now() - orderDraftRetentionMs).toISOString();
      for (const [id, entry] of Object.entries(account.orderDraftDeliveries)) {
        if (entry.updatedAt < cutoff) delete account.orderDraftDeliveries[id];
      }
      account.orderDraftDeliveries[deliveryId] = {
        digest,
        status: 'sending',
        attemptOwner,
        createdAt: now,
        updatedAt: now,
      };
      return 'reserved';
    });
  }

  async completeOrderDraftDelivery(
    accountId: string,
    deliveryId: string,
    attemptOwner: string,
    status: 'sent' | 'unknown',
  ): Promise<void> {
    await this.updateState((state) => {
      const delivery = state.accounts[accountId]?.orderDraftDeliveries?.[deliveryId];
      if (!delivery || delivery.attemptOwner !== attemptOwner || delivery.status !== 'sending') return;
      delivery.status = status;
      delivery.updatedAt = nowISO();
    });
  }

  async releaseOrderDraftDelivery(accountId: string, deliveryId: string, attemptOwner: string): Promise<void> {
    await this.updateState((state) => {
      const deliveries = state.accounts[accountId]?.orderDraftDeliveries;
      const delivery = deliveries?.[deliveryId];
      if (delivery?.status === 'sending' && delivery.attemptOwner === attemptOwner) delete deliveries![deliveryId];
    });
  }

  // Scheduled reconciliation files use the same once-only reservation as
  // order drafts, in their own map: a sent or uncertain delivery id is never
  // sent again, even after a restart.
  async reserveScheduledFileDelivery(
    accountId: string,
    deliveryId: string,
    digest: string,
    attemptOwner: string,
  ): Promise<'reserved' | 'sent' | 'in_progress' | 'unknown' | 'conflict' | 'account_not_found'> {
    return this.updateState((state) => {
      const account = state.accounts[accountId];
      if (!account) return 'account_not_found';
      account.scheduledFileDeliveries ??= {};
      const existing = account.scheduledFileDeliveries[deliveryId];
      if (existing) {
        if (existing.digest !== digest) return 'conflict';
        if (existing.status === 'sent') return 'sent';
        if (existing.status === 'unknown' || existing.attemptOwner !== attemptOwner) return 'unknown';
        return 'in_progress';
      }
      const now = nowISO();
      const cutoff = new Date(Date.now() - scheduledFileRetentionMs).toISOString();
      for (const [id, entry] of Object.entries(account.scheduledFileDeliveries)) {
        if (entry.updatedAt < cutoff) delete account.scheduledFileDeliveries[id];
      }
      account.scheduledFileDeliveries[deliveryId] = { digest, status: 'sending', attemptOwner, createdAt: now, updatedAt: now };
      return 'reserved';
    });
  }

  async completeScheduledFileDelivery(accountId: string, deliveryId: string, attemptOwner: string, status: 'sent' | 'unknown', messageId?: string): Promise<void> {
    await this.updateState((state) => {
      const delivery = state.accounts[accountId]?.scheduledFileDeliveries?.[deliveryId];
      if (!delivery || delivery.attemptOwner !== attemptOwner || delivery.status !== 'sending') return;
      delivery.status = status;
      if (status === 'sent' && messageId) delivery.messageId = messageId;
      delivery.updatedAt = nowISO();
    });
  }

  async releaseScheduledFileDelivery(accountId: string, deliveryId: string, attemptOwner: string): Promise<void> {
    await this.updateState((state) => {
      const deliveries = state.accounts[accountId]?.scheduledFileDeliveries;
      const delivery = deliveries?.[deliveryId];
      if (delivery?.status === 'sending' && delivery.attemptOwner === attemptOwner) delete deliveries![deliveryId];
    });
  }

  // Told of every live message once it is stored, as CQA would import it.
  onLiveRecorded?: (batch: AccountSyncBatch) => void;

  async recordIncomingMessage(
    accountId: string,
    message: IncomingGatewayMessage,
    queueChatbotTurn = false,
    historyOnly = false,
  ): Promise<boolean> {
    let live: AccountSyncBatch | undefined;
    const isNew = await this.updateState((state) => {
      const account = state.accounts[accountId];
      if (!account) {
        throw new Error(`account_not_found:${accountId}`);
      }

      // An old record of the account can be left from a channel that is gone, so it comes last.
      const rank = (other: GatewayAccountRecord) => (other.syncBlockedReason ? 2 : 0) + (other.status === 'connected' ? 0 : 1);
      const writer = message.isSelf ? undefined : Object.values(state.accounts)
        .filter((other) => other.tenantId === account.tenantId && other.channelId !== account.channelId &&
          isAccountOwner(other, message.senderGlobalId))
        .sort((a, b) => rank(a) - rank(b))[0];
      message.senderChannelId = writer?.channelId;
      message.senderAccountId = writer?.accountExternalId || undefined;

      const threadKey = buildThreadKey(message.threadType, message.threadId);
      const sentAt = new Date(message.timestamp || Date.now()).toISOString();
      const messageID = message.msgId || `${message.threadId}-${message.timestamp}-${Math.random()}`;
      const existingThread = account.threads[threadKey];

      const conversation: GatewayConversationRecord = existingThread || {
        externalId: message.threadId,
        threadType: message.threadType,
        externalUserId: message.threadType === 'user' ? message.threadId : '',
        customerName: message.threadType === 'group'
          ? message.groupName || 'Nhóm'
          : message.isSelf
            ? message.threadId
            : message.senderName || message.threadId,
        lastMessageAt: sentAt,
        metadata: {},
        messages: {},
        messageOrder: [],
        pending: true,
      };

      conversation.customerName = message.threadType === 'group'
        ? message.groupName || conversation.customerName || 'Nhóm'
        : (!message.isSelf && message.senderName ? message.senderName : conversation.customerName || message.threadId);
      if (message.threadType === 'group' && message.groupGlobalId) conversation.globalId = message.groupGlobalId;
      conversation.lastMessageAt = sentAt > conversation.lastMessageAt ? sentAt : conversation.lastMessageAt;
      conversation.metadata = {
        ...conversation.metadata,
        thread_key: threadKey,
      };

      const inserted = !conversation.messages[messageID];
      if (inserted) {
        const digests = conversation.reconciliationReplyDigests;
        const privateSummary = digests && message.isSelf && message.contentType === 'text' &&
          Object.hasOwn(digests, reconciliationReplyDigest(message.content));
        const privateReply = safeZaloReplyReference(message.rawData) || {};
        conversation.messages[messageID] = {
          externalId: messageID,
          historyOnly: historyOnly || undefined,
          senderType: message.isSelf ? 'agent' : 'customer',
          senderName: message.senderName || '',
          content: privateSummary ? '[Đã gửi số liệu đối soát]' : message.persistedContent ?? message.content ?? '',
          contentType: message.contentType || 'text',
          attachments: privateSummary ? [] : message.attachments || [],
          sentAt,
          rawData: {
            ...(privateSummary ? privateReply : message.rawData),
            sender_uid: message.senderUid,
            thread_id: message.threadId,
          },
        };
        conversation.messageOrder.push(messageID);
        conversation.pending = true;
      }
      const record = conversation.messages[messageID]!;
      const replayReply = safeZaloReplyReference(message.rawData);
      const existingReply = record.rawData?.zalo_reply;
      if (!inserted && historyOnly && replayReply &&
          (!existingReply || typeof existingReply !== 'object' ||
           !Object.hasOwn(existingReply, 'message_id'))) {
        record.rawData = {
          ...record.rawData,
          zalo_reply: {
            ...(existingReply && typeof existingReply === 'object' && !Array.isArray(existingReply) ? existingReply : {}),
            ...replayReply.zalo_reply,
          },
        };
        if (!record.importSkipped) {
          delete record.syncedAt;
          conversation.pending = true;
        }
      }
      // History can arrive first on reconnect. Only the first live copy may
      // start a turn. An absent marker on older records keeps them deduplicated.
      const firstLive = !historyOnly && (inserted || record.historyOnly === true);
      if (firstLive) {
        delete record.historyOnly;
        if (queueChatbotTurn && !message.isSelf && !record.deletedAt) {
          account.chatbotTurns ??= {};
          account.chatbotTurns[chatbotTurnKey(message)] = {
            message,
            tenantId: account.tenantId,
            channelId: account.channelId,
            accountExternalId: account.accountExternalId,
            status: 'captured',
            createdAt: nowISO(),
            updatedAt: nowISO(),
          };
        }
      }

      account.threads[threadKey] = conversation;
      account.updatedAt = nowISO();
      if (account.status === 'connected') {
        account.lastError = '';
      }
      if (firstLive && !record.syncedAt) {
        const { threads: _threads, ...binding } = account;
        live = { account: { ...binding, threads: {} }, conversations: [syncBatchConversation(threadKey, conversation, [record], sentAt)] };
      }
      return historyOnly ? inserted : firstLive;
    });
    if (live) this.onLiveRecorded?.(live);
    return isNew;
  }

  async recoverChatbotTurns(accountId: string): Promise<void> {
    await this.updateState((state) => {
      const account = state.accounts[accountId];
      if (!account) return;
      for (const turn of Object.values(account.chatbotTurns || {})) {
        if (turn.status === 'captured') {
          turn.status = 'expired';
          turn.lastError = 'gateway_restarted_before_chatbot_guards_completed';
        }
        if (turn.status === 'processing') {
          turn.status = 'unknown';
          turn.lastError = 'gateway_restarted_while_cqa_request_was_in_flight';
        }
        if (turn.status === 'sending') {
          turn.status = 'unknown';
          turn.lastError = 'gateway_restarted_while_zalo_send_was_in_flight';
        }
        turn.updatedAt = nowISO();
      }
    });
  }

  async activateChatbotTurn(accountId: string, message: IncomingGatewayMessage): Promise<string | null> {
    return this.updateState((state) => {
      const key = chatbotTurnKey(message);
      const turn = state.accounts[accountId]?.chatbotTurns?.[key];
      if (!turn || turn.status !== 'captured') return null;
      turn.status = 'pending';
      turn.updatedAt = nowISO();
      return key;
    });
  }

  async queueGroupChatbotTurn(
    accountId: string,
    message: IncomingGatewayMessage,
    idleMs: number,
  ): Promise<{ turnKey: string; collecting: boolean } | null> {
    return this.updateState((state) => {
      const turns = state.accounts[accountId]?.chatbotTurns;
      if (!turns) return null;
      const capturedKey = chatbotTurnKey(message);
      const captured = turns[capturedKey];
      if (captured?.status !== 'captured') return null;
      const now = Date.now();
      for (const [turnKey, turn] of Object.entries(turns)) {
        if (isOversizedChatbotText(message)) break;
        if (turn.status !== 'collecting' || turn.message.threadType !== message.threadType ||
            turn.message.threadId !== message.threadId || turn.message.senderUid !== message.senderUid ||
            !turn.internbotCollectBy || !turn.internbotCollectUntil || !turn.internbotTurnMessages) continue;
        if (now >= Date.parse(turn.internbotCollectUntil)) continue;
        if (isImmediateTurnMessage(turn, message)) {
          turn.internbotCollectUntil = new Date(now).toISOString();
          continue;
        }
        if (!fitsInternbotTurn(turn.internbotTurnMessages, message)) {
          turn.internbotCollectUntil = new Date(now).toISOString();
          continue;
        }
        addInternbotMember(turn, message);
        if (!staffGoFirst(turn)) turn.manuallyAnswered ||= captured.manuallyAnswered;
        const collectUntil = endsChatbotCollection(turn, message) ? now :
          Math.min(now + idleMs, Date.parse(turn.internbotCollectBy));
        turn.internbotCollectUntil = new Date(collectUntil).toISOString();
        turn.updatedAt = nowISO();
        if (capturedKey !== turnKey) delete turns[capturedKey];
        return { turnKey, collecting: true };
      }
      captured.status = 'pending';
      captured.updatedAt = nowISO();
      return { turnKey: capturedKey, collecting: false };
    });
  }

  async deferInternbotTurn(
    accountId: string,
    turnKey: string,
    idleMs: number,
    maxWaitMs: number,
    continuationIdleMs: number,
    mode: 'chatbot' | 'internbot',
    immediateKeywords?: string[],
    callNames?: string[],
  ): Promise<string | null> {
    return this.updateState((state) => {
      const turns = state.accounts[accountId]?.chatbotTurns;
      const turn = turns?.[turnKey];
      if (!turns || !turn || turn.status !== 'processing' || turn.internbotTurnMessages) return null;
      const now = Date.now();
      const collectBy = Math.max(now, Date.parse(turn.createdAt) + maxWaitMs);
      turn.status = 'collecting';
      turn.turnCollectionMode = mode;
      turn.turnImmediateKeywords = immediateKeywords;
      turn.turnCallNames = callNames;
      if (staffGoFirst(turn)) delete turn.manuallyAnswered;
      turn.internbotTurnMessages = [turn.message];
      let flush = false;
      for (const [candidateKey, candidate] of Object.entries(turns)) {
        if (candidate.status !== 'pending' || candidate.internbotTurnMessages ||
            candidate.message.threadType !== turn.message.threadType || candidate.message.threadId !== turn.message.threadId ||
            candidate.message.senderUid !== turn.message.senderUid || Date.parse(candidate.createdAt) > collectBy ||
            isOversizedChatbotText(candidate.message)) continue;
        if (isImmediateTurnMessage(turn, candidate.message) || !fitsInternbotTurn(turn.internbotTurnMessages, candidate.message)) {
          flush = true;
          break;
        }
        addInternbotMember(turn, candidate.message);
        if (!staffGoFirst(turn)) turn.manuallyAnswered ||= candidate.manuallyAnswered;
        delete turns[candidateKey];
        if (endsChatbotCollection(turn, candidate.message)) {
          flush = true;
          break;
        }
      }
      const waitMs = turn.internbotTurnMessages.length > 1 ? continuationIdleMs : idleMs;
      const collectUntil = Math.min(flush ? now : now + waitMs, collectBy);
      turn.internbotCollectBy = new Date(collectBy).toISOString();
      turn.internbotCollectUntil = new Date(collectUntil).toISOString();
      turn.updatedAt = nowISO();
      return turn.internbotCollectUntil;
    });
  }

  async releaseDueInternbotTurns(accountId: string, now = Date.now()): Promise<string | null> {
    const account = await this.getAccount(accountId);
    const nextDue = nextInternbotCollection(account?.chatbotTurns);
    if (nextDue === null || Date.parse(nextDue) > now) return nextDue;
    return this.updateState((state) => {
      const current = state.accounts[accountId];
      const turns = current?.chatbotTurns;
      if (!current || !turns) return null;
      for (const [key, turn] of Object.entries(turns)) {
        if (turn.status !== 'collecting' || !turn.internbotCollectUntil) continue;
        const due = Date.parse(turn.internbotCollectUntil);
        if (due <= now) {
          const thread = current.threads[buildThreadKey(turn.message.threadType, turn.message.threadId)];
          const members = turn.internbotTurnMessages?.filter((member) => !thread?.messages[member.msgId]?.deletedAt);
          const anchor = members?.at(-1);
          if (!anchor) {
            delete turns[key];
            continue;
          }
          turn.message = anchor;
          turn.internbotTurnMessages = members;
          turn.status = 'pending';
          turn.updatedAt = nowISO();
        }
      }
      return nextInternbotCollection(turns);
    });
  }

  async discardChatbotTurn(accountId: string, message: IncomingGatewayMessage): Promise<void> {
    await this.updateState((state) => {
      delete state.accounts[accountId]?.chatbotTurns?.[chatbotTurnKey(message)];
    });
  }

  async listChatbotTurns(accountId: string): Promise<Array<[string, GatewayChatbotTurnRecord]>> {
    const account = await this.getAccount(accountId);
    return Object.entries(account?.chatbotTurns || {})
      .sort((a, b) => a[1].message.timestamp - b[1].message.timestamp);
  }

  async reserveReconciliationDelivery(
    accountId: string,
    input: PersonalReconciliationDelivery | PersonalReconciliationReplyDelivery,
    importSecret: string,
  ): Promise<string | null> {
    return this.updateState((state) => {
      const account = state.accounts[accountId];
      if (!account || account.status !== 'connected' || account.syncBlockedReason || account.tenantId !== input.tenantId ||
          account.channelId !== input.channelId || account.accountExternalId !== input.accountExternalId ||
          account.zaloUid !== input.accountExternalId || account.importSecret !== importSecret) return null;

      const thread = account.threads[buildThreadKey(input.threadType, input.threadId)];
      const message = thread?.messages[input.messageId];
      if (!thread || !message || message.deletedAt || message.historyOnly || message.senderType !== 'customer') return null;

      const turns = Object.values(account.chatbotTurns ?? {}).filter((turn) =>
        turn.status === 'processing' && turn.tenantId === input.tenantId && turn.channelId === input.channelId &&
        turn.accountExternalId === input.accountExternalId && turn.message.threadType === input.threadType &&
        turn.message.threadId === input.threadId && turn.message.senderUid === input.senderId &&
        turn.message.msgId === input.messageId && !turn.message.isSelf && turn.message.contentType === 'text' &&
        turn.message.sourceTimestampIsValid === true && turn.message.sourceContentIsString === true);
      if (turns.length !== 1 || turns[0].reconciliationDeliveryStarted || turns[0].manuallyAnswered) return null;

      turns[0].reconciliationDeliveryStarted = true;
      // The self echo may precede a receipt or replay after a restart. Save the
      // digest alongside the reservation, before the final authorization and send.
      if ('reply' in input) {
        thread.reconciliationReplyDigests ??= {};
        thread.reconciliationReplyDigests[reconciliationReplyDigest(input.reply)] = true;
      }
      return new Date(turns[0].message.timestamp).toISOString();
    });
  }

  async updateChatbotTurn(
    accountId: string,
    messageId: string,
    status: GatewayChatbotTurnStatus,
    changes: {
      reply?: GatewayChatbotReply;
      internbotReply?: GatewayInternbotReply;
      internbotDeliveryRetryAt?: number;
      lastError?: string;
    } = {},
  ): Promise<boolean> {
    return this.updateState((state) => {
      const turn = state.accounts[accountId]?.chatbotTurns?.[messageId];
      if (!turn) return false;
      turn.status = status;
      turn.updatedAt = nowISO();
      if (changes.reply !== undefined) turn.reply = changes.reply;
      if (changes.internbotReply !== undefined) turn.internbotReply = changes.internbotReply;
      if (changes.internbotDeliveryRetryAt !== undefined) turn.internbotDeliveryRetryAt = changes.internbotDeliveryRetryAt;
      if (changes.lastError !== undefined) turn.lastError = changes.lastError;
      return true;
    });
  }

  async transitionChatbotTurn(
    accountId: string,
    messageId: string,
    expected: GatewayChatbotTurnStatus,
    status: GatewayChatbotTurnStatus,
  ): Promise<boolean> {
    return this.updateState((state) => {
      const turn = state.accounts[accountId]?.chatbotTurns?.[messageId];
      if (!turn || turn.status !== expected) return false;
      turn.status = status;
      turn.updatedAt = nowISO();
      return true;
    });
  }

  async completeChatbotTurn(accountId: string, messageId: string): Promise<void> {
    await this.updateState((state) => {
      delete state.accounts[accountId]?.chatbotTurns?.[messageId];
    });
  }

  async cancelChatbotTurns(
    accountId: string,
    threadType: IncomingGatewayMessage['threadType'],
    threadId: string,
    senderUid?: string,
  ): Promise<void> {
    await this.updateState((state) => {
      const turns = state.accounts[accountId]?.chatbotTurns;
      if (!turns) return;
      for (const [messageId, turn] of Object.entries(turns)) {
        if (turn.message.threadType === threadType && turn.message.threadId === threadId &&
            (!senderUid || turn.message.senderUid === senderUid) &&
            turn.status !== 'internbot_receipt' && turn.status !== 'unknown' && turn.status !== 'failed' && turn.status !== 'expired') {
          delete turns[messageId];
        }
      }
    });
  }

  async noteManualChatbotReply(
    accountId: string,
    threadType: IncomingGatewayMessage['threadType'],
    threadId: string,
    activityAt: number | null = Date.now(),
  ): Promise<void> {
    await this.updateState((state) => {
      const account = state.accounts[accountId];
      if (!account) return;
      if (activityAt !== null) {
        account.manualChatbotRepliesAt ??= {};
        const repliedAt = new Date(activityAt).toISOString();
        const cutoff = new Date(activityAt - manualChatbotReplyRetentionMs).toISOString();
        for (const [key, storedAt] of Object.entries(account.manualChatbotRepliesAt)) {
          if (storedAt < cutoff) delete account.manualChatbotRepliesAt[key];
        }
        const threadKey = buildThreadKey(threadType, threadId);
        if ((account.manualChatbotRepliesAt[threadKey] ?? '') < repliedAt) {
          account.manualChatbotRepliesAt[threadKey] = repliedAt;
        }
      }
      const turns = account.chatbotTurns;
      if (!turns) return;
      for (const [messageId, turn] of Object.entries(turns)) {
        if (turn.message.threadType !== threadType || turn.message.threadId !== threadId) continue;
        if (staffGoFirst(turn) && (turn.status === 'collecting' || turn.status === 'pending')) continue;
        if (turn.status === 'collecting' && turn.turnCollectionMode === 'chatbot') {
          delete turns[messageId];
        } else if (turn.status === 'captured' || turn.status === 'pending' || turn.status === 'processing' || turn.status === 'collecting') {
          turn.manuallyAnswered = true;
        } else if ((turn.status === 'ready' || turn.status === 'sending') && !turn.internbotReply) {
          delete turns[messageId];
        }
      }
    });
  }

  async manualChatbotReplyAt(
    accountId: string,
    threadType: IncomingGatewayMessage['threadType'],
    threadId: string,
  ): Promise<number | undefined> {
    const account = await this.getAccount(accountId);
    const raw = account?.manualChatbotRepliesAt?.[buildThreadKey(threadType, threadId)];
    if (!raw) return undefined;
    const repliedAt = Date.parse(raw);
    return Number.isFinite(repliedAt) ? repliedAt : undefined;
  }

  async acknowledgeChatbotIssue(accountId: string, turnKey: string): Promise<boolean> {
    return this.updateState((state) => {
      const turns = state.accounts[accountId]?.chatbotTurns;
      if (!turns || !Object.hasOwn(turns, turnKey)) return false;
      const status = turns[turnKey].status;
      if (status !== 'unknown' && status !== 'failed' && status !== 'expired') return false;
      delete turns[turnKey];
      return true;
    });
  }

  async markMessageDeleted(accountId: string, zaloMsgId: string): Promise<void> {
    await this.updateState((state) => {
      const account = state.accounts[accountId];
      if (!account) return undefined;

      for (const conversation of Object.values(account.threads)) {
        const message = conversation.messages[zaloMsgId];
        if (!message) continue;
        message.deletedAt = nowISO();
        message.rawData = {
          ...message.rawData,
          deleted: true,
        };
        if (!message.syncedAt) {
          conversation.pending = true;
        }
      }

      account.updatedAt = nowISO();
      return undefined;
    });
  }

  async nextSyncBatch(
    accountId: string,
    maxConversations: number,
    maxMessagesPerConversation: number,
  ): Promise<AccountSyncBatch | null> {
    const account = await this.getAccount(accountId);
    if (!account) return null;
    if (account.zaloUid && account.accountExternalId && account.zaloUid !== account.accountExternalId) {
      throw new Error('account_identity_mismatch');
    }

    const conversationEntries = Object.entries(account.threads)
      .filter(([, conv]) => conv.pending)
      .sort((a, b) => a[1].lastMessageAt.localeCompare(b[1].lastMessageAt));

    const conversations: SyncBatchConversation[] = [];
    for (const [threadKey, conv] of conversationEntries) {
      if (conversations.length >= maxConversations) break;
      const unsynced = conv.messageOrder
        .map((messageID) => conv.messages[messageID])
        .filter((msg) => !msg.syncedAt)
        .slice(0, maxMessagesPerConversation);

      if (unsynced.length === 0) {
        continue;
      }

      conversations.push(syncBatchConversation(threadKey, conv, unsynced, lastImportableMessageAt(conv)));
    }

    if (conversations.length === 0) {
      return null;
    }

    return { account, conversations };
  }

  async markBatchSynced(
    accountId: string,
    syncedMessages: Record<string, string[]>,
    syncedAt: string,
    replySnapshots?: Record<string, Record<string, string | null>>,
  ): Promise<void> {
    await this.updateState((state) => {
      const account = state.accounts[accountId];
      if (!account) return undefined;

      for (const [threadKey, messageIDs] of Object.entries(syncedMessages)) {
        const conv = account.threads[threadKey];
        if (!conv) continue;
        for (const messageID of messageIDs) {
          const msg = conv.messages[messageID];
          if (!msg) continue;
          const snapshots = replySnapshots?.[threadKey];
          if (snapshots && Object.hasOwn(snapshots, messageID)) {
            const currentReply = safeZaloReplyReference(msg.rawData)?.zalo_reply.message_id || null;
            if (currentReply !== snapshots[messageID]) continue;
          }
          msg.syncedAt = syncedAt;
        }
        const stillPending = conv.messageOrder.some((messageID) => !conv.messages[messageID]?.syncedAt);
        conv.pending = stillPending;
        conv.lastSyncedAt = syncedAt;
      }

      account.lastImportedAt = syncedAt;
      if (account.status === 'connected' || account.lastError === account.syncBlockedReason) {
        account.lastError = '';
      }
      delete account.syncBlockedReason;
      delete account.syncBlockedAt;
      account.updatedAt = syncedAt;
      return undefined;
    });
  }

  // CQA answered that the channel is off since `offSince`: messages sent from
  // then on never go to CQA, older ones wait until it is on again. The messages
  // stay stored, so a history replay does not bring them back as new. `seen` was
  // read before CQA was asked, because a message that arrives after the answer
  // may belong to a channel that has just been switched on.
  async skipImportsSince(seen: GatewayAccountRecord, offSince: string): Promise<number> {
    const sentWhileOff = (message: GatewayMessageRecord) => !message.syncedAt && message.sentAt >= offSince;
    const skips = Object.entries(seen.threads).flatMap(([threadKey, conv]) => {
      if (!conv.pending) return [];
      const recallPrefix = `recall:${conv.externalId}:`;
      const ids = conv.messageOrder.filter((id) => {
        if (!sentWhileOff(conv.messages[id])) return false;
        // CQA must still learn that a message sent before the switch-off was recalled.
        const recalled = id.startsWith(recallPrefix) ? conv.messages[id.slice(recallPrefix.length)] : undefined;
        return !recalled || recalled.importSkipped || sentWhileOff(recalled);
      });
      return ids.length > 0 ? [{ threadKey, ids }] : [];
    });
    if (skips.length === 0) return 0;

    return this.updateState((state) => {
      const account = state.accounts[seen.id];
      if (!account) return 0;
      const skippedAt = nowISO();
      let skipped = 0;
      for (const { threadKey, ids } of skips) {
        const conv = account.threads[threadKey];
        for (const id of ids) {
          const message = conv.messages[id];
          if (message.syncedAt) continue;
          message.syncedAt = skippedAt;
          message.importSkipped = true;
          skipped++;
        }
        conv.pending = conv.messageOrder.some((id) => !conv.messages[id].syncedAt);
      }
      return skipped;
    });
  }

  private async readState(): Promise<GatewayStoreShape> {
    const raw = await fs.readFile(this.filePath, 'utf8');
    const parsed = JSON.parse(raw) as GatewayStoreShape;
    return {
      accounts: parsed.accounts || {},
    };
  }

  private async writeState(state: GatewayStoreShape): Promise<void> {
    const tmp = `${this.filePath}.tmp`;
    await fs.writeFile(tmp, JSON.stringify(state, null, 2));
    await fs.rename(tmp, this.filePath);
  }

  private async updateState<T>(mutate: (state: GatewayStoreShape) => T): Promise<T> {
    let result!: T;
    const nextWrite = this.writeChain.then(async () => {
      const state = await this.readState();
      result = mutate(state);
      await this.writeState(state);
    }).catch((error) => {
      logger.error('store write failed', error);
      throw error;
    });
    this.writeChain = nextWrite.then(() => undefined, () => undefined);
    await nextWrite;
    return result;
  }
}

function syncBatchConversation(
  threadKey: string,
  conv: GatewayConversationRecord,
  messages: GatewayMessageRecord[],
  lastMessageAt: string,
): SyncBatchConversation {
  return {
    threadKey,
    conversation: {
      external_id: conv.externalId,
      thread_type: conv.threadType,
      external_user_id: conv.externalUserId,
      customer_name: conv.customerName,
      last_message_at: lastMessageAt,
      metadata: { ...conv.metadata },
    },
    messages: messages.map((msg) => ({
      external_id: msg.externalId,
      sender_type: msg.senderType,
      sender_name: msg.senderName,
      content: msg.content,
      content_type: msg.contentType,
      attachments: msg.attachments,
      sent_at: msg.sentAt,
      raw_data: { ...msg.rawData, cqa_live_message: !msg.historyOnly },
    })),
  };
}

// CQA shows this time on the conversation, so it must be of a message CQA can have.
function lastImportableMessageAt(conv: GatewayConversationRecord): string {
  const messages = conv.messageOrder.map((id) => conv.messages[id]);
  if (!messages.some((message) => message.importSkipped)) return conv.lastMessageAt;
  return messages.reduce((latest, { importSkipped, sentAt }) => !importSkipped && sentAt > latest ? sentAt : latest, '');
}

function chatbotTurnKey(message: IncomingGatewayMessage): string {
  return [message.threadType, message.threadId, message.senderUid, message.msgId].join(':');
}

function addInternbotMember(turn: GatewayChatbotTurnRecord, message: IncomingGatewayMessage): void {
  const members = turn.internbotTurnMessages!;
  members.push(message);
  members.sort((a, b) => a.timestamp - b.timestamp);
  turn.message = members.at(-1)!;
}

function isImmediateTurnMessage(turn: GatewayChatbotTurnRecord, message: IncomingGatewayMessage): boolean {
  const text = message.content.trim().normalize('NFC').toLowerCase();
  if (/^verify\s/i.test(text)) return true;
  if (turn.turnCollectionMode !== 'chatbot') return false;
  return /^\d+$/.test(text) || Boolean(turn.turnImmediateKeywords?.some((keyword) =>
    keyword.trim().normalize('NFC').toLowerCase() === text));
}

// A message that joins the turn and has it answered now: it asks for a person,
// or calls the bot that waits for staff to go first.
// Where the bot lets staff go first, CQA weighs what they wrote by hand
// (manual_reply_at) once the turn has been waited for: nothing of it is dropped
// here.
export function staffGoFirst(turn: GatewayChatbotTurnRecord): boolean {
  return turn.turnCallNames !== undefined;
}

function endsChatbotCollection(turn: GatewayChatbotTurnRecord, message: IncomingGatewayMessage): boolean {
  return turn.turnCollectionMode === 'chatbot' &&
    (requestsPersonalZaloStaff(message.content) || mentionsName(message.content, turn.turnCallNames));
}

function nextInternbotCollection(turns?: Record<string, GatewayChatbotTurnRecord>): string | null {
  let next: string | null = null;
  for (const turn of Object.values(turns ?? {})) {
    const due = turn.internbotCollectUntil;
    if (turn.status === 'collecting' && due && (!next || due < next)) next = due;
  }
  return next;
}
