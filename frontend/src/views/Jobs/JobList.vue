<template>
  <div>
    <div class="d-flex align-center justify-space-between flex-wrap ga-3 mb-6">
      <h1 class="jobs-title font-weight-bold ma-0">{{ $t('jobs') }}</h1>
      <div class="d-flex ga-2 flex-wrap justify-end">
        <v-btn v-if="isAdmin && !hasProductGrouping && !loadingJobs" color="primary" prepend-icon="mdi-plus" :loading="creatingGrouping" @click="addProductGrouping">{{ $t('sq_add_product_grouping') }}</v-btn>
        <v-btn v-if="isAdmin && !hasProductRecommendations && !loadingJobs" color="primary" variant="tonal" prepend-icon="mdi-plus" :loading="creatingRecommendations" @click="addProductRecommendations">{{ $t('rec_add_job') }}</v-btn>
        <v-btn v-if="authStore.canEdit('jobs')" color="primary" prepend-icon="mdi-plus" :to="`/${tenantId}/jobs/create`">
          {{ $t('create_job') }}
        </v-btn>
      </div>
    </div>

    <v-alert v-if="error" type="error" variant="tonal" class="mb-4">{{ error }}</v-alert>
    <v-card v-if="loadingJobs" loading>
      <div role="status" class="text-center text-medium-emphasis pa-8">{{ $t('loading') }}</div>
    </v-card>
    <template v-else-if="jobs.length">
      <div class="d-flex mb-3">
        <div class="job-view-toggle d-inline-flex pa-1 ga-1" role="group" :aria-label="$t('job_view_mode')">
          <v-btn
            class="text-none" size="small" prepend-icon="mdi-table"
            :variant="viewMode === 'table' ? 'tonal' : 'text'"
            :color="viewMode === 'table' ? 'primary' : undefined"
            :aria-pressed="viewMode === 'table'" @click="viewMode = 'table'"
          >{{ $t('job_view_table') }}</v-btn>
          <v-btn
            class="text-none" size="small" prepend-icon="mdi-view-grid-outline"
            :variant="viewMode === 'card' ? 'tonal' : 'text'"
            :color="viewMode === 'card' ? 'primary' : undefined"
            :aria-pressed="viewMode === 'card'" @click="viewMode = 'card'"
          >{{ $t('job_view_cards') }}</v-btn>
        </div>
      </div>
      <div v-if="viewMode === 'card'" class="job-card-grid">
        <v-card v-for="job in jobs" :key="job.id" tag="article" variant="flat" border :elevation="0" class="job-card d-flex flex-column pa-4">
          <div class="d-flex align-start justify-space-between ga-2">
            <h2 class="job-card-title font-weight-bold ma-0">
              <router-link :to="`/${tenantId}/jobs/${job.id}`" class="text-primary text-decoration-none">
                {{ job.name }}
              </router-link>
            </h2>
            <v-chip size="small" variant="tonal" class="flex-shrink-0">
              <v-icon start :color="job.is_active ? 'success' : undefined">
                {{ job.is_active ? 'mdi-check-circle-outline' : 'mdi-pause-circle-outline' }}
              </v-icon>
              {{ job.is_active ? $t('active') : $t('inactive') }}
            </v-chip>
          </div>
          <p v-if="job.description" class="job-card-description text-body-2 text-medium-emphasis mt-2 mb-1">
            {{ job.description }}
          </p>
          <div class="mt-auto pt-3">
            <div class="job-card-footer d-flex align-end justify-space-between ga-2 pt-3">
              <div class="text-body-2">
                <div class="text-caption text-medium-emphasis">{{ $t('last_run') }}</div>
                <div v-if="job.last_run_at" class="d-flex align-center flex-wrap ga-1">
                  <time :datetime="job.last_run_at" class="tabular">{{ new Date(job.last_run_at).toLocaleString() }}</time>
                  <v-chip v-if="job.last_run_status" size="x-small" :color="runStatusColor(job.last_run_status)" variant="tonal">
                    {{ $t(`job_run_status_${job.last_run_status}`, job.last_run_status) }}
                  </v-chip>
                </div>
                <span v-else class="text-medium-emphasis">{{ $t('no_runs') }}</span>
              </div>
              <div v-if="!isPromotionSyncJob(job)" class="d-inline-flex align-center ga-1 flex-shrink-0">
                <v-btn v-if="job.job_type !== 'messenger_product_groups' && authStore.canEdit('jobs')" icon="mdi-pencil" size="small" variant="text" :to="`/${tenantId}/jobs/${job.id}/edit`" :title="$t('edit')" :aria-label="$t('edit')" />
                <v-btn v-if="canDelete(job)" icon="mdi-delete" size="small" variant="text" color="error" :title="$t('delete')" :aria-label="$t('delete')" @click="remove(job)" />
              </div>
            </div>
          </div>
        </v-card>
      </div>
      <v-card v-else>
        <v-table density="comfortable" hover class="jobs-table">
          <thead>
            <tr>
              <th>{{ $t('job_name') }}</th>
              <th>{{ $t('job_description') }}</th>
              <th>{{ $t('status') }}</th>
              <th>{{ $t('last_run') }}</th>
              <th>{{ $t('actions') }}</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="job in jobs" :key="job.id" class="job-row">
              <td>
                <router-link :to="`/${tenantId}/jobs/${job.id}`" :title="job.name" class="job-name-link text-primary font-weight-medium text-decoration-none">
                  {{ job.name }}
                </router-link>
              </td>
              <td>
                <div v-if="job.description" class="job-desc-text text-body-2 text-medium-emphasis" :title="job.description">
                  {{ job.description }}
                </div>
                <span v-else class="text-grey text-body-2">—</span>
              </td>
              <td>
                <v-chip size="small" :color="job.is_active ? 'success' : 'grey'" variant="tonal">
                  {{ job.is_active ? $t('active') : $t('inactive') }}
                </v-chip>
              </td>
              <td>
                <div v-if="job.last_run_at" class="d-inline-flex align-center ga-2 text-body-2 text-no-wrap">
                  <span class="tabular">{{ new Date(job.last_run_at).toLocaleString() }}</span>
                  <v-chip v-if="job.last_run_status" size="x-small" :color="runStatusColor(job.last_run_status)" variant="tonal">
                    {{ job.last_run_status }}
                  </v-chip>
                </div>
                <span v-else class="text-grey text-body-2">—</span>
              </td>
              <td>
                <div v-if="!isPromotionSyncJob(job)" class="d-inline-flex align-center ga-1 text-no-wrap">
                  <v-btn v-if="job.job_type !== 'messenger_product_groups' && authStore.canEdit('jobs')" icon="mdi-pencil" size="small" variant="text" :to="`/${tenantId}/jobs/${job.id}/edit`" :title="$t('edit')" :aria-label="$t('edit')" />
                  <v-btn v-if="canDelete(job)" icon="mdi-delete" size="small" variant="text" color="error" :title="$t('delete')" :aria-label="$t('delete')" @click="remove(job)" />
                </div>
              </td>
            </tr>
          </tbody>
        </v-table>
      </v-card>
    </template>
    <v-card v-else-if="!error" class="text-center pa-8">
      <v-icon size="48" color="grey-lighten-1" class="mb-3">mdi-briefcase-plus</v-icon>
      <div class="text-medium-emphasis mb-2">{{ $t('job_empty_desc') }}</div>
      <v-btn v-if="authStore.canEdit('jobs')" color="primary" prepend-icon="mdi-plus" :to="`/${tenantId}/jobs/create`" size="small">{{ $t('create_task') }}</v-btn>
    </v-card>
  </div>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import api from '../../api'
