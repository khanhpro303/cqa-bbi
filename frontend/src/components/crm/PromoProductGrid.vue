<template>
  <ul v-if="parentCounts" ref="shelf" class="promo-parent-grid" role="list" :aria-label="label">
    <li v-for="group in shownParents" :key="group.code">
      <button
        type="button"
        class="promo-parent-card"
        aria-haspopup="dialog"
        @click="openVariants(group.code, $event)"
      >
        <span class="promo-product-image promo-parent-image">
          <img
            v-if="group.imageUrl"
            :src="group.imageUrl"
            alt=""
            width="44"
            height="44"
            loading="lazy"
            decoding="async"
            referrerpolicy="no-referrer"
            @error="failedImages.add(group.imageUrl)"
          />
          <v-icon v-else size="20" aria-hidden="true">mdi-image-off-outline</v-icon>
        </span>
        <span class="promo-parent-copy">
          <strong class="promo-parent-name" :title="group.name">{{ group.name }}</strong>
          <span class="promo-parent-code">{{ group.hasParent ? 'Mã cha' : 'SKU' }} {{ group.code }}</span>
          <span class="promo-parent-count">{{ number.format(group.total) }} SKU trong CTKM</span>
        </span>
        <v-icon size="16" class="promo-parent-open" aria-hidden="true">mdi-chevron-right</v-icon>
      </button>
    </li>
    <li v-if="parentGroups.length > room || unfolded">
      <button type="button" class="promo-parent-card promo-parent-more" :aria-expanded="unfolded" @click="unfolded = !unfolded">
        <v-icon size="18" aria-hidden="true">{{ unfolded ? 'mdi-chevron-up' : 'mdi-dots-horizontal' }}</v-icon>
        {{ unfolded ? 'Thu gọn' : `Xem thêm ${number.format(parentGroups.length - shownParents.length)} mã` }}
      </button>
    </li>
  </ul>
  <ul v-else ref="shelf" class="promo-product-grid" :class="{ 'is-few': few }" role="list" :aria-label="label">
    <li v-for="item in shownItems" :key="item.sku">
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
            <span v-if="few" class="promo-product-about">
              <span class="promo-product-name">{{ item.name }}</span>
              <span class="promo-product-sku">{{ item.sku }}</span>
              <span class="promo-product-price">Giá lẻ {{ item.price }}</span>
            </span>
            <span v-else class="promo-product-sku">{{ item.sku }}</span>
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
    <li v-if="shownItems.length < items.length">
      <button type="button" class="promo-product promo-product-more" aria-haspopup="dialog"
        :aria-label="`${label}: xem tất cả ${number.format(items.length)} SKU`" @click="openVariants(everything, $event)">
        <span class="promo-product-image">+{{ number.format(items.length - shownItems.length) }}</span>
        <span class="promo-product-sku">Xem hết</span>
      </button>
    </li>
  </ul>

  <v-dialog
    v-if="opened"
    v-model="variantsOpen"
    class="promo-variants-dialog justify-end"
    content-class="promo-variants-overlay"
    width="520"
    height="100%"
    max-width="100%"
    max-height="100%"
    transition="slide-x-reverse-transition"
    :aria-labelledby="variantHeadingId"
    @after-leave="restoreParentFocus"
  >
    <v-card class="promo-variants-card" rounded="0">
      <header class="promo-variants-header">
        <div class="promo-variants-title">
          <p class="promo-variants-context">{{ opened.context }}</p>
          <h3 :id="variantHeadingId">{{ opened.name }}</h3>
          <p class="promo-variants-context">{{ opened.summary }}</p>
        </div>
        <v-btn
          icon="mdi-close"
          variant="text"
          aria-label="Đóng danh sách SKU"
          @click="variantsOpen = false"
        />
      </header>

      <div v-if="opened.variants.length > 1 || variantQuery" class="promo-variants-search">
        <v-text-field
          v-model="variantQuery"
          label="Tìm theo SKU hoặc tên sản phẩm"
          prepend-inner-icon="mdi-magnify"
          density="comfortable"
          variant="outlined"
          hide-details
          clearable
          maxlength="128"
          @update:model-value="variantPage = 1"
        />
      </div>

      <div ref="variantScroll" class="promo-variants-scroll" role="region" aria-label="Danh sách SKU" tabindex="0">
        <ul v-if="visibleVariants.length" class="promo-variant-list" role="list">
          <li v-for="item in visibleVariants" :key="item.sku" class="promo-variant-row">
            <span class="promo-product-image promo-variant-image">
              <img
                v-if="item.imageUrl && !failedImages.has(item.imageUrl)"
                :src="item.imageUrl"
                alt=""
                width="48"
                height="48"
                loading="lazy"
                decoding="async"
                referrerpolicy="no-referrer"
                @error="failedImages.add(item.imageUrl)"
              />
              <v-icon v-else size="20" aria-hidden="true">mdi-image-off-outline</v-icon>
            </span>
            <div class="promo-variant-copy">
              <strong>{{ item.name }}</strong>
              <code>{{ item.sku }}</code>
              <span>Giá lẻ {{ item.price }}</span>
            </div>
            <v-chip v-if="item.discount" size="small" color="success" variant="tonal" class="promo-variant-discount">
              −{{ item.discount }}
            </v-chip>
          </li>
        </ul>
        <p v-else class="promo-variants-empty" role="status">Không tìm thấy SKU phù hợp.</p>
      </div>

      <footer v-if="matchedVariants.length && (variantPageCount > 1 || variantQuery?.trim())" class="promo-variants-footer">
        <span aria-live="polite">
          {{ number.format(variantStart + 1) }}–{{ number.format(variantStart + visibleVariants.length) }} / {{ number.format(matchedVariants.length) }} SKU
        </span>
        <div v-if="variantPageCount > 1" class="promo-variants-pagination">
          <v-btn
            icon="mdi-chevron-left"
            variant="text"
            size="small"
            aria-label="Trang SKU trước"
            :aria-disabled="variantPage === 1"
            @click="variantPage = Math.max(1, variantPage - 1)"
          />
          <v-btn
            icon="mdi-chevron-right"
            variant="text"
            size="small"
            aria-label="Trang SKU tiếp theo"
            :aria-disabled="variantPage === variantPageCount"
            @click="variantPage = Math.min(variantPageCount, variantPage + 1)"
          />
        </div>
      </footer>
    </v-card>
  </v-dialog>
