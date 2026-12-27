<template>
  <div class="rec-insights">
    <!-- Top context & quick links -->
    <v-card variant="outlined" class="pa-3 mb-4">
      <div class="d-flex align-center flex-wrap ga-3">
        <div class="min-width-0 flex-grow-1">
          <div class="d-flex align-center flex-wrap ga-2">
            <span class="text-subtitle-2 font-weight-bold">Tổng hợp gợi ý sản phẩm theo khách hàng</span>
            <v-chip v-if="savedSalesTenant" size="x-small" color="primary" variant="tonal">
              Nguồn: {{ savedSalesTenant }}
            </v-chip>
            <v-chip v-else-if="!loading" size="x-small" color="warning" variant="tonal">
              Chưa gắn DB bán hàng
            </v-chip>
          </div>
          <div class="text-caption text-medium-emphasis mt-1">
            Cập nhật gần nhất: <b>{{ formatRecommendTime(lastRunAt) }}</b>
            <span v-if="historyText !== '—'"> · Khoảng lịch sử: {{ historyText }}</span>
          </div>
        </div>
        <div class="d-flex align-center flex-wrap ga-2">
          <v-btn variant="outlined" size="small" prepend-icon="mdi-refresh" :loading="loading" @click="load">Tải lại</v-btn>
          <v-btn v-if="canViewAgents" variant="outlined" size="small" prepend-icon="mdi-tune" :to="`/${tenantId}/recommendations`">
            Thông số gợi ý
          </v-btn>
          <v-btn v-if="canViewJobs && primaryJobId" variant="outlined" size="small" prepend-icon="mdi-robot" :to="`/${tenantId}/jobs/${primaryJobId}`">
            Chi tiết tác vụ
          </v-btn>
        </div>
      </div>
    </v-card>

    <v-alert v-if="loadError" type="error" variant="tonal" class="mb-4" role="alert">{{ loadError }}</v-alert>
    <v-alert v-if="latestStatusError" type="warning" variant="tonal" density="compact" class="mb-4">
      Lần làm mới gần nhất gặp lỗi ({{ formatRecommendTime(status.finished_at) }}): {{ latestStatusError }}. Dữ liệu bên dưới giữ từ lần chạy thành công trước đó.
    </v-alert>
    <v-alert v-if="!loading && !loadError && !hasInsightData" type="info" variant="tonal" class="mb-4">
      Chưa có dữ liệu gợi ý khách hàng. Hãy kiểm tra nguồn DB bán hàng và chạy tác vụ <b>Gợi ý sản phẩm: làm mới hằng đêm</b> trong mục Công việc.
    </v-alert>

    <!-- 4 KPI Scorecards (consistent with RecommendationJob) -->
    <div v-ascii-reveal class="scorecards mb-4">
      <v-card v-for="tile in tiles" :key="tile.label" class="pa-4" data-ascii="surface">
        <div class="stat-content">
          <div>
            <div class="info-label">{{ tile.label }}</div>
            <div class="stat-value tabular" data-ascii-value>{{ tile.value }}</div>
          </div>
          <v-icon :color="tile.color" size="30">{{ tile.icon }}</v-icon>
        </div>
        <div class="text-caption text-medium-emphasis mt-1">{{ tile.hint }}</div>
      </v-card>
    </div>

    <!-- Breakdown Row: RFM Segments + Repurchase Cycle Health -->
    <v-row v-if="rfmSegments.length || totalCycleSummaryCount > 0" class="mb-4">
      <v-col cols="12" md="6">
        <v-card class="pa-4 h-100">
          <div class="d-flex align-center justify-space-between ga-2 mb-3">
            <div class="text-subtitle-1 font-weight-bold">
              <v-icon start size="small">mdi-account-group-outline</v-icon>Phân khúc khách hàng (RFM)
            </div>
            <v-btn v-if="customerSegment" size="x-small" variant="text" color="primary" @click="toggleSegment(customerSegment)">
              Bỏ lọc
            </v-btn>
          </div>
          <div v-if="rfmSegments.length" class="breakdown-list">
            <button
              v-for="seg in rfmSegments"
              :key="seg.segment || '__empty'"
              type="button"
              class="breakdown-row"
              :class="{ 'breakdown-row-active': customerSegment === seg.segment && seg.segment !== '' }"
              :disabled="!seg.segment"
              @click="seg.segment && toggleSegment(seg.segment)"
            >
              <div class="d-flex align-center justify-space-between ga-2 mb-1">
                <div class="d-flex align-center flex-wrap ga-1 min-width-0">
                  <v-chip size="x-small" :color="rfmSegmentColor(seg.segment)" variant="tonal">
                    {{ seg.segment || 'Chưa phân khúc' }}
                  </v-chip>
                  <v-chip v-if="seg.due_customers > 0" size="x-small" color="warning" variant="outlined">
                    {{ formatRecommendNumber(seg.due_customers) }} cần nhắc
                  </v-chip>
                </div>
                <div class="text-caption text-no-wrap tabular">
                  <b>{{ formatRecommendNumber(seg.customers) }}</b> KH · {{ formatCompactMoney(seg.monetary) }}
                </div>
              </div>
              <v-progress-linear
                :model-value="segmentPercent(seg.customers)"
                :color="rfmSegmentColor(seg.segment)"
                height="6"
                rounded
              />
            </button>
          </div>
          <div v-else class="text-caption text-medium-emphasis py-4 text-center">Chưa có phân khúc RFM.</div>
        </v-card>
      </v-col>

      <v-col cols="12" md="6">
        <v-card class="pa-4 h-100">
          <div class="d-flex align-center justify-space-between ga-2 mb-3">
            <div class="text-subtitle-1 font-weight-bold">
              <v-icon start size="small">mdi-calendar-refresh</v-icon>Tình trạng chu kỳ nhập hàng
            </div>
            <span class="text-caption text-medium-emphasis">Bấm để xem chi tiết</span>
          </div>
          <div v-if="totalCycleSummaryCount > 0" class="breakdown-list">
            <button
              v-for="item in cycleHealthRows"
              :key="item.status"
              type="button"
              class="breakdown-row"
              @click="jumpToCycleStatus(item.status)"
            >
              <div class="d-flex align-center justify-space-between ga-2 mb-1">
                <div class="d-flex align-center ga-2">
                  <v-chip size="x-small" :color="cycleStatusColor(item.status)" variant="tonal">
                    {{ cycleStatusLabel(item.status) }}
                  </v-chip>
                  <span class="text-caption text-medium-emphasis tabular">
                    {{ formatRecommendNumber(item.customers) }} khách
                  </span>
                </div>
                <div class="text-caption text-no-wrap tabular">
                  <b>{{ formatRecommendNumber(item.cycles) }}</b> dòng ({{ item.percent }}%)
                </div>
              </div>
              <v-progress-linear
                :model-value="item.percent"
                :color="cycleStatusColor(item.status)"
                height="6"
                rounded
              />
            </button>
          </div>
          <div v-else class="text-caption text-medium-emphasis py-4 text-center">Chưa có chu kỳ nhập hàng nào được tính.</div>
        </v-card>
      </v-col>
    </v-row>

    <!-- Main Tabbed Insights Card -->
    <v-card class="results-card">
      <v-tabs v-model="subTab" class="results-tabs" color="primary">
        <v-tab value="customers" prepend-icon="mdi-account-search-outline" data-testid="insights-subtab-customers">
          Khách hàng &amp; Gợi ý
        </v-tab>
        <v-tab value="cycles" prepend-icon="mdi-calendar-refresh" data-testid="insights-subtab-cycles">
          Chu kỳ nhắc nhập
        </v-tab>
        <v-tab value="cobuy" prepend-icon="mdi-cart-plus" data-testid="insights-subtab-cobuy">
          Hàng hay mua kèm
        </v-tab>
      </v-tabs>
      <v-divider />

      <!-- Sub-tab 1: Customer Overview & Recommendation Drill-down -->
      <div v-if="subTab === 'customers'" class="pa-4">
        <div class="d-flex align-center flex-wrap ga-2 mb-3">
          <v-chip-group v-model="customerFilter" column mandatory selected-class="text-primary" @update:model-value="loadCustomers(1)">
            <v-chip v-for="f in customerFilters" :key="f.value" :value="f.value" size="small" variant="outlined">
              {{ f.title }}
            </v-chip>
          </v-chip-group>
        </div>

        <v-row dense class="mb-3">
          <v-col cols="12" md="5">
            <v-text-field
              v-model="customerQuery"
              density="compact"
              variant="outlined"
              hide-details
              clearable
              prepend-inner-icon="mdi-magnify"
              placeholder="Tìm mã KH hoặc tên khách"
              data-testid="insights-customer-search"
            />
          </v-col>
          <v-col cols="12" sm="6" md="4">
            <v-select
              v-model="customerSegment"
              :items="segmentOptions"
              label="Phân khúc RFM"
              density="compact"
              variant="outlined"
              hide-details
              clearable
              data-testid="insights-segment-filter"
              @update:model-value="loadCustomers(1)"
            />
          </v-col>
          <v-col cols="12" sm="6" md="3">
            <v-select
              v-model="customerSort"
              :items="customerSortOptions"
              label="Sắp xếp theo"
              density="compact"
              variant="outlined"
              hide-details
              @update:model-value="loadCustomers(1)"
            />
          </v-col>
        </v-row>

        <div class="results-table-panel">
          <table class="results-table rec-table customer-insights-table" role="table" aria-label="Tổng hợp gợi ý theo khách hàng">
            <thead>
              <tr>
                <th>Khách hàng</th>
                <th>Phân khúc RFM</th>
                <th>Mua gần nhất</th>
                <th class="text-right">12 tháng</th>
                <th>Khẩu vị nhóm hàng</th>
                <th>Cần nhắc nhập</th>
                <th class="text-right">Chi tiết</th>
              </tr>
            </thead>
            <tbody>
              <tr v-if="customersLoading">
                <td colspan="7" class="text-grey table-empty-cell">Đang tải...</td>
              </tr>
              <tr v-else-if="customersError">
                <td colspan="7" class="text-error table-empty-cell">{{ customersError }}</td>
              </tr>
              <tr v-else-if="!customers.length">
                <td colspan="7" class="text-grey table-empty-cell">Không có khách hàng nào khớp bộ lọc.</td>
              </tr>
              <tr
                v-for="c in customers"
                v-else
                :key="c.customer_code"
                class="result-row cursor-pointer"
                tabindex="0"
                @click="openCustomerDetail(c)"
                @keydown.enter.prevent="openCustomerDetail(c)"
              >
                <td data-label="Khách hàng">
                  <div class="cell-customer font-weight-medium" :title="formatCustomerTitle(c.customer_code, c.name)">
                    {{ c.customer_code }}<span v-if="cleanCustomerName(c.customer_code, c.name)" class="font-weight-regular text-medium-emphasis"> · {{ cleanCustomerName(c.customer_code, c.name) }}</span>
                  </div>
                  <div class="text-caption text-medium-emphasis">
                    <span v-if="c.region">{{ c.region }} · </span>{{ formatRecommendNumber(c.orders) }} ngày nhập · {{ formatRecommendNumber(c.lines) }} dòng
                  </div>
                </td>
                <td data-label="Phân khúc RFM">
                  <div class="d-flex align-center flex-wrap ga-1">
                    <v-chip v-if="c.rfm_segment" size="x-small" :color="rfmSegmentColor(c.rfm_segment)" variant="tonal">
                      {{ c.rfm_segment }}
                    </v-chip>
                    <span v-else class="text-caption text-medium-emphasis">—</span>
                  </div>
                  <div v-if="c.rfm" class="text-caption text-medium-emphasis tabular mt-1">{{ c.rfm }}</div>
                </td>
                <td data-label="Mua gần nhất" class="tabular">
                  <div>{{ formatRecommendDate(c.last_order_at) }}</div>
                  <div class="text-caption text-medium-emphasis">{{ formatRecommendNumber(c.recency_days) }} ngày trước</div>
                </td>
                <td data-label="12 tháng" class="text-right tabular">
                  <div class="font-weight-medium">{{ formatRecommendMoney(c.monetary) }}</div>
                  <div class="text-caption text-medium-emphasis">{{ formatRecommendNumber(c.frequency) }} đơn</div>
                </td>
                <td data-label="Khẩu vị nhóm hàng">
                  <div v-if="c.top_groups?.length" class="d-flex flex-wrap ga-1">
                    <v-chip v-for="g in c.top_groups.slice(0, 2)" :key="g.group" size="x-small" variant="outlined">
                      {{ g.group }} {{ formatRecommendPercent(g.share) }}
                    </v-chip>
                  </div>
                  <span v-else class="text-caption text-medium-emphasis">
                    {{ c.has_vector ? 'Đã có vector' : 'Chưa có vector' }}
                  </span>
                </td>
                <td data-label="Cần nhắc nhập">
                  <div v-if="c.overdue_count > 0 || c.due_soon_count > 0" class="d-flex flex-wrap ga-1 mb-1">
                    <v-chip v-if="c.overdue_count > 0" size="x-small" color="error" variant="tonal">
                      {{ formatRecommendNumber(c.overdue_count) }} quá hạn
                    </v-chip>
                    <v-chip v-if="c.due_soon_count > 0" size="x-small" color="warning" variant="tonal">
                      {{ formatRecommendNumber(c.due_soon_count) }} sắp đến hạn
                    </v-chip>
                  </div>
                  <div v-else class="text-caption text-medium-emphasis">
                    {{ c.cycles_count > 0 ? `${formatRecommendNumber(c.cycles_count)} chu kỳ ổn` : 'Chưa có chu kỳ' }}
                  </div>
                  <div v-if="c.due_lines?.length" class="text-caption text-medium-emphasis due-preview" :title="c.due_lines.map(d => d.line).join(', ')">
                    {{ c.due_lines.map(d => d.line).join(', ') }}
                  </div>
                </td>
                <td data-label="Chi tiết" class="text-right">
                  <v-btn
                    size="x-small"
                    color="primary"
                    variant="tonal"
                    prepend-icon="mdi-eye-outline"
                    :data-testid="`view-customer-${c.customer_code}`"
                    @click.stop="openCustomerDetail(c)"
                    @keydown.enter.stop
                  >
                    Xem gợi ý
                  </v-btn>
                </td>
              </tr>
            </tbody>
          </table>
        </div>

        <div class="d-flex align-center justify-space-between flex-wrap ga-2 mt-3">
          <div class="text-caption text-medium-emphasis">
            Tổng {{ formatRecommendNumber(customerTotal) }} khách hàng
          </div>
          <v-pagination
            v-if="customerTotal > perPage"
            v-model="customerPage"
            :length="Math.ceil(customerTotal / perPage)"
            density="compact"
            @update:model-value="loadCustomers"
          />
        </div>
      </div>

      <!-- Sub-tab 2: Repurchase Cycles (reuses RecommendationJob table layout + click-to-inspect customer) -->
      <div v-else-if="subTab === 'cycles'" class="pa-4">
        <div class="d-flex align-center flex-wrap ga-2 mb-2">
          <v-chip-group v-model="cycleStatus" column mandatory selected-class="text-primary">
            <v-chip v-for="f in cycleFilters" :key="f.value" :value="f.value" size="small" variant="outlined">
              {{ f.title }}<span v-if="f.count != null" class="ml-1 text-grey">({{ formatRecommendNumber(f.count) }})</span>
            </v-chip>
          </v-chip-group>
          <div class="results-actions">
            <v-text-field
              v-model="cycleQuery"
              density="compact"
              variant="outlined"
              hide-details
              clearable
              prepend-inner-icon="mdi-magnify"
              placeholder="Mã KH hoặc tên dòng"
              class="search-field"
            />
            <v-btn v-if="cycleTableSort" size="small" variant="text" class="text-medium-emphasis" @click="cycleTableSort = null">
              Bỏ sắp xếp
            </v-btn>
          </div>
        </div>
        <p class="text-caption text-medium-emphasis mb-3">
          Bấm vào một dòng để xem chi tiết gợi ý sản phẩm và lịch sử của khách hàng đó. Mặc định xếp theo độ gấp, tối đa {{ formatRecommendNumber(cycleLimit) }} dòng.
        </p>
        <div class="results-table-panel">
          <table class="results-table rec-table cycle-table" role="table" aria-label="Chu kỳ nhắc nhập">
            <RecommendationTableHeader
              :columns="cycleColumns"
              :sort="cycleTableSort"
              :numeric-columns="['interval_days', 'orders', 'avg_qty']"
              @sort="cycleTableSort = nextTableSort(cycleTableSort, $event)"
            />
            <tbody role="rowgroup">
              <tr v-if="cyclesLoading"><td colspan="8" class="text-grey table-empty-cell">Đang tải...</td></tr>
              <tr v-else-if="cyclesError"><td colspan="8" class="text-error table-empty-cell">{{ cyclesError }}</td></tr>
              <tr v-else-if="!cycles.length"><td colspan="8" class="text-grey table-empty-cell">Không có dòng nào.</td></tr>
              <tr
                v-for="r in sortedCycles"
                v-else
                :key="r.customer_code + '\0' + r.line"
                class="result-row cursor-pointer"
                @click="openCustomerByCode(r.customer_code, r.name)"
              >
                <td :data-label="cycleColumns.customer_code">
                  <div class="cell-customer text-primary" :title="formatCustomerTitle(r.customer_code, r.name)">
                    <span class="font-weight-medium">{{ r.customer_code }}</span>
                    <span v-if="cleanCustomerName(r.customer_code, r.name)" class="text-medium-emphasis"> · {{ cleanCustomerName(r.customer_code, r.name) }}</span>
                  </div>
                </td>
                <td :data-label="cycleColumns.line"><div class="cell-line" :title="r.line">{{ r.line }}</div></td>
                <td :data-label="cycleColumns.interval_days" class="text-right tabular">
                  <span v-if="r.variation > 0.5" class="text-medium-emphasis mr-1" title="Các lần nhập không đều">~</span>{{ formatRecommendDecimal(r.interval_days) }} ngày
                </td>
                <td :data-label="cycleColumns.orders" class="text-right tabular">{{ formatRecommendNumber(r.orders) }}</td>
                <td :data-label="cycleColumns.avg_qty" class="text-right tabular" :title="formatRecommendDecimal(r.avg_qty, 3)">{{ formatRecommendDecimal(r.avg_qty, 0) }}</td>
                <td :data-label="cycleColumns.last_order_at" class="tabular">{{ formatRecommendDate(r.last_order_at) }}</td>
                <td :data-label="cycleColumns.next_due_at" class="tabular">{{ formatRecommendDate(r.next_due_at) }}</td>
                <td :data-label="cycleColumns.status">
                  <v-chip size="small" :color="cycleStatusColor(r.status)" variant="tonal">{{ cycleStatusLabel(r.status) }}</v-chip>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
      </div>

      <!-- Sub-tab 3: Bought Together Matrix (reuses RecommendationJob table layout) -->
      <div v-else class="pa-4">
        <div class="d-flex align-center flex-wrap ga-2 mb-2">
          <v-select v-model="cobuySort" :items="cobuySorts" label="Ưu tiên cặp" density="compact" variant="outlined" hide-details class="sort-select" />
          <div class="results-actions">
            <v-text-field
              v-model="cobuyQuery"
              density="compact"
              variant="outlined"
              hide-details
              clearable
              prepend-inner-icon="mdi-magnify"
              placeholder="Tên dòng"
              class="search-field"
            />
            <v-btn v-if="cobuyTableSort" size="small" variant="text" class="text-medium-emphasis" @click="cobuyTableSort = null">
              Bỏ sắp xếp
            </v-btn>
          </div>
        </div>
        <p class="text-caption text-medium-emphasis mb-3">
          Cách đọc: "Khi nhập A thì 70% cũng nhập B" nghĩa là cứ 10 lần khách nhập dòng A thì 7 lần họ nhập thêm dòng B trong cùng ngày.
          "Gấp mấy lần bình thường" lớn hơn 1 là hai dòng đi cùng nhau thật. Tối đa {{ formatRecommendNumber(cobuyLimit) }} cặp.
        </p>
        <div class="results-table-panel">
          <table class="results-table rec-table cobuy-table" role="table" aria-label="Hàng hay mua kèm">
            <RecommendationTableHeader
              :columns="cobuyColumns"
              :sort="cobuyTableSort"
              :numeric-columns="['confidence', 'lift', 'pair_baskets', 'a_baskets', 'avg_qty_b']"
              @sort="cobuyTableSort = nextTableSort(cobuyTableSort, $event)"
            />
            <tbody role="rowgroup">
              <tr v-if="cobuyLoading"><td colspan="7" class="text-grey table-empty-cell">Đang tải...</td></tr>
              <tr v-else-if="cobuyError"><td colspan="7" class="text-error table-empty-cell">{{ cobuyError }}</td></tr>
              <tr v-else-if="!cobuyRules.length"><td colspan="7" class="text-grey table-empty-cell">Chưa có cặp nào.</td></tr>
              <tr v-for="r in sortedCobuyRules" v-else :key="r.line_a + '\0' + r.line_b" class="result-row">
                <td :data-label="cobuyColumns.line_a"><div class="cell-line" :title="r.line_a">{{ r.line_a }}</div></td>
                <td :data-label="cobuyColumns.line_b"><div class="cell-line" :title="r.line_b">{{ r.line_b }}</div></td>
                <td :data-label="cobuyColumns.confidence" class="text-right tabular">{{ formatRecommendPercent(r.confidence) }}</td>
                <td :data-label="cobuyColumns.lift" class="text-right tabular">{{ formatRecommendDecimal(r.lift) }}×</td>
                <td :data-label="cobuyColumns.pair_baskets" class="text-right tabular">{{ formatRecommendNumber(r.pair_baskets) }}</td>
                <td :data-label="cobuyColumns.a_baskets" class="text-right tabular">{{ formatRecommendNumber(r.a_baskets) }}</td>
                <td :data-label="cobuyColumns.avg_qty_b" class="text-right tabular" :title="formatRecommendDecimal(r.avg_qty_b, 3)">{{ formatRecommendDecimal(r.avg_qty_b, 0) }}</td>
              </tr>
            </tbody>
          </table>
        </div>
      </div>
    </v-card>

    <CustomerRecommendDetailDialog
      v-model="detailOpen"
      :tenant-id="tenantId"
      :customer-code="detailCustomerCode"
      :customer="detailCustomerRow"
    />
  </div>
