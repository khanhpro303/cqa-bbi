<template>
  <div>
    <ModuleHero scene="channels" :title="$t('channels')">
      <template v-if="authStore.canEdit('channels')" #actions>
        <v-btn color="primary" prepend-icon="mdi-plus" data-guide="channels-connect" @click="showDialog = true">
          {{ $t('connect_channel') }}
        </v-btn>
      </template>
    </ModuleHero>

    <v-alert v-if="listFailed" type="error" variant="tonal" class="mb-4">
      {{ $t('channel_list_failed') }}
      <v-btn class="channel-list-retry" size="small" variant="text" @click="loadChannels">{{ $t('retry') }}</v-btn>
    </v-alert>
    <v-progress-linear v-if="listLoading" indeterminate color="primary" :aria-label="$t('loading')" />
    <div v-if="tenantChannels.length" class="d-flex mb-3">
      <ViewModeToggle v-model="viewMode" :label="$t('channel_view_mode')" :options="viewOptions" />
    </div>
    <!-- Both views share one markup per channel, so every control and permission rule stays the same; only the layout changes. -->
    <div class="channel-view" :class="`channel-view--${viewMode}`">
      <div v-if="isList && tenantChannels.length" class="channel-columns text-caption text-medium-emphasis" aria-hidden="true">
        <span class="channel-columns__name">{{ $t('channel_name') }}</span>
        <span class="channel-columns__count">{{ $t('conversations_unit') }}</span>
        <span class="channel-columns__status">{{ $t('status') }}</span>
        <span class="channel-columns__bot">{{ $t('personal_zalo_bot_mode') }}</span>
        <span class="channel-columns__sync">{{ $t('sync_status') }}</span>
        <span class="channel-columns__actions">{{ $t('actions') }}</span>
      </div>
      <div v-for="ch in tenantChannels" :key="ch.id" class="min-w-0">
        <v-card class="channel-card" :link="false" tabindex="-1" @click="openChannelCard(ch, $event)">
          <div class="channel-head">
            <ChannelAvatar
              :channel-type="ch.channel_type"
              :channel-id="ch.id"
              :avatar-url="channelAvatarUrl(ch.id, ch.avatar_url)"
              :name="ch.name"
              size="32"
              variant="bare"
              class="channel-avatar flex-shrink-0"
            />
            <div class="channel-identity flex-grow-1 min-w-0">
              <button type="button" class="channel-name text-subtitle-1 font-weight-bold" :title="isList ? ch.name : undefined"
                :aria-label="(authStore.canEdit('channels') ? $t('edit_channel') : $t('details')) + ' · ' + ch.name"
                @click.stop="openChannelCard(ch, $event)">{{ ch.name }}</button>
              <v-chip size="x-small" :color="channelColor(ch.channel_type)" variant="tonal">
                {{ channelLabel(ch.channel_type) }}
              </v-chip>
              <div v-if="ch.channel_type === 'zalo_oa' && ch.external_id" class="text-caption text-grey mt-1" style="white-space: nowrap; overflow: hidden; text-overflow: ellipsis;">
                OA: {{ ch.external_id }}
              </div>
              <div v-else-if="ch.channel_type === 'personal_zalo_import' && ch.external_id" class="text-caption text-grey mt-1" style="white-space: nowrap; overflow: hidden; text-overflow: ellipsis;">
                Account: {{ ch.external_id }}
              </div>
            </div>
            <div class="channel-summary">
              <div v-ascii-reveal class="channel-count">
                <div class="text-h6 font-weight-bold" data-ascii-value>{{ ch.conversation_count || 0 }}</div>
                <div class="channel-count__unit text-caption text-grey">{{ $t('conversations_unit') }}</div>
              </div>
              <v-btn class="channel-details" size="small" color="primary" variant="text" append-icon="mdi-arrow-right"
                :title="isList ? $t('details') : undefined"
                @click.stop="router.push(`/${tenantId}/channels/${ch.id}`)">
                {{ $t('details') }}
              </v-btn>
            </div>
          </div>

          <div class="channel-field channel-active">
            <span class="channel-label text-caption text-grey">{{ $t('status') }}</span>
            <div class="d-flex align-center ga-3">
              <span class="d-inline-flex" @click.stop>
                <v-switch
                  :aria-label="$t('status') + ' · ' + ch.name"
                  :model-value="ch.is_active"
                  hide-details
                  density="compact"
                  color="success"
                  :disabled="!authStore.canEdit('channels')"
                  @update:model-value="toggleActive(ch)"
                />
              </span>
              <span class="channel-status text-caption font-weight-medium" :class="ch.is_active ? 'text-success' : 'text-grey'">
                {{ ch.is_active ? $t('active') : $t('inactive') }}
              </span>
            </div>
          </div>

          <div v-if="staffZalo[ch.id]" class="channel-bot d-flex align-center ga-2" data-testid="channel-staff-zalo">
            <img :src="ZALO_LOGO_URL" alt="" width="16" height="16" />
            <span class="text-caption font-weight-medium">{{ zaloAccountLabel('staff', staffZalo[ch.id]!.owner, $t) }}</span>
          </div>
          <div v-else-if="ch.supports_auto_reply || personalZaloBots[ch.id]" class="channel-bot" :class="{ 'channel-bot--internbot': personalZaloBots[ch.id]?.chatbot_mode === 'internbot' }">
            <div class="d-flex align-center bot-mode-row" :class="{ 'bot-mode-row--personal': personalZaloBots[ch.id] }">
              <div class="d-flex align-center bot-mode-row__label">
                <span class="channel-label text-caption text-grey text-no-wrap">{{ $t(ch.channel_type === 'zalo_oa' || personalZaloBots[ch.id] ? 'personal_zalo_bot_mode' : 'chatbot_channel_autoreply_short') }}</span>
                <div v-if="personalZaloBots[ch.id]" class="flex-shrink-0">
                  <PersonalZaloBotModePicker
                    v-if="canToggleAutoReply(ch)"
                    @click.stop
                    compact
                    :model-value="personalZaloBots[ch.id]!.chatbot_mode"
                    :disabled="savingBotSettingsIds.has(ch.id)"
                    :aria-busy="savingBotSettingsIds.has(ch.id)"
                    @update:model-value="mode => changeChannelBotMode(ch, mode)"
                  />
                  <v-chip v-else size="x-small" variant="tonal" color="primary">
                    {{ personalZaloBots[ch.id]?.chatbot_mode === 'internbot' ? 'Internbot' : 'Chatbot' }}
                  </v-chip>
                </div>
              </div>
              <div class="channel-bot__controls d-flex align-center" :class="personalZaloBots[ch.id] ? 'bot-mode-row__status' : 'ga-3'">
                <template v-if="personalZaloBots[ch.id]?.chatbot_mode === 'internbot'">
                  <span v-if="!personalZaloBots[ch.id]?.supervisor_group_id" class="text-caption text-medium-emphasis text-no-wrap">
                    {{ $t('personal_zalo_internbot_no_group_selected') }}
                  </span>
                  <span v-else-if="chatbotStatusLoaded" class="text-caption font-weight-medium text-no-wrap" :class="ch.is_active && chatbotActive && personalZaloBots[ch.id]?.internbot_enabled ? 'text-success' : 'text-grey'">
                    {{ $t(ch.is_active && chatbotActive && personalZaloBots[ch.id]?.internbot_enabled ? 'chatbot_status_on' : 'chatbot_status_off') }}
                  </span>
                  <span v-else-if="chatbotStatusError" class="d-inline-flex" @click.stop>
                    <v-btn icon="mdi-refresh" size="x-small" variant="text" color="warning" :aria-label="$t('refresh')" :loading="chatbotStatusLoading" @click="fetchChatbotStatus" />
                  </span>
                  <span v-else class="text-caption text-grey text-no-wrap">{{ $t('loading') }}</span>
                </template>
                <template v-else-if="ch.supports_auto_reply && chatbotStatusLoaded">
                  <span class="d-inline-flex" @click.stop>
                    <v-switch
                      :aria-label="$t('chatbot_channel_autoreply_short') + ' · ' + ch.name"
                      :model-value="ch.auto_reply_enabled && chatbotActive"
                      hide-details
                      density="compact"
                      color="success"
                      :loading="savingBotSettingsIds.has(ch.id)"
                      :disabled="!canToggleAutoReply(ch) || !ch.is_active || !chatbotActive || savingBotSettingsIds.has(ch.id)"
                      @update:model-value="(v: any) => toggleAutoReply(ch, !!v)"
                    />
                  </span>
                  <span class="channel-bot__state text-caption font-weight-medium text-no-wrap" :class="(ch.auto_reply_enabled && chatbotActive) ? 'text-success' : 'text-grey'">
                    {{ (ch.auto_reply_enabled && chatbotActive) ? $t('chatbot_status_on') : $t('chatbot_status_off') }}
                  </span>
                  <span v-if="chatbotStatusError" class="d-inline-flex" @click.stop>
                    <v-btn icon="mdi-refresh" size="x-small" variant="text" color="warning" :aria-label="$t('refresh')" :title="$t('refresh')" :loading="chatbotStatusLoading" @click="fetchChatbotStatus" />
                  </span>
                </template>
                <span v-else-if="ch.supports_auto_reply && chatbotStatusError" class="d-inline-flex" @click.stop>
                  <v-btn icon="mdi-refresh" size="x-small" variant="text" color="warning" :aria-label="$t('refresh')" :title="$t('refresh')" :loading="chatbotStatusLoading" @click="fetchChatbotStatus" />
                </span>
                <template v-else-if="ch.supports_auto_reply">
                  <v-progress-circular indeterminate size="20" width="2" color="grey" class="mx-3" />
                  <span class="text-caption text-grey text-no-wrap">{{ $t('loading') }}</span>
                </template>
              </div>
            </div>
            <div v-if="chatbotStatusLoaded && !chatbotActive" class="channel-bot__hint mt-n1" data-testid="agents-off-hint">
              <span class="text-caption text-grey">{{ $t('chatbot_master_off_hint') }}</span>
            </div>
          </div>

          <div class="channel-sync">
            <div class="channel-field">
              <span class="channel-label text-caption text-grey">{{ $t('sync_status') }}</span>
              <v-chip size="x-small" :color="syncColor(ch.last_sync_status)" variant="tonal">
                {{ ch.last_sync_status === 'success' ? $t('sync_success') : ch.last_sync_status === 'error' ? $t('sync_error') : ch.last_sync_status || '—' }}
              </v-chip>
            </div>
            <div class="channel-field">
              <span class="channel-label text-caption text-grey">{{ $t('last_sync') }}</span>
              <span class="channel-synced-at text-body-2">{{ ch.last_sync_at ? new Date(ch.last_sync_at).toLocaleString() : '—' }}</span>
            </div>
          </div>

          <v-divider v-if="!isList" class="mb-3 mt-auto" />
          <div class="channel-actions">
            <span v-if="authStore.canEdit('channels')" class="d-inline-flex" @click.stop>
              <v-btn size="small" variant="tonal" color="primary" prepend-icon="mdi-sync" :title="isList ? $t('sync_now') : undefined" :loading="syncing.has(ch.id)" :disabled="!ch.is_active || syncing.has(ch.id)" @click="syncNow(ch)">
                {{ $t('sync_now') }}
              </v-btn>
            </span>
            <span v-if="authStore.canEdit('channels') && ch.channel_type !== 'personal_zalo_import' && !pancakePagePrefix(ch.channel_type) && ch.last_sync_status === 'error'" class="d-inline-flex" @click.stop>
              <v-btn size="small" variant="tonal" color="warning" prepend-icon="mdi-link-variant" :title="isList ? $t('reauth') : undefined" :loading="reauthing === ch.id" :disabled="!ch.is_active" @click="reauthChannel(ch.id)">
                {{ $t('reauth') }}
              </v-btn>
            </span>
            <span class="d-inline-flex" @click.stop>
              <v-btn size="small" variant="text" color="primary" :prepend-icon="isList ? 'mdi-connection' : undefined" :title="isList ? $t('test_connection') : undefined" :disabled="!ch.is_active" @click="testConn(ch.id)">
                {{ $t('test_connection') }}
              </v-btn>
            </span>
            <v-spacer v-if="!isList" />
            <v-btn
              v-if="authStore.canEdit('channels')"
              icon="mdi-cog"
              size="small"
              variant="text"
              color="primary"
              :aria-label="$t('edit_channel')"
              :title="$t('edit_channel')"
              @click.stop="openChannelEditor(ch, $event)"
            />
            <!-- Destructive action lives in its own menu, away from the settings button -->
            <v-menu v-if="canDeleteChannel" location="bottom end">
              <template #activator="{ props: menuProps }">
                <v-btn v-bind="menuProps" @click.stop icon="mdi-dots-vertical" size="small" variant="text" :aria-label="$t('more_actions')" />
              </template>
              <v-list density="compact">
                <v-list-item prepend-icon="mdi-delete-outline" base-color="error" :title="$t('delete_channel')" @click="remove(ch.id)" />
              </v-list>
            </v-menu>
          </div>
        </v-card>
      </div>
    </div>

    <div v-if="!listLoading && !listFailed && !tenantChannels.length" class="text-center mt-12 pa-8">
      <v-icon size="64" color="grey-lighten-1" class="mb-4">mdi-chat-plus</v-icon>
      <div class="text-h6 text-grey-darken-1 mb-2">{{ $t('no_chat_channels') }}</div>
      <div class="text-body-2 text-grey mb-4" style="max-width: 500px; margin: 0 auto;">
        {{ $t('connect_channel_guide') }}
      </div>
      <v-btn v-if="authStore.canEdit('channels')" color="primary" prepend-icon="mdi-plus" @click="showDialog = true">{{ $t('connect_channel_short') }}</v-btn>
    </div>

    <!-- Connect Channel Dialog -->
    <v-dialog v-model="showDialog" max-width="560">
      <v-card>
        <v-card-title class="px-6 pt-6 pb-2">{{ $t('connect_channel') }}</v-card-title>
        <v-card-text class="px-6 py-2">
          <ChannelSelect
            v-model="newChannel.channel_type"
            :label="$t('channel_type')"
            :items="[
              { title: $t('channel_zalo'), value: 'zalo_oa', channel_type: 'zalo_oa' },
              { title: $t('channel_facebook'), value: 'facebook', channel_type: 'facebook' },
              { title: $t('channel_personal_zalo'), value: 'personal_zalo_import', channel_type: 'personal_zalo_import' },
              ...PANCAKE_TYPES.map(type => ({ title: channelLabel(type), value: type, channel_type: type })),
            ]"
            class="mb-3"
          />
          <v-text-field v-if="newChannel.channel_type !== 'facebook' || facebookManualMode" v-model="newChannel.name" :label="$t('channel_name')" class="mb-3" />

          <!-- Zalo OA -->
          <template v-if="newChannel.channel_type === 'zalo_oa'">
            <v-btn variant="tonal" color="info" prepend-icon="mdi-book-open-variant" href="https://khanhpro303.github.io/cqa-bbi/usage/channels.html#zalo-oa" target="_blank" class="mb-3">
              {{ $t('zalo_app_id_guide') }}
            </v-btn>
            <v-text-field v-model="newChannel.creds.app_id" :label="$t('zalo_app_id')" density="compact" class="mb-2" :hint="$t('zalo_app_id_hint')" persistent-hint />
            <v-text-field v-model="newChannel.creds.app_secret" :label="$t('zalo_app_secret')" type="password" density="compact" class="mb-2" />
            <div class="text-caption text-grey-darken-1 mb-2">
              <v-icon size="14" class="mr-1">mdi-information-outline</v-icon>
              {{ $t('zalo_oa_selection_note') }}
            </div>
          </template>

          <!-- Facebook -->
          <template v-else-if="newChannel.channel_type === 'facebook'">
            <FacebookPageConnect
              :tenant-id="tenantId"
              :can-edit="authStore.canEdit('channels')"
              :sync-interval-options="syncIntervalOptions"
              @connected="handleFacebookConnected"
            />
            <v-btn variant="tonal" color="info" prepend-icon="mdi-book-open-variant" href="https://khanhpro303.github.io/cqa-bbi/usage/facebook.html" target="_blank" class="mb-3">
              {{ $t('fb_guide') }}
            </v-btn>
            <v-btn
              block
              variant="text"
              color="grey-darken-1"
              :prepend-icon="facebookManualMode ? 'mdi-chevron-up' : 'mdi-chevron-down'"
              class="mb-2"
              @click="facebookManualMode = !facebookManualMode"
            >
              {{ $t('facebook_page_manual_toggle') }}
            </v-btn>
            <template v-if="facebookManualMode">
              <v-alert type="info" variant="tonal" density="compact" class="mb-3">
                {{ $t('facebook_page_manual_hint') }}
              </v-alert>
              <v-text-field v-model="newChannel.creds.page_id" :label="$t('fb_page_id')" density="compact" class="mb-2" :hint="$t('facebook_page_id_hint')" persistent-hint />
              <v-text-field v-model="newChannel.creds.access_token" :label="$t('fb_access_token')" type="password" density="compact" class="mb-2" :hint="$t('facebook_page_token_hint')" persistent-hint />
            </template>
          </template>
          <!-- Instagram, Shopee: through the company's Pancake account -->
          <template v-else-if="pagePrefix">
            <v-alert type="info" variant="tonal" density="compact" class="mb-3">
              {{ $t('pancake_channel_note', { app: channelLabel(newChannel.channel_type) }) }}
              <a href="https://khanhpro303.github.io/cqa-bbi/usage/channels.html#pancake" target="_blank" rel="noopener">{{ $t('pancake_channel_guide') }}</a>
            </v-alert>
            <v-text-field v-model="newChannel.creds.page_id" :label="$t('pancake_page_id')" :placeholder="pagePrefix + '…'" persistent-placeholder density="compact" class="mb-2" :hint="$t('pancake_page_id_hint', { prefix: pagePrefix })" persistent-hint />
            <v-text-field v-model="newChannel.creds.page_access_token" :label="$t('pancake_page_token')" type="password" autocomplete="off" density="compact" class="mb-2" :hint="$t('pancake_page_token_hint')" persistent-hint />
          </template>
          <template v-else>
            <v-alert type="info" variant="tonal" class="mb-3">
              {{ $t('personal_zalo_note') }}
            </v-alert>
            <PersonalZaloBotModePicker v-model="newChannel.chatbot_mode" :disabled="!canCreateInternbot || creating" />
            <v-select
              v-model="newChannel.sync_scope"
              :items="[
                { title: $t('sync_scope_all'), value: 'all' },
                { title: $t('sync_scope_direct'), value: 'direct' },
                { title: $t('sync_scope_group'), value: 'group' },
              ]"
              :label="$t('sync_scope')"
              density="compact"
              class="mb-3"
              :hint="$t('sync_scope_hint')"
              persistent-hint
            />
          </template>

          <!-- Sync settings -->
          <template v-if="newChannel.channel_type !== 'facebook' || facebookManualMode">
            <v-divider class="my-3" />
            <v-select
              v-model="newChannel.sync_interval"
              :items="syncIntervalOptions"
              :label="$t('sync_interval')"
              density="compact"
              class="mb-3"
              :hint="$t(newChannel.channel_type === 'personal_zalo_import' ? 'personal_zalo_sync_interval_hint' : 'sync_interval_hint')"
              persistent-hint
            />
            <v-alert v-if="newChannel.channel_type !== 'personal_zalo_import' && newChannel.sync_interval <= 5" type="warning" variant="tonal" density="compact" class="mb-3">
              {{ $t('sync_interval_warning') }}
            </v-alert>
            <v-switch
              v-if="newChannel.channel_type === 'personal_zalo_import'"
              v-model="newChannel.personal_sync_files"
              :label="$t('sync_files')"
              :hint="$t('personal_zalo_sync_files_hint')"
              persistent-hint
              density="compact"
              color="primary"
            />
            <v-switch
              v-else
              v-model="newChannel.sync_files"
              :label="$t('sync_files')"
              :hint="$t('sync_files_hint')"
              persistent-hint
              density="compact"
              color="primary"
            />
          </template>
        </v-card-text>

        <v-card-actions class="px-6 pb-6 pt-2">
          <v-spacer />
          <v-btn variant="text" @click="showDialog = false">{{ $t('cancel') }}</v-btn>
          <v-btn
            v-if="newChannel.channel_type === 'zalo_oa'"
            color="blue"
            :loading="creating"
            :disabled="!newChannel.name || !newChannel.creds.app_id || !newChannel.creds.app_secret"
            @click="createAndAuthZalo"
          >
            {{ $t('zalo_authorize') }}
          </v-btn>
          <v-btn
            v-else-if="newChannel.channel_type === 'personal_zalo_import'"
            color="teal"
            :loading="creating"
            :disabled="!newChannel.name"
            @click="createPersonalZalo"
          >
            {{ $t('create_personal_zalo') }}
          </v-btn>
          <v-btn
            v-else-if="pagePrefix"
            color="primary"
            :loading="creating"
            :disabled="!newChannel.name || !newChannel.creds.page_id || !newChannel.creds.page_access_token"
            @click="createPancake"
          >
            {{ $t('create') }}
          </v-btn>
          <v-btn
            v-else-if="facebookManualMode"
            color="indigo"
            :loading="creating"
            :disabled="!newChannel.name || !newChannel.creds.page_id || !newChannel.creds.access_token"
            @click="createFacebook"
          >
            {{ $t('create') }}
          </v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>

    <ChannelEditDialog
      v-if="editingChannel && editingChannel.tenant_id === tenantId && authStore.canEdit('channels')"
      v-model="editDialog"
      :tenant-id="tenantId"
      :channel="editingChannel"
      :avatar-url="channelAvatarUrl(editingChannel.id, editingChannel.avatar_url)"
      :activator="editActivator"
      @saved="refreshEditedChannels"
    />

    <!-- Snackbar -->
    <v-snackbar v-model="snackbar" :color="snackColor" timeout="3000">{{ snackText }}</v-snackbar>
  </div>
