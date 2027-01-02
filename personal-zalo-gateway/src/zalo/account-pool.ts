import { createRequire } from 'node:module';
import { createHash, randomUUID } from 'node:crypto';
import { setTimeout as delay } from 'node:timers/promises';
import { personalZaloChatbotConfig, type PersonalZaloChatbotConfig } from '../config.js';
import { logger } from '../logger.js';
import type { GatewayStore } from '../store/file-store.js';
import type {
  GatewayAccountRecord,
  GatewayChatbotReply,
  GatewayChatbotTurnRecord,
  GatewayInternbotReply,
  IncomingGatewayMessage,
  PersonalReconciliationDelivery,
  PersonalReconciliationReplyDelivery,
  SessionData,
  ThreadType,
} from '../types.js';
import {
  acknowledgePersonalZaloChatbotDelivery,
  authorizePersonalZaloChatbotDelivery,
  authorizePersonalZaloGroupAccess,
  authorizePersonalZaloInternbotDelivery,
  authorizePersonalZaloReconciliation,
  authorizePersonalZaloSessionNotice,
  isChatbotEligibleMessage,
  requestPersonalZaloChatbotTurn,
  type ChatbotReplyImage,
  type PersonalZaloChatbotReply,
  type PersonalZaloInternbotReply,
} from '../chatbot/cqa-chatbot-client.js';
import { isOversizedChatbotText } from '../chatbot/internbot-turn.js';
import { FloodDetector, RateLimiter, SelfEchoShield } from '../chatbot/zalo-message-guards.js';
import { customerDebtDeliveryFilenameFromContent, reconciliationDeliveryFilename, reconciliationDeliveryFilenameFromContent, sePayReportImageCaption } from './helpers.js';
import { isAccountOwner, zaloGlobalId } from './global-id.js';
import { attachZaloListener, type ChatbotSelfMessage } from './listener.js';
import {
  cachedRosterThreadName, captureRoster, hasGroupMembership, lookupRosterDisplayName, normalizeRosterDisplayName, probeRoster,
  pushFriendAdded as pushFriendAddedObservation, pushGroupJoined as pushGroupJoinedObservation,
  pushRosterDisplayName, pushRosterSnapshot,
  type RosterSnapshot,
} from './roster.js';
import {
  membershipReadBudgetMs,
  readDeliveryRoster,
  readGroupMemberships,
  readGlobalIds,
  readMemberNames,
  readMemberProfiles,
  staleGroupMemberships,
  type DeliveryRoster,
  type GroupMembership,
  type RosterBlock,
  type GroupMembershipMember,
  type GroupMembershipSnapshot,
} from './group-memberships.js';
import { findContacts, groupContacts, readAccountContacts, type ContactQuery, type ContactSnapshot } from './contacts.js';

const require = createRequire(import.meta.url);
// eslint-disable-next-line @typescript-eslint/no-require-imports
const { Zalo, ZaloApiError } = require('zca-js') as {
  Zalo: new (opts: { logging: boolean; selfListen?: boolean }) => any;
  ZaloApiError: new (message: string, code?: number) => Error & { code: number | null };
};
const outboundMessageId = /^\d{1,128}$/;
const retryableCloseCodes = new Set([1001, 1006, 1011, 1012, 1013]);
const profileRefreshIntervalMs = 5 * 60_000;
const maxRosterDeltasInFlight = 100;
const maxRosterNameLookups = 32;
const rosterNameRateLimitCooldownMs = 60_000;
const maxRosterNameLookupAgeMs = 110_000;
const internbotContinuationIdleMs = 210_000;
const groupMembershipCacheMs = 5 * 60_000;
const groupMembershipStaleMs = 30 * 60_000;
const maxGroupMembershipCacheEntries = 100;
const contactCacheMs = 5 * 60_000;
// Partial results and the Refresh button may ask Zalo again, but not in a burst.
const contactRetryMs = 30_000;
const maxContactCacheEntries = 20;
// Names and photos change rarely, and every read counts against the account.
const profileCacheMs = 6 * 60 * 60_000;
const maxProfileCacheEntries = 5_000;

type RosterAccountBinding = Pick<GatewayAccountRecord, 'id' | 'accountExternalId' | 'tenantId' | 'channelId' | 'importSecret'>;

type ContactRead = { startedAt: number; complete: boolean; snapshot: Promise<ContactSnapshot> };

type RosterDelta = {
  kind: 'friend-added';
  threadId: string;
  observedAt: string;
} | {
  kind: 'group-joined';
  threadId: string;
  displayName?: string;
  observedAt: string;
};

type ZaloProfile = {
  avatar?: string;
  globalId?: string;
  zaloName?: string;
  zalo_name?: string;
  displayName?: string;
  display_name?: string;
};

// The account a message goes out from, and the workspace's bots by channel.
interface BotScope {
  tenantId: string;
  channelId: string;
  botChannels?: Map<string, string>;
}

interface ZaloInstance {
  generation: number;
  zalo: any;
  api: any;
  status: 'connected' | 'disconnected' | 'qr_pending' | 'connecting';
  listenerClosed?: boolean;
  listenerOpened?: boolean;
  profileRefreshTimer?: ReturnType<typeof setTimeout>;
  chatbot?: ChatbotSession;
  rosterGroupNames?: Map<string, string>;
  rosterGroupGlobalIds?: Map<string, string>;
  // Global ID of the people this account has met, by the ID it sees them under.
  globalIds?: Map<string, string>;
  rosterNameCooldownUntil?: number;
}

export interface PoolHealthSnapshot {
  shuttingDown: boolean;
  totalAccounts: number;
  connectedAccounts: number;
  connectingAccounts: number;
  disconnectedAccounts: number;
  qrPendingAccounts: number;
  scheduledReconnects: number;
  activeChatbotTurns: number;
  queuedChatbotTurns: number;
  unknownChatbotTurns: number;
  failedChatbotTurns: number;
}

interface ActiveChatbotThread {
  cancelled: boolean;
  manuallyAnswered?: boolean;
  reconciliationFilename?: string;
  mode?: 'chatbot' | 'internbot';
  threadId: string;
  threadType: IncomingGatewayMessage['threadType'];
  pendingEcho?: {
    matches: (message: ChatbotSelfMessage) => boolean;
    candidates: Set<string>;
  };
}

interface ChatbotSession {
  threads: Map<string, ActiveChatbotThread>;
  tasks: Set<Promise<void>>;
  drainPromise?: Promise<void>;
  rescanRequested?: boolean;
  wakeDrain?: () => void;
  waiters: Map<string, { promise: Promise<void>; resolve: () => void }>;
  collectionTimer?: ReturnType<typeof setTimeout>;
  collectionWakeAt?: number;
  internbotRetryTimer?: ReturnType<typeof setTimeout>;
  internbotRetryAt?: number;
  guards: AccountChatbotGuards;
  internalWorkEchoes?: Map<string, { matches: (message: ChatbotSelfMessage) => boolean; candidates: ChatbotSelfMessage[] }>;
}

interface AccountChatbotGuards {
  ownId: string;
  rateLimiter: RateLimiter;
  echoShield: SelfEchoShield;
  directEchoIds: SelfEchoShield;
  floodDetector: FloodDetector;
  // Session-close notices sent outside a turn, matched by text in 1:1 chats.
  noticeEchoes: SelfEchoShield;
  // When staff last typed in a chat by hand, by chatbotThreadKey(type, id).
  manualRepliesAt: Map<string, number>;
  // Files sent by scheduled jobs, matched by file name, so their echo is
  // not read as staff typing by hand.
  fileEchoes?: SelfEchoShield;
}

export type SessionNoticeOutcome =
  'sent' | 'skipped_busy' | 'skipped_manual' | 'skipped_access' | 'check_unavailable' | 'unavailable';
export interface InternalWorkMedia {
  filename: string;
  data: Buffer;
  width?: number;
  height?: number;
}

export interface InternalWorkDelivery {
  group?: { mentionId: string; memberIds: string[]; botChannels?: Map<string, string> };
  tenantId: string;
  channelId: string;
  accountExternalId: string;
  recipientId: string;
  deliveryId: string;
  digest: string;
  expiresAt: number;
  text: string;
  media?: InternalWorkMedia;
}

type InternalWorkDeliveryOutcome =
  | { status: 'sent'; messageId: string }
  | { status: 'in_progress' | 'unknown' | 'unavailable' | 'binding_mismatch' | 'delivery_conflict' };

export interface StaffReplyDelivery {
  tenantId: string;
  channelId: string;
  accountExternalId: string;
  threadType: ThreadType;
  threadId: string;
  deliveryId: string;
  digest: string;
  expiresAt: number;
  text: string;
  media?: InternalWorkMedia;
}

// rejected: Zalo said no, so nothing arrived and asking again will not help.
// unavailable: nothing was sent, the same delivery can be tried again.
export type StaffReplyOutcome =
  | { status: 'sent'; messageId: string }
  | { status: 'in_progress' | 'unknown' | 'unavailable' | 'rejected' | 'binding_mismatch' | 'delivery_conflict' };

type ReconciliationDeliveryOutcome = { status: 'sent'; messageId: string } | { status: 'unknown' | 'unavailable' };
export type ScheduledFileOutcome =
  | 'sent'
  | 'in_progress'
  | 'binding_mismatch'
  | 'unavailable'
  | 'group_absent'
  | 'roster_unavailable'
  | 'delivery_conflict'
  | 'unknown';

export interface ScheduledFileDelivery {
  tenantId: string;
  channelId: string;
  accountExternalId: string;
  threadType: ThreadType;
  threadId: string;
  deliveryId: string;
  digest: string;
  filename: string;
  file: Buffer;
  fileType: 'pdf' | 'xlsx';
  message: string;
}

export type InternbotOrderDraftOutcome =
  | 'sent'
  | 'in_progress'
  | 'binding_mismatch'
  | 'unavailable'
  | 'group_absent'
  | 'roster_unavailable'
  | 'delivery_conflict'
  | 'unknown'
  | GroupUnverified
  | RosterBlocked;

// A staff notice held back: these live members are neither the staff the
// backend listed nor one of the tenant's connected bots.
export interface GroupUnverified {
  outcome: 'group_unverified';
  members: GroupMembershipMember[];
}

// A staff notice held back: who is in the group cannot be checked.
export interface RosterBlocked {
  outcome: 'roster_blocked';
  reason: RosterBlock;
}

const manualReplyMemoryMs = 2 * 24 * 60 * 60_000;

function noteManualActivity(guards: AccountChatbotGuards, threadKey: string, now = Date.now()): void {
  if (guards.manualRepliesAt.size > 5_000) {
    for (const [key, at] of guards.manualRepliesAt) {
      if (now - at > manualReplyMemoryMs) guards.manualRepliesAt.delete(key);
    }
  }
  guards.manualRepliesAt.set(threadKey, now);
}

type ChatbotOutboundMessage = string | {
  msg: '' | typeof sePayReportImageCaption;
  attachments: [{
    data: Buffer;
    filename: ChatbotReplyImage['filename'];
    metadata: { totalSize: number; width: number; height: number };
  }];
};

interface ZaloSendReceipt {
  message: { msgId: string | number } | null;
  attachment: { msgId: string | number }[];
}

function cancelChatbotTurn(active: ActiveChatbotThread): void {
  active.cancelled = true;
}

function noteManualReply(active: ActiveChatbotThread): void {
  active.manuallyAnswered = true;
  if (active.mode === 'chatbot') cancelChatbotTurn(active);
}

type ChatbotSendOutcome = 'sent' | 'cancelled' | 'deferred' | 'unknown' | 'failed' | 'refresh' | 'busy';

export class ZaloAccountPool {
  private readonly orderDraftAttemptOwner = randomUUID();
  private readonly instances = new Map<string, ZaloInstance>();
  private readonly disconnectHistory = new Map<string, number[]>();
  private readonly chatbotGuards = new Map<string, AccountChatbotGuards>();
  // For accounts without the chatbot; the others share its limiter.
  private readonly staffReplyLimiters = new Map<string, RateLimiter>();
  private readonly reconnectTimers = new Map<string, ReturnType<typeof setTimeout>>();
  private readonly pendingOperations = new Set<Promise<unknown>>();
  private readonly connectionGenerations = new Map<string, number>();
  private readonly connectionAttempts = new Map<string, { kind: 'qr' | 'reconnect'; promise: Promise<void> }>();
  private readonly rosterTimers = new Map<string, ReturnType<typeof setTimeout>>();
  private readonly rosterIntervals = new Map<string, ReturnType<typeof setInterval>>();
  private readonly rosterRunning = new Set<string>();
  private readonly rosterRequested = new Set<string>();
  private readonly rosterDeltasInFlight = new Set<string>();
  private readonly rosterNameLookups = new Set<string>();
  private readonly rosterNameQueues = new Map<string, Promise<void>>();
  private readonly groupMembershipCache = new Map<string, {
    capturedAt: number;
    group: GroupMembership;
  }>();
  private readonly groupMembershipReads = new Map<string, Promise<GroupMembershipSnapshot>>();
  private readonly contactReads = new Map<string, ContactRead>();
  private readonly profileCache = new Map<string, { freshUntil: number; profile?: GroupMembershipMember }>();
  private readonly profileReads = new Map<string, Promise<void>>();
  private shuttingDown = false;

  constructor(private readonly store: GatewayStore) {}

  async captureRoster(accountId: string): Promise<RosterSnapshot> {
    const instance = this.instances.get(accountId);
    const account = await this.store.getAccount(accountId);
    const ownId = account?.zaloUid || '';
    if (!instance || !instance.api || !this.canSendChatbotReply(accountId, instance) ||
        !this.chatbotAccountMatches(account, ownId)) {
      throw new Error('account_not_connected');
    }
    const snapshot = await captureRoster(
      instance.api, account, instance.rosterGroupNames ??= new Map(), instance.rosterGroupGlobalIds ??= new Map(),
    );
    const current = await this.store.getAccount(accountId);
    if (!this.canSendChatbotReply(accountId, instance) || !this.chatbotAccountMatches(current, ownId) ||
        current.tenantId !== account.tenantId || current.channelId !== account.channelId ||
        current.importSecret !== account.importSecret) {
      throw new Error('account_connection_changed');
    }
    return snapshot;
  }

