<template>
  <div>
    <v-alert
      v-if="warningsStore.count > 0 && warningsStore.currentTenantId === tenantId"
      type="warning"
      variant="tonal"
      density="comfortable"
      class="mb-3"
      icon="mdi-bell-alert"
    >
      {{ $t('campaign_channel_inactive_warning', { count: warningsStore.count }) }}
      <ul class="pl-5 mt-1">
        <li v-for="w in warningsStore.warnings" :key="w.campaignId" class="text-break">
          <strong>{{ w.campaignName }}</strong> — {{ $t('campaign_warning_channel_off', { type: $t(w.channelTypeKey), channel: w.channelName }) }}
        </li>
      </ul>
    </v-alert>

    <v-card :loading="loading">
      <div class="campaign-table-wrap">
        <v-table density="comfortable" hover class="campaign-table">
          <thead>
            <tr>
              <th scope="col" class="campaign-col-name">{{ $t('campaign_name') }}</th>
              <th scope="col" class="campaign-col-status">{{ $t('status') }}</th>
              <th scope="col" class="campaign-col-groups">{{ $t('campaign_group_gmf') }}</th>
              <th scope="col" class="campaign-col-next">{{ $t('campaign_next_run') }}</th>
              <th scope="col" class="campaign-col-sent text-right">{{ $t('campaign_sent_month') }}</th>
              <th scope="col" class="campaign-col-actions text-right">{{ $t('actions') }}</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="c in campaigns" :key="c.id" class="campaign-row" @click="openDashboard(c)">
              <td class="campaign-col-name py-3">
                <div class="font-weight-bold text-primary campaign-name-title">{{ c.name }}</div>
                <div class="text-caption text-medium-emphasis campaign-name-desc">{{ c.description || '—' }}</div>
                <div v-if="c.offer" class="text-caption text-medium-emphasis mt-1">
                  {{ $t('campaign_kind_offer') }} · {{ c.offer.sku }}
                </div>
                <div v-else-if="c.debt" class="text-caption text-medium-emphasis mt-1">
                  {{ $t('campaign_kind_debt') }}
                </div>
                <div v-else-if="c.followUp" class="text-caption text-medium-emphasis mt-1">
                  {{ $t('campaign_kind_follow_up') }} · {{ $t('campaign_follow_up_trigger_' + c.followUp.trigger) }}
                  <span v-if="c.pendingFollowUps"> · {{ $t('campaign_follow_up_pending', { count: c.pendingFollowUps }) }}</span>
                </div>
              </td>
              <td class="campaign-col-status">
                <v-chip :color="statusColor(c.status)" size="small" variant="flat" class="font-weight-bold">
                  <v-icon start size="12">{{ statusIcon(c.status) }}</v-icon>
                  {{ $t('campaign_status_' + c.status) }}
                </v-chip>
              </td>
              <td class="campaign-col-groups">
                <v-chip size="small" color="teal" variant="tonal">
                  <v-icon start size="14">mdi-account-group</v-icon>
                  <template v-if="c.followUp?.trigger === 'delivery_created'">
                    {{ groups.find(group => group.channelId === c.channelId && group.zaloGroupId === c.followUp?.internalGroupId)?.name || $t('campaign_follow_up_one_internal_group') }}
                  </template>
                  <template v-else>
                    {{ c.followUp && c.segments.length === 0 ? $t('campaign_follow_up_all_linked_groups') : `${c.segments.length} ${$t('campaign_groups_unit')}` }}
                  </template>
                </v-chip>
              </td>
              <td class="campaign-col-next text-body-2">{{ nextRunLabel(c) }}</td>
              <td class="campaign-col-sent text-right font-weight-medium">{{ c.sentThisMonth.toLocaleString() }}</td>
              <td class="campaign-col-actions py-2">
                <div class="campaign-actions d-flex align-center justify-end flex-nowrap ga-1">
                  <v-btn
                    v-if="!c.followUp"
                    icon="mdi-send"
                    size="small"
                    density="comfortable"
                    variant="text"
                    color="success"
                    :loading="busyId === c.id"
                    :title="$t('campaign_send_now')"
                    :aria-label="`${$t('campaign_send_now')} — ${c.name}`"
                    @click.stop="onSendNow(c)"
                  />
                  <v-btn
                    v-if="c.status === 'active'"
                    icon="mdi-pause"
                    size="small"
                    density="comfortable"
                    variant="text"
                    color="warning"
                    :title="$t('campaign_pause')"
                    :aria-label="`${$t('campaign_pause')} — ${c.name}`"
                    @click.stop="onToggle(c, 'paused')"
                  />
                  <v-btn
                    v-else-if="c.status === 'paused' || c.status === 'draft'"
                    icon="mdi-play"
                    size="small"
                    density="comfortable"
                    variant="text"
                    color="success"
                    :title="$t('campaign_activate')"
                    :aria-label="`${$t('campaign_activate')} — ${c.name}`"
                    @click.stop="onToggle(c, 'active')"
                  />
                  <v-btn
                    icon="mdi-pencil"
                    size="small"
                    density="comfortable"
                    variant="text"
                    color="blue"
                    :title="$t('edit')"
                    :aria-label="`${$t('edit')} — ${c.name}`"
                    @click.stop="openEdit(c)"
                  />
                  <v-btn
                    icon="mdi-delete"
                    size="small"
                    density="comfortable"
                    variant="text"
                    color="error"
                    :title="$t('delete')"
                    :aria-label="`${$t('delete')} — ${c.name}`"
                    @click.stop="confirmId = c.id"
                  />
                </div>
              </td>
            </tr>
            <tr v-if="campaigns.length === 0 && !loading">
              <td colspan="6" class="text-center py-8 text-medium-emphasis text-body-2">
                <v-icon size="40" color="grey-lighten-1" class="mb-2" aria-hidden="true">mdi-bullhorn-outline</v-icon>
                <div>{{ $t('campaign_empty') }}</div>
              </td>
            </tr>
          </tbody>
        </v-table>
      </div>
    </v-card>

    <!-- Create / edit dialog -->
    <CampaignFormDialog
      v-model="formOpen"
      :groups="groups"
      :channels="channels"
      :editing="editing"
      @saved="onSaved"
      @error="(key) => $emit('notify', $t(key), 'error')"
    />

    <!-- Per-campaign dashboard (row drill-down) -->
    <CampaignDashboardModal v-model="dashboardOpen" :campaign="dashboardCampaign" />

    <!-- Delete confirm -->
    <v-dialog v-model="confirmOpen" max-width="420">
      <v-card>
        <v-card-title class="text-body-1 font-weight-bold">{{ $t('campaign_delete_title') }}</v-card-title>
        <v-card-text class="text-body-2">{{ $t('campaign_delete_confirm') }}</v-card-text>
        <v-card-actions>
          <v-spacer />
          <v-btn variant="text" @click="confirmId = null">{{ $t('cancel') }}</v-btn>
          <v-btn color="error" variant="tonal" @click="onDelete">{{ $t('delete') }}</v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>

    <!-- Send-before-scheduled-time warning (chỉ với lượt gửi 1 lần chưa tới hẹn) -->
    <v-dialog v-model="sendConfirmOpen" max-width="460">
      <v-card>
        <v-card-title class="text-subtitle-1 font-weight-bold px-6 pt-5">
          {{ $t(sendConfirmInfo ? 'campaign_send_early_title' : sendConfirm?.debt ? 'campaign_debt_send_title' : 'campaign_offer_send_title') }}
        </v-card-title>
        <v-card-text class="px-6 pb-0">
          <template v-if="sendConfirmInfo">
            <v-alert type="warning" variant="tonal" density="comfortable" class="mb-3">
              {{ $t('campaign_send_early_warning', { time: sendConfirmInfo.time, group: sendConfirmInfo.groupName }) }}
            </v-alert>
            <div class="text-body-2 text-grey-darken-1">{{ $t('campaign_send_early_note') }}</div>
          </template>
          <div v-if="sendConfirm?.offer" class="text-body-2 text-medium-emphasis mt-2">
            {{ $t('campaign_offer_send_note') }}
          </div>
          <div v-else-if="sendConfirm?.debt" class="text-body-2 text-medium-emphasis mt-2">
            {{ $t('campaign_debt_send_note') }}
          </div>
        </v-card-text>
        <v-card-actions class="px-6 pb-5 pt-3 ga-2">
          <v-spacer />
          <v-btn variant="text" :disabled="busyId === sendConfirm?.id" @click="sendConfirm = null">
            {{ $t('cancel') }}
          </v-btn>
          <v-btn color="success" variant="flat" :loading="busyId === sendConfirm?.id" @click="confirmSendNow">
            {{ $t('campaign_send_now') }}
          </v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>
  </div>
