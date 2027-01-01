<!--
  The open conversation, in the look of the app it comes from: who it is, the
  messages, and the box to answer in. What agents and quality checks say about it
  stands beside it, in the lane (WorkLane.vue).
-->
<template>
  <section class="messages-detail-card cqa-chat-skin" :data-platform="platform" :aria-label="customer" @dragover="onDrag" @dragleave="onDragLeave" @drop="onDrop">
    <header class="messages-detail-header">
      <v-btn v-if="phone" icon="mdi-arrow-left" variant="text" size="small" class="flex-shrink-0" :aria-label="t('back')" :title="t('back')" @click="emit('close')" />
      <span class="conversation-face">
        <IdentityAvatar v-if="photo" :name="customer" :src="photo" size="42" />
        <span v-else-if="group" class="conversation-face__group"><v-icon size="22">mdi-account-group</v-icon></span>
        <IdentityAvatar v-else :name="customer" size="42" />
        <ChannelAvatar class="conversation-face__channel" :channel-type="channel.type" :channel-id="channel.id" :avatar-url="channel.avatarUrl" :name="channel.name || customer" size="20" variant="badge" />
      </span>
      <div class="messages-detail-identity">
        <div class="messages-detail-name text-truncate" :title="customer">{{ customer }}</div>
        <div class="messages-detail-meta">
          <span v-if="channel.type" class="messages-detail-platform" :title="source">{{ source }}</span>
          <span v-if="channel.name" class="text-truncate" :title="channel.name">{{ channel.name }}</span>
        </div>
      </div>
      <div class="messages-detail-actions">
        <div ref="doorBar" class="lane-doors" :class="{ 'is-short': lane }" data-guide="messages-work" role="group" :aria-label="t('msg_lane')">
          <button v-for="door in doors" :key="door.name" type="button" :class="{ 'is-on': lane === door.name, 'is-aside': door.name !== 'work' }" :aria-pressed="lane === door.name" :title="door.title" :data-testid="`lane-${door.name}`" @click="emit('lane', lane === door.name ? '' : door.name)">
            <v-icon size="19" aria-hidden="true">{{ door.icon }}</v-icon>
            <span class="lane-doors__name">{{ door.title }}</span>
            <span v-if="door.count" class="lane-doors__count" :class="door.tone">{{ door.count }}</span>
          </button>
        </div>
        <v-menu location="bottom end">
          <template #activator="{ props: menu }"><v-btn v-bind="menu" icon="mdi-dots-vertical" variant="text" size="small" :aria-label="t('msg_more')" :title="t('msg_more')" /></template>
          <v-list density="compact" min-width="220">
            <v-list-item prepend-icon="mdi-share-variant" :title="t('msg_share_conversation')" @click="emit('share')" />
            <v-list-item prepend-icon="mdi-download" :title="t('msg_download_conversation')" @click="emit('download')" />
          </v-list>
        </v-menu>
        <v-btn v-if="!phone" icon="mdi-close" variant="text" size="small" :aria-label="t('msg_close_conversation')" :title="t('msg_close_conversation')" @click="emit('close')" />
      </div>
    </header>

    <!-- Only Messenger tells where a customer came from. -->
    <div v-if="platform === 'messenger'" class="messages-detail-journey"><MessengerJourneyPanel :tenant-id="tenantId" :conversation-id="conversationId" /></div>

    <div v-if="workAsked && (workIds.length || !loading)" class="messages-work-navigation">
      <v-icon icon="mdi-message-text-clock-outline" size="20" aria-hidden="true" />
      <div class="messages-work-navigation-label" role="status">
        <template v-if="workIds.length">
          <span>{{ t('msg_work_sources') }}</span>
          <span v-if="workIds.length > 1" class="messages-work-position">{{ t('msg_work_source_position', { current: workIndex + 1, total: workIds.length }) }}</span>
        </template>
        <span v-else>{{ t('msg_work_sources_unavailable') }}</span>
      </div>
      <template v-if="workIds.length > 1">
        <v-btn icon="mdi-chevron-up" variant="text" size="small" :aria-label="t('msg_work_source_older')" :title="t('msg_work_source_older')" :disabled="workIndex >= workIds.length - 1" @click="moveWork(1, $event)" />
        <v-btn icon="mdi-chevron-down" variant="text" size="small" :aria-label="t('msg_work_source_newer')" :title="t('msg_work_source_newer')" :disabled="workIndex === 0" @click="moveWork(-1, $event)" />
      </template>
    </div>

    <ChatThread
      :key="conversationId"
      ref="thread"
      :messages="shown"
      :platform="platform"
      :loading="loading"
      :images="images"
      :work-ids="workSet"
      :active-work-id="workIds[workIndex]"
      :label="customer"
      :has-before="store.hasBefore"
      :has-after="store.hasAfter"
      :loading-more="loadingMore"
      @older="more(store.fetchBefore)"
      @newer="more(store.fetchAfter)"
      @latest="emit('latest')"
      @end="atEnd = $event"
      @open="find"
    >
      <template v-if="failed" #empty>
        <v-icon size="36" aria-hidden="true">mdi-cloud-off-outline</v-icon>
        <span>{{ t('msg_load_failed') }}</span>
        <v-btn variant="tonal" size="small" class="text-none" @click="emit('retry')">{{ t('retry') }}</v-btn>
      </template>
      <template #before="{ message, late }">
        <div v-if="message.id === firstUnread" class="message-unread" :style="late > 0 ? { '--late': late } : undefined" role="separator"><span>{{ t('msg_unread_line') }}</span></div>
      </template>
      <template #after="{ message, outgoing, late }">
        <SendState v-if="unsent.get(message.id)" :item="unsent.get(message.id)!" :app="app" :channel-type="channel.type" :mine="message.sent_by?.id === auth.user?.id" :can-send="!!store.send?.allowed" @again="store.sendAgain(tenantId, conversationId, message.client_id!)" @discard="discard(unsent.get(message.id)!)" />
        <WorkChip v-if="anchored.has(message.id) || message.id === newAnchor" :message-id="message.id" :threads="anchored.get(message.id) ?? []" :open-id="threadId" :outgoing="outgoing" :style="late > 0 ? { '--late': late } : undefined" @open="emit('thread', $event)" @list="emit('lane', 'work')" />
      </template>
      <template #tools="{ list }">
        <MessageTools :list="list" :text-of="wordsOf" @ask="emit('ask', $event)" />
      </template>
      <template #foot>
        <ScheduledMessages :tenant-id="tenantId" :conversation-id="conversationId" :items="store.scheduled" @gone="toReply" />
        <ReplyBox ref="reply" :conversation-id="conversationId" :customer="customer" :app="app" @send="emit('send', $event)" @work="emit('work', $event)" @ask="emit('ask', '')" @account="emit('account', $event)" />
      </template>
    </ChatThread>

    <Transition name="drop">
      <div v-if="dropping" class="messages-drop" aria-hidden="true"><v-icon size="30">mdi-tray-arrow-down</v-icon><strong>{{ store.drafts[conversationId]?.internal ? t('msg_drop_agent') : t('msg_drop', { name: customer }) }}</strong></div>
    </Transition>
  </section>