  async getGroupMemberships(accountId: string, groupIDs: string[], details: boolean, members = false): Promise<GroupMembershipSnapshot> {
    const account = await this.store.getAccount(accountId);
    if (!account) throw new Error('account_not_found');
    const ownId = account.zaloUid || '';
    const binding = JSON.stringify([account.id, account.tenantId, account.channelId, account.accountExternalId, ownId, account.importSecret]);
    const now = Date.now();
    const cached = groupIDs.flatMap((id) => {
      const entry = this.groupMembershipCache.get(`${binding}:${id}`);
      return entry ? [entry] : [];
    });
    const stale = {
      account_external_id: ownId,
      groups: cached.filter((entry) => entry.group.total !== null && now - entry.capturedAt <= groupMembershipStaleMs).map((entry) => entry.group),
    };
    const instance = this.instances.get(accountId);
    if (this.shuttingDown || !instance || !instance.api || !this.canSendChatbotReply(accountId, instance) ||
        !this.chatbotAccountMatches(account, ownId)) {
      if (stale.groups.length) return staleGroupMemberships(stale);
      throw new Error('account_not_connected');
    }
    if (!details && !members && cached.length === groupIDs.length && cached.every((entry) => now - entry.capturedAt <= groupMembershipCacheMs)) {
      return { account_external_id: ownId, groups: cached.map((entry) => entry.group) };
    }
    const readKey = `${binding}:${instance.generation}:${details}:${members}:${[...groupIDs].sort().join(',')}`;
    const inFlight = this.groupMembershipReads.get(readKey);
    if (inFlight) return inFlight;

    const read = readGroupMemberships(instance.api, ownId, groupIDs, details, members)
      .catch((error: unknown) => {
        if (stale.groups.length) return staleGroupMemberships(stale);
        throw error;
      })
      .then(async (snapshot) => {
        const current = await this.store.getAccount(accountId);
        if (this.shuttingDown || !this.canSendChatbotReply(accountId, instance) || !this.chatbotAccountMatches(current, ownId) ||
            current.tenantId !== account.tenantId || current.channelId !== account.channelId ||
            current.importSecret !== account.importSecret) {
          throw new Error('account_connection_changed');
        }
        for (const group of snapshot.groups) {
          if (group.status !== 'stale') this.cacheGroupMembership(binding, group);
        }
        return snapshot;
      })
      .finally(() => { this.groupMembershipReads.delete(readKey); });
    this.groupMembershipReads.set(readKey, read);
    return read;
  }

  private cacheGroupMembership(binding: string, { members: _members, ...group }: GroupMembership): void {
    const key = `${binding}:${group.group_id}`;
    const capturedAt = Date.parse(group.captured_at);
    if ((this.groupMembershipCache.get(key)?.capturedAt ?? 0) > capturedAt) return;
    this.groupMembershipCache.delete(key);
    if (this.groupMembershipCache.size >= maxGroupMembershipCacheEntries) {
      this.groupMembershipCache.delete(this.groupMembershipCache.keys().next().value ?? '');
    }
    this.groupMembershipCache.set(key, { capturedAt, group });
  }

  // The name and photo of people the caller already knows by Zalo ID. Whoever
  // Zalo does not describe is left out.
  async getProfiles(accountId: string, ids: string[]): Promise<{ account_external_id: string; profiles: GroupMembershipMember[] }> {
    const account = await this.store.getAccount(accountId);
    const instance = this.instances.get(accountId);
    const ownId = account?.zaloUid || '';
    if (this.shuttingDown || !instance || !instance.api || !this.canSendChatbotReply(accountId, instance) ||
        !this.chatbotAccountMatches(account, ownId)) {
      throw new Error('account_not_connected');
    }
    const binding = JSON.stringify([account.id, account.tenantId, account.channelId, ownId]);
    const wanted = ids.filter((id) => (this.profileCache.get(`${binding}:${id}`)?.freshUntil ?? 0) <= Date.now());
    if (wanted.length > 0) {
      const readKey = `${binding}:${instance.generation}:${[...wanted].sort().join(',')}`;
      let read = this.profileReads.get(readKey);
      if (!read) {
        read = readMemberProfiles(instance.api, wanted).then(({ complete, profiles }) => {
          for (const id of wanted) this.cacheProfile(`${binding}:${id}`, profiles.get(id), complete);
        }).finally(() => { this.profileReads.delete(readKey); });
        this.profileReads.set(readKey, read);
      }
      await read;
    }
    return {
      account_external_id: ownId,
      profiles: ids.flatMap((id) => this.profileCache.get(`${binding}:${id}`)?.profile ?? []),
    };
  }

  // Someone Zalo did not describe is asked for again soon, but not on every
  // page load. An outage keeps the profile read before it.
  private cacheProfile(key: string, profile: GroupMembershipMember | undefined, complete: boolean): void {
    const known = profile ?? (complete ? undefined : this.profileCache.get(key)?.profile);
    this.profileCache.delete(key);
    if (this.profileCache.size >= maxProfileCacheEntries) {
      this.profileCache.delete(this.profileCache.keys().next().value ?? '');
    }
    this.profileCache.set(key, { freshUntil: Date.now() + (profile ? profileCacheMs : contactRetryMs), profile: known });
  }

  // The people an admin can link to a profile: everyone the account knows, or
  // the members of one of its groups.
  async getContacts(accountId: string, query: ContactQuery & { groupId?: string; refresh?: boolean }): Promise<ContactSnapshot & { total: number }> {
    const account = await this.store.getAccount(accountId);
    const instance = this.instances.get(accountId);
    const ownId = account?.zaloUid || '';
    if (this.shuttingDown || !instance || !instance.api || !this.canSendChatbotReply(accountId, instance) ||
        !this.chatbotAccountMatches(account, ownId)) {
      throw new Error('account_not_connected');
    }
    const key = JSON.stringify([account.id, account.tenantId, account.channelId, ownId, instance.generation, query.groupId ?? '']);
    let read = this.contactReads.get(key);
    const age = Date.now() - (read?.startedAt ?? 0);
    if (!read || age > contactCacheMs || (age > contactRetryMs && (query.refresh || !read.complete))) {
      const next: ContactRead = {
        startedAt: Date.now(),
        complete: false,
        snapshot: query.groupId
          ? this.getGroupMemberships(accountId, [query.groupId], true).then(groupContacts)
          : readAccountContacts(instance.api, ownId),
      };
      // A failed read stays here until the retry delay is over, so typing in the
      // search box cannot turn a Zalo outage into a stream of requests.
      next.snapshot.then(({ sources }) => {
        next.complete = Object.values(sources).every((status) => status === 'ready');
      }, () => {});
      this.contactReads.delete(key);
      if (this.contactReads.size >= maxContactCacheEntries) this.contactReads.delete(this.contactReads.keys().next().value ?? '');
      this.contactReads.set(key, next);
      read = next;
    }
    const snapshot = await read.snapshot;
    const current = await this.store.getAccount(accountId);
    if (!this.canSendChatbotReply(accountId, instance) || !this.chatbotAccountMatches(current, ownId) ||
        current.tenantId !== account.tenantId || current.channelId !== account.channelId) {
      throw new Error('account_connection_changed');
    }
    return findContacts(snapshot, query);
  }

  async bootstrapReconnects(): Promise<void> {
    const accounts = await this.store.listAccounts();
    for (const account of accounts) {
      if (!account.sessionData?.imei) continue;
      await this.reconnect(account.id, account.sessionData);
    }
  }

  loginQR(accountId: string): Promise<void> {
    return this.startConnection(accountId, 'qr', (generation) => this.loginQRInternal(accountId, generation));
  }

  private async loginQRInternal(accountId: string, generation: number): Promise<void> {
    const account = await this.store.getAccount(accountId);
    if (!account) {
      throw new Error(`account_not_found:${accountId}`);
    }
    if (!this.isCurrentGeneration(accountId, generation)) return;

    const zalo = new Zalo({ logging: false, selfListen: true });
    const instance: ZaloInstance = { generation, zalo, api: null, status: 'qr_pending' };
    this.replaceInstance(accountId, instance);
    await this.store.setAccountRuntime(accountId, {
      status: 'qr_pending',
      qrImage: '',
      qrGeneratedAt: new Date().toISOString(),
      lastError: '',
    });

    let terminalQRReason = '';
    try {
      const api = await zalo.loginQR({}, async (event: any) => {
        if (this.instances.get(accountId) !== instance || this.shuttingDown) return;
        switch (event.type) {
          case 0:
            await this.store.setAccountRuntime(accountId, {
              status: 'qr_pending',
              qrImage: event.data?.image || '',
              qrGeneratedAt: new Date().toISOString(),
            });
            break;
          case 1:
          case 3:
            terminalQRReason = event.type === 1 ? 'qr_expired' : 'qr_declined';
            await this.store.setAccountRuntime(accountId, {
              status: 'qr_pending',
              qrImage: '',
              sessionData: undefined,
              lastError: terminalQRReason,
            });
            event.actions?.abort?.();
            break;
          case 2:
            await this.store.setAccountRuntime(accountId, {
              displayName: event.data?.display_name || account.displayName,
            });
            break;
          case 4:
            await this.store.setAccountRuntime(accountId, {
              sessionData: {
                cookie: event.data?.cookie,
                imei: event.data?.imei,
                userAgent: event.data?.userAgent,
              },
            });
            break;
        }
      });
      await this.completeLogin(accountId, instance, api);
    } catch (error) {
      if (this.instances.get(accountId) !== instance || this.shuttingDown) return;
      if (String(error).includes('account_identity_mismatch')) return;
      if (terminalQRReason) return;
      instance.status = 'disconnected';
      await this.store.setAccountRuntime(accountId, {
        status: 'disconnected',
        lastError: String(error),
      });
      throw error;
    }
  }

  reconnect(accountId: string, credentials: SessionData): Promise<void> {
    return this.startConnection(accountId, 'reconnect', (generation) =>
      this.reconnectInternal(accountId, credentials, generation));
  }

  private async reconnectInternal(accountId: string, credentials: SessionData, generation: number): Promise<void> {
    const zalo = new Zalo({ logging: false, selfListen: true });
    const instance: ZaloInstance = { generation, zalo, api: null, status: 'connecting' };
    this.replaceInstance(accountId, instance);
    await this.store.setAccountRuntime(accountId, {
      status: 'connecting',
      lastError: '',
    });

    try {
      const api = await zalo.login({
        cookie: credentials.cookie,
        imei: credentials.imei,
        userAgent: credentials.userAgent,
      });
      await this.completeLogin(accountId, instance, api);
    } catch (error) {
      if (this.instances.get(accountId) !== instance || this.shuttingDown) return;
      if (String(error).includes('account_identity_mismatch')) return;
      instance.status = 'qr_pending';
      await this.store.setAccountRuntime(accountId, {
        status: 'qr_pending',
        sessionData: undefined,
        lastError: String(error),
      });
      logger.warn(`[zalo:${accountId}] reconnect failed`, error);
    }
  }

  disconnect(accountId: string): void {
    this.clearRosterRefresh(accountId);
    const instance = this.instances.get(accountId);
    this.connectionGenerations.set(accountId, (this.connectionGenerations.get(accountId) ?? 0) + 1);
    this.connectionAttempts.delete(accountId);
    this.instances.delete(accountId);
    this.clearReconnectTimer(accountId);
    this.stopInstance(accountId, instance);
    this.chatbotGuards.delete(accountId);
  }

