<template>
  <!-- A channel's photo or logo next to its name: buttons, chips, table cells, lists.
       Pass what the screen has; type and photo are looked up by channel id. -->
  <span class="channel-label">
    <ChannelAvatar :channel-type="channel.type" :channel-id="channel.id" :avatar-url="channel.avatarUrl"
      :name="channel.name" :size="size" variant="badge" class="channel-label__avatar" aria-hidden="true" />
    <span class="channel-label__name" :title="channel.name || undefined"><slot>{{ channel.name }}</slot></span>
  </span>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useChannelDirectory } from '../../composables/useChannelDirectory'
import ChannelAvatar from './ChannelAvatar.vue'

const props = withDefaults(defineProps<{
  channelId?: string | null
  name?: string | null
  channelType?: string | null
  avatarUrl?: string | null
  size?: number | string
}>(), { channelId: '', name: '', channelType: '', avatarUrl: '', size: 18 })

const { describeChannel } = useChannelDirectory()
const channel = computed(() => describeChannel({
  id: props.channelId, name: props.name, type: props.channelType, avatarUrl: props.avatarUrl,
}))
</script>

<style scoped>
.channel-label {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  min-width: 0;
  max-width: 100%;
  vertical-align: middle;
}
.channel-label__avatar { flex: none; }
.channel-label__name { min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
</style>
