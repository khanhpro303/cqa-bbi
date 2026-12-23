<template>
  <!-- v-select for choosing a channel: the same props and events, with each
       channel's photo or logo in the list and in the field. -->
  <v-select :items="items" :item-title="itemTitle" :item-value="itemValue">
    <template #item="{ props: itemProps, item }">
      <v-list-item v-bind="itemProps" role="option">
        <template #prepend>
          <span class="channel-select__media">
            <v-icon v-if="iconOf(item)" :icon="iconOf(item)" size="20" color="medium-emphasis" />
            <ChannelAvatar v-else v-bind="avatarOf(item)" size="24" variant="badge" aria-hidden="true" />
          </span>
        </template>
      </v-list-item>
    </template>
    <template #selection="{ item }">
      <span class="channel-select__selection">
        <v-icon v-if="iconOf(item)" :icon="iconOf(item)" size="18" color="medium-emphasis" />
        <ChannelAvatar v-else v-bind="avatarOf(item)" size="20" variant="badge"
          class="channel-select__avatar" aria-hidden="true" />
        <span class="channel-select__name">{{ titleOf(item) }}</span>
      </span>
    </template>
  </v-select>
</template>

<script setup lang="ts">
import { useChannelDirectory } from '../../composables/useChannelDirectory'
import ChannelAvatar from './ChannelAvatar.vue'

// An option may carry `channel_type` and `avatar_url` (otherwise looked up by id),
// or an `icon` when it is not a channel (such as an email sender).
type ChannelOption = Record<string, any>

const props = withDefaults(defineProps<{
  /** The value is a channel id; '' stands for "all channels" or "automatic". */
  items: readonly ChannelOption[]
  itemTitle?: string
  itemValue?: string
  /** Item field with the channel id, when the value is something else. */
  itemChannelId?: string
}>(), { itemTitle: 'title', itemValue: 'value', itemChannelId: '' })

const { describeChannel } = useChannelDirectory()

function iconOf(item: ChannelOption): string { return item.icon || (item[props.itemValue] ? '' : 'mdi-forum-outline') }
function titleOf(item: ChannelOption) { return item[props.itemTitle] }
function avatarOf(item: ChannelOption) {
  const channel = describeChannel({
    id: item[props.itemChannelId || props.itemValue], type: item.channel_type, avatarUrl: item.avatar_url,
  })
  return { channelId: channel.id, channelType: channel.type, avatarUrl: channel.avatarUrl }
}
</script>

<style scoped>
.channel-select__media {
  display: inline-grid;
  place-items: center;
  width: 24px;
  margin-inline-end: 12px;
}
.channel-select__selection { display: inline-flex; align-items: center; gap: 8px; min-width: 0; max-width: 100%; }
.channel-select__avatar { flex: none; }
.channel-select__name { min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
</style>
