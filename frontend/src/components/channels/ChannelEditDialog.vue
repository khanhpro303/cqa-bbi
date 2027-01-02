<template>
  <v-dialog
    v-model="open"
    :activator="activator"
    :open-on-click="false"
    :persistent="saving"
    :aria-labelledby="dialogId"
    :max-width="isZaloChatbotChannel ? 960 : 720"
    :height="isZaloChatbotChannel ? 'min(770px, 100dvh - 48px)' : undefined"
    width="calc(100% - 24px)"
  >
    <v-card class="channel-editor" rounded="xl">
      <header class="channel-editor__header">
        <div class="channel-editor__identity">
          <div class="channel-editor__avatar-wrap">
            <ChannelAvatar
              :channel-type="props.channel.channel_type"
              :channel-id="props.channel.id"
              :avatar-url="props.avatarUrl ?? props.channel.avatar_url"
              :name="props.channel.name"
              size="48"
            />
            <span class="channel-editor__status" :class="{ 'channel-editor__status--active': editForm.is_active }" />
          </div>
          <div class="channel-editor__heading">
            <div class="channel-editor__eyebrow">{{ channelKindLabel }}</div>
            <v-card-title :id="dialogId" class="channel-editor__title">{{ $t('edit_channel') }}</v-card-title>
            <div class="channel-editor__name">{{ editForm.name || props.channel.name }}</div>
          </div>
        </div>
        <v-btn
          icon="mdi-close"
          variant="text"
          size="small"
          :aria-label="$t('close')"
          :disabled="saving"
          @click="open = false"
        />
      </header>

      <nav v-if="isZaloChatbotChannel" class="channel-editor__nav">
        <v-tabs v-model="editTab" :aria-label="$t('edit_channel')" color="primary" show-arrows grow>
          <v-tab :id="dialogId + '-general-tab'" value="general" :aria-controls="dialogId + '-general'" prepend-icon="mdi-tune-variant">{{ $t('general_settings') }}</v-tab>
          <v-tab :id="dialogId + '-chatbot-tab'" value="chatbot" :aria-controls="dialogId + '-chatbot'" prepend-icon="mdi-robot-outline">{{ $t('chatbot_session') }}</v-tab>
          <v-tab :id="dialogId + '-groups-tab'" value="groups" :aria-controls="dialogId + '-groups'" prepend-icon="mdi-account-group-outline">{{ $t('zalo_group_settings_tab') }}</v-tab>
          <v-tab :id="dialogId + '-complaints-tab'" value="complaints" :aria-controls="dialogId + '-complaints'" prepend-icon="mdi-message-alert-outline">{{ $t('complaint_settings_tab') }}</v-tab>
          <v-tab :id="dialogId + '-internal-work-tab'" value="internal_work" :aria-controls="dialogId + '-internal-work'" prepend-icon="mdi-briefcase-outline">{{ $t('iw_alert_tab') }}</v-tab>
        </v-tabs>
      </nav>

      <div ref="editorBody" class="channel-editor__body">
        <div class="editor-content">
          <v-window v-model="editTab">
            <v-window-item :id="dialogId + '-general'" value="general"
              :role="isZaloChatbotChannel ? 'tabpanel' : undefined"
              :aria-labelledby="isZaloChatbotChannel ? dialogId + '-general-tab' : undefined" class="channel-editor__panel general-panel">
              <section class="settings-section">
                <div class="settings-section__heading">
                  <v-icon icon="mdi-card-account-details-outline" size="20" />
                  <span>{{ $t('general_settings') }}</span>
                </div>
                <v-row dense>
                  <v-col cols="12" md="8">
                    <v-text-field v-model="editForm.name" :label="$t('channel_name')" hide-details="auto" />
                  </v-col>
                  <v-col cols="12" md="4">
                    <div class="setting-toggle">
                      <v-switch v-model="editForm.is_active" :label="$t('active')" color="primary" density="compact" hide-details inset />
                    </div>
                  </v-col>
                </v-row>
                <v-alert v-if="editChannelType === 'personal_zalo_import' && !editForm.is_active" type="warning" variant="tonal" density="compact" class="mt-3">
                  {{ $t('channel_off_personal_zalo_notice') }}
                </v-alert>
              </section>
              <template v-if="editChannelType === 'personal_zalo_import'">
                <section v-if="initialChannel?.staff_account" class="settings-section staff-zalo" data-testid="edit-staff-zalo">
                  <img :src="ZALO_LOGO_URL" alt="" width="20" height="20" />
                  <p class="text-body-2 text-medium-emphasis mb-0">{{ $t('channel_staff_no_bot') }}</p>
                </section>
                <section v-else class="settings-section">
                  <PersonalZaloBotModePicker
                    :model-value="editBotSettings.chatbot_mode"
                    :disabled="!canManageBotMode || saving"
                    @update:model-value="changeBotMode"
                  />
                  <template v-if="open && initialChannel && canManageBotMode && editBotSettings.chatbot_mode === 'internbot'">
                    <PersonalZaloInternbotSettings
                      v-if="savedBotSettings.chatbot_mode === 'internbot'"
                      :key="editChannelId"
                      v-model="editBotSettings"
                      :tenant-id="tenantId"
                      :channel-id="initialChannel.id"
                      :channel-active="editForm.is_active"
                      :master-active="chatbotStore.isLoaded(tenantId) ? chatbotStore.isActive(tenantId) : undefined"
                      :saved-group-id="savedBotSettings.supervisor_group_id"
                      :saved-enabled="savedBotSettings.internbot_enabled"
                      :disabled="saving"
                    />
                    <v-alert v-else type="info" variant="tonal" density="compact" class="mb-3">
                      {{ $t('personal_zalo_internbot_save_mode_first') }}
                    </v-alert>
                    <PersonalZaloInternbotCapabilities :key="`caps-${editChannelId}`" :tenant-id="tenantId" :channel-id="initialChannel.id" class="mt-3 mb-5" />
                  </template>
                </section>
              </template>
              <section v-if="pancakePagePrefix(editChannelType)" class="settings-section">
                <div class="settings-section__heading">
                  <v-icon icon="mdi-key-outline" size="20" />
                  <span>{{ $t('pancake_connection') }}</span>
                </div>
                <v-text-field :model-value="initialChannel?.external_id" :label="$t('pancake_page_id')" readonly density="compact" class="mb-3" hide-details />
                <v-text-field v-model="pageToken" :label="$t('pancake_page_token_new')" type="password" autocomplete="off" density="compact" :hint="$t('pancake_page_token_new_hint')" persistent-hint data-testid="pancake-page-token" />
              </section>
              <section class="settings-section">
                <div class="settings-section__heading">
                  <v-icon icon="mdi-sync-circle" size="20" />
                  <span>{{ $t('channel_sync_settings') }}</span>
                </div>
                <div v-if="editChannelType === 'personal_zalo_import'" class="field-pair">
                  <v-select
                    v-model="editForm.sync_scope"
                    :items="[
                      { title: $t('sync_scope_all'), value: 'all' },
                      { title: $t('sync_scope_direct'), value: 'direct' },
                      { title: $t('sync_scope_group'), value: 'group' },
                    ]"
                    :label="$t('sync_scope')"
                    :hint="$t('sync_scope_hint')"
                    density="compact"
                    persistent-hint
                  />
                  <v-select
                    v-model="editForm.personal_sync_interval"
                    :items="personalSyncIntervalOptions"
                    :label="$t('sync_interval')"
                    :hint="$t('personal_zalo_sync_interval_hint')"
                    density="compact"
                    persistent-hint
                  />
                </div>
                <template v-else>
                  <v-select
                    v-model="editForm.sync_interval"
                    :items="syncIntervalOptions"
                    :label="$t('sync_interval')"
                    density="compact"
                    class="mb-3"
                    :hint="$t('sync_interval_hint')"
                    persistent-hint
                  />
                  <v-alert v-if="editForm.sync_interval <= 5" type="warning" variant="tonal" density="compact" class="mb-3">
                    {{ $t('sync_interval_warning_fb_zalo') }}
                  </v-alert>
                </template>
                <div class="setting-toggle setting-toggle--soft">
                  <v-switch
                    v-model="editForm.sync_files"
                    :label="$t('sync_files')"
                    :hint="$t(editChannelType === 'personal_zalo_import' ? 'personal_zalo_sync_files_hint' : 'sync_files_hint_short')"
                    color="primary"
                    density="compact"
                    persistent-hint
                    inset
                  />
                </div>
              </section>
            </v-window-item>

            <v-window-item v-if="isZaloChatbotChannel" :id="dialogId + '-chatbot'" value="chatbot" role="tabpanel" :aria-labelledby="dialogId + '-chatbot-tab'" class="channel-editor__panel">
              <div class="settings-section__heading">
                <v-icon icon="mdi-chat-processing-outline" size="20" />
                <span>{{ $t('session_config') }}</span>
              </div>
              <v-alert v-if="editChannelType === 'personal_zalo_import'" type="info" variant="tonal" density="compact" class="mb-3">
                {{ $t('personal_zalo_session_hint') }}
              </v-alert>
              <div class="field-pair">
                <v-text-field v-model="editForm.session_keyword" :label="$t('session_keyword')" :hint="sessionKeywordHint" :placeholder="sessionPlaceholder('session_keyword')" persistent-hint persistent-placeholder density="compact" class="mb-3" />
                <v-text-field v-model="editForm.session_end_keyword" :label="$t('session_end_keyword')" :hint="$t('session_end_keyword_hint')" :placeholder="sessionPlaceholder('session_end_keyword')" persistent-hint persistent-placeholder density="compact" class="mb-3" />
                <v-text-field v-model="editForm.session_welcome_message" :label="$t('session_welcome')" :hint="$t('session_welcome_hint')" :placeholder="sessionPlaceholder('session_welcome_message')" persistent-hint persistent-placeholder density="compact" class="mb-3" />
                <v-text-field v-model="editForm.session_goodbye_message" :label="$t('session_goodbye')" :hint="$t('session_goodbye_hint')" :placeholder="sessionPlaceholder('session_goodbye_message')" persistent-hint persistent-placeholder density="compact" class="mb-3" />
              </div>
              <v-text-field v-model.number="editForm.session_timeout_minutes" :label="$t('session_timeout')" :hint="sessionTimeoutHint" :min="editChannelType === 'personal_zalo_import' ? 0 : undefined" :max="editChannelType === 'personal_zalo_import' ? 1440 : undefined" type="number" persistent-hint density="compact" class="mb-3" />
              <v-switch v-model="editForm.session_timeout_notice" :label="$t('session_timeout_notice')" :hint="$t(editChannelType === 'personal_zalo_import' ? 'personal_zalo_session_timeout_notice_hint' : 'session_timeout_notice_hint')" persistent-hint color="primary" density="compact" class="mb-3" data-testid="session-timeout-notice" />
              <v-text-field v-if="editForm.session_timeout_notice" v-model="editForm.session_timeout_message" :label="$t('session_timeout_message')" :hint="$t('session_timeout_message_hint')" :placeholder="sessionPlaceholder('session_timeout_message')" persistent-hint persistent-placeholder density="compact" class="mb-3" data-testid="session-timeout-message" />
              <v-switch v-if="repliesInChats" v-model="editForm.colleague_quiet" :label="$t('colleague_quiet')" :hint="$t('colleague_quiet_hint')" persistent-hint color="primary" density="compact" class="mb-3" data-testid="colleague-quiet" />
              <v-text-field v-if="repliesInChats && editForm.colleague_quiet" v-model.number="editForm.colleague_quiet_minutes" :label="$t('colleague_quiet_minutes')" :hint="$t('colleague_quiet_minutes_hint')" persistent-hint type="number" min="1" :max="COLLEAGUE_QUIET_MAX" step="1" :rules="[colleagueQuietRule]" density="compact" class="mb-3" data-testid="colleague-quiet-minutes" />
              <template v-if="editChannelType === 'zalo_oa'">
                <v-divider class="my-4" />
                <div class="text-subtitle-2 mb-1">{{ $t('casual_budget_title') }}</div>
                <div class="text-caption text-medium-emphasis mb-3">{{ $t('casual_budget_desc') }}</div>
                <v-row dense>
                  <v-col cols="12" sm="6">
                    <v-text-field v-model.number="editForm.casual_full_agent_turns" :label="$t('casual_full_agent_turns')" :hint="$t('casual_full_agent_turns_hint')" persistent-hint type="number" min="0" max="1000" step="1" :rules="[casualWholeRule]" density="compact" class="mb-3" data-testid="casual-full-agent-turns" />
                  </v-col>
                  <v-col cols="12" sm="6">
                    <v-text-field v-model.number="editForm.casual_quiet_after" :label="$t('casual_quiet_after')" :hint="$t('casual_quiet_after_hint')" persistent-hint type="number" min="0" max="1000" step="1" :rules="[casualWholeRule, casualQuietRule]" density="compact" class="mb-3" data-testid="casual-quiet-after" />
                  </v-col>
                </v-row>
              </template>
            </v-window-item>
            <v-window-item v-if="isZaloChatbotChannel" :id="dialogId + '-groups'" value="groups" role="tabpanel" :aria-labelledby="dialogId + '-groups-tab'" class="channel-editor__panel">
              <ZaloGroupSettings
                v-if="open && initialChannel?.channel_type === 'zalo_oa'"
                :key="editChannelId"
                v-model="editGroupSettings"
                :tenant-id="tenantId"
                :channel-id="initialChannel.id"
              />
              <PersonalZaloGroupSettings
                v-else-if="open"
                :key="editChannelId"
                v-model="editPersonalGroupSettings"
                :tenant-id="tenantId"
                :personal-alert-groups="selectablePersonalAlertGroups"
              />
            </v-window-item>
            <v-window-item v-if="isZaloChatbotChannel" :id="dialogId + '-complaints'" value="complaints" role="tabpanel" :aria-labelledby="dialogId + '-complaints-tab'" class="channel-editor__panel">
              <ComplaintCaseSettings
                v-if="open && initialChannel && (initialChannel.channel_type === 'zalo_oa' || initialChannel.channel_type === 'personal_zalo_import')"
                :key="editChannelId"
                v-model="editComplaintSettings"
                :tenant-id="tenantId"
                :channel-id="initialChannel.id"
                :channel-type="initialChannel.channel_type"
                :personal-alert-groups="selectablePersonalAlertGroups"
              />
            </v-window-item>
            <v-window-item v-if="isZaloChatbotChannel" :id="dialogId + '-internal-work'" value="internal_work" role="tabpanel" :aria-labelledby="dialogId + '-internal-work-tab'" class="channel-editor__panel">
              <InternalWorkAlertSettings
                v-if="open && initialChannel && (initialChannel.channel_type === 'zalo_oa' || initialChannel.channel_type === 'personal_zalo_import')"
                :key="editChannelId"
                v-model="editInternalWorkAlerts"
                :tenant-id="tenantId"
                :channel-id="initialChannel.id"
                :channel-type="initialChannel.channel_type"
                :personal-alert-groups="selectablePersonalAlertGroups"
              />
            </v-window-item>
          </v-window>
        </div>
      </div>

      <footer class="channel-editor__footer">
        <div class="channel-editor__messages">
          <template v-if="canManageBotMode && unconfirmedPersonalGroupIds.length">
            <v-checkbox
              v-model="personalGroupsStaffOnly"
              :label="$t('personal_zalo_alert_confirm_staff_only', { groups: unconfirmedPersonalGroupNames })"
              :disabled="saving"
              density="compact"
              hide-details
              data-testid="personal-zalo-alert-confirm-staff-only"
            >
              <template #label>{{ $t('channel_confirm_group_members') }}</template>
            </v-checkbox>
            <div class="confirmation-groups" tabindex="0">{{ unconfirmedPersonalGroupNames }}</div>
          </template>
          <v-alert v-if="saveError" role="alert" tabindex="0" type="error" variant="tonal" density="compact">
            {{ saveError }}
          </v-alert>
        </div>
        <v-card-actions class="channel-editor__actions">
          <v-btn variant="text" :disabled="saving" @click="open = false">{{ $t('cancel') }}</v-btn>
          <v-btn variant="flat" color="primary" prepend-icon="mdi-content-save-outline" :loading="saving" @click="saveEdit">{{ $t('save_settings') }}</v-btn>
        </v-card-actions>
      </footer>
    </v-card>
  </v-dialog>
  <v-snackbar v-model="showSaved" color="success" :timeout="3000">{{ $t('success') }}</v-snackbar>