import { useI18n } from 'vue-i18n'
import { useJobStore, type Job } from '../../stores/jobs'
import { useAuthStore } from '../../stores/auth'
import { readLocalStorage, writeLocalStorage } from '../../utils/storage'

const route = useRoute()
const jobStore = useJobStore()
const authStore = useAuthStore()
const tenantId = computed(() => route.params.tenantId as string)
const jobs = computed(() => jobStore.jobs.filter(job => job.tenant_id === tenantId.value))

const viewStorageKey = 'cqa_jobs_view'
// Remembered choice wins; with none, a phone opens on cards (the table hides its status column).
function initialViewMode(): 'table' | 'card' {
  const saved = readLocalStorage(viewStorageKey)
  if (saved === 'card' || saved === 'table') return saved
  return typeof window !== 'undefined' && window.innerWidth < 600 ? 'card' : 'table'
}
const viewMode = ref<'table' | 'card'>(initialViewMode())
watch(viewMode, mode => writeLocalStorage(viewStorageKey, mode))

const { t } = useI18n()
const isAdmin = computed(() => ['owner', 'admin'].includes(authStore.tenantPerms.role))
const hasProductGrouping = computed(() => jobs.value.some(job => job.job_type === 'messenger_product_groups'))
const hasProductRecommendations = computed(() => jobs.value.some(job => job.job_type === 'product_recommendations'))
const loadingJobs = ref(true)
const creatingGrouping = ref(false)
const creatingRecommendations = ref(false)
const error = ref('')
let fetchSequence = 0
watch(tenantId, async (id) => {
  const sequence = ++fetchSequence
  loadingJobs.value = true
  error.value = ''
  try { await jobStore.fetchJobs(id) }
  catch { if (sequence === fetchSequence) error.value = t('sq_task_load_error') }
  finally { if (sequence === fetchSequence) loadingJobs.value = false }
}, { immediate: true })

