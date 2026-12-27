<template>
  <v-card class="dashboard-chart cashflow-card" data-testid="sepay-cashflow" :aria-labelledby="headingId">
    <div class="dashboard-chart__heading">
      <span class="dashboard-chart__icon" aria-hidden="true">
        <v-icon size="20">mdi-bank-transfer</v-icon>
      </span>
      <div>
        <h2 :id="headingId">{{ t('sepay_home_title') }}</h2>
        <p>{{ t('sepay_home_source') }}</p>
      </div>
      <img src="/assets/sepay-blue.svg" alt="" class="cashflow-provider" />
    </div>

    <DashboardChartSkeleton v-if="loading" :label="t('loading')" />
    <div v-else-if="loadError" class="dashboard-chart__state" role="status">
      <span>{{ t('sepay_home_load_error') }}</span>
      <v-btn size="small" variant="tonal" @click="load">{{ t('retry') }}</v-btn>
    </div>
    <template v-else-if="report?.totals.transaction_count">
      <dl v-ascii-reveal class="cashflow-totals">
        <div v-for="metric in metrics" :key="metric.key" :class="`cashflow-total--${metric.key}`" data-ascii="surface">
          <dt>
            <span v-if="metric.color" class="cashflow-swatch" :style="{ backgroundColor: metric.color }" />
            {{ metric.label }}
          </dt>
          <dd data-ascii-value>{{ money.format(metric.amount) }}</dd>
        </div>
      </dl>

      <div class="cashflow-overview">
        <SePayCashflowChart class="cashflow-overview-chart" :daily="report.daily" :colors="seriesColors" />
        <h3 :id="`${headingId}-periods`" class="cashflow-table-heading cashflow-periods-heading">{{ t('sepay_home_period_table') }}</h3>
        <div class="cashflow-table-scroll cashflow-periods-scroll" role="region" tabindex="0" :aria-labelledby="`${headingId}-periods`">
          <table class="cashflow-table cashflow-periods" :aria-labelledby="`${headingId}-periods`">
            <thead>
              <tr>
                <th scope="col">{{ t('sepay_home_date') }}</th>
                <th scope="col" class="text-right">{{ t('sepay_home_money_in') }}</th>
                <th scope="col" class="text-right">{{ t('sepay_home_money_out') }}</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="day in report.daily" :key="day.date">
                <th scope="row">{{ formatCashflowPeriod(day, true) }}</th>
                <td class="text-right">{{ money.format(day.money_in) }}</td>
                <td class="text-right">{{ money.format(day.money_out) }}</td>
              </tr>
            </tbody>
          </table>
        </div>
      </div>

      <div class="cashflow-banks-heading">
        <h3 :id="`${headingId}-banks`" class="cashflow-table-heading">{{ t('sepay_home_banks') }}</h3>
        <span>{{ t('sepay_home_transaction_count', { count: count.format(report.totals.transaction_count) }) }}</span>
      </div>
      <div class="cashflow-table-scroll cashflow-banks-scroll" role="region" tabindex="0" :aria-labelledby="`${headingId}-banks`">
        <table class="cashflow-table cashflow-banks" :aria-labelledby="`${headingId}-banks`">
          <thead>
            <tr>
              <th scope="col">{{ t('sepay_home_bank') }}</th>
              <th scope="col" class="text-right">{{ t('sepay_home_money_in') }}</th>
              <th scope="col" class="text-right">{{ t('sepay_home_money_out') }}</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="bank in bankRows" :key="bank.key">
              <th scope="row">
                <div class="cashflow-bank">
                  <div class="cashflow-bank-logo">
                    <img
                      v-if="bank.logo && !failedLogos.has(bank.logo)"
                      :src="bank.logo"
                      alt=""
                      width="58"
                      height="23"
                      @error="failedLogos.add(bank.logo)"
                    >
                    <v-icon v-else aria-hidden="true" icon="mdi-bank-outline" size="20" />
                  </div>
                  <span class="cashflow-bank-name">{{ bank.name || t('sepay_home_unknown_bank') }}</span>
                </div>
              </th>
              <td class="text-right">{{ money.format(bank.money_in) }}</td>
              <td class="text-right">{{ money.format(bank.money_out) }}</td>
            </tr>
          </tbody>
        </table>
      </div>
    </template>
    <div v-else-if="report" class="dashboard-chart__state" role="status">
      <v-icon aria-hidden="true" :icon="report.connected ? 'mdi-bank-transfer' : 'mdi-connection'" />
      <span>{{ t(report.connected ? 'sepay_home_no_transactions' : 'sepay_home_setup_prompt') }}</span>
      <v-btn
        v-if="!report.connected && canConfigure"
        size="small"
        variant="tonal"
        color="primary"
        :to="{ name: 'settings', params: { tenantId }, query: { tab: 'sepay' } }"
      >
        {{ t('sepay_home_settings') }}
      </v-btn>
    </div>
  </v-card>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, reactive, ref, useId, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useTheme } from 'vuetify'
