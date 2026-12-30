<!--
  Every conversation of every channel, to read and to answer from one place. One card with
  three panes: the list, the conversation in the look of its app, and beside it the lane of
  CQA, where agents work on it in threads and its evaluations stand. How they share the room
  is worked out from the width of the card, so the page also reads well beside the docked
  in-app chat; on a phone one pane shows at a time.
-->
<template>
  <div class="messages-page" :class="{ 'is-screen': phone && openId }">
    <!-- An open conversation gets the height of the title too. -->
    <div class="messages-top" :class="{ 'is-folded': openId }" :inert="!!openId">
      <div>
        <ModuleHero compact scene="messages" :title="t('nav_messages')" :description="t('msg_page_desc')">
          <template #beside>
            <span v-if="store.total" class="cqa-pill is-quiet messages-total">{{ t('msg_total', { count: store.total.toLocaleString(locale) }) }}</span>
          </template>
        </ModuleHero>
      </div>
    </div>

    <div ref="desk" class="cqa-floating messages-desk" :class="{ 'is-reading': openId, 'is-phone': phone }" :style="[room.vars, phone && openId ? keyboardRoom : undefined]">
      <InboxPane
        v-show="!phone || !openId"
        v-model:filters="filters"
        :open-id="openId"
        :extra="extra"
        :sources="sources"
        :channels="channelOptions"
        :evaluated="evaluated"
        :avatar-of="row => avatarOf(row.channel_id, row.channel_type)"
        :photo-of="photoOf"
        :loading="loading"
        :loading-more="loadingMore"
        :failed="listFailed"
        :offline="offline"
        :folded="room.folded"
        :can-export="auth.canEdit('messages')"
        :channels-page="channelsPage"
        @open="openFromList"
        @more="loadMore"
        @reload="loadList"
        @export="exporting = true"
        @connect="connect"
      />

      <ConversationPane
        v-if="openId"
        ref="pane"
        class="messages-pane"
        :inert="!!lane && room.over"
        :tenant-id="tenantId"
        :conversation-id="openId"
        :customer="customer"
        :photo="photoOf(openId)"
        :sender-photo="senderPhoto"
        :group="shownConversation?.thread_type === 'group'"
        :channel="channel"
        :platform="platform"
        :phone="phone"
        :loading="loadingMessages"
        :failed="messagesFailed"
        :images="images"
        :work-asked="!!workId"
        :work-ids="workIds"
        :unread="unread"
        :lane="lane"
        :thread-id="lane === 'work' ? work.threadId.value : ''"
        :new-anchor="lane === 'work' ? work.newAnchor.value : ''"
        :qc-count="timeline.length"
        :class-count="classified.length"
        @close="close"
        @share="share"
        @download="download"
        @retry="openConversation(openId, { workId })"
        @latest="toLatest"
        @lane="showLane"
        @thread="openThread"
        @ask="ask"
        @send="send"
        @work="give"
        @find="find"
        @read="read"
        @account="changeAccount"
      />
      <!-- Nothing open yet -->
      <div v-else-if="!phone" class="messages-blank">
        <div class="messages-blank__scene" aria-hidden="true">
          <span v-for="kind in channelTypes.slice(0, 3)" :key="kind.value" class="messages-blank__bubble" :class="`is-${kind.value}`">
            <ChannelAvatar :channel-type="kind.value" size="30" />
            <span class="messages-blank__line" /><span class="messages-blank__line" />
          </span>
        </div>
        <template v-if="store.conversations.length">
          <strong>{{ t('msg_pick_title') }}</strong>
          <p>{{ t('msg_pick_hint') }}</p>
        </template>
      </div>

      <Transition name="scrim"><div v-if="openId && lane && room.over && !phone" class="messages-scrim" @click="showLane('')" /></Transition>
      <Transition :name="room.over ? 'lane-over' : 'lane'" @after-enter="threadLine?.settle()">
        <WorkLane
          v-if="openId && lane"
          ref="lanePane"
          :key="openId"
          :tab="lane"
          :phone="phone"
          :over="room.over"
          :threads="store.threads"
          :threads-loaded="store.threadsLoaded"
          :thread-id="work.threadId.value"
          :state="work.state.value"
          :anchor="anchor"
          :can-reply="!!store.send?.allowed"
          :customer="customer"
          :channel="channel"
          :photos="evidencePhotos"
          :customer-photo="shownConversation?.thread_type === 'group' ? '' : photoOf(openId)"
          :evaluating="evaluating"
          :timeline="timeline"
          :groups="classified"
          @tab="showLane"
          @close="showLane('')"
          @thread="openThread"
          @begin="ask('')"
          @find="findFromLane"
          @use="use"
          @go="router.push($event)"
        />
      </Transition>
      <Transition name="line">
        <RedThread v-if="hasLine" ref="threadLine" :desk="desk" :scroller="() => pane?.scroller() ?? null" :message-id="work.anchorId.value" :thread-id="work.threadId.value" :state="work.state.value" />
      </Transition>
    </div>

    <ExportDialog v-model="exporting" :tenant-id="tenantId" :channel-types="channelTypes" @problem="notify($event, 'error')" />
    <v-snackbar v-model="snackbar" :color="snackColor" timeout="2000">{{ snackText }}</v-snackbar>
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, useTemplateRef, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { useDisplay } from 'vuetify'
import api from '../api'
import { useAuthStore } from '../stores/auth'
import { useChannelStore } from '../stores/channels'
import { useConversationStore, type Conversation, type ReplyDraft } from '../stores/conversations'
import { useChannelAvatarRefresh } from '../composables/useChannelAvatarRefresh'
import { useElementWidth } from '../composables/useElementWidth'
import { useKeyboardRoom } from '../composables/usePhoneScreen'
import { useQueuedRefresh, useTenantEvents } from '../composables/useTenantEvents'
import { PANCAKE_TYPES, UPCOMING_TYPES, channelTypeLabel, isZaloOaChannel } from '../utils/channel'
import { buildQcTimeline, type QcEvaluationGroup } from '../utils/qc-evaluation'
import ChannelAvatar from '../components/channels/ChannelAvatar.vue'
import ConversationPane from '../components/messages/ConversationPane.vue'
import ExportDialog from '../components/messages/ExportDialog.vue'
import InboxPane, { type InboxFilters } from '../components/messages/InboxPane.vue'
import type { Source } from '../components/messages/SourceBar.vue'
import RedThread from '../components/messages/RedThread.vue'
import WorkLane from '../components/messages/WorkLane.vue'
import { carry, still } from '../components/messages/motion'
import { qcDeltaLabel, qcVerdictLabel } from '../components/messages/qcLabels'
import { saveText } from '../components/messages/saveText'
import { messageWords } from '../components/messages/sendWords'
import { useAuthImages } from '../components/messages/useAuthImages'
import { useConversationPhotos } from '../components/messages/useConversationPhotos'
import { photosByName, useSenderPhotos } from '../components/messages/useSenderPhotos'
import { NEW_THREAD, useWorkThread } from '../components/messages/useWorkThread'
import type { LaneTab } from '../components/messages/lane'
import ModuleHero from '../components/module-hero/ModuleHero.vue'

