<template>
  <ul v-if="parentCounts" class="promo-parent-grid" role="list" :aria-label="label">
    <li v-for="group in parentGroups" :key="group.code">
      <details
        class="promo-parent-card"
        :open="openParents.has(group.code)"
        @toggle="trackParent(group.code, $event)"
      >
        <summary class="promo-parent-summary">
          <span class="promo-product-image">
            <img
              v-if="group.imageUrl"
              :src="group.imageUrl"
              alt=""
              width="60"
              height="60"
              loading="lazy"
              decoding="async"
              referrerpolicy="no-referrer"
              @error="failedImages.add(group.imageUrl)"
            />
            <v-icon v-else size="24" aria-hidden="true">mdi-image-off-outline</v-icon>
          </span>
          <span class="promo-parent-code">{{ group.hasParent ? 'Mã cha' : 'SKU' }} {{ group.code }}</span>
          <strong class="promo-parent-name" :title="group.name">{{ group.name }}</strong>
          <span class="promo-parent-count">
            {{ number.format(group.total) }} SKU trong CTKM
            <v-icon class="promo-parent-chevron" size="16" aria-hidden="true">mdi-chevron-down</v-icon>
          </span>
        </summary>
        <div v-if="openParents.has(group.code)" class="promo-parent-variants">
          <span v-if="group.total !== group.skus.length" class="promo-parent-code">{{ number.format(group.skus.length) }} SKU ở mục này</span>
          <PromoProductGrid
            :skus="group.skus"
            :label="`${label} · ${group.code}`"
            :names="names"
            :products="products"
            :discounts="discounts"
          />
        </div>
      </details>
    </li>
  </ul>
  <ul v-else class="promo-product-grid" role="list" :aria-label="label">
    <li v-for="item in items" :key="item.sku">
      <v-tooltip location="top" max-width="280" open-on-click interactive :open-delay="140" :close-delay="160" :eager="false">
        <template #activator="{ props: activatorProps }">
          <button v-bind="activatorProps" type="button" class="promo-product" :aria-label="item.accessibleLabel">
            <span class="promo-product-image">
              <img
                v-if="item.imageUrl && !failedImages.has(item.imageUrl)"
                :src="item.imageUrl"
                alt=""
                width="60"
                height="60"
                loading="lazy"
                decoding="async"
                referrerpolicy="no-referrer"
                @error="failedImages.add(item.imageUrl)"
              />
              <v-icon v-else size="24" aria-hidden="true">mdi-image-off-outline</v-icon>
              <span v-if="item.discount" class="promo-product-discount">−{{ item.discount }}</span>
            </span>
            <span class="promo-product-sku">{{ item.sku }}</span>
          </button>
        </template>
        <div class="promo-product-details">
          <strong>{{ item.name }}</strong>
          <span>SKU {{ item.sku }}</span>
          <span>Giá lẻ {{ item.price }}</span>
          <span v-if="item.discount">Giảm {{ item.discount }}</span>
        </div>
      </v-tooltip>
    </li>
  </ul>
</template>

<script setup lang="ts">
import { computed, reactive } from 'vue'
import { safeProductImageUrl } from '../../utils/recommend-job'
import { promotionParentKey, promotionSKUKey, type PromotionProducts } from './promotion-products'

const props = defineProps<{
  skus: string[]
  label: string
  names?: Record<string, string>
  products?: PromotionProducts
  discounts?: Record<string, number>
  parentCounts?: ReadonlyMap<string, number>
}>()

const failedImages = reactive(new Set<string>())
const openParents = reactive(new Set<string>())
const currency = new Intl.NumberFormat('vi-VN', { style: 'currency', currency: 'VND' })
const percent = new Intl.NumberFormat('vi-VN', { style: 'percent', maximumFractionDigits: 2 })
const number = new Intl.NumberFormat('vi-VN')

const items = computed(() => props.skus.map(sku => {
  const product = props.products?.[promotionSKUKey(sku)]
  const name = product?.name || props.names?.[sku] || 'Sản phẩm'
  const price = product?.retail_price && product.retail_price > 0 ? currency.format(product.retail_price) : 'chưa có'
  const discountValue = props.discounts?.[sku]
  const discount = discountValue ? percent.format(discountValue / 100) : ''
  return {
    sku,
    name,
    imageUrl: safeProductImageUrl(product?.image_url),
    price,
    discount,
    accessibleLabel: `${name}, SKU ${sku}, giá lẻ ${price}${discount ? `, giảm ${discount}` : ''}`,
  }
}))

