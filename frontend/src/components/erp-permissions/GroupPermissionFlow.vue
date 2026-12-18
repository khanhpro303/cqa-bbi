<template>
  <section class="permission-flow" :aria-label="$t('crm_live_flow_title')" :class="{ active: ready, incomplete }">
    <div class="flow-header">
      <h3>{{ $t('crm_live_flow_title') }}</h3>
      <span v-if="loading" role="status">{{ $t('loading') }}</span>
      <span v-else class="flow-total" role="status">
        <v-icon size="15">{{ incomplete ? 'mdi-alert-circle-outline' : ready ? 'mdi-check-circle-outline' : 'mdi-lock-outline' }}</v-icon>
        {{ $t('crm_flow_enabled', { count: enabled.length, total: endpoints.length }) }}
      </span>
    </div>
    <div class="flow-scene">
      <div class="station">
        <PermissionStation station="group" />
        <strong>{{ $t('crm_groups') }}</strong>
        <span>{{ $t('erp_scope_own') }}</span>
      </div>
      <div class="track inbound" aria-hidden="true"><i /></div>
      <div class="station">
        <PermissionStation station="gateway" :locked="!ready" />
        <strong>CQA Gateway</strong>
        <span>{{ $t('crm_flow_check') }}</span>
      </div>
      <div class="track outbound" aria-hidden="true"><i /></div>
      <div class="station">
        <PermissionStation station="erp" />
        <strong>Cloudify ERP</strong>
        <span v-if="loading">—</span>
        <span v-else-if="incomplete">{{ $t('crm_flow_missing') }}</span>
        <span v-else-if="!ready">{{ $t('crm_flow_off') }}</span>
        <span v-else>{{ $t('crm_flow_split', { reads, drafts: enabled.length - reads }) }}</span>
      </div>
    </div>
    <div v-if="!loading && filtered.length" class="filters">
      <div v-for="ep in filtered" :key="ep.resource" class="filter">
        <strong>{{ label(ep.resource) }}</strong>
        <span :class="{ missing: missingGroups.includes(ep.resource) }" :title="ep.product_groups_arr?.join(', ')">
          {{ $t('crm_flow_groups', { count: ep.product_groups_arr?.length || 0 }) }}
        </span>
        <span :class="{ missing: missingBrands.includes(ep.resource) }" :title="ep.all_brands ? undefined : ep.brands_arr?.join(', ')">
          {{ ep.all_brands ? $t('erp_endpoint_all_brands') : $t('crm_flow_brands', { count: ep.brands_arr?.length || 0 }) }}
        </span>
      </div>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { findEndpointsMissingBrands, findEndpointsMissingGroups, RESOURCES_REQUIRING_GROUPS,
  type PermissionEndpoint } from '../../utils/erp-permission-validation'
import PermissionStation from './PermissionStation.vue'

const props = defineProps<{
  endpoints: PermissionEndpoint[]
  loading: boolean
  label: (resource: string) => string
}>()

// Preview the editor, including unsaved selections. No connectivity or live traffic is inferred.
const enabled = computed(() => props.endpoints.filter(ep => ep.is_enabled))
const reads = computed(() => enabled.value.filter(ep => !ep.resource.startsWith('order_')).length)
const filtered = computed(() => enabled.value.filter(ep => RESOURCES_REQUIRING_GROUPS.some(key => key === ep.resource)))
const missingGroups = computed(() => findEndpointsMissingGroups(props.endpoints))
const missingBrands = computed(() => findEndpointsMissingBrands(props.endpoints))
const incomplete = computed(() => !props.loading && !!(missingGroups.value.length || missingBrands.value.length))
const ready = computed(() => !props.loading && enabled.value.length > 0 && !incomplete.value)
</script>