</template>

<script setup lang="ts">
import { isAxiosError } from 'axios'
import api from '../../api'
import { computed, reactive, ref, shallowRef, useId, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAuthStore } from '../../stores/auth'
import { useChannelStore, type Channel } from '../../stores/channels'
import { useChatbotStore } from '../../stores/chatbot'
import { PANCAKE_ERRORS, ZALO_LOGO_URL, channelTypeLabel, pancakePagePrefix } from '../../utils/channel'
import ChannelAvatar from './ChannelAvatar.vue'
import ComplaintCaseSettings from './ComplaintCaseSettings.vue'
import InternalWorkAlertSettings from './InternalWorkAlertSettings.vue'
import PersonalZaloBotModePicker from './PersonalZaloBotModePicker.vue'
import PersonalZaloGroupSettings from './PersonalZaloGroupSettings.vue'
import PersonalZaloInternbotSettings from './PersonalZaloInternbotSettings.vue'
import PersonalZaloInternbotCapabilities from './PersonalZaloInternbotCapabilities.vue'
import ZaloGroupSettings from './ZaloGroupSettings.vue'
import { readPersonalZaloBotSettings, type PersonalZaloBotMode } from './personalZaloBotSettings'
import {
  personalZaloGroupSettingsPatch,
  readPersonalZaloGroupSettings,
  type PersonalZaloAlertGroupDirectory,
} from './personalZaloGroupSettings'
import { readZaloGroupSettings, zaloGroupSettingsPatch } from './zaloGroupSettings'