</template>

<script setup lang="ts">
import { ref, computed, reactive, shallowRef, onMounted, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { isAxiosError } from 'axios'
import { useChannelStore, type Channel } from '../stores/channels'
import { useChatbotStore } from '../stores/chatbot'
import { hasTenantPermission, useAuthStore } from '../stores/auth'
import api from '../api'
import FacebookPageConnect from '../components/channels/FacebookPageConnect.vue'
import ChannelEditDialog from '../components/channels/ChannelEditDialog.vue'
import ChannelAvatar from '../components/channels/ChannelAvatar.vue'
import ViewModeToggle from '../components/ViewModeToggle.vue'
import ChannelSelect from '../components/channels/ChannelSelect.vue'
import PersonalZaloBotModePicker from '../components/channels/PersonalZaloBotModePicker.vue'
import { readPersonalZaloBotSettings, type PersonalZaloBotMode } from '../components/channels/personalZaloBotSettings'
import { useChannelAvatarRefresh } from '../composables/useChannelAvatarRefresh'
import { PANCAKE_ERRORS, PANCAKE_TYPES, ZALO_LOGO_URL, channelTypeBareColor, channelTypeLabel, pancakePagePrefix, readStaffZalo, zaloAccountLabel } from '../utils/channel'
import { readLocalStorage, writeLocalStorage } from '../utils/storage'
import ModuleHero from '../components/module-hero/ModuleHero.vue'
import { vAsciiReveal } from '../utils/asciiReveal'

const route = useRoute()
const router = useRouter()
const { t } = useI18n()
const channelStore = useChannelStore()
const chatbotStore = useChatbotStore()
const authStore = useAuthStore()
const tenantId = computed(() => route.params.tenantId as string)
const tenantChannels = computed(() => channelStore.channels.filter(ch => ch.tenant_id === tenantId.value))
const canDeleteChannel = computed(() => hasTenantPermission(authStore.tenantPerms, 'channels', 'd'))
const listLoading = ref(true)
const listFailed = ref(false)
const refreshChannelAvatars = computed(() =>
  authStore.canView('channels') &&
  tenantChannels.value.some(channel => channel.channel_type === 'personal_zalo_import'),
)
const channelAvatarUrl = useChannelAvatarRefresh(tenantId, refreshChannelAvatars)

const viewStorageKey = 'cqa_channels_view'
type ChannelView = 'card' | 'list'
const viewMode = ref<ChannelView>(readLocalStorage(viewStorageKey) === 'list' ? 'list' : 'card')
watch(viewMode, mode => writeLocalStorage(viewStorageKey, mode))
const viewOptions = computed(() => [
  { value: 'list' as const, icon: 'mdi-format-list-bulleted', label: t('channel_view_list') },
  { value: 'card' as const, icon: 'mdi-view-grid-outline', label: t('channel_view_cards') },
])
const isList = computed(() => viewMode.value === 'list')

const showDialog = ref(false)
const editDialog = ref(false)
const editingChannel = shallowRef<Channel>()
const editActivator = shallowRef<HTMLElement>()
const facebookManualMode = ref(false)
const creating = ref(false)
const syncing = reactive(new Set<string>())
const reauthing = ref('')
const snackbar = ref(false)
const snackText = ref('')
const snackColor = ref('success')

// Per-channel auto-reply is capability-driven by the backend; the tenant master
// switch (AI Agents, stores/chatbot) gates every supported channel.
const savingBotSettingsIds = reactive(new Set<string>())
const chatbotActive = computed(() => chatbotStore.isActive(tenantId.value))
const chatbotStatusLoaded = computed(() => chatbotStore.isLoaded(tenantId.value))
const chatbotStatusLoading = computed(() => chatbotStore.isLoading(tenantId.value))
const chatbotStatusError = computed(() => chatbotStore.hasError(tenantId.value))
const canCreateInternbot = computed(() => ['owner', 'admin'].includes(authStore.tenantPerms?.role ?? ''))
const personalZaloBots = computed(() => Object.fromEntries(tenantChannels.value
  .filter(channel => channel.channel_type === 'personal_zalo_import')
  .map(channel => [channel.id, readPersonalZaloBotSettings(channel.metadata)])))

/** The channels whose Zalo is a staff member's own: no bot runs on them. */
const staffZalo = computed(() => Object.fromEntries(tenantChannels.value.flatMap(channel => {
  const staff = readStaffZalo(channel)
  return staff ? [[channel.id, staff]] : []
})))

function canToggleAutoReply(ch: any) {
  if (!authStore.canEdit('channels')) return false
  if (ch.channel_type !== 'personal_zalo_import') return true
  const role = authStore.tenantPerms?.role
  return role === 'owner' || role === 'admin'
}

function fetchChatbotStatus() {
  return chatbotStore.fetchStatus(tenantId.value)
}

async function changeChannelBotMode(channel: Channel, mode: PersonalZaloBotMode) {
  const settings = personalZaloBots.value[channel.id]
  if (!settings || settings.chatbot_mode === mode || !canToggleAutoReply(channel) ||
      savingBotSettingsIds.has(channel.id)) return

  savingBotSettingsIds.add(channel.id)
  try {
    await channelStore.updateChannel(tenantId.value, channel.id, {
      metadata: JSON.stringify({ chatbot_mode: mode, internbot_enabled: false }),
      auto_reply_enabled: false,
    })
    showSnack(t('personal_zalo_bot_mode_updated', { mode: mode === 'internbot' ? 'Internbot' : 'Chatbot' }), 'success')
    refreshEditedChannels()
  } catch (error: unknown) {
    const code = isAxiosError<{ error?: string }>(error) ? error.response?.data?.error : undefined
    showSnack(t(code === 'personal_zalo_roster_conflict' ? 'personal_zalo_roster_conflict' : 'personal_zalo_bot_mode_update_failed'), 'error')
  } finally {
    savingBotSettingsIds.delete(channel.id)
  }
}

async function toggleAutoReply(ch: any, val: boolean) {
  if (savingBotSettingsIds.has(ch.id)) return
  savingBotSettingsIds.add(ch.id)
  try {
    await channelStore.updateChannel(tenantId.value, ch.id, { auto_reply_enabled: val })
    showSnack(val ? t('chatbot_status_on') : t('chatbot_status_off'), 'success')
    await channelStore.fetchChannels(tenantId.value)
  } catch (e: any) {
    const code = e?.response?.data?.error
    if (code === 'ai_agents_off') void fetchChatbotStatus()
    const message = code === 'ai_agents_off'
      ? t('ag_off_error')
      : code === 'personal_zalo_roster_unavailable'
      ? t('personal_zalo_roster_unavailable')
      : code === 'personal_zalo_roster_conflict'
        ? t('personal_zalo_roster_conflict')
        : code || t('error')
    showSnack(message, 'error')
  } finally {
    savingBotSettingsIds.delete(ch.id)
  }
}

const newChannel = reactive({
  channel_type: 'zalo_oa',
  name: '',
  creds: {} as Record<string, string>,
  sync_files: false,
  personal_sync_files: false,
  sync_interval: 15,
  sync_scope: 'all',
  chatbot_mode: 'chatbot' as PersonalZaloBotMode,
})

const pagePrefix = computed(() => pancakePagePrefix(newChannel.channel_type))
// A key typed for one kind of channel is not for another.
watch(() => newChannel.channel_type, () => { newChannel.creds = {} })

watch(showDialog, (open) => {
  if (open) newChannel.personal_sync_files = false
})

async function loadChannels() {
  listLoading.value = true
  listFailed.value = false
  try {
    await channelStore.fetchChannels(tenantId.value)
  } catch {
    listFailed.value = true
  } finally {
    listLoading.value = false
  }
}

onMounted(() => {
  void loadChannels()
  fetchChatbotStatus()

  // Check if returning from OAuth callback
  const params = new URLSearchParams(window.location.search)
  if (params.get('zalo_auth') === 'success') {
    showSnack(t('zalo_auth_success'), 'success')
    window.history.replaceState({}, '', window.location.pathname)
  } else if (params.get('zalo_auth') === 'error') {
    showSnack(params.get('message') || t('zalo_auth_failed'), 'error')
    window.history.replaceState({}, '', window.location.pathname)
  }

  if (params.has('facebook_connect') || params.has('facebook_connect_error')) {
    newChannel.channel_type = 'facebook'
    facebookManualMode.value = false
    showDialog.value = true
  }
})

async function handleFacebookConnected(channel: Record<string, any>) {
  showDialog.value = false
  showSnack(t('facebook_page_connect_success'), 'success')
  await channelStore.fetchChannels(tenantId.value)
  if (channel?.id) {
    await router.push(`/${tenantId.value}/channels/${channel.id}`)
  }
}

async function createAndAuthZalo() {
  creating.value = true
  try {
    // Step 1: Create channel with app_id + app_secret (no tokens yet)
    const created = await channelStore.createChannel(tenantId.value, {
      channel_type: newChannel.channel_type,
      name: newChannel.name,
      credentials: {
        app_id: newChannel.creds.app_id,
        app_secret: newChannel.creds.app_secret,
      },
      metadata: JSON.stringify({ sync_files: newChannel.sync_files, sync_interval: newChannel.sync_interval }),
    })
    showDialog.value = false

    // Step 2: Use backend reauth API to get signed OAuth URL (with HMAC state)
    const channelId = created?.id || created?.data?.id
    if (channelId && newChannel.channel_type === 'zalo_oa') {
      try {
        const { data: reauthData } = await api.post(`/tenants/${tenantId.value}/channels/${channelId}/reauth`)
        const redirectUrl = reauthData?.redirect_url
        if (redirectUrl) {
          window.location.href = redirectUrl
          return
        }
      } catch {
        // Fallback: redirect to channel detail
        router.push(`/${tenantId.value}/channels/${channelId}`)
        return
      }
    }
    showSnack(t('success'), 'success')
    channelStore.fetchChannels(tenantId.value)
    if (channelId) {
      router.push(`/${tenantId.value}/channels/${channelId}`)
    }

    newChannel.name = ''
    newChannel.creds = {}
  } catch {
    showSnack(t('error'), 'error')
  } finally {
    creating.value = false
  }
}

async function createFacebook() {
  creating.value = true
  try {
    await channelStore.createChannel(tenantId.value, {
      channel_type: newChannel.channel_type,
      name: newChannel.name,
      credentials: {
        page_id: newChannel.creds.page_id,
        access_token: newChannel.creds.access_token,
      },
      metadata: JSON.stringify({ sync_files: newChannel.sync_files, sync_interval: newChannel.sync_interval }),
    })
    showDialog.value = false
    newChannel.name = ''
    newChannel.creds = {}
    showSnack(t('success'), 'success')
    await channelStore.fetchChannels(tenantId.value)
  } catch {
    showSnack(t('error'), 'error')
  } finally {
    creating.value = false
  }
}

async function createPancake() {
  creating.value = true
  try {
    await channelStore.createChannel(tenantId.value, {
      channel_type: newChannel.channel_type,
      name: newChannel.name,
      credentials: { page_id: newChannel.creds.page_id, page_access_token: newChannel.creds.page_access_token },
      metadata: JSON.stringify({ sync_files: newChannel.sync_files, sync_interval: newChannel.sync_interval }),
    })
    showDialog.value = false
    newChannel.name = ''
    newChannel.creds = {}
    showSnack(t('pancake_channel_created'), 'success')
    await channelStore.fetchChannels(tenantId.value)
  } catch (error: unknown) {
    const code = isAxiosError<{ error?: string }>(error) ? error.response?.data?.error : ''
    showSnack(t(PANCAKE_ERRORS[code || ''] || 'error', { prefix: pagePrefix.value }), 'error')
  } finally {
    creating.value = false
  }
}

async function createPersonalZalo() {
  creating.value = true
  try {
    const created = await channelStore.createChannel(tenantId.value, {
      channel_type: 'personal_zalo_import',
      name: newChannel.name,
      credentials: {},
      metadata: JSON.stringify({
        sync_scope: newChannel.sync_scope,
        sync_interval: newChannel.sync_interval,
        sync_files: newChannel.personal_sync_files,
        ...(canCreateInternbot.value && newChannel.chatbot_mode === 'internbot' && { chatbot_mode: 'internbot' }),
      }),
    })
    showDialog.value = false
    newChannel.name = ''
    newChannel.creds = {}
    newChannel.chatbot_mode = 'chatbot'
    showSnack(t('personal_zalo_created'), 'success')
    await channelStore.fetchChannels(tenantId.value)
    const channelId = created?.id || created?.data?.id
    if (channelId) {
      router.push(`/${tenantId.value}/channels/${channelId}`)
    }
  } catch {
    showSnack(t('error'), 'error')
  } finally {
    creating.value = false
  }
}


async function toggleActive(ch: any) {
  try {
    const payload = {
      is_active: !ch.is_active
    }
    await channelStore.updateChannel(tenantId.value, ch.id, payload)
    const paused = ch.channel_type === 'personal_zalo_import' ? 'channel_paused_personal_zalo' : 'channel_paused'
    showSnack(t(payload.is_active ? 'channel_activated' : paused), 'success')
    await channelStore.fetchChannels(tenantId.value)
  } catch {
    showSnack(t('error'), 'error')
  }
}

async function syncNow(channel: Channel) {
  if (syncing.has(channel.id)) return
  syncing.add(channel.id)
  try {
    if (channel.channel_type === 'personal_zalo_import') {
      await channelStore.syncPersonalZaloGateway(tenantId.value, channel.id)
      showSnack(t('personal_zalo_sync_started'), 'success')
    } else {
      const data = await channelStore.syncChannel(tenantId.value, channel.id)
      const message = data?.conversations_synced != null
        ? `${t('sync_now')}: ${data.conversations_synced} conversations, ${data.messages_synced} messages`
        : t('success')
      showSnack(message, 'success')
    }
    await channelStore.fetchChannels(tenantId.value)
  } catch (error: unknown) {
    const response = isAxiosError<{ error?: string; message?: string }>(error) ? error.response?.data : undefined
    const message = gatewayAccountNeedsConnection(response?.error) ? t('personal_zalo_connection_required')
      : response?.message || response?.error || t(channel.channel_type === 'personal_zalo_import' ? 'personal_zalo_sync_failed' : 'error')
    showSnack(message, 'error')
  } finally {
    syncing.delete(channel.id)
  }
}

async function reauthChannel(channelId: string) {
  reauthing.value = channelId
  try {
    const { data } = await api.post(`/tenants/${tenantId.value}/channels/${channelId}/reauth`)
    if (data.redirect_url) {
      window.location.href = data.redirect_url
    }
  } catch (e: any) {
    showSnack(e?.response?.data?.error || t('reauth_error'), 'error')
  } finally {
    reauthing.value = ''
  }
}

async function testConn(channelId: string) {
  try {
    await channelStore.testConnection(tenantId.value, channelId)
    showSnack(t('connection_ok'), 'success')
  } catch (error: unknown) {
    const response = isAxiosError<{ error?: string }>(error) ? error.response?.data : undefined
    const message = gatewayAccountNeedsConnection(response?.error) ? t('personal_zalo_connection_required')
      : response?.error || t('connection_failed')
    showSnack(message, 'error')
  }
}

function gatewayAccountNeedsConnection(error: string | undefined) {
  return error === 'gateway_account_not_found' || error === 'gateway_account_not_connected' || error === 'channel_account_mismatch'
}

async function remove(channelId: string) {
  if (!canDeleteChannel.value || !confirm(t('delete_channel_confirm'))) return
  try {
    await channelStore.deleteChannel(tenantId.value, channelId)
  } catch (err: any) {
    showSnack(err.response?.data?.message || err.response?.data?.error || t('delete_failed'), 'error')
  }
}

function syncColor(status: string) {
  if (status === 'success') return 'success'
  if (status === 'error') return 'error'
  return 'grey'
}

function showSnack(text: string, color: string) {
  snackText.value = text
  snackColor.value = color
  snackbar.value = true
}

function channelColor(channelType: string) {
  if (channelType === 'zalo_oa') return 'blue'
  return channelTypeBareColor(channelType)
}

function channelLabel(channelType: string) {
  return channelTypeLabel(channelType, t)
}


function openChannelCard(channel: Channel, event: MouseEvent) {
  if (channel.tenant_id !== tenantId.value) return
  if (authStore.canEdit('channels')) openChannelEditor(channel, event)
  else void router.push(`/${tenantId.value}/channels/${channel.id}`)
}

function openChannelEditor(channel: Channel, event: MouseEvent) {
  if (channel.tenant_id !== tenantId.value || !authStore.canEdit('channels')) return
  editingChannel.value = channel
  editActivator.value = event.currentTarget as HTMLElement
  editDialog.value = true

  // The list's gateway lookup can time out. Recover just this photo without delaying the dialog.
  if (channel.channel_type === 'personal_zalo_import' && !channelAvatarUrl(channel.id, channel.avatar_url)) {
    void channelStore.fetchPersonalZaloGatewayState(tenantId.value, channel.id).then(({ account }) => {
      if (editingChannel.value !== channel || tenantId.value !== channel.tenant_id) return
      if (account?.avatar_url && !channel.avatar_url) channel.avatar_url = account.avatar_url
    }).catch(() => { /* Keep the channel icon until the next list refresh. */ })
  }
}

function refreshEditedChannels() {
  void channelStore.fetchChannels(tenantId.value).catch(() => showSnack(t('error'), 'error'))
}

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
</script>

<style scoped>
.channel-view { container: channel-view / inline-size; }
.channel-view--card {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(min(100%, 340px), 1fr));
  gap: 16px;
}
.channel-view--card .channel-card {
  display: flex;
  flex-direction: column;
  height: 100%;
  padding: 16px;
}
.channel-head { display: flex; align-items: center; margin-bottom: 12px; }
.channel-avatar { margin-inline-end: 12px; }
.channel-summary { text-align: end; }
.channel-field {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin-bottom: 8px;
}
.channel-bot { margin-bottom: 8px; }
.channel-sync { margin-bottom: 12px; }
.channel-sync > :last-child { margin-bottom: 0; }
.channel-card { cursor: pointer; }
.channel-card:hover, .channel-card:focus-within { box-shadow: var(--cqa-shadow-float) !important; }
.channel-name {
  display: block;
  color: inherit;
  text-align: start;
  overflow-wrap: anywhere;
  border: 0;
  background: transparent;
  cursor: pointer;
}
.channel-name:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); }
.channel-details { padding-inline: 4px; margin-top: 4px; }
.channel-actions { display: flex; align-items: center; flex-wrap: wrap; gap: 4px 8px; }
.channel-actions > span { cursor: default; }
.channel-actions :deep(.v-btn) { padding-inline: 8px; }
.channel-actions :deep(.v-btn--icon) { padding-inline: 0; }