</template>

<script setup lang="ts">
import { channelTypeLabel } from '../../utils/channel'
import { isAxiosError } from 'axios'
import { ref, computed, onMounted, onBeforeUnmount } from 'vue'
import { useRoute } from 'vue-router'
import { useI18n } from 'vue-i18n'
import CampaignFormDialog from './CampaignFormDialog.vue'
import CampaignDashboardModal from './CampaignDashboardModal.vue'
import {
  listCampaigns,
  sendNow,
  setCampaignStatus,
  deleteCampaign,
} from './campaignsApi'
import api from '../../api'
import { useChannelStore } from '../../stores/channels'
import { useCampaignWarningsStore } from '../../stores/campaignWarnings'
import type { Campaign, CampaignChannelOption, CampaignGroupOption, CampaignStatus } from './types'

const emit = defineEmits<{ notify: [text: string, color: string]; changed: [] }>()

const route = useRoute()
const { t } = useI18n()
const tenantId = computed(() => route.params.tenantId as string)
const channelStore = useChannelStore()
const warningsStore = useCampaignWarningsStore()

const groups = ref<CampaignGroupOption[]>([])
const channels = ref<CampaignChannelOption[]>([])
let disposed = false
onBeforeUnmount(() => { disposed = true })

async function loadReferenceData() {
  try {
    const { data } = await api.get<{ id: string; name: string; channel_id?: string; zalo_group_id?: string; customer_code?: string; customer_codes?: string[] }[]>(`/tenants/${tenantId.value}/crm/groups`)
    groups.value = (data ?? []).map((group) => ({
      id: group.id,
      name: group.name,
      channelId: group.channel_id,
      zaloGroupId: group.zalo_group_id,
      customerCodes: group.customer_codes?.length ? group.customer_codes : group.customer_code ? [group.customer_code] : [],
    }))
  } catch {
    groups.value = []
  }
  if (disposed || !warningsStore.canView) return
  try {
    await channelStore.fetchChannels(tenantId.value)
    const usable = channelStore.channels.filter((ch) => ch.channel_type === 'zalo_oa' || ch.channel_type === 'personal_zalo_import')
    channels.value = usable.map((ch) => ({
      id: ch.id,
      channelType: ch.channel_type as CampaignChannelOption['channelType'],
      name: `${ch.name} · ${channelTypeLabel(ch.channel_type, t)}${ch.is_active ? '' : ` ${t('campaign_channel_inactive_suffix')}`}`,
    }))
  } catch {
    channels.value = []
  }
}

