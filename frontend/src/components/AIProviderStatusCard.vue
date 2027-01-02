<!-- How the last calls to each AI provider ended, why, and what to do. For staff only. -->
<template>
  <v-card class="pa-4 pa-sm-6 mb-6" data-testid="ai-provider-status">
    <div class="d-flex align-center ga-2 mb-1">
      <div class="text-subtitle-1 font-weight-bold flex-grow-1">{{ t('ais_title') }}</div>
      <v-btn icon="mdi-refresh" variant="text" size="small" :loading="loading" :aria-label="t('tm_reload')" data-testid="ai-status-reload" @click="reload" />
    </div>
    <div class="text-body-2 text-medium-emphasis mb-4">{{ t('ais_intro') }}</div>
    <v-alert v-if="status.failed" type="warning" variant="tonal" density="compact" class="mb-3">{{ t('ais_load_failed') }}</v-alert>
    <div v-else-if="status.loaded && !shown.length" class="text-body-2 text-medium-emphasis">{{ t('ais_empty') }}</div>

    <div v-for="item in shown" :key="item.provider" class="ais-row" :data-testid="`ai-status-${item.provider}`">
      <AIProviderIcon :provider="item.provider" :size="22" variant="mark" class="ais-logo" />
      <div class="ais-body">
        <div class="d-flex align-center flex-wrap ga-2">
          <span class="font-weight-medium">{{ nameOf(item.provider) }}</span>
          <v-chip size="x-small" variant="tonal" :color="stateColor[item.state]">{{ t(`ais_state_${item.state}`) }}</v-chip>
          <span v-if="item.state === 'ok'" class="text-caption text-medium-emphasis">{{ t('ais_last_ok', { time: time(lastOK(item)) }) }}</span>
        </div>
        <div v-for="model in item.models.filter(model => model.failing)" :key="model.model" class="ais-failure" :data-testid="`ai-status-failure-${model.model}`">
          <div class="text-body-2">
            <AIModelIcon :model="model.model" :provider="item.provider" :size="16" class="mr-1" />
            <span class="font-weight-medium text-break">{{ model.model }}</span>: {{ t(causeKey(model.kind)) }}.
          </div>
          <div class="text-body-2 font-weight-medium mt-1">{{ t('ais_fix', { fix: t(fixKey(model), { provider: nameOf(item.provider) }) }) }}</div>
          <div class="text-caption text-medium-emphasis mt-1 text-break">{{ facts(model).join(' · ') }}</div>
        </div>
      </div>
    </div>
  </v-card>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { aiProviderMeta } from '../utils/aiProvider'
import { causeKey, fixKey, useAIStatusStore, type AIModelStatus, type AIProviderStatus } from '../stores/aiStatus'
import AIModelIcon from './AIModelIcon.vue'
import AIProviderIcon from './AIProviderIcon.vue'

const props = defineProps<{ tenantId: string }>()
const { t, locale } = useI18n()
const status = useAIStatusStore()
const loading = ref(false)
const stateColor: Record<string, string> = { error: 'error', ok: 'success', unknown: 'grey' }

// A provider without a key is no news, unless something still calls it.
const shown = computed(() => status.providers.filter(item => item.state !== 'no_key'))
const nameOf = (provider: string) => aiProviderMeta(provider).label

function time(value?: string | null) {
  return value ? new Date(value).toLocaleString(locale.value === 'en' ? 'en-GB' : 'vi-VN', { hour: '2-digit', minute: '2-digit', day: '2-digit', month: '2-digit' }) : ''
}
function lastOK(item: AIProviderStatus) {
  return item.models.map(model => model.last_ok_at ?? '').sort().at(-1)
}
function facts(model: AIModelStatus) {
  return [
    model.failing_since && t('ais_since', { time: time(model.failing_since) }),
    t('ais_failures', { n: model.failures }),
    model.last_ok_at ? t('ais_last_ok', { time: time(model.last_ok_at) }) : t('ais_never_ok'),
    model.task_label && t('ais_task', { task: model.task_label }),
    model.code && t('ais_code', { code: model.code }),
  ].filter((fact): fact is string => !!fact)
}

async function reload() {
  loading.value = true
  await status.refresh(props.tenantId)
  loading.value = false
}
onMounted(reload)
</script>

<style scoped>
.ais-row { display: flex; gap: 12px; padding-block: 12px; border-top: 1px solid rgba(var(--v-border-color), var(--v-border-opacity)); }
.ais-logo { flex: none; margin-top: 1px; }
.ais-body { flex: 1 1 auto; min-width: 0; }
.ais-failure { margin-top: 8px; padding: 10px 12px; border-radius: 8px; background: rgba(var(--v-theme-error), 0.08); }
</style>