.bot-mode-row {
  justify-content: space-between;
  gap: 8px;
}
.channel-bot__controls { margin-inline-start: auto; }
.channel-bot__hint { text-align: end; }

.bot-mode-row--personal {
  flex-wrap: wrap;
  row-gap: 4px;
  column-gap: 6px;
}

.bot-mode-row__label {
  gap: 6px;
  min-width: 0;
  flex-wrap: wrap;
}

.bot-mode-row__status {
  gap: 6px;
  flex-shrink: 0;
}

/* List view: one row per channel. It adapts to the space the page has, not to the window. */
.channel-view--list { display: flex; flex-direction: column; gap: 8px; }
.channel-view--list .channel-card,
.channel-columns {
  display: grid;
  align-items: center;
  column-gap: 12px;
  padding: 12px 16px;
}
.channel-view--list .channel-card {
  --action-size: 36px;
  --action-gap: 8px;
  grid-template: "avatar name status" "bot bot bot" "sync sync sync" "count count count" "actions actions actions" / 32px minmax(0, 1fr) 52px;
  row-gap: 8px;
}
.channel-columns { display: none; }
.channel-view--list .channel-head,
.channel-view--list .channel-summary { display: contents; }
.channel-view--list .channel-avatar { grid-area: avatar; margin: 0; }
.channel-view--list .channel-identity { grid-area: name; }
.channel-view--list .channel-name {
  display: -webkit-box;
  -webkit-box-orient: vertical;
  -webkit-line-clamp: 2;
  line-clamp: 2;
  overflow: hidden;
  padding: 0;
}
.channel-view--list .channel-count { grid-area: count; display: flex; align-items: baseline; gap: 4px; white-space: nowrap; }
.channel-view--list .channel-active { grid-area: status; }
.channel-view--list .channel-bot { grid-area: bot; }
.channel-view--list .channel-sync { grid-area: sync; display: flex; flex-wrap: wrap; align-items: center; gap: 4px 12px; }
.channel-view--list .channel-details,
.channel-view--list .channel-actions { grid-area: actions; }
.channel-view--list .channel-field,
.channel-view--list .channel-bot,
.channel-view--list .channel-sync { margin: 0; }
.channel-view--list .channel-field { gap: 8px; }
.channel-view--list .bot-mode-row__status { gap: 12px; }
/* Internbot shows a note instead of a switch: when it wraps, it starts under the mode picker. */
.channel-view--list .channel-bot--internbot .channel-bot__controls { margin-inline-start: 0; }
.channel-view--list .channel-bot--internbot .channel-bot__hint { text-align: start; }
/* The switch already says on or off, and the time sits beside the sync result. */
.channel-view--list .channel-active :is(.channel-label, .channel-status),
.channel-view--list .channel-sync .channel-field:last-child .channel-label { display: none; }

