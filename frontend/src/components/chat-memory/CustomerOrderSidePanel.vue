<template>
  <v-dialog
    :model-value="modelValue && !!order"
    scrollable
    transition="slide-x-reverse-transition"
    class="order-side-dialog"
    content-class="order-side-dialog-content"
    width="520"
    max-width="100vw"
    data-testid="order-detail-side-panel"
    aria-labelledby="order-side-panel-title"
    @update:model-value="emit('update:modelValue', $event)"
    @after-leave="emit('afterLeave')"
  >
    <v-card v-if="order" class="order-side-card">
      <v-card-title class="order-side-header px-4 py-3 border-b">
        <div class="d-flex align-start ga-3">
          <div class="order-side-icon-badge" aria-hidden="true">
            <v-icon color="primary" size="20">mdi-receipt-text-outline</v-icon>
          </div>
          <div class="min-width-0 flex-grow-1">
            <div id="order-side-panel-title" class="text-subtitle-1 font-weight-bold">
              Chi tiết mua hàng · {{ formatRecommendDate(order.date) }}
            </div>
            <div v-if="customerTitle" class="text-caption text-medium-emphasis text-truncate">
              {{ customerTitle }}
            </div>
            <div v-if="order.order_refs?.length" class="d-flex flex-wrap ga-1 mt-1">
              <v-chip
                v-for="refCode in order.order_refs"
                :key="refCode"
                size="x-small"
                variant="tonal"
                color="primary"
              >
                {{ refCode }}
              </v-chip>
            </div>
          </div>
          <v-btn
            icon="mdi-close"
            variant="text"
            size="small"
            aria-label="Đóng chi tiết mua hàng"
            data-testid="close-order-side-panel"
            @click="emit('update:modelValue', false)"
          />
        </div>
      </v-card-title>

      <div v-ascii-reveal class="order-side-summary px-4 py-3 border-b">
        <div class="order-summary-stat" data-ascii="surface">
          <span class="order-summary-label">Giá trị mặt hàng hiển thị</span>
          <span class="order-summary-value tabular text-primary" data-ascii-value>
            {{ totalAmount !== null ? formatRecommendMoney(totalAmount) : '—' }}
          </span>
        </div>
        <div class="order-summary-stat" data-ascii="surface">
          <span class="order-summary-label">Số items đã mua</span>
          <span class="order-summary-value tabular" data-ascii-value>
            {{ formatRecommendNumber(itemCount) }} mặt hàng
          </span>
        </div>
        <div class="order-summary-stat" data-ascii="surface">
          <span class="order-summary-label">Tổng sản lượng</span>
          <span class="order-summary-value tabular" data-ascii-value>
            {{ formatRecommendNumber(totalQuantity) }} sản phẩm
          </span>
        </div>
      </div>

      <v-card-text class="order-side-body pa-4" data-testid="order-side-scroll-body">
        <div class="d-flex align-center justify-space-between ga-2 mb-3">
          <div class="text-subtitle-2 font-weight-bold">Chi tiết SKU &amp; sản lượng</div>
          <span class="text-caption text-medium-emphasis tabular">{{ formatRecommendNumber(itemCount) }} SKU</span>
        </div>

        <div v-if="order.items?.length" class="order-sku-list">
          <div
            v-for="(item, idx) in order.items"
            :key="`${item.sku || 'item'}-${idx}`"
            class="order-sku-row"
            data-testid="order-sku-item"
          >
            <div class="sku-thumb-frame">
              <img
                v-if="resolvedImageUrl(item)"
                :src="resolvedImageUrl(item)"
                :alt="item.name || item.sku"
                class="sku-real-img"
                loading="lazy"
                decoding="async"
                referrerpolicy="no-referrer"
                data-testid="sku-real-image"
                @error="markBrokenImage(item.image_url)"
              />
              <div
                v-else
                class="sku-dummy-thumb"
                role="img"
                :aria-label="`Ảnh minh hoạ mặc định cho ${item.name || item.sku}`"
                title="Chưa có hình ảnh SKU trong hệ thống"
                data-testid="sku-dummy-image"
              >
                <svg viewBox="0 0 48 48" class="sku-dummy-svg" aria-hidden="true">
                  <rect x="6" y="8" width="36" height="32" rx="6" fill="currentColor" fill-opacity="0.06" />
                  <path
                    d="M24 14l11 5.5v11L24 36l-11-5.5v-11L24 14z"
                    fill="none"
                    stroke="currentColor"
                    stroke-width="1.8"
                    stroke-linejoin="round"
                    stroke-opacity="0.55"
                  />
                  <path
                    d="M13 19.5L24 25l11-5.5M24 25v11M18.5 16.75l11 5.5"
                    fill="none"
                    stroke="currentColor"
                    stroke-width="1.6"
                    stroke-linecap="round"
                    stroke-linejoin="round"
                    stroke-opacity="0.45"
                  />
                </svg>
                <span class="sku-dummy-label">No img</span>
              </div>
            </div>

            <div class="sku-item-info min-width-0">
              <div class="sku-item-name font-weight-medium">{{ item.name || item.sku }}</div>
              <div class="d-flex align-center flex-wrap ga-2 mt-1">
                <code v-if="item.sku" class="sku-code-chip">{{ item.sku }}</code>
              </div>
            </div>

            <div class="sku-item-metrics text-right">
              <div class="sku-qty-pill tabular">
                <span class="sku-qty-prefix">SL</span>
                <span class="sku-qty-num">{{ formatRecommendNumber(item.quantity) }}</span>
              </div>
              <div
                v-if="typeof item.amount === 'number' && Number.isFinite(item.amount)"
                class="text-caption text-medium-emphasis tabular mt-1"
              >
                {{ formatRecommendMoney(item.amount) }}
              </div>
            </div>
          </div>
        </div>
        <div v-else class="text-center text-medium-emphasis py-8 text-body-2">
          Không có chi tiết SKU trong phiếu mua hàng này.
        </div>
      </v-card-text>

      <v-card-actions class="order-side-footer px-4 py-3 border-t">
        <v-spacer />
        <v-btn variant="outlined" @click="emit('update:modelValue', false)">Đóng</v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import {
  type RecentOrderItem,
  type RecentOrderSummary,
  formatRecommendDate,
  formatRecommendMoney,
  formatRecommendNumber,
  orderItemCount,
  orderTotalAmount,
  orderTotalQuantity,
  safeProductImageUrl,
} from '../../utils/recommend-job'
import { vAsciiReveal } from '../../utils/asciiReveal'