const route = useRoute()
const router = useRouter()
const { t, locale } = useI18n()
const { mdAndUp } = useDisplay()
const store = useConversationStore()
const channels = useChannelStore()
const auth = useAuthStore()
const tenantId = computed(() => route.params.tenantId as string)
const phone = computed(() => !mdAndUp.value)

const desk = useTemplateRef('desk')
const pane = useTemplateRef('pane')
const threadLine = useTemplateRef('threadLine')
const lanePane = useTemplateRef('lanePane')

// ---------- The room for each pane ----------
const lane = ref<LaneTab | ''>('')
const openId = ref('')
const deskWidth = useElementWidth(desk)
const RAIL = 76
/** The least a conversation keeps beside the lane; with less, the lane lies over it. */
const TALK = 440
const room = computed(() => {
  const width = deskWidth.value || 1280
  const beside = !!lane.value && !!openId.value
  const list = width >= 900 ? 336 : 312
  const laneWidth = Math.min(width >= 1480 ? 440 : 400, width - RAIL)
  const folds = width < 1240
  const folded = !phone.value && !!openId.value && (beside ? folds : width < 760)
  // Told of the open lane, also while there is none: it leaves the way it came.
  const over = phone.value || width - (folds ? RAIL : list) - laneWidth < TALK
  return {
    folded, over, lane: beside && !phone.value ? laneWidth : 0,
    vars: phone.value
      ? { '--inbox-width': '100%', '--inbox-wide': '100%', '--lane-width': '100%' }
      : { '--inbox-width': `${folded ? RAIL : list}px`, '--inbox-wide': `${list}px`, '--lane-width': `${laneWidth}px` },
  }
})
const keyboardRoom = useKeyboardRoom()
/** The round buttons in the corner step aside of the lane (ChatLauncher.vue, TestLauncher.vue, GuideHost.vue). */
watch(() => room.value.lane, width => { document.documentElement.style.setProperty('--cqa-lane', width ? `${width + 6}px` : '0px') }, { immediate: true })
onBeforeUnmount(() => { document.documentElement.style.removeProperty('--cqa-lane') })

