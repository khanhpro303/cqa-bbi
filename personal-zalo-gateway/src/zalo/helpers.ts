import type { GatewayAttachment } from '../types.js';

const maxAttachmentURLLength = 2_048;
export const sePayReportImageCaption = 'Báo cáo dòng tiền SePay';

export function isSePayReportImage(content: unknown): boolean {
  if (!content || typeof content !== 'object') return false;
  const { description, caption, desc } = content as Record<string, unknown>;
  return [description, caption, desc].includes(sePayReportImageCaption);
}
const reconciliationPDF = /^DoiSoat_Thang(?:[1-9]|1[0-2])_[A-Z0-9]{4}_XuatNgay_\d{8}_\d{4}\.pdf$/;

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

function safeAttachmentURL(value: unknown): string | undefined {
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
    const url = safeAttachmentURL(value);
    if (url) return [{ type: 'image', url }];
  }
  return [];
}

// Native Zalo video messages keep the playable clip URL separately from the
// thumbnail. Never fall back to a thumbnail here because CQA must archive and
// inspect the original video bytes.
function parseVideoContent(content: unknown): Record<string, unknown> | undefined {
  if (typeof content === 'string' && content.length <= 16_384) {
    try {
      content = JSON.parse(content) as unknown;
    } catch {
      return undefined;
    }
  }
  return content && typeof content === 'object' ? content as Record<string, unknown> : undefined;
}

export function videoAttachmentsFromContent(content: unknown): GatewayAttachment[] {
  const media = parseVideoContent(content);
  if (!media) return [];
  for (const value of [media.videoUrl, media.video_url, media.rawUrl, media.hdUrl, media.url, media.href]) {
    const url = safeAttachmentURL(value);
    if (url) return [{ type: 'video', url }];
  }
  return [];
}

function fileNameFromContent(content: unknown): string | undefined {
  if (!content || typeof content !== 'object') return undefined;
  const media = content as Record<string, unknown>;
  const raw = typeof media.fileName === 'string' ? media.fileName :
    typeof media.title === 'string' ? media.title : '';
  const name = raw.trim().replace(/\\/g, '/').split('/').at(-1)
    ?.replace(/[\u0000-\u001f\u007f]/g, '').trim();
  if (!name) return undefined;
  return name.slice(0, 255).replace(/[\uD800-\uDBFF]$/, '');
}

export function isReconciliationPDFFilename(name: unknown): name is `${string}.pdf` {
  return typeof name === 'string' && reconciliationPDF.test(name);
}

const reconciliationDeliverySuffix = '_CQA.pdf';

export function reconciliationDeliveryFilename(sourceFilename: string): string {
  return sourceFilename.slice(0, -'.pdf'.length) + reconciliationDeliverySuffix;
}

export function reconciliationDeliveryFilenameFromContent(content: unknown): string | undefined {
  const filename = fileNameFromContent(content);
  if (!filename?.endsWith(reconciliationDeliverySuffix)) return undefined;
  const sourceFilename = filename.slice(0, -reconciliationDeliverySuffix.length) + '.pdf';
  return isReconciliationPDFFilename(sourceFilename) ? filename : undefined;
}

export function isCustomerDebtXLSXFilename(name: unknown): name is `${string}.xlsx` {
  return typeof name === 'string' && /^cong-no-[A-Za-z0-9_-]{1,40}-\d{4}-\d{2}-\d{2}\.xlsx$/.test(name);
}

export function customerDebtDeliveryFilenameFromContent(content: unknown): string | undefined {
  const filename = fileNameFromContent(content);
  return isCustomerDebtXLSXFilename(filename) ? filename : undefined;
}

export function fileAttachmentsFromContent(content: unknown): GatewayAttachment[] {
  if (!content || typeof content !== 'object') return [];
  const media = content as Record<string, unknown>;
  for (const value of [media.href, media.fileUrl]) {
    const url = safeAttachmentURL(value);
    if (!url) continue;
    const name = fileNameFromContent(content);
    const video = /\.(?:mp4|mov|webm)$/i.test(name ?? '') ||
      /\.(?:mp4|mov|webm)$/i.test(new URL(url).pathname);
    return [{ type: video ? 'video' : 'file', url, ...(name ? { name } : {}) }];
  }
  return [];
}

export function fileLabelFromContent(content: unknown): string {
  const name = fileNameFromContent(content);
  return name ? `[Tệp đính kèm: ${name}]` : '[Tệp đính kèm]';
}

export function imageCaptionFromContent(content: unknown): string {
  if (!content || typeof content !== 'object') return '';
  const media = content as Record<string, unknown>;
  const caption = typeof media.description === 'string' ? media.description : media.caption;
  return typeof caption === 'string' ? caption : '';
}

export function videoCaptionFromContent(content: unknown): string {
  const media = parseVideoContent(content);
  if (!media) return '';
  const caption = typeof media.title === 'string' ? media.title :
    typeof media.description === 'string' ? media.description : media.caption;
  return typeof caption === 'string' && !/^https?:\/\//i.test(caption.trim()) ? caption : '';
}
