<template>
  <v-alert
    v-if="notice"
    :type="type"
    :role="type === 'error' ? 'alert' : 'status'"
    variant="tonal"
    density="compact"
    data-testid="connection-notice"
  >
    {{ t(`conn_notice_${notice.status}`, { name, action: saveLabel }) }}
    <div v-if="notice.detail" class="text-body-2 mt-1 connection-notice__detail">{{ notice.detail }}</div>
  </v-alert>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { ConnectionNotice } from '../composables/connectionNotice'

// name: the service, as in "KiotViet"; saveLabel: the text of the save button.
const props = defineProps<{ notice: ConnectionNotice | null; name: string; saveLabel: string }>()
const { t } = useI18n()
const type = computed(() => {
  const status = props.notice?.status
  if (status === 'active' || status === 'saved') return 'success'
  return status === 'unsaved' || status === 'replace' ? 'info' : 'error'
})
</script>

<style scoped>
.connection-notice__detail { overflow-wrap: anywhere; }
</style>
