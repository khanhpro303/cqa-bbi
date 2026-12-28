<!-- Every conversation of a stretch of time as one file, for people and for AI to read. -->
<template>
  <v-dialog v-model="shown" :aria-label="t('msg_export')" max-width="480" @after-leave="focusBack">
    <v-card class="cqa-dialog">
      <v-card-title><v-icon icon="mdi-export" aria-hidden="true" />{{ t('msg_export') }}</v-card-title>
      <v-card-subtitle>{{ t('msg_export_desc') }}</v-card-subtitle>
      <v-card-text>
        <div class="messages-export">
          <v-text-field v-model="from" :label="t('msg_export_from')" type="date" density="compact" variant="outlined" hide-details />
          <v-text-field v-model="to" :label="t('msg_export_to')" type="date" density="compact" variant="outlined" hide-details />
          <v-select v-model="format" class="is-wide" :items="[{ title: t('msg_export_txt'), value: 'txt' }, { title: t('msg_export_csv'), value: 'csv' }]" :label="t('msg_export_format')" density="compact" variant="outlined" hide-details />
          <ChannelSelect v-model="channelType" class="is-wide" :items="[{ title: t('msg_export_all_channels'), value: '' }, ...channelTypes]" :label="t('msg_channel')" density="compact" variant="outlined" hide-details />
        </div>
      </v-card-text>
      <v-card-actions>
        <v-spacer />
        <v-btn variant="text" @click="shown = false">{{ t('cancel') }}</v-btn>
        <v-btn color="primary" variant="flat" prepend-icon="mdi-download" :loading="exporting" :disabled="!from || !to" @click="run">{{ t('msg_export_download') }}</v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>

<script setup lang="ts">
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../../api'
import { useFocusBack } from '../../utils/focusBack'
import ChannelSelect from '../channels/ChannelSelect.vue'
import { saveText } from './saveText'

const props = defineProps<{ tenantId: string; channelTypes: { title: string; value: string }[] }>()
const emit = defineEmits<{ problem: [text: string] }>()
const shown = defineModel<boolean>({ required: true })
const { t } = useI18n()
const focusBack = useFocusBack(() => shown.value)

const exporting = ref(false)
const format = ref('txt')
const channelType = ref('')
const from = ref(new Date(Date.now() - 7 * 86400000).toISOString().slice(0, 10))
const to = ref(new Date().toISOString().slice(0, 10))

async function run() {
  exporting.value = true
  try {
    const { data } = await api.get(`/tenants/${props.tenantId}/conversations/export`, {
      params: { from: from.value, to: to.value, format: format.value, ...(channelType.value ? { channel_type: channelType.value } : {}) },
      responseType: 'text',
    })
    if (data?.error) { emit('problem', data.error); return }
    saveText(data, `messages_${from.value}_${to.value}.${format.value}`, format.value === 'csv' ? 'text/csv' : 'text/plain')
    shown.value = false
  } catch {
    emit('problem', t('msg_export_failed'))
  } finally {
    exporting.value = false
  }
}
</script>

<style scoped>
.messages-export { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 14px 12px; }
.messages-export .is-wide { grid-column: 1 / -1; }
</style>