// ---------- Channels ----------
const channelById = computed(() => new Map(channels.channels.map(item => [item.id, item])))
const refreshedAvatar = useChannelAvatarRefresh(tenantId, computed(() => auth.canView('channels') && channels.channels.some(item => item.channel_type === 'personal_zalo_import')))
function avatarOf(id?: string, type?: string): string {
  if (!id || (type !== 'personal_zalo_import' && type !== 'facebook')) return ''
  const listed = channelById.value.get(id)?.avatar_url || ''
  return type === 'personal_zalo_import' ? refreshedAvatar(id, listed) : listed
}
const channelTypes = computed(() => ['facebook', 'zalo_oa', 'personal_zalo_import', ...PANCAKE_TYPES.filter(type => channels.channels.some(item => item.channel_type === type))].map(type => ({ title: channelTypeLabel(type, t), value: type, channel_type: type })))
/** Who may not see the channels cannot be told what is connected: they can filter by all of them. */
const channelsKnown = ref(false)
const channelsPage = computed(() => (auth.canView('channels') ? `/${tenantId.value}/channels` : ''))
/** The same types as a filter: a fanpage goes by the name of its chat app. What is not connected yet stands at the end. */
const sources = computed<Source[]>(() => {
  const known = channelTypes.value.map(item => item.value)
  const rest = channelsKnown.value || !channelsPage.value ? PANCAKE_TYPES.filter(type => !known.includes(type)) : []
  const source = (type: string, state: Source['state']): Source => ({
    title: type === 'facebook' ? 'Messenger' : channelTypeLabel(type, t), value: type, state,
    pages: channels.channels.filter(item => item.channel_type === type).map(item => ({ title: item.name, value: item.id, avatar_url: avatarOf(item.id, type) })),
  })
  return [...known.map(type => source(type, 'on')), ...rest.map(type => source(type, channelsPage.value ? 'off' : 'on')), ...UPCOMING_TYPES.map(type => source(type, 'soon'))]
})
function connect() { if (channelsPage.value) void router.push(channelsPage.value) }
const channelOptions = computed(() => channels.channels
  .filter(item => (filters.value.kind ? item.channel_type === filters.value.kind : !filters.value.group || isZaloOaChannel(item.channel_type) || item.channel_type === 'personal_zalo_import'))
  .map(item => ({ title: item.name, value: item.id, channel_type: item.channel_type, avatar_url: avatarOf(item.id, item.channel_type) })))

// ---------- The list ----------
const filters = ref<InboxFilters>({ view: 'all', kind: '', own: false, group: '', channel: typeof route.query.channel_id === 'string' ? route.query.channel_id : '', verdict: '', search: '' })
const query = () => {
  const { view, kind, own, group, channel: channelId, verdict, search } = filters.value
  return {
    ...(view !== 'all' ? { view } : {}), ...(kind ? { channel_type: kind } : {}), ...(own ? { account: 'mine' } : {}), ...(group ? { group } : {}), ...(channelId ? { channel_id: channelId } : {}),
    ...(verdict ? { evaluation: verdict } : {}), ...(search ? { search } : {}),
  }
}
const loading = ref(true)
const loadingMore = ref(false)
const listFailed = ref(false)
let listAsk = 0
async function loadList() {
  const mine = ++listAsk
  loading.value = true
  listFailed.value = false
  try {
    await store.fetchConversations(tenantId.value, query())
  } catch {
    if (mine === listAsk) { store.conversations = []; listFailed.value = true }
  } finally {
    if (mine === listAsk) loading.value = false
  }
}
async function loadMore() {
  if (loadingMore.value || !store.cursor) return
  loadingMore.value = true
  try { await store.fetchMoreConversations(tenantId.value, query()) } catch { /* Scrolling on asks again. */ } finally { loadingMore.value = false }
}
watch(filters, () => { void loadList() })

/** Conversation → its last quality verdict, PASS or FAIL. */
const evaluated = ref<Record<string, string>>({})
async function loadVerdicts() {
  try { evaluated.value = (await api.get(`/tenants/${tenantId.value}/conversations/evaluated`)).data || {} } catch { /* The list reads well without. */ }
}

