<!-- Says on every page that an AI provider is failing: one line over the page, or on a phone one icon in the top bar. -->
<template>
  <template v-if="failing.length">
    <v-btn v-if="bell" icon size="small" :to="to" :aria-label="t('ais_bell_label', { n: failing.length })" data-testid="ai-status-bell">
      <v-badge :content="failing.length" color="error">
        <v-icon icon="mdi-robot-dead-outline" />
      </v-badge>
    </v-btn>
    <NoticeBar v-else :text="text" :count="failing.length" data-testid="ai-status-notice">
      <template #lead><AIProviderIcon v-for="item in failing" :key="item.provider" :provider="item.provider" :size="20" variant="mark" /></template>
      <v-btn color="warning" variant="flat" class="text-none cqa-notice__way" :to="to" :aria-label="t('ais_open')">
        <span class="cqa-notice-long">{{ t('ais_open') }}</span>
        <span class="cqa-notice-short">{{ t('ais_open_short') }}</span>
      </v-btn>
    </NoticeBar>
  </template>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { causeKey, useAIStatusStore, worstModel } from '../stores/aiStatus'
import { aiProviderMeta } from '../utils/aiProvider'
import AIProviderIcon from './AIProviderIcon.vue'
import NoticeBar from './NoticeBar.vue'

const props = defineProps<{ tenantId: string; bell?: boolean }>()
const { t } = useI18n()
const status = useAIStatusStore()
const failing = computed(() => status.tenantId === props.tenantId ? status.failing : [])
const to = computed(() => ({ path: `/${props.tenantId}/settings`, query: { tab: 'ai' } }))
const nameOf = (provider: string) => aiProviderMeta(provider).label
const text = computed(() => failing.value.length === 1
  ? t('ais_notice', { provider: nameOf(failing.value[0].provider), cause: t(causeKey(worstModel(failing.value[0])?.kind ?? '')) })
  : t('ais_notice_many', { n: failing.value.length, providers: failing.value.map(item => nameOf(item.provider)).join(', ') }))
</script>