</template>

<script setup lang="ts">
import { computed, onUnmounted, ref, watch } from 'vue'
import api from '../../api'
import RecommendationTableHeader from '../RecommendationTableHeader.vue'
import CustomerRecommendDetailDialog from './CustomerRecommendDetailDialog.vue'
import {
  type CustomerInsightRow,
  type CycleStatusSummary,
  type RFMSegmentSummary,
  type TableSort,
  cleanCustomerName,
  cycleStatusColor,
  cycleStatusLabel,
  formatCompactMoney,
  formatCustomerTitle,
  formatRecommendDate,
  formatRecommendDecimal,
  formatRecommendMoney,
  formatRecommendNumber,
  formatRecommendPercent,
  formatRecommendTime,
  isValidRecommendDate,
  nextTableSort,
  recommendDateValue,
  recommendErrText,
  rfmSegmentColor,
  sortTableRows,
} from '../../utils/recommend-job'
import { vAsciiReveal } from '../../utils/asciiReveal'

const props = defineProps<{
  tenantId: string
  canViewJobs?: boolean
  canViewAgents?: boolean
  customerRequest?: { code: string; name?: string; seq: number } | null
}>()

const perPage = 20
const base = computed(() => `/tenants/${props.tenantId}/recommendations`)

const loading = ref(false)
const loadError = ref('')
const status = ref<any>({})
const counts = ref<any>({})
const jobs = ref<any[]>([])
const savedSalesTenant = ref('')
const historyMonths = ref(0)