const campaigns = ref<Campaign[]>([])
const loading = ref(false)
const busyId = ref<string | null>(null)

const formOpen = ref(false)
const editing = ref<Campaign | null>(null)

const dashboardOpen = ref(false)
const dashboardCampaign = ref<Campaign | null>(null)

function openDashboard(c: Campaign) {
  dashboardCampaign.value = c
  dashboardOpen.value = true
}

const confirmId = ref<string | null>(null)
const confirmOpen = computed({
  get: () => confirmId.value !== null,
  set: (v) => { if (!v) confirmId.value = null },
})

function applyCampaigns(rows: Campaign[]) {
  campaigns.value = rows
  warningsStore.setCampaigns(tenantId.value, rows)
}

// Keep confirmed changes even if the follow-up list request fails.
function applySaved(saved: Campaign) {
  const rows = campaigns.value.slice()
  const index = rows.findIndex(row => row.id === saved.id)
  if (index < 0) rows.unshift(saved)
  else rows[index] = saved
  applyCampaigns(rows)
}

let loadRequest = 0

async function load() {
  if (disposed) return
  const request = ++loadRequest
  const tenant = tenantId.value
  loading.value = true
  try {
    const result = await listCampaigns()
    if (!disposed && request === loadRequest && tenant === tenantId.value) applyCampaigns(result)
  } catch {
    if (!disposed && request === loadRequest && tenant === tenantId.value) emit('notify', 'Lỗi tải chiến dịch', 'error')
  } finally {
    if (request === loadRequest) loading.value = false
  }
}

function openCreate() {
  editing.value = null
  formOpen.value = true
}

function openEdit(c: Campaign) {
  editing.value = c
  formOpen.value = true
}

