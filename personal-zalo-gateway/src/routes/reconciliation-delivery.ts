import { createHmac, timingSafeEqual } from 'node:crypto';
import type { FastifyInstance } from 'fastify';
import { config } from '../config.js';
import type { PersonalReconciliationDelivery, PersonalReconciliationReplyDelivery } from '../types.js';
import type { ZaloAccountPool } from '../zalo/account-pool.js';
import { isReconciliationPDFFilename } from '../zalo/helpers.js';

const maxPDFBytes = 5_000_000;
const maxReplyBytes = 8_000;
const maxReplyCharacters = 2_000;
const replyContentType = 'application/vnd.cqa.reconciliation-reply+text';
const signedRequestLifetimeSeconds = 30;
const bindingID = /^[A-Za-z0-9_-]{1,128}$/;
const zaloID = /^\d{1,64}$/;
const inboundMessageID = /^\d{1,128}$/;
const grantID = /^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$/;

export function registerPersonalZaloReconciliationRoute(app: FastifyInstance, pool: ZaloAccountPool): void {
  void app.register(async (routes) => {
    routes.addContentTypeParser('application/pdf', { parseAs: 'buffer' }, (_request, body, done) => done(null, body));
    routes.addContentTypeParser(replyContentType, { parseAs: 'buffer' }, (_request, body, done) => done(null, body));
    routes.post('/api/v1/reconciliation/delivery', { bodyLimit: maxPDFBytes }, async (request, reply) => {
      const delivery = decodeDelivery(request.headers['x-reconciliation-metadata'],
        request.headers['x-reconciliation-signature'], request.headers['content-type'], request.body, config.adminSecret);
      if (!delivery) return reply.status(403).send({ error: 'invalid_reconciliation_delivery' });

      let outcome: Awaited<ReturnType<ZaloAccountPool['sendReconciliationPDF']>>;
      try {
        outcome = 'pdf' in delivery
          ? await pool.sendReconciliationPDF(delivery, () => reply.raw.destroyed)
          : await pool.sendReconciliationReply(delivery, () => reply.raw.destroyed);
      } catch {
        return reply.status(503).send({ error: 'reconciliation_transport_unavailable' });
      }
      if (outcome.status === 'sent') return reply.send({ message_id: outcome.messageId });
      if (outcome.status === 'unknown') return reply.status(422).send({ error: 'reconciliation_delivery_not_confirmed' });
      return reply.status(409).send({ error: 'reconciliation_delivery_unavailable' });
    });
  });
}

function decodeDelivery(
  raw: unknown,
  signature: unknown,
  contentType: unknown,
  body: unknown,
  secret: string,
): PersonalReconciliationDelivery | PersonalReconciliationReplyDelivery | null {
  if (typeof raw !== 'string' || raw.length > 800 || typeof signature !== 'string' ||
      !/^[0-9a-f]{64}$/.test(signature) || !Buffer.isBuffer(body) || secret.length < 32) return null;

  const fields = raw.split(' ');
  if (fields.length !== 10) return null;
  const [stamp, tenantId, channelId, accountExternalId, threadType, threadId, senderId, messageId, grantId, payloadKind] = fields;
  if (!/^\d{10}$/.test(stamp) || !bindingID.test(tenantId) || !bindingID.test(channelId) ||
      !zaloID.test(accountExternalId) || !zaloID.test(threadId) || !zaloID.test(senderId) ||
      !inboundMessageID.test(messageId) || !grantID.test(grantId) ||
      threadId === accountExternalId || senderId === accountExternalId ||
      (threadType !== 'user' && threadType !== 'group') ||
      (threadType === 'user' ? threadId !== senderId : threadId === senderId)) return null;

  const issuedAt = Number(stamp);
  const expiresAt = (issuedAt + signedRequestLifetimeSeconds) * 1_000;
  const now = Date.now();
  if (issuedAt * 1_000 > now + 5_000 || expiresAt <= now) return null;

  if (contentType === 'application/pdf') {
    if (body.length > maxPDFBytes || !body.subarray(0, 5).equals(Buffer.from('%PDF-')) ||
        !isReconciliationPDFFilename(payloadKind)) return null;
    const expected = createHmac('sha256', secret).update(`zalo-reconciliation-v1\0${fields.join('\0')}\0`).update(body).digest();
    if (!timingSafeEqual(expected, Buffer.from(signature, 'hex'))) return null;
    return {
      tenantId, channelId, accountExternalId, threadType, threadId, senderId, messageId, grantId,
      filename: payloadKind, pdf: body, expiresAt,
    };
  }
  if (contentType !== replyContentType || payloadKind !== 'reply' || body.length === 0 || body.length > maxReplyBytes) return null;
  const reply = body.toString('utf8');
  if (!Buffer.from(reply, 'utf8').equals(body) || reply.trim() !== reply || reply.includes('\0') ||
      Array.from(reply).length > maxReplyCharacters) return null;
  const expected = createHmac('sha256', secret).update(`zalo-reconciliation-v2\0${fields.join('\0')}\0`).update(body).digest();
  if (!timingSafeEqual(expected, Buffer.from(signature, 'hex'))) return null;
  return { tenantId, channelId, accountExternalId, threadType, threadId, senderId, messageId, grantId, reply, expiresAt };
}
