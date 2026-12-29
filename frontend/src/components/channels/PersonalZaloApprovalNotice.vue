<template>
  <NoticeBar v-if="channels.length" :text="t('personal_zalo_approval_notice', { count: pendingCount })" :count="pendingCount" :many="channels.length > 1" data-testid="personal-zalo-notice">
    <v-btn
      v-for="channel in channels" :key="channel.channel_id"
      :to="{ name: 'channel-detail', params: { tenantId, channelId: channel.channel_id }, hash: '#personal-zalo-approvals' }"
      :aria-label="t('personal_zalo_approval_open_channel', { name: channel.name, count: channel.count })"
      color="warning" variant="flat" class="text-none cqa-notice__way"
    >
      <ChannelLabel :channel-id="channel.channel_id" channel-type="personal_zalo_import" :name="channel.name" size="20">
        <span class="cqa-notice-long">{{ t('personal_zalo_approval_open_channel', { name: channel.name, count: channel.count }) }}</span>
        <span class="cqa-notice-short">{{ channels.length > 1 ? `${channel.name} (${channel.count})` : t('notice_review') }}</span>
      </ChannelLabel>
    </v-btn>
  </NoticeBar>
</template>

<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../../api'
import { useTenantEventRefresh } from '../../composables/useTenantEvents'
import NoticeBar from '../NoticeBar.vue'
import ChannelLabel from './ChannelLabel.vue'

interface PendingChannel {
  channel_id: string
  name: string
  count: number
}

const props = defineProps<{ tenantId: string }>()
const { t } = useI18n()
const channels = ref<PendingChannel[]>([])
const pendingCount = computed(() => channels.value.reduce((total, channel) => total + channel.count, 0))
let request: AbortController | undefined

async function refreshPending() {
  request?.abort()
  const attempt = new AbortController()
  request = attempt
  try {
    const { data } = await api.get<{ channels: PendingChannel[] }>(
      `/tenants/${props.tenantId}/personal-zalo/approvals/pending`,
      { signal: attempt.signal },
    )
    if (!attempt.signal.aborted) channels.value = data.channels
  } catch (err) {
    const status = (err as { response?: { status?: number } }).response?.status
    if (!attempt.signal.aborted && (status === 401 || status === 403 || status === 404)) {
      channels.value = []
    }
  }
}

onMounted(refreshPending)
useTenantEventRefresh(() => props.tenantId, 'personal_zalo_approvals_updated', refreshPending)
onUnmounted(() => request?.abort())
</script>
