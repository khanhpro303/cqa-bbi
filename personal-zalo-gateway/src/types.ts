export type ThreadType = 'user' | 'group';
export type AccountStatus = 'connected' | 'disconnected' | 'qr_pending' | 'connecting';
export type SenderType = 'customer' | 'agent' | 'system';

export interface SessionData {
  cookie: unknown;
  imei: string;
  userAgent: string;
}

export interface GatewayAttachment {
  type: string;
  url?: string;
  name?: string;
  localPath?: string;
}

export interface ZaloReplyReference {
  messageId: string;
  text?: string;
  // Kept inside the gateway so an unverified native preview from the logged-in
  // account cannot put private bot output back into an AI request.
  ownerId?: string;
}

export interface GatewayMessageRecord {
  externalId: string;
  senderType: SenderType;
  senderName: string;
  content: string;
  contentType: string;
  attachments: GatewayAttachment[];
  sentAt: string;
  rawData: Record<string, unknown>;
  syncedAt?: string;
  // Sent while the CQA channel was off. syncedAt is set too, so nothing waits
  // to send it, but CQA never received it.
  importSkipped?: true;
  deletedAt?: string;
  historyOnly?: boolean;
}

export interface GatewayConversationRecord {
  externalId: string;
  threadType: ThreadType;
  externalUserId: string;
  customerName: string;
  // Of a group: the same for every account in it, unlike externalId.
  globalId?: string;
  lastMessageAt: string;
  metadata: Record<string, unknown>;
  messages: Record<string, GatewayMessageRecord>;
  messageOrder: string[];
  reconciliationReplyDigests?: Record<string, true>;
  pending: boolean;
  lastSyncedAt?: string;
}

export interface GatewayAccountRecord {
  id: string;
  tenantId: string;
  channelId: string;
  importEndpoint: string;
  importSecret: string;
  accountExternalId: string;
  status: AccountStatus;
  displayName: string;
  avatarUrl?: string;
  zaloUid?: string;
  // This person's ID in every account's eyes. zaloUid is only their own view.
  zaloGlobalId?: string;
  qrImage?: string;
  qrGeneratedAt?: string;
  sessionData?: SessionData;
  lastError?: string;
  lastImportedAt?: string;
  // Set when CQA rejects imports for this account's tenant/channel (the
  // channel was deleted or is no longer a personal Zalo import channel).
  // Scheduled sync skips the account until it is saved again (re-pointed by
  // CQA) or a manual sync succeeds.
  syncBlockedReason?: string;
  syncBlockedAt?: string;
  createdAt: string;
  updatedAt: string;
  threads: Record<string, GatewayConversationRecord>;
  chatbotTurns?: Record<string, GatewayChatbotTurnRecord>;
  // Latest verified hands-on reply by the logged-in Zalo account, keyed by
  // `${threadType}:${threadId}`. This survives restarts so delayed notices do
  // not race a reply that happened before the gateway restarted.
  manualChatbotRepliesAt?: Record<string, string>;
  orderDraftDeliveries?: Record<string, GatewayOrderDraftDeliveryRecord>;
  // Scheduled reconciliation files ("Gửi đối soát định kỳ" jobs), by the
  // delivery id CQA derives from job, day, customer and destination.
  scheduledFileDeliveries?: Record<string, GatewayOrderDraftDeliveryRecord>;
}

export interface GatewayOrderDraftDeliveryRecord {
  digest: string;
  status: 'sending' | 'sent' | 'unknown';
  messageId?: string;
  attemptOwner: string;
  createdAt: string;
  updatedAt: string;
}

export type GatewayChatbotTurnStatus = 'captured' | 'pending' | 'processing' | 'collecting' | 'ready' | 'internbot_ready' | 'sending' | 'internbot_receipt' | 'unknown' | 'failed' | 'expired';

export interface GatewayChatbotReplyImage {
  filename: string;
  mediaType: 'image/png' | 'image/jpeg';
  width: number;
  height: number;
  dataBase64: string;
  deliveryToken?: string;
}

export interface GatewayChatbotReply {
  reply: string;
  deliveryToken?: string;
  images?: GatewayChatbotReplyImage[];
  deliveryReceipt?: string;
}

export interface GatewayInternbotReply {
  groupId: string;
  workEventReceipt?: boolean;
  content: GatewayChatbotReply;
}

export interface PersonalReconciliationDelivery {
  tenantId: string;
  channelId: string;
  accountExternalId: string;
  threadType: ThreadType;
  threadId: string;
  senderId: string;
  messageId: string;
  grantId: string;
  filename: `${string}.pdf`;
  pdf: Buffer;
  expiresAt: number;
}

export interface PersonalReconciliationReplyDelivery {
  tenantId: string;
  channelId: string;
  accountExternalId: string;
  threadType: ThreadType;
  threadId: string;
  senderId: string;
  messageId: string;
  grantId: string;
  reply: string;
  expiresAt: number;
}

export interface GatewayChatbotTurnRecord {
  message: IncomingGatewayMessage;
  // Internbot keeps the durable record under the first message's key while
  // `message` advances to the latest member, which is the request anchor.
  internbotTurnMessages?: IncomingGatewayMessage[];
  internbotCollectUntil?: string;
  internbotCollectBy?: string;
  turnCollectionMode?: 'chatbot' | 'internbot';
  turnImmediateKeywords?: string[];
  // What the bot answers to: saying it ends the wait for staff to go first.
  turnCallNames?: string[];
  tenantId: string;
  channelId: string;
  accountExternalId: string;
  status: GatewayChatbotTurnStatus;
  reply?: GatewayChatbotReply;
  internbotReply?: GatewayInternbotReply;
  internbotDeliveryRetryAt?: number;
  manuallyAnswered?: boolean;
  reconciliationDeliveryStarted?: boolean;
  lastError?: string;
  createdAt: string;
  updatedAt: string;
}

export interface GatewayStoreShape {
  accounts: Record<string, GatewayAccountRecord>;
}

export interface IncomingGatewayMessage {
  senderUid: string;
  senderName: string;
  content: string;
  contentType: string;
  msgId: string;
  timestamp: number;
  isSelf: boolean;
  threadId: string;
  threadType: ThreadType;
  groupName?: string;
  senderGlobalId?: string;
  groupGlobalId?: string;
  // Set when stored: the channel whose own Zalo account wrote this message,
  // when that is another account of the same workspace, and that account: the
  // channel may have signed in with another one since.
  senderChannelId?: string;
  senderAccountId?: string;
  mentions?: { uid: string; pos: number; len: number }[];
  attachments?: GatewayAttachment[];
  rawData?: Record<string, unknown>;
  sourceContentIsString?: boolean;
  sourceTimestampIsValid?: boolean;
  persistedContent?: string;
  zaloReply?: ZaloReplyReference;
}

export interface SyncBatchMessage {
  external_id: string;
  sender_type: SenderType;
  sender_name: string;
  content: string;
  content_type: string;
  attachments: GatewayAttachment[];
  sent_at: string;
  raw_data: Record<string, unknown>;
}

export interface SyncBatchConversation {
  conversation: {
    external_id: string;
    thread_type: ThreadType;
    external_user_id: string;
    customer_name: string;
    last_message_at: string;
    metadata: Record<string, unknown>;
  };
  messages: SyncBatchMessage[];
  threadKey: string;
}

export interface AccountSyncBatch {
  account: GatewayAccountRecord;
  conversations: SyncBatchConversation[];
}

export interface UpsertAccountInput {
  tenantId: string;
  channelId: string;
  importEndpoint: string;
  importSecret: string;
  accountExternalId?: string;
  displayName?: string;
}