const props = defineProps<{ tenantId: string; channel: Channel; avatarUrl?: string; activator?: HTMLElement }>()
const open = defineModel<boolean>({ required: true })
const emit = defineEmits<{ saved: [channelId: string] }>()
const { t } = useI18n()
const channelStore = useChannelStore()
const authStore = useAuthStore()
const chatbotStore = useChatbotStore()
const dialogId = useId()
const showSaved = ref(false)

// Small-talk budget (backend/workers/casual_budget.go). Same defaults as the
// backend uses when the channel has no value.
const CASUAL_FULL_AGENT_TURNS_DEFAULT = 3
const CASUAL_QUIET_AFTER_DEFAULT = 20
const CASUAL_SETTING_MAX = 1000 // same bound as casualSettingMax in the backend
function parseCasualSetting(value: unknown): number | null {
  const n = typeof value === 'string' && value.trim() !== '' ? Number(value) : value
  return typeof n === 'number' && Number.isInteger(n) && n >= 0 && n <= CASUAL_SETTING_MAX ? n : null
}
const casualWholeRule = (v: unknown) => parseCasualSetting(v) !== null || t('casual_setting_whole_number')
const casualQuietRule = (v: unknown) => {
  const quiet = parseCasualSetting(v)
  const full = parseCasualSetting(editForm.casual_full_agent_turns)
  return quiet === null || full === null || quiet === 0 || quiet > full || t('casual_quiet_after_too_low')
}

