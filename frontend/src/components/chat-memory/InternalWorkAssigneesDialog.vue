<template>
  <v-dialog :model-value="modelValue" max-width="820" scrollable @update:model-value="value => emit('update:modelValue', value)">
    <v-card>
      <v-card-title class="d-flex align-center">
        <v-icon start>mdi-account-cog-outline</v-icon>
        {{ $t('iw_assignee_settings') }}
        <v-spacer />
        <v-btn icon="mdi-close" variant="text" size="small" :aria-label="$t('cm_close')" @click="emit('update:modelValue', false)" />
      </v-card-title>
      <v-card-text>
        <v-alert type="info" variant="tonal" density="compact" class="mb-3">
          {{ $t('iw_whitelist_user_mapping_desc') }}
        </v-alert>
        <v-alert v-if="error" type="error" variant="tonal" density="compact" class="mb-3" role="alert">{{ error }}</v-alert>

        <div class="d-flex flex-wrap align-center justify-space-between ga-2 mb-2">
          <div class="text-subtitle-2 font-weight-bold">{{ $t('iw_whitelist_user_mapping_title') }}</div>
        </div>
        <div v-if="loadingWhitelist" class="py-4 text-center">
          <v-progress-circular indeterminate size="24" />
        </div>
        <v-alert v-else-if="whitelist.length === 0" type="warning" variant="tonal" density="compact" class="mb-3">
          {{ $t('iw_whitelist_user_mapping_empty') }}
        </v-alert>
        <div v-else class="mb-4">
          <v-text-field
            v-if="whitelist.length > 5"
            v-model="whitelistQuery"
            :placeholder="$t('iw_whitelist_filter_placeholder')"
            prepend-inner-icon="mdi-magnify"
            density="compact"
            variant="outlined"
            single-line
            clearable
            hide-details
            class="mb-2 iw-dialog-field"
          />
          <v-sheet border rounded="lg" class="iw-whitelist-list">
            <div v-if="filteredWhitelist.length === 0" class="py-4 px-3 text-center text-body-2 text-medium-emphasis">
              {{ $t('iw_whitelist_filter_no_match') }}
            </div>
            <v-row
              v-for="item in filteredWhitelist"
              :key="item.id"
              dense
              align="center"
              no-gutters
              class="iw-whitelist-map-row"
            >
              <v-col cols="12" sm="6" class="pr-sm-3 mb-2 mb-sm-0">
                <div class="d-flex align-center ga-2 min-w-0">
                  <v-avatar size="30" :color="safeAvatar(item.avatar) ? undefined : 'teal-lighten-4'" class="flex-shrink-0 iw-avatar-ring">
                    <v-img v-if="safeAvatar(item.avatar)" :src="safeAvatar(item.avatar)" :alt="item.name" cover referrerpolicy="no-referrer" />
                    <span v-else-if="assigneeInitial(item.name)" class="text-caption font-weight-bold text-teal-darken-2">{{ assigneeInitial(item.name) }}</span>
                    <v-icon v-else size="16" color="teal-darken-2">mdi-account</v-icon>
                  </v-avatar>
                  <div class="min-w-0 flex-grow-1">
                    <div class="d-flex align-center ga-1">
                      <span class="text-body-2 font-weight-medium text-truncate">{{ item.name }}</span>
                      <v-chip size="x-small" :color="item.status === 'active' ? 'success' : 'warning'" variant="tonal" class="flex-shrink-0">
                        {{ item.status === 'active' ? $t('users_whitelist_status_linked') : $t(item.status === 'revoked' ? 'users_whitelist_status_revoked' : 'users_whitelist_status_pending') }}
                      </v-chip>
                    </div>
                    <div class="text-caption text-medium-emphasis text-truncate">
                      <span v-if="item.channel?.name">OA: {{ item.channel.name }}</span>
                      <span v-if="item.zalo_user_id" class="tabular-nums">{{ item.channel?.name ? ' · ' : '' }}ID: {{ item.zalo_user_id }}</span>
                    </div>
                  </div>
                </div>
              </v-col>
              <v-col cols="12" sm="6">
                <v-autocomplete
                  :model-value="item.user_id || null"
                  :items="userOptions"
                  item-title="title"
                  item-value="value"
                  :custom-filter="filterSystemUser"
                  :aria-label="$t('users_whitelist_col_system_user')"
                  :placeholder="$t('users_whitelist_select_system_user')"
                  :no-data-text="$t('users_whitelist_no_system_users')"
                  :menu-props="{ minWidth: 300, maxWidth: 420, maxHeight: 300 }"
                  clearable
                  single-line
                  density="compact"
                  variant="plain"
                  hide-details
                  class="iw-inline-user-picker"
                  :loading="Boolean(savingWhitelist[item.id])"
                  :disabled="Boolean(savingWhitelist[item.id])"
                  :data-testid="`iw-whitelist-user-${item.id}`"
                  @update:model-value="val => mapWhitelistUser(item, val)"
                >
                  <template #item="{ props: itemProps, item: listItem }">
                    <v-list-item v-bind="itemProps" :title="undefined" density="comfortable">
                      <template #prepend>
                        <v-avatar size="28" color="grey-lighten-3" class="mr-2">
                          <span class="text-caption font-weight-bold text-medium-emphasis">{{ assigneeInitial(listItem.name) || '?' }}</span>
                        </v-avatar>
                      </template>
                      <v-list-item-title class="d-flex align-center ga-2 text-body-2 font-weight-medium">
                        <span class="text-truncate">{{ listItem.name }}</span>
                        <v-chip v-if="listItem.role" size="x-small" variant="tonal" class="text-uppercase flex-shrink-0">
                          {{ listItem.role }}
                        </v-chip>
                      </v-list-item-title>
                      <v-list-item-subtitle v-if="listItem.email" class="text-caption">{{ listItem.email }}</v-list-item-subtitle>
                      <template v-if="item.user_id === listItem.value" #append>
                        <v-icon size="18" color="primary">mdi-check</v-icon>
                      </template>
                    </v-list-item>
                  </template>
                </v-autocomplete>
              </v-col>
            </v-row>
          </v-sheet>
        </div>

        <v-expansion-panels v-if="channels.length > 0" variant="accordion" class="mt-2">
          <v-expansion-panel>
            <v-expansion-panel-title class="text-body-2 font-weight-medium">
              {{ $t('iw_channel_tag_mapping_advanced') }}
            </v-expansion-panel-title>
            <v-expansion-panel-text>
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
                    <v-autocomplete
                      v-model="mapping.user_id"
                      :items="userOptions"
                      item-title="title"
                      item-value="value"
                      :custom-filter="filterSystemUser"
                      :label="$t('cc_assignee')"
                      :placeholder="$t('users_whitelist_select_system_user')"
                      :menu-props="{ minWidth: 280, maxWidth: 400, maxHeight: 300 }"
                      density="compact"
                      variant="outlined"
                      hide-details
                      class="iw-dialog-field"
                    >
                      <template #item="{ props: itemProps, item: listItem }">
                        <v-list-item v-bind="itemProps" :title="undefined" density="comfortable">
                          <template #prepend>
                            <v-avatar size="26" color="grey-lighten-3" class="mr-2">
                              <span class="text-caption font-weight-bold text-medium-emphasis">{{ assigneeInitial(listItem.name) || '?' }}</span>
                            </v-avatar>
                          </template>
                          <v-list-item-title class="text-body-2 font-weight-medium">{{ listItem.name }}</v-list-item-title>
                          <v-list-item-subtitle v-if="listItem.email" class="text-caption">{{ listItem.email }}</v-list-item-subtitle>
                        </v-list-item>
                      </template>
                    </v-autocomplete>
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
                <div class="d-flex align-center justify-space-between mt-2">
                  <v-btn variant="text" size="small" prepend-icon="mdi-plus" @click="add">{{ $t('iw_add_assignee_mapping') }}</v-btn>
                  <v-btn
                    color="primary"
                    variant="tonal"
                    size="small"
                    :loading="saving"
                    :disabled="!channelId || loadedChannel !== channelId || loading"
                    data-testid="internal-work-assignees-save"
                    @click="save"
                  >
                    {{ $t('cc_save') }}
                  </v-btn>
                </div>
              </div>
            </v-expansion-panel-text>
          </v-expansion-panel>
        </v-expansion-panels>
      </v-card-text>
      <v-card-actions>
        <v-spacer />
        <v-btn variant="text" @click="emit('update:modelValue', false)">{{ $t('cm_close') }}</v-btn>
      </v-card-actions>
    </v-card>
    <v-snackbar v-model="saved" color="success" timeout="2500">{{ savedText || $t('cc_saved') }}</v-snackbar>
  </v-dialog>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../../api'