const parentGroups = computed(() => {
  const groups = new Map<string, typeof items.value>()
  const seen = new Set<string>()
  for (const item of items.value) {
    const sku = promotionSKUKey(item.sku)
    if (!sku || seen.has(sku)) continue
    seen.add(sku)
    const code = promotionParentKey(sku, props.products)
    const variants = groups.get(code)
    if (variants) variants.push(item)
    else groups.set(code, [item])
  }
  return Array.from(groups, ([code, variants]) => {
    const skus = variants.map(item => item.sku)
    const products = skus.map(sku => props.products?.[promotionSKUKey(sku)])
    const hasParent = products.some(product => !!product?.parent_code)
    const webName = products.find(product => product?.parent_web_name)?.parent_web_name
    return {
      code,
      hasParent,
      skus,
      name: webName || (hasParent ? 'Chưa có tên đồng bộ web' : variants[0]!.name),
      imageUrl: variants.find(item => item.imageUrl && !failedImages.has(item.imageUrl))?.imageUrl,
      total: props.parentCounts?.get(code) ?? skus.length,
    }
  })
})

function trackParent(code: string, event: Event) {
  const details = event.currentTarget as HTMLDetailsElement
  if (details.open) openParents.add(code)
  else openParents.delete(code)
}
</script>

<style scoped>
.promo-product-grid,
.promo-parent-grid {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  list-style: none;
  margin: 0;
  padding: 0;
}

.promo-parent-grid {
  align-items: flex-start;
}

.promo-parent-grid > li {
  width: min(100%, 158px);
  min-width: 0;
}

.promo-parent-card {
  border: 1px solid rgba(var(--v-border-color), var(--v-border-opacity));
  border-radius: 9px;
  background: rgb(var(--v-theme-surface));
}

.promo-parent-summary {
  display: grid;
  justify-items: start;
  gap: 5px;
  padding: 8px;
  border-radius: 8px;
  list-style: none;
  cursor: pointer;
  overflow-wrap: anywhere;
}

.promo-parent-summary::-webkit-details-marker {
  display: none;
}

.promo-parent-summary:hover {
  background: rgba(var(--promo-tone, var(--v-theme-primary)), 0.06);
}

.promo-parent-summary:focus-visible {
  outline: 2px solid rgb(var(--v-theme-primary));
  outline-offset: 2px;
}

.promo-parent-code,
.promo-parent-count {
  color: rgba(var(--v-theme-on-surface), 0.73);
  font-size: 0.7rem;
  font-variant-numeric: tabular-nums;
}

.promo-parent-name {
  min-height: 2.6em;
  font-size: 0.8rem;
  line-height: 1.3;
}

.promo-parent-card:not([open]) .promo-parent-name {
  display: -webkit-box;
  overflow: hidden;
  -webkit-box-orient: vertical;
  -webkit-line-clamp: 2;
}

.promo-parent-count {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 4px;
  width: 100%;
}

.promo-parent-card[open] .promo-parent-chevron {
  transform: rotate(180deg);
}

.promo-parent-variants {
  display: grid;
  gap: 5px;
  padding: 8px;
  border-top: 1px solid rgba(var(--v-border-color), var(--v-border-opacity));
}

.promo-product {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 3px;
  width: 64px;
  padding: 2px;
  appearance: none;
  border: 0;
  border-radius: 9px;
  background: transparent;
  color: inherit;
  font: inherit;
  cursor: pointer;
}

.promo-product:focus-visible {
  outline: 2px solid rgb(var(--v-theme-primary));
  outline-offset: 2px;
}

.promo-product-image {
  position: relative;
  display: grid;
  place-items: center;
  width: 60px;
  height: 60px;
  border: 1px solid rgba(var(--v-border-color), var(--v-border-opacity));
  border-radius: 8px;
  overflow: hidden;
  background: rgb(var(--v-theme-surface));
  color: rgba(var(--v-theme-on-surface), 0.54);
}

.promo-product-image img {
  width: 100%;
  height: 100%;
  object-fit: contain;
  background-color: white;
}

.promo-product:hover .promo-product-image,
.promo-product:focus-visible .promo-product-image {
  border-color: rgb(var(--promo-tone, var(--v-theme-primary)));
}

.promo-product-sku {
  width: 100%;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  text-align: center;
  color: rgba(var(--v-theme-on-surface), 0.72);
  font-size: 0.65rem;
  font-variant-numeric: tabular-nums;
}

.promo-product-discount {
  position: absolute;
  right: 2px;
  bottom: 2px;
  padding: 0 3px;
  border-radius: 4px;
  background: rgb(var(--v-theme-surface));
  color: rgb(var(--v-theme-on-surface));
  font-size: 0.65rem;
  font-weight: 700;
}

.promo-product-details {
  display: grid;
  gap: 2px;
  overflow-wrap: anywhere;
  font-size: 0.8rem;
}
</style>