</template>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, useTemplateRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAuthStore } from '../../stores/auth'
import { useConversationStore, type Message, type OutgoingMessage, type ReplyDraft, type WorkThread } from '../../stores/conversations'
import { channelTypeLabel, chatSourceLabel, type ZaloAccount } from '../../utils/channel'
import MessengerJourneyPanel from '../MessengerJourneyPanel.vue'
import ChannelAvatar from '../channels/ChannelAvatar.vue'
import IdentityAvatar from '../channels/IdentityAvatar.vue'
import ChatThread from './ChatThread.vue'
import MessageTools from './MessageTools.vue'
import ReplyBox from './ReplyBox.vue'
import ScheduledMessages from './ScheduledMessages.vue'
import SendState from './SendState.vue'
import WorkChip from './WorkChip.vue'
import { messageWords } from './sendWords'
import { atWork } from './workState'
import type { LaneTab } from './lane'

const props = defineProps<{
  tenantId: string
  conversationId: string
  customer: string
  /** Their photo, or the group's; '' when there is none. */
  photo?: string
  /** The photo of who wrote a message; '' when there is none. */
  senderPhoto: (message: Message) => string
  group: boolean
  channel: { id: string; type: string; name: string; avatarUrl: string; account?: ZaloAccount; accountOwner?: string }
  platform: 'messenger' | 'zalo' | 'default'
  phone: boolean
  loading: boolean
  /** The messages could not be read. */
  failed: boolean
  images: Readonly<Record<string, string>>
  /** Opened from a piece of internal work: its messages, the newest first. */
  workAsked: boolean
  workIds: readonly string[]
  /** How many messages of the customer were unread when it was opened. */
  unread: number
  lane: LaneTab | ''
  /** The open thread; 'new' for one that begins, at `newAnchor`. */
  threadId: string
  newAnchor: string
  qcCount: number
  classCount: number
}>()
const emit = defineEmits<{
  close: []; share: []; download: []; retry: []; latest: []
  lane: [tab: LaneTab | '']
  thread: [id: string]
  /** Begin a thread about one message, or about none in particular. */
  ask: [messageId: string]
  send: [draft: ReplyDraft]
  work: [draft: ReplyDraft]
  /** Show a message that is not loaded. */
  find: [messageId: string]
  /** The person has the newest message before them. */
  read: [messageId: string]
  /** Go on with another account, in the conversation that one has. */
  account: [conversationId: string]
}>()

