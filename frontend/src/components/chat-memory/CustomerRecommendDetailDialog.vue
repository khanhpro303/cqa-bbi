<template>
  <v-dialog
    :model-value="modelValue"
    :persistent="isOrderSideOpen"
    max-width="1120px"
    scrollable
    @update:model-value="handleMainDialogToggle"
  >
    <v-card
      v-if="customerCode"
      class="customer-detail-dialog"
      :class="{ 'main-window-disabled': isOrderSideOpen }"
      :inert="isOrderSideOpen"
      data-testid="customer-detail-card"
    >
      <v-card-title class="d-flex align-center flex-wrap ga-2 py-3 px-4 border-b">
        <v-icon color="primary" size="22">mdi-lightbulb-on-outline</v-icon>
        <div class="min-width-0">
          <div class="text-subtitle-1 font-weight-bold text-truncate">
            {{ formatCustomerTitle(customerCode, customer?.name) }}
          </div>
          <div class="d-flex align-center flex-wrap ga-2 text-caption text-medium-emphasis">
            <span v-if="customer?.region">{{ customer.region }}</span>
            <v-chip v-if="effectiveRfmSegment" size="x-small" :color="rfmSegmentColor(effectiveRfmSegment)" variant="tonal">
              {{ effectiveRfmSegment }}
            </v-chip>
            <span v-if="effectiveRfmCode" class="font-weight-medium tabular">{{ effectiveRfmCode }}</span>
            <span v-if="effectiveLastOrder"> · Mua gần nhất {{ formatRecommendDate(effectiveLastOrder) }}</span>
          </div>
        </div>
        <v-spacer />
        <v-btn icon="mdi-close" variant="text" size="small" aria-label="Đóng" :disabled="isOrderSideOpen" @click="closeMainDialog" />
      </v-card-title>

      <v-card-text class="pa-4 detail-dialog-body" data-testid="customer-detail-body">
        <!-- Customer overview strip -->
        <div v-ascii-reveal class="detail-kpis mb-4">
          <v-card variant="outlined" class="pa-3" data-ascii="surface">
            <div class="kpi-label">Tần suất 12 tháng</div>
            <div class="kpi-value tabular" data-ascii-value>
              {{ effectiveFrequency != null ? `${formatRecommendNumber(effectiveFrequency)} ngày nhập` : '—' }}
            </div>
            <div class="text-caption text-medium-emphasis">
              <template v-if="customer?.orders != null">Tổng {{ formatRecommendNumber(customer.orders) }} ngày trong lịch sử</template>
              <template v-else-if="result?.history?.orders != null">{{ formatRecommendNumber(result.history.orders) }} ngày trong kỳ</template>
              <template v-else>—</template>
            </div>
          </v-card>

          <v-card variant="outlined" class="pa-3" data-ascii="surface">
            <div class="kpi-label">Doanh số 12 tháng</div>
            <div class="kpi-value tabular" data-ascii-value>{{ effectiveMonetary != null ? formatRecommendMoney(effectiveMonetary) : '—' }}</div>
            <div class="text-caption text-medium-emphasis">
              <template v-if="effectiveRecencyDays != null">Đơn cuối cách đây {{ formatRecommendNumber(effectiveRecencyDays) }} ngày</template>
              <template v-else>—</template>
            </div>
          </v-card>

          <v-card variant="outlined" class="pa-3" data-ascii="surface">
            <div class="kpi-label">Chu kỳ nhắc nhập</div>
            <div class="kpi-value tabular" data-ascii-value>
              <span v-if="overdueCount > 0" class="text-error">{{ formatRecommendNumber(overdueCount) }} quá hạn</span>
              <span v-else class="text-success">0 quá hạn</span>
              <span class="text-body-2 text-medium-emphasis"> · {{ formatRecommendNumber(dueSoonCount) }} sắp đến hạn</span>
            </div>
            <div class="text-caption text-medium-emphasis">
              {{ formatRecommendNumber(cyclesList.length || customer?.cycles_count || 0) }} dòng đang theo dõi chu kỳ
            </div>
          </v-card>

          <v-card variant="outlined" class="pa-3" data-ascii="surface">
            <div class="kpi-label">Khẩu vị nhóm hàng</div>
            <div v-if="topGroups.length" class="d-flex flex-wrap ga-1 mt-1">
              <v-chip v-for="g in topGroups.slice(0, 3)" :key="g.group" size="x-small" color="primary" variant="tonal">
                {{ g.group }} {{ formatRecommendPercent(g.share) }}
              </v-chip>
            </div>
            <div v-else class="text-caption text-medium-emphasis mt-1">Chưa đủ dữ liệu nhóm hàng</div>
          </v-card>
        </div>

        <!-- Optional simulation of products customer is currently asking about -->
        <v-card variant="tonal" class="pa-3 mb-4">
          <div class="d-flex align-center flex-wrap ga-2">
            <v-combobox
              v-model="focusProducts"
              multiple
              chips
              closable-chips
              clearable
              density="compact"
              variant="outlined"
              bg-color="surface"
              hide-details
              label="Mô phỏng sản phẩm khách đang hỏi / giỏ hàng (tuỳ chọn)"
              placeholder="Nhập tên dòng, mã cha hoặc SKU rồi Enter"
              class="flex-grow-1"
              style="min-width: 240px;"
            />
            <v-btn color="primary" variant="flat" size="small" prepend-icon="mdi-refresh" :loading="loading" @click="loadDetail">
              Cập nhật gợi ý
            </v-btn>
          </div>
        </v-card>

        <v-progress-linear v-if="loading" indeterminate color="primary" class="mb-3" rounded />

        <v-alert v-if="loadError" type="error" variant="tonal" class="mb-4" role="alert">
          <div class="d-flex align-center justify-space-between flex-wrap ga-2">
            <span>{{ loadError }}</span>
            <v-btn size="small" variant="text" color="error" @click="loadDetail">Thử lại</v-btn>
          </div>
        </v-alert>

        <template v-if="result">
          <v-alert v-if="result.status !== 'success'" type="info" variant="tonal" class="mb-3">
            {{ result.message }}
          </v-alert>

          <v-alert v-if="result.unresolved_products?.length" type="warning" variant="tonal" density="compact" class="mb-3">
            Không nhận ra sản phẩm đang bàn: {{ result.unresolved_products.join(', ') }}
          </v-alert>

          <div v-if="result.status === 'success'" class="text-caption text-medium-emphasis mb-3">
            Nguồn tính: {{ querySourceLabel(result.based_on) }}
            <span v-if="result.products_in_focus?.length"> · Đang bàn: {{ result.products_in_focus.join(', ') }}</span>
            <span v-if="result.debug?.anchors?.length"> · Mốc upsell: {{ result.debug.anchors.join(', ') }}</span>
            <span v-if="result.debug?.cobuy_anchors?.length"> · Mốc mua kèm: {{ result.debug.cobuy_anchors.join(', ') }}</span>
            <span v-if="result.debug?.candidates != null"> · {{ result.debug.candidates }} ứng viên · loại: {{ droppedSummaryText(result.debug?.dropped) }}</span>
            <span v-if="result.debug && !result.debug.stock_checked" class="text-warning"> · chưa kiểm tra được tồn kho</span>
          </div>

          <v-tabs v-model="innerTab" color="primary" class="mb-3 border-b" density="compact">
            <v-tab value="top" data-testid="detail-tab-top">Gợi ý ưu tiên ({{ topItems.length }})</v-tab>
            <v-tab value="streams" data-testid="detail-tab-streams">Theo nhóm gợi ý ({{ streamItemTotal }})</v-tab>
            <v-tab value="cycles" data-testid="detail-tab-cycles">Chu kỳ nhập ({{ cyclesList.length }})</v-tab>
            <v-tab value="history" data-testid="detail-tab-history">Lịch sử 12 tháng</v-tab>
          </v-tabs>

          <!-- Inner Tab 1: Combined Top Recommendations -->
          <div v-if="innerTab === 'top'">
            <div v-if="topItems.length" class="table-scroll">
              <v-table density="compact" class="detail-table">
                <thead>
                  <tr>
                    <th>#</th>
                    <th>Dòng sản phẩm</th>
                    <th>Lý do gợi ý</th>
                    <th class="text-right">SL gợi ý</th>
                    <th class="text-right">Điểm</th>
                  </tr>
                </thead>
                <tbody>
                  <tr v-for="(it, idx) in topItems" :key="it.line">
                    <td class="tabular text-medium-emphasis">{{ Number(idx) + 1 }}</td>
                    <td>
                      <div class="font-weight-medium">
                        {{ it.line }}
                        <v-chip v-if="it.new_model" size="x-small" color="info" variant="tonal" class="ml-1">Mới</v-chip>
                      </div>
                      <div class="text-caption text-medium-emphasis">
                        {{ formatRecommendPriceRange(it) }}
                        <span v-if="it.stock != null">
                          ·
                          <span :class="it.stock > 0 ? 'text-success font-weight-medium' : 'text-error'">
                            {{ it.stock > 0 ? `tồn ${formatRecommendNumber(it.stock)}` : 'hết hàng' }}
                          </span>
                        </span>
                        <span v-if="it.brand"> · {{ it.brand }}</span>
                      </div>
                    </td>
                    <td>
                      <div class="d-flex flex-wrap ga-1 mb-1">
                        <v-chip v-for="l in it.labels || []" :key="l" size="x-small" color="primary" variant="tonal">{{ l }}</v-chip>
                      </div>
                      <div class="text-caption">{{ it.reason }}</div>
                    </td>
                    <td class="text-right tabular">
                      <div class="font-weight-medium">{{ it.suggested_qty ? formatRecommendNumber(it.suggested_qty) : '—' }}</div>
                      <div v-if="it.qty_basis" class="text-caption text-medium-emphasis">{{ qtyBasisLabel(it.qty_basis) }}</div>
                    </td>
                    <td class="text-right tabular">
                      <div class="font-weight-bold">{{ it.score }}</div>
                      <div v-if="it.score_parts" class="text-caption text-medium-emphasis text-no-wrap">
                        MC {{ it.score_parts.basket }} · TĐ {{ it.score_parts.vector }} · Hạn {{ it.score_parts.urgency }} · Giá {{ it.score_parts.price }}
                      </div>
                    </td>
                  </tr>
                </tbody>
              </v-table>
            </div>
            <div v-else class="text-center text-medium-emphasis py-6">
              Chưa có dòng gợi ý tổng hợp cho khách này. Hãy thử nhập sản phẩm khách đang hỏi ở trên hoặc xem tab Chu kỳ nhập / Lịch sử.
            </div>
          </div>

          <!-- Inner Tab 2: Recommendations by Stream -->
          <div v-else-if="innerTab === 'streams'">
            <v-row>
              <v-col v-for="stream in RECOMMEND_STREAMS" :key="stream.key" cols="12" md="6" lg="4">
                <v-card variant="outlined" class="pa-3 h-100">
                  <div class="d-flex align-center ga-2 mb-2">
                    <v-icon size="18" color="primary">{{ stream.icon }}</v-icon>
                    <span class="text-subtitle-2 font-weight-bold">{{ stream.title }}</span>
                    <v-chip size="x-small" variant="tonal" class="ml-auto">{{ (result[stream.key] || []).length }}</v-chip>
                  </div>
                  <div v-if="!(result[stream.key] || []).length" class="text-caption text-medium-emphasis py-2">Không có gợi ý trong nhóm này.</div>
                  <v-card v-for="it in result[stream.key]" :key="it.line" variant="tonal" class="pa-2 mb-2">
                    <div class="d-flex align-center flex-wrap ga-1">
                      <span class="font-weight-medium text-body-2">{{ it.line }}</span>
                      <v-chip v-if="it.new_model" size="x-small" color="info" variant="tonal">Mới</v-chip>
                      <v-chip v-for="l in it.labels || []" :key="l" size="x-small" color="primary" variant="tonal">{{ l }}</v-chip>
                    </div>
                    <div class="text-caption text-medium-emphasis">
                      {{ [it.parent_code, it.brand, (it.groups || []).join(', ')].filter(Boolean).join(' · ') }}
                    </div>
                    <div class="text-caption mt-1">
                      {{ formatRecommendPriceRange(it) }}
                      <span v-if="it.stock != null"> · tồn {{ formatRecommendNumber(it.stock) }}</span>
                      <span v-if="it.suggested_qty"> · SL gợi ý <b>{{ formatRecommendNumber(it.suggested_qty) }}</b></span>
                    </div>
                    <div class="text-caption mt-1">{{ it.reason }}</div>
                    <div class="text-caption text-medium-emphasis mt-1">
                      <span v-if="it.similarity">tương đồng {{ it.similarity }}</span>
                      <span v-if="it.anchor_similarity"> · với mốc {{ it.anchor_similarity }}</span>
                      <span v-if="it.cobuy_lift"> · lift {{ it.cobuy_lift }}</span>
                      <span v-if="it.cycle?.next_due"> · đến hạn {{ it.cycle.next_due }}</span>
                    </div>
                  </v-card>
                </v-card>
              </v-col>
            </v-row>
          </div>

          <!-- Inner Tab 3: Customer Repurchase Cycles -->
          <div v-else-if="innerTab === 'cycles'">
            <div v-if="cyclesList.length" class="table-scroll">
              <v-table density="compact" class="detail-table">
                <thead>
                  <tr>
                    <th>Dòng sản phẩm</th>
                    <th class="text-right">Chu kỳ (ngày)</th>
                    <th class="text-right">Số lần</th>
                    <th class="text-right">SL/lần</th>
                    <th>Lần cuối</th>
                    <th>Nên nhập lại từ</th>
                    <th>Trạng thái</th>
                  </tr>
                </thead>
                <tbody>
                  <tr v-for="cy in cyclesList" :key="cy.line">
                    <td class="font-weight-medium">{{ cy.line }}</td>
                    <td class="text-right tabular">{{ formatRecommendDecimal(cy.interval_days) }}</td>
                    <td class="text-right tabular">{{ formatRecommendNumber(cy.orders) }}</td>
                    <td class="text-right tabular">{{ formatRecommendDecimal(cy.avg_qty, 0) }}</td>
                    <td class="tabular">{{ formatRecommendDate(cy.last_order || cy.last_order_at) }}</td>
                    <td class="tabular">{{ formatRecommendDate(cy.next_due || cy.next_due_at) }}</td>
                    <td>
                      <v-chip size="x-small" :color="cycleStatusColor(cy.status)" variant="tonal">{{ cycleStatusLabel(cy.status) }}</v-chip>
                    </td>
                  </tr>
                </tbody>
              </v-table>
            </div>
            <div v-else class="text-center text-medium-emphasis py-6">Khách hàng chưa có dòng nào đủ số lần nhập để tính chu kỳ.</div>
          </div>

          <!-- Inner Tab 4: 12-Month Purchase History -->
          <div v-else-if="innerTab === 'history'">
            <template v-if="result.history && result.history.orders > 0">
              <div class="history-summary-bar text-body-2 mb-4">
                <b>{{ formatRecommendNumber(result.history.orders) }}</b> ngày nhập ·
                <b>{{ formatRecommendNumber(result.history.quantity) }}</b> sản phẩm ·
                <b>{{ formatRecommendMoney(result.history.amount) }}</b>
                <span v-if="result.history.first_order" class="text-medium-emphasis">
                  ({{ formatRecommendDate(result.history.first_order) }} – {{ formatRecommendDate(result.history.last_order) }})
                </span>
              </div>

              <!-- Top section: full-width table of top product lines -->
              <section class="mb-5" data-testid="history-top-lines-section">
                <div class="d-flex align-center justify-space-between flex-wrap ga-2 mb-2">
                  <div class="text-subtitle-2 font-weight-bold">Dòng hàng nhập nhiều</div>
                  <span v-if="(result.history.top_lines || []).length" class="text-caption text-medium-emphasis tabular">
                    {{ formatRecommendNumber((result.history.top_lines || []).length) }} dòng
                  </span>
                </div>
                <div class="table-scroll">
                  <v-table density="compact" hover class="detail-table history-lines-table border rounded w-100">
                    <thead>
                      <tr>
                        <th>Dòng</th>
                        <th class="text-right">SL</th>
                        <th class="text-right">Số lần</th>
                        <th>Lần cuối</th>
                        <th class="text-right">Doanh số</th>
                      </tr>
                    </thead>
                    <tbody>
                      <tr v-for="l in result.history.top_lines || []" :key="l.line">
                        <td>
                          {{ l.line }}
                          <span v-if="!l.still_sold" class="text-caption text-medium-emphasis">(ngừng bán)</span>
                        </td>
                        <td class="text-right tabular">{{ formatRecommendNumber(l.quantity) }}</td>
                        <td class="text-right tabular">{{ formatRecommendNumber(l.orders) }}</td>
                        <td class="tabular">{{ formatRecommendDate(l.last_order) }}</td>
                        <td class="text-right tabular">{{ l.amount ? formatRecommendMoney(l.amount) : '—' }}</td>
                      </tr>
                    </tbody>
                  </v-table>
                </div>
              </section>

              <!-- Bottom section: compact invoice cards for recent orders -->
              <section class="pt-4 border-t" data-testid="history-recent-orders-section">
                <div class="d-flex align-center justify-space-between flex-wrap ga-2 mb-3">
                  <div class="d-flex align-center ga-2">
                    <div class="text-subtitle-2 font-weight-bold">Đơn hàng gần đây</div>
                    <v-chip v-if="(result.history.recent_orders || []).length" size="x-small" variant="tonal">
                      {{ formatRecommendNumber((result.history.recent_orders || []).length) }} ngày
                    </v-chip>
                  </div>
                  <span v-if="(result.history.recent_orders || []).length" class="text-caption text-medium-emphasis">
                    Chọn ngày để xem chi tiết từng SKU
                  </span>
                </div>

                <div v-if="(result.history.recent_orders || []).length" class="invoice-grid">
                  <button
                    v-for="ord in result.history.recent_orders"
                    :key="ord.date"
                    type="button"
                    class="invoice-slip"
                    :class="{ 'invoice-slip-active': selectedOrder?.date === ord.date }"
                    :disabled="isOrderSideOpen"
                    :data-testid="`recent-order-card-${ord.date}`"
                    @click="openOrderDetail(ord, $event.currentTarget)"
                  >
                    <div class="invoice-slip-head">
                      <div class="d-flex align-center ga-2 min-width-0">
                        <span class="invoice-slip-icon" aria-hidden="true">
                          <v-icon size="16" color="primary">mdi-receipt-text-outline</v-icon>
                        </span>
                        <span class="invoice-slip-date tabular">{{ formatRecommendDate(ord.date) }}</span>
                      </div>
                      <span class="invoice-slip-action">
                        Xem chi tiết
                        <v-icon size="15">mdi-chevron-right</v-icon>
                      </span>
                    </div>

                    <div class="invoice-perforation" aria-hidden="true" />

                    <div class="invoice-slip-body">
                      <div class="invoice-metric-row">
                        <span class="invoice-metric-label">Giá trị mặt hàng hiển thị</span>
                        <span class="invoice-metric-value tabular">{{ orderAmountText(ord) }}</span>
                      </div>
                      <div class="invoice-metric-row">
                        <span class="invoice-metric-label">Số items đã mua</span>
                        <span class="invoice-metric-value tabular">{{ orderItemsText(ord) }}</span>
                      </div>
                    </div>
                  </button>
                </div>
                <div v-else class="text-caption text-medium-emphasis">Không có đơn gần đây.</div>
              </section>
            </template>
            <div v-else class="text-center text-medium-emphasis py-6">Không có lịch sử nhập hàng trong 12 tháng gần nhất.</div>
          </div>
        </template>
      </v-card-text>

      <v-card-actions class="px-4 py-3 border-t">
        <v-spacer />
        <v-btn variant="outlined" :disabled="isOrderSideOpen" @click="closeMainDialog">Đóng</v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>

  <CustomerOrderSidePanel
    :model-value="isOrderSideOpen"
    :order="selectedOrder"
    :customer-title="formatCustomerTitle(customerCode, customer?.name)"
    @update:model-value="handleSidePanelToggle"
    @after-leave="restoreOrderFocus"
  />
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import api from '../../api'
import CustomerOrderSidePanel from './CustomerOrderSidePanel.vue'
import {
  type CustomerInsightRow,
  type RecentOrderSummary,
  RECOMMEND_STREAMS,
  cycleStatusColor,
  cycleStatusLabel,
  droppedSummaryText,
  formatCustomerTitle,
  formatRecommendDate,
  formatRecommendDecimal,
  formatRecommendMoney,
  formatRecommendNumber,
  formatRecommendPercent,
  formatRecommendPriceRange,
  orderItemCount,
  orderTotalAmount,
  orderTotalQuantity,
  qtyBasisLabel,
  querySourceLabel,
  recommendErrText,
  rfmSegmentColor,
} from '../../utils/recommend-job'
import { vAsciiReveal } from '../../utils/asciiReveal'

