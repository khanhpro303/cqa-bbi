<template>
  <span class="cqa-pill" :class="[look.tone ? `is-${look.tone}` : 'is-quiet', { 'is-live': status === 'active' }]">
    <v-icon v-if="status !== 'active'" size="14" aria-hidden="true">{{ look.icon }}</v-icon>{{ $t(`campaign_status_${status}`) }}
  </span>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { campaignStatuses } from './campaigns'
import type { CampaignStatus } from './types'

const props = defineProps<{ status: CampaignStatus }>()
const look = computed(() => campaignStatuses.find(item => item.value === props.status) ?? { icon: 'mdi-help-circle-outline', tone: undefined })
</script>