  private async completeLogin(accountId: string, instance: ZaloInstance, api: any): Promise<void> {
    if (this.instances.get(accountId) !== instance || this.shuttingDown) return;

    instance.api = api;
    instance.status = 'connected';

    const ownId = String(await api.getOwnId());
    if (this.instances.get(accountId) !== instance || this.shuttingDown) return;
    const boundAccount = await this.store.getAccount(accountId);
    const boundZaloId = boundAccount?.accountExternalId || boundAccount?.zaloUid || '';
    if (!boundAccount || (boundZaloId && boundZaloId !== ownId)) {
      instance.status = 'qr_pending';
      try {
        api.listener?.stop?.();
      } catch (error) {
        logger.warn(`[zalo:${accountId}] mismatched listener stop failed`, error);
      }
      if (boundAccount) {
        await this.store.setAccountRuntime(accountId, {
          status: 'qr_pending',
          qrImage: '',
          sessionData: undefined,
          lastError: 'account_identity_mismatch',
        });
      }
      throw new Error('account_identity_mismatch');
    }
    let displayName = '';
    let avatarUrl = boundAccount.avatarUrl;
    let globalId = boundAccount.zaloGlobalId;
    try {
      const profile = await getOwnProfile(api, ownId);
      displayName =
        profile?.zaloName ||
        profile?.zalo_name ||
        profile?.displayName ||
        profile?.display_name ||
        '';
      if (typeof profile?.avatar === 'string') avatarUrl = profile.avatar.trim();
      globalId = zaloGlobalId(profile) || globalId;
    } catch (error) {
      logger.warn(`[zalo:${accountId}] getOwnProfile failed`, error);
    }

    if (this.instances.get(accountId) !== instance) return;
    const saved = await this.store.setAccountRuntime(accountId, {
      status: 'connected',
      zaloUid: ownId,
      accountExternalId: ownId,
      displayName,
      avatarUrl,
      zaloGlobalId: globalId,
      qrImage: '',
      lastError: '',
    });

    if (!saved || this.instances.get(accountId) !== instance) return;

    if (personalZaloChatbotConfig()) {
      const previous = this.chatbotGuards.get(accountId);
      const sameZaloAccount = [...this.chatbotGuards.values()].find((guards) => guards.ownId === ownId);
      const guards = previous?.ownId === ownId ? previous : {
        ownId,
        rateLimiter: sameZaloAccount?.rateLimiter ?? new RateLimiter(),
        echoShield: new SelfEchoShield(),
        directEchoIds: new SelfEchoShield(),
        floodDetector: new FloodDetector(),
        noticeEchoes: new SelfEchoShield(),
        manualRepliesAt: new Map(),
        fileEchoes: new SelfEchoShield(),
      };
      this.chatbotGuards.set(accountId, guards);
      instance.chatbot = { threads: new Map(), tasks: new Set(), waiters: new Map(), guards };
    }
    const chatbot = instance.chatbot;
    if (chatbot) await this.store.recoverChatbotTurns(accountId);
    attachZaloListener({
      accountId,
      ownId,
      api,
      store: this.store,
      globalIds: instance.globalIds ??= new Map(),
      isCurrent: () => !this.shuttingDown && this.instances.get(accountId) === instance && !instance.listenerClosed,
      onConnected: () => {
        instance.listenerClosed = false;
        instance.listenerOpened = true;
        this.scheduleProfileRefresh(accountId, ownId, instance);
        if (chatbot) this.requestRosterRefresh(accountId, instance, true);
      },
      onDisconnected: (id, code) => {
        instance.listenerClosed = true;
        clearTimeout(instance.profileRefreshTimer);
        if (this.instances.get(id) !== instance) return Promise.resolve();
        return this.handleDisconnect(id, instance, code);
      },
      onLiveMessage: instance.chatbot
        ? (message) => this.trackOperation(this.handleLiveMessage(accountId, ownId, instance, message))
        : undefined,
      onSelfMessage: chatbot
        ? (threadId, threadType, message) => {
            if (this.shuttingDown || this.instances.get(accountId) !== instance) return Promise.resolve();
            return this.handleSelfMessage(accountId, chatbot, threadId, threadType, message);
          }
        : undefined,
      onFriendAdded: chatbot
        ? (threadId, observedAt) => this.requestRosterDelta(accountId, ownId, instance, {
            kind: 'friend-added', threadId, observedAt,
          })
        : undefined,
      onGroupJoined: chatbot
        ? (groupId, displayName, observedAt) =>
            this.requestRosterDelta(accountId, ownId, instance, {
              kind: 'group-joined', threadId: groupId, displayName, observedAt,
            })
        : undefined,
      onRosterEvent: chatbot ? () => this.requestRosterRefresh(accountId, instance) : undefined,
    });
    if (chatbot) {
      const interval = setInterval(() => this.requestRosterRefresh(accountId, instance), 5 * 60_000);
      interval.unref();
      this.rosterIntervals.set(accountId, interval);
      void this.trackOperation(this.drainChatbotQueue(accountId, ownId, instance))
        .catch((error) => logger.error(`[zalo:${accountId}] chatbot recovery drain failed`, error));
    }
  }

  private scheduleProfileRefresh(accountId: string, ownId: string, instance: ZaloInstance): void {
    if (instance.profileRefreshTimer || this.shuttingDown || !this.canSendChatbotReply(accountId, instance)) return;
    instance.profileRefreshTimer = setTimeout(() => {
      const refresh = this.refreshProfile(accountId, ownId, instance).finally(() => {
        instance.profileRefreshTimer = undefined;
        this.scheduleProfileRefresh(accountId, ownId, instance);
      });
      void this.trackOperation(refresh);
    }, profileRefreshIntervalMs);
    instance.profileRefreshTimer.unref();
  }

  private async refreshProfile(accountId: string, ownId: string, instance: ZaloInstance): Promise<void> {
    if (this.shuttingDown || !this.canSendChatbotReply(accountId, instance)) return;
    try {
      const profile = await getOwnProfile(instance.api, ownId);
      const account = await this.store.getAccount(accountId);
      if (this.shuttingDown || !this.canSendChatbotReply(accountId, instance) ||
          !this.chatbotAccountMatches(account, ownId)) return;
      const avatarUrl = typeof profile?.avatar === 'string' ? profile.avatar.trim() : account.avatarUrl;
      const globalId = zaloGlobalId(profile) || account.zaloGlobalId;
      if ((account.avatarUrl ?? '') === (avatarUrl ?? '') && account.zaloGlobalId === globalId) return;
      await this.store.setAccountProfile(accountId, ownId, { avatarUrl, zaloGlobalId: globalId });
    } catch (error) {
      logger.warn(`[zalo:${accountId}] profile refresh failed`, error);
    }
  }

  private async handleSelfMessage(
    accountId: string,
    chatbot: ChatbotSession,
    threadId: string,
    threadType: IncomingGatewayMessage['threadType'],
    message: ChatbotSelfMessage,
  ): Promise<void> {
    const threadKey = chatbotThreadKey(threadType, threadId);
    if (chatbot.guards.directEchoIds.isEcho(threadKey, message.id)) return;
    const workEcho = chatbot.internalWorkEchoes?.get(threadKey);
    if (workEcho?.matches(message) && outboundMessageId.test(message.id) && workEcho.candidates.length < 8) {
      workEcho.candidates.push(message);
      return;
    }
    if (message.contentType === 'file' && message.text.length <= 4_096 && chatbot.guards.fileEchoes) {
      try {
        const content: unknown = JSON.parse(message.text);
        const filename = reconciliationDeliveryFilenameFromContent(content) ?? customerDebtDeliveryFilenameFromContent(content);
        if (filename && chatbot.guards.fileEchoes.isEcho(threadKey, filename)) return;
      } catch {
        // Not a file event we sent; continue with the checks below.
      }
    }
    if (message.contentType === 'file' && message.text.length <= 4_096) {
      const pending = [...chatbot.threads.values()].filter((active) =>
        active.threadType === threadType && active.threadId === threadId && active.reconciliationFilename);
      if (pending.length > 0) {
        try {
          const filename = reconciliationDeliveryFilenameFromContent(JSON.parse(message.text));
          if (filename && pending.some((active) => filename === active.reconciliationFilename)) return;
        } catch {
          // Unrecognized file events continue through normal manual-reply detection.
        }
      }
    }
    if (threadType === 'group') {
      if (chatbot.guards.echoShield.isEcho(threadKey, message.text)) return;
      const activityAt = Date.now();
      noteManualActivity(chatbot.guards, threadKey, activityAt);
      for (const active of chatbot.threads.values()) {
        if (active.threadType === 'group' && active.threadId === threadId) noteManualReply(active);
      }
      await this.store.noteManualChatbotReply(accountId, threadType, threadId, activityAt);
      return;
    }

    const active = chatbot.threads.get(threadKey);

    // The socket can receive the echo before sendMessage returns its receipt.
    const pending = active?.pendingEcho;
    if (active && pending?.matches(message) && outboundMessageId.test(message.id) && pending.candidates.size < 8) {
      pending.candidates.add(message.id);
      return;
    }
    // A notice of ours can echo before sendMessage returns its id.
    const notice = message.contentType === 'image' ? message.description ?? '' : message.contentType === 'text' ? message.text : '';
    if (!active && notice && chatbot.guards.noticeEchoes.isEcho(threadKey, notice)) return;
    const activityAt = Date.now();
    noteManualActivity(chatbot.guards, threadKey, activityAt);
    if (active) noteManualReply(active);
    await this.store.noteManualChatbotReply(accountId, threadType, threadId, activityAt);
  }

  private async handleLiveMessage(
    accountId: string,
    ownId: string,
    instance: ZaloInstance,
    message: IncomingGatewayMessage,
  ): Promise<void> {
    const chatbot = instance.chatbot;
    if (!chatbot || !this.canSendChatbotReply(accountId, instance) ||
        message.senderUid === ownId || message.threadId === ownId || !isChatbotEligibleMessage(message)) {
      await this.store.discardChatbotTurn(accountId, message);
      return;
    }
    const threadKey = chatbotThreadKey(message.threadType, message.threadId, message.senderUid);
    const existing = chatbot.threads.get(threadKey);
    // A text that is too long never counted: whoever sends one is not muted for it.
    const { floodDetector } = chatbot.guards;
    if (isOversizedChatbotText(message) ? floodDetector.isMuted(message.senderUid) : floodDetector.isFlooding(message.senderUid)) {
      if (existing) cancelChatbotTurn(existing);
      await this.store.cancelChatbotTurns(accountId, message.threadType, message.threadId, message.senderUid);
      return;
    }
    if (chatbot.guards.echoShield.isEcho(chatbotThreadKey(message.threadType, message.threadId), message.content)) {
      await this.store.discardChatbotTurn(accountId, message);
      return;
    }
    const activeOfType = [...chatbot.threads.values()].filter((active) => active.threadType === message.threadType).length;
    const canStartImmediately = !existing && activeOfType < 3;
    const groupTurn = await this.store.queueGroupChatbotTurn(accountId, message, internbotContinuationIdleMs);
    const messageId = groupTurn?.turnKey;
    if (!messageId) return;
    let waiter: { promise: Promise<void>; resolve: () => void } | undefined;
    if (canStartImmediately && !groupTurn?.collecting) {
      let resolve!: () => void;
      const promise = new Promise<void>((done) => { resolve = done; });
      waiter = { promise, resolve };
      chatbot.waiters.set(threadKey, waiter);
    }
    chatbot.rescanRequested = true;
    chatbot.wakeDrain?.();
    void this.trackOperation(this.drainChatbotQueue(accountId, ownId, instance));
    await waiter?.promise;
  }

  private async drainChatbotQueue(accountId: string, ownId: string, instance: ZaloInstance): Promise<void> {
    const chatbot = instance.chatbot;
    if (!chatbot) return;
    if (chatbot.drainPromise) return chatbot.drainPromise;

    const drain = async () => {
      const attemptedReceipts = new Set<string>();
      while (this.canSendChatbotReply(accountId, instance)) {
        chatbot.rescanRequested = false;
        const nextCollection = await this.store.releaseDueInternbotTurns(accountId);
        this.scheduleInternbotCollection(accountId, ownId, instance, nextCollection);
        const turns = await this.store.listChatbotTurns(accountId);
        for (const [messageId, turn] of turns) {
          const receipt = turn.status === 'internbot_receipt';
          if (!isQueuedChatbotTurn(turn) && (!receipt || attemptedReceipts.has(messageId))) continue;
          if (turn.status === 'internbot_ready' && (turn.internbotDeliveryRetryAt ?? 0) > Date.now()) {
            this.retryInternbotDelivery(accountId, ownId, instance, turn.internbotDeliveryRetryAt!);
            continue;
          }
          const message = turn.message;
          const threadKey = chatbotThreadKey(message.threadType, message.threadId, message.senderUid);
          if (chatbot.threads.has(threadKey)) continue;
          const activeOfType = [...chatbot.threads.values()].filter((active) => active.threadType === message.threadType).length;
          if (activeOfType >= 3) continue;
          if (receipt) attemptedReceipts.add(messageId);
          const active: ActiveChatbotThread = {
            cancelled: false, threadId: message.threadId, threadType: message.threadType,
            manuallyAnswered: turn.manuallyAnswered,
            mode: turn.status === 'ready' ? 'chatbot' : turn.status === 'internbot_ready' ? 'internbot' : undefined,
          };
          chatbot.threads.set(threadKey, active);
          const task = this.processChatbotTurn(accountId, ownId, instance, active, messageId, turn)
            .catch((error) => logger.error(`[zalo:${accountId}] durable chatbot turn failed`, error))
            .finally(async () => {
              chatbot.threads.delete(threadKey);
              const remaining = await this.store.listChatbotTurns(accountId);
              const threadPending = remaining.some(([, queued]) =>
                isQueuedChatbotTurn(queued) &&
                chatbotThreadKey(queued.message.threadType, queued.message.threadId, queued.message.senderUid) === threadKey);
              if (!threadPending) {
                chatbot.waiters.get(threadKey)?.resolve();
                chatbot.waiters.delete(threadKey);
              }
              chatbot.tasks.delete(task);
            });
          chatbot.tasks.add(task);
        }
        if (chatbot.rescanRequested) continue;
        if (chatbot.tasks.size === 0) return;
        await Promise.race([
          ...chatbot.tasks,
          new Promise<void>((resolve) => { chatbot.wakeDrain = resolve; }),
        ]);
        chatbot.wakeDrain = undefined;
      }
    };
    chatbot.drainPromise = drain().finally(() => {
      chatbot.drainPromise = undefined;
      for (const waiter of chatbot.waiters.values()) waiter.resolve();
      chatbot.waiters.clear();
    });
    return chatbot.drainPromise;
  }

  private scheduleInternbotCollection(
    accountId: string,
    ownId: string,
    instance: ZaloInstance,
    collectUntil: string | null,
  ): void {
    const chatbot = instance.chatbot;
    if (!chatbot) return;
    const due = collectUntil ? Date.parse(collectUntil) : NaN;
    if (!Number.isFinite(due)) {
      clearTimeout(chatbot.collectionTimer);
      chatbot.collectionTimer = undefined;
      chatbot.collectionWakeAt = undefined;
      return;
    }
    if (chatbot.collectionTimer && chatbot.collectionWakeAt === due) return;
    clearTimeout(chatbot.collectionTimer);
    chatbot.collectionWakeAt = due;
    chatbot.collectionTimer = setTimeout(() => {
      chatbot.collectionTimer = undefined;
      chatbot.collectionWakeAt = undefined;
      if (!this.canSendChatbotReply(accountId, instance)) return;
      chatbot.rescanRequested = true;
      chatbot.wakeDrain?.();
      void this.trackOperation(this.drainChatbotQueue(accountId, ownId, instance));
    }, Math.max(0, due - Date.now()));
    chatbot.collectionTimer.unref();
  }

  private retryInternbotDelivery(accountId: string, ownId: string, instance: ZaloInstance, due: number): void {
    const chatbot = instance.chatbot;
    if (!chatbot || (chatbot.internbotRetryAt ?? Infinity) <= due) return;
    clearTimeout(chatbot.internbotRetryTimer);
    chatbot.internbotRetryAt = due;
    chatbot.internbotRetryTimer = setTimeout(() => {
      chatbot.internbotRetryAt = undefined;
      chatbot.internbotRetryTimer = undefined;
      if (this.canSendChatbotReply(accountId, instance)) {
        void this.trackOperation(this.drainChatbotQueue(accountId, ownId, instance));
      }
    }, Math.max(0, due - Date.now()));
    chatbot.internbotRetryTimer.unref();
  }

