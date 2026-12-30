<template>
  <section class="log-history">
    <ModuleHero :scene="path === 'activity-logs' ? 'activity-logs' : 'notifications'" :title="title">
      <template #actions>
        <v-btn icon="mdi-refresh" size="small" variant="text" :aria-label="$t('refresh')" :title="$t('refresh')"
          :loading="loading" @click="loadLogs" />
        <DeleteLogsDialog v-if="canManage" :tenant-id="tenantId" :endpoint="endpoint" @deleted="onDeleted" />
      </template>
    </ModuleHero>

    <v-card class="cqa-floating" :aria-busy="loading">
      <div class="log-filters" data-guide="log-filters"><slot name="filters" /></div>
      <v-progress-linear v-if="loading" indeterminate color="primary" height="2" />
      <v-alert v-if="failed" variant="tonal" type="error" class="ma-4">
        {{ $t('log_load_failed') }}
        <v-btn class="log-retry" size="small" variant="text" @click="loadLogs">{{ $t('retry') }}</v-btn>
      </v-alert>
      <table v-if="logs.length" :aria-label="title">
        <thead>
          <tr>
            <th class="log-time">{{ $t('time') }}</th>
            <th v-for="column in columns" :key="column">{{ column }}</th>
            <th class="log-toggle"><span class="d-sr-only">{{ $t('details') }}</span></th>
          </tr>
        </thead>
        <tbody v-for="log in logs" :key="log.id">
          <tr class="log-row" :class="{ expanded: expandedId === log.id, 'delivery-row': path === 'notification-logs' }" @click="toggle(log.id)">
            <td class="log-time">
              <time :datetime="timestamp(log)">
                {{ new Date(timestamp(log)).toLocaleTimeString('en-GB') }}
                <small>{{ new Date(timestamp(log)).toLocaleDateString('en-GB') }}</small>
              </time>
            </td>
            <slot name="cells" :log="log" />
            <td class="log-toggle">
              <button type="button" :aria-label="$t('details') + ' · ' + rowLabel(log)" :aria-expanded="expandedId === log.id"
                @click.stop="toggle(log.id)">
                <v-icon size="20">{{ expandedId === log.id ? 'mdi-chevron-up' : 'mdi-chevron-down' }}</v-icon>
              </button>
            </td>
          </tr>
          <tr v-if="expandedId === log.id" class="log-expanded">
            <td :colspan="columns.length + 2"><slot name="details" :log="log" /></td>
          </tr>
        </tbody>
      </table>
      <div v-else-if="!failed" role="status" class="log-empty">
        <v-icon size="32">{{ loading ? 'mdi-history' : 'mdi-text-box-search-outline' }}</v-icon>
        {{ $t(loading ? 'loading' : 'log_empty') }}
      </div>
      <footer v-if="logs.length" class="cqa-foot">
        <span role="status">{{ $t('log_range', range) }}</span>
        <v-pagination v-if="totalPages > 1" v-model="page" :length="totalPages" :total-visible="5" density="compact" size="small" active-color="primary" />
      </footer>
    </v-card>
    <v-snackbar v-model="snackbar" color="success" timeout="3000">{{ snackbarText }}</v-snackbar>
  </section>
</template>

<script setup lang="ts" generic="T extends { id: string }">
import { computed, ref, shallowRef, watch } from 'vue'
import { useRoute } from 'vue-router'
import { useI18n } from 'vue-i18n'
import api from '../api'
import { useAuthStore } from '../stores/auth'
import DeleteLogsDialog from './DeleteLogsDialog.vue'
import ModuleHero from './module-hero/ModuleHero.vue'

const props = defineProps<{
  title: string
  path: 'activity-logs' | 'notification-logs'
  filters: Record<string, string>
  columns: string[]
  timestamp: (log: T) => string
  rowLabel: (log: T) => string
}>()

const route = useRoute()
const { t, locale } = useI18n()
const auth = useAuthStore()
const tenantId = computed(() => route.params.tenantId as string)
const endpoint = computed(() => `/tenants/${tenantId.value}/${props.path}`)
const canManage = computed(() => auth.tenantPerms.role === 'owner' ||
  (props.path === 'notification-logs' && auth.tenantPerms.role === 'admin'))
const logs = shallowRef<T[]>([])
const expandedId = ref('')
const page = ref(1)
const total = ref(0)
const perPage = 20
const totalPages = computed(() => Math.ceil(total.value / perPage))
const range = computed(() => {
  const from = (page.value - 1) * perPage + 1
  const written = (value: number) => value.toLocaleString(locale.value)
  return { from: written(from), to: written(from + logs.value.length - 1), total: written(total.value) }
})
const loading = ref(false)
const failed = ref(false)
const snackbar = ref(false)
const snackbarText = ref('')
let request = 0

function toggle(id: string) {
  expandedId.value = expandedId.value === id ? '' : id
}

function onDeleted(count: number) {
  snackbarText.value = t('logs_deleted', { count })
  snackbar.value = true
  logs.value = []
  expandedId.value = ''
  total.value = 0
  if (page.value === 1) void loadLogs()
  else page.value = 1
}