const props = defineProps<{
  modelValue: boolean
  order: RecentOrderSummary | null
  customerTitle?: string
}>()

const emit = defineEmits<{
  'update:modelValue': [value: boolean]
  afterLeave: []
}>()

const brokenUrls = ref<Record<string, boolean>>({})

watch(
  () => [props.modelValue, props.order?.date] as const,
  () => {
    brokenUrls.value = {}
  },
)

const totalAmount = computed(() => orderTotalAmount(props.order))
const itemCount = computed(() => orderItemCount(props.order))
const totalQuantity = computed(() => orderTotalQuantity(props.order))

function resolvedImageUrl(item: RecentOrderItem): string {
  const safe = safeProductImageUrl(item.image_url)
  if (!safe || brokenUrls.value[safe]) return ''
  return safe
}

function markBrokenImage(raw?: string) {
  const safe = safeProductImageUrl(raw)
  if (!safe) return
  brokenUrls.value = { ...brokenUrls.value, [safe]: true }
}
</script>

<style scoped>
.min-width-0 { min-width: 0; }
.tabular { font-variant-numeric: tabular-nums; }

.order-side-card {
  display: flex;
  flex-direction: column;
  height: 100%;
  max-height: 100%;
  overflow: hidden;
  border-radius: 0 !important;
}

.order-side-header,
.order-side-summary,
.order-side-footer {
  flex: 0 0 auto;
}

.order-side-icon-badge {
  width: 36px;
  height: 36px;
  border-radius: 10px;
  display: flex;
  align-items: center;
  justify-content: center;
  background: rgba(var(--v-theme-primary), 0.1);
  flex-shrink: 0;
}

.order-side-summary {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 10px;
  background: rgba(var(--v-theme-on-surface), 0.025);
}

.order-summary-stat {
  display: flex;
  flex-direction: column;
  gap: 2px;
  min-width: 0;
}

.order-summary-label {
  font-size: 11px;
  color: rgba(var(--v-theme-on-surface), 0.62);
}