// ---------- The open conversation ----------
const listed = computed(() => store.conversations.find(item => item.id === openId.value))
const row = computed(() => listed.value ?? (store.linked?.id === openId.value ? store.linked : undefined))
/** What the header says: the list knows it while the messages are on their way. */
const shownConversation = computed(() => (store.currentConversation?.id === openId.value ? store.currentConversation : row.value ?? null))
const customer = computed(() => shownConversation.value?.customer_name || row.value?.customer_name || t('msg_unknown_customer'))
const channel = computed(() => {
  const id = row.value?.channel_id || store.currentConversation?.channel_id || '', known = channelById.value.get(id)
  const type = row.value?.channel_type || known?.channel_type || ''
  // The rules of the open conversation are the newest word on whose account it is.
  const { account, account_owner: accountOwner } = (store.currentConversation?.id === openId.value && store.send) || row.value || {}
  return { id, type, name: row.value?.channel_name || known?.name || '', avatarUrl: avatarOf(id, type), account, accountOwner }
})
const platform = computed(() => (channel.value.type === 'facebook' ? 'messenger' : isZaloOaChannel(channel.value.type) || channel.value.type === 'personal_zalo_import' ? 'zalo' : 'default'))
/** A conversation that a link led to stands on top of the list when that does not hold it, but not among what was searched or the groups of one kind. */
const extra = computed<Conversation | undefined>(() => (loading.value || listed.value || filters.value.search || filters.value.group ? undefined : row.value))
const photoOf = useConversationPhotos(() => tenantId.value, () => [...store.conversations.map(item => item.id), ...(openId.value && !listed.value ? [openId.value] : [])])
const findRow = () => (openId.value && !listed.value ? store.fetchLinked(tenantId.value, openId.value).catch(() => { /* Its header does without the channel. */ }) : undefined)
const senderPhoto = useSenderPhotos(() => tenantId.value, () => (openId.value ? [{ conversationId: openId.value, messages: store.messages }] : []))
/** In a group, two people may have one name: only the whole conversation tells. */
const evidencePhotos = computed(() => (shownConversation.value?.thread_type === 'group' && (store.hasBefore || store.hasAfter) ? {} : photosByName(store.messages, senderPhoto)))
const images = useAuthImages(() => store.messages)

const loadingMessages = ref(false)
const messagesFailed = ref(false)
/** How many were unread when it was opened: the line above the first of them stays while it is read. */
const unread = ref(0)
/** The piece of internal work it was opened from, and the messages that came from, the newest first. */
const workId = ref('')
const workIds = ref<string[]>([])
let request: AbortController | null = null

/** Opens a conversation, or another stretch of the open one: the piece of work it was opened from stays, unless `workId` says otherwise. */
async function openConversation(id: string, { workId: from, around = '' }: { workId?: string; around?: string } = {}) {
  request?.abort()
  const mine = request = new AbortController()
  const other = openId.value !== id
  if (other) {
    openId.value = id
    unread.value = row.value?.unread_count ?? 0
    void loadEvaluations(id)
    void work.refresh()
    void findRow()
  }
  if (other || from !== undefined) {
    workId.value = from ?? ''
    workIds.value = []
  }
  messagesFailed.value = false
  loadingMessages.value = true
  try {
    const opening = store.openConversation(tenantId.value, id, { workId: from, around, channelId: row.value?.channel_id, signal: mine.signal })
    // Read before: it is there at once, and only what is new comes in.
    if (store.messages.length && !from && !around) loadingMessages.value = false
    const ids = await opening
    if (mine.signal.aborted) return
    loadingMessages.value = false
    if (from) workIds.value = [...ids].reverse()
  } catch {
    if (mine.signal.aborted) return
    loadingMessages.value = false
    messagesFailed.value = !store.messages.length
  }
  void store.fetchOtherAccounts(tenantId.value, id, other).catch(() => { /* It goes on with this one. */ })
}
/**
 * The person goes on in the reply box: there is nothing to click first. Not on a touch
 * screen, where that would bring up the keyboard over the messages they came to read.
 * `keys`: it was chosen with the keyboard, which goes on in the conversation anywhere.
 */
const touch = window.matchMedia?.('(pointer: coarse)').matches
async function openFromList(id: string, keys: boolean) {
  if (id === openId.value) { pane.value?.focus(); return }
  work.leave()
  // The lane stays open while the person goes from one conversation to the next; an evaluation is about one.
  if (lane.value !== 'work') lane.value = ''
  const opening = openConversation(id)
  tell()
  const chosen = document.activeElement
  await opening
  await nextTick()
  if ((keys || (!touch && pane.value?.writable())) && openId.value === id && document.activeElement === chosen) pane.value?.focus()
}
/** Goes on with another Zalo of theirs, in the conversation that one has with the same group. */
async function changeAccount(id: string) {
  store.moveDraft(openId.value, id)
  await openFromList(id, false)
  if (openId.value !== id) return
  pane.value?.moved()
  pane.value?.focus()
}
function close() {
  const id = openId.value, inside = desk.value?.contains(document.activeElement)
  request?.abort()
  evaluation?.abort()
  work.leave()
  openId.value = ''
  lane.value = ''
  workId.value = ''
  workIds.value = []
  store.closeConversation()
  tell()
  // Back to where it was chosen.
  if (inside) void nextTick(() => desk.value?.querySelector<HTMLElement>(`[data-conversation="${CSS.escape(id)}"]`)?.focus())
}

