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
    </div>

    <DashboardChartSkeleton v-if="loading" :label="t('loading')" />
    <div v-else-if="loadError" class="dashboard-chart__state" role="status">
      <span>{{ t('sepay_home_load_error') }}</span>
      <v-btn size="small" variant="tonal" @click="load">{{ t('retry') }}</v-btn>
    </div>
    <template v-else-if="report?.totals.transaction_count">
      <dl class="cashflow-totals">
        <div v-for="metric in metrics" :key="metric.key" :class="`cashflow-total--${metric.key}`">
          <dt>
            <span v-if="metric.color" class="cashflow-swatch" :style="{ backgroundColor: metric.color }" />
            {{ metric.label }}
          </dt>
          <dd>{{ money.format(metric.amount) }}</dd>
        </div>
      </dl>

      <SePayCashflowChart :daily="report.daily" :colors="seriesColors" />
      <details class="cashflow-details" @toggle="showChartData = ($event.currentTarget as HTMLDetailsElement).open">
        <summary>{{ t('sepay_home_show_data') }}</summary>
        <v-table v-if="showChartData" density="compact" :aria-label="t('sepay_home_chart')">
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
        </v-table>
      </details>

      <div class="cashflow-banks-heading">
        <h3>{{ t('sepay_home_banks') }}</h3>
        <span>{{ t('sepay_home_transaction_count', { count: count.format(report.totals.transaction_count) }) }}</span>
      </div>
      <ul class="cashflow-banks">
        <li v-for="bank in visibleBanks" :key="bank.key">
          <div class="cashflow-bank-logo" :class="{ 'cashflow-bank-logo--brand': bank.logo && !failedLogos.has(bank.logo) }">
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
          <div class="cashflow-bank-data">
            <div class="cashflow-bank-name">{{ bank.name || t('sepay_home_unknown_bank') }}</div>
            <dl>
              <div>
                <dt>{{ t('sepay_home_money_in') }}</dt>
                <dd>{{ money.format(bank.money_in) }}</dd>
              </div>
              <div>
                <dt>{{ t('sepay_home_money_out') }}</dt>
                <dd>{{ money.format(bank.money_out) }}</dd>
              </div>
            </dl>
          </div>
        </li>
      </ul>
      <v-btn
        v-if="bankRows.length > bankPreviewCount"
        class="align-self-start"
        variant="text"
        size="small"
        :aria-expanded="showAllBanks"
        :append-icon="showAllBanks ? 'mdi-chevron-up' : 'mdi-chevron-down'"
        @click="showAllBanks = !showAllBanks"
      >
        {{ t(showAllBanks ? 'sepay_home_fewer_banks' : 'sepay_home_all_banks') }}
      </v-btn>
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
const showAllBanks = ref(false)
const showChartData = ref(false)
const failedLogos = reactive(new Set<string>())
const bankPreviewCount = 3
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
const visibleBanks = computed(() => showAllBanks.value ? bankRows.value : bankRows.value.slice(0, bankPreviewCount))

async function load() {
  request?.abort()
  const current = new AbortController()
  request = current
  report.value = null
  showAllBanks.value = false
  showChartData.value = false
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
.cashflow-card {
  container-type: inline-size;
  --cashflow-border: rgba(var(--v-theme-on-surface), 0.13);
  --cashflow-muted: rgba(var(--v-theme-on-surface), 0.72);
}

.dashboard-chart__heading h2,
.dashboard-chart__heading p,
.cashflow-banks-heading h3 {
  margin: 0;
}

.dashboard-chart__heading p,
.cashflow-banks-heading span,
.cashflow-details {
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

.cashflow-totals dd,
.cashflow-banks dd,
.cashflow-details table {
  font-variant-numeric: tabular-nums;
}

.cashflow-details summary {
  width: fit-content;
  padding-block: 6px;
  cursor: pointer;
}

.cashflow-details summary:focus-visible {
  outline: 2px solid rgb(var(--v-theme-primary));
  outline-offset: 2px;
}

.cashflow-details th {
  text-align: left;
  font-weight: 600;
}

.cashflow-banks-heading {
  display: flex;
  justify-content: space-between;
  align-items: center;
  flex-wrap: wrap;
  column-gap: 8px;
  margin-top: 6px;
  padding-top: 10px;
  border-top: 1px solid var(--cashflow-border);
}

.cashflow-banks-heading h3 {
  font-size: 0.87rem;
  font-weight: 700;
}

.cashflow-banks {
  list-style: none;
  padding: 0;
  margin: 4px 0 0;
}

.cashflow-banks li {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 6px 0;
}

.cashflow-banks li + li { border-top: 1px solid var(--cashflow-border); }

.cashflow-bank-logo {
  display: grid;
  place-items: center;
  width: 66px;
  height: 34px;
  flex: none;
  border: 1px solid var(--cashflow-border);
  border-radius: 7px;
  color: var(--cashflow-muted);
}

.cashflow-bank-logo--brand { background: #fff; }
.cashflow-bank-logo img { width: 58px; height: 23px; object-fit: contain; }
.cashflow-bank-data { flex: 1; min-width: 0; font-size: 0.8rem; }
.cashflow-bank-name { font-weight: 700; overflow-wrap: anywhere; }

.cashflow-bank-data dl {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 6px;
}

.cashflow-bank-data dt { color: var(--cashflow-muted); font-size: 0.72rem; }
.cashflow-bank-data dd { margin: 0; font-weight: 600; overflow-wrap: anywhere; }

@container (max-width: 345px) {
  .cashflow-totals { grid-template-columns: repeat(2, minmax(0, 1fr)); }
  .cashflow-total--net { grid-column: 1 / -1; }
}
</style>
