<template>
  <v-card class="dashboard-chart home-services" data-testid="dashboard-services">
    <div class="dashboard-chart__heading">
      <span class="dashboard-chart__icon" aria-hidden="true"><v-icon size="20">{{ icon }}</v-icon></span>
      <h2>{{ $t('service_status') }}</h2>
      <v-btn
        class="home-services__refresh"
        icon="mdi-refresh"
        variant="text"
        size="small"
        :loading="loading"
        :aria-label="$t('refresh')"
        @click="load"
      />
    </div>

    <p v-if="failed" class="cqa-state is-error" role="status">{{ $t('service_check_failed') }}</p>
    <p v-else-if="!services.length" class="home-services__note" role="status">{{ $t('loading') }}</p>
    <template v-else>
      <ul role="list">
        <li v-for="svc in services" :key="svc.key">
          <span class="home-services__name">
            {{ $t(`service_${svc.key}`) }}
            <small v-if="svc.failed">{{ $t('service_channels_failed', { failed: svc.failed, total: svc.total }) }}</small>
          </span>
          <span class="cqa-pill" :class="LOOK[svc.status].tone">{{ $t(LOOK[svc.status].label) }}</span>
        </li>
      </ul>
      <p class="home-services__note">
        {{ $t('service_checked_at', { time: checkedAt }) }}
        <router-link v-if="pipelineTrouble && canViewAiEngines" :to="`/${tenantId}/ai-engines`">{{ $t('service_see_ai_engines') }}</router-link>
        <router-link v-if="channelTrouble && canViewChannels" :to="`/${tenantId}/channels`">{{ $t('service_see_channels') }}</router-link>
      </p>
    </template>
  </v-card>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import api from '../../api'

type Status = 'ok' | 'warn' | 'error' | 'off' | 'unknown'
interface Service { key: string; status: Status; failed?: number; total?: number }

const REFRESH_MS = 60_000
// Shorter than the refresh: a server that hangs must show as failed before the
// next check replaces this one.
const TIMEOUT_MS = 10_000
const LOOK: Record<Status, { tone: string; label: string }> = {
  ok: { tone: 'is-success', label: 'normal' },
  warn: { tone: 'is-warning', label: 'service_warn' },
  error: { tone: 'is-error', label: 'error' },
  off: { tone: 'is-quiet', label: 'service_off' },
  unknown: { tone: 'is-quiet', label: 'service_unknown' },
}

const props = defineProps<{ tenantId: string; canViewAiEngines: boolean; canViewChannels: boolean }>()

const services = ref<Service[]>([])
const checkedAt = ref('')
const failed = ref(false)
const loading = ref(false)

const has = (keys: string[]) => services.value.some(s => keys.includes(s.key) && (s.status === 'warn' || s.status === 'error'))
const pipelineTrouble = computed(() => has(['queue', 'worker']))
const channelTrouble = computed(() => has(['channels']))
// The heading says only what was checked: no green tick before an answer.
const icon = computed(() => {
  if (failed.value || services.value.some(s => s.status === 'error')) return 'mdi-alert-circle'
  if (!services.value.length) return 'mdi-timer-sand'
  return services.value.some(s => s.status === 'warn' || s.status === 'unknown') ? 'mdi-alert' : 'mdi-check-circle'
})

let requestId = 0

async function load() {
  const id = props.tenantId
  if (!id) return
  const request = ++requestId
  loading.value = true
  try {
    const { data } = await api.get(`/tenants/${id}/dashboard/services`, { timeout: TIMEOUT_MS })
    if (request !== requestId) return
    if (!Array.isArray(data?.services)) throw new Error('unexpected answer')
    services.value = data.services.filter((s: Service) => LOOK[s.status])
    checkedAt.value = new Date(data.checked).toLocaleTimeString('vi-VN', { hour: '2-digit', minute: '2-digit' })
    failed.value = false
  } catch {
    // An old green answer must not stay up when the server no longer answers.
    if (request !== requestId) return
    services.value = []
    failed.value = true
  } finally {
    if (request === requestId) loading.value = false
  }
}

watch(() => props.tenantId, () => {
  services.value = []
  failed.value = false
  load()
})

let timer: number | undefined
onMounted(() => {
  load()
  timer = window.setInterval(() => { if (document.visibilityState === 'visible') load() }, REFRESH_MS)
})
onBeforeUnmount(() => window.clearInterval(timer))
</script>

<style scoped>
.home-services.v-card { --chart-accent: rgb(var(--v-theme-success)); --chart-tint: rgba(var(--v-theme-success), 0.12); height: auto; }
.home-services:has(.cqa-pill.is-warning) { --chart-accent: rgb(var(--v-theme-warning)) !important; --chart-tint: rgba(var(--v-theme-warning), 0.14) !important; }
.home-services:has(.is-error) { --chart-accent: rgb(var(--v-theme-error)) !important; --chart-tint: rgba(var(--v-theme-error), 0.12) !important; }
.home-services__refresh { margin-inline-start: auto; }
.home-services ul { display: grid; margin: 0; padding: 0; list-style: none; }
.home-services li { display: flex; align-items: center; justify-content: space-between; gap: 12px; min-height: 40px; padding-block: 4px; font-size: 0.875rem; }
.home-services li + li { border-top: 1px solid var(--cqa-line); }
.home-services li .cqa-pill { flex: none; }
.home-services__name { display: grid; min-width: 0; }
.home-services__name small, .home-services__note { color: var(--cqa-muted); font-size: 0.75rem; }
.home-services__note { display: flex; flex-wrap: wrap; gap: 4px 12px; margin: 8px 0 0; }
.home-services__note a { color: rgb(var(--v-theme-primary)); }
</style>
