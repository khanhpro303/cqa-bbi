export type PromotionProduct = {
  name?: string
  image_url?: string
  retail_price?: number
  parent_code?: string
  parent_web_name?: string
}

export type PromotionProducts = Record<string, PromotionProduct>

export const promotionSKUKey = (sku: string) => sku.trim().toUpperCase()

export function promotionParentKey(sku: string, products?: PromotionProducts) {
  const key = promotionSKUKey(sku)
  return products?.[key]?.parent_code || key
}

export function countPromotionParentSKUs(skus: string[], products?: PromotionProducts) {
  const counts = new Map<string, number>()
  for (const sku of new Set(skus.map(promotionSKUKey))) {
    if (!sku) continue
    const parent = promotionParentKey(sku, products)
    counts.set(parent, (counts.get(parent) ?? 0) + 1)
  }
  return counts
}