const props = defineProps<{
  modelValue: boolean
  tenantId: string
  customerCode: string
  customer?: CustomerInsightRow | null
}>()

const emit = defineEmits<{
  'update:modelValue': [value: boolean]
}>()

const loading = ref(false)
const loadError = ref('')
const result = ref<any>(null)
const focusProducts = ref<string[]>([])
const innerTab = ref<'top' | 'streams' | 'cycles' | 'history'>('top')
const selectedOrder = ref<RecentOrderSummary | null>(null)
const isOrderSideOpen = computed(() => props.modelValue && selectedOrder.value !== null)
let orderTrigger: HTMLElement | null = null

function openOrderDetail(order: RecentOrderSummary, trigger?: EventTarget | null) {
  orderTrigger = trigger instanceof HTMLElement ? trigger : null
  selectedOrder.value = order
}

function restoreOrderFocus() {
  if (props.modelValue && orderTrigger?.isConnected) orderTrigger.focus()
  orderTrigger = null
}

function closeOrderDetail() {
  selectedOrder.value = null
}

function handleSidePanelToggle(open: boolean) {
  if (!open) closeOrderDetail()
}

function handleMainDialogToggle(open: boolean) {
  if (!open && isOrderSideOpen.value) return
  emit('update:modelValue', open)
}