const { t } = useI18n()
const store = useConversationStore()
const auth = useAuthStore()
const thread = useTemplateRef('thread')
const reply = useTemplateRef('reply')
const doorBar = useTemplateRef('doorBar')

/** Where it comes from, or whose Zalo it is on. */
const source = computed(() => chatSourceLabel({ channel_type: props.channel.type, account: props.channel.account, account_owner: props.channel.accountOwner }, t))
const app = computed(() => ({ messenger: 'Messenger', zalo: 'Zalo', default: channelTypeLabel(props.channel.type, t) })[props.platform])

// ---------- What is shown ----------
/** What is on its way stands under the messages, as it will look once it is one. */
const shown = computed<Message[]>(() => [...store.messages.map(withPhoto), ...store.outgoing.map(asMessage)])
function withPhoto(message: Message): Message {
  const photo = props.senderPhoto(message)
  return photo && photo !== message.sender_avatar_url ? { ...message, sender_avatar_url: photo } : message
}
/** What is on its way wears the photo of the account's last message, so its row does not change once it is sent. */
const ownPhoto = computed(() => {
  const own = [...store.messages].reverse().find(m => m.sender_type === 'agent' && m.sender_name === store.send?.sender_name)
  return (own && props.senderPhoto(own)) || undefined
})
const asMessage = (item: OutgoingMessage): Message => ({
  id: item.id, client_id: item.client_id, status: item.status, sender_type: 'agent', sender_name: store.send?.sender_name ?? '', sender_avatar_url: ownPhoto.value, sent_by: item.sent_by,
  content: item.text, content_type: item.content_type, attachments: JSON.stringify(item.attachments), sent_at: item.send_at ?? item.created_at,
})
const unsent = computed(() => new Map(store.outgoing.filter(o => o.status === 'failed' || o.status === 'unknown').map(o => [o.id, o])))
function discard(item: OutgoingMessage) {
  void store.discard(props.tenantId, props.conversationId, item)
  toReply()
}
/** The button that was pressed is gone with its message. */
function toReply() { void nextTick(() => { if (!touch) reply.value?.focus() }) }
const touch = window.matchMedia?.('(pointer: coarse)').matches
const byId = computed(() => new Map(store.messages.map(m => [m.id, m])))
const wordsOf = (id: string) => { const message = byId.value.get(id); return message ? messageWords(message, t) : '' }