</template>

<script setup lang="ts">
import { computed, reactive, ref, useId, watch } from 'vue'
import { useElementWidth } from '../../composables/useElementWidth'
import { safeProductImageUrl } from '../../utils/recommend-job'
import { promotionParentKey, promotionSKUKey, type PromotionProducts } from './promotion-products'

const props = defineProps<{
  skus: string[]
  label: string
  names?: Record<string, string>
  products?: PromotionProducts
  discounts?: Record<string, number>
  parentCounts?: ReadonlyMap<string, number>
  /** Lines of products to show before the rest folds away. All of them when left out. */
  rows?: number
}>()

const failedImages = reactive(new Set<string>())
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
      variants,
      name: webName || (hasParent ? 'Chưa có tên đồng bộ web' : variants[0]!.name),
      imageUrl: variants.find(item => item.imageUrl && !failedImages.has(item.imageUrl))?.imageUrl,
      total: props.parentCounts?.get(code) ?? skus.length,
    }
  })
})

// How many fit in the lines given: the same sizes as in the styles below.
const tile = { product: 64, parent: 210, gap: 8 }
const shelf = ref<HTMLElement | null>(null)
const width = useElementWidth(shelf)
const unfolded = ref(false)
const room = computed(() => {
  if (!props.rows || !width.value || (few.value && !props.parentCounts)) return Infinity
  const size = props.parentCounts ? tile.parent : tile.product
  return Math.max(1, Math.floor((width.value + tile.gap) / (size + tile.gap))) * props.rows
})
/** Two or three products leave room to say their names and prices. */
const few = computed(() => items.value.length <= 3)
/** Everything when it fits, or one less to leave a place for the tile that opens the rest. */
const fold = <T>(list: T[]) => list.length > room.value ? list.slice(0, room.value - 1) : list
const shownItems = computed(() => fold(items.value))
const shownParents = computed(() => unfolded.value ? parentGroups.value : fold(parentGroups.value))

const variantPageSize = 24
const variantHeadingId = useId()
/** Opens the drawer on the whole list instead of one parent. */
const everything = Symbol('everything')
const selectedCode = ref<string | typeof everything>()
const variantsOpen = ref(false)
const variantQuery = ref<string | null>('')
const variantPage = ref(1)
const variantScroll = ref<HTMLElement | null>(null)
let parentTrigger: HTMLButtonElement | null = null

