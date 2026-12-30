import { createHash, createHmac, timingSafeEqual } from 'node:crypto';
import type { FastifyInstance } from 'fastify';
import { config } from '../config.js';
import type { GatewayStore } from '../store/file-store.js';
import { botChannels } from './internbot-order-draft.js';
import type { InternalWorkDelivery, InternalWorkMedia, ZaloAccountPool } from '../zalo/account-pool.js';

const scopedId = /^[A-Za-z0-9_-]{1,128}$/;
const zaloId = /^\d{1,64}$/;
const hexDigest = /^[a-f0-9]{64}$/;
const sentAtUTC = /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d{1,9})?Z$/;
const maxFileBytes = 5_000_000;
const maxImageBytes = 1_000_000;
const maxEncodedFileLength = Math.ceil(maxFileBytes / 3) * 4;
const lifetimeMs = 120_000;
const pngSignature = Buffer.from([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a]);
const pdfSignature = Buffer.from('%PDF-');

export function registerInternalWorkDeliveryRoute(app: FastifyInstance, store: GatewayStore, pool: ZaloAccountPool): void {
  app.post('/api/v1/internal-work/delivery', { bodyLimit: maxEncodedFileLength + 16_384 }, async (request, reply) => {
    const decoded = decodeDelivery(request.body, request.headers['x-cqa-internal-work-signature']);
    if (typeof decoded === 'string') {
      const status = decoded === 'forbidden' ? 403 : decoded === 'unsupported' ? 415 : 400;
      return reply.status(status).send({ status: decoded });
    }
    const accounts = (await store.listAccounts()).filter((account) =>
      account.tenantId === decoded.tenantId && account.channelId === decoded.channelId &&
      account.accountExternalId === decoded.accountExternalId);
    if (accounts.length !== 1) return reply.status(409).send({ status: 'binding_mismatch' });

    const outcome = await pool.sendInternalWork(accounts[0].id, decoded, () => reply.raw.destroyed);
    switch (outcome.status) {
      case 'sent': return reply.send(outcome);
      case 'unknown': return reply.status(422).send(outcome);
      case 'unavailable': return reply.status(503).send(outcome);
      default: return reply.status(409).send(outcome);
    }
  });
}