const rfmSegments = ref<RFMSegmentSummary[]>([])
const cycleSummary = ref<Record<string, CycleStatusSummary>>({})

const subTab = ref<'customers' | 'cycles' | 'cobuy'>('customers')

const customers = ref<CustomerInsightRow[]>([])
const customerTotal = ref(0)
const customerPage = ref(1)
const customerQuery = ref('')
const customerSegment = ref<string | null>(null)
const customerFilter = ref('all')
const customerSort = ref('urgency')
const customersLoading = ref(false)
const customersError = ref('')

const cycles = ref<any[]>([])
const cycleCounts = ref<Record<string, number>>({})
const cycleLimit = ref(200)
const cycleStatus = ref('due')
const cycleQuery = ref('')
const cyclesLoading = ref(false)
const cyclesError = ref('')
const cycleTableSort = ref<TableSort | null>(null)

const cobuyRules = ref<any[]>([])
const cobuyLimit = ref(200)
const cobuyQuery = ref('')
const cobuySort = ref('pairs')
const cobuyLoading = ref(false)
const cobuyError = ref('')
const cobuyTableSort = ref<TableSort | null>(null)

const detailOpen = ref(false)
const detailCustomerCode = ref('')
const detailCustomerRow = ref<CustomerInsightRow | null>(null)

