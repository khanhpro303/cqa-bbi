<!-- The job behind "Đề xuất hôm nay" among the jobs: it is set up and run from the in-app chat. -->
<template>
  <div>
    <div class="d-flex align-center mb-4 ga-1">
      <v-btn icon="mdi-arrow-left" variant="text" size="small" :to="`/${tenantId}/jobs`" :aria-label="t('back')" />
      <h1 class="text-subtitle-1 text-md-h5 font-weight-bold">{{ job.name }}</h1>
    </div>
    <v-card class="cqa-floating">
      <div class="cqa-floating-head">
        <p>{{ job.description }}</p>
        <span class="cqa-pill" :class="job.is_active ? 'is-success' : 'is-quiet'">{{ job.is_active ? t('active') : t('inactive') }}</span>
      </div>
      <div class="cqa-tools">
        <span class="text-body-2">{{ job.last_run_at ? t('wsug_last', { when: dayAndTime(job.last_run_at, locale) }) : t('no_runs') }}</span>
        <span v-if="job.last_run_at && job.last_run_status" class="cqa-pill" :class="job.last_run_status === 'success' ? 'is-success' : job.last_run_status === 'running' ? 'is-info' : 'is-warning'">{{ t(`job_run_status_${job.last_run_status}`, job.last_run_status) }}</span>
        <v-spacer />
        <v-btn v-if="auth.canView('work_suggestions') && auth.canView('messages')" color="primary" variant="flat" prepend-icon="mdi-calendar-star" @click="show">{{ t('wsug_open') }}</v-btn>
      </div>
    </v-card>
  </div>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { useAppChatStore } from '../../stores/appChat'
import { useAuthStore } from '../../stores/auth'
import type { Job } from '../../stores/jobs'
import { dayAndTime } from './types'

defineProps<{ job: Job; tenantId: string }>()
const { t, locale } = useI18n()
const auth = useAuthStore()
const chat = useAppChatStore()
function show() {
  chat.open()
  chat.view = 'suggestions'
}
</script>