import { assigneeInitial, buildSystemUserOptions, matchesFoldedSearch, safeZaloAvatarUrl, type CaseChannel, type SystemUserOption } from './labels'

type Mapping = { zalo_user_id: string; user_id: string }
type User = { user_id: string; name: string; email: string; role?: string }
type WhitelistEntry = {
  id: string
  name: string
  avatar?: string
  zalo_user_id?: string
  status: string
  user_id?: string
  channel?: { name?: string }
}

const props = defineProps<{
  modelValue: boolean
  tenantId: string
  channels: CaseChannel[]
}>()
const emit = defineEmits<{
  (e: 'update:modelValue', value: boolean): void
  (e: 'saved'): void
}>()
const { t } = useI18n()

const channelId = ref('')
const loadedChannel = ref('')
const assignees = ref<Mapping[]>([])
const users = ref<User[]>([])
const whitelist = ref<WhitelistEntry[]>([])
const whitelistQuery = ref('')
const loadingWhitelist = ref(false)
const savingWhitelist = ref<Record<string, boolean>>({})
const loading = ref(false)
const saving = ref(false)
const saved = ref(false)
const savedText = ref('')
const error = ref('')
let request = 0
let whitelistRequest = 0

const channelOptions = computed(() => props.channels.map(channel => ({ title: channel.name, value: channel.id })))
const userOptions = computed(() => buildSystemUserOptions(users.value))
const filteredWhitelist = computed(() => {
  const q = whitelistQuery.value.trim()
  if (!q) return whitelist.value
  return whitelist.value.filter(item => {
    const mapped = users.value.find(u => u.user_id === item.user_id)
    return matchesFoldedSearch(q, [item.name, item.zalo_user_id, item.channel?.name, mapped?.name, mapped?.email])
  })
})