function closeMainDialog() {
  if (isOrderSideOpen.value) return
  emit('update:modelValue', false)
}

function orderAmountText(order: RecentOrderSummary): string {
  const total = orderTotalAmount(order)
  return total !== null ? formatRecommendMoney(total) : '—'
}

function orderItemsText(order: RecentOrderSummary): string {
  const count = orderItemCount(order)
  const qty = orderTotalQuantity(order)
  if (qty > 0) {
    return `${formatRecommendNumber(count)} mặt hàng · SL ${formatRecommendNumber(qty)}`
  }
  return `${formatRecommendNumber(count)} mặt hàng`
}

const topItems = computed(() => (Array.isArray(result.value?.top) ? result.value.top : []))
const streamItemTotal = computed(() =>
  RECOMMEND_STREAMS.reduce((sum, s) => sum + ((result.value?.[s.key] || []).length as number), 0),
)
const cyclesList = computed(() => {
  const fromDebug = result.value?.debug?.cycles
  if (Array.isArray(fromDebug) && fromDebug.length) return fromDebug
  const fromHistory = result.value?.repurchase_cycles
  return Array.isArray(fromHistory) ? fromHistory : []
})

const effectiveRfmSegment = computed(
  () => props.customer?.rfm_segment || result.value?.debug?.rfm?.segment || result.value?.customer_segment?.segment || '',
)
const effectiveRfmCode = computed(
  () => props.customer?.rfm || result.value?.debug?.rfm?.score || result.value?.customer_segment?.rfm || '',
)
const effectiveFrequency = computed(
  () => props.customer?.frequency ?? result.value?.debug?.rfm?.frequency ?? result.value?.customer_segment?.order_days_12m ?? null,
)
const effectiveMonetary = computed(
  () => props.customer?.monetary ?? result.value?.debug?.rfm?.monetary ?? result.value?.customer_segment?.sales_12m ?? null,
)
const effectiveRecencyDays = computed(
  () => props.customer?.recency_days ?? result.value?.debug?.rfm?.recency_days ?? result.value?.customer_segment?.days_since_last_order ?? null,
)
const effectiveLastOrder = computed(
  () => props.customer?.last_order_at || result.value?.history?.last_order || '',
)

