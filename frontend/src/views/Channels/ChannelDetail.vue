<template>
  <div v-if="channel" class="channel-detail">
    <v-card class="cqa-floating channel-summary">
      <header class="channel-heading">
        <v-btn icon="mdi-arrow-left" variant="text" size="small" :aria-label="$t('back')" @click="router.back()" />
        <ChannelAvatar
          :channel-type="channel.channel_type"
          :channel-id="channel.id"
          :avatar-url="detailAvatarUrl"
          :name="channel.name"
          size="48"
        />
        <div class="channel-title">
          <h1>{{ channel.name }}</h1>
          <div class="channel-subtitle">
            {{ channelTypeLabel(channel.channel_type, t) }}
            <span class="availability" :class="{ active: channel.is_active }">
              {{ channel.is_active ? $t('active') : $t('inactive') }}
            </span>
          </div>
        </div>
        <div v-if="canEditChannel" class="channel-actions">
          <v-btn variant="tonal" prepend-icon="mdi-connection" size="small" :loading="testing"
            :disabled="!channel.is_active" @click="doTest">{{ $t('test_connection') }}</v-btn>
          <v-btn v-if="!isPersonalZalo" variant="tonal" prepend-icon="mdi-sync" size="small"
            :loading="syncing" :disabled="!channel.is_active" @click="doSync">{{ $t('sync_now') }}</v-btn>
          <v-btn v-if="channel.id === channelId" variant="flat" color="primary" prepend-icon="mdi-cog"
            size="small" :aria-label="$t('edit_channel')" @click="openChannelEditor">{{ $t('edit_channel') }}</v-btn>
          <v-menu v-if="hasTenantPermission(authStore.tenantPerms, 'channels', 'd')" location="bottom end">
            <template #activator="{ props }">
              <v-btn v-bind="props" variant="text" icon="mdi-dots-horizontal" size="small" :aria-label="$t('actions')" />
            </template>
            <v-list density="compact" rounded="lg">
              <v-list-item prepend-icon="mdi-delete-sweep-outline" :title="$t('purge_conversations')" @click="confirmPurge = true" />
              <v-list-item prepend-icon="mdi-delete-outline" class="text-error" :title="$t('delete_channel')" @click="confirmDelete = true" />
            </v-list>
          </v-menu>
        </div>
      </header>

      <div v-ascii-reveal class="channel-metrics">
        <button type="button" class="metric conversations" @click="goToMessages">
          <v-icon icon="mdi-forum-outline" />
          <span>{{ $t('total_conversations') }}<strong data-ascii-value>{{ channel.conversation_count || 0 }} <v-icon icon="mdi-arrow-top-right" size="16" /></strong></span>
        </button>
        <div class="metric" :class="{ success: channel.last_sync_status === 'success', error: channel.last_sync_status === 'error' }">
          <v-icon :icon="channel.last_sync_status === 'success' ? 'mdi-check-circle-outline' : channel.last_sync_status === 'error' ? 'mdi-alert-circle-outline' : 'mdi-sync'" />
          <span>{{ $t('sync_status') }}<strong data-ascii-value>{{ syncStatusLabel }}</strong></span>
        </div>
        <div class="metric last-sync">
          <v-icon icon="mdi-clock-outline" />
          <span>{{ $t('last_sync') }}<strong data-ascii-value>{{ channel.last_sync_at ? formatDateTime(channel.last_sync_at) : $t('sync_never') }}</strong></span>
        </div>
      </div>

      <v-tabs v-if="isPersonalZalo" v-model="section" class="channel-nav" color="primary" show-arrows :aria-label="$t('channel_info')">
        <v-tab v-for="tab in sections" :id="'channel-tab-' + tab.id" :key="tab.id" :value="tab.id"
          :aria-controls="'channel-panel-' + tab.id" :aria-label="tab.label">
          <span class="section-label">
            <v-icon :icon="tab.icon" size="18" />
            <span class="wide-label">{{ tab.label }}</span>
            <span class="compact-label">{{ tab.short || tab.label }}</span>
          </span>
        </v-tab>
      </v-tabs>
    </v-card>

    <v-alert v-if="!channel.is_active" type="warning" variant="tonal" density="compact" class="mb-4">
      {{ $t('channel_inactive_error') }}
      <div v-if="isPersonalZalo">{{ $t('channel_off_personal_zalo_notice') }}</div>
    </v-alert>
    <v-alert v-if="syncResult" :type="syncResult.type" variant="tonal" role="status" closable class="result-banner mb-4" @click:close="syncResult = null">
      {{ syncResult.message }}
    </v-alert>

    <div class="channel-content" :class="{ split: !isPersonalZalo }">
      <section v-show="section === 'overview'" id="channel-panel-overview" class="detail-panel"
        :class="{ split: isPersonalZalo }" :role="isPersonalZalo ? 'tabpanel' : undefined"
        :aria-labelledby="isPersonalZalo ? 'channel-tab-overview' : undefined">
        <v-card class="cqa-floating detail-card facts">
          <h2><v-icon icon="mdi-tune-variant" />{{ $t('channel_info') }}</h2>
          <dl>
            <div>
              <dt>{{ $t('sync_interval') }}</dt>
              <dd>{{ formatSyncInterval(metadata.sync_interval) }}</dd>
            </div>
            <div v-if="isPersonalZalo">
              <dt>{{ $t('sync_scope') }}</dt>
              <dd>{{ metadata.sync_scope === 'direct' ? $t('sync_scope_direct') : metadata.sync_scope === 'group' ? $t('sync_scope_group') : $t('sync_scope_all') }}</dd>
            </div>
            <div>
              <dt>{{ $t('sync_files') }}</dt>
              <dd><span class="availability" :class="{ active: metadata.sync_files === true }">{{ $t(metadata.sync_files === true ? 'enabled' : 'disabled') }}</span></dd>
            </div>
            <div v-if="channel.channel_type === 'zalo_oa' || isPersonalZalo">
              <dt>{{ $t('campaign_alerts') }}</dt>
              <dd><span class="availability" :class="{ active: metadata.campaign_alerts_enabled }">{{ $t(metadata.campaign_alerts_enabled ? 'enabled' : 'disabled') }}</span></dd>
            </div>
            <div>
              <dt>{{ $t('created_at') }}</dt>
              <dd>{{ formatDateTime(channel.created_at) }}</dd>
            </div>
          </dl>
        </v-card>

        <v-card v-if="isPersonalZalo" class="cqa-floating detail-card connection">
          <div class="card-heading">
            <h2><v-icon icon="mdi-cellphone-link" />{{ $t('personal_zalo_connect_title') }}</h2>
            <v-btn size="small" variant="text" icon="mdi-refresh" :aria-label="$t('refresh')" :loading="gatewayLoading" @click="loadGatewayState()" />
          </div>
          <p v-if="gatewayLoading" role="status" class="text-body-2 text-medium-emphasis">{{ $t('loading') }}</p>
          <div v-else class="gateway-state" :class="{ connected: gatewayStatusColor === 'success' }">
            <div class="gateway-status">
              <v-icon :color="gatewayStatusColor" :icon="gatewayStatusIcon" size="24" />
              <strong>{{ gatewayStatusHeadline }}</strong>
              <v-chip size="small" :color="gatewayStatusColor" variant="tonal">{{ gatewayStatusLabel }}</v-chip>
            </div>
            <p v-if="gatewayStatusBody">{{ gatewayStatusBody }}</p>
            <div v-if="gatewayAccount?.status === 'qr_pending' && gatewayQrImageSrc" class="qr-panel">
              <v-img :src="gatewayQrImageSrc" width="224" max-width="100%" aspect-ratio="1" class="rounded-lg bg-white" />
              <div>
                <strong>{{ $t('personal_zalo_scan_qr_title') }}</strong>
                <p>{{ $t('personal_zalo_scan_qr_desc') }}</p>
                <small>{{ gatewayAccount.qr_generated_at ? $t('personal_zalo_qr_created_at', { time: formatDateTime(gatewayAccount.qr_generated_at) }) : $t('personal_zalo_waiting_for_qr_scan') }}</small>
              </div>
            </div>
            <div v-if="gatewayAccount" class="gateway-account">
              <IdentityAvatar :name="gatewayAccount.display_name || channel.name" :src="gatewayAccount.avatar_url" size="42" />
              <div>
                <strong>{{ gatewayAccount.display_name || channel.name }}</strong>
                <p>{{ $t('personal_zalo_account_id') }} · {{ gatewayAccount.account_external_id || gatewayAccount.zalo_uid || $t('none') }}</p>
                <small>{{ gatewayAccount.last_imported_at ? `${$t('personal_zalo_last_sync')} · ${formatDateTime(gatewayAccount.last_imported_at)}` : $t('personal_zalo_never_synced') }}</small>
              </div>
            </div>
          </div>

          <v-alert v-if="!gatewayLoading && gatewayWarning && gatewayWarning !== gatewayStatusBody"
            type="warning" variant="tonal" density="compact" class="mt-3">{{ gatewayWarning }}</v-alert>
          <v-alert v-if="isInternbot && canManageInternbot && gatewayAccount?.status === 'connected'" type="info" variant="tonal" class="mt-3">
            <div class="d-flex align-center justify-space-between flex-wrap ga-2">
              {{ $t('personal_zalo_internbot_group_setup') }}
              <v-btn size="small" color="primary" variant="text" @click="openChannelEditor">
                {{ $t('personal_zalo_internbot_configure') }}
              </v-btn>
            </div>
          </v-alert>
          <div class="gateway-actions">
            <template v-if="canManageGateway">
              <v-btn size="small"
                v-if="!gatewayState.account_exists || gatewayState.next_action === 'create_account' || gatewayState.next_action === 'scan_qr'"
                color="teal"
                prepend-icon="mdi-qrcode-scan"
                :loading="gatewayActionLoading === 'connect'"
                :disabled="!channel.is_active"
                @click="startGatewayConnect"
              >
                {{ gatewayState.account_exists ? $t('personal_zalo_get_new_qr') : $t('personal_zalo_start_connect') }}
              </v-btn>
              <v-btn size="small"
                v-if="gatewayState.account_exists && gatewayState.next_action === 'reconnect'"
                color="primary"
                variant="tonal"
                prepend-icon="mdi-connection"
                :loading="gatewayActionLoading === 'reconnect'"
                :disabled="!channel.is_active"
                @click="reconnectGateway"
              >
                {{ $t('personal_zalo_reconnect') }}
              </v-btn>
              <v-btn size="small" variant="flat"
                v-if="gatewayAccount?.status === 'connected'"
                color="primary"
                prepend-icon="mdi-sync"
                :loading="gatewayActionLoading === 'sync'"
                :disabled="!channel.is_active"
                @click="syncGateway"
              >
                {{ $t('sync_now') }}
              </v-btn>
            </template>
            <v-btn size="small"
              v-if="channel?.conversation_count"
              variant="text"
              prepend-icon="mdi-forum"
              @click="goToMessages"
            >
              {{ $t('personal_zalo_open_chat_list') }}
            </v-btn>
          </div>

          <div v-if="gatewayAccount?.last_error && gatewayAccount.last_error !== gatewayWarning && gatewayAccount.last_error !== gatewayStatusBody" class="text-caption text-error mt-3">
            {{ $t('personal_zalo_last_error') }}: {{ gatewayAccount.last_error }}
          </div>
          <details v-if="canManageGateway" class="gateway-help">
            <summary>{{ $t('personal_zalo_steps_title') }}<v-icon icon="mdi-chevron-down" size="18" /></summary>
            <p>{{ $t('personal_zalo_connect_subtitle') }}</p>
            <ol>
              <li v-for="step in 3" :key="step">
                <strong>{{ $t(`personal_zalo_step${step}_title`) }}</strong>
                <p>{{ $t(`personal_zalo_step${step}_desc`) }}</p>
              </li>
            </ol>
          </details>
        </v-card>
      </section>

      <section v-if="isPersonalZalo" v-show="section === 'people'" id="channel-panel-people"
        class="detail-panel" role="tabpanel" aria-labelledby="channel-tab-people">
        <PersonalZaloIdentityLinks
          v-if="canReviewPersonalZaloApprovals"
          :key="`${channel.id}:${channel.external_id || ''}`"
          :tenant-id="tenantId"
          :channel-id="channelId"
          :account-bound="Boolean(channel.external_id)"
          :channel-allows-pairing="channel.is_active && channel.auto_reply_enabled && metadata.sync_scope !== 'group'"
          :staff-zalo="Boolean(channel.staff_account)"
        />

        <PersonalZaloSalesAssignmentSettings class="cqa-floating"
          v-if="canViewSalesAssignmentSettings"
          :key="`${tenantId}:${channelId}`"
          :tenant-id="tenantId"
          :channel-id="channelId"
          :readonly="!canEditSalesAssignmentSettings"
          @saved="refreshEditedChannel(channelId)"
        />

        <v-card class="cqa-floating detail-card">
          <div class="card-heading mb-3">
            <h2>
              <img class="account-logo" :src="ZALO_LOGO_URL" alt="" width="20" height="20" />
              {{ $t('channel_account_title') }}
            </h2>
          </div>
          <p v-if="ownersStatus === 'loading'" role="status">{{ $t('loading') }}</p>
          <v-alert v-else-if="ownersStatus === 'error'" role="alert" type="warning" variant="tonal" density="compact">
            {{ $t('channel_assignments_load_error') }}
            <v-btn size="small" variant="text" @click="loadAssignmentForm">{{ $t('retry') }}</v-btn>
          </v-alert>
          <template v-else>
            <div class="account-uses" role="radiogroup" :aria-label="$t('channel_account_title')">
              <label v-for="use in ACCOUNT_USES" :key="use.name" class="account-use" :class="{ 'is-on': staffAccount === use.staff }" :data-testid="`account-use-${use.name}`">
                <input type="radio" name="zalo-account-use" :checked="staffAccount === use.staff" :disabled="!canEditOwners || savingAccountOwners" @change="staffAccount = use.staff" />
                <v-icon size="20" aria-hidden="true">{{ use.icon }}</v-icon>
                <span><strong>{{ $t(`channel_account_${use.name}`) }}</strong><small>{{ $t(`channel_account_${use.name}_hint`) }}</small></span>
              </label>
            </div>
            <UserSelect v-model="accountOwner" :readonly="!canEditOwners || savingAccountOwners" :clearable="canEditOwners && !!accountOwner" :items="tenantUserOptions" :label="$t(staffAccount ? 'channel_account_owner' : 'channel_assigned_user')" density="compact" />
            <v-alert v-if="staffAccount && !accountOwner" type="warning" variant="tonal" density="compact" class="mb-3" data-testid="account-nobody">{{ $t('channel_account_nobody') }}</v-alert>
            <p v-if="staffAccount" class="text-body-2 text-medium-emphasis mb-4">{{ $t('channel_account_staff_groups') }}</p>
            <template v-if="otherOwners.length">
              <p class="text-body-2 text-medium-emphasis mb-3">{{ $t('channel_account_others') }}</p>
              <div v-for="(owner, index) in otherOwners" :key="owner.account_external_id" class="owner-row">
                <v-text-field :model-value="owner.account_external_id" readonly :label="$t('channel_zalo_account_id')" density="compact" hide-details />
                <UserSelect v-model="owner.user_id" :readonly="!canEditOwners || savingAccountOwners" :items="tenantUserOptions" :label="$t('channel_assigned_user')" density="compact" hide-details />
                <v-btn v-if="canEditOwners" :disabled="savingAccountOwners" icon="mdi-delete-outline" :aria-label="$t('delete')" size="small" variant="text" color="error" @click="otherOwners.splice(index, 1)" />
              </div>
            </template>
            <div v-if="canEditOwners" class="d-flex justify-end">
              <v-btn size="small" variant="flat" color="primary" :loading="savingAccountOwners" :disabled="staffAccount && !accountOwner" @click="saveAccountOwners">
                {{ $t('save') }}
              </v-btn>
            </div>
            <p v-else-if="canEditChannel" class="text-body-2 text-medium-emphasis mb-0">{{ $t('channel_account_admins') }}</p>
          </template>
        </v-card>
      </section>

      <section v-if="showPersonalZaloApprovals" v-show="section === 'approvals'"
        id="channel-panel-approvals" class="detail-panel" role="tabpanel" aria-labelledby="channel-tab-approvals">
        <PersonalZaloApprovals
          :key="`${tenantId}:${channelId}`"
          :tenant-id="tenantId"
          :channel-id="channelId"
          :focus-review="route.hash === '#personal-zalo-approvals'"
          @review-focused="router.replace({ query: route.query, hash: '' })"
        />
      </section>

      <section v-if="isPersonalZalo" v-show="section === 'technical'" id="channel-panel-technical"
        class="detail-panel" role="tabpanel" aria-labelledby="channel-tab-technical">
        <v-card class="cqa-floating detail-card">
          <h2 class="mb-3">
            <v-icon start size="small">mdi-api</v-icon>
            {{ $t('channel_tech_info_title') }}
          </h2>
          <p class="text-body-2 text-medium-emphasis mb-5">
            {{ $t('channel_tech_info_desc') }}
          </p>
          <v-row>
            <v-col cols="12" md="8">
              <v-text-field :model-value="channel.import_endpoint || ''" :label="$t('channel_import_endpoint')" readonly density="compact" />
            </v-col>
            <v-col cols="12" md="4">
              <v-text-field :model-value="channel.import_secret || channel.import_secret_masked || ''" :label="$t('channel_import_secret')" readonly density="compact" />
            </v-col>
            <v-col cols="12">
              <v-text-field :model-value="channel.import_endpoint_internal || channel.import_endpoint || ''" :label="$t('channel_import_internal_endpoint')" readonly density="compact" :hint="$t('channel_import_internal_hint')" persistent-hint />
            </v-col>
          </v-row>
        </v-card>
      </section>

      <section v-show="!isPersonalZalo || section === 'history'" id="channel-panel-history" class="detail-panel"
        :role="isPersonalZalo ? 'tabpanel' : undefined" :aria-labelledby="isPersonalZalo ? 'channel-tab-history' : undefined">
        <v-card class="cqa-floating detail-card history">
          <div class="card-heading mb-3">
            <h2><v-icon icon="mdi-history" />{{ $t('sync_history') }}</h2>
            <v-select
              v-model="syncStatusFilter"
              :items="syncFilterOptions"
              density="compact"
              variant="outlined"
              hide-details
              class="history-filter" :aria-label="$t('sync_status')"
              @update:model-value="onSyncFilterChange"
            />
          </div>
          <v-table density="compact" v-if="syncHistory.length > 0">
            <thead>
              <tr>
                <th>{{ $t('time') }}</th>
                <th>{{ $t('status') }}</th>
                <th>{{ $t('details') }}</th>
                <th>{{ $t('error') }}</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="log in syncHistory" :key="log.id">
                <td>{{ formatDateTime(log.created_at) }}</td>
                <td>
                  <v-chip size="x-small" :color="(log.action === 'sync.completed' || log.action === 'import.personal_zalo') ? 'success' : 'error'" variant="tonal">
                    {{ (log.action === 'sync.completed' || log.action === 'import.personal_zalo') ? $t('success') : $t('error') }}
                  </v-chip>
                </td>
                <td class="text-caption">{{ log.detail?.substring(0, 120) }}</td>
                <td class="text-caption text-error">{{ log.error_message }}</td>
              </tr>
            </tbody>
          </v-table>
          <div v-else class="empty-history">
            <v-icon icon="mdi-history" size="30" />
            {{ $t('no_sync_history') }}
          </div>
          <v-pagination
            v-if="syncTotalPages > 1"
            v-model="syncPage"
            :length="syncTotalPages"
            :total-visible="5"
            density="compact"
            class="mt-3"
          />
        </v-card>
      </section>
    </div>

    <ChannelEditDialog
      v-if="channel.id === channelId"
      v-model="editDialog"
      :tenant-id="tenantId"
      :channel="channel"
      :avatar-url="detailAvatarUrl"
      :activator="editActivator"
      @saved="refreshEditedChannel"
    />

    <!-- Purge Conversations Confirm -->
    <v-dialog v-model="confirmPurge" max-width="440">
      <v-card>
        <v-card-title>{{ $t('purge_conversations') }}</v-card-title>
        <v-card-text>
          {{ $t('purge_conversations_confirm_msg', { name: channel.name }) }}
        </v-card-text>
        <v-card-actions>
          <v-spacer />
          <v-btn @click="confirmPurge = false">{{ $t('cancel') }}</v-btn>
          <v-btn color="warning" :loading="purging" @click="doPurge">{{ $t('purge_conversations') }}</v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>

    <!-- Delete Confirm -->
    <v-dialog v-model="confirmDelete" max-width="400">
      <v-card>
        <v-card-title>{{ $t('delete_channel') }}</v-card-title>
        <v-card-text>{{ $t('delete_channel_confirm_msg', { name: channel.name }) }}</v-card-text>
        <v-card-actions>
          <v-spacer />
          <v-btn @click="confirmDelete = false">{{ $t('cancel') }}</v-btn>
          <v-btn color="error" :loading="deleting" @click="doDelete">{{ $t('delete') }}</v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>
  </div>
  <div v-else class="text-center pa-8">
    <v-progress-circular indeterminate />
  </div>