<style scoped>
.permission-flow {
  --blue: #4879e9;
  --teal: #008674;
  --amber: #995100;
  --size: clamp(62px, 13cqi, 128px);
  container-type: inline-size;
  border: 1px solid var(--cqa-line);
  border-radius: var(--cqa-radius-inner);
  background: linear-gradient(110deg, #4484ff09, #9654ff0a, #00ac9a0a), rgb(var(--v-theme-surface));
  overflow: hidden;
  margin-bottom: 16px;
  font-size: .8125rem;
}
.v-theme--dark .permission-flow { --blue: #90b9ff; --teal: #66ead0; --amber: #ffd077; }
.flow-header, .flow-total, .filters, .filter { display: flex; align-items: center; gap: 6px; flex-wrap: wrap; }
.flow-header { padding: 12px 18px 0; justify-content: space-between; }
.flow-header h3 { margin: 0; font-size: .91rem; font-weight: 650; }
.flow-total { color: var(--cqa-muted); font-weight: 600; font-variant-numeric: tabular-nums; }
.active .flow-total { color: var(--teal); }
.incomplete .flow-total, .missing { color: var(--amber); font-weight: 650; }
.flow-scene {
  position: relative;
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  padding-block: 5px 14px;
  background: radial-gradient(circle, rgba(var(--v-theme-on-surface),.09) .8px, transparent 1px) center / 15px 15px;
}
.station { perspective: 420px; display: flex; flex-direction: column; align-items: center; text-align: center; z-index: 1; }
.station svg { width: var(--size); overflow: visible; margin-bottom: 6px; }
.station strong { font-size: .91rem; font-weight: 650; }
.station span { color: var(--cqa-muted); padding-inline: 6px; }
.permission-flow:not(.active) .erp { filter: grayscale(1); opacity: .65; }
.track {
  position: absolute;
  top: calc(5px + var(--size) * .48);
  width: calc(33.333% - var(--size) * .88);
  color: var(--cqa-muted);
  border-top: 2px dashed color-mix(in srgb, currentColor 35%, transparent);
}
.inbound { left: calc(16.667% + var(--size) * .44); }
.outbound { left: calc(50% + var(--size) * .44); }
.active .inbound { color: var(--blue); }
.active .outbound { color: var(--teal); }
.active .track { border-top-style: solid; }
.active .track::after {
  content: ''; position: absolute; right: 4px; top: -5px; width: 8px; height: 8px;
  border: solid currentColor; border-width: 2px 2px 0 0; transform: rotate(45deg);
}
.filters {
  border-top: 1px solid var(--cqa-line);
  background: rgb(var(--v-theme-surface));
  padding: 10px 14px;
  gap: 8px 24px;
}
.filter { flex: 1 1 280px; gap: 4px 10px; color: var(--cqa-muted); justify-content: center; }
.filter strong { color: rgb(var(--v-theme-on-surface)); }
.filter span + span::before { content: '·'; margin-right: 10px; }
@media (prefers-reduced-motion: no-preference) {
  .active .track i {
    position: absolute; top: -5px; width: 8px; height: 8px; border-radius: 50%;
    background: currentColor; box-shadow: 0 0 0 5px color-mix(in srgb, currentColor 15%, transparent), 0 0 12px currentColor;
    animation: transfer 3.6s ease-in-out infinite both;
  }
  .active .outbound i { animation-delay: 1.8s; }
  .active .gateway { animation: hover-shield 3.6s ease-in-out infinite; transform-style: preserve-3d; }
  .active .erp { animation: receive 3.6s ease-in-out infinite; }
}
@keyframes transfer {
  0% { left: 0; opacity: 0; }
  8%, 41% { opacity: 1; }
  50%, 100% { left: calc(100% - 10px); opacity: 0; }
}
@keyframes hover-shield {
  0%, 100% { transform: rotateY(-9deg); }
  50% { transform: translate3d(0, -5px, 20px) rotateY(10deg); }
}
@keyframes receive {
  0%, 16%, 83%, 100% { transform: translateZ(0); }
  92% { transform: translate3d(0, -3px, 14px); }
}
@container (max-width: 580px) {
  .flow-header { padding: 12px; }
  .flow-header h3 { font-size: .82rem; }
  .flow-total { font-size: .74rem; }
  .station strong, .station span { font-size: .73rem; line-height: 1.4; }
  .station span { margin-top: 4px; text-wrap: balance; }
  .filters { padding: 10px; font-size: .75rem; }
  .filter { justify-content: start; }
}
</style>