/** Shows a message that is not loaded, with what stands around it. */
async function find(id: string) {
  await openConversation(openId.value, { around: id })
  await nextTick()
  pane.value?.show(id, false)
}
/** On a narrow page the lane lies over the message it speaks of. */
function findFromLane(id: string) {
  if (room.value.over) showLane('')
  if (!pane.value?.show(id)) void find(id)
}
async function toLatest() {
  await openConversation(openId.value)
  await nextTick()
  pane.value?.toLatest()
}
function read(id: string) {
  if (row.value?.unread_count || id !== readUpTo.get(openId.value)) {
    readUpTo.set(openId.value, id)
    store.markRead(tenantId.value, openId.value, id).catch(() => { /* Told again with the next message. */ })
  }
}
const readUpTo = new Map<string, string>()

async function send(draft: ReplyDraft) {
  // To the conversation it was written in, whatever is open a moment later.
  void store.reply(tenantId.value, openId.value, draft, { id: auth.user?.id ?? '', name: auth.user?.name ?? '' })
  if (store.hasAfter) { await toLatest(); return }
  await nextTick()
  pane.value?.toLatest()
}

// ---------- Threads with agents ----------
const work = useWorkThread(() => tenantId.value, () => openId.value)
const hasLine = computed(() => lane.value === 'work' && !!work.threadId.value && !!work.anchorId.value && !room.value.over && !loadingMessages.value)
const anchor = computed(() => {
  const id = work.anchorId.value, message = id && store.messages.find(item => item.id === id)
  if (!id) return null
  return message ? { id, name: message.sender_name || customer.value, words: messageWords(message, t) } : { id, name: customer.value, words: '' }
})
watch(() => lane.value === 'work' && !!work.threadId.value, visible => { work.chat.visible = visible }, { immediate: true })

function showLane(tab: LaneTab | '') {
  // A phone has the one door.
  const door = phone.value ? 'work' : lane.value
  const back = !tab && lanePane.value?.holds()
  if (!tab) work.leave()
  lane.value = tab
  tell()
  if (back) void nextTick(() => pane.value?.focusDoor(door))
}
function openThread(id: string) {
  lane.value = 'work'
  work.open(id)
  tell()
}
function ask(messageId: string) {
  lane.value = 'work'
  work.begin(messageId)
}
function give(draft: ReplyDraft) {
  const from = pane.value?.replyBox()?.getBoundingClientRect()
  lane.value = 'work'
  void work.give(draft)
  // The box they were written in is the customer's again: what is typed next goes on in the thread.
  void nextTick(() => lanePane.value?.write())
  // Where the first words of the thread will stand: the lane itself is still on its way in.
  const card = desk.value?.getBoundingClientRect()
  carry(draft.text, from, card && new DOMRect(card.right - 300, card.top + 170, 280, 40))
}
/** An agent's answer goes into the reply box, for the person to read over and send. */
let using = 0
function use(words: string, from: DOMRect | undefined) {
  if (using) return
  const id = openId.value, thread = work.threadId.value === NEW_THREAD ? '' : work.threadId.value
  // The reply box may hold words for an agent: they go where such words belong.
  const draft = store.drafts[id]
  if (draft?.internal && (draft.text.trim() || draft.files.length)) work.keep(draft)
  if (room.value.over) showLane('')
  carry(words, from, pane.value?.replyBox()?.getBoundingClientRect())
  using = window.setTimeout(() => {
    using = 0
    store.takeWords(id, words, thread)
    if (openId.value === id) pane.value?.taken()
  }, still() ? 0 : 380)
}

// ---------- Evaluations ----------
const groups = ref<QcEvaluationGroup[]>([])
const evaluating = ref(false)
const timeline = computed(() => buildQcTimeline(groups.value))
const classified = computed(() => groups.value.filter(group => group.job_type === 'classification'))
let evaluation: AbortController | null = null
async function loadEvaluations(id: string) {
  evaluation?.abort()
  const { signal } = evaluation = new AbortController()
  groups.value = []
  evaluating.value = true
  try {
    const { data } = await api.get(`/tenants/${tenantId.value}/conversations/${id}/evaluations`, { signal })
    if (openId.value === id) groups.value = data?.groups ?? []
  } catch { /* The conversation reads well without. */ } finally {
    if (openId.value === id) evaluating.value = false
  }
}

