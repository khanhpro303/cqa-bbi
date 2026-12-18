<template>
  <div data-testid="agent-guard-decisions">
    <div class="text-body-2 text-medium-emphasis mb-3">{{ $t('amem_guard_desc') }}</div>
    <div class="d-flex align-center flex-wrap ga-2 mb-3">
      <v-switch v-model="onlyHeld" :label="$t('amem_guard_only_held')" color="error" density="compact" hide-details inset @update:model-value="load" />
      <v-spacer />
      <v-btn variant="text" prepend-icon="mdi-refresh" :loading="loading" @click="load">{{ $t('refresh') }}</v-btn>
    </div>
    <v-alert v-if="error" type="error" variant="tonal" density="compact" class="mb-2">{{ error }}</v-alert>
    <div v-if="!loading && !rows.length && !error" class="text-body-2 text-medium-emphasis py-2" data-testid="agent-guard-empty">{{ $t('amem_guard_empty') }}</div>
    <div v-for="r in rows" :key="r.id" class="guard-item" :class="`guard-item--${r.decision}`" :data-testid="`agent-guard-${r.id}`">
      <div class="d-flex flex-wrap align-center ga-1 mb-1">
        <v-chip size="x-small" :color="r.decision === 'hold' ? 'error' : 'success'" variant="flat"
          :prepend-icon="r.decision === 'hold' ? 'mdi-hand-back-left-outline' : 'mdi-check'">
          {{ r.decision === 'hold' ? $t('amem_guard_hold') : $t('amem_guard_allow') }}
        </v-chip>
        <v-chip size="x-small" variant="tonal">{{ kindLabel(r.kind) }}</v-chip>
        <span class="text-body-2 font-weight-medium">{{ r.label }}</span>
        <v-chip v-for="code in r.customer_codes || []" :key="code" size="x-small" variant="outlined" prepend-icon="mdi-account-outline">{{ code }}</v-chip>
        <v-spacer />
        <v-chip v-if="r.notified" size="x-small" variant="text" prepend-icon="mdi-bell-ring-outline">{{ $t('amem_guard_notified') }}</v-chip>
        <span class="text-caption text-medium-emphasis">{{ formatTime(r.created_at) }}</span>
      </div>
      <div class="text-body-2">{{ r.reason }}</div>
      <div v-if="r.advice" class="text-body-2 mt-1"><strong>{{ $t('amem_guard_advice') }}:</strong> {{ r.advice }}</div>
      <div v-if="r.preview" class="text-caption text-medium-emphasis mt-1 guard-preview">{{ r.preview }}</div>
      <div v-if="r.memory_ids?.length" class="text-caption text-medium-emphasis mt-1">
        <v-icon size="12" color="warning">mdi-bookmark</v-icon>
        {{ $t('amem_guard_memories') }}: <code v-for="id in r.memory_ids" :key="id" class="mr-1">{{ id.slice(0, 8) }}</code>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { type GuardDecision, listGuardDecisions } from './api'

// What the AI decided before automated jobs because of what staff taught it.
const props = defineProps<{ tenantId: string }>()
const { t, te } = useI18n()

const rows = ref<GuardDecision[]>([])
const onlyHeld = ref(true)
const loading = ref(false)
const error = ref('')

let seq = 0
async function load() {
  if (!props.tenantId) return
  const mine = ++seq
  loading.value = true
  error.value = ''
  try {
    const list = await listGuardDecisions(props.tenantId, onlyHeld.value)
    if (mine === seq) rows.value = list
  } catch {
    if (mine === seq) error.value = t('amem_load_failed')
  } finally {
    if (mine === seq) loading.value = false
  }
}
watch(() => props.tenantId, load, { immediate: true })

function kindLabel(kind: string) {
  const key = `amem_guard_kind_${kind}`
  return te(key) ? t(key) : kind
}

function formatTime(v: string) {
  return v ? new Date(v).toLocaleString('vi-VN', { day: '2-digit', month: '2-digit', hour: '2-digit', minute: '2-digit' }) : ''
}
</script>

<style scoped>
.guard-item {
  border: 1px solid rgba(var(--v-border-color), var(--v-border-opacity));
  border-radius: 8px;
  padding: 10px 12px;
  margin-bottom: 8px;
}
.guard-item--hold { border-left: 4px solid rgb(var(--v-theme-error)); }
.guard-preview { white-space: pre-wrap; word-break: break-word; }
</style>