const opened = computed(() => {
  const here = (count: number) => `${number.format(count)} SKU ở mục này`
  if (selectedCode.value === everything) {
    return { context: 'Danh sách SKU', name: props.label, summary: here(items.value.length), variants: items.value }
  }
  const group = props.parentCounts && parentGroups.value.find(group => group.code === selectedCode.value)
  return group && {
    context: `${props.label} · ${group.hasParent ? 'Mã cha' : 'SKU'} ${group.code}`,
    name: group.name,
    summary: `${number.format(group.total)} SKU trong CTKM${group.total === group.variants.length ? '' : ` · ${here(group.variants.length)}`}`,
    variants: group.variants,
  }
})
const matchedVariants = computed(() => {
  const variants = opened.value?.variants ?? []
  const query = variantQuery.value?.trim().normalize('NFC').toLowerCase()
  if (!query) return variants
  return variants.filter(item => item.sku.toLowerCase().includes(query) || item.name.normalize('NFC').toLowerCase().includes(query))
})
const variantPageCount = computed(() => Math.max(1, Math.ceil(matchedVariants.value.length / variantPageSize)))
const variantStart = computed(() => (variantPage.value - 1) * variantPageSize)
const visibleVariants = computed(() => matchedVariants.value.slice(variantStart.value, variantStart.value + variantPageSize))

watch(opened, list => {
  if (!list) variantsOpen.value = false
})
watch(variantPageCount, count => {
  variantPage.value = Math.min(variantPage.value, count)
})
watch([variantPage, variantQuery], () => {
  if (variantScroll.value) variantScroll.value.scrollTop = 0
})

function openVariants(code: string | typeof everything, event: MouseEvent) {
  parentTrigger = event.currentTarget as HTMLButtonElement
  selectedCode.value = code
  variantQuery.value = ''
  variantPage.value = 1
  variantsOpen.value = true
}

function restoreParentFocus() {
  if (variantsOpen.value) return
  parentTrigger?.focus({ preventScroll: true })
  parentTrigger = null
  selectedCode.value = undefined
}
</script>

<style scoped>
.promo-product-grid,
.promo-parent-grid,
.promo-variant-list {
  list-style: none;
  margin: 0;
  padding: 0;
}

.promo-product-grid {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}

.promo-parent-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(min(100%, 210px), 1fr));
  gap: 8px;
}

.promo-parent-card {
  display: grid;
  grid-template-columns: auto minmax(0, 1fr) auto;
  align-items: center;
  gap: 10px;
  width: 100%;
  height: 100%;
  min-height: 66px;
  padding: 8px;
  border: 1px solid rgba(var(--v-border-color), var(--v-border-opacity));
  border-radius: 10px;
  background: rgb(var(--v-theme-surface));
  color: inherit;
  text-align: start;
  cursor: pointer;
  transition: border-color 160ms ease, background-color 160ms ease;
}

.promo-parent-open {
  color: rgba(var(--v-theme-on-surface), 0.5);
}

.promo-parent-more {
  grid-template-columns: auto;
  grid-auto-flow: column;
  justify-content: center;
  gap: 6px;
  border-style: dashed;
  background: transparent;
  font-size: 0.8125rem;
  font-weight: 600;
}

.promo-parent-card:hover {
  border-color: rgba(var(--promo-tone, var(--v-theme-primary)), 0.38);
  background-color: color-mix(in srgb, rgb(var(--v-theme-surface)), rgb(var(--promo-tone, var(--v-theme-primary))) 4%);
}

.promo-parent-card:focus-visible,
.promo-variants-scroll:focus-visible {
  outline: 2px solid rgb(var(--v-theme-primary));
  outline-offset: -2px;
}

.promo-parent-copy {
  display: flex;
  flex-wrap: wrap;
  gap: 2px 8px;
  min-width: 0;
}

.promo-parent-code,
.promo-parent-count {
  color: rgba(var(--v-theme-on-surface), 0.76);
  font-size: 0.7rem;
  font-variant-numeric: tabular-nums;
}

.promo-parent-code {
  overflow-wrap: anywhere;
}

.promo-parent-name {
  display: -webkit-box;
  overflow: hidden;
  overflow-wrap: anywhere;
  -webkit-box-orient: vertical;
  -webkit-line-clamp: 2;
  width: 100%;
  font-size: 0.8rem;
  line-height: 1.3;
}

.promo-variants-dialog :deep(.promo-variants-overlay) {
  margin: 0;
}