function decodeDelivery(value: unknown, signature: unknown): InternalWorkDelivery | 'invalid' | 'forbidden' | 'unsupported' {
  if (!value || typeof value !== 'object') return 'invalid';
  const { tenantId, channelId, accountExternalId, recipientId, deliveryId, sentAt,
    text = '', filename = '', contentType = '', data = '' } = value as Record<string, unknown>;
  if (typeof tenantId !== 'string' || !scopedId.test(tenantId) ||
      typeof channelId !== 'string' || !scopedId.test(channelId) ||
      typeof accountExternalId !== 'string' || !zaloId.test(accountExternalId) ||
      typeof recipientId !== 'string' || !zaloId.test(recipientId) || accountExternalId === recipientId ||
      typeof deliveryId !== 'string' || !scopedId.test(deliveryId) ||
      typeof sentAt !== 'string' || !sentAtUTC.test(sentAt) ||
      typeof text !== 'string' || Array.from(text).length > 4_000 || text.includes('\0') ||
      typeof filename !== 'string' || Array.from(filename).length > 160 || /[\/\\\x00-\x1f\x7f]/.test(filename) || filename !== filename.trim() ||
      typeof contentType !== 'string' || contentType.length > 40 || contentType.includes('\0') ||
      typeof data !== 'string' || data.length > maxEncodedFileLength || data.length % 4 !== 0 ||
      (data !== '' && !/^[A-Za-z0-9+/]+={0,2}$/.test(data))) return 'invalid';
  const timestamp = Date.parse(sentAt);
  const now = Date.now();
  if (!Number.isFinite(timestamp) || timestamp > now + 5_000 || timestamp + lifetimeMs <= now) return 'invalid';
  const bytes = Buffer.from(data, 'base64');
  if (bytes.length > maxFileBytes || bytes.toString('base64') !== data) return 'invalid';
  const mediaDigest = createHash('sha256').update(bytes).digest('hex');
  const binding = ['cqa-internal-work-v1', tenantId, channelId, accountExternalId, recipientId, deliveryId];
  const { mentionId, memberIds, botChannels: bots } = value as Record<string, unknown>;
  let group: InternalWorkDelivery['group'];
  if (mentionId !== undefined || memberIds !== undefined) {
    if (typeof mentionId !== 'string' || !zaloId.test(mentionId) || !Array.isArray(memberIds) ||
        memberIds.length > 1000 || !memberIds.includes(mentionId) || memberIds.includes(accountExternalId) ||
        memberIds.some((id, i) => typeof id !== 'string' || !zaloId.test(id) || (i > 0 && id <= memberIds[i - 1]))) return 'invalid';
    // Bot bindings change between retries of one delivery, so they stay out of its digest.
    group = { mentionId, memberIds, botChannels: botChannels(bots) };
    binding.push('group', mentionId, memberIds.join(','));
  }
  const payload = [text, filename, contentType, mediaDigest];
  if (typeof signature !== 'string' || !hexDigest.test(signature) || config.adminSecret.length < 32) return 'forbidden';
  const expected = createHmac('sha256', config.adminSecret).update([...binding, sentAt, ...payload].join('\0')).digest();
  if (!timingSafeEqual(expected, Buffer.from(signature, 'hex'))) return 'forbidden';

  let media: InternalWorkMedia | undefined;
  if (filename || contentType || bytes.length) {
    if (text || !filename || !bytes.length) return 'invalid';
    media = decodeMedia(filename, contentType, bytes);
    if (!media) return 'unsupported';
  } else if (!text.trim()) {
    return 'invalid';
  }
  const digest = createHash('sha256').update([...binding, ...payload].join('\0')).digest('hex');
  return { tenantId, channelId, accountExternalId, recipientId, deliveryId, expiresAt: timestamp + lifetimeMs, digest, text, media, group };
}

function decodeMedia(filename: string, contentType: string, data: Buffer): InternalWorkMedia | undefined {
  if (contentType === 'application/pdf' && /\.pdf$/i.test(filename) && data.subarray(0, pdfSignature.length).equals(pdfSignature)) {
    return { filename, data };
  }
  if (data.length > maxImageBytes) return undefined;
  const dimensions = contentType === 'image/png' && /\.png$/i.test(filename)
    ? pngDimensions(data)
    : contentType === 'image/jpeg' && /\.jpe?g$/i.test(filename) ? jpegDimensions(data) : undefined;
  if (!dimensions || !dimensions.width || !dimensions.height || dimensions.width * dimensions.height > 20_000_000) return undefined;
  return { filename, data, ...dimensions };
}

export function pngDimensions(data: Buffer): { width: number; height: number } | undefined {
  return data.length >= 24 && data.subarray(0, pngSignature.length).equals(pngSignature) &&
    data.readUInt32BE(8) === 13 && data.toString('ascii', 12, 16) === 'IHDR'
    ? { width: data.readUInt32BE(16), height: data.readUInt32BE(20) }
    : undefined;
}

export function jpegDimensions(data: Buffer): { width: number; height: number } | undefined {
  if (data[0] !== 0xff || data[1] !== 0xd8) return undefined;
  let offset = 2;
  while (offset + 3 < data.length && data[offset++] === 0xff) {
    while (data[offset] === 0xff) offset++;
    const marker = data[offset++];
    if (marker === 0xda || marker === 0xd9 || offset + 2 > data.length) return undefined;
    const length = data.readUInt16BE(offset);
    if (length < 2 || offset + length > data.length) return undefined;
    if (marker >= 0xc0 && marker <= 0xcf && marker !== 0xc4 && marker !== 0xc8 && marker !== 0xcc && length >= 8) {
      return { height: data.readUInt16BE(offset + 3), width: data.readUInt16BE(offset + 5) };
    }
    offset += length;
  }
  return undefined;
}