  private async processChatbotTurn(
    accountId: string,
    ownId: string,
    instance: ZaloInstance,
    active: ActiveChatbotThread,
    messageId: string,
    initial: GatewayChatbotTurnRecord,
    refreshed = false,
  ): Promise<void> {
    const message = initial.message;
    const collectedMessages = initial.internbotTurnMessages ?? [];
    const collectBy = initial.internbotCollectBy ? Date.parse(initial.internbotCollectBy) : NaN;
    const fresh = collectedMessages.length > 0 ? Number.isFinite(collectBy) && Date.now() <= collectBy + 60_000 :
      isChatbotEligibleMessage(message);
    if (initial.status === 'pending' && !fresh && !refreshed) {
      await this.store.updateChatbotTurn(accountId, messageId, 'expired', { lastError: 'chatbot_turn_expired_before_dispatch' });
      return;
    }
    const account = await this.store.getAccount(accountId);
    if (!account || account.zaloUid !== ownId || account.accountExternalId !== ownId ||
        account.tenantId !== initial.tenantId || account.channelId !== initial.channelId ||
        account.accountExternalId !== initial.accountExternalId) {
      await this.store.completeChatbotTurn(accountId, messageId);
      return;
    }
    if (!this.chatbotAccountMatches(account, ownId) || !this.canSendChatbotReply(accountId, instance)) return;

    if (initial.status === 'internbot_receipt') {
      const reply = initial.internbotReply && restoreInternbotReply(initial.internbotReply);
      if (!reply?.workEventReceipt) {
        await this.store.updateChatbotTurn(accountId, messageId, 'unknown', { lastError: 'invalid_internbot_receipt' });
        return;
      }
      const digest = createHash('sha256').update(reply.text, 'utf8').digest('hex');
      const acknowledged = await authorizePersonalZaloInternbotDelivery(
        account, message, reply.groupId, reply.token, 'text', digest, true,
      );
      if (acknowledged === 'allowed') {
        await this.store.completeChatbotTurn(accountId, messageId);
      } else if (acknowledged === 'denied') {
        await this.store.updateChatbotTurn(accountId, messageId, 'unknown', { lastError: 'internbot_work_receipt_denied' });
      } else {
        this.retryInternbotDelivery(accountId, ownId, instance, Date.now() + 10_000);
      }
      return;
    }

    let reply: PersonalZaloChatbotReply | PersonalZaloInternbotReply | undefined;
    if (initial.status === 'ready' && initial.reply) reply = restoreChatbotReply(initial.reply);
    if (initial.status === 'internbot_ready' && initial.internbotReply) reply = restoreInternbotReply(initial.internbotReply);
    if (initial.status !== 'pending' && !reply) {
      await this.store.updateChatbotTurn(accountId, messageId, 'failed', { lastError: 'invalid_stored_chatbot_reply' });
      return;
    }
    if (!reply) {
      if (!await this.store.transitionChatbotTurn(accountId, messageId, 'pending', 'processing')) return;
      const latestAccount = await this.store.getAccount(accountId);
      if (!latestAccount || latestAccount.tenantId !== initial.tenantId || latestAccount.channelId !== initial.channelId ||
          latestAccount.accountExternalId !== initial.accountExternalId) {
        await this.store.completeChatbotTurn(accountId, messageId);
        return;
      }
      if (!this.canSendChatbotReply(accountId, instance) || latestAccount.status !== 'connected') {
        await this.store.transitionChatbotTurn(accountId, messageId, 'processing', 'pending');
        return;
      }
      const requestTurn = (current: GatewayAccountRecord) => requestPersonalZaloChatbotTurn(
        current,
        message,
        initial.turnCollectionMode === 'internbot' || Boolean(active.manuallyAnswered || current.chatbotTurns?.[messageId]?.manuallyAnswered),
        collectedMessages,
        collectedMessages.length > 0,
        initial.turnCollectionMode,
      );
      let result = await requestTurn(latestAccount);
      for (let attempt = 1; result.outcome === 'retryable' && attempt < 3; attempt++) {
        await delay(attempt * 250);
        const retryAccount = await this.store.getAccount(accountId);
        if (active.cancelled || !retryAccount || retryAccount.tenantId !== initial.tenantId ||
            retryAccount.channelId !== initial.channelId || retryAccount.accountExternalId !== initial.accountExternalId) {
          await this.store.completeChatbotTurn(accountId, messageId);
          return;
        }
        if (!this.canSendChatbotReply(accountId, instance) || retryAccount.status !== 'connected') {
          await this.store.transitionChatbotTurn(accountId, messageId, 'processing', 'pending');
          return;
        }
        result = await requestTurn(retryAccount);
      }
      if (active.cancelled ||
          (result.outcome !== 'internbot_reply' && active.manuallyAnswered &&
            // Where the bot lets staff go first, a turn they just answered must
            // not wait on: what the person writes next would go down with it.
            (result.outcome !== 'conversation_defer' || result.callNames !== undefined))) {
        await this.store.completeChatbotTurn(accountId, messageId);
        return;
      }
      if (result.outcome === 'no_reply') {
        await this.store.completeChatbotTurn(accountId, messageId);
        return;
      }
      if (result.outcome === 'unknown') {
        await this.store.updateChatbotTurn(accountId, messageId, 'unknown', { lastError: result.error });
        return;
      }
      if (result.outcome === 'retryable') {
        await this.store.updateChatbotTurn(accountId, messageId, 'failed', { lastError: result.error });
        return;
      }
      if (result.outcome === 'conversation_defer') {
        if (!await this.store.deferInternbotTurn(
          accountId, messageId, result.idleMs, result.maxWaitMs, internbotContinuationIdleMs, result.mode, result.immediateKeywords, result.callNames,
        )) {
          await this.store.updateChatbotTurn(accountId, messageId, 'failed', { lastError: 'invalid_internbot_collection' });
        }
        return;
      }
      reply = result.reply;
      if (result.outcome === 'internbot_reply') {
        active.mode = 'internbot';
        await this.store.updateChatbotTurn(accountId, messageId, 'internbot_ready', {
          internbotReply: storeInternbotReply(result.reply),
        });
      } else {
        active.mode = 'chatbot';
        await this.store.updateChatbotTurn(accountId, messageId, 'ready', { reply: storeChatbotReply(result.reply) });
      }
    }

    const isInternbot = 'groupId' in reply;
    const { outcome, textSendStartedAt } = await this.sendChatbotReply(
      instance.chatbot!, active, instance, account!, message, messageId, reply,
    );
    if (active.cancelled) {
      // The self-message handler already recorded the observed activity time.
      // This call only cleans up the cancelled turn; advancing the timestamp
      // here could suppress a newer customer request.
      if (active.manuallyAnswered) await this.store.noteManualChatbotReply(accountId, message.threadType, message.threadId, null);
      return;
    }
    if (outcome === 'refresh' && isInternbot) {
      if (refreshed) {
        const due = Date.now() + 10_000;
        await this.store.updateChatbotTurn(accountId, messageId, 'internbot_ready', { internbotDeliveryRetryAt: due });
        this.retryInternbotDelivery(accountId, ownId, instance, due);
        return;
      }
      if (await this.store.transitionChatbotTurn(accountId, messageId, 'internbot_ready', 'pending')) {
        await this.processChatbotTurn(accountId, ownId, instance, active, messageId, { ...initial, status: 'pending' }, true);
      }
      return;
    }
    if (outcome === 'busy' && isInternbot) {
      const due = Date.now() + 10_000;
      await this.store.updateChatbotTurn(accountId, messageId, 'internbot_ready', { internbotDeliveryRetryAt: due });
      this.retryInternbotDelivery(accountId, ownId, instance, due);
      return;
    }
    if (outcome === 'deferred') {
      await this.store.updateChatbotTurn(accountId, messageId, isInternbot ? 'internbot_ready' : 'ready');
      return;
    }
    if (outcome === 'unknown' || outcome === 'failed') return;
    if (outcome === 'sent' && textSendStartedAt !== undefined && 'deliveryReceipt' in reply && reply.deliveryReceipt) {
      await acknowledgePersonalZaloChatbotDelivery(account!, message, reply.deliveryReceipt, textSendStartedAt);
    }
    await this.store.completeChatbotTurn(accountId, messageId);
  }

  /**
   * Posts the backend's session-close notice in a chat, outside any turn. It
   * is skipped while a turn for the chat is running or queued, or the person it
   * is about is being collected (they are talking again), and when staff typed
   * in the chat by hand after idleSince.
   * Uses the same rate limiter and echo guards as chatbot replies.
   */
  async sendSessionNotice(accountId: string, input: {
    threadType: IncomingGatewayMessage['threadType'];
    threadId: string;
    text: string;
    idleSince?: number;
    /** Whom the notice is about; in a group without it, anyone who writes there. */
    senderId?: string;
    /** Not a goodbye: it may go out while the person's turn is being collected. */
    whileCollecting?: true;
    /** CQA's signed rule for this notice; asked again right before the send. */
    recheck?: { token: string; textDigest: string };
  }, requestClosed: () => boolean = () => false): Promise<SessionNoticeOutcome> {
    const instance = this.instances.get(accountId);
    const chatbot = instance?.chatbot;
    if (!instance?.api || !chatbot || this.shuttingDown || !this.canSendChatbotReply(accountId, instance)) return 'unavailable';
    const ownId = chatbot.guards.ownId;
    if (!this.chatbotAccountMatches(await this.store.getAccount(accountId), ownId) || input.threadId === ownId) return 'unavailable';
    const threadKey = chatbotThreadKey(input.threadType, input.threadId);
    // A turn may be collected for minutes: only that of the person who would be
    // told goodbye holds the notice back.
    const heldBackBy = (collecting: GatewayChatbotTurnRecord) => !input.whileCollecting &&
      (input.threadType === 'user' || input.senderId === undefined || collecting.message.senderUid === input.senderId);
    const busy = async () => {
      if ([...chatbot.threads.values()].some((active) =>
        active.threadType === input.threadType && active.threadId === input.threadId)) return true;
      return (await this.store.listChatbotTurns(accountId)).some(([, turn]) =>
        turn.message.threadType === input.threadType && turn.message.threadId === input.threadId &&
        isOpenChatbotTurn(turn) && (turn.status !== 'collecting' || heldBackBy(turn)));
    };
    const manual = async () => {
      if (input.idleSince === undefined) return false;
      const rememberedAt = chatbot.guards.manualRepliesAt.get(threadKey) ?? 0;
      if (rememberedAt >= input.idleSince) return true;
      const persistedAt = await this.store.manualChatbotReplyAt(accountId, input.threadType, input.threadId);
      const latestAt = chatbot.guards.manualRepliesAt.get(threadKey) ?? 0;
      const observedAt = Math.max(latestAt, persistedAt ?? 0);
      if (observedAt > latestAt) noteManualActivity(chatbot.guards, threadKey, observedAt);
      return observedAt >= input.idleSince;
    };
    if (await busy()) return 'skipped_busy';
    if (await manual()) return 'skipped_manual';

    let outcome: SessionNoticeOutcome = 'unavailable';
    await chatbot.guards.rateLimiter.schedule(async (recordAttempt) => {
      // The limiter may have waited: check again right before sending.
      if (requestClosed() || !this.canSendChatbotReply(accountId, instance)) return;
      if (input.recheck) {
        // CQA's own rule first (the chat's group access, the channel's
        // switches), then the local busy/manual checks closest to the send.
        const account = await this.store.getAccount(accountId);
        if (!account || !this.chatbotAccountMatches(account, ownId)) return;
        const verdict = await authorizePersonalZaloSessionNotice(account, {
          threadType: input.threadType, threadId: input.threadId, textDigest: input.recheck.textDigest, recheckToken: input.recheck.token,
        });
        if (verdict === 'denied') {
          outcome = 'skipped_access';
          return;
        }
        if (verdict !== 'allowed') {
          outcome = 'check_unavailable';
          return;
        }
        if (!this.canSendChatbotReply(accountId, instance)) return;
      }
      if (await busy()) {
        outcome = 'skipped_busy';
        return;
      }
      if (await manual()) {
        outcome = 'skipped_manual';
        return;
      }
      if (requestClosed() || !this.canSendChatbotReply(accountId, instance)) return;
      chatbot.guards.echoShield.recordSent(threadKey, input.text);
      chatbot.guards.noticeEchoes.recordSent(threadKey, input.text);
      recordAttempt();
      const result: ZaloSendReceipt | undefined =
        await instance.api.sendMessage(input.text, input.threadId, input.threadType === 'group' ? 1 : 0);
      const id = String(result?.message?.msgId ?? '');
      if (input.threadType === 'user' && outboundMessageId.test(id)) chatbot.guards.directEchoIds.recordSent(threadKey, id);
      outcome = 'sent';
    });
    return outcome;
  }

  /**
   * The one rule for "this group member is another bot of the same workspace".
   * CQA names our bots by channel and account. Zalo shows each account other
   * IDs for the same person, so only an equal global ID proves it.
   *
   * For members that a message would be held back for: takes the ones that are
   * our bots, connected here right now, out of `strangers`. Returns the group
   * list to go by, a new one if Zalo had to be asked who they are: someone can
   * join, or a bot disconnect, meanwhile. Whoever is new in it is a stranger.
   */
  private async excuseBots(
    instance: ZaloInstance,
    groupId: string,
    own: BotScope,
    memberIds: string[],
    strangers: Set<string>,
    deadline: number,
  ): Promise<{ roster: DeliveryRoster; accounts: GatewayAccountRecord[] }> {
    let roster: DeliveryRoster = { status: 'ready', memberIds };
    let accounts = await this.store.listAccounts();
    const globalIds = instance.globalIds ??= new Map();
    const isBot = (id: string) => accounts.some((account) => isAccountOwner(account, globalIds.get(id)) && this.isSiblingBot(account, own));
    if (accounts.some((account) => account.zaloGlobalId && this.isSiblingBot(account, own)) &&
        await readGlobalIds(instance.api, [...strangers], globalIds, deadline) && [...strangers].every(isBot)) {
      roster = await readDeliveryRoster(instance.api, groupId, deadline);
      if (roster.status !== 'ready') return { roster, accounts };
      for (const id of roster.memberIds) if (!memberIds.includes(id)) strangers.add(id);
      accounts = await this.store.listAccounts();
    }
    for (const id of strangers) if (isBot(id)) strangers.delete(id);
    return { roster, accounts };
  }