function filterSystemUser(_value: string, queryText: string, item?: { raw?: SystemUserOption }): boolean {
  const raw = item?.raw ?? (item as unknown as SystemUserOption | undefined)
  if (!raw) return false
  return matchesFoldedSearch(queryText, [raw.name, raw.email, raw.role])
}

function safeAvatar(raw?: string | null): string {
  return safeZaloAvatarUrl(raw)
}

function add() {
  assignees.value.push({ zalo_user_id: '', user_id: '' })
}

async function loadWhitelistAndUsers() {
  const seq = ++whitelistRequest
  loadingWhitelist.value = true
  try {
    const [wlRes, userRes] = await Promise.allSettled([
      api.get(`/tenants/${props.tenantId}/zalo-whitelist`),
      api.get(`/tenants/${props.tenantId}/users`),
    ])
    if (seq !== whitelistRequest) return
    whitelist.value = wlRes.status === 'fulfilled' && Array.isArray(wlRes.value?.data) ? wlRes.value.data : []
    if (userRes.status === 'fulfilled' && Array.isArray(userRes.value?.data) && userRes.value.data.length > 0) {
      users.value = userRes.value.data
    }
  } finally {
    if (seq === whitelistRequest) loadingWhitelist.value = false
  }
}

async function mapWhitelistUser(item: WhitelistEntry, nextUserId: string | null) {
  const userId = (nextUserId || '').trim()
  if (userId === (item.user_id || '')) return
  savingWhitelist.value = { ...savingWhitelist.value, [item.id]: true }
  error.value = ''
  try {
    const { data } = await api.put(`/tenants/${props.tenantId}/zalo-whitelist/${item.id}/user`, {
      user_id: userId,
    })
    const idx = whitelist.value.findIndex(w => w.id === item.id)
    if (idx !== -1) {
      whitelist.value[idx] = { ...whitelist.value[idx], ...data, user_id: userId }
    }
    savedText.value = t(userId ? 'users_whitelist_map_saved' : 'users_whitelist_unmapped')
    saved.value = true
    emit('saved')
  } catch {
    error.value = t('users_whitelist_map_failed')
  } finally {
    const next = { ...savingWhitelist.value }
    delete next[item.id]
    savingWhitelist.value = next
  }
}