let disposed = false

const primaryJobId = computed(() => jobs.value[0]?.id || '')
const lastRunAt = computed(() => {
  const t = status.value?.finished_at
  return t && !String(t).startsWith('0001-') ? String(t) : ''
})
const latestStatusError = computed(() => (isValidRecommendDate(status.value?.finished_at) && status.value?.ok === false ? status.value?.error || 'Không rõ lỗi' : ''))
const historyText = computed(() => {
  const since = status.value?.history_since
  if (historyMonths.value && since) return `${historyMonths.value} tháng gần nhất (từ ${formatRecommendDate(since)})`
  return historyMonths.value ? `${historyMonths.value} tháng gần nhất` : '—'
})
const hasInsightData = computed(
  () =>
    (counts.value?.customers || 0) > 0 ||
    (counts.value?.cycles || 0) > 0 ||
    (counts.value?.cobuy_rules || 0) > 0 ||
    customers.value.length > 0,
)

const overdueCycleCount = computed(() => cycleSummary.value.overdue?.cycles ?? status.value?.overdue_cycles ?? 0)
const dueSoonCycleCount = computed(
  () => cycleSummary.value.due_soon?.cycles ?? Math.max(0, (counts.value?.due_cycles || 0) - overdueCycleCount.value),
)

const tiles = computed(() => [
  {
    label: 'Khách cần nhắc nhập',
    value: formatRecommendNumber(counts.value.due_customers),
    icon: 'mdi-account-clock',
    color: 'warning',
    hint: `${formatRecommendNumber(overdueCycleCount.value)} dòng quá hạn · ${formatRecommendNumber(dueSoonCycleCount.value)} sắp đến hạn`,
  },
  {
    label: 'Khách đã có "khẩu vị"',
    value: formatRecommendNumber(counts.value.profiles),
    icon: 'mdi-account-heart',
    color: 'success',
    hint: `Trên tổng ${formatRecommendNumber(counts.value.customers)} khách có lịch sử nhập`,
  },
  {
    label: 'Chu kỳ nhập đã tính',
    value: formatRecommendNumber(counts.value.cycles),
    icon: 'mdi-calendar-refresh',
    color: 'primary',
    hint: `${formatRecommendNumber(counts.value.lines)} dòng SP · ${formatRecommendNumber(counts.value.vector_lines)} có vector`,
  },
  {
    label: 'Cặp hàng hay mua kèm',
    value: formatRecommendNumber(counts.value.cobuy_rules),
    icon: 'mdi-cart-plus',
    color: 'info',
    hint: 'Luật mua kèm đang dùng để gợi ý cho khách',
  },
])

