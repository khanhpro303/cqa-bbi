<template>
  <div>
    <h3 class="text-h6 mb-2">{{ $t('jobs_chatbot_toggle_select_channels') }}</h3>
    <div class="text-body-2 text-grey-darken-1 mb-4">{{ $t('jobs_chatbot_toggle_channels_hint') }}</div>

    <v-alert v-if="legacyGlobal" type="info" variant="tonal" density="compact" class="mb-3">
      {{ $t('chatbot_legacy_global') }}
    </v-alert>
    <v-switch v-if="canManagePersonal"
      :model-value="allSelected"
      color="primary"
      hide-details
      :label="$t('chatbot_all_zalo_channels')"
      class="mb-2"
      @update:model-value="(v: any) => toggleAll(!!v)"
    />

    <div v-if="!oaChannels.length" class="text-center text-grey py-8">
      {{ $t('no_data') }}
    </div>
    <v-list v-else>
      <v-list-item v-for="ch in oaChannels" :key="ch.id">
        <template #prepend>
          <v-checkbox-btn
            :model-value="allSelected || (legacyGlobal && ch.channel_type === 'zalo_oa') || isChecked(selectionKey(ch))"
            :disabled="allSelected"
            @update:model-value="(v: any) => toggleOne(selectionKey(ch), !!v)"
          />
        </template>
        <v-list-item-title>
          <ChannelLabel :channel-id="ch.id" :channel-type="ch.channel_type" :avatar-url="ch.avatar_url" :name="ch.name" size="24" />
        </v-list-item-title>
        <v-list-item-subtitle>
          <v-chip size="x-small" :color="ch.channel_type === 'zalo_oa' ? 'blue' : 'indigo'" variant="tonal">
            {{ channelTypeLabel(ch.channel_type, $t) }}
          </v-chip>
        </v-list-item-subtitle>
      </v-list-item>
    </v-list>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted } from 'vue'
import { storeToRefs } from 'pinia'
import { useRoute } from 'vue-router'
import { channelTypeLabel } from '../../utils/channel'
import { useAuthStore } from '../../stores/auth'
import { useChannelStore } from '../../stores/channels'
import ChannelLabel from '../channels/ChannelLabel.vue'

const form = defineModel<Record<string, any>>('form', { required: true })
const route = useRoute()
const channelStore = useChannelStore()
const auth = useAuthStore()
const canManagePersonal = computed(() => ['owner', 'admin'].includes(auth.tenantPerms?.role ?? ''))
function selectionKey(channel: { id: string; channel_type: string }) {
  return channel.channel_type === 'personal_zalo_import' ? 'personal:' + channel.id : channel.id
}
const { channels } = storeToRefs(channelStore)

// The backend is the source of truth for chatbot auto-reply support.
const oaChannels = computed(() =>
  // One that was chosen before it became a staff member's own stays, to be taken off.
  channels.value.filter((c) => (c.supports_auto_reply || (c.staff_account && isChecked(selectionKey(c)))) && c.is_active &&
    (c.channel_type === 'zalo_oa' || (canManagePersonal.value && c.channel_type === 'personal_zalo_import')))
)

const legacyGlobal = computed(() => form.value.input_channel_ids?.[0] === 'global')
const allSelected = computed(() => {
  const ids = (form.value.input_channel_ids as string[]) || []
  return ids.length === 1 && ids[0] === 'global_zalo'
})

function isChecked(id: string): boolean {
  return ((form.value.input_channel_ids as string[]) || []).includes(id)
}

function toggleAll(on: boolean) {
  form.value.input_channel_ids = on ? ['global_zalo'] : []
}

function toggleOne(id: string, on: boolean) {
  const ids = legacyGlobal.value
    ? oaChannels.value.filter(c => c.channel_type === 'zalo_oa').map(c => c.id)
    : (form.value.input_channel_ids as string[]) || []
  form.value.input_channel_ids = on ? [...ids, id] : ids.filter((x) => x !== id)
}

onMounted(() => {
  channelStore.fetchChannels(route.params.tenantId as string)
})
</script>