// How long the bot lets a staff member who writes by hand go first
// (backend/intake/colleague.go). 0 in the channel is off.
const COLLEAGUE_QUIET_DEFAULT = 30
const COLLEAGUE_QUIET_MAX = 180
const colleagueQuietRule = (v: unknown) => (typeof v === 'number' && Number.isInteger(v) && v >= 1 && v <= COLLEAGUE_QUIET_MAX) ||
  t('colleague_quiet_minutes_range', { max: COLLEAGUE_QUIET_MAX })

const saving = ref(false)
const saveError = ref('')
/** A new Pancake Page token, for the channels reached through Pancake. */
const pageToken = ref('')
const editTab = ref('general')
const editorBody = ref<HTMLElement>()
watch(editTab, () => {
  if (editorBody.value) editorBody.value.scrollTop = 0
})
const initialChannel = shallowRef<Channel>()
const editChannelId = computed(() => initialChannel.value?.id)
const editChannelType = computed(() => initialChannel.value?.channel_type)
const channelKindLabel = computed(() => channelTypeLabel(editChannelType.value || props.channel.channel_type, t))
const isZaloChatbotChannel = computed(() => editChannelType.value === 'zalo_oa' || editChannelType.value === 'personal_zalo_import')
const canManageBotMode = computed(() => authStore.canEdit('channels') && ['owner', 'admin'].includes(authStore.tenantPerms?.role ?? ''))
const editBotSettings = ref(readPersonalZaloBotSettings())
const savedBotSettings = ref(readPersonalZaloBotSettings())
// An Internbot drafts for its staff and never answers a customer itself.
const repliesInChats = computed(() => editChannelType.value !== 'personal_zalo_import' || editBotSettings.value.chatbot_mode !== 'internbot')
const editForm = reactive({
  name: '', is_active: true, sync_files: false, sync_interval: 15, sync_scope: 'all',
  personal_sync_interval: 'gateway' as number | 'gateway',
  session_keyword: '', session_end_keyword: '', session_welcome_message: '', session_goodbye_message: '', session_timeout_minutes: 0,
  session_timeout_notice: true, session_timeout_message: '',
  colleague_quiet: false, colleague_quiet_minutes: COLLEAGUE_QUIET_DEFAULT as number | string,
  casual_full_agent_turns: CASUAL_FULL_AGENT_TURNS_DEFAULT as number | string, casual_quiet_after: CASUAL_QUIET_AFTER_DEFAULT as number | string,
})
const editGroupSettings = ref(readZaloGroupSettings())
const editPersonalGroupSettings = ref(readPersonalZaloGroupSettings())
const personalAlertGroups = ref<PersonalZaloAlertGroupDirectory>({ groups: [], status: 'ready' })
const savedPersonalGroupIds = shallowRef<string[]>([])
const personalGroupsStaffOnly = ref(false)
const selectedPersonalGroupIds = computed(() => {
  if (editChannelType.value !== 'personal_zalo_import') return []
  const settings = editPersonalGroupSettings.value
  const ids = [
    ...settings.personal_zalo_notification_groups,
    settings.campaign_alerts_enabled && settings.campaign_alert_group_id,
    settings.personal_zalo_handover_group_id,
    settings.complaint_fallback_personal_zalo_group_id,
    ...settings.complaint_streams.filter(stream => stream.name.trim()).map(stream => stream.personal_zalo_group_id),
    settings.internal_work_alerts.default_personal_zalo_group_id,
    ...settings.internal_work_alerts.streams.filter(stream => stream.name.trim()).map(stream => stream.personal_zalo_group_id),
  ]
  return [...new Set(ids.filter((id): id is string => !!id))].sort()
})
const unconfirmedPersonalGroupIds = computed(() =>
  selectedPersonalGroupIds.value.filter(id => !savedPersonalGroupIds.value.includes(id)))
const unconfirmedPersonalGroupNames = computed(() => unconfirmedPersonalGroupIds.value.map(id =>
  personalAlertGroups.value.groups.find(group => group.id === id)?.name || id).join(', '))
const selectablePersonalAlertGroups = computed(() => canManageBotMode.value
  ? personalAlertGroups.value
  : {
    status: personalAlertGroups.value.status,
    groups: personalAlertGroups.value.groups.filter(group => savedPersonalGroupIds.value.includes(group.id)),
  })