const totalRfmCustomers = computed(() => rfmSegments.value.reduce((sum, s) => sum + s.customers, 0))
function segmentPercent(n: number) {
  return totalRfmCustomers.value > 0 ? Math.round((n / totalRfmCustomers.value) * 100) : 0
}

const cycleStatusOrder = ['overdue', 'due_soon', 'not_due', 'lapsed'] as const
const totalCycleSummaryCount = computed(() =>
  cycleStatusOrder.reduce((sum, s) => sum + (cycleSummary.value[s]?.cycles || 0), 0),
)
const cycleHealthRows = computed(() => {
  const total = totalCycleSummaryCount.value
  return cycleStatusOrder.map(st => {
    const entry = cycleSummary.value[st] || { cycles: 0, customers: 0 }
    return {
      status: st,
      cycles: entry.cycles,
      customers: entry.customers,
      percent: total > 0 ? Math.round((entry.cycles / total) * 100) : 0,
    }
  })
})

const customerFilters = [
  { title: 'Tất cả', value: 'all' },
  { title: 'Cần nhắc nhập', value: 'due' },
  { title: 'Có dòng quá hạn', value: 'overdue' },
  { title: 'Sắp đến hạn', value: 'due_soon' },
  { title: 'Có vector khẩu vị', value: 'with_profile' },
]