  // Whether the account is another bot that CQA named, and can work right now.
  // A saved connection can outlive its session.
  private isSiblingBot(account: GatewayAccountRecord, own: BotScope): boolean {
    const uid = own.botChannels?.get(account.channelId);
    if (!uid || account.tenantId !== own.tenantId || account.channelId === own.channelId ||
        account.syncBlockedReason || !this.chatbotAccountMatches(account, uid)) return false;
    const bot = this.instances.get(account.id);
    return Boolean(bot?.api) && bot!.chatbot?.guards.ownId === uid && this.canSendChatbotReply(account.id, bot!);
  }

  async sendInternalWork(
    accountId: string,
    input: InternalWorkDelivery,
    requestClosed: () => boolean = () => false,
  ): Promise<InternalWorkDeliveryOutcome> {
    const instance = this.instances.get(accountId);
    const chatbot = instance?.chatbot;
    if (!instance?.api || !chatbot || this.shuttingDown || !this.canSendChatbotReply(accountId, instance)) return { status: 'unavailable' };
    const bound = await this.store.getAccount(accountId);
    if (!this.chatbotAccountMatches(bound, input.accountExternalId) ||
        bound.tenantId !== input.tenantId || bound.channelId !== input.channelId ||
        chatbot.guards.ownId !== input.accountExternalId || input.recipientId === input.accountExternalId) {
      return { status: 'binding_mismatch' };
    }

    // The scheduled file endpoint only accepts hex IDs. The prefix gives
    // internal work its own namespace in the existing durable receipt store.
    const key = `internal-work:${input.deliveryId}`;
    const owner = this.orderDraftAttemptOwner;
    const reservation = await this.store.reserveScheduledFileDelivery(accountId, key, input.digest, owner);
    if (reservation === 'sent') {
      const latest = await this.store.getAccount(accountId);
      const messageId = latest?.scheduledFileDeliveries?.[key]?.messageId ?? '';
      return outboundMessageId.test(messageId) && /[1-9]/.test(messageId) ? { status: 'sent', messageId } : { status: 'unknown' };
    }
    if (reservation === 'in_progress' || reservation === 'unknown') return { status: reservation };
    if (reservation !== 'reserved') return { status: reservation === 'conflict' ? 'delivery_conflict' : 'unavailable' };

    const threadKey = chatbotThreadKey(input.group ? 'group' : 'user', input.recipientId);
    let invoked = false;
    let bindingChanged = false;
    let messageId = '';
    let rejected = false;
    try {
      await chatbot.guards.rateLimiter.schedule(async (recordAttempt) => {
        const latest = await this.store.getAccount(accountId);
        if (requestClosed() || Date.now() >= input.expiresAt || this.shuttingDown || !this.canSendChatbotReply(accountId, instance)) return;
        if (!this.chatbotAccountMatches(latest, input.accountExternalId) ||
            latest.tenantId !== input.tenantId || latest.channelId !== input.channelId || latest.importSecret !== bound.importSecret) {
          bindingChanged = true;
          return;
        }

        if (input.group) {
          // Everyone expected is there, and nobody else but our other bots.
          const allowed = new Set([...input.group.memberIds, input.accountExternalId]);
          const deadline = Date.now() + membershipReadBudgetMs;
          let roster = await readDeliveryRoster(instance.api, input.recipientId, deadline);
          const strangers = new Set(roster.status === 'ready' ? roster.memberIds.filter((id) => !allowed.has(id)) : []);
          if (roster.status === 'ready' && strangers.size && input.group.botChannels?.size) {
            const own = { ...input, botChannels: input.group.botChannels };
            ({ roster } = await this.excuseBots(instance, input.recipientId, own, roster.memberIds, strangers, deadline));
          }
          if (roster.status === 'unreadable') return; // Zalo may answer on the next attempt.
          const present = new Set(roster.status === 'ready' ? roster.memberIds : []);
          if (strangers.size || ![...allowed].every((id) => present.has(id)) || !input.group.memberIds.includes(input.group.mentionId)) {
            bindingChanged = true;
            return;
          }
          const current = await this.store.getAccount(accountId);
          if (requestClosed() || Date.now() >= input.expiresAt || this.shuttingDown || !this.canSendChatbotReply(accountId, instance) ||
              !this.chatbotAccountMatches(current, input.accountExternalId) || current.tenantId !== input.tenantId ||
              current.channelId !== input.channelId || current.importSecret !== bound.importSecret) return;
        }
        const media = input.media;
        const mention = '@Đồng nghiệp';
        const messageText = input.group ? mention + ' ' + input.text : input.text;
        const echoes = chatbot.internalWorkEchoes ??= new Map();
        const pending = {
          candidates: [] as ChatbotSelfMessage[],
          matches: (message: ChatbotSelfMessage) => media
            ? message.contentType === (media.width ? 'image' : 'file')
            : message.contentType === 'text' && message.text === messageText,
        };
        echoes.set(threadKey, pending);
        try {
          recordAttempt();
          invoked = true;
          let sent: ZaloSendReceipt | undefined;
          try {
            sent = await instance.api.sendMessage(media ? {
              msg: '',
              attachments: [{
                data: media.data,
                filename: media.filename,
                metadata: { totalSize: media.data.length, ...(media.width && { width: media.width, height: media.height }) },
              }],
            } : input.group ? {
              msg: messageText, mentions: [{ uid: input.group.mentionId, pos: 0, len: mention.length }],
            } : input.text, input.recipientId, input.group ? 1 : 0);
          } catch (error) {
            if (!media && error instanceof ZaloApiError && typeof error.code === 'number' && Number.isSafeInteger(error.code) && error.code !== 0) {
              rejected = true;
              logger.warn(`[zalo:${accountId}] internal work delivery was rejected by Zalo (${error.code})`);
            }
            throw error;
          }
          const attachment = sent?.attachment?.length === 1 ? sent.attachment[0] : undefined;
          const receipt = media ? attachment : sent?.message;
          const id = String(receipt?.msgId ?? '');
          if (outboundMessageId.test(id) && /[1-9]/.test(id)) {
            messageId = id;
            chatbot.guards.directEchoIds.recordSent(threadKey, id);
          }
        } finally {
          echoes.delete(threadKey);
          for (const echo of pending.candidates) {
            if (echo.id !== messageId) await this.handleSelfMessage(accountId, chatbot, input.recipientId, 'user', echo);
          }
        }
      });
    } catch {
      if (invoked && !rejected && !messageId) logger.warn(`[zalo:${accountId}] internal work delivery is ambiguous`);
    }

    if (!invoked) {
      await this.store.releaseScheduledFileDelivery(accountId, key, owner);
      return { status: bindingChanged ? 'binding_mismatch' : 'unavailable' };
    }
    if (rejected) {
      await this.store.releaseScheduledFileDelivery(accountId, key, owner);
      return { status: 'unavailable' };
    }
    try {
      await this.store.completeScheduledFileDelivery(accountId, key, owner, messageId ? 'sent' : 'unknown', messageId);
    } catch {
      return { status: 'unknown' };
    }
    return messageId ? { status: 'sent', messageId } : { status: 'unknown' };
  }

  // Sends what a person wrote in CQA, as this account. For the bot it is a reply
  // typed by hand on the account: it stops the answer it is working on.
  async sendStaffReply(
    accountId: string,
    input: StaffReplyDelivery,
    requestClosed: () => boolean = () => false,
  ): Promise<StaffReplyOutcome> {
    const key = `staff-reply:${input.deliveryId}`;
    const owner = this.orderDraftAttemptOwner;
    const instance = this.instances.get(accountId);
    const bound = await this.store.getAccount(accountId);
    if (!bound || bound.tenantId !== input.tenantId || bound.channelId !== input.channelId ||
        bound.accountExternalId !== input.accountExternalId || input.threadId === input.accountExternalId) {
      return { status: 'binding_mismatch' };
    }
    const canSend = () => Boolean(instance?.api) && !this.shuttingDown && this.canSendChatbotReply(accountId, instance!);
    // A delivery that was tried before answers how it went, also while Zalo is disconnected.
    if (!bound.scheduledFileDeliveries?.[key] && (!canSend() || !this.chatbotAccountMatches(bound, input.accountExternalId))) {
      return { status: 'unavailable' };
    }
    const reservation = await this.store.reserveScheduledFileDelivery(accountId, key, input.digest, owner);
    if (reservation === 'sent') {
      const messageId = (await this.store.getAccount(accountId))?.scheduledFileDeliveries?.[key]?.messageId ?? '';
      return messageId ? { status: 'sent', messageId } : { status: 'unknown' };
    }
    if (reservation === 'in_progress' || reservation === 'unknown') return { status: reservation };
    if (reservation !== 'reserved') return { status: reservation === 'conflict' ? 'delivery_conflict' : 'unavailable' };

    const chatbot = instance?.chatbot;
    let limiter = chatbot?.guards.rateLimiter ?? this.staffReplyLimiters.get(accountId);
    if (!limiter) this.staffReplyLimiters.set(accountId, limiter = new RateLimiter());
    let invoked = false;
    let rejected = false;
    let messageId = '';
    try {
      await limiter.schedule(async (recordAttempt) => {
        const latest = await this.store.getAccount(accountId);
        if (requestClosed() || Date.now() >= input.expiresAt || !canSend() ||
            !this.chatbotAccountMatches(latest, input.accountExternalId) || latest.channelId !== input.channelId) return;
        recordAttempt();
        invoked = true;
        const media = input.media;
        let sent: ZaloSendReceipt | undefined;
        try {
          sent = await instance!.api.sendMessage(media ? {
            msg: '',
            attachments: [{
              data: media.data,
              filename: media.filename,
              metadata: { totalSize: media.data.length, ...(media.width && { width: media.width, height: media.height }) },
            }],
          } : input.text, input.threadId, input.threadType === 'group' ? 1 : 0);
        } catch (error) {
          // Zalo answers a text with a code only when it did not take it.
          rejected = !media && error instanceof ZaloApiError && typeof error.code === 'number' && error.code !== 0;
          logger.warn(`[zalo:${accountId}] staff reply ${rejected ? 'was rejected by Zalo' : 'has no receipt'}`, error);
          return;
        }
        const id = String((media ? sent?.attachment?.[0] : sent?.message)?.msgId ?? '');
        if (outboundMessageId.test(id) && /[1-9]/.test(id)) messageId = id;
      });
    } catch (error) {
      logger.warn(`[zalo:${accountId}] staff reply failed`, error);
    }
    if (!invoked || rejected) {
      await this.store.releaseScheduledFileDelivery(accountId, key, owner);
      return { status: rejected ? 'rejected' : 'unavailable' };
    }
    // Zalo's copy of the message says the same a moment later, unless it is lost.
    if (chatbot && messageId) {
      const kind = input.media ? (input.media.width ? 'image' : 'file') : 'text';
      await this.handleSelfMessage(accountId, chatbot, input.threadId, input.threadType, { id: messageId, contentType: kind, text: input.text })
        .catch((error) => logger.error(`[zalo:${accountId}] could not note a staff reply`, error));
    }
    try {
      await this.store.completeScheduledFileDelivery(accountId, key, owner, messageId ? 'sent' : 'unknown', messageId);
    } catch {
      return messageId ? { status: 'sent', messageId } : { status: 'unknown' };
    }
    return messageId ? { status: 'sent', messageId } : { status: 'unknown' };
  }

  async sendReconciliationPDF(input: PersonalReconciliationDelivery, requestClosed: () => boolean): Promise<ReconciliationDeliveryOutcome> {
    return this.sendReconciliation(input, requestClosed);
  }

  async sendReconciliationReply(input: PersonalReconciliationReplyDelivery, requestClosed: () => boolean): Promise<ReconciliationDeliveryOutcome> {
    return this.sendReconciliation(input, requestClosed);
  }