/** The first message the person had not read when they came: counted back over those of the customer. */
const firstUnread = ref('')
watch(() => [props.conversationId, props.loading, props.unread] as const, () => {
  firstUnread.value = ''
  if (props.loading || !props.unread || store.hasAfter) return
  let left = props.unread
  for (const message of [...store.messages].reverse()) {
    if (message.sender_type === 'agent' || message.sender_type === 'system') continue
    if (--left === 0) { firstUnread.value = message.id; return }
  }
}, { immediate: true })

const anchored = computed(() => {
  const map = new Map<string, WorkThread[]>()
  for (const item of store.threads) if (item.anchor_message_id) map.set(item.anchor_message_id, [...(map.get(item.anchor_message_id) ?? []), item])
  return map
})
const doors = computed(() => {
  const mine = store.threads.filter(item => item.mine)
  const waiting = mine.some(item => item.state === 'waiting'), working = mine.some(item => atWork(item.state))
  return [
    { name: 'work' as const, icon: 'mdi-source-branch', title: t('msg_lane_work'), count: store.threads.length, tone: waiting ? 'is-warning' : working ? 'is-info' : '' },
    { name: 'qc' as const, icon: 'mdi-clipboard-check-outline', title: t('evaluate'), count: props.qcCount, tone: '' },
    { name: 'class' as const, icon: 'mdi-tag-multiple-outline', title: t('msg_classification'), count: props.classCount, tone: '' },
  ]
})

// ---------- Reading ----------
const loadingMore = ref(false)
async function more(load: (tenantId: string) => Promise<void>) {
  if (loadingMore.value) return
  loadingMore.value = true
  try { await load(props.tenantId) } catch { /* Scrolling on asks again. */ } finally { loadingMore.value = false }
}
const atEnd = ref(false)
const away = ref(document.hidden)
const look = () => { away.value = document.hidden }
onMounted(() => { document.addEventListener('visibilitychange', look) })
onBeforeUnmount(() => { document.removeEventListener('visibilitychange', look) })
watch(() => (atEnd.value && !away.value && !props.loading && !store.hasAfter ? store.messages.at(-1)?.id : ''), id => { if (id) emit('read', id) }, { immediate: true })

/** Brings a message to the middle, loading its part of the conversation when it is not there. */
function find(id: string) { if (!thread.value?.showMessage(id)) emit('find', id) }

// ---------- The messages a piece of work came from ----------
const workIndex = ref(0)
const workSet = computed(() => new Set(props.workIds))
watch(() => props.workIds, () => { workIndex.value = 0; void showWork() }, { flush: 'post', immediate: true })
async function showWork(smooth = false) {
  if (!props.workIds.length) return
  await nextTick()
  // It lies outside of the stretch that is loaded.
  if (!thread.value?.showWorkMessage(smooth)) emit('find', props.workIds[workIndex.value]!)
}
async function moveWork(step: number, event: MouseEvent) {
  const index = workIndex.value + step
  if (index < 0 || index >= props.workIds.length) return
  workIndex.value = index
  if (event.detail === 0 && (index === 0 || index === props.workIds.length - 1)) {
    // Keep keyboard users in the controls when the button they just pressed becomes disabled.
    const button = event.currentTarget as HTMLElement | null
    const other = step > 0 ? button?.nextElementSibling : button?.previousElementSibling
    await nextTick()
    if (other instanceof HTMLElement) other.focus({ preventScroll: true })
  }
  void showWork(true)
}

// ---------- Files dropped on the conversation ----------
const dropping = ref(false)
const takesFiles = (event: DragEvent) => !!event.dataTransfer?.types.includes('Files') && !reply.value?.shut
function onDrag(event: DragEvent) {
  if (!takesFiles(event)) return
  event.preventDefault()
  dropping.value = true
}
function onDragLeave(event: DragEvent) {
  if (!(event.currentTarget as HTMLElement).contains(event.relatedTarget as Node | null)) dropping.value = false
}
function onDrop(event: DragEvent) {
  dropping.value = false
  if (!takesFiles(event)) return
  event.preventDefault()
  reply.value?.attach(Array.from(event.dataTransfer?.files ?? []))
  reply.value?.focus()
}