const customerSortOptions = [
  { title: 'Ưu tiên cần nhắc', value: 'urgency' },
  { title: 'Nhiều dòng cần nhắc nhất', value: 'due_count' },
  { title: 'Doanh số 12 tháng cao nhất', value: 'monetary' },
  { title: 'Nhiều đơn 12 tháng nhất', value: 'orders' },
  { title: 'Mua gần nhất', value: 'recent' },
  { title: 'Mã khách hàng (A–Z)', value: 'code' },
]

const segmentOptions = computed(() => [
  { title: 'Tất cả phân khúc', value: '' },
  ...rfmSegments.value.filter(s => s.segment).map(s => ({ title: `${s.segment} (${formatRecommendNumber(s.customers)})`, value: s.segment })),
])

const cycleFilters = computed(() => [
  { title: 'Cần nhắc', value: 'due', count: (cycleCounts.value.due_soon || 0) + (cycleCounts.value.overdue || 0) },
  { title: 'Quá hạn', value: 'overdue', count: cycleCounts.value.overdue || 0 },
  { title: 'Sắp đến hạn', value: 'due_soon', count: cycleCounts.value.due_soon || 0 },
  { title: 'Có vẻ đã ngừng nhập', value: 'lapsed', count: cycleCounts.value.lapsed || 0 },
  { title: 'Chưa đến hạn', value: 'not_due', count: cycleCounts.value.not_due || 0 },
  { title: 'Tất cả', value: '', count: null },
])

const cobuySorts = [
  { title: 'Nhập chung nhiều lần nhất', value: 'pairs' },
  { title: 'Tỉ lệ nhập kèm cao nhất', value: 'confidence' },
  { title: 'Gấp nhiều lần bình thường nhất', value: 'lift' },
]

const cycleColumns = {
  customer_code: 'Khách',
  line: 'Dòng sản phẩm',
  interval_days: 'Bao lâu nhập 1 lần',
  orders: 'Số ngày có nhập',
  avg_qty: 'SL trung bình/ngày nhập',
  last_order_at: 'Lần cuối',
  next_due_at: 'Nên nhập lại từ',
  status: 'Trạng thái',
}

const cobuyColumns = {
  line_a: 'Khi khách nhập (A)',
  line_b: 'Thường nhập kèm (B)',
  confidence: 'Tỉ lệ nhập kèm',
  lift: 'Gấp mấy lần bình thường',
  pair_baskets: 'Số lần nhập chung',
  a_baskets: 'Số lần nhập A',
  avg_qty_b: 'SL B trung bình/lần mua kèm',
}

const sortedCycles = computed(() =>
  sortTableRows(cycles.value, cycleTableSort.value, (row, column) => {
    if (column === 'last_order_at' || column === 'next_due_at') return recommendDateValue(row[column])
    if (column === 'status') return cycleStatusLabel(row.status)
    return row[column]
  }),
)
const sortedCobuyRules = computed(() => sortTableRows(cobuyRules.value, cobuyTableSort.value, (row, column) => row[column]))

let loadSeq = 0
async function load() {
  if (disposed) return
  const seq = ++loadSeq
  const tenant = props.tenantId
  loading.value = true
  loadError.value = ''

  const [statusRes, settingsRes] = await Promise.allSettled([
    api.get(`${base.value}/status`),
    api.get(`${base.value}/settings`),
  ])
  if (disposed || seq !== loadSeq || tenant !== props.tenantId) return

  if (statusRes.status === 'fulfilled') {
    status.value = statusRes.value.data?.status || {}
    counts.value = statusRes.value.data?.counts || {}
    jobs.value = statusRes.value.data?.jobs || []
  } else {
    loadError.value = 'Không tải được số liệu gợi ý: ' + recommendErrText(statusRes.reason)
  }
  if (settingsRes.status === 'fulfilled') {
    savedSalesTenant.value = settingsRes.value.data?.sales_tenant || ''
    historyMonths.value = settingsRes.value.data?.settings?.history_months || 0
  }
  loading.value = false

  await loadCustomers(1)
  if (subTab.value === 'cycles') void loadCycles()
  if (subTab.value === 'cobuy') void loadCobuy()
}