// ---------- The address ----------
/** The address says what is open: a reload comes back to it, and on a phone "back" leads to the list. */
const TAB: Record<LaneTab, string> = { work: '', qc: 'evaluation', class: 'classification' }
const word = (value: unknown) => (typeof value === 'string' ? value : '')
function told() {
  const thread = work.threadId.value === NEW_THREAD ? '' : work.threadId.value
  return { conv: openId.value, tab: lane.value ? TAB[lane.value] : '', work: workId.value, thread }
}
function tell() {
  const now = told(), { conv: before, tab: _tab, work: _work, thread: _thread, ...others } = route.query
  const query = { ...others, ...Object.fromEntries(Object.entries(now).filter(([, value]) => value)) }
  void (phone.value && now.conv && !before ? router.push({ query }) : router.replace({ query }))
}
watch(() => work.threadId.value, () => { if (openId.value && word(route.query.thread) !== told().thread) tell() })

/** Follows a link, or the Back button of the browser. */
function follow() {
  const asked = { conv: word(route.query.conv), tab: word(route.query.tab), work: word(route.query.work), thread: word(route.query.thread) }, now = told()
  if (Object.entries(asked).every(([key, value]) => now[key as keyof typeof now] === value)) return
  if (!asked.conv) { if (openId.value) close(); return }
  if (asked.conv !== openId.value) work.leave()
  lane.value = asked.thread ? 'work' : asked.tab === 'evaluation' ? 'qc' : asked.tab === 'classification' ? 'class' : lane.value === 'work' ? 'work' : ''
  if (asked.conv !== openId.value || asked.work !== workId.value) void openConversation(asked.conv, { workId: asked.work })
  work.open(asked.thread)
}
let ready = false
watch(() => [route.query.conv, route.query.tab, route.query.work, route.query.thread], () => { if (ready) follow() })

// ---------- What comes in while the page is open ----------
const refresh = {
  list: useQueuedRefresh(async () => { await Promise.all([store.refreshConversations(tenantId.value, query(), openId.value).catch(() => {}), findRow()]) }),
  open: useQueuedRefresh(async () => {
    if (!openId.value) return
    await store.refreshMessages(tenantId.value).catch(() => {})
    // Only when they could not be read before.
    await store.fetchOtherAccounts(tenantId.value, openId.value).catch(() => {})
  }),
  threads: useQueuedRefresh(async () => { await Promise.all([work.refresh(), work.news()]) }),
}
type Part = keyof typeof refresh
/** What is out of date and cannot be read right now: it is on its way already, or nobody looks. */
const stale = new Set<Part>()
const held = (part: Part) => document.hidden || (part === 'list' && loading.value) || (part === 'open' && loadingMessages.value)
function renew(part: Part) {
  if (held(part)) stale.add(part)
  else { stale.delete(part); refresh[part]() }
}
const catchUp = () => { for (const part of [...stale]) if (!held(part)) renew(part) }
watch([loading, loadingMessages], catchUp)
document.addEventListener('visibilitychange', catchUp)
onBeforeUnmount(() => { document.removeEventListener('visibilitychange', catchUp) })
/** Events come in bursts, a message and its picture: one reading is enough for them. And not everyone who looks reads in the same moment. */
const PAUSE = 250
const soon: Partial<Record<Part, number>> = {}
function later(...parts: Part[]) {
  for (const part of parts) {
    clearTimeout(soon[part])
    soon[part] = window.setTimeout(() => { renew(part) }, PAUSE + Math.random() * 250)
  }
}
const { connected } = useTenantEvents(() => tenantId.value, event => {
  if (event === 'inbox_updated') later('list', 'open')
  if (event === 'inbox_threads_updated') later('threads', 'list')
}, () => {
  // The first time all of it has only just been read.
  if (ready) { renew('list'); renew('open'); renew('threads') }
  askAbilities()
})
/** Whom the person can tag. A line that was cut may have taken the answer with it. */
function askAbilities() {
  if (!ready) return
  if (!work.chat.abilities) void work.chat.loadAbilities()
  if (!work.chat.agents) void work.chat.loadAgents()
}
/** Said only when it lasts: a line that is cut for a moment is nobody's worry. */
const offline = ref(false)
let cut = 0
watch(connected, there => {
  clearTimeout(cut)
  if (there) offline.value = false
  else cut = window.setTimeout(() => { offline.value = true }, 6000)
})