</template>

<script setup lang="ts">
import { ref, computed, onMounted, onBeforeUnmount, shallowRef, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { isAxiosError } from 'axios'
import { useChannelStore } from '../../stores/channels'
import type { ChannelSyncLog, PersonalZaloGatewayState } from '../../stores/channels'
import { hasTenantPermission, useAuthStore } from '../../stores/auth'
import { useUserStore } from '../../stores/users'
import ChannelAvatar from '../../components/channels/ChannelAvatar.vue'
import IdentityAvatar from '../../components/channels/IdentityAvatar.vue'
import { ZALO_LOGO_URL, channelTypeLabel } from '../../utils/channel'
import ChannelEditDialog from '../../components/channels/ChannelEditDialog.vue'
import PersonalZaloIdentityLinks from '../../components/channels/PersonalZaloIdentityLinks.vue'
import UserSelect from '../../components/users/UserSelect.vue'
import { buildSystemUserOptions } from '../../components/chat-memory/labels'
import PersonalZaloApprovals from '../../components/channels/PersonalZaloApprovals.vue'
import PersonalZaloSalesAssignmentSettings from '../../components/channels/PersonalZaloSalesAssignmentSettings.vue'
import { readPersonalZaloBotSettings } from '../../components/channels/personalZaloBotSettings'
import { channelAvatarRefreshIntervalMs } from '../../composables/useChannelAvatarRefresh'
import { vAsciiReveal } from '../../utils/asciiReveal'

const route = useRoute()
const router = useRouter()
const { t, te } = useI18n()
const channelStore = useChannelStore()
const authStore = useAuthStore()
const userStore = useUserStore()

const tenantId = ref(route.params.tenantId as string)
const channelId = ref(route.params.channelId as string)
const channel = computed(() => {
  const current = channelStore.currentChannel
  return current?.id === channelId.value && current.tenant_id === tenantId.value ? current : null
})
const tenantUserOptions = computed(() => buildSystemUserOptions(userStore.users))
const isPersonalZalo = computed(() => channel.value?.channel_type === 'personal_zalo_import')
const metadata = computed(() => {
  try { return JSON.parse(channel.value?.metadata || '{}') } catch { return {} }
})
const canEditChannel = computed(() => authStore.canEdit('channels'))
const canReviewPersonalZaloApprovals = computed(() => ['owner', 'admin'].includes(authStore.tenantPerms.role))
const personalZaloBotSettings = computed(() => readPersonalZaloBotSettings(channel.value?.metadata))
const isInternbot = computed(() => isPersonalZalo.value && personalZaloBotSettings.value.chatbot_mode === 'internbot')
const showPersonalZaloApprovals = computed(() => isPersonalZalo.value && canReviewPersonalZaloApprovals.value &&
  (!isInternbot.value || (Boolean(channel.value?.is_active) &&
    (personalZaloBotSettings.value.internbot_enabled || metadata.value.sales_assignment_session?.enabled === true))))
const canManageInternbot = computed(() => canReviewPersonalZaloApprovals.value && authStore.canEdit('channels'))
const canViewSalesAssignmentSettings = computed(() => authStore.canView('channels') &&
  (authStore.canView('sales_missions') || authStore.canView('sales_agent_management')))
const canEditSalesAssignmentSettings = computed(() => authStore.canEdit('channels') &&
  (authStore.canEdit('sales_missions') || authStore.canEdit('sales_agent_management')))

const section = ref('overview')
const sections = computed(() => [
  { id: 'overview', icon: 'mdi-view-dashboard-outline', label: t('channel_overview'), short: t('channel_short_overview') },
  { id: 'people', icon: 'mdi-account-multiple-outline', label: t(canReviewPersonalZaloApprovals.value ? 'channel_people' : 'channel_assignments'),
    short: canReviewPersonalZaloApprovals.value ? t('channel_short_people') : '' },
  ...(showPersonalZaloApprovals.value ? [{ id: 'approvals', icon: 'mdi-shield-account-outline', label: t('channel_access'), short: t('channel_short_access') }] : []),
  { id: 'technical', icon: 'mdi-code-tags', label: t('channel_technical'), short: '' },
  { id: 'history', icon: 'mdi-history', label: t('sync_history'), short: t('channel_short_history') },
])

// Reveal the panel before its existing deep-link handler focuses the review heading.
watch([() => route.hash, showPersonalZaloApprovals], ([hash, canReview]) => {
  if (hash === '#personal-zalo-approvals' && canReview) section.value = 'approvals'
  else if (!canReview && section.value === 'approvals') section.value = 'overview'
}, { immediate: true })

watch([() => route.hash, isPersonalZalo], ([hash, personal]) => {
  if (personal && hash === '#personal-zalo-staff') section.value = 'people'
}, { immediate: true })

const syncStatusLabel = computed(() => {
  switch (channel.value?.last_sync_status) {
    case 'success': return t('sync_success')
    case 'error': return t('sync_error')
    case 'syncing': return t('channel_syncing')
    default: return t('sync_never')
  }
})

const syncing = ref(false)
const testing = ref(false)
const deleting = ref(false)
const purging = ref(false)
const editDialog = ref(false)
const editActivator = shallowRef<HTMLElement>()
const confirmDelete = ref(false)
const confirmPurge = ref(false)
const syncResult = ref<{ type: 'success' | 'warning' | 'error' | 'info'; message: string } | null>(null)
const syncPage = ref(1)
const syncStatusFilter = ref('')
const syncHistory = ref<ChannelSyncLog[]>([])
const syncTotalPages = ref(0)
let syncHistoryRequest = 0
let unmounted = false

function refreshChannel(id = channelId.value) {
  if (unmounted) return
  return channelStore.fetchChannel(tenantId.value, id)
}

async function loadSyncHistory() {
  if (unmounted) return
  const request = ++syncHistoryRequest
  const result = await channelStore.fetchSyncHistory(tenantId.value, channelId.value, syncPage.value, syncStatusFilter.value)
  if (unmounted || request !== syncHistoryRequest) return
  syncHistory.value = result.data ?? []
  syncTotalPages.value = Math.ceil(result.total / 10)
}
const syncFilterOptions = computed(() => [
  { title: t('all'), value: '' },
  { title: t('filter_only_error'), value: 'error' },
  { title: t('success'), value: 'success' },
])

function onSyncFilterChange() {
  syncPage.value = 1
}
/** Who has the account of this channel, and whether it is that person's own Zalo or the company's. */
const accountOwner = ref<string | null>('')
const staffAccount = ref(false)
const accountId = ref('')
/** Other accounts that were given to somebody on this channel. */
const otherOwners = ref<Array<{ account_external_id: string; user_id: string }>>([])
const ACCOUNT_USES = [
  { name: 'company', staff: false, icon: 'mdi-domain' },
  { name: 'staff', staff: true, icon: 'mdi-account-lock-outline' },
]
const savingAccountOwners = ref(false)
// An empty list clears existing assignments. Only offer editing after both reads succeed.
const ownersStatus = ref<'loading' | 'ready' | 'error'>('loading')
/** Whoever says whose Zalo it is decides who writes to customers with it. */
const canEditOwners = computed(() => canReviewPersonalZaloApprovals.value && ownersStatus.value === 'ready')
const gatewayState = ref<PersonalZaloGatewayState>({
  gateway_configured: true,
  gateway_reachable: true,
  account_exists: false,
  next_action: 'create_account',
  message: '',
})
const gatewayLoading = ref(true)
const canManageGateway = computed(() => canEditChannel.value && !gatewayLoading.value &&
  gatewayState.value.gateway_configured && gatewayState.value.gateway_reachable)
const gatewayActionLoading = ref<'connect' | 'reconnect' | 'sync' | ''>('')
let gatewayPollTimer: number | null = null
let gatewayAvatarRefreshing = false

function formatDateTime(d: string) {
  const dt = new Date(d)
  const dd = String(dt.getDate()).padStart(2, '0')
  const mm = String(dt.getMonth() + 1).padStart(2, '0')
  const hh = String(dt.getHours()).padStart(2, '0')
  const mi = String(dt.getMinutes()).padStart(2, '0')
  return `${dd}/${mm}/${dt.getFullYear()} ${hh}:${mi}`
}

function formatSyncInterval(mins: number) {
  if (isPersonalZalo.value && (!Number.isInteger(mins) || mins < 1 || mins > 1440)) return t('personal_zalo_sync_gateway_default')
  if (!mins) return t('minutes_unit', { count: 15 })
  if (mins < 60) return t('minutes_unit', { count: mins })
  if (mins < 1440) return t('hours_unit', { count: mins / 60 })
  return t('days_unit', { count: mins / 1440 })
}

const gatewayAccount = computed(() => gatewayState.value.account)
const detailAvatarUrl = computed(() => {
  if (isPersonalZalo.value && gatewayAccount.value?.avatar_url) return gatewayAccount.value.avatar_url
  if (channel.value?.avatar_url) return channel.value.avatar_url
  return channelStore.channels.find(item => item.id === channelId.value && item.tenant_id === tenantId.value &&
    item.external_id === channel.value?.external_id)?.avatar_url
})
const gatewayStatusColor = computed(() => {
  if (!gatewayState.value.gateway_configured || !gatewayState.value.gateway_reachable) return 'warning'
  if (gatewayAccount.value?.status === 'connected') return 'success'
  if (gatewayAccount.value?.status === 'qr_pending' || gatewayAccount.value?.status === 'connecting') return 'info'
  return 'grey'
})
const gatewayStatusIcon = computed(() => {
  if (!gatewayState.value.gateway_configured || !gatewayState.value.gateway_reachable) return 'mdi-lan-disconnect'
  if (gatewayAccount.value?.status === 'connected') return 'mdi-check-decagram'
  if (gatewayAccount.value?.status === 'qr_pending') return 'mdi-qrcode-scan'
  if (gatewayAccount.value?.status === 'connecting') return 'mdi-connection'
  return 'mdi-cellphone-link-off'
})
const gatewayStatusLabel = computed(() => {
  if (!gatewayState.value.gateway_configured) return t('gateway_status_unconfigured')
  if (!gatewayState.value.gateway_reachable) return t('gateway_status_unreachable')
  if (!gatewayState.value.account_exists) return t('gateway_status_disconnected')
  if (gatewayAccount.value?.status === 'connected') return t('gateway_status_connected')
  if (gatewayAccount.value?.status === 'qr_pending') return t('gateway_status_qr_pending')
  if (gatewayAccount.value?.status === 'connecting') return t('gateway_status_connecting')
  return t('gateway_status_interrupted')
})
const gatewayStatusHeadline = computed(() => {
  if (!gatewayState.value.gateway_configured) return t('gateway_headline_unconfigured')
  if (!gatewayState.value.gateway_reachable) return t('gateway_headline_unreachable')
  if (!gatewayState.value.account_exists) return t('gateway_headline_ready')
  if (gatewayAccount.value?.status === 'connected') return t('gateway_headline_connected')
  if (gatewayAccount.value?.status === 'qr_pending') return t('gateway_headline_qr_pending')
  if (gatewayAccount.value?.status === 'connecting') return t('gateway_headline_reconnecting')
  return t('gateway_headline_interrupted')
})
const gatewayStatusBody = computed(() => {
  if (gatewayState.value.message) return gatewayState.value.message
  if (!gatewayState.value.account_exists) return canManageGateway.value ? t('gateway_body_ready') : ''
  if (gatewayAccount.value?.status === 'connecting') return t('gateway_body_reconnecting')
  if (gatewayAccount.value?.status === 'qr_pending') return t('gateway_body_qr_pending')
  return ''
})
const gatewayWarning = computed(() => {
  if (!gatewayState.value.gateway_configured) return t('gateway_alert_unconfigured')
  if (!gatewayState.value.gateway_reachable) return t('gateway_alert_unreachable')
  if (gatewayAccount.value?.status !== 'disconnected') return ''
  return gatewayAccount.value.last_error || (canManageGateway.value ? t('gateway_alert_fallback') : '')
})
const gatewayQrImageSrc = computed(() => normalizeGatewayQrImage(gatewayAccount.value?.qr_image))

function normalizeGatewayQrImage(raw?: string): string {
  const source = raw?.trim()
  if (!source) return ''
  if (source.startsWith('data:image/')) return source
  if (source.startsWith('http://') || source.startsWith('https://') || source.startsWith('blob:')) return source
  // personal-zalo-gateway trả base64 PNG thô, cần thêm data URL để <v-img> render được.
  return `data:image/png;base64,${source}`
}

function goToMessages() {
  router.push(`/${tenantId.value}/messages?channel_id=${channelId.value}`)
}

function clearGatewayPolling() {
  if (gatewayPollTimer !== null) {
    window.clearInterval(gatewayPollTimer)
    gatewayPollTimer = null
  }
}

function updateGatewayPolling() {
  clearGatewayPolling()
  if (unmounted || !isPersonalZalo.value) return
  if (!gatewayState.value.gateway_reachable || !gatewayState.value.gateway_configured) return
  const status = gatewayAccount.value?.status
  if (status === 'connected') {
    gatewayPollTimer = window.setInterval(() => void refreshConnectedGatewayAvatar(), channelAvatarRefreshIntervalMs)
    return
  }
  if (status !== 'qr_pending' && status !== 'connecting') return
  gatewayPollTimer = window.setInterval(() => {
    void loadGatewayState(false)
  }, 3000)
}

async function refreshConnectedGatewayAvatar() {
  const current = gatewayAccount.value
  if (unmounted || document.hidden || gatewayAvatarRefreshing || current?.status !== 'connected') return
  gatewayAvatarRefreshing = true
  try {
    const state = await channelStore.fetchPersonalZaloGatewayState(tenantId.value, channelId.value)
    const updated = state.account
    if (!unmounted && gatewayAccount.value === current && updated?.id === current.id && updated.status === 'connected') {
      current.avatar_url = updated.avatar_url
    }
  } catch {
    // Keep the last avatar while the gateway is temporarily unavailable.
  } finally {
    gatewayAvatarRefreshing = false
  }
}

async function loadGatewayState(showSpinner = true) {
  if (!isPersonalZalo.value) return
  if (showSpinner) gatewayLoading.value = true
  try {
    gatewayState.value = await channelStore.fetchPersonalZaloGatewayState(tenantId.value, channelId.value)
  } catch (err: any) {
    gatewayState.value = {
      gateway_configured: true,
      gateway_reachable: false,
      account_exists: false,
      next_action: 'fix_gateway',
      message: err.response?.data?.details || err.response?.data?.error || t('gateway_state_fetch_failed'),
    }
  } finally {
    if (showSpinner) gatewayLoading.value = false
    updateGatewayPolling()
  }
}

async function startGatewayConnect() {
  gatewayActionLoading.value = 'connect'
  try {
    gatewayState.value = await channelStore.connectPersonalZaloGateway(tenantId.value, channelId.value)
    syncResult.value = { type: 'success', message: gatewayState.value.account?.status === 'connected' ? t('personal_zalo_connected') : t('personal_zalo_qr_created') }
    await refreshChannel()
  } catch (err: any) {
    syncResult.value = { type: 'error', message: err.response?.data?.details || err.response?.data?.message || err.response?.data?.error || t('personal_zalo_connect_failed') }
  } finally {
    gatewayActionLoading.value = ''
    updateGatewayPolling()
  }
}

async function reconnectGateway() {
  gatewayActionLoading.value = 'reconnect'
  try {
    gatewayState.value = await channelStore.reconnectPersonalZaloGateway(tenantId.value, channelId.value)
    syncResult.value = { type: 'info', message: t('personal_zalo_reconnecting') }
  } catch (err: any) {
    syncResult.value = { type: 'error', message: err.response?.data?.details || err.response?.data?.message || err.response?.data?.error || t('personal_zalo_reconnect_failed') }
  } finally {
    gatewayActionLoading.value = ''
    updateGatewayPolling()
  }
}

async function syncGateway() {
  gatewayActionLoading.value = 'sync'
  try {
    gatewayState.value = await channelStore.syncPersonalZaloGateway(tenantId.value, channelId.value)
    await refreshChannel()
    await loadSyncHistory()
    syncResult.value = { type: 'success', message: t('personal_zalo_sync_started') }
  } catch (err: any) {
    syncResult.value = { type: 'error', message: err.response?.data?.details || err.response?.data?.message || err.response?.data?.error || t('personal_zalo_sync_failed') }
  } finally {
    gatewayActionLoading.value = ''
  }
}

async function doSync() {
  syncing.value = true
  syncResult.value = null
  try {
    await channelStore.syncChannel(tenantId.value, channelId.value)
    // Poll channel status until sync completes (max 3 minutes)
    let pollAttempts = 0
    const maxPollAttempts = 60
    while (pollAttempts < maxPollAttempts) {
      await new Promise(r => setTimeout(r, 3000))
      const ch = await refreshChannel()
      if (unmounted) return
      if (ch?.last_sync_status !== 'syncing') break
      pollAttempts++
    }
    if (pollAttempts >= maxPollAttempts) {
      syncResult.value = { type: 'error', message: t('sync_timeout_check_later') }
      syncing.value = false
      return
    }
    await loadSyncHistory()
    const ch = channelStore.currentChannel
    if (ch?.last_sync_status === 'success') {
      syncResult.value = { type: 'success', message: t('sync_success') }
    } else {
      syncResult.value = { type: 'error', message: ch?.last_sync_error || t('sync_failed') }
    }
  } catch (err: any) {
    syncResult.value = { type: 'error', message: err.response?.data?.error || t('sync_failed') }
  } finally {
    syncing.value = false
  }
}

async function doTest() {
  testing.value = true
  try {
    await channelStore.testConnection(tenantId.value, channelId.value)
    syncResult.value = { type: 'success', message: t('connection_success') }
  } catch (error: unknown) {
    const response = isAxiosError<{ error?: string }>(error) ? error.response?.data : undefined
    const needsConnection = response?.error === 'gateway_account_not_found' || response?.error === 'gateway_account_not_connected' || response?.error === 'channel_account_mismatch'
    syncResult.value = { type: 'error', message: needsConnection ? t('personal_zalo_connection_required') : response?.error || t('connection_failed') }
  } finally {
    testing.value = false
  }
}

function openChannelEditor(event: MouseEvent) {
  editActivator.value = event.currentTarget as HTMLElement
  editDialog.value = true
}

async function refreshEditedChannel(id: string) {
  try {
    await refreshChannel(id)
  } catch {
    syncResult.value = { type: 'warning', message: t('error') }
  }
}

async function loadAccountOwners() {
  const { owners, staff, account } = await channelStore.fetchAccountOwners(tenantId.value, channelId.value)
  // Named before the account was linked, it has no ID yet.
  const mine = owners.find(owner => owner.account_external_id === account) ?? owners.find(owner => !owner.account_external_id)
  accountId.value = account
  accountOwner.value = mine?.user_id ?? ''
  staffAccount.value = staff
  otherOwners.value = owners.filter(owner => owner !== mine && owner.account_external_id)
    .map(owner => ({ account_external_id: owner.account_external_id, user_id: owner.user_id }))
}

async function loadAssignmentForm() {
  ownersStatus.value = 'loading'
  try {
    await userStore.fetchUsers(tenantId.value)
    if (unmounted) return
    await loadAccountOwners()
    ownersStatus.value = 'ready'
  } catch {
    ownersStatus.value = 'error'
  }
}

async function saveAccountOwners() {
  if (!canEditOwners.value || savingAccountOwners.value) return
  savingAccountOwners.value = true
  try {
    const mine = accountOwner.value ? [{ account_external_id: accountId.value, user_id: accountOwner.value }] : []
    await channelStore.updateAccountOwners(tenantId.value, channelId.value, [...mine, ...otherOwners.value], staffAccount.value)
    syncResult.value = { type: 'success', message: t('save_assignments_success') }
    // A failed read after a successful PUT must not prompt another write.
    try {
      await loadAccountOwners()
    } catch {
      ownersStatus.value = 'error'
    }
  } catch (err: any) {
    const code = err.response?.data?.error, key = `channel_${code}`
    syncResult.value = { type: 'error', message: te(key) ? t(key) : err.response?.data?.details || code || t('save_assignments_failed') }
  } finally {
    savingAccountOwners.value = false
  }
}

async function doPurge() {
  purging.value = true
  try {
    const result = await channelStore.purgeConversations(tenantId.value, channelId.value)
    confirmPurge.value = false
    syncResult.value = {
      type: 'success',
      message: t('purge_success', { conversations: result.conversations_deleted, messages: result.messages_deleted })
    }
    // Refresh channel data to reflect reset sync state
    await refreshChannel()
  } catch {
    syncResult.value = { type: 'error', message: t('purge_failed') }
  } finally {
    purging.value = false
  }
}

async function doDelete() {
  deleting.value = true
  try {
    await channelStore.deleteChannel(tenantId.value, channelId.value)
    if (!unmounted) router.push(`/${tenantId.value}/channels`)
  } finally {
    deleting.value = false
  }
}

watch([syncPage, syncStatusFilter], loadSyncHistory, { immediate: true })

watch(() => gatewayAccount.value?.status, () => {
  updateGatewayPolling()
})

watch(() => route.hash, async (hash) => {
  if (hash !== '#personal-zalo-approvals' || showPersonalZaloApprovals.value ||
      !isPersonalZalo.value || !canReviewPersonalZaloApprovals.value) return
  try {
    await refreshChannel()
  } catch {
    syncResult.value = { type: 'warning', message: t('personal_zalo_approval_load_error') }
  }
})

onMounted(async () => {
  // Handle OAuth callback redirect
  const params = new URLSearchParams(window.location.search)
  if (params.get('zalo_auth') === 'success' || params.get('fb_auth') === 'success') {
    syncResult.value = { type: 'success', message: t('auth_success_sync_now') }
    window.history.replaceState({}, '', window.location.pathname)
  } else if (params.get('zalo_auth') === 'error' || params.get('fb_auth') === 'error') {
    syncResult.value = { type: 'error', message: params.get('message') || t('auth_failed_try_again') }
    window.history.replaceState({}, '', window.location.pathname)
  }

  await refreshChannel()
  if (!unmounted && isPersonalZalo.value) {
    await loadAssignmentForm()
    if (unmounted) return
    await loadGatewayState()
  }
})

onBeforeUnmount(() => {
  unmounted = true
  clearGatewayPolling()
})
</script>

<style scoped>
.channel-detail {
  container: channel / inline-size;
  max-width: 1280px;
  margin-inline: auto;
  font-family: var(--cqa-font);
  font-variant-numeric: tabular-nums;
}
.detail-card { margin-bottom: 0; }
.channel-title h1, .detail-card h2, .facts dl, .facts dd { margin: 0; }
.channel-detail .result-banner { position: sticky; top: calc(var(--v-layout-top, 0px) + 8px); z-index: 2; background-color: rgb(var(--v-theme-surface)); box-shadow: var(--cqa-shadow-float); }
.conversations { appearance: none; font-family: inherit; border: 0; background: none; cursor: pointer; }
.conversations:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: -2px; }
.channel-actions .v-btn--variant-tonal { background: var(--cqa-tint); border: 1px solid var(--cqa-line); }
.channel-actions :deep(.v-btn__underlay) { opacity: 0; }
.channel-summary { margin-bottom: 16px; }
.channel-heading, .channel-subtitle, .channel-actions, .gateway-actions, .card-heading,
.gateway-account, .gateway-status, .gateway-help summary, .detail-card h2 {
  display: flex;
  align-items: center;
  gap: 10px;
}
.channel-heading {
  padding: 20px 20px 18px 12px;
  background: radial-gradient(ellipse 340px 140px at 10% 0%, rgba(var(--v-theme-primary), .055), transparent);
}
.channel-title { min-width: 0; flex: 1; }
.channel-title h1 { font-size: 1.25rem; line-height: 1.35; font-weight: 720; overflow-wrap: anywhere; }
.channel-subtitle { margin-top: 4px; color: var(--cqa-muted); font-size: .8125rem; flex-wrap: wrap; gap: 4px 10px; }
.availability {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  border-radius: 20px;
  background: var(--cqa-tint);
  color: var(--cqa-muted);
  padding: 3px 9px;
  font-size: .75rem;
  font-weight: 600;
  white-space: nowrap;
}
.availability::before { content: ''; width: 6px; height: 6px; border-radius: 50%; background: currentColor; }
.availability.active, .metric.success > .v-icon {
  color: #087558;
  background: rgba(16, 185, 129, .1);
}
.v-theme--dark .availability.active, .v-theme--dark .metric.success > .v-icon { color: #69e4b3; }
.channel-actions, .card-heading, .gateway-actions, .gateway-status { flex-wrap: wrap; gap: 8px; }
.channel-actions .v-btn, .detail-card .v-btn { min-height: 36px; letter-spacing: normal; font-weight: 600; }
.channel-metrics {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  margin: 0 20px 18px;
  padding: 12px 0;
  border: 1px solid var(--cqa-line);
  border-radius: 12px;
  background: var(--cqa-tint);
}
.metric { display: flex; align-items: center; gap: 12px; padding: 0 20px; font-size: .8125rem; text-align: start; color: var(--cqa-muted); }
.metric + .metric { border-left: 1px solid var(--cqa-line); }
.metric > .v-icon { width: 38px; height: 38px; border-radius: 12px; font-size: 21px; color: #738096; background: rgba(113, 128, 150, .1); }
.conversations > .v-icon { color: #5781e6; background: rgba(68, 118, 243, .1); }
.last-sync > .v-icon { color: #9270d9; background: rgba(143, 105, 225, .11); }
.metric.error > .v-icon { color: rgb(var(--v-theme-error)); background: rgba(var(--v-theme-error), .1); }
.metric strong { display: block; color: rgb(var(--v-theme-on-surface)); font-size: .9375rem; margin-top: 2px; }
.conversations strong { color: rgb(var(--v-theme-primary)); }
.conversations:hover strong { text-decoration: underline; }
.channel-nav { border-top: 1px solid var(--cqa-line); padding-inline: 6px; }
.channel-nav :deep(.v-tab) { font-size: .84375rem; letter-spacing: normal; font-weight: 600; }
.section-label { display: inline-flex; gap: 7px; align-items: center; }
.compact-label { display: none; }
.channel-nav :deep(.v-tab__slider) { height: 3px; border-radius: 3px 3px 0 0; }
.split { display: grid; grid-template-columns: minmax(310px, 34%) minmax(0, 1fr); gap: 16px; align-items: start; }
.detail-panel { min-width: 0; }
.detail-card { padding: 18px 20px; overflow-wrap: anywhere; font-size: .875rem; }
.card-heading, .gateway-help summary { justify-content: space-between; }
.detail-card h2 { font-size: 1rem; line-height: 1.4; font-weight: 680; }
.detail-card h2 .v-icon { color: var(--cqa-muted); font-size: 21px; }
.facts dl { margin-top: 14px; }
.facts dl > div { display: flex; align-items: center; justify-content: space-between; gap: 6px 16px; padding-block: 13px; border-top: 1px solid var(--cqa-line); }
.facts dl > div:last-child { padding-bottom: 0; }
.facts dt { color: var(--cqa-muted); }
.facts dd { font-weight: 600; text-align: end; max-width: 56%; }
.gateway-state { background: var(--cqa-tint); padding: 14px; border-radius: 12px; margin-top: 12px; }
.gateway-state.connected { background: linear-gradient(110deg, rgba(16, 185, 129, .08), rgba(16, 185, 129, .03)); }
.gateway-status strong { flex: 1 1 180px; }
.gateway-account { padding-top: 12px; margin-top: 12px; border-top: 1px solid var(--cqa-line); }
.gateway-state p, .gateway-help p { font-size: .8125rem; margin: 4px 0 0; color: var(--cqa-muted); }
.gateway-state small { color: var(--cqa-muted); font-size: .75rem; }
.qr-panel { display: grid; grid-template-columns: minmax(160px, 224px) 1fr; gap: 16px; align-items: center; margin-top: 12px; }
.gateway-actions:not(:empty) { margin-top: 14px; }
.gateway-help { border-top: 1px solid var(--cqa-line); margin-top: 16px; padding-top: 12px; }
.gateway-help summary { list-style: none; cursor: pointer; font-weight: 600; }
.gateway-help summary::-webkit-details-marker { display: none; }
.gateway-help[open] .v-icon { transform: rotate(180deg); }
.gateway-help ol { padding-inline-start: 20px; }
.gateway-help li { margin-top: 10px; }
.owner-row { display: grid; grid-template-columns: minmax(0, 1fr) minmax(0, 1fr) auto; gap: 12px; margin-bottom: 14px; }
.account-logo { flex: none; margin-inline-end: 6px; border-radius: 5px; vertical-align: -4px; }
.account-uses { display: grid; grid-template-columns: 1fr 1fr; gap: 10px; margin-bottom: 16px; }
.account-use { position: relative; display: flex; gap: 10px; padding: 12px; border: 1px solid var(--cqa-line); border-radius: 12px; cursor: pointer; transition: border-color .15s ease, background-color .15s ease; }
.account-use input { position: absolute; inset: 0; margin: 0; opacity: 0; cursor: inherit; }
.account-use:has(:disabled) { cursor: default; }
.account-use .v-icon { flex: none; color: var(--cqa-muted); }
.account-use strong { display: block; font-size: .875rem; line-height: 1.4; }
.account-use small { display: block; margin-top: 2px; color: var(--cqa-muted); font-size: .75rem; line-height: 1.45; }
.account-use.is-on { border-color: rgb(var(--v-theme-primary)); background: rgba(var(--v-theme-primary), .05); }
.account-use.is-on .v-icon { color: rgb(var(--v-theme-primary)); }
.account-use:has(:focus-visible) { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: 2px; }
.history-filter { max-width: 154px; }
.history :deep(.v-field) { font-size: .875rem; border-radius: 10px; }
.history th { background: var(--cqa-tint); color: var(--cqa-muted); }
.history td, .history th { padding: 10px 8px; font-size: .8125rem; }
.history td:first-child, .history th { white-space: nowrap; }
.history td:nth-child(n+3) { min-width: 98px; }
.empty-history { display: grid; justify-items: center; gap: 8px; padding: 36px 0; border-radius: 12px; color: var(--cqa-muted); background: var(--cqa-tint); }

@container channel (max-width: 880px) {
  .channel-heading { flex-wrap: wrap; }
  .channel-actions { width: 100%; padding-inline-start: 8px; }
  .channel-actions .v-btn:last-child { margin-inline-start: auto; }
  .metric { gap: 8px; padding-inline: 12px; }
  .split { grid-template-columns: minmax(0, 1fr); }
  .connection { grid-row: 1; }
}
@container channel (max-width: 640px) {
  .channel-heading { padding: 14px 12px 12px 4px; gap: 10px 6px; }
  .channel-title h1 { font-size: 1.05rem; }
  .channel-subtitle { font-size: .75rem; }
  .channel-actions { gap: 6px; }
  .channel-actions .v-btn:not(.v-btn--icon) { flex: 1 0 auto; padding-inline: 8px; }
  .channel-metrics { margin: 0 12px 12px; grid-template-columns: 1fr 1fr; gap: 10px 0; }
  .metric { font-size: .75rem; }
  .metric strong { font-size: .84375rem; }
  .metric > .v-icon { display: none; }
  .metric.last-sync { grid-column: 1 / -1; border-left: 0; }
  .last-sync span { width: 100%; display: flex; flex-wrap: wrap; justify-content: space-between; align-items: center; border-top: 1px solid var(--cqa-line); padding-top: 8px; }
  .channel-nav { padding: 0; }
  .channel-nav :deep(.v-tab) { padding: 0; flex: 1 0 0; min-width: 0; font-size: .6875rem; }
  .channel-nav :deep(.v-slide-group__content) { width: 100%; }
  .section-label { flex-direction: column; gap: 2px; }
  .wide-label { display: none; }
  .compact-label { display: inline; }
  .detail-card { padding: 14px; }
  .detail-card h2 { font-size: .9375rem; }
  .gateway-state { padding: 12px; }
  .gateway-actions .v-btn { flex: 1 1 auto; }
  .qr-panel { grid-template-columns: 1fr; justify-items: center; }
  .account-uses { grid-template-columns: minmax(0, 1fr); gap: 8px; }
  .owner-row { grid-template-columns: minmax(0, 1fr) auto; gap: 8px; }
  .owner-row .v-input { grid-column: 1; }
  .owner-row .v-btn { grid-column: 2; grid-row: 1; }
  .history-filter { max-width: none; }
  .history :deep(table), .history tbody { display: block; }
  .history thead { position: absolute; clip-path: inset(50%); width: 1px; height: 1px; overflow: hidden; }
  .history tr { display: grid; grid-template-columns: 1fr auto; align-items: center; padding: 12px 0; border-top: 1px solid var(--cqa-line); }
  .history td { height: auto !important; border: 0 !important; padding: 0; }
  .history td:nth-child(n+3) { grid-column: 1 / -1; margin-top: 4px; }
  .history td:empty { display: none; }
}
@media (prefers-reduced-motion: no-preference) {
  .detail-panel { animation: reveal-panel 210ms ease-out; }
  .channel-summary { animation: reveal-panel 260ms ease-out; }
  .gateway-help .v-icon, .conversations strong .v-icon { transition: transform 180ms ease; }
  .conversations:hover strong .v-icon { transform: translate(2px, -2px); }
}
@keyframes reveal-panel {
  from { opacity: 0; transform: translateY(6px); }
  to { opacity: 1; transform: translateY(0); }
}
</style>