watch(() => unconfirmedPersonalGroupIds.value.join(','), () => {
  personalGroupsStaffOnly.value = false
}, { flush: 'sync' })
const editComplaintSettings = computed({
  get: () => editChannelType.value === 'zalo_oa' ? editGroupSettings.value : editPersonalGroupSettings.value,
  set: (settings) => {
    if (editChannelType.value === 'zalo_oa') editGroupSettings.value = settings as typeof editGroupSettings.value
    else editPersonalGroupSettings.value = settings as typeof editPersonalGroupSettings.value
  },
})
const editInternalWorkAlerts = computed({
  get: () => editChannelType.value === 'zalo_oa'
    ? editGroupSettings.value.internal_work_alerts
    : editPersonalGroupSettings.value.internal_work_alerts,
  set: (value) => {
    if (editChannelType.value === 'zalo_oa') editGroupSettings.value.internal_work_alerts = value
    else editPersonalGroupSettings.value.internal_work_alerts = value
  },
})
let editOriginalMeta: Record<string, unknown> = {}
let initialSettings: Record<string, unknown> = {}
const syncIntervalOptions = computed(() => [
  { title: t('sync_1m'), value: 1 },
  { title: t('sync_5m'), value: 5 },
  { title: t('sync_10m'), value: 10 },
  { title: t('sync_15m'), value: 15 },
  { title: t('sync_30m'), value: 30 },
  { title: t('sync_1h'), value: 60 },
  { title: t('sync_6h'), value: 360 },
  { title: t('sync_1d'), value: 1440 },
])
const personalSyncIntervalOptions = computed(() => {
  const selected = editForm.personal_sync_interval
  const customOption = typeof selected === 'number' && !syncIntervalOptions.value.some(option => option.value === selected)
    ? [{ title: t('minutes_unit', { count: selected }), value: selected }]
    : []
  return [{ title: t('personal_zalo_sync_gateway_default'), value: 'gateway' }, ...syncIntervalOptions.value, ...customOption]
})

// Texts the backend uses when a session field is empty (.env defaults),
// shown as placeholders so an empty field reads as what is actually sent.
type SessionDefaults = Partial<Record<'session_keyword' | 'session_end_keyword' | 'session_welcome_message' |
  'session_goodbye_message' | 'session_timeout_message', string> & { session_timeout_minutes: number }>
const sessionDefaults = ref<SessionDefaults>({})
let sessionDefaultsTenant = ''
async function loadSessionDefaults(tenantId: string) {
  if (sessionDefaultsTenant === tenantId) return
  sessionDefaultsTenant = tenantId
  try {
    const { data } = await api.get(`/tenants/${tenantId}/channels/session-defaults`)
    sessionDefaults.value = data && typeof data === 'object' && !Array.isArray(data) ? data : {}
  } catch {
    sessionDefaultsTenant = ''
  }
}
// Personal Zalo has no default opening keyword and greets 1:1 chats by role,
// so those two .env defaults would be misleading there.
function sessionPlaceholder(key: Exclude<keyof SessionDefaults, 'session_timeout_minutes'>): string | undefined {
  if (editChannelType.value === 'personal_zalo_import' && (key === 'session_keyword' || key === 'session_welcome_message')) return undefined
  const value = sessionDefaults.value[key]
  return typeof value === 'string' && value ? value : undefined
}
// What an empty opening keyword does, once it is known for this channel.
const sessionKeywordHint = computed(() => {
  const empty = editChannelType.value === 'personal_zalo_import' ? 'session_keyword_empty_personal'
    : sessionDefaults.value.session_keyword === '' ? 'session_keyword_empty_open'
      : sessionPlaceholder('session_keyword') ? 'session_keyword_empty_default' : ''
  return empty ? `${t('session_keyword_hint')} ${t(empty)}` : t('session_keyword_hint')
})
const sessionTimeoutHint = computed(() => {
  const minutes = sessionDefaults.value.session_timeout_minutes
  return typeof minutes === 'number' && minutes > 0 ? t('session_timeout_default_hint', { minutes }) : undefined
})

