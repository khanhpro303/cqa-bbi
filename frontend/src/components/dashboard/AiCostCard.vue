<!-- The AI spend on the home page, over the range of the page, cut another way every three seconds. What does not fit is on the cost page, opened at the same place. -->
<template>
  <v-card class="dashboard-chart dashboard-chart--cost" data-testid="dashboard-ai-cost">
    <CostExplorer v-model:slice="slice" :tenant-id="tenantId" :range="range" :rest-to="costPage(true)" carousel>
      <template #action>
        <RouterLink class="cost-page-link" :to="costPage()">{{ $t('cost_logs') }}<v-icon size="16" aria-hidden="true">mdi-chevron-right</v-icon></RouterLink>
      </template>
    </CostExplorer>
  </v-card>
</template>

<script setup lang="ts">
import { ref, watch } from 'vue'
import { RouterLink } from 'vue-router'
import CostExplorer from '../ai-cost/CostExplorer.vue'
import { sliceQuery, WHOLE, type CostSlice } from '../ai-cost/slice'
import type { Days } from '../../utils/datePresets'

const props = defineProps<{ tenantId: string; range: Partial<Days> }>()
const slice = ref<CostSlice>(WHOLE)
watch(() => props.range, () => { slice.value = { ...slice.value, days: null } })

const costPage = (everyPart = false) => ({
  name: 'cost-logs', params: { tenantId: props.tenantId },
  query: { ...props.range, ...sliceQuery(slice.value), all: everyPart ? '1' : undefined },
})
</script>

<style scoped>
.cost-page-link { display: inline-flex; align-items: center; min-height: 32px; border-radius: 8px; color: var(--chart-accent); font-size: 0.8125rem; font-weight: 600; text-decoration: none; white-space: nowrap; }
.cost-page-link:hover { text-decoration: underline; }
.cost-page-link:focus-visible { outline: 2px solid var(--chart-accent); outline-offset: 2px; }
</style>
