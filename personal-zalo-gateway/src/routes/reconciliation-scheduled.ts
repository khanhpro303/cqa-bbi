import { createHash } from 'node:crypto';
import type { FastifyInstance } from 'fastify';
import type { GatewayStore } from '../store/file-store.js';
import type { ScheduledFileDelivery, ZaloAccountPool } from '../zalo/account-pool.js';
import { isCustomerDebtXLSXFilename, isReconciliationPDFFilename } from '../zalo/helpers.js';

// CQA sends a reconciliation PDF or a customer debt workbook with an optional
// message. Workbooks may only be sent to an authorized customer group.
// Unlike /api/v1/reconciliation/delivery there is no inbound turn: the
// delivery id makes each send happen at most once.

const zaloId = /^\d{1,64}$/;
const deliveryId = /^[0-9a-f]{64}$/;
const maxFileBytes = 5_000_000;
const maxEncodedFileLength = Math.ceil(maxFileBytes / 3) * 4;
const pdfSignature = Buffer.from('%PDF-');
const xlsxZipSignature = Buffer.from([0x50, 0x4b, 0x03, 0x04]);
const maxMessageCharacters = 2_000;
const requestLifetimeSeconds = 120;

interface ScheduledBody {
  tenantId?: unknown;
  channelId?: unknown;
  accountExternalId?: unknown;
  threadType?: unknown;
  threadId?: unknown;
  deliveryId?: unknown;
  filename?: unknown;
  pdfBase64?: unknown;
  xlsxBase64?: unknown;
  message?: unknown;
  issuedAt?: unknown;
}

export function registerScheduledReconciliationRoute(app: FastifyInstance, store: GatewayStore, pool: ZaloAccountPool): void {
  app.post('/api/v1/accounts/:accountId/reconciliation/scheduled', { bodyLimit: maxEncodedFileLength + 16_384 }, async (request, reply) => {
    const { accountId } = request.params as { accountId: string };
    const decoded = decodeScheduledBody((request.body ?? {}) as ScheduledBody);
    if (!decoded) return reply.status(400).send({ error: 'invalid_scheduled_reconciliation' });

    const account = await store.getAccount(accountId);
    if (!account) return reply.status(404).send({ error: 'account_not_found' });
    if (account.tenantId !== decoded.tenantId || account.channelId !== decoded.channelId ||
        account.accountExternalId !== decoded.accountExternalId) {
      return reply.status(409).send({ error: 'account_binding_mismatch' });
    }

    let outcome;
    try {
      outcome = await pool.sendScheduledFile(accountId, decoded, () => reply.raw.destroyed);
    } catch {
      return reply.status(503).send({ error: 'scheduled_transport_unavailable' });
    }
    switch (outcome) {
      case 'sent':
        return reply.status(200).send({ status: 'sent' });
      case 'in_progress':
        return reply.status(202).send({ status: 'delivery_in_progress' });
      case 'binding_mismatch':
        return reply.status(409).send({ error: 'account_binding_mismatch' });
      case 'group_absent':
        return reply.status(409).send({ error: 'group_unavailable' });
      case 'delivery_conflict':
        return reply.status(409).send({ error: 'delivery_id_conflict' });
      case 'unknown':
        return reply.status(422).send({ error: 'scheduled_delivery_unknown' });
      case 'roster_unavailable':
        return reply.status(503).send({ error: 'group_roster_unavailable' });
      case 'unavailable':
        return reply.status(503).send({ error: 'account_not_connected' });
    }
  });
}

export function decodeScheduledBody(body: ScheduledBody, now = Date.now()): ScheduledFileDelivery | null {
  const workbook = body.xlsxBase64 !== undefined;
  const encoded = workbook ? body.xlsxBase64 : body.pdfBase64;
  if (typeof body.tenantId !== 'string' || body.tenantId.length < 1 || body.tenantId.length > 128 ||
      typeof body.channelId !== 'string' || body.channelId.length < 1 || body.channelId.length > 128 ||
      typeof body.accountExternalId !== 'string' || !zaloId.test(body.accountExternalId) ||
      (body.threadType !== 'user' && body.threadType !== 'group') ||
      typeof body.threadId !== 'string' || !zaloId.test(body.threadId) || body.threadId === body.accountExternalId ||
      typeof body.deliveryId !== 'string' || !deliveryId.test(body.deliveryId) ||
      typeof body.filename !== 'string' ||
      (workbook ? body.pdfBase64 !== undefined || body.threadType !== 'group' || !isCustomerDebtXLSXFilename(body.filename)
        : !isReconciliationPDFFilename(body.filename)) ||
      typeof body.message !== 'string' || body.message.trim() !== body.message || body.message.includes('\0') ||
      Array.from(body.message).length > maxMessageCharacters ||
      typeof body.issuedAt !== 'number' || !Number.isInteger(body.issuedAt) ||
      body.issuedAt * 1_000 > now + 5_000 || (body.issuedAt + requestLifetimeSeconds) * 1_000 <= now ||
      typeof encoded !== 'string' || encoded.length > maxEncodedFileLength ||
      encoded.length % 4 !== 0 || !/^[A-Za-z0-9+/]+={0,2}$/.test(encoded)) return null;

  const file = Buffer.from(encoded, 'base64');
  const signature = workbook ? xlsxZipSignature : pdfSignature;
  if (file.length > maxFileBytes || file.toString('base64') !== encoded ||
      !file.subarray(0, signature.length).equals(signature)) return null;

  // The file bytes and the message stay out of the digest: a retry may carry
  // a newer export or a newly written message and is still the same delivery.
  const digest = createHash('sha256').update(JSON.stringify({
    tenantId: body.tenantId,
    channelId: body.channelId,
    accountExternalId: body.accountExternalId,
    threadType: body.threadType,
    threadId: body.threadId,
    deliveryId: body.deliveryId,
    filename: body.filename,
  })).digest('hex');
  return {
    tenantId: body.tenantId, channelId: body.channelId, accountExternalId: body.accountExternalId,
    threadType: body.threadType, threadId: body.threadId, deliveryId: body.deliveryId,
    digest, filename: body.filename, file, fileType: workbook ? 'xlsx' : 'pdf', message: body.message,
  };
}
