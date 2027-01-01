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
    <v-switch
      v-model="settings.auto_deadline"
      :label="$t('iw_auto_deadline')"
      :hint="$t('iw_auto_deadline_hint')"
      persistent-hint
      density="compact"
      color="primary"
      class="mt-2"
      data-testid="iw-auto-deadline"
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
      <div v-if="channelType === 'personal_zalo_import' && personalAlertGroups.status === 'unavailable' && groupOptions.length" class="text-caption">
        {{ $t('personal_zalo_alert_groups_load_error') }}
      </div>
      <div class="d-flex flex-wrap ga-2">
        <UserSelect
          v-model="settings.default_staff_id"
          :items="staffOptions"
          :loading="loadingStaff"
          :no-data-text="loadingStaff ? $t('loading') : $t('iw_alert_no_staff')"
          :label="$t('iw_alert_staff')"
          density="compact"
          hide-details
          clearable
          class="iw-field"
          data-testid="iw-alert-default-staff"
        />
        <v-select
          :model-value="selectedGroup(settings.default_group_id, settings.default_personal_zalo_group_id)"
          :items="groupChoices"
          :loading="groupsLoading"
          :no-data-text="$t(groupOptionsMessage)"
          :label="$t('iw_alert_group')"
          density="compact"
          hide-details
          clearable
          class="iw-field"
          data-testid="iw-alert-default-group"
          @update:model-value="selectDefaultGroup"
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
          <UserSelect
            v-model="s.staff_id"
            :items="staffOptions"
            :loading="loadingStaff"
            :no-data-text="loadingStaff ? $t('loading') : $t('iw_alert_no_staff')"
            :label="$t('iw_alert_staff')"
            density="compact"
            hide-details
            clearable
            class="iw-field"
          />
          <v-select
            :model-value="selectedGroup(s.group_id, s.personal_zalo_group_id)"
            :items="groupChoices"
            :loading="groupsLoading"
            :no-data-text="$t(groupOptionsMessage)"
            :label="$t('iw_alert_group')"
            density="compact"
            hide-details
            clearable
            class="iw-field"
            data-testid="iw-alert-stream-group"
            @update:model-value="selectStreamGroup(s, $event)"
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
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../../api'
import UserSelect from '../users/UserSelect.vue'
import type { UserOption } from '../users/UserListItem.vue'
import type { Channel } from '../../stores/channels'
import { MAX_INTERNAL_WORK_STREAMS, type InternalWorkAlertSettings } from './internalWorkAlertSettings'
import {
  internalZaloGroupOptions,
  personalZaloGroupChoicePrefix,
  personalZaloGroupChoices,
  personalZaloHandoverStaffOptions,
  type PersonalZaloAlertGroupDirectory,
  type PersonalZaloHandoverGroup,
  type PersonalZaloHandoverStaff,
} from './personalZaloGroupSettings'

const props = defineProps<{
  tenantId: string
  channelId: string
  channelType: 'zalo_oa' | 'personal_zalo_import'
  personalAlertGroups: PersonalZaloAlertGroupDirectory
}>()
const { t } = useI18n()
const settings = defineModel<InternalWorkAlertSettings>({ required: true })
const groupOptions = ref<Array<{ title: string; value: string }>>([])
const staffOptions = ref<UserOption[]>([])
const loadingGroups = ref(true)
const loadingStaff = ref(true)
const groupLoadError = ref(false)
const groupsLoading = computed(() => loadingGroups.value ||
  (props.channelType === 'personal_zalo_import' && props.personalAlertGroups.status === 'loading'))
const groupChoices = computed(() => props.channelType === 'personal_zalo_import'
  ? [
    ...personalZaloGroupChoices(props.personalAlertGroups.groups, name => t('personal_zalo_alert_group_option', { name })),
    ...groupOptions.value,
  ]
  : groupOptions.value)
const groupOptionsMessage = computed(() => {
  const personalStatus = props.channelType === 'personal_zalo_import' ? props.personalAlertGroups.status : 'ready'
  if (loadingGroups.value || personalStatus === 'loading') return 'loading'
  if (groupLoadError.value || personalStatus === 'unavailable') return 'complaint_stream_groups_load_error'
  return 'iw_alert_no_groups'
})

function selectedGroup(groupID: string, personalGroupID: string) {
  return personalGroupID ? personalZaloGroupChoicePrefix + personalGroupID : groupID || null
}

function splitGroup(value: string | null) {
  const personal = value?.startsWith(personalZaloGroupChoicePrefix) ? value : ''
  return {
    groupID: personal ? '' : value || '',
    personalGroupID: personal.slice(personalZaloGroupChoicePrefix.length),
  }
}

function selectDefaultGroup(value: string | null) {
  const selected = splitGroup(value)
  settings.value.default_group_id = selected.groupID
  settings.value.default_personal_zalo_group_id = selected.personalGroupID
}

function selectStreamGroup(stream: InternalWorkAlertSettings['streams'][number], value: string | null) {
  const selected = splitGroup(value)
  stream.group_id = selected.groupID
  stream.personal_zalo_group_id = selected.personalGroupID
}

function addStream() {
  settings.value.streams.push({ key: '', name: '', description: '', group_id: '', personal_zalo_group_id: '', staff_id: '' })
}

function removeStream(i: number) {
  settings.value.streams.splice(i, 1)
}

onMounted(() => {
  void (async () => {
    try {
      const { data } = await api.get<PersonalZaloHandoverGroup[]>(`/tenants/${props.tenantId}/crm/groups`)
      groupOptions.value = internalZaloGroupOptions(Array.isArray(data) ? data : [], props.channelType, props.channelId)
    } catch {
      groupLoadError.value = true
    } finally {
      loadingGroups.value = false
    }
  })()
  void (async () => {
    try {
      const [staff, channels] = await Promise.all([
        api.get<PersonalZaloHandoverStaff[]>(`/tenants/${props.tenantId}/zalo-whitelist`),
        api.get<Channel[]>(`/tenants/${props.tenantId}/channels`),
      ])
      const channelList = Array.isArray(channels.data) ? channels.data : []
      const activeOAChannelIds = channelList
        .filter((channel) => channel.channel_type === 'zalo_oa' && channel.is_active)
        .map((channel) => channel.id)
      const personal = channelList.filter(channel => channel.channel_type === 'personal_zalo_import' && channel.is_active)
      const activePersonalChannelIds = personal.map(channel => channel.id)
      const staffRows = (Array.isArray(staff.data) ? staff.data : []).filter(member =>
        !personal.some(channel => member.channel_id === channel.id && member.zalo_user_id === channel.external_id))
      staffOptions.value = personalZaloHandoverStaffOptions(staffRows, activeOAChannelIds, activePersonalChannelIds)
    } catch {
      staffOptions.value = []
    } finally {
      loadingStaff.value = false
    }
  })()
})
</script>

<style scoped>
.iw-field {
  flex: 1 1 220px;
  min-width: 200px;
}
</style>
