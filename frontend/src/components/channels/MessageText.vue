<template>
  <!-- A message's words, with each tagged person as a badge. Kept on one line: the
       parent keeps line breaks, so stray spaces here would show. -->
  <div><template v-for="(part, index) in parts" :key="index"><span v-if="part.mention" class="mention-badge" :title="part.text"><IdentityAvatar :name="mentionLabel(part.mention)" :src="part.mention.avatar_url" size="18" /><span class="mention-badge__name">{{ mentionLabel(part.mention) }}</span></span><template v-else>{{ part.text }}</template></template></div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { mentionLabel, splitMentions, type MessageMention } from '../../utils/mentions'
import IdentityAvatar from './IdentityAvatar.vue'

const props = defineProps<{ text: string, mentions?: MessageMention[] }>()
const parts = computed(() => splitMentions(props.text, props.mentions))
</script>

<style scoped>
.mention-badge {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  max-width: 100%;
  padding: 1px 8px 1px 2px;
  border-radius: 999px;
  /* Follows the bubble's own text color, so it reads on both sides and in dark mode. */
  background: color-mix(in srgb, currentColor 9%, transparent);
  font-weight: 600;
  line-height: 1.3;
  /* The bottom margin lifts the badge onto the words' own middle. */
  margin-block-end: 2px;
  vertical-align: middle;
}
.mention-badge__name { min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
</style>
