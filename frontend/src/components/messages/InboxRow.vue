<!-- One conversation in the list: who, the last words, and what waits in it. -->
<template>
  <button type="button" class="inbox-row cqa-glow" :class="{ 'is-open': open, 'is-unread': unread }" :aria-current="open ? 'true' : undefined" :title="folded ? name : undefined" :data-conversation="row.id" data-testid="inbox-row" @pointermove="glow" @click="emit('open', $event.detail === 0)">
    <span class="inbox-face">
      <IdentityAvatar v-if="photo" :name="row.customer_name" :src="photo" size="46" :title="row.thread_type === 'group' ? t('msg_group') : undefined" />
      <span v-else-if="row.thread_type === 'group'" class="inbox-face__group" :title="t('msg_group')"><v-icon size="23">mdi-account-group</v-icon></span>
      <IdentityAvatar v-else :name="row.customer_name" size="46" />
      <ChannelAvatar class="inbox-face__channel" :channel-type="row.channel_type" :channel-id="row.channel_id" :avatar-url="avatarUrl" :name="row.channel_name || row.customer_name" size="20" variant="badge" />
      <span v-if="unread" class="inbox-face__unread" aria-hidden="true" />
    </span>
    <span class="inbox-row__body">
      <span class="inbox-row__line">
        <strong class="inbox-row__name">{{ name }}</strong>
        <time :datetime="row.last_message_at || undefined" :title="exactTime(row.last_message_at, locale)">{{ shortTimeAgo(row.last_message_at, locale) }}</time>
      </span>
      <span class="inbox-row__line">
        <span class="inbox-row__words">
          <template v-if="draft && !open"><em>{{ t(draft.internal ? 'msg_draft_internal' : 'msg_draft') }}</em> {{ draft.text || t('msg_file_note') }}</template>
          <template v-else-if="row.last_message"><b v-if="speaker">{{ speaker }}:</b> {{ lastWords(row.last_message, t) }}</template>
          <template v-else>{{ source }}</template>
        </span>
        <span v-if="work" class="inbox-row__work" :class="work.tone" role="img" :aria-label="work.title" :title="work.title"><v-icon size="14" aria-hidden="true">mdi-source-branch</v-icon></span>
        <Transition name="count">
          <span v-if="unread" :key="unread" class="inbox-row__count">{{ unread >= 99 ? '99+' : unread }}<span class="d-sr-only"> {{ t('msg_unread') }}</span></span>
        </Transition>
      </span>
      <span class="inbox-row__line inbox-row__about">
        <span class="inbox-row__source" :title="source">{{ source }}</span>
        <span v-if="verdict" class="cqa-pill inbox-row__verdict" :class="verdict === 'PASS' ? 'is-success' : 'is-error'">{{ t(verdict === 'PASS' ? 'filter_pass' : 'filter_fail') }}</span>
      </span>
    </span>
  </button>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { Conversation, ReplyDraft } from '../../stores/conversations'
import { channelTypeLabel } from '../../utils/channel'
import { glow } from '../../utils/glow'
import ChannelAvatar from '../channels/ChannelAvatar.vue'
import IdentityAvatar from '../channels/IdentityAvatar.vue'
import { exactTime, shortTimeAgo } from './messageTime'
import { lastWords } from './sendWords'

const props = defineProps<{
  row: Conversation
  open: boolean
  avatarUrl: string
  /** The customer's or group's own photo, when the channel gives one. */
  photo?: string
  /** The last quality check: PASS or FAIL. */
  verdict?: string
  draft?: ReplyDraft
  /** Only the faces are to be seen. */
  folded: boolean
}>()
const emit = defineEmits<{ /** `keys`: with the keyboard. */ open: [keys: boolean] }>()
const { t, locale } = useI18n()

const name = computed(() => props.row.customer_name || t('msg_unknown_customer'))
const unread = computed(() => props.row.unread_count ?? 0)
const source = computed(() => [props.row.channel_type === 'facebook' ? 'Messenger' : channelTypeLabel(props.row.channel_type, t), props.row.channel_name].filter(Boolean).join(' · '))
/** Whose words: the name in a group, "we" for staff and bots; a customer alone needs none. */
const speaker = computed(() => {
  const last = props.row.last_message
  if (!last || last.sender_type === 'system') return ''
  if (last.sender_type === 'agent') return last.sender_name || t('msg_we')
  return props.row.thread_type === 'group' ? last.sender_name : ''
})
const work = computed(() => {
  const { working = 0, waiting = 0 } = props.row.threads ?? {}
  return waiting ? { tone: 'is-waiting', title: t('msg_work_waits') } : working ? { tone: 'is-working', title: t('msg_work_runs') } : null
})
</script>

