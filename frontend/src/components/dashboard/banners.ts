import doiNguG20 from '../../assets/banners/doi-ngu-g20.jpg'
import doiNguG20Card from '../../assets/banners/doi-ngu-g20-card.webp'
import doiNguG20Tiny from '../../assets/banners/doi-ngu-g20-tiny.webp'
import doiNguBbi from '../../assets/banners/doi-ngu-bbi.jpg'
import doiNguBbiCard from '../../assets/banners/doi-ngu-bbi-card.webp'
import doiNguBbiTiny from '../../assets/banners/doi-ngu-bbi-tiny.webp'
import khoArthur from '../../assets/banners/kho-arthur.jpg'
import khoArthurCard from '../../assets/banners/kho-arthur-card.webp'
import khoArthurTiny from '../../assets/banners/kho-arthur-tiny.webp'

export interface Banner {
  /** Full-size photo, for the dashboard carousel. */
  src: string
  /** 1600px version, light enough to show several on one page. */
  card: string
  /** 48px version, inlined by Vite: instant placeholder and glow colour. */
  tiny: string
  alt: string
}

// One list for every place that shows the banners. A tenant's saved
// `banner_offsets` is index-aligned with it.
export const banners: Banner[] = [
  { src: doiNguBbi, card: doiNguBbiCard, tiny: doiNguBbiTiny, alt: 'Đội ngũ BBI' },
  { src: doiNguG20, card: doiNguG20Card, tiny: doiNguG20Tiny, alt: 'Đội ngũ G20' },
  { src: khoArthur, card: khoArthurCard, tiny: khoArthurTiny, alt: 'Kho Arthur' },
]

export const DEFAULT_BANNER_OFFSET = 50

export function clampBannerOffset(value: number): number {
  return Math.min(100, Math.max(0, value))
}

/** Parses a tenant's `banner_offsets` setting (JSON array of percentages). */
export function parseBannerOffsets(raw?: string | null): number[] {
  if (raw) {
    try {
      const parsed = JSON.parse(raw)
      if (Array.isArray(parsed)) {
        return banners.map((_, i) => {
          const val = parsed[i]
          if (val === null || val === undefined || val === '') return DEFAULT_BANNER_OFFSET
          const num = Number(val)
          return Number.isFinite(num) ? clampBannerOffset(num) : DEFAULT_BANNER_OFFSET
        })
      }
    } catch {
      // ignore malformed value, fall back to defaults
    }
  }
  return banners.map(() => DEFAULT_BANNER_OFFSET)
}

/** A photo the company uploaded itself, as the API lists it. */
export interface TenantBanner {
  id: string
  /** Vertical focal point in percent. */
  offset: number
  /** 48px data URL. */
  tiny: string
}

/** One photo ready to show, whether the company's own or a default one. */
export interface BannerSlide {
  key: string
  /** Set for the company's own photos: `full` and `card` are then API paths that need sign-in. */
  id?: string
  alt: string
  offset: number
  tiny: string
  full: string
  card: string
}

/** A company's own photos, or the default ones (cropped by `offsets`) when it has none. */
export function bannerSlides(tenantId: string, own?: TenantBanner[] | null, offsets?: string | null): BannerSlide[] {
  if (own?.length) {
    return own.map(({ id, offset, tiny }) => {
      const path = `/tenants/${encodeURIComponent(tenantId)}/banners/${encodeURIComponent(id)}`
      return { key: id, id, alt: '', offset: clampBannerOffset(offset), tiny, full: `${path}/full`, card: `${path}/card` }
    })
  }
  const crops = parseBannerOffsets(offsets)
  return banners.map((banner, i) => ({
    key: banner.src, alt: banner.alt, offset: crops[i]!, tiny: banner.tiny, full: banner.src, card: banner.card,
  }))
}