import api from '../../api'
import { resolveSePayBank } from '../../utils/sepay-bank'
import { formatCashflowPeriod } from './chartDate'
import DashboardChartSkeleton from './DashboardChartSkeleton.vue'
import SePayCashflowChart from './SePayCashflowChart.vue'
import { vAsciiReveal } from '../../utils/asciiReveal'

interface CashflowAmounts {
  money_in: number
  money_out: number
  transaction_count: number
}

interface CashflowReport {
  connected: boolean
  totals: CashflowAmounts
  daily: (CashflowAmounts & { date: string; end_date?: string })[]
  banks: (CashflowAmounts & { gateway: string })[]
}

const props = defineProps<{
  tenantId: string
  range: { from?: string; to?: string }
  canConfigure: boolean
}>()
const { t, locale } = useI18n()
const theme = useTheme()
const headingId = useId()
const report = ref<CashflowReport | null>(null)
const loading = ref(false)
const loadError = ref(false)
const failedLogos = reactive(new Set<string>())
let request: AbortController | undefined

const money = computed(() => new Intl.NumberFormat(locale.value, { style: 'currency', currency: 'VND' }))
const count = computed(() => new Intl.NumberFormat(locale.value))
const seriesColors = computed(() => theme.global.current.value.dark
  ? { in: '#5de0ba', out: '#9eaaff' }
  : { in: '#087f68', out: '#5766c4' })

const metrics = computed(() => {
  const { money_in: moneyIn = 0, money_out: moneyOut = 0 } = report.value?.totals ?? {}
  return [
    { key: 'in', label: t('sepay_home_money_in'), color: seriesColors.value.in, amount: moneyIn },
    { key: 'out', label: t('sepay_home_money_out'), color: seriesColors.value.out, amount: moneyOut },
    { key: 'net', label: t('sepay_home_net'), amount: moneyIn - moneyOut },
  ]
})

const bankRows = computed(() => {
  const grouped = new Map<string, ReturnType<typeof resolveSePayBank> & CashflowAmounts>()
  for (const row of report.value?.banks ?? []) {
    const bank = resolveSePayBank(row.gateway)
    const aggregate = grouped.get(bank.key)
    if (aggregate) {
      aggregate.money_in += row.money_in
      aggregate.money_out += row.money_out
    } else {
      grouped.set(bank.key, { ...bank, ...row })
    }
  }
  return [...grouped.values()].sort((a, b) => (b.money_in + b.money_out) - (a.money_in + a.money_out) || a.name.localeCompare(b.name))
})

async function load() {
  request?.abort()
  const current = new AbortController()
  request = current
  report.value = null
  loading.value = true
  loadError.value = false
  try {
    const { data } = await api.get<CashflowReport>(`/tenants/${props.tenantId}/dashboard/sepay`, {
      params: props.range,
      signal: current.signal,
    })
    if (!current.signal.aborted) report.value = data
  } catch {
    if (!current.signal.aborted) loadError.value = true
  } finally {
    if (!current.signal.aborted) loading.value = false
  }
}

watch([() => props.tenantId, () => props.range], load, { immediate: true })
onBeforeUnmount(() => request?.abort())
</script>

<style scoped>
.cashflow-provider { flex: none; width: 68px; margin-inline-start: auto; padding: 4px 6px; border-radius: 6px; background: white; }
.cashflow-card {
  container-type: inline-size;
  --cashflow-border: rgba(var(--v-theme-on-surface), 0.13);
  --cashflow-muted: rgba(var(--v-theme-on-surface), 0.72);
}