watch(open, (isOpen, _, onCleanup) => {
  if (!isOpen) return

  const channel = props.channel
  const metadata = readMetadata(channel.metadata)
  editTab.value = 'general'
  saveError.value = ''
  pageToken.value = ''
  initialChannel.value = { ...channel }
  personalAlertGroups.value = { groups: [], status: 'ready' }
  personalGroupsStaffOnly.value = false
  const confirmedGroups = metadata.personal_zalo_alert_confirmed_groups
  savedPersonalGroupIds.value = Array.isArray(confirmedGroups)
    ? [...new Set(confirmedGroups.filter((id): id is string => typeof id === 'string'))].sort()
    : []
  if (channel.channel_type === 'personal_zalo_import') {
    const controller = new AbortController()
    onCleanup(() => controller.abort())
    personalAlertGroups.value.status = 'loading'
    void api.get<PersonalZaloAlertGroupDirectory['groups']>(
      `/tenants/${props.tenantId}/channels/${channel.id}/personal-zalo/alert-groups`,
      { signal: controller.signal },
    ).then(({ data }) => {
      if (!controller.signal.aborted) {
        personalAlertGroups.value = Array.isArray(data)
          ? { groups: data, status: 'ready' }
          : { groups: [], status: 'unavailable' }
      }
    }).catch(() => {
      if (!controller.signal.aborted) personalAlertGroups.value.status = 'unavailable'
    })
  }
  editOriginalMeta = metadata
  savedBotSettings.value = readPersonalZaloBotSettings(metadata)
  editBotSettings.value = { ...savedBotSettings.value }
  if (channel.channel_type === 'personal_zalo_import' && savedBotSettings.value.chatbot_mode === 'internbot' && canManageBotMode.value) {
    void chatbotStore.fetchStatus(props.tenantId)
  }
  Object.assign(editForm, {
    name: channel.name,
    is_active: channel.is_active,
    sync_files: metadata.sync_files === true,
    sync_interval: typeof metadata.sync_interval === 'number' && metadata.sync_interval > 0 ? metadata.sync_interval : 15,
    personal_sync_interval: typeof metadata.sync_interval === 'number' && Number.isInteger(metadata.sync_interval) &&
      metadata.sync_interval >= 1 && metadata.sync_interval <= 1440 ? metadata.sync_interval : 'gateway',
    sync_scope: metadata.sync_scope === 'direct' || metadata.sync_scope === 'group' ? metadata.sync_scope : 'all',
    session_keyword: typeof metadata.session_keyword === 'string' ? metadata.session_keyword : '',
    session_end_keyword: typeof metadata.session_end_keyword === 'string' ? metadata.session_end_keyword : '',
    session_welcome_message: typeof metadata.session_welcome_message === 'string' ? metadata.session_welcome_message : '',
    session_goodbye_message: typeof metadata.session_goodbye_message === 'string' ? metadata.session_goodbye_message : '',
    session_timeout_minutes: typeof metadata.session_timeout_minutes === 'number' ? metadata.session_timeout_minutes : 0,
    // Unset: on for Zalo OA (long-standing behaviour), off for personal Zalo.
    session_timeout_notice: typeof metadata.session_timeout_notice === 'boolean'
      ? metadata.session_timeout_notice : channel.channel_type === 'zalo_oa',
    session_timeout_message: typeof metadata.session_timeout_message === 'string' ? metadata.session_timeout_message : '',
    colleague_quiet: colleagueQuietRule(metadata.colleague_quiet_minutes) === true,
    colleague_quiet_minutes: colleagueQuietRule(metadata.colleague_quiet_minutes) === true
      ? metadata.colleague_quiet_minutes as number : COLLEAGUE_QUIET_DEFAULT,
    casual_full_agent_turns: parseCasualSetting(metadata.casual_full_agent_turns) ?? CASUAL_FULL_AGENT_TURNS_DEFAULT,
    casual_quiet_after: parseCasualSetting(metadata.casual_quiet_after) ?? CASUAL_QUIET_AFTER_DEFAULT,
  })
  editGroupSettings.value = readZaloGroupSettings(metadata)
  editPersonalGroupSettings.value = readPersonalZaloGroupSettings(metadata)
  initialSettings = settingsMetadata()
  if (editChannelType.value === 'personal_zalo_import') {
    initialSettings.personal_zalo_alert_confirmed_groups = savedPersonalGroupIds.value
  }
  if (isZaloChatbotChannel.value) void loadSessionDefaults(props.tenantId)
}, { immediate: true })

function changeBotMode(mode: PersonalZaloBotMode) {
  if (!canManageBotMode.value || mode === editBotSettings.value.chatbot_mode) return
  editBotSettings.value = { ...editBotSettings.value, chatbot_mode: mode, internbot_enabled: false }
}

function readMetadata(raw: string): Record<string, unknown> {
  try {
    const metadata = JSON.parse(raw || '{}')
    return metadata && typeof metadata === 'object' && !Array.isArray(metadata) ? metadata : {}
  } catch {
    return {}
  }
}

function settingsMetadata(): Record<string, unknown> {
  const sessionSettings = {
    session_keyword: editForm.session_keyword,
    session_end_keyword: editForm.session_end_keyword,
    session_welcome_message: editForm.session_welcome_message,
    session_goodbye_message: editForm.session_goodbye_message,
    session_timeout_minutes: Number(editForm.session_timeout_minutes),
    session_timeout_notice: editForm.session_timeout_notice,
    session_timeout_message: editForm.session_timeout_message,
    // Internbot has no such setting, and its field is not shown to be corrected.
    ...(repliesInChats.value ? { colleague_quiet_minutes: editForm.colleague_quiet ? editForm.colleague_quiet_minutes : 0 } : {}),
  }
  if (editChannelType.value === 'personal_zalo_import') {
    return {
      sync_scope: editForm.sync_scope,
      sync_interval: editForm.personal_sync_interval === 'gateway' ? null : editForm.personal_sync_interval,
      sync_files: editForm.sync_files,
      ...sessionSettings,
      ...personalZaloGroupSettingsPatch(editPersonalGroupSettings.value),
      personal_zalo_alert_confirmed_groups: selectedPersonalGroupIds.value.filter(id =>
        savedPersonalGroupIds.value.includes(id) || (canManageBotMode.value && personalGroupsStaffOnly.value)),
      ...editBotSettings.value,
    }
  }

  const syncSettings = { sync_files: editForm.sync_files, sync_interval: editForm.sync_interval }
  if (editChannelType.value === 'zalo_oa') {
    return {
      ...syncSettings,
      ...sessionSettings,
      casual_full_agent_turns: parseCasualSetting(editForm.casual_full_agent_turns),
      casual_quiet_after: parseCasualSetting(editForm.casual_quiet_after),
      ...zaloGroupSettingsPatch(editGroupSettings.value, editOriginalMeta),
    }
  }

  return syncSettings
}