  private async sendReconciliation(
    input: PersonalReconciliationDelivery | PersonalReconciliationReplyDelivery,
    requestClosed: () => boolean,
  ): Promise<ReconciliationDeliveryOutcome> {
    const accounts = (await this.store.listAccounts()).filter((account) =>
      account.tenantId === input.tenantId && account.channelId === input.channelId &&
      account.accountExternalId === input.accountExternalId);
    if (accounts.length !== 1) return { status: 'unavailable' };
    const account = accounts[0];
    const instance = this.instances.get(account.id);
    const chatbot = instance?.chatbot;
    if (!instance?.api || !chatbot || chatbot.guards.ownId !== input.accountExternalId ||
        !this.chatbotAccountMatches(account, input.accountExternalId)) return { status: 'unavailable' };

    const activeKey = chatbotThreadKey(input.threadType, input.threadId, input.senderId);
    const active = chatbot.threads.get(activeKey);
    const unavailable = () => requestClosed() || Date.now() >= input.expiresAt || this.shuttingDown ||
      !this.canSendChatbotReply(account.id, instance) || !active || active.cancelled || active.manuallyAnswered ||
      chatbot.threads.get(activeKey) !== active;
    if (unavailable() || !active) return { status: 'unavailable' };

    let outcome: ReconciliationDeliveryOutcome = { status: 'unavailable' };
    await chatbot.guards.rateLimiter.schedule(async (recordAttempt) => {
      if (unavailable()) return;
      if (input.threadType === 'group') {
        let group: GroupMembership | undefined;
        try {
          const snapshot = await readGroupMemberships(instance.api, input.accountExternalId, [input.threadId], true);
          group = snapshot.groups[0];
        } catch {
          return;
        }
        if (group?.status !== 'ready' || !group.members?.some(({ id }) => id === input.senderId)) return;
      }
      if (unavailable()) return;
      const sentAt = await this.store.reserveReconciliationDelivery(account.id, input, account.importSecret);
      if (!sentAt || unavailable() || !await authorizePersonalZaloReconciliation(account, input, sentAt) || unavailable()) return;

      recordAttempt();
      try {
        let messageId = '';
        if ('pdf' in input) {
          const filename = reconciliationDeliveryFilename(input.filename);
          active.reconciliationFilename = filename;
          const sent: ZaloSendReceipt | undefined = await instance.api.sendMessage({
            msg: '',
            attachments: [{ data: input.pdf, filename, metadata: { totalSize: input.pdf.length } }],
          }, input.threadId, input.threadType === 'group' ? 1 : 0);
          messageId = String(sent?.attachment?.[0]?.msgId ?? '');
          if (sent?.attachment?.length !== 1) messageId = '';
        } else {
          chatbot.guards.echoShield.recordSent(chatbotThreadKey(input.threadType, input.threadId), input.reply);
          if (input.threadType === 'group') {
            const sent: ZaloSendReceipt | undefined = await instance.api.sendMessage(input.reply, input.threadId, 1);
            messageId = String(sent?.message?.msgId ?? '');
          } else {
            messageId = await this.sendDirectChatbotMessage(chatbot, active, instance, input.threadId, input.reply);
          }
        }
        if (!outboundMessageId.test(messageId)) {
          outcome = { status: 'unknown' };
          return;
        }
        chatbot.guards.directEchoIds.recordSent(chatbotThreadKey(input.threadType, input.threadId), messageId);
        outcome = { status: 'sent', messageId };
      } catch {
        // A transport failure after calling Zalo may still have delivered it.
        outcome = { status: 'unknown' };
      } finally {
        if ('pdf' in input) delete active.reconciliationFilename;
      }
    });
    return outcome;
  }

  // Sends an optional message, then one financial attachment. CQA checks
  // the customer's access right before calling; this checks the account
  // binding and group membership, and never sends a delivery id twice.
  async sendScheduledFile(
    accountId: string,
    input: ScheduledFileDelivery,
    requestClosed: () => boolean = () => false,
  ): Promise<ScheduledFileOutcome> {
    const instance = this.instances.get(accountId);
    const chatbot = instance?.chatbot;
    if (!instance?.api || !chatbot || this.shuttingDown || !this.canSendChatbotReply(accountId, instance)) return 'unavailable';
    const bound = await this.store.getAccount(accountId);
    if (!bound || bound.tenantId !== input.tenantId || bound.channelId !== input.channelId ||
        bound.accountExternalId !== input.accountExternalId || bound.zaloUid !== input.accountExternalId ||
        chatbot.guards.ownId !== input.accountExternalId || input.threadId === input.accountExternalId ||
        (input.fileType === 'xlsx' && input.threadType !== 'group')) {
      return 'binding_mismatch';
    }
    const reservation = await this.store.reserveScheduledFileDelivery(accountId, input.deliveryId, input.digest, this.orderDraftAttemptOwner);
    if (reservation === 'sent') return 'sent';
    if (reservation === 'in_progress') return 'in_progress';
    if (reservation === 'unknown') return 'unknown';
    if (reservation !== 'reserved') return reservation === 'conflict' ? 'delivery_conflict' : 'unavailable';

    const threadKey = chatbotThreadKey(input.threadType, input.threadId);
    const zaloType = input.threadType === 'group' ? 1 : 0;
    const uploadName = input.fileType === 'xlsx' ? input.filename : reconciliationDeliveryFilename(input.filename);
    const stillBound = async () => {
      const current = await this.store.getAccount(accountId);
      return !requestClosed() && !this.shuttingDown && this.canSendChatbotReply(accountId, instance) &&
        this.chatbotAccountMatches(current, input.accountExternalId) &&
        current.tenantId === input.tenantId && current.channelId === input.channelId && current.importSecret === bound.importSecret;
    };
    let outcome: ScheduledFileOutcome = 'unavailable';
    let invoked = false;
    let textSent = false;
    try {
      await chatbot.guards.rateLimiter.schedule(async (recordAttempt) => {
        if (!await stillBound()) return;
        if (input.threadType === 'group') {
          let member: boolean;
          try {
            member = await hasGroupMembership(instance.api, input.threadId);
          } catch {
            outcome = 'roster_unavailable';
            return;
          }
          if (!member) {
            outcome = 'group_absent';
            return;
          }
        }
        if (!await stillBound()) return;
        invoked = true;
        outcome = 'unknown';
        if (!input.message) {
          await this.uploadScheduledFile(chatbot, instance, input, threadKey, zaloType, uploadName, recordAttempt);
          outcome = 'sent';
          return;
        }
        chatbot.guards.echoShield.recordSent(threadKey, input.message);
        chatbot.guards.noticeEchoes.recordSent(threadKey, input.message);
        recordAttempt();
        const sent: ZaloSendReceipt | undefined = await instance.api.sendMessage(input.message, input.threadId, zaloType);
        const id = String(sent?.message?.msgId ?? '');
        if (outboundMessageId.test(id)) chatbot.guards.directEchoIds.recordSent(threadKey, id);
        else if (input.fileType === 'xlsx') return;
        textSent = true;
      });
      if (textSent) {
        // A second limiter slot keeps the usual spacing between the two sends.
        await chatbot.guards.rateLimiter.schedule(async (recordAttempt) => {
          if (input.fileType === 'xlsx' && (!await stillBound() ||
              !await hasGroupMembership(instance.api, input.threadId) || !await stillBound())) return;
          await this.uploadScheduledFile(chatbot, instance, input, threadKey, zaloType, uploadName, recordAttempt);
          outcome = 'sent';
        });
      }
    } catch (error) {
      if (!invoked) throw error;
      // Zalo may have received what it was sent: never retry this delivery.
      outcome = 'unknown';
      logger.warn(`[zalo:${accountId}] scheduled file delivery is ambiguous`);
    } finally {
      if (invoked) {
        await this.store.completeScheduledFileDelivery(accountId, input.deliveryId, this.orderDraftAttemptOwner,
          (outcome as ScheduledFileOutcome) === 'sent' ? 'sent' : 'unknown').catch(() => undefined);
      } else {
        await this.store.releaseScheduledFileDelivery(accountId, input.deliveryId, this.orderDraftAttemptOwner);
      }
    }
    return outcome;
  }

  private async uploadScheduledFile(
    chatbot: ChatbotSession,
    instance: ZaloInstance,
    input: ScheduledFileDelivery,
    threadKey: string,
    zaloType: number,
    uploadName: string,
    recordAttempt: () => void,
  ): Promise<void> {
    chatbot.guards.fileEchoes?.recordSent(threadKey, uploadName);
    recordAttempt();
    const sent: ZaloSendReceipt | undefined = await instance.api.sendMessage({
      msg: '',
      attachments: [{ data: input.file, filename: uploadName, metadata: { totalSize: input.file.length } }],
    }, input.threadId, zaloType);
    const id = String(sent?.attachment?.[0]?.msgId ?? '');
    if (sent?.attachment?.length !== 1 || !outboundMessageId.test(id)) throw new Error('scheduled_file_not_confirmed');
    chatbot.guards.directEchoIds.recordSent(threadKey, id);
  }

  /**
   * Sends a Cloudify order receipt page (an image with its caption) or, with
   * no image, an order notice text (a delivery list notice) to a customer
   * group or an Internbot supervisor group, at most once per delivery id.
   * onSent gets the Zalo id of a text sent by this call, so CQA can recognize
   * a later reply to it.
   */
  async sendInternbotOrderDraft(accountId: string, input: {
    tenantId: string;
    channelId: string;
    accountExternalId: string;
    // groupId is the destination thread: a group, or with threadType
    // 'user' one person (the private notice to a CRM group's owner).
    groupId: string;
    threadType?: 'group' | 'user';
    deliveryId: string;
    filename?: string;
    caption: string;
    image?: Buffer;
    width?: number;
    height?: number;
    digest: string;
    staffMemberIds?: string[];
    botChannels?: Map<string, string>;
  }, requestClosed: () => boolean = () => false, onSent?: (messageId: string) => void): Promise<InternbotOrderDraftOutcome> {
    const instance = this.instances.get(accountId);
    const chatbot = instance?.chatbot;
    if (!instance?.api || !chatbot || this.shuttingDown || !this.canSendChatbotReply(accountId, instance)) {
      return 'unavailable';
    }
    const bound = await this.store.getAccount(accountId);
    if (!bound || bound.tenantId !== input.tenantId || bound.channelId !== input.channelId ||
        bound.accountExternalId !== input.accountExternalId || bound.zaloUid !== input.accountExternalId) {
      return 'binding_mismatch';
    }

    const reservation = await this.store.reserveOrderDraftDelivery(
      accountId,
      input.deliveryId,
      input.digest,
      this.orderDraftAttemptOwner,
    );
    if (reservation === 'sent') return 'sent';
    if (reservation === 'in_progress') return 'in_progress';
    if (reservation === 'unknown') return 'unknown';
    if (reservation !== 'reserved') return reservation === 'conflict' ? 'delivery_conflict' : 'unavailable';

    let outcome: InternbotOrderDraftOutcome = 'unavailable';
    let invoked = false;
    try {
      await chatbot.guards.rateLimiter.schedule(async (recordAttempt) => {
        if (requestClosed() || !this.canSendChatbotReply(accountId, instance)) return;
        const direct = input.threadType === 'user';
        let accounts: GatewayAccountRecord[] | undefined;
        if (!direct) {
          if (input.staffMemberIds) {
            const deadline = Date.now() + membershipReadBudgetMs;
            let roster = await readDeliveryRoster(instance.api, input.groupId, deadline);
            const staff = new Set(input.staffMemberIds);
            // A bot also present on the whitelist cannot stand in for a staff recipient.
            for (const uid of input.botChannels?.values() ?? []) staff.delete(uid);
            const unknown = new Set(roster.status === 'ready'
              ? roster.memberIds.filter((id) => id !== input.accountExternalId && !staff.has(id)) : []);
            if (roster.status === 'ready' && unknown.size && input.botChannels?.size) {
              // Check all bindings in one snapshot. Bots by their own number are fine if nobody else is left.
              accounts = await this.store.listAccounts();
              const numbers = new Set(accounts.filter((account) => this.isSiblingBot(account, input)).map((account) => account.accountExternalId));
              if ([...unknown].every((id) => numbers.has(id))) unknown.clear();
              else ({ roster, accounts } = await this.excuseBots(instance, input.groupId, input, roster.memberIds, unknown, deadline));
            }
            if (roster.status === 'absent') {
              outcome = 'group_absent';
              return;
            }
            if (roster.status !== 'ready') {
              logger.warn(`[zalo:${accountId}] staff notice held back: member list of group ${input.groupId} is ${roster.status}` +
                ` (listed ${roster.listed ?? '?'} of ${roster.total ?? '?'})`);
              outcome = { outcome: 'roster_blocked', reason: roster.status };
              return;
            }
            const { memberIds } = roster;
            if (!memberIds.includes(input.accountExternalId)) {
              outcome = 'group_absent';
              return;
            }
            if (unknown.size) {
              logger.warn(`[zalo:${accountId}] staff notice held back: ${unknown.size} of ${memberIds.length} accounts in group ${input.groupId} are not verified`);
              outcome = { outcome: 'group_unverified', members: await readMemberNames(instance.api, [...unknown]) };
              return;
            }
            if (!memberIds.some((id) => staff.has(id))) {
              outcome = 'group_absent';
              return;
            }
          } else {
            let isMember: boolean;
            try {
              isMember = await hasGroupMembership(instance.api, input.groupId);
            } catch {
              outcome = 'roster_unavailable';
              return;
            }
            if (!isMember) {
              outcome = 'group_absent';
              return;
            }
          }
        }
        const current = accounts ? accounts.find((account) => account.id === accountId) ?? null : await this.store.getAccount(accountId);
        if (requestClosed() || this.shuttingDown || !this.canSendChatbotReply(accountId, instance) ||
            !this.chatbotAccountMatches(current, input.accountExternalId)) return;
        if (current.tenantId !== input.tenantId || current.channelId !== input.channelId || current.importSecret !== bound.importSecret) {
          outcome = 'binding_mismatch';
          return;
        }
        const threadKey = chatbotThreadKey(direct ? 'user' : 'group', input.groupId);
        chatbot.guards.echoShield.recordSent(threadKey, input.caption);
        // In a 1:1 chat its echo must not pass for a staff member typing.
        if (direct) chatbot.guards.noticeEchoes.recordSent(threadKey, input.caption);
        const sentAs = (id: string) => {
          if (direct && outboundMessageId.test(id)) chatbot.guards.directEchoIds.recordSent(threadKey, id);
        };
        recordAttempt();
        invoked = true;
        // zca-js thread types: 0 user, 1 group.
        const threadType = direct ? 0 : 1;
        if (input.image && input.filename) {
          const sent: ZaloSendReceipt | undefined = await instance.api.sendMessage({
            msg: input.caption,
            attachments: [{
              data: input.image,
              filename: input.filename,
              metadata: { totalSize: input.image.length, width: input.width ?? 0, height: input.height ?? 0 },
            }],
          }, input.groupId, threadType);
          for (const { msgId } of sent?.attachment ?? []) sentAs(String(msgId));
        } else {
          const sent = await instance.api.sendMessage(input.caption, input.groupId, threadType);
          const messageId = String(sent?.message?.msgId ?? '');
          sentAs(messageId);
          if (outboundMessageId.test(messageId) && messageId !== '0') onSent?.(messageId);
        }
        await this.store.completeOrderDraftDelivery(
          accountId,
          input.deliveryId,
          this.orderDraftAttemptOwner,
          'sent',
        );
        outcome = 'sent';
      });
    } catch (error) {
      if (invoked) {
        await this.store.completeOrderDraftDelivery(
          accountId,
          input.deliveryId,
          this.orderDraftAttemptOwner,
          'unknown',
        ).catch(() => undefined);
        logger.warn(`[zalo:${accountId}] Internbot order draft delivery is ambiguous`);
        outcome = 'unknown';
      } else {
        throw error;
      }
    } finally {
      if (!invoked) {
        await this.store.releaseOrderDraftDelivery(accountId, input.deliveryId, this.orderDraftAttemptOwner);
      }
    }
    return outcome;
  }