.promo-variants-dialog :deep(.promo-variants-overlay) > .promo-variants-card {
  display: flex;
  flex-direction: column;
  min-height: 0;
  overflow: hidden;
  border-inline-start: 1px solid rgba(var(--v-border-color), var(--v-border-opacity));
}

.promo-variants-header {
  display: flex;
  flex: 0 0 auto;
  align-items: flex-start;
  justify-content: space-between;
  gap: 8px;
  padding: 16px 16px 14px 20px;
  background: linear-gradient(135deg, rgba(var(--v-theme-primary), 0.09), transparent);
}

.promo-variants-title {
  display: grid;
  gap: 4px;
  min-width: 0;
  overflow-wrap: anywhere;
}

.promo-variants-title :is(p, h3) {
  margin: 0;
}

.promo-variants-title h3 {
  font-size: 1.125rem;
  line-height: 1.35;
}

.promo-variants-context,
.promo-variants-footer {
  color: rgba(var(--v-theme-on-surface), 0.76);
  font-size: 0.8rem;
  font-variant-numeric: tabular-nums;
}

.promo-variants-search {
  padding: 0 16px 12px;
}

.promo-variants-scroll {
  flex: 1 1 auto;
  min-height: 0;
  padding-inline: 16px;
  overflow-y: auto;
  overscroll-behavior: contain;
}

.promo-variant-row {
  display: flex;
  align-items: center;
  gap: 12px;
  min-width: 0;
  padding-block: 10px;
  border-bottom: 1px solid rgba(var(--v-border-color), var(--v-border-opacity));
}

.promo-variant-copy {
  display: grid;
  flex: 1;
  min-width: 0;
  gap: 2px;
  overflow-wrap: anywhere;
  font-size: 0.8125rem;
  line-height: 1.35;
}

.promo-variant-copy :is(code, span) {
  color: rgba(var(--v-theme-on-surface), 0.76);
  font-size: 0.75rem;
}

.promo-variant-discount {
  flex: 0 0 auto;
}

.promo-variants-empty {
  padding: 20px 0;
  text-align: center;
}

.promo-variants-footer {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex: 0 0 auto;
  min-height: 52px;
  padding: 4px 16px;
  border-top: 1px solid rgba(var(--v-border-color), var(--v-border-opacity));
}

.promo-variants-pagination {
  display: flex;
  gap: 4px;
}

.promo-variants-pagination :deep([aria-disabled="true"]) {
  opacity: 0.38;
  cursor: default;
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
  border-radius: 10px;
  overflow: hidden;
  background: rgb(var(--v-theme-surface));
  color: rgba(var(--v-theme-on-surface), 0.54);
  transition: border-color 160ms ease, transform 220ms cubic-bezier(0.2, 0.8, 0.2, 1);
}

.promo-product-more .promo-product-image {
  border-style: dashed;
  background: rgba(var(--promo-tone, var(--v-theme-primary)), 0.08);
  color: inherit;
  font-size: 0.9375rem;
  font-weight: 700;
  font-variant-numeric: tabular-nums;
}

.promo-parent-image {
  width: 44px;
  height: 44px;
}

.promo-variant-image {
  flex: 0 0 48px;
  width: 48px;
  height: 48px;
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
  transform: translateY(-2px);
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

.is-few {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(min(100%, 200px), 1fr));
}

.is-few .promo-product {
  flex-direction: row;
  gap: 10px;
  width: 100%;
  text-align: start;
}

.is-few .promo-product-image {
  flex: none;
}

.promo-product-about {
  display: grid;
  gap: 1px;
  min-width: 0;
}

.promo-product-name {
  display: -webkit-box;
  overflow: hidden;
  -webkit-box-orient: vertical;
  -webkit-line-clamp: 2;
  font-size: 0.8rem;
  font-weight: 600;
  line-height: 1.3;
}

.is-few .promo-product-sku,
.promo-product-price {
  text-align: start;
  color: rgba(var(--v-theme-on-surface), 0.72);
  font-size: 0.72rem;
  font-variant-numeric: tabular-nums;
}

.promo-product-details {
  display: grid;
  gap: 2px;
  overflow-wrap: anywhere;
  font-size: 0.8rem;
}

@media (prefers-reduced-motion: reduce) {
  .promo-parent-card,
  .promo-product-image {
    transition: none;
    transform: none !important;
  }
}
</style>
