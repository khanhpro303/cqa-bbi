import { createHash } from 'node:crypto';
import type { FastifyInstance } from 'fastify';
import type { GatewayStore } from '../store/file-store.js';
import type { ZaloAccountPool } from '../zalo/account-pool.js';

const zaloId = /^\d{1,64}$/;
const deliveryId = /^[0-9a-f]{64}$/;
const pngFilename = /^[\p{L}\p{N}_-][^<>:"/\\|?*\p{Cc}]{0,159}\.png$/u;
const pngSignature = Buffer.from([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a]);
const maxImageBytes = 2 << 20;
const maxEncodedImageLength = Math.ceil(maxImageBytes / 3) * 4;
const zaloMessageId = /^\d{1,128}$/;

async function sendNoContentWithMessageId(
  reply: { header(name: string, value: string): unknown; status(code: number): { send(): unknown } },
  store: GatewayStore,
  accountId: string,
  deliveryId: string,
  direct: boolean,
) {
  if (direct) {
    const messageId = (await store.getAccount(accountId))?.orderDraftDeliveries?.[deliveryId]?.messageId ?? '';
    if (zaloMessageId.test(messageId) && /[1-9]/.test(messageId)) reply.header('X-Zalo-Message-Id', messageId);
  }
  return reply.status(204).send();
}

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
}

export function registerInternbotOrderDraftRoute(
  app: FastifyInstance,
  store: GatewayStore,
  pool: ZaloAccountPool,
): void {
  app.post('/api/v1/accounts/:accountId/orders/receipt', { bodyLimit: 3 << 20 }, async (request, reply) => {
    const { accountId } = request.params as { accountId: string };
    const decoded = decodeOrderDraftBody((request.body ?? {}) as OrderDraftBody);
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
    switch (outcome) {
      case 'sent':
        return sendNoContentWithMessageId(reply, store, accountId, decoded.deliveryId, decoded.threadType === 'user');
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

interface OrderNoticeBody {
  tenantId?: unknown;
  channelId?: unknown;
  accountExternalId?: unknown;
  groupId?: unknown;
  userId?: unknown;
  deliveryId?: unknown;
  text?: unknown;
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
  app.post('/api/v1/accounts/:accountId/orders/notice', { bodyLimit: 64 << 10 }, async (request, reply) => {
    const { accountId } = request.params as { accountId: string };
    const decoded = decodeOrderNoticeBody((request.body ?? {}) as OrderNoticeBody);
    if (!decoded) return reply.status(400).send({ error: 'invalid_order_notice' });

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
      return reply.status(503).send({ error: 'order_notice_transport_unavailable' });
    }
    switch (outcome) {
      case 'sent':
        return sendNoContentWithMessageId(reply, store, accountId, decoded.deliveryId, decoded.threadType === 'user');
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

export function decodeOrderNoticeBody(body: OrderNoticeBody) {
  const thread = orderThread(body);
  if (!thread ||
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
    ...(thread.threadType === 'user' ? { threadType: 'user' } : {}),
  })).digest('hex');
  return {
    tenantId: body.tenantId, channelId: body.channelId, accountExternalId: body.accountExternalId,
    groupId: thread.threadId, threadType: thread.threadType, deliveryId: body.deliveryId, caption: body.text, digest,
  };
}

function decodeOrderDraftBody(body: OrderDraftBody) {
  const thread = orderThread(body);
  if (!thread ||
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
    ...(thread.threadType === 'user' ? { threadType: 'user' } : {}),
  })).digest('hex');
  return {
    tenantId: body.tenantId, channelId: body.channelId, accountExternalId: body.accountExternalId,
    groupId: thread.threadId, threadType: thread.threadType, deliveryId: body.deliveryId, filename: body.filename, caption: body.caption,
    image, width, height, digest,
  };
}