  private chatbotAccountMatches(account: GatewayAccountRecord | null, ownId: string): account is GatewayAccountRecord {
    return account?.status === 'connected' && account.zaloUid === ownId && account.accountExternalId === ownId;
  }

  private canSendChatbotReply(accountId: string, instance: ZaloInstance): boolean {
    return this.instances.get(accountId) === instance && instance.status === 'connected' && !instance.listenerClosed;
  }

  private async sendChatbotReply(
    chatbot: ChatbotSession,
    active: ActiveChatbotThread,
    instance: ZaloInstance,
    expectedAccount: GatewayAccountRecord,
    message: IncomingGatewayMessage,
    messageId: string,
    reply: PersonalZaloChatbotReply | PersonalZaloInternbotReply,
  ): Promise<{ outcome: ChatbotSendOutcome; textSendStartedAt?: number }> {
    let textSendStartedAt: number | undefined;
    const accountId = expectedAccount.id;
    const { rateLimiter, echoShield, floodDetector } = chatbot.guards;
    const internbot = 'groupId' in reply ? reply : undefined;
    const targetType = internbot ? 'group' : message.threadType;
    const targetID = internbot ? internbot.groupId : message.threadId;
    const readyStatus = internbot ? 'internbot_ready' : 'ready';
    const threadKey = chatbotThreadKey(targetType, targetID);
    const retainReply = () => 'groupId' in reply ? { internbotReply: storeInternbotReply(reply, false) } :
      { reply: storeChatbotReply(reply, false) };
    const textToken = 'groupId' in reply ? reply.token : reply.deliveryToken;
    let workReceiptPending = false;
    const send = async (
      outbound: ChatbotOutboundMessage,
      expectedStatus: 'ready' | 'internbot_ready' | 'sending' | 'internbot_receipt',
      deliveryToken = textToken,
    ): Promise<ChatbotSendOutcome> => {
      let sent = false;
      let invoked = false;
      let cancelled = false;
      let failed = false;
      let retry: 'refresh' | 'busy' | undefined;
      try {
        await rateLimiter.schedule(async (recordAttempt) => {
          if (active.cancelled) {
            cancelled = true;
            return;
          }
          if (!this.canSendChatbotReply(accountId, instance)) return;
          const account = await this.store.getAccount(accountId);
          if (active.cancelled || floodDetector.isMuted(message.senderUid)) {
            cancelled = true;
            return;
          }
          if (!this.canSendChatbotReply(accountId, instance) ||
              account?.status !== 'connected' || account.zaloUid !== expectedAccount.zaloUid ||
              account.tenantId !== expectedAccount.tenantId || account.channelId !== expectedAccount.channelId ||
              account.accountExternalId !== expectedAccount.accountExternalId || account.importSecret !== expectedAccount.importSecret) {
            if (account && (account.tenantId !== expectedAccount.tenantId || account.channelId !== expectedAccount.channelId ||
                account.accountExternalId !== expectedAccount.accountExternalId || account.importSecret !== expectedAccount.importSecret)) {
              cancelled = true;
            }
            return;
          }
          if (internbot) {
            try {
              if (!await hasGroupMembership(instance.api, targetID)) {
                cancelled = true;
                return;
              }
            } catch {
              await this.store.updateChatbotTurn(accountId, messageId, 'failed', {
                lastError: 'internbot_group_membership_unavailable', ...retainReply(),
              });
              failed = true;
              return;
            }
          }
          if (!deliveryToken) {
            cancelled = true;
            return;
          }
          const part = typeof outbound === 'string' ? 'text' : 'image';
          const digest = createHash('sha256')
            .update(typeof outbound === 'string' ? Buffer.from(outbound, 'utf8') : outbound.attachments[0].data).digest('hex');
          const authorization = internbot
            ? await authorizePersonalZaloInternbotDelivery(account, message, targetID, deliveryToken, part, digest)
            : message.threadType === 'group'
              ? await authorizePersonalZaloGroupAccess(
                expectedAccount, message, new Date(message.timestamp).toISOString(), deliveryToken, digest,
              )
              : await authorizePersonalZaloChatbotDelivery(account, message, deliveryToken, part, digest);
          if (authorization === 'refresh' || authorization === 'busy') {
            retry = authorization;
            return;
          }
          if (authorization === 'denied') {
            cancelled = true;
            return;
          }
          if (authorization === 'retryable') {
            await this.store.updateChatbotTurn(accountId, messageId, workReceiptPending ? 'internbot_receipt' : 'failed', {
              lastError: `delivery_authorization_unavailable_${part}`, ...retainReply(),
            });
            failed = true;
            return;
          }
          const authorizedAccount = await this.store.getAccount(accountId);
          if (active.cancelled) {
            cancelled = true;
            return;
          }
          if (!this.canSendChatbotReply(accountId, instance) || authorizedAccount?.status !== 'connected') return;
          if (authorizedAccount.zaloUid !== expectedAccount.zaloUid ||
              authorizedAccount.tenantId !== expectedAccount.tenantId || authorizedAccount.channelId !== expectedAccount.channelId ||
              authorizedAccount.accountExternalId !== expectedAccount.accountExternalId ||
              authorizedAccount.importSecret !== expectedAccount.importSecret) {
            cancelled = true;
            return;
          }
          if (!await this.store.transitionChatbotTurn(accountId, messageId, expectedStatus, workReceiptPending ? 'internbot_receipt' : 'sending')) {
            cancelled = true;
            return;
          }
          const currentAccount = await this.store.getAccount(accountId);
          if (active.cancelled || currentAccount?.tenantId !== expectedAccount.tenantId || currentAccount.channelId !== expectedAccount.channelId ||
              currentAccount.accountExternalId !== expectedAccount.accountExternalId ||
              currentAccount.importSecret !== expectedAccount.importSecret) {
            cancelled = true;
            return;
          }
          if (!this.canSendChatbotReply(accountId, instance) || currentAccount.status !== 'connected') {
            if (expectedStatus !== 'sending') {
              await this.store.transitionChatbotTurn(accountId, messageId, 'sending', expectedStatus);
            }
            return;
          }
          if (typeof outbound === 'string') echoShield.recordSent(threadKey, outbound);
          recordAttempt();
          invoked = true;
          if (typeof outbound === 'string') textSendStartedAt = Date.now();
          if (targetType === 'group') {
            await instance.api.sendMessage(outbound, targetID, 1);
          } else {
            await this.sendDirectChatbotMessage(chatbot, active, instance, message.threadId, outbound);
          }
          sent = true;
          if (internbot?.workEventReceipt && typeof outbound === 'string') {
            workReceiptPending = await this.store.transitionChatbotTurn(accountId, messageId, 'sending', 'internbot_receipt');
          }
        });
      } catch (error) {
        if (invoked) {
          await this.store.updateChatbotTurn(accountId, messageId, workReceiptPending ? 'internbot_receipt' : 'unknown', {
            lastError: typeof outbound !== 'string' && outbound.msg === sePayReportImageCaption
              ? 'sepay_report_delivery_unconfirmed' : String(error),
            ...retainReply(),
          });
          return 'unknown';
        }
        throw error;
      }
      return retry ?? (sent ? 'sent' : cancelled ? 'cancelled' : failed ? 'failed' : 'deferred');
    };

    try {
      const textOutcome = await send('groupId' in reply ? reply.text : reply.reply, readyStatus);
      if (textOutcome !== 'sent') return { outcome: textOutcome };
      const images = internbot || message.threadType === 'user' ? reply.images ?? [] : [];
      for (const image of images) {
        if (active.cancelled) return { outcome: 'cancelled' };
        const imageOutcome = await send({
          msg: image.ephemeral ? sePayReportImageCaption : '',
          attachments: [{
            data: image.data,
            filename: image.filename,
            metadata: { totalSize: image.data.length, width: image.width, height: image.height },
          }],
        }, workReceiptPending ? 'internbot_receipt' : 'sending', image.deliveryToken ?? textToken);
        if (imageOutcome === 'unknown') return { outcome: 'unknown' };
        if (imageOutcome === 'deferred') {
          await this.store.updateChatbotTurn(accountId, messageId, workReceiptPending ? 'internbot_receipt' : 'failed', {
            lastError: 'text_sent_image_not_sent',
            ...retainReply(),
          });
          return { outcome: 'failed' };
        }
        if (imageOutcome === 'failed') return { outcome: 'failed' };
      }
      // The receipt is drained separately even if an image could not be sent.
      return { outcome: workReceiptPending ? 'failed' : 'sent', textSendStartedAt };
    } catch (error) {
      logger.warn(`[zalo:${accountId}] chatbot send failed`, error);
      await this.store.updateChatbotTurn(accountId, messageId, workReceiptPending ? 'internbot_receipt' : 'failed', {
        lastError: String(error), ...retainReply(),
      });
      return { outcome: 'failed' };
    }
  }

  private async sendDirectChatbotMessage(
    chatbot: ChatbotSession,
    active: ActiveChatbotThread,
    instance: ZaloInstance,
    threadId: string,
    outbound: ChatbotOutboundMessage,
  ): Promise<string> {
    const pending: NonNullable<ActiveChatbotThread['pendingEcho']> = {
      candidates: new Set(),
      matches: typeof outbound === 'string'
        ? (event) => event.contentType === 'text' && event.text === outbound
        : (event) => event.contentType === 'image' && (event.description ?? '') === outbound.msg,
    };
    active.pendingEcho = pending;
    let messageId = '';
    try {
      const result: ZaloSendReceipt | undefined = await instance.api.sendMessage(outbound, threadId, 0);
      const receipt = typeof outbound === 'string' ? result?.message : result?.attachment?.[0];
      const id = String(receipt?.msgId ?? '');
      if (outboundMessageId.test(id)) {
        messageId = id;
        pending.candidates.delete(id);
        chatbot.guards.directEchoIds.recordSent(chatbotThreadKey('user', threadId), id);
      }
    } finally {
      if (pending.candidates.size > 0) noteManualReply(active);
      active.pendingEcho = undefined;
    }
    return messageId;
  }

  private requestRosterRefresh(accountId: string, instance: ZaloInstance, immediate = false): void {
    if (this.shuttingDown || !this.canSendChatbotReply(accountId, instance)) return;
    this.rosterRequested.add(accountId);
    if (this.rosterTimers.has(accountId) || this.rosterRunning.has(accountId)) return;
    const timer = setTimeout(() => {
      this.rosterTimers.delete(accountId);
      void this.refreshRoster(accountId, instance);
    }, immediate ? 0 : 500);
    timer.unref();
    this.rosterTimers.set(accountId, timer);
  }

  private async refreshRoster(accountId: string, instance: ZaloInstance): Promise<void> {
    const deployment = personalZaloChatbotConfig();
    if (!deployment || !this.canSendChatbotReply(accountId, instance)) return;
    this.rosterRunning.add(accountId);
    this.rosterRequested.delete(accountId);
    try {
      const account = await this.store.getAccount(accountId);
      if (!this.chatbotAccountMatches(account, account?.zaloUid || '') || !await probeRoster(account, deployment) ||
          !this.canSendChatbotReply(accountId, instance)) return;
      const snapshot = await this.captureRoster(accountId);
      const current = await this.store.getAccount(accountId);
      if (!this.canSendChatbotReply(accountId, instance) || !this.chatbotAccountMatches(current, snapshot.account_external_id) ||
          current.tenantId !== account.tenantId || current.channelId !== account.channelId ||
          current.importSecret !== account.importSecret) return;
      await pushRosterSnapshot(current, snapshot, deployment);
    } catch (error) {
      logger.warn(`[zalo:${accountId}] roster refresh failed`, error);
    } finally {
      this.rosterRunning.delete(accountId);
      const current = this.instances.get(accountId);
      if (current && this.rosterRequested.has(accountId)) this.requestRosterRefresh(accountId, current);
    }
  }

  private requestRosterDelta(
    accountId: string,
    ownId: string,
    instance: ZaloInstance,
    delta: RosterDelta,
  ): void {
    if (this.shuttingDown || delta.threadId === ownId || !this.canSendChatbotReply(accountId, instance)) return;
    const key = `${delta.kind}:${accountId}:${delta.threadId}`;
    if (this.rosterDeltasInFlight.has(key) || this.rosterDeltasInFlight.size >= maxRosterDeltasInFlight) return;
    this.rosterDeltasInFlight.add(key);
    const operation = this.pushRosterDelta(accountId, ownId, instance, delta)
      .catch((error) => {
        // The bounded periodic roster reconciliation remains the fallback for
        // a missed socket event or a failed delta delivery.
        logger.warn(`[zalo:${accountId}] ${delta.kind} delivery failed; periodic roster will reconcile`, error);
      })
      .finally(() => { this.rosterDeltasInFlight.delete(key); });
    void this.trackOperation(operation);
  }

