export const DEFAULT_BANNER_OFFSET = 50

export function clampBannerOffset(value: number): number {
  return Math.min(100, Math.max(0, value))
}

/** A company's banner photo, as the API lists it. */
export interface TenantBanner {
  id: string
  /** Vertical focal point in percent. */
  offset: number
  /** 48px data URL: instant placeholder and glow colour. */
  tiny: string
}

/** One photo ready to show. `full` and `card` are API paths that need sign-in. */
export interface BannerSlide extends TenantBanner {
  full: string
  card: string
}

export function bannerSlides(tenantId: string, images?: TenantBanner[] | null): BannerSlide[] {
  return (images ?? []).map(({ id, offset, tiny }) => {
    const path = `/tenants/${encodeURIComponent(tenantId)}/banners/${encodeURIComponent(id)}`
    return { id, offset: clampBannerOffset(offset), tiny, full: `${path}/full`, card: `${path}/card` }
  })
}