async function loadLogs() {
  const current = ++request
  loading.value = true
  failed.value = false
  try {
    const params = { page: page.value, per_page: perPage, ...props.filters }
    const { data } = await api.get(endpoint.value, { params })
    if (current !== request) return
    logs.value = Array.isArray(data) ? data : data.data ?? []
    total.value = data.total ?? logs.value.length
    const lastPage = Math.max(1, totalPages.value)
    if (page.value > lastPage) page.value = lastPage
    if (!logs.value.some(log => log.id === expandedId.value)) expandedId.value = ''
  } catch {
    if (current === request) failed.value = true
  } finally {
    if (current === request) loading.value = false
  }
}

watch([endpoint, () => props.filters], () => { page.value = 1 }, { flush: 'sync' })
watch([endpoint, () => props.filters, page], () => {
  expandedId.value = ''
  logs.value = []
  total.value = 0
  void loadLogs()
}, { immediate: true })
</script>

<style>
.log-history { container: logs / inline-size; font-family: var(--cqa-font); }
/* Clip, not hide: the count and pages stick to the window. */
.log-history > .cqa-floating { overflow: clip; }
.log-filters { display: flex; align-items: center; }
.log-filters { gap: 12px; padding: 16px 20px; flex-wrap: wrap; }
.log-filters .v-select { flex: 1 1 210px; max-width: 280px; min-width: 0; }
.log-filters .v-field { font-size: .875rem; border-radius: 10px; }
.log-filters .v-field__outline { --v-field-border-opacity: .2; }
.log-history table { width: 100%; border-collapse: collapse; table-layout: fixed; font-size: .875rem; line-height: 1.45; }
.log-history :is(th, td) { padding: 11px 12px; text-align: start; overflow-wrap: anywhere; border-block-start: 1px solid var(--cqa-line); }
.log-history th { background: var(--cqa-tint); font-size: .78rem; font-weight: 600; color: var(--cqa-muted); }
.log-history .log-time { padding-inline-start: 20px; width: 128px; font-variant-numeric: tabular-nums; }
.log-time time { font-weight: 550; }
.log-time small { display: block; color: var(--cqa-muted); font-size: .75rem; font-weight: 400; }
.log-row { cursor: pointer; }
.log-row:hover, .log-row.expanded, .log-expanded { background: rgba(var(--v-theme-on-surface), .026); }
.log-history .log-toggle { width: 56px; padding: 0 12px 0 0; }
.log-toggle button { appearance: none; border: 0; background: transparent; cursor: pointer; width: 40px; height: 40px; border-radius: 10px; color: var(--cqa-muted); }
.log-toggle button:hover { background: rgba(var(--v-theme-on-surface), .06); }
.log-history button:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: -2px; }
.log-expanded td { padding: 16px 20px; }
.log-expanded strong { display: block; font-size: .8rem; margin-bottom: 4px; color: var(--cqa-muted); }
.log-expanded p { margin: 0; white-space: pre-wrap; overflow-wrap: anywhere; }
.log-expanded p + strong { margin-top: 12px; }
.log-history .log-error { color: #b42328; }
.v-theme--dark .log-history .log-error { color: #ff9f9f; }
.log-empty { padding: 56px 16px; display: grid; justify-items: center; gap: 12px; color: var(--cqa-muted); font-size: .875rem; }
@container logs (max-width: 800px) {
  .log-history table, .log-history tbody, .log-expanded, .log-expanded td { display: block; }
  .log-history thead { display: none; }
  .log-history .log-row { display: grid; grid-template-columns: minmax(0, 1fr) auto 40px; gap: 5px 10px; padding: 14px 16px; border-top: 1px solid var(--cqa-line); align-items: center; }
  .log-row td, .log-row td.log-time, .log-row td.log-toggle { border: none; padding: 0; width: auto; min-width: 0; }
  .log-row .log-toggle { grid-area: 1 / 3 / 3 / 4; }
  .log-row .log-time { grid-column: 1 / 3; grid-row: 3; color: var(--cqa-muted); font-size: .75rem; }
  .log-time small { display: inline; margin-inline-start: 4px; }
  .log-filters { padding: 14px 16px; }
  /* The next page stays in reach on the narrowest phones: the count wraps instead. */
  .log-history .cqa-foot > span { white-space: normal; min-width: 0; }
  .log-history .cqa-foot .v-pagination { flex: none; }
  .log-filters .v-select { max-width: none; }
}
@container logs (max-width: 500px) {
  .log-history .log-row { grid-template-columns: minmax(0, 1fr) 40px; gap: 6px; padding: 13px 14px; }
  .log-row .log-toggle { grid-area: 1 / 2 / 3 / 3; }
  .log-row .log-time { grid-row: 4; grid-column: 1 / -1; }
  .log-history .delivery-row { grid-template-columns: minmax(0, 1fr) auto 36px; }
  .delivery-row .log-toggle { grid-area: 1 / 3 / 3 / 4; }
  .delivery-row .log-toggle button { width: 36px; }
}
</style>