async function saveEdit() {
  const channel = initialChannel.value
  if (!channel || saving.value) return
  saveError.value = ''

  if (unconfirmedPersonalGroupIds.value.length && (!canManageBotMode.value || !personalGroupsStaffOnly.value)) {
    saveError.value = t(canManageBotMode.value
      ? 'personal_zalo_alert_confirmation_required'
      : 'personal_zalo_alert_confirmation_forbidden')
    return
  }

  if (channel.channel_type === 'zalo_oa') {
    const problem = [casualWholeRule(editForm.casual_full_agent_turns), casualWholeRule(editForm.casual_quiet_after), casualQuietRule(editForm.casual_quiet_after)]
      .find((rule) => rule !== true)
    if (problem) {
      editTab.value = 'chatbot'
      saveError.value = String(problem)
      return
    }
  }

  if (isZaloChatbotChannel.value && repliesInChats.value && editForm.colleague_quiet && colleagueQuietRule(editForm.colleague_quiet_minutes) !== true) {
    editTab.value = 'chatbot'
    saveError.value = String(colleagueQuietRule(editForm.colleague_quiet_minutes))
    return
  }

  const settings = settingsMetadata()
  const changedSettings = Object.entries(settings)
    .filter(([key, value]) => JSON.stringify(value) !== JSON.stringify(initialSettings[key]))
  const changes = Object.fromEntries(changedSettings)
  if (channel.channel_type === 'personal_zalo_import' &&
      ('handover_alert_group_id' in changes || 'personal_zalo_handover_staff_id' in changes ||
        'personal_zalo_handover_group_id' in changes)) {
    // Update all alternatives together so a channel has one fallback destination.
    changes.handover_alert_group_id = settings.handover_alert_group_id
    changes.personal_zalo_handover_group_id = settings.personal_zalo_handover_group_id
    changes.personal_zalo_handover_staff_id = settings.personal_zalo_handover_staff_id
  }
  if (channel.channel_type === 'personal_zalo_import' && 'supervisor_group_id' in changes) {
    changes.internbot_enabled = settings.internbot_enabled
  }
  if (!editForm.is_active && changes.internbot_enabled === true) changes.internbot_enabled = false
  const payload: Record<string, unknown> = {}
  if (editForm.name && editForm.name !== channel.name) payload.name = editForm.name
  if (editForm.is_active !== channel.is_active) payload.is_active = editForm.is_active
  if (pageToken.value.trim()) payload.page_access_token = pageToken.value.trim()
  if (Object.keys(changes).length) {
    // Zalo accepts a patch. Facebook replaces the full metadata object.
    payload.metadata = JSON.stringify(isZaloChatbotChannel.value ? changes : { ...editOriginalMeta, ...settings })
  }
  if (!Object.keys(payload).length) {
    open.value = false
    return
  }

  saving.value = true
  try {
    await channelStore.updateChannel(props.tenantId, channel.id, payload)
    open.value = false
    showSaved.value = true
    emit('saved', channel.id)
  } catch (error: unknown) {
    const response = isAxiosError<{ error?: string; details?: string }>(error) ? error.response?.data : undefined
    const errorLabels = {
      ai_agents_off: 'ag_off_error',
      staff_account_no_bot: 'channel_staff_no_bot',
      internbot_enable_separately: 'personal_zalo_internbot_save_mode_first',
      internbot_supervisor_unavailable: 'personal_zalo_internbot_group_unavailable',
      personal_zalo_roster_unavailable: 'personal_zalo_internbot_groups_unavailable',
      personal_zalo_alert_group_unavailable: 'personal_zalo_alert_group_unavailable',
      personal_zalo_alert_confirmation_required: 'personal_zalo_alert_confirmation_required',
      personal_zalo_alert_confirmation_forbidden: 'personal_zalo_alert_confirmation_forbidden',
    } as const
    const label = response?.error && (errorLabels[response.error as keyof typeof errorLabels] || (pageToken.value && PANCAKE_ERRORS[response.error]))
    saveError.value = label ? t(label) : response?.details || t('error')
  } finally {
    saving.value = false
  }
}
</script>

<style scoped>
.channel-editor {
  position: relative;
  display: flex;
  flex-direction: column;
  max-height: min(850px, calc(100dvh - 48px));
  overflow: hidden;
  background:
    radial-gradient(circle at 12% -8%, rgba(var(--v-theme-primary), 0.12), transparent 32%),
    rgb(var(--v-theme-surface));
  border: 1px solid rgba(var(--v-border-color), var(--v-border-opacity));
  box-shadow: 0 24px 70px rgba(16, 24, 40, 0.22);
}

.channel-editor__header {
  display: flex;
  align-items: center;
  flex-shrink: 0;
  justify-content: space-between;
  min-height: 80px;
  padding: 12px 22px;
  gap: 16px;
}

.channel-editor__identity,
.channel-editor__avatar-wrap,
.settings-section__heading {
  display: flex;
  align-items: center;
}

.channel-editor__identity {
  min-width: 0;
  gap: 14px;
}

.channel-editor__avatar-wrap {
  position: relative;
  flex: 0 0 auto;
  justify-content: center;
  width: 58px;
  height: 58px;
  border: 1px solid rgba(var(--v-theme-primary), 0.2);
  border-radius: 18px;
  background: rgba(var(--v-theme-surface), 0.82);
  box-shadow: 0 10px 24px rgba(var(--v-theme-primary), 0.13);
}

.channel-editor__status {
  position: absolute;
  right: 1px;
  bottom: 1px;
  width: 13px;
  height: 13px;
  border: 3px solid rgb(var(--v-theme-surface));
  border-radius: 50%;
  background: rgba(var(--v-theme-on-surface), 0.42);
}

.channel-editor__status--active {
  background: rgb(var(--v-theme-success));
  box-shadow: 0 0 0 4px rgba(var(--v-theme-success), 0.12);
}

.channel-editor__heading {
  min-width: 0;
}

.channel-editor__eyebrow {
  margin-bottom: 2px;
  color: rgb(var(--v-theme-primary));
  font-size: 0.7rem;
  font-weight: 700;
  letter-spacing: 0.08em;
  line-height: 1.2;
  text-transform: uppercase;
}

.channel-editor__title {
  min-height: auto;
  padding: 0;
  font-size: 1.22rem;
  font-weight: 750;
  line-height: 1.35;
}

