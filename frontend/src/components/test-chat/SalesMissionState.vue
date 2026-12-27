<!-- The sandbox mission as the system sees it: offers, floor, the lot, what the bot reads and what happened. -->
<template>
  <div data-testid="sc-state">
    <div class="state-grid text-body-2">
      <span class="text-medium-emphasis">{{ $t('sm_col_lot') }}</span>
      <span data-testid="sc-state-lot">
        {{ mission.quantity }} {{ mission.product_name }}
        <span v-if="mission.lot_mode === 'line'" class="text-caption text-medium-emphasis">
          · {{ $t('sm_lot_row_line', { code: mission.line_code, n: (mission.lot_items || []).length }) }}
        </span>
      </span>
      <template v-if="mission.lot_warehouses?.length">
        <span class="text-medium-emphasis">{{ $t('sm_lot_warehouses') }}</span><span data-testid="sc-state-warehouses">{{ mission.lot_warehouses.join(', ') }}</span>
      </template>
      <span class="text-medium-emphasis">{{ $t('sc_state_offer') }}</span><span class="tabular">{{ vnd(mission.current_offer || mission.opening_price) }}</span>
      <span class="text-medium-emphasis">{{ $t('sc_state_bid') }}</span><span class="tabular">{{ vnd(mission.customer_bid) }}</span>
      <span class="text-medium-emphasis">{{ $t('sm_field_floor') }}</span><span class="tabular text-error">{{ vnd(mission.floor_price) }}</span>
      <template v-if="mission.manager_price">
        <span class="text-medium-emphasis">{{ $t('sm_detail_manager_price') }}</span><span class="tabular">{{ vnd(mission.manager_price) }}</span>
      </template>
      <template v-if="mission.agreed_price">
        <span class="text-medium-emphasis">{{ $t('sm_detail_agreed') }}</span><span class="tabular">{{ mission.agreed_quantity }} × {{ vnd(mission.agreed_price) }}</span>
      </template>
    </div>
    <v-table v-if="mission.lot_mode === 'line'" density="compact" class="mt-2 lot-table" data-testid="sc-state-items">
      <thead>
        <tr>
          <th>{{ $t('sm_lot_v_sku') }}</th>
          <th>{{ $t('sm_lot_v_color') }} / {{ $t('sm_lot_v_size') }}</th>
          <th class="text-right">{{ $t('sm_lot_v_quantity') }}</th>
          <th v-if="mission.agreed_items?.length" class="text-right">{{ $t('sm_lot_v_agreed') }}</th>
        </tr>
      </thead>
      <tbody>
        <tr v-for="it in mission.lot_items || []" :key="it.sku">
          <td><code>{{ it.sku }}</code></td>
          <td>{{ [it.color, it.size].filter(Boolean).join(' / ') || '—' }}</td>
          <td class="text-right tabular">{{ it.quantity }}</td>
          <td v-if="mission.agreed_items?.length" class="text-right tabular">{{ agreedOf(it.sku) || '—' }}</td>
        </tr>
      </tbody>
    </v-table>
    <v-expansion-panels variant="accordion" class="mt-3">
      <v-expansion-panel :title="$t('sm_detail_bot_view')">
        <v-expansion-panel-text><pre class="bot-brief" data-testid="sc-brief">{{ mission.bot_brief }}</pre></v-expansion-panel-text>
      </v-expansion-panel>
      <v-expansion-panel :title="$t('sm_detail_history')">
        <v-expansion-panel-text>
          <div v-for="e in events" :key="e.id" class="mb-1 text-body-2">
            <strong>{{ eventText(e.kind) }}</strong><span v-if="e.price"> · {{ vnd(e.price) }}</span>
            <div v-if="e.text" class="text-caption text-medium-emphasis event-text">{{ eventNote(e) }}</div>
          </div>
        </v-expansion-panel-text>
      </v-expansion-panel>
    </v-expansion-panels>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { ConsoleState } from './useSalesConsole'

const props = defineProps<{ state: ConsoleState }>()
const { t, te } = useI18n()
const mission = computed(() => props.state.mission)
const events = computed(() => props.state.events)

const vndFormat = new Intl.NumberFormat('vi-VN')
function vnd(v: number | null | undefined): string {
  return v ? `${vndFormat.format(v)} đ` : '—'
}
function eventText(kind: string): string {
  return te(`sm_event_${kind}`) ? t(`sm_event_${kind}`) : kind
}
function eventNote(e: { kind: string, text: string }) {
  if (e.kind.endsWith('_refused') && te(`sm_refuse_${e.text}`)) return t(`sm_refuse_${e.text}`)
  return e.text
}
function agreedOf(sku: string): number {
  return mission.value.agreed_items?.find(x => x.sku === sku)?.quantity || 0
}
</script>

<style scoped>
.lot-table :deep(th),
.lot-table :deep(td) { padding: 0 8px !important; font-size: 0.8rem; }
.state-grid { display: grid; grid-template-columns: auto 1fr; gap: 4px 12px; }
.tabular { font-variant-numeric: tabular-nums; }
.bot-brief { white-space: pre-wrap; font-family: inherit; font-size: 0.8rem; }
.event-text { white-space: pre-wrap; }
</style>