function channelMessage(key: string, campaign: Campaign) {
  const channel = warningsStore.canView && channelStore.channels.find(ch =>
    ch.tenant_id === tenantId.value && ch.id === campaign.channelId)
  const label = channel && (channel.channel_type === 'zalo_oa' || channel.channel_type === 'personal_zalo_import')
    ? t('campaign_channel_label', {
        type: t(channel.channel_type === 'zalo_oa' ? 'channel_zalo' : 'channel_personal_zalo'),
        channel: channel.name,
      })
    : t('campaign_channel')
  return t(key, { campaign: campaign.name, channel: label })
}

async function onSaved(saved: Campaign, warnKey?: string) {
  if (disposed) return
  applySaved(saved)
  await load()
  emit('changed')
  if (warnKey) {
    emit('notify', channelMessage(warnKey, saved), 'warning')
  } else {
    emit('notify', 'Đã lưu chiến dịch', 'success')
  }
}

// "Gửi trước giờ hẹn" warning modal — only for one-time segments not yet due.
const sendConfirm = ref<Campaign | null>(null)
const sendConfirmOpen = computed({
  get: () => sendConfirm.value !== null,
  set: (v) => { if (!v) sendConfirm.value = null },
})

// Earliest one-time segment whose scheduled time hasn't arrived yet, if any.
function earliestPendingOnce(c: Campaign): { time: string; groupName: string } | null {
  const now = Date.now()
  const pending = c.segments
    .filter((s) => s.scheduleKind === 'once')
    .map((s) => ({ at: s.nextRunAt ?? s.runAt, groupName: s.groupName }))
    .filter((s): s is { at: string; groupName: string } => !!s.at && new Date(s.at).getTime() > now)
    .sort((a, b) => a.at.localeCompare(b.at))
  if (pending.length === 0) return null
  return { time: formatDateTime(pending[0].at), groupName: pending[0].groupName }
}

const sendConfirmInfo = computed(() =>
  sendConfirm.value ? earliestPendingOnce(sendConfirm.value) : null,
)

function onSendNow(c: Campaign) {
  // Warn before sending a one-time campaign ahead of its scheduled time;
  // otherwise (recurring, or already due) send immediately as before.
  if (c.offer || c.debt || earliestPendingOnce(c)) {
    sendConfirm.value = c
    return
  }
  void doSendNow(c)
}

async function confirmSendNow() {
  const c = sendConfirm.value
  if (!c) return
  sendConfirm.value = null
  await doSendNow(c)
}

async function doSendNow(c: Campaign) {
  busyId.value = c.id
  try {
    const personalized = !!c.offer || !!c.debt
    const { sent, fail } = await sendNow(c.id, personalized)
    await load()
    emit('changed')
    if (personalized && fail > 0) {
      emit('notify', t('campaign_offer_send_partial', { sent, fail }), 'warning')
    } else if (c.debt && sent === 0) {
      emit('notify', t('campaign_debt_send_none'), 'warning')
    } else if (c.offer && sent === 0) {
      emit('notify', t('campaign_offer_send_none'), 'warning')
    } else {
      emit('notify', `Đã gửi ${sent.toLocaleString()} tin`, 'success')
    }
  } catch (error) {
    const e = isAxiosError<{ error?: string }>(error) ? error : undefined
    const code = e?.response?.data?.error
    if (code === 'channel_inactive' || code === 'channel_not_found') {
      emit('notify', channelMessage('campaign_send_channel_inactive', c), 'error')
    } else if (c.offer && e && (!e.response || [502, 503, 504].includes(e.response.status))) {
      emit('notify', t('campaign_offer_send_unknown'), 'warning')
      await load()
      emit('changed')
    } else {
      emit('notify', 'Gửi thất bại', 'error')
    }
  } finally {
    busyId.value = null
  }
}

async function onToggle(c: Campaign, status: CampaignStatus) {
  busyId.value = c.id
  try {
    const updated = await setCampaignStatus(c.id, status)
    if (disposed) return
    applySaved(updated ?? { ...c, status })
    await load()
    emit('changed')
  } catch (e: any) {
    const code = e?.response?.data?.error
    if (code === 'channel_inactive' || code === 'channel_not_found') {
      emit('notify', channelMessage('campaign_activate_channel_inactive', c), 'error')
    } else if (c.followUp && code === 'follow_up_watch_disabled') {
      emit('notify', t('campaign_follow_up_watch_disabled'), 'error')
    } else if (c.followUp?.trigger === 'delivery_created' && code === 'follow_up_internal_group_confirmation_required') {
      emit('notify', t('campaign_follow_up_error_internal_group_confirmation_required'), 'error')
    } else if (c.followUp?.trigger === 'delivery_created' && code === 'follow_up_internal_target_unavailable') {
      emit('notify', t('campaign_follow_up_error_internal_target_unavailable'), 'error')
    } else if (c.offer && code === 'offer_invalid_schedule') {
      emit('notify', t('campaign_offer_error_invalid_schedule'), 'error')
    } else {
      emit('notify', t('campaign_status_update_failed'), 'error')
    }
  } finally {
    busyId.value = null
  }
}