defineExpose({
  /** Points a message out if it is loaded. */
  show: (id: string, smooth = true) => thread.value?.showMessage(id, smooth) ?? false,
  toLatest: () => thread.value?.toLatest(),
  focus: () => reply.value?.focus(),
  /** Whether there is a field to write in: else the focus goes to a button. */
  writable: () => !!reply.value && !reply.value.shut,
  taken: () => reply.value?.taken(),
  moved: () => reply.value?.moved(),
  /** Back to the door of the lane that was closed. */
  focusDoor: (tab: string) => doorBar.value?.querySelector<HTMLElement>(`[data-testid="lane-${tab}"]`)?.focus({ preventScroll: true }),
  /** Where words that come from the lane land. */
  replyBox: () => reply.value?.box ?? null,
  scroller: () => thread.value?.scroller ?? null,
})
</script>

<style scoped>
/* Its colors come from .cqa-chat-skin (styles/chat-skins.css). */
.messages-detail-card {
  container: conversation / inline-size;
  position: relative;
  display: flex;
  flex: 1 1 0;
  flex-direction: column;
  min-block-size: 0;
  min-inline-size: 0;
}
.messages-detail-header { display: flex; flex: none; align-items: center; gap: 4px; min-inline-size: 0; min-block-size: 64px; padding: 8px 8px 8px 16px; border-block-end: 1px solid var(--cqa-line); background: var(--head-bg); color: var(--head-text); }
.conversation-face { position: relative; display: grid; flex: none; margin-inline-end: 12px; }
.conversation-face__group { display: grid; place-items: center; inline-size: 42px; aspect-ratio: 1; border-radius: 50%; background: color-mix(in srgb, rgb(var(--v-theme-info)) 14%, rgb(var(--v-theme-surface))); color: color-mix(in srgb, rgb(var(--v-theme-info)) 62%, rgb(var(--v-theme-on-surface))); }
.conversation-face__channel { position: absolute; inset: auto -4px -2px auto; box-shadow: 0 0 0 2px rgb(var(--v-theme-surface)); }
.messages-detail-identity { flex: 1; min-inline-size: 0; }
.messages-detail-name { font-size: 1.0313rem; font-weight: 700; line-height: 1.35; }
.messages-detail-meta { display: flex; align-items: center; gap: 6px; margin-block-start: 2px; color: var(--head-muted); font-size: 0.75rem; line-height: 1.4; }
.messages-detail-meta > .text-truncate { flex: 0 1000 auto; min-inline-size: 0; }
.messages-detail-platform { flex: 0 1 auto; min-inline-size: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; padding: 1px 8px; border-radius: 999px; background: var(--head-pill); color: var(--head-accent); font-weight: 650; }
.messages-detail-header :deep(.v-btn:focus-visible) { outline: 2px solid currentcolor; outline-offset: -1px; }
.messages-detail-actions { display: flex; flex: none; align-items: center; color: var(--head-tools, var(--cqa-muted)); }