let customerSeq = 0
let customerTimer: ReturnType<typeof setTimeout> | undefined
async function loadCustomers(page = customerPage.value) {
  const seq = ++customerSeq
  customerPage.value = page
  customersLoading.value = true
  customersError.value = ''
  try {
    const { data } = await api.get(`${base.value}/customer-insights`, {
      params: {
        page,
        per_page: perPage,
        q: customerQuery.value || undefined,
        segment: customerSegment.value || undefined,
        filter: customerFilter.value === 'all' ? undefined : customerFilter.value,
        sort: customerSort.value,
      },
    })
    if (disposed || seq !== customerSeq) return
    customers.value = data?.customers || []
    customerTotal.value = data?.total || 0
    if (Array.isArray(data?.rfm_segments)) rfmSegments.value = data.rfm_segments
    if (data?.cycle_summary) cycleSummary.value = data.cycle_summary
  } catch (e) {
    if (!disposed && seq === customerSeq) {
      customers.value = []
      customerTotal.value = 0
      customersError.value = recommendErrText(e)
    }
  } finally {
    if (!disposed && seq === customerSeq) customersLoading.value = false
  }
}

let cycleSeq = 0
let cycleTimer: ReturnType<typeof setTimeout> | undefined
async function loadCycles() {
  const seq = ++cycleSeq
  cyclesLoading.value = true
  cyclesError.value = ''
  try {
    const { data } = await api.get(`${base.value}/cycles`, { params: { status: cycleStatus.value, q: cycleQuery.value || '' } })
    if (disposed || seq !== cycleSeq) return
    cycles.value = data?.cycles || []
    cycleCounts.value = data?.counts || {}
    cycleLimit.value = data?.limit || 200
  } catch (e) {
    if (!disposed && seq === cycleSeq) cyclesError.value = recommendErrText(e)
  } finally {
    if (!disposed && seq === cycleSeq) cyclesLoading.value = false
  }
}

let cobuySeq = 0
let cobuyTimer: ReturnType<typeof setTimeout> | undefined
async function loadCobuy() {
  const seq = ++cobuySeq
  cobuyLoading.value = true
  cobuyError.value = ''
  try {
    const { data } = await api.get(`${base.value}/cobuy`, { params: { q: cobuyQuery.value || '', sort: cobuySort.value } })
    if (disposed || seq !== cobuySeq) return
    cobuyRules.value = data?.rules || []
    cobuyLimit.value = data?.limit || 200
  } catch (e) {
    if (!disposed && seq === cobuySeq) cobuyError.value = recommendErrText(e)
  } finally {
    if (!disposed && seq === cobuySeq) cobuyLoading.value = false
  }
}

function toggleSegment(segment: string) {
  customerSegment.value = customerSegment.value === segment ? null : segment
  subTab.value = 'customers'
  void loadCustomers(1)
}

function jumpToCycleStatus(nextStatus: string) {
  cycleStatus.value = nextStatus
  subTab.value = 'cycles'
  void loadCycles()
}

function openCustomerDetail(row: CustomerInsightRow) {
  detailCustomerRow.value = row
  detailCustomerCode.value = row.customer_code
  detailOpen.value = true
}

function openCustomerByCode(code: string, name?: string) {
  const normalized = (code || '').trim().toUpperCase()
  if (!normalized) return
  const matched = customers.value.find(c => c.customer_code.toUpperCase() === normalized) || null
  detailCustomerRow.value = matched || (name ? ({ customer_code: normalized, name } as CustomerInsightRow) : null)
  detailCustomerCode.value = normalized
  detailOpen.value = true
}

watch(customerQuery, () => {
  clearTimeout(customerTimer)
  customerTimer = setTimeout(() => void loadCustomers(1), 300)
})
watch([cycleStatus, cycleQuery], () => {
  clearTimeout(cycleTimer)
  cycleTimer = setTimeout(() => void loadCycles(), 300)
})
watch([cobuyQuery, cobuySort], () => {
  clearTimeout(cobuyTimer)
  cobuyTimer = setTimeout(() => void loadCobuy(), 300)
})
watch(cobuySort, () => {
  cobuyTableSort.value = null
})
watch(subTab, t => {
  if (t === 'cycles' && !cycles.value.length) void loadCycles()
  if (t === 'cobuy' && !cobuyRules.value.length) void loadCobuy()
})

watch(
  () => props.tenantId,
  () => {
    status.value = {}
    counts.value = {}
    jobs.value = []
    rfmSegments.value = []
    cycleSummary.value = {}
    customers.value = []
    cycles.value = []
    cobuyRules.value = []
    customerSegment.value = null
    customerFilter.value = 'all'
    customerQuery.value = ''
    void load()
  },
  { immediate: true },
)

watch(
  () => props.customerRequest,
  req => {
    if (req?.code) openCustomerByCode(req.code, req.name)
  },
  { immediate: true },
)

onUnmounted(() => {
  disposed = true
  clearTimeout(customerTimer)
  clearTimeout(cycleTimer)
  clearTimeout(cobuyTimer)
})

defineExpose({
  load,
  loadCustomers,
  loadCycles,
  loadCobuy,
  openCustomerDetail,
  openCustomerByCode,
  toggleSegment,
  jumpToCycleStatus,
  subTab,
  customers,
  customerTotal,
  customerSegment,
  customerFilter,
  cycleStatus,
  rfmSegments,
  cycleSummary,
  detailOpen,
  detailCustomerCode,
})
</script>

