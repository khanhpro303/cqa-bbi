<!-- The approval notices on a phone: one icon in the top bar instead of two banners over the page. -->
<template>
  <v-menu v-if="total" location="bottom end">
    <template #activator="{ props: activator }">
      <v-btn v-bind="activator" icon size="small" :aria-label="t('approval_bell_label', { count: total })" data-testid="approval-bell">
        <v-badge :content="total" max="99" color="warning">
          <v-icon icon="mdi-account-clock" />
        </v-badge>
      </v-btn>
    </template>

    <v-list density="comfortable" min-width="260" max-width="calc(100vw - 24px)">
      <v-list-subheader>{{ t('approval_bell_title') }}</v-list-subheader>
      <v-list-item v-if="oaCount" data-testid="approval-bell-oa" @click="emit('reviewOa')">
        <v-list-item-title class="d-flex align-center ga-2 text-body-2">
          <img src="/assets/brand/zalo-logo.svg" alt="" width="22" height="22">
          <span class="text-truncate">{{ t('approval_bell_oa') }}</span>
        </v-list-item-title>
        <template #append><v-chip size="small" color="warning" variant="tonal" class="ml-3">{{ oaCount }}</v-chip></template>
      </v-list-item>
      <v-list-item
        v-for="channel in channels" :key="channel.channel_id"
        :to="{ name: 'channel-detail', params: { tenantId, channelId: channel.channel_id }, hash: '#personal-zalo-approvals' }"
        data-testid="approval-bell-personal"
      >
        <v-list-item-title class="text-body-2">
          <ChannelLabel :channel-id="channel.channel_id" channel-type="personal_zalo_import" :name="channel.name" size="22" />
        </v-list-item-title>
        <v-list-item-subtitle class="text-caption">{{ t('approval_bell_personal') }}</v-list-item-subtitle>
        <template #append><v-chip size="small" color="warning" variant="tonal" class="ml-3">{{ channel.count }}</v-chip></template>
      </v-list-item>
    </v-list>
  </v-menu>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { usePersonalZaloPending } from '../composables/usePersonalZaloPending'
import ChannelLabel from './channels/ChannelLabel.vue'

const props = defineProps<{
  tenantId: string
  /** Zalo OA customers waiting; the layout already polls them. */
  oaCount: number
  /** Whether this person reviews personal Zalo. Read once: key the bell on it. */
  personal: boolean
}>()
const emit = defineEmits<{ reviewOa: [] }>()
const { t } = useI18n()
const pending = props.personal ? usePersonalZaloPending(() => props.tenantId) : undefined
const channels = computed(() => pending?.channels.value ?? [])
const total = computed(() => props.oaCount + (pending?.count.value ?? 0))
</script>