onMounted(async () => {
  store.reset(tenantId.value)
  work.chat.enter(tenantId.value, auth.user?.id ?? '', false)
  // Staff who read messages may not see the channel list: it only names and fills a filter.
  if (auth.canView('channels')) void channels.fetchChannels(tenantId.value).then(() => { channelsKnown.value = true }).catch(() => {})
  void loadVerdicts()
  // A linked conversation does not wait for the list.
  ready = true
  askAbilities()
  const list = loadList()
  if (route.query.conv) follow()
  await list
})
onBeforeUnmount(() => {
  request?.abort()
  evaluation?.abort()
  clearTimeout(cut)
  Object.values(soon).forEach(clearTimeout)
  store.closeConversation()
})

// ---------- Sharing ----------
const exporting = ref(false)
const snackbar = ref(false)
const snackText = ref('')
const snackColor = ref<'success' | 'error'>('success')
function notify(text: string, color: 'success' | 'error' = 'success') {
  snackText.value = text
  snackColor.value = color
  snackbar.value = true
}
async function share() {
  const { href } = router.resolve({ path: `/${tenantId.value}/messages`, query: { conv: openId.value } })
  await navigator.clipboard.writeText(`${window.location.origin}${href}`)
  notify(t('msg_link_copied'))
}
/** The whole conversation as a text file, with its evaluations; not only the part that is loaded. */
async function download() {
  try {
    const { data } = await api.get<{ messages?: typeof store.messages }>(`/tenants/${tenantId.value}/conversations/${openId.value}/messages`)
    const messages = data.messages ?? []
    const rule = '─'.repeat(50)
    const lines = [
      t('msg_download_name', { name: customer.value }), t('msg_download_count', { count: messages.length }), rule, '',
      ...messages.flatMap(message => [`[${new Date(message.sent_at).toLocaleString(locale.value)}] ${message.sender_name || message.sender_type}: ${messageWords(message, t)}`, '']),
      ...(timeline.value.length ? [rule] : []),
      ...timeline.value.flatMap(snapshot => [
        [`${t('evaluate')} (${snapshot.jobName}): ${qcVerdictLabel(snapshot.verdict, t)}`, snapshot.score != null && `${snapshot.score}/100`, snapshot.scoreDelta != null && qcDeltaLabel(snapshot.scoreDelta, t)].filter(Boolean).join(' · '),
        ...(snapshot.review ? [t('msg_download_review', { text: snapshot.review })] : []),
      ]),
    ]
    saveText(lines.join('\n'), `chat-${customer.value}.txt`)
  } catch {
    notify(t('msg_export_failed'), 'error')
  }
}
</script>

<style scoped>
.messages-total { font-variant-numeric: tabular-nums; }
.messages-page { display: flex; flex: 1 1 0; flex-direction: column; min-block-size: 0; }
/* Over the padding of the page (DefaultLayout): from edge to edge, from the top bar to the bottom. */
.messages-page.is-screen { margin: -16px; }
.messages-top { display: grid; flex: none; grid-template-rows: 1fr; transition: grid-template-rows 0.44s cubic-bezier(0.2, 0.8, 0.2, 1), opacity 0.3s ease, visibility 0s; }
.messages-top > div { min-block-size: 0; overflow: hidden; }
.messages-top.is-folded { grid-template-rows: 0fr; opacity: 0; visibility: hidden; transition: grid-template-rows 0.44s cubic-bezier(0.2, 0.8, 0.2, 1), opacity 0.2s ease, visibility 0s 0.44s; }

/* It takes the height the window has left (`fill` of the route), and each pane scrolls on its own. */
.messages-desk {
  position: relative;
  display: flex;
  flex: 1 1 0;
  /* In a window too low for the list, the page scrolls after all. */
  min-block-size: 280px;
  margin-block-end: 0;
  overflow: hidden;
  isolation: isolate;
}

/* The red of the buttons in the lane, to be read on dark too. */
.messages-desk :deep(.v-btn.text-primary) { color: color-mix(in srgb, rgb(var(--v-theme-primary)) 82%, rgb(var(--v-theme-on-surface))) !important; }