.dashboard-chart__heading h2,
.dashboard-chart__heading p {
  margin: 0;
}

.dashboard-chart__heading p,
.cashflow-banks-heading span {
  color: var(--cashflow-muted);
  font-size: 0.78rem;
}

.cashflow-totals {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 9px;
  margin: 0 0 12px;
  padding-bottom: 12px;
  border-bottom: 1px solid var(--cashflow-border);
}

.cashflow-totals dt {
  display: flex;
  align-items: center;
  gap: 5px;
  color: var(--cashflow-muted);
  font-size: 0.77rem;
}

.cashflow-swatch {
  width: 8px;
  height: 8px;
  border-radius: 2px;
  flex: none;
}

.cashflow-totals dd {
  margin: 4px 0 0;
  font-size: clamp(0.95rem, 3.4cqi, 1.25rem);
  font-weight: 700;
  letter-spacing: -0.025em;
  overflow-wrap: anywhere;
}

.cashflow-overview {
  display: grid;
  grid-template:
    ". periods-heading" auto
    "chart periods" minmax(220px, auto)
    / minmax(0, 1.2fr) minmax(0, 1fr);
  gap: 8px clamp(16px, 2.5cqi, 28px);
}

.cashflow-overview-chart {
  grid-area: chart;
  /* Let the scroll region size the row before Chart.js measures the canvas. */
  contain: size;
}

.cashflow-table-heading {
  margin: 0;
  font-size: 0.9rem;
  font-weight: 700;
}

.cashflow-periods-heading {
  grid-area: periods-heading;
}

.cashflow-table-scroll {
  max-height: 288px;
  overflow: auto;
}

.cashflow-periods-scroll {
  grid-area: periods;
}

.cashflow-periods tr > :first-child {
  padding-inline-start: 0;
}

.cashflow-banks-scroll {
  border: 1px solid var(--cashflow-border);
  border-radius: 8px;
}

.cashflow-table-scroll:focus-visible {
  outline: 2px solid rgb(var(--v-theme-primary));
  outline-offset: 2px;
}

.cashflow-totals dd,
.cashflow-table {
  font-variant-numeric: tabular-nums;
}

.cashflow-table {
  width: 100%;
  border-spacing: 0;
  font-size: 0.82rem;
}

.cashflow-table th,
.cashflow-table td {
  padding: 7px clamp(7px, 1.2cqi, 14px);
  text-align: left;
  vertical-align: middle;
}

.cashflow-table thead th {
  position: sticky;
  z-index: 1;
  top: 0;
  background: rgb(var(--v-theme-surface));
  border-bottom: 1px solid var(--cashflow-border);
  color: var(--cashflow-muted);
  white-space: nowrap;
}

.cashflow-table tbody th {
  font-weight: 600;
}

.cashflow-table tbody tr + tr > * {
  border-top: 1px solid var(--cashflow-border);
}

.cashflow-table td {
  white-space: nowrap;
}

.cashflow-table .text-right {
  text-align: right;
}

.cashflow-banks-heading {
  display: flex;
  justify-content: space-between;
  align-items: center;
  flex-wrap: wrap;
  gap: 4px 12px;
  margin: 18px 0 8px;
}

.cashflow-bank {
  display: flex;
  align-items: center;
  gap: 8px;
}

.cashflow-bank-logo {
  display: grid;
  place-items: center;
  width: 58px;
  height: 23px;
  flex: none;
  color: var(--cashflow-muted);
}

.cashflow-bank-logo img { width: 58px; height: 23px; object-fit: contain; }

:global(.v-theme--dark .cashflow-bank-logo img) {
  filter: drop-shadow(0 0 1px #ffffffb3);
}

.cashflow-bank-name { overflow-wrap: anywhere; }

@container (max-width: 680px) {
  .cashflow-overview {
    grid-template:
      "chart" 275px
      "periods-heading" auto
      "periods" auto
      / minmax(0, 1fr);
  }
}

@container (max-width: 345px) {
  .cashflow-totals { grid-template-columns: repeat(2, minmax(0, 1fr)); }
  .cashflow-total--net { grid-column: 1 / -1; }
  .cashflow-bank { align-items: flex-start; flex-direction: column; gap: 3px; }
}
</style>
