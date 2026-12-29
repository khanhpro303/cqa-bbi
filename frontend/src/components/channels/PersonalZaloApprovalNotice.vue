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
import { useI18n } from 'vue-i18n'
import { usePersonalZaloPending } from '../../composables/usePersonalZaloPending'
import NoticeBar from '../NoticeBar.vue'
import ChannelLabel from './ChannelLabel.vue'

const props = defineProps<{ tenantId: string }>()
const { t } = useI18n()
const { channels, count: pendingCount } = usePersonalZaloPending(() => props.tenantId)
</script>
