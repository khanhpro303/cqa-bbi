import { createHash } from 'node:crypto';
import type { FastifyInstance } from 'fastify';
import type { GatewayStore } from '../store/file-store.js';
import type { GroupUnverified, RosterBlocked, ZaloAccountPool } from '../zalo/account-pool.js';

const zaloId = /^\d{1,64}$/;
const deliveryId = /^[0-9a-f]{64}$/;
const pngFilename = /^[\p{L}\p{N}_-][^<>:"/\\|?*\p{Cc}]{0,159}\.png$/u;
const pngSignature = Buffer.from([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a]);
const maxImageBytes = 2 << 20;
const maxEncodedImageLength = Math.ceil(maxImageBytes / 3) * 4;

interface OrderDraftBody {
  tenantId?: unknown;
  channelId?: unknown;
  accountExternalId?: unknown;
  groupId?: unknown;
  userId?: unknown;
  deliveryId?: unknown;
  filename?: unknown;
  imageBase64?: unknown;
  caption?: unknown;
  staffMemberIds?: unknown;
  botChannels?: unknown;
}

export function registerInternbotOrderDraftRoute(
  app: FastifyInstance,
  store: GatewayStore,
  pool: ZaloAccountPool,
): void {
  registerReceiptRoute(app, store, pool, '/api/v1/accounts/:accountId/orders/receipt', false);
}

export function registerStaffNotificationRoutes(
  app: FastifyInstance,
  store: GatewayStore,
  pool: ZaloAccountPool,
): void {
  registerReceiptRoute(app, store, pool, '/api/v1/accounts/:accountId/staff/receipt', true);
  registerNoticeRoute(app, store, pool, '/api/v1/accounts/:accountId/staff/notice', true);
}

function registerReceiptRoute(
  app: FastifyInstance,
  store: GatewayStore,
  pool: ZaloAccountPool,
  path: string,
  staffOnly: boolean,
): void {
  app.post(path, { bodyLimit: 3 << 20 }, async (request, reply) => {
    const { accountId } = request.params as { accountId: string };
    const decoded = decodeOrderDraftBody((request.body ?? {}) as OrderDraftBody, staffOnly);
    if (!decoded) return reply.status(400).send({ error: 'invalid_internbot_order_draft' });

    const account = await store.getAccount(accountId);
    if (!account) return reply.status(404).send({ error: 'account_not_found' });
    if (account.tenantId !== decoded.tenantId || account.channelId !== decoded.channelId ||
        account.accountExternalId !== decoded.accountExternalId) {
      return reply.status(409).send({ error: 'account_binding_mismatch' });
    }

    let outcome;
    try {
      outcome = await pool.sendInternbotOrderDraft(accountId, decoded, () => reply.raw.destroyed);
    } catch {
      return reply.status(503).send({ error: 'order_draft_transport_unavailable' });
    }
    if (typeof outcome === 'object') return reply.status(heldNoticeStatus(outcome)).send(heldNoticeBody(outcome));
    switch (outcome) {
      case 'sent':
        return reply.status(204).send();
      case 'in_progress':
        return reply.status(202).send({ status: 'delivery_in_progress' });
      case 'binding_mismatch':
        return reply.status(409).send({ error: 'account_binding_mismatch' });
      case 'group_absent':
        return reply.status(409).send({ error: 'supervisor_group_unavailable' });
      case 'delivery_conflict':
        return reply.status(409).send({ error: 'delivery_id_conflict' });
      case 'unknown':
        return reply.status(422).send({ error: 'order_draft_delivery_unknown' });
      case 'unavailable':
        return reply.status(503).send({ error: 'account_not_connected' });
      case 'roster_unavailable':
        return reply.status(503).send({ error: 'supervisor_roster_unavailable' });
    }
  });
}

const maxListedMembers = 10;

function heldNoticeStatus({ outcome }: GroupUnverified | RosterBlocked): number {
  return outcome === 'group_unverified' ? 409 : 503;
}

// Says what held a staff notice back, so the person who set it up knows what to
// do: which accounts to link or remove, or why the members cannot be read.
function heldNoticeBody(held: GroupUnverified | RosterBlocked) {
  if (held.outcome === 'roster_blocked') return { error: 'group_roster_unavailable', reason: held.reason };
  const { members } = held;
  return {
    error: 'group_members_unverified',
    total: members.length,
    members: members.slice(0, maxListedMembers).map(({ id, name }) => ({ id, name: Array.from(name).slice(0, 80).join('') })),
  };
}

interface OrderNoticeBody {
  tenantId?: unknown;
  channelId?: unknown;
  accountExternalId?: unknown;
  groupId?: unknown;
  userId?: unknown;
  deliveryId?: unknown;
  text?: unknown;
  staffMemberIds?: unknown;
  botChannels?: unknown;
}

const maxNoticeCharacters = 4_000;

// Text notices about an order (for example "your order is on its way"),
// sent to the same groups and with the same once-only delivery ids as
// receipts.
export function registerOrderNoticeRoute(
  app: FastifyInstance,
  store: GatewayStore,
  pool: ZaloAccountPool,
): void {
  registerNoticeRoute(app, store, pool, '/api/v1/accounts/:accountId/orders/notice', false);
}

function registerNoticeRoute(
  app: FastifyInstance,
  store: GatewayStore,
  pool: ZaloAccountPool,
  path: string,
  staffOnly: boolean,
): void {
  app.post(path, { bodyLimit: 64 << 10 }, async (request, reply) => {
    const { accountId } = request.params as { accountId: string };
    const decoded = decodeOrderNoticeBody((request.body ?? {}) as OrderNoticeBody, staffOnly);
    if (!decoded) return reply.status(400).send({ error: 'invalid_order_notice' });

    const account = await store.getAccount(accountId);
    if (!account) return reply.status(404).send({ error: 'account_not_found' });
    if (account.tenantId !== decoded.tenantId || account.channelId !== decoded.channelId ||
        account.accountExternalId !== decoded.accountExternalId) {
      return reply.status(409).send({ error: 'account_binding_mismatch' });
    }

    let outcome;
    let messageId = '';
    try {
      outcome = await pool.sendInternbotOrderDraft(accountId, decoded, () => reply.raw.destroyed, (id) => { messageId = id; });
    } catch {
      return reply.status(503).send({ error: 'order_notice_transport_unavailable' });
    }
    if (typeof outcome === 'object') return reply.status(heldNoticeStatus(outcome)).send(heldNoticeBody(outcome));
    switch (outcome) {
      case 'sent':
        if (messageId) reply.header('x-zalo-message-id', messageId);
        return reply.status(204).send();
      case 'in_progress':
        return reply.status(202).send({ status: 'delivery_in_progress' });
      case 'binding_mismatch':
        return reply.status(409).send({ error: 'account_binding_mismatch' });
      case 'group_absent':
        return reply.status(409).send({ error: 'group_unavailable' });
      case 'delivery_conflict':
        return reply.status(409).send({ error: 'delivery_id_conflict' });
      case 'unknown':
        return reply.status(422).send({ error: 'order_notice_delivery_unknown' });
      case 'unavailable':
        return reply.status(503).send({ error: 'account_not_connected' });
      case 'roster_unavailable':
        return reply.status(503).send({ error: 'group_roster_unavailable' });
    }
  });
}

// orderThread reads the destination: a group (groupId) or, for a private
// notice to a CRM group's owner, one person (userId). Exactly one is set.
// The user kind enters the digest; group digests stay as they were.
function orderThread(body: { groupId?: unknown; userId?: unknown; accountExternalId?: unknown }) {
  const hasGroup = body.groupId !== undefined;
  const hasUser = body.userId !== undefined;
  if (hasGroup === hasUser) return null;
  const threadId = hasGroup ? body.groupId : body.userId;
  if (typeof threadId !== 'string' || !zaloId.test(threadId) || threadId === body.accountExternalId) return null;
  return { threadType: hasUser ? 'user' as const : 'group' as const, threadId };
}

function staffMemberIds(body: { staffMemberIds?: unknown; accountExternalId?: unknown }, group: boolean): string[] | null {
  if (!group || !Array.isArray(body.staffMemberIds) || body.staffMemberIds.length === 0 || body.staffMemberIds.length > 1_000 ||
      body.staffMemberIds.some((id) => typeof id !== 'string' || !zaloId.test(id) || id === body.accountExternalId) ||
      new Set(body.staffMemberIds).size !== body.staffMemberIds.length) return null;
  return [...body.staffMemberIds].sort();
}

export function botChannels(raw: unknown): Map<string, string> | undefined {
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return;
  const bindings = new Map<string, string>();
  for (const [channel, uid] of Object.entries(raw)) {
    if (channel && typeof uid === 'string' && zaloId.test(uid)) bindings.set(channel, uid);
  }
  return bindings;
}

export function decodeOrderNoticeBody(body: OrderNoticeBody, staffOnly = false) {
  const thread = orderThread(body);
  const staff = staffOnly ? staffMemberIds(body, thread?.threadType === 'group') : undefined;
  if (!thread || (staffOnly && !staff) ||
      typeof body.tenantId !== 'string' || body.tenantId.length < 1 || body.tenantId.length > 128 ||
      typeof body.channelId !== 'string' || body.channelId.length < 1 || body.channelId.length > 128 ||
      typeof body.accountExternalId !== 'string' || !zaloId.test(body.accountExternalId) ||
      typeof body.deliveryId !== 'string' || !deliveryId.test(body.deliveryId) ||
      typeof body.text !== 'string' || body.text.trim() !== body.text || !body.text || body.text.includes('\0') ||
      Array.from(body.text).length > maxNoticeCharacters) return null;

  // A notice id must not also name a receipt page: the kind is in the digest.
  const digest = createHash('sha256').update(JSON.stringify({
    kind: 'notice',
    tenantId: body.tenantId,
    channelId: body.channelId,
    accountExternalId: body.accountExternalId,
    groupId: thread.threadId,
    deliveryId: body.deliveryId,
    ...(staff ? { staffOnly: true } : {}),
    ...(thread.threadType === 'user' ? { threadType: 'user' } : {}),
  })).digest('hex');
  return {
    tenantId: body.tenantId, channelId: body.channelId, accountExternalId: body.accountExternalId,
    groupId: thread.threadId, threadType: thread.threadType, deliveryId: body.deliveryId, caption: body.text, digest,
    ...(staff ? { staffMemberIds: staff, botChannels: botChannels(body.botChannels) } : {}),
  };
}

function decodeOrderDraftBody(body: OrderDraftBody, staffOnly = false) {
  const thread = orderThread(body);
  const staff = staffOnly ? staffMemberIds(body, thread?.threadType === 'group') : undefined;
  if (!thread || (staffOnly && !staff) ||
      typeof body.tenantId !== 'string' || body.tenantId.length < 1 || body.tenantId.length > 128 ||
      typeof body.channelId !== 'string' || body.channelId.length < 1 || body.channelId.length > 128 ||
      typeof body.accountExternalId !== 'string' || !zaloId.test(body.accountExternalId) ||
      typeof body.deliveryId !== 'string' || !deliveryId.test(body.deliveryId) ||
      typeof body.filename !== 'string' || !pngFilename.test(body.filename) ||
      typeof body.caption !== 'string' || body.caption.trim() !== body.caption || !body.caption || body.caption.length > 4_000 ||
      typeof body.imageBase64 !== 'string' || body.imageBase64.length > maxEncodedImageLength ||
      body.imageBase64.length % 4 !== 0 || !/^[A-Za-z0-9+/]+={0,2}$/.test(body.imageBase64)) return null;

  const image = Buffer.from(body.imageBase64, 'base64');
  if (image.length < 24 || image.length > maxImageBytes || image.toString('base64') !== body.imageBase64 ||
      !image.subarray(0, pngSignature.length).equals(pngSignature) || image.toString('ascii', 12, 16) !== 'IHDR') return null;
  const width = image.readUInt32BE(16);
  const height = image.readUInt32BE(20);
  if (width < 1 || height < 1 || width * height > 20_000_000) return null;

  // Deliberately exclude image bytes. Receipt thumbnails can change between
  // retries, while the stable page identity and operator-facing caption do not.
  const digest = createHash('sha256').update(JSON.stringify({
    tenantId: body.tenantId,
    channelId: body.channelId,
    accountExternalId: body.accountExternalId,
    groupId: thread.threadId,
    deliveryId: body.deliveryId,
    filename: body.filename,
    caption: body.caption,
    ...(staff ? { staffOnly: true } : {}),
    ...(thread.threadType === 'user' ? { threadType: 'user' } : {}),
  })).digest('hex');
  return {
    tenantId: body.tenantId, channelId: body.channelId, accountExternalId: body.accountExternalId,
    groupId: thread.threadId, threadType: thread.threadType, deliveryId: body.deliveryId, filename: body.filename, caption: body.caption,
    image, width, height, digest, ...(staff ? { staffMemberIds: staff, botChannels: botChannels(body.botChannels) } : {}),
  };
}
