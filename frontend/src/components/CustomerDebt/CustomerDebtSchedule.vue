<template>
  <div>
    <h3 class="text-subtitle-1 font-weight-bold mb-2">{{ $t('debt_refresh_schedule') }}</h3>
    <p class="text-body-2 text-medium-emphasis mb-2">{{ $t('debt_schedule_hint') }}</p>
    <v-radio-group v-model="scheduleType" hide-details>
      <v-radio value="cron" :label="$t('schedule_cron')" />
      <v-radio value="manual" :label="$t('schedule_manual')" />
    </v-radio-group>
    <CronPicker v-if="scheduleType === 'cron'" v-model="scheduleCron" class="mt-2" />
  </div>
</template>

<script setup lang="ts">
import CronPicker from '../CronPicker.vue'

const scheduleType = defineModel<string>('scheduleType', { required: true })
const scheduleCron = defineModel<string>('scheduleCron', { required: true })
</script>