.lane-doors { display: flex; gap: 2px; margin-inline-end: 4px; padding: 3px; border-radius: 14px; background: var(--head-door, var(--cqa-tint)); }
.lane-doors button { position: relative; display: flex; align-items: center; justify-content: center; gap: 6px; min-inline-size: 36px; block-size: 34px; padding: 0 9px; border: 0; border-radius: 11px; background: none; color: inherit; font: inherit; font-size: 0.8125rem; font-weight: 600; cursor: pointer; transition: background-color 0.22s ease, color 0.22s ease, box-shadow 0.22s ease; }
.lane-doors button:hover { color: var(--head-text); }
/* The tabs of the open lane say the names. */
.lane-doors.is-short .lane-doors__name { display: none; }
.lane-doors button.is-on { background: rgb(var(--v-theme-surface)); color: color-mix(in srgb, rgb(var(--v-theme-primary)) 82%, rgb(var(--v-theme-on-surface))); box-shadow: 0 1px 4px rgba(15, 23, 42, 0.14); }
.lane-doors button:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: 1px; }
.lane-doors__count { min-inline-size: 18px; padding-inline: 5px; border-radius: 9px; background: color-mix(in srgb, currentcolor 14%, transparent); color: var(--head-text); font-size: 0.6875rem; font-weight: 700; line-height: 18px; text-align: center; font-variant-numeric: tabular-nums; }
.is-on .lane-doors__count { color: rgb(var(--v-theme-on-surface)); }
.lane-doors__count.is-warning { background: color-mix(in srgb, rgb(var(--v-theme-warning)) 24%, rgb(var(--v-theme-surface))); color: color-mix(in srgb, rgb(var(--v-theme-warning)) 40%, rgb(var(--v-theme-on-surface))); }
.lane-doors__count.is-info { background: color-mix(in srgb, rgb(var(--v-theme-info)) 18%, rgb(var(--v-theme-surface))); color: color-mix(in srgb, rgb(var(--v-theme-info)) 62%, rgb(var(--v-theme-on-surface))); }
@container conversation (max-width: 760px) { .lane-doors__name { display: none; } }
/* On a phone one door leads to the lane, whose tabs lead to the rest: the name needs the room. */
@container conversation (max-width: 480px) {
  .lane-doors { margin: 0; padding: 0; background: none; }
  .lane-doors button { min-inline-size: 44px; block-size: 44px; }
  .lane-doors .is-aside { display: none; }
  .messages-detail-header { padding-inline: 6px 4px; }
}

@media (pointer: coarse) {
  .messages-detail-actions .v-btn, .messages-detail-header > .v-btn { inline-size: 44px; block-size: 44px; }
  }
@media (pointer: coarse) and (min-width: 481px) { .lane-doors button { min-inline-size: 44px; block-size: 40px; } }

/* The journey scrolls inside itself, under its own title. Open, it leaves room for the words and the reply box; on a phone with the keyboard up only its title stays. */
.messages-detail-journey { display: flex; flex: none; flex-direction: column; max-block-size: 56%; }
@container conversation (max-width: 600px) { .messages-detail-journey { max-block-size: max(106px, min(62%, 100% - 230px)); } }
.messages-work-navigation { display: flex; flex: none; align-items: center; gap: 8px; padding: 4px 16px; border-block-end: 1px solid var(--cqa-line); background: var(--thread-tint); color: var(--thread-text); font-size: 0.8125rem; }
.messages-work-navigation-label { display: flex; flex: 1; flex-wrap: wrap; align-items: baseline; gap: 0 8px; padding-block: 4px; }
.messages-work-position { color: var(--thread-muted); font-variant-numeric: tabular-nums; }

/* Where the reader left off. */
.message-unread { display: flex; align-items: center; gap: 10px; margin-block: 14px 4px; color: rgb(var(--v-theme-primary)); font-size: 0.75rem; font-weight: 650; }
.v-theme--dark .message-unread { color: color-mix(in srgb, rgb(var(--v-theme-primary)) 62%, #fff); }
.message-unread::before, .message-unread::after { content: ''; flex: 1; block-size: 1px; background: currentcolor; opacity: 0.4; }

.messages-drop { position: absolute; inset: 8px; z-index: 5; display: grid; place-content: center; justify-items: center; gap: 10px; border: 2px dashed var(--thread-accent); border-radius: 14px; background: color-mix(in srgb, rgb(var(--v-theme-surface)) 88%, transparent); color: var(--thread-accent); text-align: center; pointer-events: none; }
.drop-enter-active, .drop-leave-active { transition: opacity 0.18s ease, scale 0.24s cubic-bezier(0.2, 0.8, 0.2, 1); }
.drop-enter-from, .drop-leave-to { opacity: 0; scale: 0.98; }
@media (prefers-reduced-motion: no-preference) { .message-unread { animation: unread-in 0.36s ease backwards; animation-delay: calc((var(--late, 1) - 1) * 26ms); } }
@keyframes unread-in { from { opacity: 0; } }
@media (prefers-reduced-motion: reduce) { .drop-enter-active, .drop-leave-active, .lane-doors button { transition: none; } }
</style>