.channel-editor__name {
  min-width: 0;
  margin-top: 2px;
  color: var(--cqa-muted);
  font-size: 0.82rem;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.channel-editor__nav {
  padding: 0 14px;
  border-top: 1px solid rgba(var(--v-border-color), calc(var(--v-border-opacity) * 0.65));
  border-bottom: 1px solid rgba(var(--v-border-color), var(--v-border-opacity));
  background: rgb(var(--v-theme-surface));
  flex-shrink: 0;
}

.channel-editor__nav :deep(.v-tab) {
  min-width: 0;
  border-radius: 0;
  min-height: 48px;
  padding-inline: 12px;
  font-size: 0.78rem;
  font-weight: 650;
  letter-spacing: 0;
  text-transform: none;
}

.channel-editor__nav :deep(.v-tab__slider) {
  height: 3px;
  border-radius: 3px 3px 0 0;
}

.channel-editor__body {
  min-height: 0;
  flex: 1 1 auto;
  font-size: .875rem;
  overflow-y: auto;
  overscroll-behavior: contain;
  padding: 0;
  scrollbar-gutter: stable;
}
.editor-content { padding: 18px 20px; }
.channel-editor__panel { min-width: 0; padding: 6px 2px 0; }
.general-panel { display: grid; gap: 12px; padding: 0; }
.staff-zalo { display: flex; align-items: center; gap: 10px; }
.staff-zalo img { flex: none; border-radius: 5px; }
.settings-section {
  min-width: 0;
  padding: 16px;
  border: 1px solid var(--cqa-line);
  border-radius: 14px;
  background: rgb(var(--v-theme-surface));
}
.settings-section__heading { margin-bottom: 14px; font-size: .9375rem; font-weight: 650; gap: 8px; }
.settings-section__heading .v-icon { color: rgb(var(--v-theme-primary)); }
.setting-toggle {
  padding: 4px 12px;
  border-radius: 10px;
  background: var(--cqa-tint);
}
.setting-toggle--soft { margin-top: 12px; padding-block: 8px; }
.setting-toggle :deep(.v-selection-control) { flex-direction: row-reverse; justify-content: space-between; }
.setting-toggle :deep(.v-label) { padding-inline: 0 8px; font-weight: 600; }
.channel-editor__body :deep(.v-label:not(.v-field-label--floating)) { font-size: .875rem; }
.channel-editor__body :deep(.v-field) { border-radius: 9px; font-size: .9375rem; }
.channel-editor__body :deep(.v-field__outline) { --v-field-border-opacity: .28; }
.channel-editor__body :deep(.v-messages__message) { line-height: 1.4; }
.channel-editor__body :deep(.v-alert) { border-radius: 10px; font-size: .875rem; }
.channel-editor__body :deep(.v-alert--variant-tonal.text-info .v-alert__content) { color: rgba(var(--v-theme-on-surface), .82); }
.channel-editor__body :deep(.bot-mode-picker) { margin-bottom: 0 !important; }
.field-pair { display: grid; align-items: start; grid-template-columns: repeat(2,minmax(0, 1fr)); column-gap: 16px; }
.channel-editor__nav :deep(.v-tab--selected) { background: rgba(var(--v-theme-primary), .05); }
.channel-editor__footer {
  z-index: 2;
  display: flex;
  align-items: center;
  flex-shrink: 0;
  justify-content: flex-end;
  padding: 9px 20px;
  border-top: 1px solid rgba(var(--v-border-color), var(--v-border-opacity));
  background: rgba(var(--v-theme-surface), 0.94);
  backdrop-filter: blur(14px);
  gap: 16px;
}

.channel-editor__messages {
  flex: 1 1 auto;
  overflow-wrap: anywhere;
  min-width: 0;
}

/* Long group names must not push the checkbox or the save error out of view. */
.channel-editor__messages :deep(.v-label) {
  font-size: .8125rem;
  line-height: 1.35;
}
.confirmation-groups {
  margin: 0 0 4px 40px;
  max-height: 7dvh;
  overflow-y: auto;
  color: var(--cqa-muted);
  font-size: .8125rem;
  line-height: 1.35;
}
.channel-editor__messages .v-alert {
  max-height: max(54px, 12dvh);
  overflow-y: auto;
  font-size: .8125rem;
  padding: 6px 10px;
}
.channel-editor__actions {
  flex: 0 0 auto;
  min-height: 46px;
  padding: 0;
  gap: 8px;
}

.channel-editor__actions :deep(.v-btn) {
  min-height: 40px;
  border-radius: 11px;
}

@media (max-width: 700px) {
  .channel-editor {
    max-height: calc(100dvh - 16px);
  }

  .channel-editor__header {
    min-height: 74px;
    padding: 12px 14px;
  }

  .channel-editor__avatar-wrap {
    width: 50px;
    height: 50px;
    border-radius: 15px;
  }

  .channel-editor__title {
    font-size: 1.05rem;
  }

  .channel-editor__nav {
    padding: 0 4px;
  }

  .channel-editor__nav :deep(.v-tab) {
    min-width: 92px;
    min-height: 48px;
    padding-inline: 10px;
    font-size: 0.72rem;
  }

  .channel-editor__nav :deep(.v-slide-group__next),
  .channel-editor__nav :deep(.v-slide-group__prev) { min-width: 36px; flex-basis: 36px; }
  .editor-content { padding: 12px; }
  .field-pair { grid-template-columns: minmax(0, 1fr); row-gap: 10px; }
  .channel-editor__messages:empty { display: none; }

  .settings-section {
    padding: 14px;
    border-radius: 14px;
  }

  .channel-editor__footer {
    align-items: stretch;
    flex-direction: column;
    padding: 10px 12px;
    gap: 8px;
  }

  .channel-editor__actions {
    justify-content: flex-end;
  }
}

@media (max-width: 360px) {
  .channel-editor__nav :deep(.v-btn__prepend) { display: none; }
}
@media (max-height: 500px) {
  .channel-editor__header { min-height: 48px; padding-block: 6px; }
  .channel-editor__avatar-wrap, .channel-editor__eyebrow { display: none; }
  .channel-editor__footer { padding-block: 4px; }
  .confirmation-groups { max-height: 1.35em; }
  .channel-editor__footer { flex-direction: row; align-items: center; }
}
@media (prefers-reduced-motion: reduce) {
  .channel-editor :deep(.v-window__container), .channel-editor :deep(.v-window-item),
  .channel-editor :deep(.v-tab__slider) { transition: none !important; }
}
@media (prefers-reduced-motion: no-preference) {
  .channel-editor__avatar-wrap {
    animation: channel-avatar-in 320ms cubic-bezier(0.2, 0.8, 0.2, 1) both;
  }
}

.channel-editor__panel[class*="-leave-active"] { pointer-events: none; }

@keyframes channel-avatar-in {
  from { opacity: 0; transform: scale(0.9) rotate(-4deg); }
  to { opacity: 1; transform: scale(1) rotate(0); }
}
</style>
