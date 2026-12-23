<template>
  <v-card class="cqa-floating" tag="section" :aria-label="$t('dash_overview')">
    <CampaignDashboardPanel v-model:preset="preset" v-model:date-from="dateFrom" v-model:date-to="dateTo"
      :stats="stats" :loading="loading" :failed="failed" @retry="load" />
  </v-card>
</template>

<script setup lang="ts">
import { onMounted } from 'vue'
import CampaignDashboardPanel from './CampaignDashboardPanel.vue'
import { useCampaignStats } from './useCampaignStats'

const { stats, loading, failed, load, dateFrom, dateTo, preset } = useCampaignStats()
onMounted(load)

// Let the parent (CRM.vue) re-pull stats after campaign mutations / sends so the
// overview never drifts from the list beside it.
defineExpose({ reload: load })
</script>
