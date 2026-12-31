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

    <v-card class="cqa-floating" tag="section" :aria-label="$t('campaign_management')">
      <v-progress-linear v-if="loading" indeterminate color="primary" height="2" class="busy" />
      <StatusTiles v-model="status" :items="tiles" :label="$t('campaign_filter_status')" testid="campaign-status" />

      <div class="cqa-tools">
        <v-text-field v-model="search" data-testid="campaign-search" prepend-inner-icon="mdi-magnify" clearable single-line hide-details
          density="compact" :placeholder="$t('campaign_search')" :aria-label="$t('campaign_search')" />
        <v-btn variant="outlined" prepend-icon="mdi-refresh" class="cqa-tool-icon text-none" :loading="loading" @click="load">
          {{ $t('crm_cloudify_refresh') }}
        </v-btn>
      </div>

      <div v-if="shown.length" class="campaign-table-wrap">
        <v-table density="comfortable" class="campaign-table cqa-keep-table">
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
            <tr v-for="({ campaign: c, kind, channel, audience, next }, index) in shown" :key="c.id" class="campaign-row"
              :style="{ '--index': index }" @click="openDashboard(c)">
              <td class="campaign-col-name">
                <div class="campaign-name">
                  <span class="kind" :class="{ 'is-running': c.status === 'active' }" aria-hidden="true"><v-icon size="20">{{ kind.icon }}</v-icon></span>
                  <div class="min-w-0">
                    <button type="button" class="campaign-name-title" @click.stop="openDashboard(c)">{{ c.name }}</button>
                    <div v-if="c.description" class="campaign-name-desc">{{ c.description }}</div>
                    <div class="campaign-name-meta">
                      <ChannelLabel v-if="channel" :channel-id="c.channelId" :name="channel" size="16" />
                      <span>{{ kind.label }}</span>
                    </div>
                    <v-btn
                      v-if="heldBy(c)"
                      size="small"
                      variant="tonal"
                      color="warning"
                      prepend-icon="mdi-hand-back-left-outline"
                      class="campaign-held text-none mt-2"
                      :loading="busyId === c.id"
                      :data-testid="`campaign-held-${c.id}`"
                      @click.stop="heldConfirm = c"
                    >
                      {{ $t('campaign_held', { count: heldBy(c) }) }}
                    </v-btn>
                  </div>
                </div>
              </td>
              <td class="campaign-col-status"><CampaignStatusPill :status="c.status" /></td>
              <td class="campaign-col-groups" :title="audience.names || undefined">
                <v-icon size="16" class="mr-1" aria-hidden="true">mdi-account-group-outline</v-icon>{{ audience.label }}
              </td>
              <td class="campaign-col-next" :data-label="$t('campaign_next_run')">
                <strong v-if="next.time">{{ next.time }}</strong>
                <span v-if="next.note" class="note" :title="next.note">{{ next.note }}</span>
                <template v-if="!next.time && !next.note">—</template>
              </td>
              <td class="campaign-col-sent text-right" :class="{ 'is-none': !c.sentThisMonth }" :data-label="$t('campaign_sent_month')">{{ c.sentThisMonth.toLocaleString(locale) }}</td>
              <td class="campaign-col-actions">
                <div class="campaign-actions d-flex align-center justify-end flex-nowrap ga-1">
                  <v-btn
                    v-if="!c.followUp"
                    icon="mdi-send"
                    size="small"
                    density="comfortable"
                    variant="text"
                    class="is-success"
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
                    class="is-warning"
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
                    class="is-success"
                    :title="$t('campaign_activate')"
                    :aria-label="`${$t('campaign_activate')} — ${c.name}`"
                    @click.stop="onToggle(c, 'active')"
                  />
                  <v-btn
                    icon="mdi-pencil"
                    size="small"
                    density="comfortable"
                    variant="text"
                    class="is-info"
                    :title="$t('edit')"
                    :aria-label="`${$t('edit')} — ${c.name}`"
                    @click.stop="openEdit(c)"
                  />
                  <v-btn
                    icon="mdi-delete"
                    size="small"
                    density="comfortable"
                    variant="text"
                    class="is-error"
                    :title="$t('delete')"
                    :aria-label="`${$t('delete')} — ${c.name}`"
                    @click.stop="confirmId = c.id"
                  />
                </div>
              </td>
            </tr>
          </tbody>
        </v-table>
      </div>
      <v-skeleton-loader v-else-if="loading" type="list-item-avatar-two-line@5" />
      <div v-else class="cqa-empty" data-testid="campaign-empty">
        <v-icon size="34" aria-hidden="true">{{ campaigns.length ? 'mdi-text-box-search-outline' : 'mdi-bullhorn-outline' }}</v-icon>
        <span>{{ $t(campaigns.length ? 'campaign_no_match' : 'campaign_empty') }}</span>
        <v-btn v-if="campaigns.length" size="small" variant="tonal" class="text-none" @click="clearFilters">{{ $t('crm_cloudify_clear_filters') }}</v-btn>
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
    <v-dialog v-model="confirmOpen" :persistent="deletingId !== null" max-width="420">
      <v-card class="cqa-dialog">
        <v-card-title><v-icon color="error" aria-hidden="true">mdi-delete-outline</v-icon>{{ $t('campaign_delete_title') }}</v-card-title>
        <v-card-text>{{ $t('campaign_delete_confirm') }}</v-card-text>
        <v-card-actions>
          <v-spacer />
          <v-btn variant="text" :disabled="deletingId === confirmId" @click="confirmId = null">{{ $t('cancel') }}</v-btn>
          <v-btn color="error" variant="flat" :loading="deletingId === confirmId" @click="onDelete">{{ $t('delete') }}</v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>

    <!-- Customers the AI held: a person decides -->
    <v-dialog v-model="heldConfirmOpen" max-width="460">
      <v-card class="cqa-dialog">
        <v-card-title><v-icon color="warning" aria-hidden="true">mdi-hand-back-left-outline</v-icon>{{ $t('campaign_held_title') }}</v-card-title>
        <v-card-text>
          <div>{{ $t('campaign_held_text', { count: heldConfirm ? heldBy(heldConfirm) : 0 }) }}</div>
          <div class="text-medium-emphasis mt-2">{{ $t('campaign_held_where') }}</div>
        </v-card-text>
        <v-card-actions>
          <v-spacer />
          <v-btn variant="text" @click="heldConfirm = null">{{ $t('cancel') }}</v-btn>
          <v-btn color="warning" variant="flat" data-testid="campaign-held-send" @click="confirmSendHeld">{{ $t('campaign_held_send') }}</v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>

    <!-- Send-before-scheduled-time warning (chỉ với lượt gửi 1 lần chưa tới hẹn) -->
    <v-dialog v-model="sendConfirmOpen" max-width="460">
      <v-card class="cqa-dialog">
        <v-card-title>
          <v-icon color="success" aria-hidden="true">mdi-send-outline</v-icon>
          {{ $t(sendConfirmInfo ? 'campaign_send_early_title' : sendConfirm?.debt ? 'campaign_debt_send_title' : 'campaign_offer_send_title') }}
        </v-card-title>
        <v-card-text>
          <template v-if="sendConfirmInfo">
            <v-alert type="warning" variant="tonal" density="comfortable" class="mb-3">
              {{ $t('campaign_send_early_warning', { time: sendConfirmInfo.time, group: sendConfirmInfo.groupName }) }}
            </v-alert>
            <div class="text-medium-emphasis">{{ $t('campaign_send_early_note') }}</div>
          </template>
          <div v-if="sendConfirm?.offer" class="text-medium-emphasis mt-2">
            {{ $t('campaign_offer_send_note') }}
          </div>
          <div v-else-if="sendConfirm?.debt" class="text-medium-emphasis mt-2">
            {{ $t('campaign_debt_send_note') }}
          </div>
        </v-card-text>
        <v-card-actions>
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
import ChannelLabel from '../channels/ChannelLabel.vue'
import { foldSearchText } from '../chat-memory/labels'
import StatusTiles, { type StatusTile } from '../StatusTiles.vue'
import { useChannelDirectory } from '../../composables/useChannelDirectory'
import CampaignFormDialog from './CampaignFormDialog.vue'
import CampaignStatusPill from './CampaignStatusPill.vue'
import { campaignKind, campaignStatuses, formatRunTime } from './campaigns'
import CampaignDashboardModal from './CampaignDashboardModal.vue'
import {
  listCampaigns,
  sendHeld,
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
const { t, locale } = useI18n()
const tenantId = computed(() => route.params.tenantId as string)
const channelStore = useChannelStore()
const warningsStore = useCampaignWarningsStore()
const { describeChannel } = useChannelDirectory()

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
    const usable = channelStore.channels.filter((ch) => !ch.staff_account && (ch.channel_type === 'zalo_oa' || ch.channel_type === 'personal_zalo_import'))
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
// Apart from busyId: a campaign can be deleted while it is being sent.
const deletingId = ref<string | null>(null)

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
  return { time: formatRunTime(pending[0].at), groupName: pending[0].groupName }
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

// Customers of one-time sends the AI held, who wait for a person.
function heldBy(c: Campaign): number {
  return c.segments.reduce((sum, s) => sum + (s.heldCount ?? 0), 0)
}
const heldConfirm = ref<Campaign | null>(null)
const heldConfirmOpen = computed({
  get: () => heldConfirm.value !== null,
  set: (v) => { if (!v) heldConfirm.value = null },
})
async function confirmSendHeld() {
  const c = heldConfirm.value
  if (!c) return
  heldConfirm.value = null
  await doSendNow(c, true)
}

async function doSendNow(c: Campaign, onlyHeld = false) {
  busyId.value = c.id
  try {
    const personalized = !!c.offer || !!c.debt
    const { sent, fail, held } = await (onlyHeld ? sendHeld : sendNow)(c.id, personalized)
    await load()
    emit('changed')
    if (held > 0) {
      emit('notify', t('campaign_send_held', { sent, held }) + (fail > 0 ? ` ${t('campaign_send_held_failed', { fail })}` : ''), 'warning')
    } else if (personalized && fail > 0) {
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
  const id = confirmId.value
  if (!id || deletingId.value) return
  deletingId.value = id
  try {
    await deleteCampaign(id)
  } catch (e) {
    // Already deleted, e.g. from another tab: same outcome.
    if (!isAxiosError(e) || e.response?.status !== 404) {
      if (!disposed) emit('notify', t('campaign_delete_failed'), 'error')
      return
    }
  } finally {
    deletingId.value = null
  }
  if (disposed) return
  applyCampaigns(campaigns.value.filter(c => c.id !== id))
  confirmId.value = null
  await load()
  emit('changed')
  emit('notify', 'Đã xóa chiến dịch', 'success')
}

// --- What a row says ---
function kindLabel(c: Campaign): string {
  if (c.offer) return `${t('campaign_kind_offer')} · ${c.offer.sku}`
  if (c.followUp) return `${t('campaign_kind_follow_up')} · ${t(`campaign_follow_up_trigger_${c.followUp.trigger}`)}`
  return t(`campaign_kind_${campaignKind(c).kind}`)
}
function audienceOf(c: Campaign): { label: string; names: string } {
  if (c.followUp?.trigger === 'delivery_created') {
    const group = groups.value.find(group => group.channelId === c.channelId && group.zaloGroupId === c.followUp?.internalGroupId)
    return { label: group?.name || t('campaign_follow_up_one_internal_group'), names: group?.name ?? '' }
  }
  if (c.followUp && c.segments.length === 0) return { label: t('campaign_follow_up_all_linked_groups'), names: '' }
  return { label: `${c.segments.length} ${t('campaign_groups_unit')}`, names: [...new Set(c.segments.map(s => s.groupName))].join(', ') }
}
function nextRunOf(c: Campaign): { time: string; note: string } {
  if (c.followUp) {
    const pending = c.pendingFollowUps ? t('campaign_follow_up_pending', { count: c.pendingFollowUps }) : ''
    if (c.nextFollowUpAt) return { time: formatRunTime(c.nextFollowUpAt), note: pending }
    return { time: '', note: pending ? `${pending} · ${t('campaign_follow_up_waiting_schedule')}` : t('campaign_follow_up_waiting_trigger') }
  }
  const next = c.segments.filter(s => s.nextRunAt).sort((a, b) => a.nextRunAt!.localeCompare(b.nextRunAt!))[0]
  return next ? { time: formatRunTime(next.nextRunAt), note: next.groupName } : { time: '', note: '' }
}

// --- Filters ---
const status = ref<CampaignStatus | 'all'>('all')
const search = ref<string | null>('')
const rows = computed(() => campaigns.value.map(campaign => ({
  campaign,
  kind: { ...campaignKind(campaign), label: kindLabel(campaign) },
  channel: describeChannel({ id: campaign.channelId }).name,
  audience: audienceOf(campaign),
  next: nextRunOf(campaign),
})))
const found = computed(() => {
  const words = foldSearchText(search.value)
  return rows.value.filter(({ campaign, kind, channel, audience }) => !words ||
    foldSearchText([campaign.name, campaign.description, kind.label, channel, audience.label, audience.names].join(' ')).includes(words))
})
const shown = computed(() => found.value.filter(({ campaign }) => status.value === 'all' || campaign.status === status.value))
const tiles = computed<StatusTile<CampaignStatus | 'all'>[]>(() => [
  { value: 'all', label: t('campaign_all'), icon: 'mdi-bullhorn-outline', count: found.value.length },
  ...campaignStatuses.map(item => ({
    ...item, label: t(`campaign_status_${item.value}`), count: found.value.filter(({ campaign }) => campaign.status === item.value).length,
  })),
])
function clearFilters() {
  search.value = ''
  status.value = 'all'
}

onMounted(async () => {
  await loadReferenceData()
  await load()
})
defineExpose({ openCreate, reload: load })
</script>

<style scoped>
.busy { position: absolute; inset: 0 0 auto; z-index: 1; }
.campaign-table-wrap {
  container: campaigns / inline-size;
  overflow-x: auto;
  border-top: 1px solid var(--cqa-line);
}

.campaign-table :deep(thead th) {
  height: 42px;
  white-space: nowrap;
  font-size: 0.8125rem;
  font-weight: 600;
  color: var(--cqa-muted);
  background: var(--cqa-tint);
  letter-spacing: normal;
  border-bottom: 1px solid var(--cqa-line) !important;
}

.campaign-table :deep(th),
.campaign-table :deep(td) {
  padding: 14px 12px;
  vertical-align: middle;
}
.campaign-table :deep(th) { padding-block: 0; }

.campaign-table :deep(tbody tr > td) {
  height: auto;
  border-bottom: 1px solid var(--cqa-line) !important;
}
.campaign-table :deep(tbody tr:last-child > td) { border-bottom: 0 !important; }

.campaign-table :deep(th:first-child),
.campaign-table :deep(td:first-child) {
  padding-inline-start: 20px;
}

.campaign-table :deep(th:last-child),
.campaign-table :deep(td:last-child) {
  padding-inline-end: 16px;
}

.campaign-col-name { min-width: 280px; }
.campaign-name { display: flex; align-items: flex-start; gap: 14px; }
.kind {
  display: grid; place-items: center; flex: none; width: 40px; height: 40px; border-radius: 12px;
  background: rgba(var(--v-theme-on-surface), 0.06); color: var(--cqa-muted);
  transition: transform 0.25s cubic-bezier(0.2, 0.8, 0.2, 1);
}
.kind.is-running { background: rgba(var(--v-theme-primary), 0.1); color: rgb(var(--v-theme-primary)); }
.campaign-row:hover .kind { transform: scale(1.06); }
.campaign-name-title {
  padding: 0; border: 0; border-radius: 4px; background: none; color: inherit; cursor: pointer;
  font: inherit; font-size: 0.9375rem; font-weight: 650; line-height: 1.4; text-align: start; overflow-wrap: anywhere;
}
.campaign-row:hover .campaign-name-title { color: rgb(var(--v-theme-primary)); }
.campaign-name-title:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: 3px; }
.campaign-name-desc {
  display: -webkit-box; -webkit-box-orient: vertical; -webkit-line-clamp: 2; line-clamp: 2; overflow: hidden;
  margin-top: 2px; color: var(--cqa-muted); font-size: 0.8125rem; line-height: 1.45; overflow-wrap: anywhere;
}
.campaign-name-meta { display: flex; align-items: center; flex-wrap: wrap; gap: 4px 12px; margin-top: 6px; color: var(--cqa-muted); font-size: 0.75rem; }

.campaign-col-status,
.campaign-col-groups,
.campaign-col-sent,
.campaign-col-actions {
  width: 1%;
  white-space: nowrap;
}
td.campaign-col-groups { max-width: 210px; overflow: hidden; text-overflow: ellipsis; font-size: 0.8125rem; }

.campaign-col-next {
  min-width: 150px;
  font-variant-numeric: tabular-nums;
}
.campaign-col-next strong { display: block; font-size: 0.875rem; font-weight: 600; }
.note { display: block; max-width: 230px; overflow: hidden; color: var(--cqa-muted); font-size: 0.8125rem; text-overflow: ellipsis; white-space: nowrap; }

td.campaign-col-sent {
  font-weight: 650;
  font-variant-numeric: tabular-nums;
}
.campaign-col-sent.is-none { color: var(--cqa-muted); font-weight: 400; }

.campaign-actions {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  flex-wrap: nowrap;
  gap: 4px;
}
/* Quiet until the pointer or the keyboard is on one; then it says what it does. */
.campaign-actions :deep(.v-btn) { flex-shrink: 0; color: var(--cqa-muted); transition: color 0.2s ease; }
.campaign-actions :deep(.v-btn:is(:hover, :focus-visible)) { color: rgb(var(--tone)); }
.is-success { --tone: var(--v-theme-success); }
.is-warning { --tone: var(--v-theme-warning); }
.is-info { --tone: var(--v-theme-info); }
.is-error { --tone: var(--v-theme-error); }

.campaign-row {
  cursor: pointer;
  transition: background-color 0.15s ease;
  animation: row-in 0.4s cubic-bezier(0.2, 0.8, 0.2, 1) backwards;
  animation-delay: calc(min(var(--index), 10) * 30ms);
}
.campaign-row:hover { background-color: var(--cqa-tint); }
@keyframes row-in { from { opacity: 0; transform: translateY(10px); } }

@container campaigns (max-width: 1060px) {
  .campaign-table :deep(th), .campaign-table :deep(td) { padding-inline: 8px; }
  .campaign-col-name { min-width: 205px; }
  .campaign-name { gap: 12px; }
  th.campaign-col-sent { white-space: normal; }
  td.campaign-col-groups { max-width: 130px; }
  .campaign-col-next { min-width: 130px; }
  .note { max-width: 145px; }
}
/* No room for six columns: each campaign becomes a block of its own. */
@container campaigns (max-width: 860px) {
  .campaign-table :deep(table), .campaign-table :deep(tbody) { display: block; }
  .campaign-table :deep(thead) { position: absolute; width: 1px; height: 1px; overflow: hidden; clip-path: inset(50%); }
  .campaign-row { display: grid; grid-template-columns: minmax(0, 1fr) auto; gap: 10px 12px; padding: 16px 20px 10px; }
  .campaign-row + .campaign-row { border-top: 1px solid var(--cqa-line); }
  .campaign-table :deep(tbody tr.campaign-row > td) { display: block; width: auto; min-width: 0; padding: 0; border: 0 !important; }
  .campaign-table :deep(tbody tr.campaign-row > .campaign-col-name) { grid-column: 1 / -1; }
  .campaign-table :deep(tbody tr.campaign-row > .campaign-col-groups) { max-width: none; text-align: end; }
  .note { max-width: 100%; }
  .campaign-table :deep(tbody tr.campaign-row > [data-label])::before { content: attr(data-label); display: block; color: var(--cqa-muted); font-size: 0.75rem; font-weight: 400; }
  .campaign-table :deep(tbody tr.campaign-row > .campaign-col-actions) { grid-column: 1 / -1; padding-top: 6px; border-top: 1px solid var(--cqa-line) !important; }
}
@container campaigns (max-width: 600px) { .campaign-row { padding-inline: 14px; } }
@media (prefers-reduced-motion: reduce) {
  .campaign-row { animation: none; }
  .kind { transition: none; }
}
</style>
