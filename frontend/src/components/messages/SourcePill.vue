<!-- One source of conversations: a chat app, or the one page of it that was chosen. -->
<template>
  <button type="button" class="inbox-kind" :class="[`is-${state}`, { 'has-pages': pages }]" :aria-pressed="state === 'on' ? pressed : undefined" :aria-disabled="state === 'soon' || undefined">
    <ChannelAvatar :channel-type="type" :channel-id="channelId" :avatar-url="avatarUrl" size="18" aria-hidden="true" />
    <span class="inbox-kind__name">{{ name }}</span>
    <small v-if="state === 'soon'" class="inbox-kind__tag">{{ t('msg_source_soon_tag') }}</small>
    <v-icon v-else-if="state === 'off'" size="13" aria-hidden="true">mdi-plus</v-icon>
    <v-icon v-else-if="pages" class="inbox-kind__more" size="14" aria-hidden="true">mdi-chevron-down</v-icon>
  </button>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import ChannelAvatar from '../channels/ChannelAvatar.vue'

withDefaults(defineProps<{
  name: string
  type: string
  /** Connected, to be connected, or to come. */
  state?: 'on' | 'off' | 'soon'
  pressed?: boolean
  channelId?: string
  avatarUrl?: string
  /** It opens to choose one of its pages. */
  pages?: boolean
}>(), { state: 'on', channelId: '', avatarUrl: '' })
const { t } = useI18n()
</script>

<style scoped>
.inbox-kind { display: inline-flex; flex: none; align-items: center; gap: 5px; block-size: 30px; padding: 0 10px 0 5px; border: 1px solid var(--cqa-line); border-radius: 15px; background: none; color: var(--cqa-muted); font: inherit; font-size: 0.75rem; cursor: pointer; transition: background-color 0.2s ease, border-color 0.2s ease, color 0.2s ease; }
.inbox-kind:hover, .inbox-kind[aria-expanded='true'] { background: var(--cqa-tint); color: rgb(var(--v-theme-on-surface)); }
.inbox-kind[aria-pressed='true'] { border-color: rgba(var(--v-theme-primary), 0.45); background: rgba(var(--v-theme-primary), 0.08); color: rgb(var(--v-theme-on-surface)); font-weight: 600; }
.inbox-kind:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: -1px; }
.inbox-kind__name { max-inline-size: 150px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.has-pages { padding-inline-end: 7px; }
.inbox-kind__more { transition: rotate 0.2s ease; }
.inbox-kind[aria-expanded='true'] .inbox-kind__more { rotate: 180deg; }
/* There is nothing to read there yet. */
.is-off, .is-soon { border-style: dashed; }
.is-off :deep(.v-avatar), .is-soon :deep(.v-avatar) { filter: grayscale(0.7); opacity: 0.7; }
.is-off:hover :deep(.v-avatar) { filter: none; opacity: 1; }
.is-off { padding-inline-end: 7px; }
.is-soon { cursor: default; }
.is-soon:hover { background: none; color: var(--cqa-muted); }
.inbox-kind__tag { padding: 1px 6px; border-radius: 8px; background: var(--cqa-tint); font-size: 0.625rem; font-weight: 600; }
@media (pointer: coarse) { .inbox-kind { block-size: 38px; border-radius: 19px; padding-inline: 9px 13px; } }
@media (prefers-reduced-motion: reduce) { .inbox-kind, .inbox-kind__more { transition: none; } }
</style>
