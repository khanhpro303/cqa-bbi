<template>
  <div class="channel-badge" :data-testid="`channel-badge-${kind || 'unknown'}`">
    <v-chip v-if="kind" size="x-small" :color="color" variant="tonal" label>{{ $t(`cm_kind_${kind}`) }}</v-chip>
    <div v-if="name" class="text-caption text-medium-emphasis channel-badge-name">
      <ChannelLabel :channel-id="channelId" :channel-type="kind" :name="name" size="16" />
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import ChannelLabel from '../channels/ChannelLabel.vue'
import { channelKindColor } from './labels'

// Which bot and channel a memory row comes from (Insights khách shows the
// memory of Zalo OA, personal Zalo chatbot and Internbot together).
const props = defineProps<{ kind?: string; name?: string; channelId?: string }>()
const color = computed(() => channelKindColor(props.kind))
</script>

<style scoped>
.channel-badge { min-width: 0; }
.channel-badge-name {
  max-width: 180px;
}
</style>
