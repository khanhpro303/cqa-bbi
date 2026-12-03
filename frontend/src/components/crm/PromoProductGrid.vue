<template>
  <ul class="promo-product-grid" role="list" :aria-label="label">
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

export type PromotionProduct = { name?: string; image_url?: string; retail_price?: number }

const props = defineProps<{
  skus: string[]
  label: string
  names?: Record<string, string>
  products?: Record<string, PromotionProduct>
  discounts?: Record<string, number>
}>()

const failedImages = reactive(new Set<string>())
const currency = new Intl.NumberFormat('vi-VN', { style: 'currency', currency: 'VND' })
const percent = new Intl.NumberFormat('vi-VN', { style: 'percent', maximumFractionDigits: 2 })

const items = computed(() => props.skus.map(sku => {
  const product = props.products?.[sku.trim().toUpperCase()]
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
</script>

<style scoped>
.promo-product-grid {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  list-style: none;
  margin: 0;
  padding: 0;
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
