<template>
  <!-- What was asked, by whom and where: on the reader's side of the transcript -->
  <div class="srq" data-testid="ev-request">
    <div class="srq-who">
      <span class="srq-name">{{ who || $t('as_no_requester') }}</span>
      <span v-if="session.in_group && session.group?.name" class="srq-group"><v-icon size="14">mdi-account-group-outline</v-icon><span>{{ session.group.name }}</span></span>
      <time class="srq-time" :datetime="event.at">{{ clockTime(event.at, locale) }}</time>
      <IdentityAvatar :name="who" :src="session.requester?.avatar || photo" size="28" />
    </div>
    <div class="srq-bubble">
      <div class="srq-text">{{ event.text }}</div>
      <a v-if="entryURL" :href="entryURL" target="_blank" rel="noopener noreferrer" class="srq-link"><v-icon size="13">mdi-web</v-icon>{{ entryURL }}</a>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import IdentityAvatar from '../channels/IdentityAvatar.vue'
import type { AgentSession, SessionEvent } from './types'
import { clockTime, personName } from './sessionFormat'

const props = defineProps<{
  event: SessionEvent
  session: AgentSession
  photo?: string
  locale: string
}>()

const who = computed(() => personName(props.session.requester))
const entryURL = computed(() => {
  const input = props.event.input as { entry_url?: string } | undefined
  return typeof input?.entry_url === 'string' ? input.entry_url : ''
})
</script>

<style scoped>
.srq { display: grid; justify-items: end; gap: 6px; margin-block: 0 18px; padding-inline-start: 12%; }
.srq-who { display: flex; align-items: center; justify-content: flex-end; gap: 8px; max-inline-size: 100%; font-size: 0.8125rem; }
.srq-name { min-inline-size: 0; overflow: hidden; font-weight: 600; text-overflow: ellipsis; white-space: nowrap; }
.srq-group { display: inline-flex; align-items: center; gap: 4px; min-inline-size: 0; color: var(--cqa-muted); }
.srq-group > span { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.srq-time { flex: none; color: var(--cqa-muted); font-size: 0.75rem; font-variant-numeric: tabular-nums; }
.srq-bubble {
  display: grid;
  gap: 4px;
  min-inline-size: 0;
  max-inline-size: 100%;
  padding: 10px 14px;
  border-radius: 16px 4px 16px 16px;
  background: rgba(var(--v-theme-on-surface), 0.06);
  font-size: 0.9063rem;
  line-height: 1.55;
}
.srq-text { overflow-wrap: anywhere; white-space: pre-wrap; }
.srq-link { display: inline-flex; align-items: center; gap: 5px; min-inline-size: 0; color: rgb(var(--v-theme-primary)); font-size: 0.8125rem; overflow-wrap: anywhere; text-decoration: none; }
.srq-link:hover { text-decoration: underline; }
</style>