const overdueCount = computed(() => {
  if (cyclesList.value.length) return cyclesList.value.filter((c: any) => c.status === 'overdue').length
  return props.customer?.overdue_count || 0
})
const dueSoonCount = computed(() => {
  if (cyclesList.value.length) return cyclesList.value.filter((c: any) => c.status === 'due_soon').length
  return props.customer?.due_soon_count || 0
})
const topGroups = computed(() => {
  if (props.customer?.top_groups?.length) return props.customer.top_groups
  if (Array.isArray(result.value?.debug?.top_groups) && result.value.debug.top_groups.length) return result.value.debug.top_groups
  if (Array.isArray(result.value?.history?.top_groups)) return result.value.history.top_groups
  return []
})

let requestSeq = 0
async function loadDetail() {
  if (!props.customerCode) return
  const seq = ++requestSeq
  const code = props.customerCode
  selectedOrder.value = null
  loading.value = true
  loadError.value = ''
  try {
    const { data } = await api.post(`/tenants/${props.tenantId}/recommendations/test`, {
      customer_code: code,
      products: focusProducts.value,
      goal: 'all',
      with_history: true,
    })
    if (seq !== requestSeq || code !== props.customerCode) return
    result.value = data
    if (data?.status !== 'success' && (!Array.isArray(data?.top) || data.top.length === 0)) {
      if (cyclesList.value.length > 0) innerTab.value = 'cycles'
      else if (data?.history?.orders > 0) innerTab.value = 'history'
    }
  } catch (e) {
    if (seq === requestSeq) {
      result.value = null
      loadError.value = recommendErrText(e)
    }
  } finally {
    if (seq === requestSeq) loading.value = false
  }
}