function runStatusColor(status: string) {
  if (status === 'success') return 'success'
  if (status === 'running') return 'info'
  if (status === 'cancelled') return 'grey'
  if (status === 'partial') return 'warning'
  return 'error'
}

function isPromotionSyncJob(job: Job) {
  return job.job_type === 'b2b_promotion_sync' || job.job_type === 'web_dealer_promotion_sync'
}

function canDelete(job: Job) {
  return job.job_type === 'messenger_product_groups' ? isAdmin.value : isAdmin.value || !!authStore.tenantPerms.permissions.jobs?.includes('d')
}
async function addProductGrouping() {
  if (!isAdmin.value || hasProductGrouping.value || creatingGrouping.value) return
  const id = tenantId.value
  creatingGrouping.value = true
  error.value = ''
  try {
    await api.post(`/tenants/${id}/jobs/product-grouping`)
    if (id === tenantId.value) await jobStore.fetchJobs(id)
  } catch { if (id === tenantId.value) error.value = t('sq_task_create_error') }
  finally { creatingGrouping.value = false }
}
async function addProductRecommendations() {
  if (!isAdmin.value || hasProductRecommendations.value || creatingRecommendations.value) return
  const id = tenantId.value
  creatingRecommendations.value = true
  error.value = ''
  try {
    await api.post(`/tenants/${id}/recommendations/job`)
    if (id === tenantId.value) await jobStore.fetchJobs(id)
  } catch { if (id === tenantId.value) error.value = t('rec_job_create_error') }
  finally { creatingRecommendations.value = false }
}
async function remove(job: Job) {
  if (!canDelete(job)) return
  if (confirm(t('sq_task_delete_confirm'))) {
    error.value = ''
    try { await jobStore.deleteJob(tenantId.value, job.id) }
    catch { error.value = t('sq_task_delete_error') }
  }
}
</script>

<style scoped>
.jobs-title {
  font-size: 1.25rem;
  line-height: 1.4;
}

.job-view-toggle {
  background: rgb(var(--v-theme-surface));
  border: 1px solid rgba(var(--v-border-color), var(--v-border-opacity));
  border-radius: 8px;
}

.job-card-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(min(100%, 22rem), 1fr));
  gap: 16px;
}

.job-card-title {
  font-size: 1rem;
  line-height: 1.4;
}

.job-card-title,
.job-card-description {
  min-width: 0;
  overflow-wrap: anywhere;
}

.job-card-title a:is(:hover, :focus-visible) {
  text-decoration: underline !important;
}

.job-card-footer {
  border-top: 1px solid rgba(var(--v-border-color), var(--v-border-opacity));
}

.jobs-table :deep(th),
.jobs-table :deep(td) {
  white-space: nowrap;
  vertical-align: middle;
}

.jobs-table :deep(tbody tr),
.jobs-table :deep(tbody td) {
  height: 52px;
}

.job-name-link {
  display: block;
  max-width: 320px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.job-desc-text {
  max-width: clamp(160px, 20vw, 280px);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.tabular {
  font-variant-numeric: tabular-nums;
}
</style>
