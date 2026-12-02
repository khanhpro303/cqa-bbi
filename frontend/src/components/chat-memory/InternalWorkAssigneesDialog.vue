<template>
  <v-dialog :model-value="modelValue" max-width="760" scrollable @update:model-value="value => emit('update:modelValue', value)">
    <v-card>
      <v-card-title class="d-flex align-center">
        <v-icon start>mdi-account-cog-outline</v-icon>
        {{ $t('iw_assignee_settings') }}
        <v-spacer />
        <v-btn icon="mdi-close" variant="text" size="small" :aria-label="$t('cm_close')" @click="emit('update:modelValue', false)" />
      </v-card-title>
      <v-card-text>
        <v-select
          v-model="channelId"
          :items="channelOptions"
          :label="$t('cc_channel')"
          density="compact"
          :loading="loading"
          :disabled="saving"
          data-testid="internal-work-channel"
          @update:model-value="load"
        />
        <v-alert v-if="error" type="error" variant="tonal" density="compact" class="mb-3" role="alert">{{ error }}</v-alert>
        <div v-if="channelId && loadedChannel === channelId">
          <v-row v-for="(mapping, index) in assignees" :key="index" dense align="center" class="mb-1">
            <v-col cols="12" sm="5">
              <v-text-field
                v-model="mapping.zalo_user_id"
                :label="$t('iw_zalo_user_id')"
                density="compact"
                hide-details
                autocomplete="off"
              />
            </v-col>
            <v-col cols="10" sm="6">
              <v-select
                v-model="mapping.user_id"
                :items="userOptions"
                :label="$t('cc_assignee')"
                density="compact"
                hide-details
              />
            </v-col>
            <v-col cols="2" sm="1" class="d-flex justify-end">
              <v-btn
                icon="mdi-delete-outline"
                variant="text"
                size="small"
                :aria-label="$t('iw_remove_assignee_mapping')"
                @click="assignees.splice(index, 1)"
              />
            </v-col>
          </v-row>
          <v-btn variant="text" size="small" prepend-icon="mdi-plus" @click="add">{{ $t('iw_add_assignee_mapping') }}</v-btn>
        </div>
      </v-card-text>
      <v-card-actions>
        <v-spacer />
        <v-btn variant="text" @click="emit('update:modelValue', false)">{{ $t('cm_close') }}</v-btn>
        <v-btn color="primary" variant="flat" :loading="saving" :disabled="!channelId || loadedChannel !== channelId || loading" data-testid="internal-work-assignees-save" @click="save">
          {{ $t('cc_save') }}
        </v-btn>
      </v-card-actions>
    </v-card>
    <v-snackbar v-model="saved" color="success" timeout="2500">{{ $t('cc_saved') }}</v-snackbar>
  </v-dialog>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../../api'
import type { CaseChannel } from './labels'

type Mapping = { zalo_user_id: string; user_id: string }
type User = { user_id: string; name: string; email: string }

const props = defineProps<{
  modelValue: boolean
  tenantId: string
  channels: CaseChannel[]
}>()
const emit = defineEmits<{ (e: 'update:modelValue', value: boolean): void }>()
const { t } = useI18n()

const channelId = ref('')
const loadedChannel = ref('')
const assignees = ref<Mapping[]>([])
const users = ref<User[]>([])
const loading = ref(false)
const saving = ref(false)
const saved = ref(false)
const error = ref('')
let request = 0

const channelOptions = computed(() => props.channels.map(channel => ({ title: channel.name, value: channel.id })))
const userOptions = computed(() => users.value.map(user => ({
  title: user.name ? `${user.name} · ${user.email}` : user.email,
  value: user.user_id,
})))

function add() {
  assignees.value.push({ zalo_user_id: '', user_id: '' })
}

async function load() {
  const selected = channelId.value
  if (!selected) return
  const seq = ++request
  loadedChannel.value = ''
  assignees.value = []
  users.value = []
  loading.value = true
  error.value = ''
  try {
    const { data } = await api.get(`/tenants/${props.tenantId}/channels/${selected}/internal-work-assignees`)
    if (seq !== request) return
    assignees.value = Array.isArray(data?.assignees)
      ? data.assignees.map((mapping: Mapping) => ({ zalo_user_id: mapping.zalo_user_id || '', user_id: mapping.user_id || '' }))
      : []
    users.value = Array.isArray(data?.users) ? data.users : []
    loadedChannel.value = selected
  } catch {
    if (seq === request) error.value = t('iw_assignee_load_failed')
  } finally {
    if (seq === request) loading.value = false
  }
}

async function save() {
  if (!channelId.value || loadedChannel.value !== channelId.value || loading.value || saving.value) return
  const mappings = assignees.value.map(mapping => ({
    zalo_user_id: mapping.zalo_user_id.trim(),
    user_id: mapping.user_id,
  }))
  if (mappings.some(mapping => !mapping.zalo_user_id || !mapping.user_id)) {
    error.value = t('iw_assignee_mapping_incomplete')
    return
  }
  saving.value = true
  error.value = ''
  try {
    const { data } = await api.put(
      `/tenants/${props.tenantId}/channels/${channelId.value}/internal-work-assignees`,
      { assignees: mappings },
    )
    assignees.value = Array.isArray(data?.assignees) ? data.assignees : mappings
    saved.value = true
  } catch {
    error.value = t('iw_assignee_save_failed')
  } finally {
    saving.value = false
  }
}

watch(() => props.modelValue, open => {
  if (!open) return
  error.value = ''
  if (!props.channels.some(channel => channel.id === channelId.value)) {
    channelId.value = props.channels[0]?.id || ''
  }
  if (channelId.value) void load()
}, { immediate: true })
watch(() => props.tenantId, () => {
  request++
  channelId.value = ''
  loadedChannel.value = ''
  loading.value = false
  assignees.value = []
  users.value = []
})

defineExpose({ channelId, assignees, users, load, save, add })
</script>