/* Row actions keep their names for screen readers and show them on hover. */
.channel-view--list .channel-details { justify-self: end; margin: 0; }
.channel-view--list .channel-actions {
  justify-self: end;
  flex-wrap: nowrap;
  gap: var(--action-gap);
  margin-inline-end: calc(var(--action-size) + var(--action-gap)); /* room for the details arrow */
}
.channel-view--list .channel-details,
.channel-view--list .channel-actions :deep(.v-btn) {
  width: var(--action-size);
  min-width: var(--action-size);
  height: var(--action-size);
  padding-inline: 0;
}
.channel-view--list .channel-details :deep(.v-btn__append),
.channel-view--list .channel-actions :deep(.v-btn__prepend) { margin-inline: 0; }
.channel-view--list .channel-details :deep(.v-btn__content),
.channel-view--list .channel-actions :deep(.v-btn:not(.v-btn--icon) .v-btn__content) {
  position: absolute;
  width: 1px;
  height: 1px;
  overflow: hidden;
  clip-path: inset(50%);
  white-space: nowrap;
}

@container channel-view (min-width: 760px) {
  .channel-view--list .channel-card {
    --action-size: 32px;
    column-gap: 20px;
    grid-template: "avatar name count status actions" ". bot bot sync sync" / 32px minmax(0, 1fr) 148px 52px 232px;
  }
  .channel-view--list .channel-bot--internbot .channel-bot__hint { text-align: end; }
}