async function load() {
  const selected = channelId.value
  if (!selected) return
  const seq = ++request
  loadedChannel.value = ''
  assignees.value = []
  loading.value = true
  error.value = ''
  try {
    const { data } = await api.get(`/tenants/${props.tenantId}/channels/${selected}/internal-work-assignees`)
    if (seq !== request) return
    assignees.value = Array.isArray(data?.assignees)
      ? data.assignees.map((mapping: Mapping) => ({ zalo_user_id: mapping.zalo_user_id || '', user_id: mapping.user_id || '' }))
      : []
    if (Array.isArray(data?.users) && data.users.length > 0) {
      users.value = data.users
    }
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
    savedText.value = t('cc_saved')
    saved.value = true
    emit('saved')
  } catch {
    error.value = t('iw_assignee_save_failed')
  } finally {
    saving.value = false
  }
}

watch(() => props.modelValue, open => {
  if (!open) return
  error.value = ''
  whitelistQuery.value = ''
  void loadWhitelistAndUsers()
  if (!props.channels.some(channel => channel.id === channelId.value)) {
    channelId.value = props.channels[0]?.id || ''
  }
  if (channelId.value) void load()
}, { immediate: true })
watch(() => props.tenantId, () => {
  request++
  whitelistRequest++
  channelId.value = ''
  loadedChannel.value = ''
  loading.value = false
  loadingWhitelist.value = false
  assignees.value = []
  users.value = []
  whitelist.value = []
})

defineExpose({ channelId, assignees, users, whitelist, load, loadWhitelistAndUsers, mapWhitelistUser, save, add })
</script>

<style scoped>
.min-w-0 { min-width: 0; }
.tabular-nums { font-variant-numeric: tabular-nums; }
.iw-avatar-ring { border: 1px solid rgba(var(--v-theme-on-surface), 0.1); }
.iw-whitelist-list {
  overflow: hidden;
  background: rgb(var(--v-theme-surface));
}
.iw-whitelist-map-row {
  padding: 10px 12px;
  transition: background-color 150ms ease-out;
}
.iw-whitelist-map-row:not(:last-child) {
  border-bottom: 1px solid rgba(var(--v-theme-on-surface), 0.08);
}
.iw-whitelist-map-row:hover {
  background: rgba(var(--v-theme-on-surface), 0.02);
}
.iw-dialog-field :deep(.v-field),
.iw-dialog-field :deep(.v-field__input),
.iw-dialog-field :deep(input::placeholder) {
  font-size: 0.875rem;
}
.iw-inline-user-picker :deep(.v-field) {
  --v-input-control-height: 34px;
  --v-field-padding-start: 0px;
  --v-field-padding-end: 0px;
  font-size: 0.875rem;
  border-radius: 8px;
  padding-inline: 10px 6px;
  border: 1px solid rgba(var(--v-theme-on-surface), 0.12);
  background: rgba(var(--v-theme-on-surface), 0.025);
  transition: background-color 150ms ease-out, border-color 150ms ease-out, box-shadow 150ms ease-out;
}
.iw-inline-user-picker :deep(.v-field__input) {
  min-height: 34px;
  padding-top: 2px;
  padding-bottom: 2px;
  font-size: 0.875rem;
  line-height: 1.4;
  align-items: center;
}
.iw-inline-user-picker :deep(.v-field__append-inner),
.iw-inline-user-picker :deep(.v-field__clearable) {
  align-items: center;
  padding-top: 0;
  padding-bottom: 0;
}
.iw-inline-user-picker :deep(.v-field__clearable .v-icon),
.iw-inline-user-picker :deep(.v-autocomplete__menu-icon) {
  font-size: 18px;
  opacity: 0.55;
}
.iw-inline-user-picker :deep(input::placeholder) {
  font-size: 0.875rem;
  opacity: 0.58;
}
.iw-inline-user-picker :deep(.v-field:hover) {
  background-color: rgba(var(--v-theme-on-surface), 0.045);
  border-color: rgba(var(--v-theme-on-surface), 0.22);
}
.iw-inline-user-picker :deep(.v-field--focused),
.iw-inline-user-picker :deep(.v-field--focused:hover) {
  background-color: rgb(var(--v-theme-surface));
  border-color: rgba(var(--v-theme-primary), 0.72);
  box-shadow: 0 0 0 2px rgba(var(--v-theme-primary), 0.12);
}
</style>
