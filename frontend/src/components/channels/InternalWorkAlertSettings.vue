<template>
  <div data-testid="internal-work-alert-settings">
    <v-alert type="info" variant="tonal" density="compact" class="mb-4">
      {{ $t('iw_alert_desc') }}
    </v-alert>
    <v-switch
      v-model="settings.enabled"
      :label="$t('iw_alert_enabled')"
      :hint="$t('iw_alert_enabled_hint')"
      persistent-hint
      density="compact"
      color="primary"
      data-testid="iw-alert-enabled"
    />
    <template v-if="settings.enabled">
      <v-switch
        v-model="settings.notify_assignee"
        :label="$t('iw_alert_notify_assignee')"
        :hint="$t('iw_alert_notify_assignee_hint')"
        persistent-hint
        density="compact"
        color="primary"
        class="mt-2"
        data-testid="iw-alert-notify-assignee"
      />

      <div class="text-body-2 font-weight-medium mt-5">{{ $t('iw_alert_default_title') }}</div>
      <div class="text-caption text-medium-emphasis mb-2">{{ $t('iw_alert_default_hint') }}</div>
      <div class="d-flex flex-wrap ga-2">
        <v-select
          v-model="settings.default_staff_id"
          :items="staffOptions"
          :loading="loading"
          :no-data-text="loading ? $t('loading') : $t('personal_zalo_handover_no_staff')"
          :label="$t('iw_alert_staff')"
          density="compact"
          hide-details
          clearable
          class="iw-field"
          data-testid="iw-alert-default-staff"
        />
        <v-select
          v-model="settings.default_group_id"
          :items="groupOptions"
          :loading="loading"
          :no-data-text="loading ? $t('loading') : $t('personal_zalo_handover_no_groups')"
          :label="$t('iw_alert_group')"
          density="compact"
          hide-details
          clearable
          class="iw-field"
          data-testid="iw-alert-default-group"
        />
      </div>

      <div class="text-body-2 font-weight-medium mt-5">{{ $t('iw_alert_streams_title') }}</div>
      <div class="text-caption text-medium-emphasis mb-2">{{ $t('iw_alert_streams_hint') }}</div>
      <v-sheet
        v-for="(s, i) in settings.streams"
        :key="i"
        class="pa-2 mb-2 rounded border"
        :data-testid="`iw-alert-stream-${i}`"
      >
        <div class="d-flex ga-2 align-start">
          <v-text-field
            v-model="s.name"
            :label="$t('iw_alert_stream_name')"
            :placeholder="$t('iw_alert_stream_name_placeholder')"
            density="compact"
            hide-details
            maxlength="60"
            class="flex-1-1"
          />
          <v-btn icon="mdi-delete-outline" variant="text" size="small" :aria-label="$t('delete')" @click="removeStream(i)" />
        </div>
        <v-text-field
          v-model="s.description"
          :label="$t('iw_alert_stream_description')"
          :placeholder="$t('iw_alert_stream_description_placeholder')"
          density="compact"
          hide-details
          maxlength="400"
          class="mt-2"
        />
        <div class="d-flex flex-wrap ga-2 mt-2">
          <v-select
            v-model="s.staff_id"
            :items="staffOptions"
            :label="$t('iw_alert_staff')"
            density="compact"
            hide-details
            clearable
            class="iw-field"
          />
          <v-select
            v-model="s.group_id"
            :items="groupOptions"
            :label="$t('iw_alert_group')"
            density="compact"
            hide-details
            clearable
            class="iw-field"
          />
        </div>
      </v-sheet>
      <v-btn
        v-if="settings.streams.length < MAX_INTERNAL_WORK_STREAMS"
        variant="tonal"
        size="small"
        prepend-icon="mdi-plus"
        data-testid="iw-alert-stream-add"
        @click="addStream"
      >{{ $t('iw_alert_stream_add') }}</v-btn>

      <v-switch
        v-model="settings.also_group"
        :label="$t('iw_alert_also_group')"
        :hint="$t('iw_alert_also_group_hint')"
        persistent-hint
        density="compact"
        color="primary"
        class="mt-4"
        data-testid="iw-alert-also-group"
      />
      <v-switch
        v-model="settings.include_handover"
        :label="$t('iw_alert_include_handover')"
        :hint="$t('iw_alert_include_handover_hint')"
        persistent-hint
        density="compact"
        color="primary"
        class="mt-2"
        data-testid="iw-alert-include-handover"
      />
      <div class="text-caption text-medium-emphasis mt-4">{{ $t('iw_alert_texts_hint') }}</div>
    </template>
  </div>
</template>

<script setup lang="ts">
import { onMounted, ref } from 'vue'
import api from '../../api'
import type { Channel } from '../../stores/channels'
import { MAX_INTERNAL_WORK_STREAMS, type InternalWorkAlertSettings } from './internalWorkAlertSettings'
import {
  personalZaloHandoverGroupOptions,
  personalZaloHandoverStaffOptions,
  type PersonalZaloHandoverGroup,
  type PersonalZaloHandoverStaff,
} from './personalZaloGroupSettings'

// Recipients are reached through a Zalo OA, as for the other staff alerts:
// internal CRM groups linked to an active OA, and OA whitelist employees.
const props = defineProps<{ tenantId: string }>()
const settings = defineModel<InternalWorkAlertSettings>({ required: true })
const groupOptions = ref<Array<{ title: string; value: string }>>([])
const staffOptions = ref<Array<{ title: string; value: string }>>([])
const loading = ref(true)

function addStream() {
  settings.value.streams.push({ key: '', name: '', description: '', group_id: '', staff_id: '' })
}

function removeStream(i: number) {
  settings.value.streams.splice(i, 1)
}

onMounted(async () => {
  try {
    const [groups, staff, channels] = await Promise.all([
      api.get<PersonalZaloHandoverGroup[]>(`/tenants/${props.tenantId}/crm/groups`),
      api.get<PersonalZaloHandoverStaff[]>(`/tenants/${props.tenantId}/zalo-whitelist`),
      api.get<Channel[]>(`/tenants/${props.tenantId}/channels`),
    ])
    groupOptions.value = personalZaloHandoverGroupOptions(Array.isArray(groups.data) ? groups.data : [])
    const activeOAChannelIds = (Array.isArray(channels.data) ? channels.data : [])
      .filter((channel) => channel.channel_type === 'zalo_oa' && channel.is_active)
      .map((channel) => channel.id)
    staffOptions.value = personalZaloHandoverStaffOptions(Array.isArray(staff.data) ? staff.data : [], activeOAChannelIds)
  } catch {
    groupOptions.value = []
    staffOptions.value = []
  } finally {
    loading.value = false
  }
})
</script>

<style scoped>
.iw-field {
  flex: 1 1 220px;
  min-width: 200px;
}
</style>
