<template>
  <div>
    <div class="d-flex align-center justify-space-between flex-wrap ga-3 mb-6">
      <h1 class="text-h5 font-weight-bold">{{ $t('jobs') }}</h1>
      <div class="d-flex ga-2 flex-wrap justify-end">
      <v-btn v-if="isAdmin && !hasProductGrouping && !loadingJobs" color="primary" prepend-icon="mdi-plus" :loading="creatingGrouping" @click="addProductGrouping">{{ $t('sq_add_product_grouping') }}</v-btn>
      <v-btn v-if="isAdmin && !hasProductRecommendations && !loadingJobs" color="primary" variant="tonal" prepend-icon="mdi-plus" :loading="creatingRecommendations" @click="addProductRecommendations">{{ $t('rec_add_job') }}</v-btn>
      <v-btn v-if="authStore.canEdit('jobs')" color="primary" prepend-icon="mdi-plus" :to="`/${tenantId}/jobs/create`">
        {{ $t('create_job') }}
      </v-btn>
      </div>
    </div>

    <v-alert v-if="error" type="error" variant="tonal" class="mb-4">{{ error }}</v-alert>
    <v-card :loading="loadingJobs">
      <div v-if="jobStore.jobs.length" style="overflow-x: auto; -webkit-overflow-scrolling: touch;">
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
          <tr v-for="job in jobStore.jobs" :key="job.id" class="job-row">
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
      </div>
      <div v-else class="text-center pa-8">
        <v-icon size="48" color="grey-lighten-1" class="mb-3">mdi-briefcase-plus</v-icon>
        <div class="text-grey-darken-1 mb-2">{{ $t('job_empty_desc') }}</div>
        <v-btn v-if="authStore.canEdit('jobs')" color="primary" prepend-icon="mdi-plus" :to="`/${tenantId}/jobs/create`" size="small">{{ $t('create_task') }}</v-btn>
      </div>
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

const route = useRoute()
const jobStore = useJobStore()
const authStore = useAuthStore()
const tenantId = computed(() => route.params.tenantId as string)

const { t } = useI18n()
const isAdmin = computed(() => ['owner', 'admin'].includes(authStore.tenantPerms.role))
const hasProductGrouping = computed(() => jobStore.jobs.some(job => job.tenant_id === tenantId.value && job.job_type === 'messenger_product_groups'))
const hasProductRecommendations = computed(() => jobStore.jobs.some(job => job.tenant_id === tenantId.value && job.job_type === 'product_recommendations'))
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