async function onDelete() {
  if (!confirmId.value) return
  const id = confirmId.value
  await deleteCampaign(id)
  if (disposed) return
  applyCampaigns(campaigns.value.filter(c => c.id !== id))
  confirmId.value = null
  await load()
  emit('changed')
  emit('notify', 'Đã xóa chiến dịch', 'success')
}

// --- helpers ---
function statusColor(s: CampaignStatus): string {
  return { draft: 'grey', active: 'success', paused: 'warning', done: 'blue-grey' }[s]
}
function statusIcon(s: CampaignStatus): string {
  return {
    draft: 'mdi-file-outline',
    active: 'mdi-play-circle',
    paused: 'mdi-pause-circle',
    done: 'mdi-check-circle',
  }[s]
}
function nextRunLabel(c: Campaign): string {
  if (c.followUp) {
    if (!c.nextFollowUpAt) return c.pendingFollowUps ? t('campaign_follow_up_waiting_schedule') : t('campaign_follow_up_waiting_trigger')
    const pending = c.pendingFollowUps ? ` · ${t('campaign_follow_up_pending', { count: c.pendingFollowUps })}` : ''
    return `${formatDateTime(c.nextFollowUpAt)}${pending}`
  }
  const upcoming = c.segments
    .map((s) => s.nextRunAt)
    .filter((d): d is string => !!d)
    .sort()
  if (upcoming.length === 0) return '—'
  const next = c.segments.find((s) => s.nextRunAt === upcoming[0])
  return `${formatDateTime(upcoming[0])} · ${next?.groupName ?? ''}`
}
function formatDateTime(iso?: string): string {
  if (!iso) return '—'
  const d = new Date(iso)
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${pad(d.getDate())}/${pad(d.getMonth() + 1)} ${pad(d.getHours())}:${pad(d.getMinutes())}`
}

onMounted(async () => {
  await loadReferenceData()
  await load()
})
defineExpose({ openCreate, reload: load })
</script>

<style scoped>
.campaign-table-wrap {
  overflow-x: auto;
  -webkit-overflow-scrolling: touch;
}

.campaign-table :deep(thead th) {
  white-space: nowrap;
  font-size: 0.8125rem;
  font-weight: 600;
  color: rgba(var(--v-theme-on-surface), 0.72);
  background: rgba(var(--v-theme-on-surface), 0.025);
  letter-spacing: normal;
}

.campaign-table :deep(th),
.campaign-table :deep(td) {
  padding: 10px 12px;
  vertical-align: middle;
}

.campaign-table :deep(tbody tr > td) {
  height: auto;
}

.campaign-table :deep(th:first-child),
.campaign-table :deep(td:first-child) {
  padding-inline-start: 16px;
}

.campaign-table :deep(th:last-child),
.campaign-table :deep(td:last-child) {
  padding-inline-end: 16px;
}

.campaign-col-name {
  min-width: 240px;
}

.campaign-name-title,
.campaign-name-desc {
  line-height: 1.4;
  overflow-wrap: anywhere;
}

.campaign-col-status,
.campaign-col-groups,
.campaign-col-sent,
.campaign-col-actions {
  width: 1%;
  white-space: nowrap;
}

.campaign-col-next {
  min-width: 180px;
  font-variant-numeric: tabular-nums;
}

.campaign-col-sent {
  font-variant-numeric: tabular-nums;
}

.campaign-actions {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  flex-wrap: nowrap;
  gap: 4px;
}

.campaign-actions :deep(.v-btn) {
  flex-shrink: 0;
}

.campaign-row {
  cursor: pointer;
  transition: background-color 0.15s ease;
}

.campaign-row:hover {
  background-color: rgba(var(--v-theme-on-surface), 0.04);
}
</style>