/* The lane pushes the conversation aside while it opens; without room for that it comes over it. */
.lane-enter-active, .lane-leave-active { transition: inline-size 0.42s cubic-bezier(0.2, 0.8, 0.2, 1); }
.lane-enter-from, .lane-leave-to { inline-size: 0; }
.lane-over-enter-active, .lane-over-leave-active { transition: transform 0.38s cubic-bezier(0.2, 0.8, 0.2, 1); }
.lane-over-enter-from, .lane-over-leave-to { transform: translateX(102%); }
/* What lies under the lane waits; a press on it closes the lane. */
.messages-scrim { position: absolute; inset: 0; z-index: 2; background: rgba(15, 23, 42, 0.22); cursor: pointer; }
.v-theme--dark .messages-scrim { background: rgba(0, 0, 0, 0.42); }
.scrim-enter-active, .scrim-leave-active { transition: opacity 0.3s ease; }
.scrim-enter-from, .scrim-leave-to { opacity: 0; }
.line-leave-active { transition: opacity 0.16s ease; }
.line-leave-to { opacity: 0; }

/* ---------- Nothing open yet ---------- */
.messages-blank { display: grid; flex: 1; place-content: center; justify-items: center; gap: 6px; min-inline-size: 0; padding: 32px; background: radial-gradient(56% 46% at 50% 42%, rgba(var(--v-theme-info), 0.12), transparent 72%), var(--cqa-tint); text-align: center; }
.messages-blank strong { margin-block-start: 22px; font-size: 1.0625rem; font-weight: 650; line-height: 1.4; }
.messages-blank p { max-inline-size: 340px; margin: 0; color: var(--cqa-muted); font-size: 0.875rem; line-height: 1.5; text-wrap: balance; }
.messages-blank__scene { position: relative; inline-size: 250px; block-size: 168px; }
.messages-blank__bubble { position: absolute; display: grid; grid-template: 1fr 1fr / auto 1fr; align-items: center; gap: 6px 10px; inline-size: 168px; padding: 10px 14px 10px 10px; border: 1px solid var(--cqa-line); border-radius: 20px 20px 20px 6px; background: rgb(var(--v-theme-surface)); box-shadow: var(--cqa-shadow-float); }
.messages-blank__bubble > :first-child { grid-row: 1 / -1; }
.messages-blank__bubble.is-facebook { inset: 0 auto auto 0; }
.messages-blank__bubble.is-zalo_oa { inset: 58px 0 auto auto; border-radius: 20px 20px 6px 20px; }
.messages-blank__bubble.is-personal_zalo_import { inset: 116px auto auto 18px; }
.messages-blank__line { inline-size: 100%; block-size: 7px; border-radius: 4px; background: rgba(var(--v-theme-on-surface), 0.12); }
.messages-blank__line:last-child { inline-size: 62%; background: rgba(var(--v-theme-on-surface), 0.07); }

/* ---------- A phone or a small tablet: one pane at a time ---------- */
/* The reply box is at its foot: with a conversation open it never reaches below the window. */
.messages-desk.is-reading { min-block-size: 0; }
.messages-desk.is-phone:not(.is-reading) { min-block-size: 240px; }
.messages-desk.is-phone.is-reading { border-width: 0 !important; border-radius: 0 !important; }
.is-screen .messages-top { transition: none; }
.is-phone .messages-pane { inline-size: 100%; }
/* On a phone Zalo wears its blue. */
.is-phone .messages-pane[data-platform='zalo'] {
  --head-bg: linear-gradient(100deg, #0062e6, #0a56c9);
  --head-ring: #0062e6;
  --head-text: #fff;
  --head-muted: #fff;
  --head-accent: #fff;
  --head-pill: rgba(0, 0, 0, 0.18);
  --head-tools: #fff;
  --head-door: rgba(255, 255, 255, 0.16);
}

@media (prefers-reduced-motion: no-preference) {
  .messages-pane { animation: pane-in 0.34s cubic-bezier(0.2, 0.8, 0.2, 1) backwards; }
  .is-phone .messages-pane { animation-name: pane-over; }
  .messages-blank__bubble { animation: blank-in 0.5s cubic-bezier(0.2, 0.9, 0.3, 1.2) backwards; }
  .messages-blank__bubble.is-zalo_oa { animation-delay: 0.12s; }
  .messages-blank__bubble.is-personal_zalo_import { animation-delay: 0.24s; }
}
@keyframes pane-in { from { opacity: 0; } }
@keyframes pane-over { from { opacity: 0.4; transform: translateX(56px); } }
@keyframes blank-in { from { opacity: 0; transform: scale(0.8); } }
@media (prefers-reduced-motion: reduce) {
  .messages-top, .lane-enter-active, .lane-leave-active, .lane-over-enter-active, .lane-over-leave-active, .scrim-enter-active, .scrim-leave-active { transition: none !important; }
}
</style>