  private async pushRosterDelta(
    accountId: string,
    ownId: string,
    instance: ZaloInstance,
    delta: RosterDelta,
  ): Promise<void> {
    const deployment = personalZaloChatbotConfig();
    if (!deployment || !this.canSendChatbotReply(accountId, instance)) return;
    const account = await this.store.getAccount(accountId);
    if (!this.canSendChatbotReply(accountId, instance) || !this.chatbotAccountMatches(account, ownId) ||
        delta.threadId === account.accountExternalId) return;
    const type = delta.kind === 'friend-added' ? 'user' : 'group';
    const cachedName = cachedRosterThreadName(account, type, delta.threadId);
    const name = delta.kind === 'group-joined'
      ? normalizeRosterDisplayName(delta.displayName, delta.threadId)
        ?? normalizeRosterDisplayName(instance.rosterGroupNames?.get(delta.threadId), delta.threadId) ?? cachedName
      : cachedName;
    const needsName = type === 'user'
      ? await pushFriendAddedObservation(account, delta.threadId, delta.observedAt, deployment, name)
      : await pushGroupJoinedObservation(account, delta.threadId, name, delta.observedAt, deployment);
    if (!this.canSendChatbotReply(accountId, instance)) return;
    if (type === 'group' && name) (instance.rosterGroupNames ??= new Map()).set(delta.threadId, name);
    if (needsName && !name) {
      const { id, tenantId, channelId, accountExternalId, importSecret } = account;
      this.queueRosterNameLookup({ id, tenantId, channelId, accountExternalId, importSecret }, instance, type, delta, deployment);
    }
  }

  private queueRosterNameLookup(
    binding: RosterAccountBinding,
    instance: ZaloInstance,
    type: ThreadType,
    { threadId, observedAt }: RosterDelta,
    deployment: PersonalZaloChatbotConfig,
  ): void {
    const key = `${binding.id}:${type}:${threadId}:${observedAt}`;
    if (this.rosterNameLookups.has(key) || this.rosterNameLookups.size >= maxRosterNameLookups) return;
    this.rosterNameLookups.add(key);
    const previous = this.rosterNameQueues.get(binding.id) ?? Promise.resolve();
    const operation = previous.then(async () => {
      // Leave time for the Zalo read and CRM write before the observation expires.
      const now = Date.now();
      if ((instance.rosterNameCooldownUntil ?? 0) > now || now - Date.parse(observedAt) > maxRosterNameLookupAgeMs) return;
      if (!await this.currentRosterLookupAccount(binding, instance)) return;
      let name: string | undefined;
      try {
        name = await lookupRosterDisplayName(instance.api, type, threadId);
      } catch (error) {
        // The SDK represents HTTP 429 as text and API errors with a code. A timed
        // out SDK request can still be running, so also pause on that path.
        if (error instanceof Error && (error.message === 'zalo_roster_timeout' || /\b429\b/.test(error.message) ||
            ('code' in error && (error.code === 429 || error.code === '429')))) {
          instance.rosterNameCooldownUntil = Date.now() + rosterNameRateLimitCooldownMs;
        }
        return;
      }
      if (!name) return;
      const latest = await this.currentRosterLookupAccount(binding, instance);
      if (!latest) return;
      await pushRosterDisplayName(latest, type, threadId, name, observedAt, deployment);
      if (type === 'group' && this.canSendChatbotReply(binding.id, instance)) {
        const names = instance.rosterGroupNames ??= new Map();
        if (!names.has(threadId)) names.set(threadId, name);
      }
    }).catch((error) => {
      logger.warn(`[zalo:${binding.id}] approval display name update failed`, error);
    }).finally(() => {
      this.rosterNameLookups.delete(key);
      if (this.rosterNameQueues.get(binding.id) === operation) this.rosterNameQueues.delete(binding.id);
    });
    this.rosterNameQueues.set(binding.id, operation);
    void this.trackOperation(operation);
  }

  private async currentRosterLookupAccount(binding: RosterAccountBinding, instance: ZaloInstance): Promise<GatewayAccountRecord | undefined> {
    if (this.shuttingDown || !this.canSendChatbotReply(binding.id, instance)) return;
    const account = await this.store.getAccount(binding.id);
    if (this.shuttingDown || !this.canSendChatbotReply(binding.id, instance) ||
        !this.chatbotAccountMatches(account, binding.accountExternalId) || account.tenantId !== binding.tenantId ||
        account.channelId !== binding.channelId || account.importSecret !== binding.importSecret) return;
    return account;
  }

  private clearRosterRefresh(accountId: string): void {
    clearInterval(this.rosterIntervals.get(accountId));
    clearTimeout(this.rosterTimers.get(accountId));
    this.rosterIntervals.delete(accountId);
    this.rosterTimers.delete(accountId);
    this.rosterRequested.delete(accountId);
  }

  async healthSnapshot(): Promise<PoolHealthSnapshot> {
    const accounts = await this.store.listAccounts();
    const statuses = accounts.map((account) => account.status);
    const turns = accounts.flatMap((account) => Object.values(account.chatbotTurns || {}));
    const instances = [...this.instances.values()];
    return {
      shuttingDown: this.shuttingDown,
      totalAccounts: accounts.length,
      connectedAccounts: instances.filter((instance) =>
        instance.status === 'connected' && instance.listenerOpened === true && !instance.listenerClosed).length,
      connectingAccounts: statuses.filter((status) => status === 'connecting').length,
      disconnectedAccounts: statuses.filter((status) => status === 'disconnected').length,
      qrPendingAccounts: statuses.filter((status) => status === 'qr_pending').length,
      scheduledReconnects: this.reconnectTimers.size,
      activeChatbotTurns: [...this.instances.values()].reduce(
        (total, instance) => total + (instance.chatbot?.threads.size ?? 0),
        0,
      ),
      queuedChatbotTurns: turns.filter(isOpenChatbotTurn).length,
      unknownChatbotTurns: turns.filter((turn) => turn.status === 'unknown').length,
      failedChatbotTurns: turns.filter((turn) => turn.status === 'failed' || turn.status === 'expired').length,
    };
  }

  async shutdown(timeoutMs: number): Promise<void> {
    this.shuttingDown = true;
    for (const timer of this.rosterIntervals.values()) clearInterval(timer);
    this.rosterIntervals.clear();
    for (const timer of this.rosterTimers.values()) clearTimeout(timer);
    this.rosterTimers.clear();
    this.connectionAttempts.clear();
    for (const timer of this.reconnectTimers.values()) clearTimeout(timer);
    this.reconnectTimers.clear();
    const instances = [...this.instances.entries()];
    this.instances.clear();
    for (const [accountId, instance] of instances) {
      // Removing the instance defers unsent durable turns for recovery.
      // Manual cancellation would discard those turns during a normal deploy.
      this.stopInstance(accountId, instance);
    }

    const pending = Promise.allSettled([...this.pendingOperations]);
    if (timeoutMs <= 0) return;
    let timer: ReturnType<typeof setTimeout> | undefined;
    await Promise.race([
      pending,
      new Promise<void>((resolve) => { timer = setTimeout(resolve, timeoutMs); }),
    ]);
    if (timer) clearTimeout(timer);
  }

  private async handleDisconnect(accountId: string, instance: ZaloInstance, code: number): Promise<void> {
    if (this.shuttingDown || this.instances.get(accountId) !== instance) return;
    this.clearRosterRefresh(accountId);
    instance.status = 'disconnected';
    await this.store.setAccountRuntime(accountId, {
      status: 'disconnected',
    });
    if (this.shuttingDown || this.instances.get(accountId) !== instance) return;

    if (!instance.listenerOpened || !retryableCloseCodes.has(code)) {
      instance.status = 'qr_pending';
      await this.store.setAccountRuntime(accountId, {
        status: 'qr_pending',
        sessionData: undefined,
        lastError: `listener_closed_${code}_qr_required`,
      });
      if (this.shuttingDown || this.instances.get(accountId) !== instance) return;
      this.clearReconnectTimer(accountId);
      return;
    }

    const now = Date.now();
    const history = (this.disconnectHistory.get(accountId) || []).filter((value) => now - value < 5 * 60_000);
    history.push(now);
    this.disconnectHistory.set(accountId, history);

    if (history.length >= 5) {
      await this.store.setAccountRuntime(accountId, {
        status: 'qr_pending',
        sessionData: undefined,
        lastError: 'session_unstable_qr_required',
      });
      if (this.shuttingDown || this.instances.get(accountId) !== instance) return;
      instance.status = 'qr_pending';
      this.clearReconnectTimer(accountId);
      this.disconnectHistory.delete(accountId);
      return;
    }

    this.clearReconnectTimer(accountId);
    const timer = setTimeout(() => {
      this.reconnectTimers.delete(accountId);
      if (this.shuttingDown || this.instances.get(accountId) !== instance || instance.status !== 'disconnected') return;
      const reconnect = async () => {
        try {
          const account = await this.store.getAccount(accountId);
          if (!account?.sessionData?.imei || this.instances.get(accountId) !== instance) return;
          await this.reconnect(accountId, account.sessionData);
        } catch (error) {
          logger.warn(`[zalo:${accountId}] scheduled reconnect failed`, error);
        }
      };
      void reconnect();
    }, 30_000);
    this.reconnectTimers.set(accountId, timer);
  }

  private replaceInstance(accountId: string, next: ZaloInstance): void {
    const previous = this.instances.get(accountId);
    this.clearRosterRefresh(accountId);
    this.clearReconnectTimer(accountId);
    this.instances.set(accountId, next);
    this.stopInstance(accountId, previous);
  }

  private stopInstance(accountId: string, instance?: ZaloInstance): void {
    clearTimeout(instance?.profileRefreshTimer);
    clearTimeout(instance?.chatbot?.collectionTimer);
    clearTimeout(instance?.chatbot?.internbotRetryTimer);
    if (!instance?.api?.listener) return;
    try {
      instance.api.listener.stop();
    } catch (error) {
      logger.warn(`[zalo:${accountId}] listener stop failed`, error);
    }
  }

  private clearReconnectTimer(accountId: string): void {
    const timer = this.reconnectTimers.get(accountId);
    if (timer) clearTimeout(timer);
    this.reconnectTimers.delete(accountId);
  }

  private startConnection(
    accountId: string,
    kind: 'qr' | 'reconnect',
    connect: (generation: number) => Promise<void>,
  ): Promise<void> {
    if (this.shuttingDown) return Promise.resolve();
    const existing = this.connectionAttempts.get(accountId);
    if (existing?.kind === kind) return existing.promise;

    const generation = (this.connectionGenerations.get(accountId) ?? 0) + 1;
    this.connectionGenerations.set(accountId, generation);
    this.clearReconnectTimer(accountId);
    const promise = this.trackOperation(connect(generation));
    this.connectionAttempts.set(accountId, { kind, promise });
    void promise.then(
      () => {
        if (this.connectionAttempts.get(accountId)?.promise === promise) this.connectionAttempts.delete(accountId);
      },
      () => {
        if (this.connectionAttempts.get(accountId)?.promise === promise) this.connectionAttempts.delete(accountId);
      },
    );
    return promise;
  }

  private isCurrentGeneration(accountId: string, generation: number): boolean {
    return !this.shuttingDown && this.connectionGenerations.get(accountId) === generation;
  }

  private trackOperation<T>(operation: Promise<T>): Promise<T> {
    this.pendingOperations.add(operation);
    const cleanup = () => { this.pendingOperations.delete(operation); };
    void operation.then(cleanup, cleanup);
    return operation;
  }
}

async function getOwnProfile(
  api: { getUserInfo(userId: string): Promise<{ changed_profiles?: Record<string, ZaloProfile> } | undefined> },
  ownId: string,
): Promise<ZaloProfile | undefined> {
  const profiles = (await api.getUserInfo(ownId))?.changed_profiles;
  return profiles?.[ownId] ?? profiles?.[`${ownId}_0`];
}

function chatbotThreadKey(threadType: IncomingGatewayMessage['threadType'], threadId: string, senderUid = ''): string {
  if (threadType === 'group' && senderUid) return `group:${threadId}:${senderUid}`;
  return `${threadType}:${threadId}`;
}

/** The turn has not ended: it is collected, waits for its place, or runs. */
function isOpenChatbotTurn(turn: GatewayChatbotTurnRecord): boolean {
  return isQueuedChatbotTurn(turn) || ['captured', 'processing', 'collecting', 'sending'].includes(turn.status);
}

function isQueuedChatbotTurn(turn: GatewayChatbotTurnRecord): boolean {
  return turn.status === 'pending' || turn.status === 'ready' || turn.status === 'internbot_ready';
}

function storeInternbotReply(reply: PersonalZaloInternbotReply, includeImages = true): GatewayInternbotReply {
  return {
    groupId: reply.groupId,
    ...(reply.workEventReceipt && { workEventReceipt: true }),
    content: storeChatbotReply({ reply: reply.text, deliveryToken: reply.token, images: reply.images }, includeImages),
  };
}

function restoreInternbotReply(reply: GatewayInternbotReply): PersonalZaloInternbotReply | undefined {
  const { reply: text, deliveryToken: token, images } = restoreChatbotReply(reply.content);
  if (!token) return undefined;
  return {
    groupId: reply.groupId, text, token,
    ...(reply.workEventReceipt && { workEventReceipt: true }),
    images: images?.flatMap((image) => image.deliveryToken ? [{ ...image, deliveryToken: image.deliveryToken }] : []),
  };
}

function storeChatbotReply(reply: PersonalZaloChatbotReply, includeImages = true): GatewayChatbotReply {
  const images = includeImages ? reply.images?.filter((image) => !image.ephemeral) : undefined;
  return {
    reply: reply.reply,
    deliveryToken: reply.deliveryToken,
    deliveryReceipt: reply.deliveryReceipt,
    images: images?.length ? images.map((image) => ({
      filename: image.filename,
      mediaType: image.filename.toLowerCase().endsWith('.png') ? 'image/png' : 'image/jpeg',
      width: image.width,
      height: image.height,
      dataBase64: image.data.toString('base64'),
      deliveryToken: image.deliveryToken,
    })) : undefined,
  };
}

function restoreChatbotReply(reply: GatewayChatbotReply): PersonalZaloChatbotReply {
  return {
    reply: reply.reply,
    deliveryToken: reply.deliveryToken,
    deliveryReceipt: reply.deliveryReceipt,
    images: reply.images?.map((image) => ({
      filename: image.filename as `${string}.${string}`,
      width: image.width,
      height: image.height,
      data: Buffer.from(image.dataBase64, 'base64'),
      deliveryToken: image.deliveryToken,
    })),
  };
}