@container channel-view (min-width: 1080px) {
  .channel-view--list .channel-card,
  .channel-columns {
    grid-template: "avatar name count status bot sync actions" / 32px minmax(0, 1fr) 64px 60px 212px 146px 232px;
    column-gap: 24px;
  }
  .channel-columns { display: grid; padding-block: 0; }
  .channel-columns__name { grid-column: avatar / name; }
  .channel-columns__count { grid-area: count; text-align: end; }
  .channel-columns__count::first-letter { text-transform: uppercase; }
  .channel-columns__status { grid-area: status; }
  .channel-columns__bot { grid-area: bot; }
  .channel-columns__sync { grid-area: sync; }
  .channel-columns__actions { grid-area: actions; text-align: end; }
  .channel-view--list .channel-count { justify-content: flex-end; }
  /* Everything in the bot column starts at the column's own edge, under its heading. */
  .channel-view--list .bot-mode-row { justify-content: flex-start; column-gap: 16px; }
  .channel-view--list .bot-mode-row:not(.bot-mode-row--personal) .bot-mode-row__label { display: none; }
  .channel-view--list .channel-bot__controls { margin-inline-start: 0; }
  .channel-view--list .channel-bot .channel-bot__hint { text-align: start; }
  .channel-view--list .channel-count__unit,
  .channel-view--list .channel-bot__state,
  .channel-view--list .channel-bot .channel-label,
  .channel-view--list .channel-sync .channel-label { display: none; }
}
</style>