watch(innerTab, (tab) => {
  if (tab !== 'history') selectedOrder.value = null
})

watch(
  () => [props.modelValue, props.customerCode, props.tenantId] as const,
  ([open, code], prev) => {
    if (!open) {
      selectedOrder.value = null
      return
    }
    if (!code) return
    const prevCode = prev?.[1]
    if (code !== prevCode) {
      focusProducts.value = []
      result.value = null
      innerTab.value = 'top'
      selectedOrder.value = null
    }
    void loadDetail()
  },
  { immediate: true },
)

defineExpose({ loadDetail, result, innerTab, focusProducts, selectedOrder, isOrderSideOpen, openOrderDetail, closeOrderDetail })
</script>

<style scoped>
.min-width-0 { min-width: 0; }
.customer-detail-dialog {
  transition: opacity 0.2s ease, filter 0.2s ease;
}
.customer-detail-dialog.main-window-disabled {
  opacity: 0.42;
  filter: grayscale(0.15);
  pointer-events: none;
  user-select: none;
}
.customer-detail-dialog.main-window-disabled .detail-dialog-body {
  overflow-y: hidden !important;
}
.detail-kpis {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 12px;
}
.kpi-label {
  color: rgba(var(--v-theme-on-surface), .62);
  font-size: 12px;
  margin-bottom: 4px;
}
.kpi-value {
  font-size: 18px;
  font-weight: 700;
  line-height: 1.3;
}
.tabular { font-variant-numeric: tabular-nums; }
.table-scroll { overflow-x: auto; -webkit-overflow-scrolling: touch; }
.detail-table thead th {
  background: rgba(var(--v-theme-on-surface), .035);
  color: rgba(var(--v-theme-on-surface), .75);
  font-size: 12px;
  font-weight: 600;
  white-space: nowrap;
}
.detail-table td {
  vertical-align: top;
  padding-top: 8px !important;
  padding-bottom: 8px !important;
}
.history-lines-table {
  width: 100%;
}
.history-summary-bar {
  display: inline-flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 4px;
  padding: 8px 12px;
  border-radius: 8px;
  background: rgba(var(--v-theme-on-surface), .035);
  border: 1px solid rgba(var(--v-border-color), var(--v-border-opacity));
}
.invoice-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(260px, 1fr));
  gap: 12px;
}
.invoice-slip {
  appearance: none;
  display: flex;
  flex-direction: column;
  width: 100%;
  text-align: left;
  border-radius: 10px;
  border: 1px solid rgba(var(--v-border-color), var(--v-border-opacity));
  background: rgb(var(--v-theme-surface));
  color: inherit;
  cursor: pointer;
  padding: 0;
  overflow: hidden;
  transition: border-color 0.16s ease, box-shadow 0.16s ease, transform 0.16s ease, background-color 0.16s ease;
}
.invoice-slip:hover:not(:disabled) {
  border-color: rgba(var(--v-theme-primary), 0.55);
  box-shadow: 0 4px 14px rgba(15, 23, 42, 0.08);
  transform: translateY(-1px);
}
.invoice-slip:focus-visible {
  outline: 2px solid rgb(var(--v-theme-primary));
  outline-offset: 2px;
}
.invoice-slip-active {
  border-color: rgb(var(--v-theme-primary));
  background: rgba(var(--v-theme-primary), 0.04);
}
.invoice-slip:disabled {
  cursor: default;
}
.invoice-slip-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  padding: 11px 14px 10px;
}
.invoice-slip-icon {
  width: 26px;
  height: 26px;
  border-radius: 7px;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  background: rgba(var(--v-theme-primary), 0.09);
  flex-shrink: 0;
}
.invoice-slip-date {
  font-size: 14px;
  font-weight: 700;
}
.invoice-slip-action {
  display: inline-flex;
  align-items: center;
  gap: 2px;
  font-size: 12px;
  font-weight: 600;
  color: rgb(var(--v-theme-primary));
  white-space: nowrap;
}
.invoice-perforation {
  position: relative;
  margin: 0 12px;
  border-top: 1px dashed rgba(var(--v-border-color), 0.75);
}
.invoice-perforation::before,
.invoice-perforation::after {
  content: '';
  position: absolute;
  top: -6px;
  width: 11px;
  height: 11px;
  border-radius: 50%;
  background: rgb(var(--v-theme-surface));
  border: 1px solid rgba(var(--v-border-color), var(--v-border-opacity));
}
.invoice-perforation::before { left: -18px; }
.invoice-perforation::after { right: -18px; }
.invoice-slip-body {
  display: flex;
  flex-direction: column;
  gap: 6px;
  padding: 10px 14px 12px;
}
.invoice-metric-row {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: 8px;
}
.invoice-metric-label {
  font-size: 12px;
  color: rgba(var(--v-theme-on-surface), 0.62);
  flex-shrink: 0;
}
.invoice-metric-value {
  font-size: 13px;
  font-weight: 600;
  text-align: right;
}
@media (max-width: 960px) {
  .detail-kpis { grid-template-columns: repeat(2, minmax(0, 1fr)); }
}
@media (max-width: 520px) {
  .detail-kpis { grid-template-columns: 1fr; }
  .invoice-grid { grid-template-columns: 1fr; }
}
</style>