<style scoped>
.inbox-row { position: relative; display: flex; align-items: center; gap: 12px; inline-size: 100%; padding: 9px 12px 9px 11px; border: 0; border-radius: 12px; background: none; color: inherit; font: inherit; text-align: start; cursor: pointer; transition: background-color 0.2s ease; }
.inbox-row:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: -2px; }
@media (hover: hover) { .inbox-row:not(.is-open):hover { background: var(--cqa-tint); } }
.inbox-face { position: relative; display: grid; flex: none; }
.inbox-face__group { display: grid; place-items: center; inline-size: 46px; aspect-ratio: 1; border-radius: 50%; background: color-mix(in srgb, rgb(var(--v-theme-info)) 14%, rgb(var(--v-theme-surface))); color: color-mix(in srgb, rgb(var(--v-theme-info)) 62%, rgb(var(--v-theme-on-surface))); }
.inbox-face__channel { position: absolute; inset: auto -4px -2px auto; box-shadow: 0 0 0 2px rgb(var(--v-theme-surface)); }
/* Told by the count beside the words; where only the face is left, by this. */
.inbox-face__unread { position: absolute; inset: -1px -1px auto auto; inline-size: 13px; block-size: 13px; border: 2px solid rgb(var(--v-theme-surface)); border-radius: 50%; background: rgb(var(--v-theme-primary)); opacity: 0; transition: opacity 0.2s ease; }
.is-folded .inbox-face__unread { opacity: 1; }

.inbox-row__body { display: grid; flex: 1; gap: 1px; min-inline-size: 0; transition: opacity 0.22s ease; }
.is-folded .inbox-row__body { opacity: 0; }
.inbox-row__line { display: flex; align-items: center; gap: 8px; min-inline-size: 0; }
.inbox-row__name { flex: 1; min-inline-size: 0; overflow: hidden; font-size: 0.9063rem; font-weight: 550; line-height: 1.45; text-overflow: ellipsis; white-space: nowrap; }
time { flex: none; color: var(--cqa-muted); font-size: 0.75rem; font-variant-numeric: tabular-nums; }
.inbox-row__words { flex: 1; min-inline-size: 0; overflow: hidden; color: var(--cqa-muted); font-size: 0.8438rem; line-height: 1.5; text-overflow: ellipsis; white-space: nowrap; }
.inbox-row__words b { font-weight: 550; }
.inbox-row__words em { color: color-mix(in srgb, rgb(var(--v-theme-primary)) 82%, rgb(var(--v-theme-on-surface))); font-style: normal; font-weight: 600; }
.is-unread .inbox-row__name { font-weight: 700; }
.is-unread .inbox-row__words { color: rgb(var(--v-theme-on-surface)); font-weight: 550; }
.inbox-row__count { flex: none; min-inline-size: 20px; padding-inline: 6px; border-radius: 10px; background: rgb(var(--v-theme-primary)); color: rgb(var(--v-theme-on-primary)); font-size: 0.6875rem; font-weight: 700; line-height: 20px; text-align: center; font-variant-numeric: tabular-nums; }
.inbox-row__about { color: var(--cqa-muted); font-size: 0.75rem; line-height: 1.45; }
.inbox-row__source { flex: 1; min-inline-size: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.inbox-row__verdict { flex: none; min-height: 18px; padding: 0 7px; font-size: 0.6563rem; }
.inbox-row__work { --tone: var(--v-theme-info); display: grid; flex: none; place-items: center; inline-size: 22px; block-size: 22px; border-radius: 50%; background: rgba(var(--tone), 0.14); color: color-mix(in srgb, rgb(var(--tone)) 70%, rgb(var(--v-theme-on-surface))); }
.inbox-row__work.is-waiting { --tone: var(--v-theme-warning); }
.inbox-row__work.is-working { animation: work-breath 1.8s ease-in-out infinite; }
@keyframes work-breath { 50% { background: rgba(var(--tone), 0.3); } }
.count-enter-active { transition: scale 0.3s cubic-bezier(0.2, 0.9, 0.3, 1.5), opacity 0.2s ease; }
.count-leave-active { position: absolute; inset-inline-end: 12px; transition: scale 0.2s ease, opacity 0.2s ease; }
.count-enter-from, .count-leave-to { opacity: 0; scale: 0.4; }
@media (prefers-reduced-motion: reduce) { .inbox-row, .inbox-row__body, .count-enter-active, .count-leave-active { transition: none; } .inbox-row__work.is-working { animation: none; } }
</style>