<style scoped>
.rec-insights { min-width: 0; max-width: 100%; }
.min-width-0 { min-width: 0; }
.scorecards {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 16px;
}
.info-label {
  color: rgba(var(--v-theme-on-surface), .62);
  font-size: 13px;
  margin-bottom: 4px;
}
.stat-content {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
}
.stat-value {
  font-size: 24px;
  font-weight: 700;
  line-height: 1.3;
}
.stat-content .v-icon { opacity: .65; }
.tabular { font-variant-numeric: tabular-nums; }

.breakdown-list {
  display: flex;
  flex-direction: column;
  gap: 8px;
}
.breakdown-row {
  appearance: none;
  display: block;
  width: 100%;
  text-align: left;
  padding: 8px 10px;
  border-radius: 8px;
  border: 1px solid rgba(var(--v-border-color), var(--v-border-opacity));
  background: transparent;
  color: inherit;
  cursor: pointer;
  transition: background-color .15s ease, border-color .15s ease;
}
.breakdown-row:hover:not(:disabled) {
  background: rgba(var(--v-theme-on-surface), .035);
}
.breakdown-row:focus-visible {
  outline: 2px solid rgb(var(--v-theme-primary));
  outline-offset: 1px;
}
.breakdown-row-active {
  border-color: rgb(var(--v-theme-primary));
  background: rgba(var(--v-theme-primary), .06);
}
.breakdown-row:disabled {
  cursor: default;
  opacity: .8;
}

.results-card { container-type: inline-size; }
.results-table {
  width: 100%;
  table-layout: fixed;
  border-collapse: collapse;
  font-size: 14px;
}
.results-table :deep(th), .results-table td {
  vertical-align: middle;
  overflow-wrap: anywhere;
}
.results-table :deep(th), .customer-insights-table thead th {
  padding: 10px 8px;
  border-bottom: 1px solid rgba(var(--v-border-color), var(--v-border-opacity));
  background: rgba(var(--v-theme-on-surface), .035);
  color: rgba(var(--v-theme-on-surface), .75);
  font-size: 12px;
  font-weight: 600;
  text-align: left;
}
.customer-insights-table thead th.text-right {
  text-align: right;
}
.results-table td {
  padding: 10px 8px;
  border-bottom: 1px solid rgba(var(--v-border-color), var(--v-border-opacity));
}
.result-row:hover {
  background: rgba(var(--v-theme-on-surface), .035);
}
.cursor-pointer { cursor: pointer; }
.results-table :deep(.v-chip) {
  max-width: 100%;
  height: auto;
  min-height: 22px;
  white-space: normal;
}
.due-preview {
  max-width: 240px;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.table-empty-cell {
  text-align: center;
  padding: 24px 12px !important;
}
.results-actions {
  display: flex;
  align-items: center;
  gap: 8px;
  max-width: 100%;
  margin-inline-start: auto;
}
.search-field { flex: 1 1 260px; width: 260px; min-width: 0; max-width: 100%; }
.sort-select { flex: 0 1 285px; min-width: 220px; max-width: 100%; }

@container (min-width: 741px) {
  .customer-insights-table th:nth-child(1) { width: 20%; }
  .customer-insights-table th:nth-child(2) { width: 13%; }
  .customer-insights-table th:nth-child(3) { width: 12%; }
  .customer-insights-table th:nth-child(4) { width: 12%; }
  .customer-insights-table th:nth-child(5) { width: 17%; }
  .customer-insights-table th:nth-child(6) { width: 17%; }
  .customer-insights-table th:nth-child(7) { width: 9%; }
  .cycle-table :deep(th:nth-child(1)) { width: 16%; }
  .cycle-table :deep(th:nth-child(2)) { width: 21%; }
  .cycle-table :deep(th:last-child) { width: 14%; }
  .cobuy-table :deep(th:nth-child(-n+2)) { width: 19%; }
}
@container (max-width: 740px) {
  .results-tabs { height: auto; }
  .results-tabs :deep(.v-slide-group__content) { flex: 1 1 0; min-width: 0; flex-wrap: wrap; }
  .results-tabs :deep(.v-tab) { flex: 1 1 auto; }
  .results-table, .results-table :deep(thead), .results-table tbody, .results-table tbody > tr, .results-table td { display: block; }
  .results-table .result-row {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(min(100%, 140px), 1fr));
  }
  /* Card mode: the column headers stay usable as sort buttons, but as one
     scrolling strip instead of a grey grid taller than a card. */
  .results-table :deep(thead > tr) {
    display: flex;
    gap: 4px;
    margin-bottom: 12px;
    overflow-x: auto;
    scrollbar-width: none;
  }
  .results-table :deep(th) { display: block; flex: 0 0 auto; border: 0; border-radius: 4px; white-space: nowrap; }
  .results-table :deep(th .sort-button) { min-height: 36px; width: auto; }
  .result-row {
    margin-bottom: 8px;
    padding: 4px;
    border: 1px solid rgba(var(--v-border-color), var(--v-border-opacity));
    border-radius: 6px;
  }
  .results-table td { min-width: 0; border: 0; }
  .results-table td.text-right { text-align: left !important; }
  .results-table td[data-label]::before {
    display: block;
    margin-bottom: 2px;
    color: rgba(var(--v-theme-on-surface), .68);
    font-size: 12px;
    font-weight: 600;
    content: attr(data-label);
    content: attr(data-label) / '';
  }
}
@media (max-width: 960px) {
  .scorecards { grid-template-columns: repeat(2, minmax(0, 1fr)); }
}
@media (max-width: 600px) {
  .results-actions { width: 100%; }
  .sort-select { flex: 1 1 100%; min-width: 0; }
}
@media (max-width: 480px) {
  .scorecards { gap: 12px; }
  .info-label { font-size: 12px; }
}
</style>
