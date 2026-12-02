import type { GatewayAttachment } from '../types.js';

const maxAttachmentURLLength = 2_048;

export function detectContentType(msgType: string | undefined, content: unknown): string {
  if (!msgType) return 'text';
  if (msgType.includes('photo') || msgType.includes('image')) return 'image';
  if (msgType.includes('sticker')) return 'sticker';
  if (msgType.includes('video')) return 'video';
  if (msgType.includes('voice')) return 'voice';
  if (msgType.includes('gif')) return 'gif';
  if (msgType.includes('link')) return 'link';
  if (msgType.includes('location')) return 'location';
  if (msgType.includes('file') || msgType.includes('doc')) return 'file';
  if (msgType.includes('recommended') || msgType.includes('card')) return 'contact_card';
  if (typeof content === 'object' && content !== null) return 'rich';
  return 'text';
}

export function messageContentToString(content: unknown): string {
  if (typeof content === 'string') {
    return content;
  }
  if (content === null || content === undefined) {
    return '';
  }
  try {
    return JSON.stringify(content);
  } catch {
    return String(content);
  }
}

function safeImageURL(value: unknown): string | undefined {
  if (typeof value !== 'string') return undefined;
  const raw = value.trim();
  if (!raw || raw.length > maxAttachmentURLLength) return undefined;
  try {
    const parsed = new URL(raw);
    if (parsed.protocol !== 'https:' || parsed.username || parsed.password ||
      (parsed.port && parsed.port !== '443')) return undefined;
    parsed.hash = '';
    return parsed.toString();
  } catch {
    return undefined;
  }
}

// Zalo photo payloads have used several names for the original/full URL.
// Preserve only bounded HTTPS references here; CQA applies its stricter Zalo
// CDN allowlist before downloading any bytes.
export function imageAttachmentsFromContent(content: unknown): GatewayAttachment[] {
  if (!content || typeof content !== 'object') return [];
  const media = content as Record<string, unknown>;
  let paramsHD: unknown;
  if (media.params && typeof media.params === 'object') {
    paramsHD = (media.params as Record<string, unknown>).hd;
  } else if (typeof media.params === 'string') {
    try {
      const params = JSON.parse(media.params) as unknown;
      if (params && typeof params === 'object') paramsHD = (params as Record<string, unknown>).hd;
    } catch {
      // Malformed legacy metadata has no usable full-size image.
    }
  }
  const urls = [media.oriUrl, media.hdUrl, media.rawUrl, paramsHD, media.href, media.thumb, media.url];
  for (const value of urls) {
    const url = safeImageURL(value);
    if (url) return [{ type: 'image', url }];
  }
  return [];
}

export function imageCaptionFromContent(content: unknown): string {
  if (!content || typeof content !== 'object') return '';
  const media = content as Record<string, unknown>;
  const caption = typeof media.description === 'string' ? media.description : media.caption;
  return typeof caption === 'string' ? caption : '';
}
