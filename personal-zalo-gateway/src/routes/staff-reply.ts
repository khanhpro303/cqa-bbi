import { createHash, createHmac, timingSafeEqual } from 'node:crypto';
import type { FastifyInstance } from 'fastify';
import { config } from '../config.js';
import type { GatewayStore } from '../store/file-store.js';
import type { InternalWorkMedia, StaffReplyDelivery, ZaloAccountPool } from '../zalo/account-pool.js';
import { jpegDimensions, pngDimensions } from './internal-work-delivery.js';

const scopedId = /^[A-Za-z0-9_-]{1,128}$/;
const zaloId = /^\d{1,64}$/;
const maxFileBytes = 10 * 1024 * 1024;
const maxPixels = 50_000_000;
const lifetimeMs = 120_000;
const imageName = /\.(png|jpe?g|webp|gif)$/i;

// What a person wrote in CQA's inbox, for one chat of one connected account.
// The signature covers all of it: a mixed-up chat would show one customer what
// was meant for another.
export function registerStaffReplyRoute(app: FastifyInstance, store: GatewayStore, pool: ZaloAccountPool): void {
  app.post('/api/v1/staff-reply/delivery', { bodyLimit: Math.ceil(maxFileBytes / 3) * 4 + 32_768 }, async (request, reply) => {
    const decoded = decode(request.body, request.headers['x-cqa-staff-reply-signature']);
    if (typeof decoded === 'string') {
      const status = decoded === 'forbidden' ? 403 : decoded === 'unsupported' ? 415 : 400;
      return reply.status(status).send({ status: decoded });
    }
    const accounts = (await store.listAccounts()).filter((account) =>
      account.tenantId === decoded.tenantId && account.channelId === decoded.channelId &&
      account.accountExternalId === decoded.accountExternalId);
    if (accounts.length !== 1) return reply.status(409).send({ status: 'binding_mismatch' });
    // The outcome is in the body: the status code alone could come from a proxy.
    return reply.send(await pool.sendStaffReply(accounts[0].id, decoded, () => reply.raw.destroyed));
  });
}

function decode(value: unknown, signature: unknown): StaffReplyDelivery | 'invalid' | 'forbidden' | 'unsupported' {
  if (!value || typeof value !== 'object') return 'invalid';
  const fields = value as Record<string, unknown>;
  const { tenantId, channelId, accountExternalId, threadType, threadId, deliveryId, sentAt, text = '', filename = '', data = '' } = fields;
  if (typeof tenantId !== 'string' || !scopedId.test(tenantId) || typeof channelId !== 'string' || !scopedId.test(channelId) ||
      typeof accountExternalId !== 'string' || !zaloId.test(accountExternalId) ||
      (threadType !== 'user' && threadType !== 'group') || typeof threadId !== 'string' || !zaloId.test(threadId) ||
      typeof deliveryId !== 'string' || !scopedId.test(deliveryId) || typeof sentAt !== 'string' ||
      typeof text !== 'string' || text.length > 8_000 || text.includes('\0') ||
      typeof filename !== 'string' || filename.length > 200 || /[\/\\\x00-\x1f\x7f]/.test(filename) ||
      typeof data !== 'string') return 'invalid';
  const bytes = Buffer.from(data, 'base64');
  if (bytes.length > maxFileBytes || bytes.toString('base64') !== data) return 'invalid';
  const content = [text, filename, createHash('sha256').update(bytes).digest('hex')];
  const binding = ['cqa-staff-reply-v1', tenantId, channelId, accountExternalId, threadType, threadId, deliveryId];
  if (typeof signature !== 'string' || !/^[a-f0-9]{64}$/.test(signature) || config.adminSecret.length < 32) return 'forbidden';
  const expected = createHmac('sha256', config.adminSecret).update([...binding, sentAt, ...content].join('\0')).digest();
  if (!timingSafeEqual(expected, Buffer.from(signature, 'hex'))) return 'forbidden';
  const at = Date.parse(sentAt);
  const now = Date.now();
  if (!(at <= now + 5_000 && at + lifetimeMs > now)) return 'invalid';

  let media: InternalWorkMedia | undefined;
  if (filename) {
    if (text || !bytes.length) return 'invalid';
    media = { filename, data: bytes };
    if (imageName.test(filename)) {
      const size = /\.png$/i.test(filename) ? pngDimensions(bytes) : /\.jpe?g$/i.test(filename) ? jpegDimensions(bytes) : undefined;
      if (!size?.width || !size.height || size.width * size.height > maxPixels) return 'unsupported';
      Object.assign(media, size);
    }
  } else if (!text.trim() || bytes.length) {
    return 'invalid';
  }
  const digest = createHash('sha256').update([...binding, ...content].join('\0')).digest('hex');
  return { tenantId, channelId, accountExternalId, threadType, threadId, deliveryId, digest, expiresAt: at + lifetimeMs, text, media };
}