.order-summary-value {
  font-size: 14px;
  font-weight: 700;
  line-height: 1.3;
  overflow-wrap: anywhere;
}

.order-side-body {
  flex: 1 1 auto;
  min-height: 0;
  overflow-y: auto !important;
  overscroll-behavior: contain;
  -webkit-overflow-scrolling: touch;
}

.order-sku-list {
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.order-sku-row {
  display: flex;
  align-items: flex-start;
  gap: 12px;
  padding: 10px 12px;
  border-radius: 10px;
  border: 1px solid rgba(var(--v-border-color), var(--v-border-opacity));
  background: rgb(var(--v-theme-surface));
  transition: border-color 0.15s ease, background-color 0.15s ease;
}

.order-sku-row:hover {
  border-color: rgba(var(--v-theme-primary), 0.35);
  background: rgba(var(--v-theme-on-surface), 0.015);
}

.sku-thumb-frame {
  width: 60px;
  height: 60px;
  border-radius: 8px;
  overflow: hidden;
  flex-shrink: 0;
  background: rgba(var(--v-theme-on-surface), 0.03);
}

.sku-real-img {
  width: 100%;
  height: 100%;
  object-fit: cover;
  display: block;
  border: 1px solid rgba(var(--v-border-color), var(--v-border-opacity));
  border-radius: 8px;
}

.sku-dummy-thumb {
  width: 100%;
  height: 100%;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 1px;
  border: 1px dashed rgba(var(--v-theme-on-surface), 0.22);
  border-radius: 8px;
  background: linear-gradient(135deg, rgba(var(--v-theme-on-surface), 0.035), rgba(var(--v-theme-on-surface), 0.07));
  color: rgba(var(--v-theme-on-surface), 0.56);
}

.sku-dummy-svg {
  width: 30px;
  height: 30px;
}

.sku-dummy-label {
  font-size: 9px;
  font-weight: 600;
  letter-spacing: 0.04em;
  text-transform: uppercase;
  line-height: 1;
}

.sku-item-info {
  flex: 1 1 auto;
}

.sku-item-name {
  font-size: 13px;
  line-height: 1.38;
  overflow-wrap: anywhere;
}

.sku-code-chip {
  display: inline-block;
  padding: 1px 6px;
  border-radius: 4px;
  font-size: 11px;
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  background: rgba(var(--v-theme-on-surface), 0.06);
  color: rgba(var(--v-theme-on-surface), 0.78);
}

.sku-item-metrics {
  flex-shrink: 0;
  display: flex;
  flex-direction: column;
  align-items: flex-end;
}

.sku-qty-pill {
  display: inline-flex;
  align-items: baseline;
  gap: 4px;
  padding: 3px 9px;
  border-radius: 999px;
  background: rgba(var(--v-theme-primary), 0.1);
  color: rgb(var(--v-theme-primary));
  font-weight: 700;
}

.sku-qty-prefix {
  font-size: 10px;
  font-weight: 600;
  opacity: 0.85;
}

.sku-qty-num {
  font-size: 13px;
}

@media (max-width: 520px) {
  .order-side-summary {
    grid-template-columns: 1fr;
    gap: 6px;
  }
  .order-summary-stat {
    flex-direction: row;
    align-items: center;
    justify-content: space-between;
  }
}
</style>

<style>
.v-dialog.order-side-dialog {
  justify-content: flex-end !important;
  align-items: stretch !important;
}

.v-dialog.order-side-dialog > .v-overlay__scrim {
  background: rgba(15, 23, 42, 0.56) !important;
  opacity: 1 !important;
  backdrop-filter: blur(2px);
}

.v-dialog.order-side-dialog > .order-side-dialog-content {
  position: fixed !important;
  top: 0 !important;
  right: 0 !important;
  bottom: 0 !important;
  left: auto !important;
  margin: 0 !important;
  width: min(520px, 100vw) !important;
  max-width: 100vw !important;
  height: 100% !important;
  max-height: 100% !important;
  border-radius: 0 !important;
  box-shadow: -8px 0 32px rgba(15, 23, 42, 0.22) !important;
}

.v-dialog.order-side-dialog > .order-side-dialog-content > .v-card {
  height: 100% !important;
  max-height: 100% !important;
  border-radius: 0 !important;
}
</style>
