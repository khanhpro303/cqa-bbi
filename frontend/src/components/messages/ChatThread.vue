<!--
  The messages of one conversation, drawn the way the app they came from draws
  them: `platform` picks the skin. The colors of a skin (`--thread-*`, `--bubble-*`)
  come from the card around it, so its header can wear them too; what differs in
  shape is in the `.is-messenger` and `.is-zalo` rules below.
  The Messages page and the test chat (components/test-chat) both write, so what they
  write with fills the `foot` slot. The test chat also says who is typing, and leaves
  names out of a chat of two. On the Messages page a long conversation comes in
  stretches: `older` and `newer` ask for the next one.
-->
<template>
  <div class="chat-thread" :class="`is-${platform}`">
    <div class="chat-scroll">
      <div
        ref="scroller"
        class="messages-thread"
        :role="label ? 'log' : 'region'"
        :aria-label="label || t('nav_messages')"
        :aria-busy="loading"
        tabindex="0"
      >
        <div v-if="loading" class="chat-ghosts" role="status">
          <span v-for="n in 6" :key="n" class="chat-ghost" aria-hidden="true" />
          <span class="d-sr-only">{{ t('loading') }}</span>
        </div>
        <div v-else-if="!rows.length && !typing" class="cqa-empty chat-empty" role="status">
          <slot name="empty">
            <v-icon size="36" aria-hidden="true">mdi-message-text-outline</v-icon>
            <span>{{ t('msg_empty_conversation') }}</span>
          </slot>
        </div>
        <div v-else ref="list" class="chat-rows">
          <div v-if="hasBefore" class="chat-more" aria-hidden="true"><BotWaiting v-if="loadingMore" /></div>
          <template v-for="{ key, msg, body, divider, groupStart, groupEnd, outgoing, system, clock, fullTime, late } in rows" :key="key">
            <div v-if="divider" class="messages-thread-date"><span>{{ divider }}</span></div>
            <slot name="before" :message="msg" :late="late" />
            <div
              class="message-row"
              :data-message-id="msg.id"
              :aria-current="msg.id === activeWorkId ? 'true' : undefined"
              :tabindex="msg.id === activeWorkId ? 0 : undefined"
              :class="{
                'message-row--outgoing': outgoing,
                'message-row--system': system,
                'message-row--start': groupStart,
                'message-row--end': groupEnd,
                'message-row--bare': body.bare,
                'message-row--late': late > 0,
                'message-row--linked': workIds.has(msg.id),
                'message-row--work-focused': msg.id === activeWorkId,
                'message-row--going': msg.status === 'queued' || msg.status === 'sending',
                'message-row--unsent': msg.status === 'failed' || msg.status === 'unknown',
              }"
              :style="late > 0 ? { '--late': late } : undefined"
            >
              <div v-if="!system && (!outgoing || msg.sender_avatar_url)" class="message-avatar" aria-hidden="true">
                <IdentityAvatar v-if="platform === 'zalo' ? groupStart : groupEnd" :name="msg.sender_name" :src="msg.sender_avatar_url" :size="platform === 'zalo' ? 34 : 28" />
              </div>
              <div class="message-stack">
                <div v-if="groupStart && !direct && (msg.sent_by?.name || msg.sender_name)" class="message-sender">
                  <template v-if="msg.sent_by?.name">{{ msg.sent_by.name }} <span class="message-via">{{ t('msg_via_cqa') }}</span></template>
                  <template v-else>{{ msg.sender_name }}</template>
                </div>

                <div v-if="body.reminder" class="message-bubble message-card is-reminder">
                  <div class="message-card__kind"><v-icon size="14" aria-hidden="true">mdi-calendar-clock</v-icon>{{ t('msg_reminder') }}</div>
                  <img v-if="body.reminder.imageUrl && !failedImages.has(body.reminder.imageUrl)" :src="body.reminder.imageUrl" alt="" class="message-card__image" @error="failedImages.add(body.reminder.imageUrl)">
                  <div v-if="body.reminder.title" class="message-card__title">{{ body.reminder.title }}</div>
                  <div v-if="body.reminder.description" class="message-card__text">{{ body.reminder.description }}</div>
                </div>

                <div v-else-if="body.link" class="message-bubble message-card is-link">
                  <div class="message-card__kind"><v-icon size="14" aria-hidden="true">mdi-link-variant</v-icon>{{ t('msg_external_link') }}</div>
                  <img v-if="body.link.imageUrl && !failedImages.has(body.link.imageUrl)" :src="body.link.imageUrl" alt="" class="message-card__image" @error="failedImages.add(body.link.imageUrl)">
                  <div v-if="body.link.title" class="message-card__title">{{ body.link.title }}</div>
                  <div v-if="body.link.description" class="message-card__text">{{ body.link.description }}</div>
                  <div v-if="body.link.source" class="message-card__text">{{ t('msg_link_source', { source: body.link.source }) }}</div>
                  <a :href="body.link.href" target="_blank" rel="noopener noreferrer" class="message-card__link">{{ body.link.href }}</a>
                </div>

                <div v-else-if="body.image" class="message-bubble message-card is-image">
                  <button
                    v-if="!failedImages.has(body.image.imageUrl)"
                    type="button"
                    class="message-image-button"
                    :aria-label="t('cc_view_image')"
                    @click="openImage(body.image.imageUrl, $event)"
                  >
                    <img :src="body.image.imageUrl" alt="" class="message-attachment-image" @error="failedImages.add(body.image.imageUrl)">
                  </button>
                  <div v-if="body.image.title" class="message-card__title">{{ body.image.title }}</div>
                  <a :href="body.image.imageUrl" target="_blank" rel="noopener noreferrer" class="message-card__link" :title="body.image.imageUrl">{{ t('msg_open_original') }}</a>
                </div>

                <div v-else class="message-bubble">
                  <component :is="msg.quote.id ? 'button' : 'div'" v-if="msg.quote" :type="msg.quote.id ? 'button' : undefined" class="message-quote" :class="{ 'has-thumb': msg.quote.file }" :title="msg.quote.id ? t('msg_quote_open') : undefined" @click="msg.quote.id && emit('open', msg.quote.id)">
                    <span v-if="msg.quote.file" class="message-quote__thumb" aria-hidden="true">
                      <img v-if="quoteThumb(msg.quote)" :src="quoteThumb(msg.quote)" alt="" @error="failedImages.add(quoteThumb(msg.quote))">
                      <v-icon v-else-if="msg.quote.file.kind !== 'video'" :icon="QUOTE_ICONS[msg.quote.file.kind]" size="20" />
                      <v-icon v-if="msg.quote.file.kind === 'video'" class="message-quote__play" icon="mdi-play-circle" size="18" />
                    </span>
                    <strong v-if="msg.quote.sender_name">{{ msg.quote.sender_name }}</strong>
                    <span class="message-quote__words">{{ quoteWords(msg.quote, t) }}</span>
                  </component>
                  <MessageText v-if="body.text" v-ascii-reveal.chat="reveal(msg)" class="message-text" :text="body.text" :mentions="msg.mentions" />
                  <div v-if="body.note" class="message-note">{{ t(body.note) }}</div>
                  <div v-if="body.files.length" class="message-files" :class="{ 'is-album': body.bare && body.files.length > 1 }">
                    <template v-for="({ file, image, video, url }, i) in body.files" :key="i">
                      <MessageVideo v-if="video" :file="file" :poster="body.poster" />
                      <template v-else-if="image">
                        <button
                          v-if="images[url] && images[url] !== 'loading' && !failedImages.has(images[url])"
                          type="button"
                          class="message-image-button"
                          :aria-label="file.name || t('cc_view_image')"
                          @click="openImage(images[url]!, $event)"
                        >
                          <img :src="images[url]" alt="" class="message-attachment-image" @error="failedImages.add(images[url]!)">
                        </button>
                        <v-progress-circular v-else-if="images[url] === 'loading'" indeterminate size="24" width="2" class="ma-2" />
                        <v-chip v-else size="x-small" variant="tonal">
                          <v-icon start size="16" aria-hidden="true">mdi-image-off-outline</v-icon>
                          {{ file.name || t('msg_image_note') }}
                        </v-chip>
                      </template>
                      <ChatAttachmentLink v-else :file-name="file.name || file.type || 'File'" :local-path="file.local_path" :external-url="file.url" />
                    </template>
                  </div>
                  <slot name="extra" :message="msg" />
                </div>

                <div v-if="clock || workIds.has(msg.id)" class="message-meta">
                  <v-icon
                    v-if="workIds.has(msg.id)" icon="mdi-link-variant" size="14"
                    :aria-label="t('msg_work_source')" :title="t('msg_work_source')" role="img"
                  />
                  <time v-if="clock" :datetime="msg.sent_at" :title="fullTime">{{ clock }}</time>
                  <v-icon
                    v-if="outgoing && msg.client_id && !(msg.status === 'failed' || msg.status === 'unknown')" :key="msg.status ?? 'sent'" class="message-sent" size="14" role="img"
                    :icon="msg.status ? 'mdi-clock-outline' : 'mdi-check'" :aria-label="t(msg.status ? 'msg_sending' : 'msg_sent')" :title="t(msg.status ? 'msg_sending' : 'msg_sent')"
                  />
                </div>
              </div>
            </div>
            <slot name="after" :message="msg" :outgoing="outgoing" :late="late" />
          </template>
          <div v-if="typing" class="message-row message-row--start message-row--end message-row--typing" role="status">
            <div class="message-avatar" aria-hidden="true"><IdentityAvatar :name="typing" :size="platform === 'zalo' ? 34 : 28" /></div>
            <div class="message-stack">
              <div class="message-bubble">
                <BotWaiting class="message-typing" />
                <span class="d-sr-only">{{ t('msg_typing', { name: typing }) }}</span>
              </div>
            </div>
          </div>
          <slot name="tools" :list="list" />
        </div>
      </div>
      <JumpToLatest v-if="!loading && rows.length" :scroller="scroller" :fresh="fresh" :beyond="hasAfter" @latest="emit('latest')" />
    </div>
    <slot name="foot" />

    <v-dialog
      :model-value="Boolean(lightboxSrc)"
      :aria-label="t('cc_view_image')"
      max-width="min(92vw, 1100px)"
      @update:model-value="!$event && (lightboxSrc = '')"
      @after-leave="restoreLightboxFocus"
    >
      <div class="messages-lightbox">
        <v-btn icon="mdi-close" variant="flat" size="small" :aria-label="t('msg_close_image')" :title="t('msg_close_image')" @click="lightboxSrc = ''" />
        <img v-if="lightboxSrc" :src="lightboxSrc" :alt="t('cm_attachment')">
      </div>
    </v-dialog>
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import type { Message } from '../../stores/conversations'
import {
  archivedMediaCaption,
  isRecalledMessage,
  parseImageMessagePayload,
  parseReminderPayload,
  parseStructuredMessageText,
  parseThirdPartyLinkMessagePayload,
  videoPoster,
  type ImageMessageView,
  type ReminderMessageView,
  type ThirdPartyLinkMessageView,
} from '../../utils/message-render'
import IdentityAvatar from '../channels/IdentityAvatar.vue'
import MessageText from '../channels/MessageText.vue'
import BotWaiting from '../BotWaiting.vue'
import ChatAttachmentLink from '../ChatAttachmentLink.vue'
import JumpToLatest from './JumpToLatest.vue'
import { exactTimeFormat } from './messageTime'
import { quoteWords } from './sendWords'
import MessageVideo from './MessageVideo.vue'
import { isImageFile, isVideoFile, messageFiles, messageFileUrl, type MessageFile } from './messageFiles'
import { vAsciiReveal } from '../../utils/asciiReveal'

const props = withDefaults(defineProps<{
  messages: readonly Message[]
  platform: 'messenger' | 'zalo' | 'default'
  loading: boolean
  /** Picture address → what to show for it: an address the browser may read, or 'loading'. */
  images: Readonly<Record<string, string>>
  /** The messages a piece of work came from, and the one being read. */
  workIds: ReadonlySet<string>
  activeWorkId?: string
  /** A chat of two: the names stay out of the bubbles, as in the apps. */
  direct?: boolean
  /** The bot that is writing now; empty when none is. */
  typing?: string
  /** The name of a chat that goes on while it is open: each new message is read out. */
  label?: string
  /** Whose words decode into place. Unless told otherwise the chatbot's, whose replies are saved under one name (BotSenderName in backend/chatmemory/recorder.go). */
  reveal?: (msg: Message) => boolean
  /** There is more above, or below, than what is loaded; `loadingMore` while it is on its way. */
  hasBefore?: boolean
  hasAfter?: boolean
  loadingMore?: boolean
}>(), { activeWorkId: undefined, typing: '', label: '', reveal: (msg: Message) => msg.sender_type === 'agent' && msg.sender_name === 'Chatbot AI' })

const emit = defineEmits<{
  older: []
  newer: []
  /** To the newest message, which is not loaded. */
  latest: []
  /** The reader came to the end of the messages, or left it. */
  end: [there: boolean]
  /** The message another one answers. */
  open: [id: string]
}>()
const { t, locale } = useI18n()

interface MessageBody {
  reminder?: ReminderMessageView
  link?: ThirdPartyLinkMessageView
  image?: ImageMessageView
  text: string
  /** Text key that stands for a message without words. */
  note: string
  files: { file: MessageFile; image: boolean; video: boolean; url: string }[]
  /** The still picture of its video. */
  poster?: string
  /** Only pictures and videos: shown without a bubble, as the apps do. */
  bare: boolean
}

function bodyOf(msg: Message): MessageBody {
  const content = msg.content || ''
  if (isRecalledMessage(content)) return { text: '', note: 'msg_recalled_note', files: [], bare: false }
  const caption = archivedMediaCaption(msg.content, msg.content_type, msg.attachments)
  const text = caption ?? (parseStructuredMessageText(content) || content)
  const files = messageFiles(msg.attachments).map(file => ({ file, image: isImageFile(file), video: !!(file.local_path || file.url) && isVideoFile(file), url: messageFileUrl(file) }))
  const body: MessageBody = { text, note: '', files, bare: false }
  if (files.some(file => file.video)) body.poster = videoPoster(content)
  if (caption === undefined) {
    const reminder = parseReminderPayload(content)
    if (reminder) return { ...body, reminder }
    const link = parseThirdPartyLinkMessagePayload(content)
    if (link) return { ...body, link }
    const image = parseImageMessagePayload(content)
    if (image) return { ...body, image }
  }
  const pictures = files.some(file => file.image)
  const media = files.some(file => file.image || file.video)
  if (msg.content_type === 'sticker' && !pictures) body.note = 'msg_sticker_note'
  else if (!msg.content && msg.content_type === 'attachment' && !files.length) body.note = 'msg_file_note'
  body.bare = !text && !body.note && media && files.every(file => file.image || file.video)
  return body
}

const BURST = 10 * 60 * 1000
const PAUSE = 60 * 60 * 1000
/** How many of the newest messages come in one after the other. */
const LATE = 10
/**
 * How each message came: those there at first one after the other (its place in that
 * line), what arrives later at once (1), what is loaded above without a show (0).
 */
let came = new Map<string, number>()
watch(() => props.loading, () => { came = new Map() }, { flush: 'sync' })

const rows = computed(() => {
  const dayFormat = new Intl.DateTimeFormat(locale.value, { dateStyle: 'long' })
  const fullFormat = exactTimeFormat(locale.value)
  const clockFormat = new Intl.DateTimeFormat(locale.value, { hour: '2-digit', minute: '2-digit', hourCycle: 'h23' })
  const { messages } = props
  let previousDate: Date | undefined
  // What is sent from here is one bubble from the first moment on, before and after it is a real message.
  const parts = new Map<string, number>()
  const keys = messages.map(({ id, client_id: sent }) => {
    if (!sent) return id
    const part = parts.get(sent) ?? 0
    parts.set(sent, part + 1)
    return `${sent}/${part}`
  })
  const first = !came.size
  const known = keys.map(key => came.has(key))
  const end = known.lastIndexOf(true)
  keys.forEach((key, index) => {
    if (!known[index]) came.set(key, first ? Math.max(0, LATE - messages.length + index + 1) : index > end ? 1 : 0)
  })
  const built = messages.map((msg, index) => {
    const date = new Date(msg.sent_at)
    const validTime = Number.isFinite(date.getTime())
    const newDay = validTime && date.toDateString() !== previousDate?.toDateString()
    const gap = Math.abs(date.getTime() - (previousDate?.getTime() ?? NaN))
    const previous = messages[index - 1]
    const system = msg.sender_type === 'system'
    const grouped = previous && !system && !newDay &&
      msg.sender_type === previous.sender_type && msg.sender_name === previous.sender_name &&
      msg.sender_avatar_url === previous.sender_avatar_url && msg.sent_by?.id === previous.sent_by?.id && gap < BURST
    previousDate = date
    const clock = validTime ? clockFormat.format(date) : ''
    return {
      key: keys[index]!,
      msg,
      body: bodyOf(msg),
      outgoing: msg.sender_type === 'agent',
      system,
      groupStart: !grouped,
      divider: newDay ? `${clock}, ${dayFormat.format(date)}` : gap >= PAUSE ? clock : '',
      clock,
      fullTime: validTime ? fullFormat.format(date) : '',
      late: came.get(keys[index]!) ?? 0,
    }
  })
  return built.map((row, index) => ({ ...row, groupEnd: built[index + 1]?.groupStart ?? true }))
})

// ---------- Pictures ----------
const failedImages = ref(new Set<string>())
watch(() => props.messages, () => failedImages.value.clear())

const QUOTE_ICONS = { image: 'mdi-image-outline', video: '', file: 'mdi-paperclip' }
/** The quoted picture as an <img> can show it; empty while it loads or when there is none. */
function quoteThumb({ file }: NonNullable<Message['quote']>): string {
  const preview = file?.preview ?? ''
  const shown = preview.startsWith('/api/') ? props.images[preview] : preview
  return shown && shown !== 'loading' && !failedImages.value.has(shown) ? shown : ''
}

const lightboxSrc = ref('')
let lightboxTrigger: HTMLElement | null = null

function openImage(source: string, event: MouseEvent) {
  lightboxTrigger = event.currentTarget as HTMLElement
  lightboxSrc.value = source
}

function restoreLightboxFocus() {
  lightboxTrigger?.focus({ preventScroll: true })
  lightboxTrigger = null
}

// ---------- Scrolling ----------
const scroller = ref<HTMLElement | null>(null)
const list = ref<HTMLElement | null>(null)
/** How many messages came below while the reader was further up. */
const fresh = ref(0)
/** How near an end asks for what follows it. */
const NEAR = 400

watch([scroller, list], ([container, content], _, onCleanup) => {
  if (!container || !content) return

  let pinnedToLatest = !props.activeWorkId && !props.hasAfter
  let lastPinnedTop: number | undefined
  let lastViewportHeight = 0
  let lastContentHeight = 0
  function atEnd(there: boolean) {
    if (there === pinnedToLatest) return
    pinnedToLatest = there
    if (there) fresh.value = 0
    emit('end', there)
  }
  function trackScroll() {
    if (!container?.clientHeight) return
    if (props.hasBefore && !props.loadingMore && container.scrollTop < NEAR) emit('older')
    if (props.hasAfter && !props.loadingMore && container.scrollHeight - container.clientHeight - container.scrollTop < NEAR) emit('newer')
    const resized = container.clientHeight !== lastViewportHeight || container.scrollHeight !== lastContentHeight
    // The browser can adjust scrollTop for its anchor before the resize observer runs.
    if (pinnedToLatest && (resized || container.scrollTop === lastPinnedTop)) return
    atEnd(!props.hasAfter && container.scrollHeight - container.clientHeight - container.scrollTop <= 8)
  }
  function keepLatestVisible() {
    if (!container?.clientHeight) return
    lastViewportHeight = container.clientHeight
    lastContentHeight = container.scrollHeight
    if (!pinnedToLatest || props.activeWorkId || props.hasAfter) return
    container.scrollTop = container.scrollHeight
    lastPinnedTop = container.scrollTop
  }

  keepLatestVisible()
  fresh.value = 0
  emit('end', pinnedToLatest)
  const observer = new ResizeObserver(keepLatestVisible)
  observer.observe(container)
  observer.observe(content)
  container.addEventListener('scroll', trackScroll, { passive: true })
  onCleanup(() => {
    observer.disconnect()
    container.removeEventListener('scroll', trackScroll)
  })
}, { flush: 'post' })

/** What is loaded above goes on top of what is read: that stays where it is on screen. */
watch(() => props.messages, async (now, before) => {
  const container = scroller.value, first = before[0]
  if (!container || !first || !now.length) return
  if (now[0]!.id !== first.id && now.some(m => m.id === first.id)) {
    const row = () => list.value?.querySelector<HTMLElement>(`[data-message-id="${CSS.escape(first.id)}"]`)
    const top = row()?.getBoundingClientRect().top
    if (top === undefined) return
    // The browser would move it too: once is enough.
    container.style.overflowAnchor = 'none'
    await nextTick()
    container.scrollTop += (row()?.getBoundingClientRect().top ?? top) - top
    requestAnimationFrame(() => { container.style.overflowAnchor = '' })
    return
  }
  const last = before.at(-1)!, at = now.findIndex(m => m.id === last.id)
  const away = container.scrollHeight - container.clientHeight - container.scrollTop > 8
  if (away && at >= 0) fresh.value += now.slice(at + 1).filter(m => !m.client_id).length
}, { flush: 'pre' })

/** Brings the message being read to the middle; false when it is not on screen yet. */
function showWorkMessage(smooth: boolean): boolean {
  return bringToMiddle(list.value?.querySelector<HTMLElement>('.message-row--work-focused'), smooth)
}
/** Brings one message to the middle and points it out; false when it is not loaded. */
function showMessage(id: string, smooth = true): boolean {
  const row = list.value?.querySelector<HTMLElement>(`[data-message-id="${CSS.escape(id)}"]`)
  if (!bringToMiddle(row, smooth)) return false
  if (!window.matchMedia('(prefers-reduced-motion: reduce)').matches) {
    row!.querySelector('.message-stack')?.animate?.(
      [{ scale: 1 }, { scale: 1.035, offset: 0.3 }, { scale: 1 }],
      { duration: 620, delay: smooth ? 260 : 0, easing: 'cubic-bezier(0.2, 0.8, 0.2, 1)' },
    )
  }
  return true
}
function bringToMiddle(row: HTMLElement | null | undefined, smooth: boolean): boolean {
  const container = scroller.value
  if (!container || !row) return false
  const rowBounds = row.getBoundingClientRect()
  const centerOffset = Math.max(0, (container.clientHeight - rowBounds.height) / 2)
  container.scrollTo({
    top: container.scrollTop + rowBounds.top - container.getBoundingClientRect().top - centerOffset,
    behavior: smooth && !window.matchMedia('(prefers-reduced-motion: reduce)').matches ? 'smooth' : 'instant',
  })
  return true
}

/** Down to the newest message, wherever the reader was: they just wrote one. */
function toLatest() {
  const container = scroller.value
  if (container) container.scrollTop = container.scrollHeight
}

defineExpose({ showWorkMessage, showMessage, toLatest, scroller, list })
</script>

<style scoped>
.chat-thread {
  --face: 28px;
  display: flex;
  flex: 1 1 0;
  flex-direction: column;
  min-block-size: 0;
  min-inline-size: 0;
  container: chat-thread / inline-size;
  background: var(--thread-bg);
  color: var(--thread-text);
}
.chat-scroll { position: relative; display: flex; flex: 1 1 0; flex-direction: column; min-block-size: 0; }
.messages-thread {
  flex: 1 1 0;
  min-block-size: 0;
  overflow: hidden auto;
  overscroll-behavior-y: contain;
  padding: 16px clamp(10px, 3cqi, 28px) 18px;
  scrollbar-gutter: stable;
}
.messages-thread:focus-visible,
.message-image-button:focus-visible {
  outline: 2px solid var(--thread-accent);
  outline-offset: -2px;
}
/* With room to spare: the round button of the in-app chat floats over this corner,
   so what we sent stands clear of it. */
@container chat-thread (min-width: 480px) { .messages-thread { padding-inline-end: 52px; } }
/* A short conversation stands at the bottom, where the newest message always is. */
.chat-rows { position: relative; min-block-size: 100%; align-content: end; }
.chat-more { display: grid; place-items: center; block-size: 44px; color: var(--thread-accent); }
.chat-more :deep(canvas) { color: inherit; }
.chat-empty { min-block-size: 100%; justify-content: center; color: var(--thread-muted); }

.messages-thread-date {
  display: flex;
  justify-content: center;
  margin-block: 18px 10px;
  color: var(--thread-muted);
  font-size: 0.75rem;
  font-weight: 600;
  font-variant-numeric: tabular-nums;
}
.messages-thread-date:first-child { margin-block-start: 0; }
.messages-thread-date span { padding: 3px 12px; border-radius: 999px; background: var(--thread-divider, transparent); }

/* ---------- One message ---------- */
.message-row {
  display: flex;
  align-items: flex-end;
  gap: 8px;
  margin-block-start: 2px;
}
.message-row--start { margin-block-start: 12px; }
.message-row--outgoing { justify-content: flex-end; }
.message-row--system { justify-content: center; text-align: center; }
.message-avatar { flex: 0 0 var(--face); }
.message-row--outgoing .message-avatar { order: 1; }
.message-stack {
  position: relative;
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 2px;
  min-inline-size: 0;
  /* Leaves room for the avatar and, beside the bubble, for the time. */
  max-inline-size: min(36rem, 100% - var(--face) - 56px);
  overflow-wrap: anywhere;
}
.message-row--outgoing .message-stack { align-items: flex-end; }
.message-row--system .message-stack { align-items: center; max-inline-size: 86%; }

.message-sender,
.message-meta {
  color: var(--thread-muted);
  font-size: 0.6875rem;
  line-height: 1.4;
}
.message-sender { margin-inline: 12px; font-weight: 600; }
.message-meta {
  display: flex;
  align-items: center;
  gap: 4px;
  margin-inline: 8px;
  white-space: nowrap;
  font-variant-numeric: tabular-nums;
}
.message-meta .v-icon { color: var(--thread-accent); }
/* Inside a burst the time waits beside its bubble for the pointer, as in the apps.
   Without a pointer, or for whoever reads with the keyboard, it is simply there. */
.message-row:not(.message-row--end, .message-row--linked, .message-row--system) .message-meta {
  position: absolute;
  inset-block-end: 6px;
  inset-inline-start: 100%;
  margin: 0 0 0 8px;
  opacity: 0;
  transition: opacity 0.15s ease;
}
.message-row--outgoing:not(.message-row--end, .message-row--linked) .message-meta {
  inset-inline: auto 100%;
  margin: 0 8px 0 0;
}
.message-row:hover .message-meta,
.messages-thread:focus-visible .message-meta { opacity: 1 !important; }
@media (hover: none) { .message-meta { opacity: 1 !important; } }

.message-bubble {
  min-inline-size: 0;
  max-inline-size: 100%;
  padding: 8px 12px;
  border: 1px solid var(--bubble-border);
  border-radius: var(--bubble-radius);
  background: var(--bubble-in);
}
.message-row--outgoing .message-bubble { background: var(--bubble-out); color: var(--bubble-out-text); }
.message-row--system .message-bubble {
  padding-block: 4px;
  border-color: transparent;
  background: none;
  color: var(--thread-muted);
}
.message-row--system .message-text { font-size: 0.8125rem; }
.message-row--bare .message-bubble { padding: 0; border: 0; background: none; color: inherit; }
/* Bubbles of one burst are joined on the side they stand on. */
.message-row:not(.message-row--outgoing, .message-row--system, .message-row--start) .message-bubble { border-start-start-radius: var(--bubble-join); }
.message-row:not(.message-row--outgoing, .message-row--system, .message-row--end) .message-bubble { border-end-start-radius: var(--bubble-join); }
.message-row--outgoing:not(.message-row--start) .message-bubble { border-start-end-radius: var(--bubble-join); }
.message-row--outgoing:not(.message-row--end) .message-bubble { border-end-end-radius: var(--bubble-join); }

.message-text { white-space: pre-wrap; font-size: 0.9063rem; line-height: 1.42; }
.message-note { font-size: 0.8125rem; font-style: italic; opacity: 0.8; }

.message-typing :deep(canvas) { color: var(--thread-accent); }

.message-via { font-weight: 400; }
/* What the message answers: a press leads to it. */
.message-quote {
  display: grid;
  max-inline-size: 100%;
  margin: 0 0 6px;
  padding: 5px 10px;
  border: 0;
  border-inline-start: 3px solid currentcolor;
  border-radius: 6px;
  background: color-mix(in srgb, currentcolor 8%, transparent);
  color: inherit;
  font: inherit;
  font-size: 0.8125rem;
  line-height: 1.4;
  text-align: start;
}
button.message-quote { cursor: pointer; transition: background-color 0.2s ease; }
button.message-quote:hover { background: color-mix(in srgb, currentcolor 14%, transparent); }
button.message-quote:focus-visible { outline: 2px solid var(--thread-accent); outline-offset: 2px; }
.message-quote.has-thumb { grid-template-columns: 40px minmax(0, 1fr); column-gap: 8px; align-content: center; }
.message-quote__thumb { display: grid; grid-row: span 2; align-self: center; place-items: center; inline-size: 40px; block-size: 40px; overflow: hidden; border-radius: 4px; background: color-mix(in srgb, currentcolor 10%, transparent); }
.message-quote__thumb > * { grid-area: 1 / 1; }
.message-quote__thumb img { inline-size: 100%; block-size: 100%; object-fit: cover; }
.message-quote__play { color: #fff; filter: drop-shadow(0 0 2px rgb(0 0 0 / 0.6)); }
.message-quote strong { font-weight: 650; }
.message-quote__words { display: -webkit-box; overflow: hidden; -webkit-box-orient: vertical; -webkit-line-clamp: 2; opacity: 0.85; }

/* ---------- Written here: on its way, with the customer, or not ---------- */
.message-stack { transition: opacity 0.3s ease; }
.message-row--going .message-stack { opacity: 0.78; }
.message-row--unsent:not(.message-row--bare) .message-bubble { outline: 1.5px dashed color-mix(in srgb, rgb(var(--v-theme-error)) 55%, transparent); outline-offset: 2px; }
.is-zalo .message-row--unsent:not(.message-row--bare) .message-bubble { outline: 0; }
.is-zalo .message-row--unsent:not(.message-row--bare) .message-stack { outline: 1.5px dashed color-mix(in srgb, rgb(var(--v-theme-error)) 55%, transparent); outline-offset: 2px; }
.message-row--going .message-meta, .message-row--unsent .message-meta { opacity: 1; }

/* ---------- Pictures and files ---------- */
.message-files { display: grid; justify-items: start; gap: 6px; }
.message-text + .message-files { margin-block-start: 8px; }
.message-files.is-album { grid-template-columns: repeat(2, minmax(0, 150px)); gap: 4px; }
.message-files.is-album .message-image-button { inline-size: 100%; }
.message-files.is-album .message-attachment-image { inline-size: 100%; aspect-ratio: 1; object-fit: cover; }
.message-image-button {
  display: block;
  /* A length, not a share of the bubble: a bubble as wide as its content cannot take shares. */
  max-inline-size: 280px;
  overflow: hidden;
  padding: 0;
  border: 0;
  border-radius: calc(var(--bubble-radius) - 4px);
  background: none;
  cursor: zoom-in;
}
.message-attachment-image {
  display: block;
  max-inline-size: 100%;
  max-block-size: 300px;
  object-fit: contain;
  transition: transform 0.35s cubic-bezier(0.2, 0.8, 0.2, 1);
}
.message-image-button:hover .message-attachment-image { transform: scale(1.03); }
/* A file is a small card, not a chip. */
.message-files :deep(.v-chip) {
  max-inline-size: 100%;
  height: auto;
  min-height: 40px;
  padding: 7px 14px 7px 10px;
  border-radius: 10px;
  font-size: 0.8125rem;
  font-weight: 600;
  white-space: normal;
}
/* The chip sets the size of its icon inline. */
.message-files :deep(.v-chip .v-icon) { inline-size: 20px !important; block-size: 20px !important; margin-inline: 0 8px; font-size: 20px !important; }
.message-files :deep(.v-chip__content) { min-inline-size: 0; overflow-wrap: anywhere; text-align: start; }

/* ---------- Cards inside a bubble: a reminder, a link, a picture with a title ---------- */
.message-card { inline-size: 280px; }
.message-card__kind {
  display: flex;
  align-items: center;
  gap: 5px;
  margin-block-end: 6px;
  color: var(--thread-accent);
  font-size: 0.75rem;
  font-weight: 650;
}
.is-reminder .message-card__kind { color: color-mix(in srgb, rgb(var(--v-theme-warning)) 48%, var(--thread-text)); }
.message-card__image { display: block; inline-size: 100%; max-block-size: 220px; margin-block-end: 8px; border-radius: 8px; object-fit: cover; }
.message-card__title { white-space: pre-wrap; font-size: 0.875rem; font-weight: 600; line-height: 1.4; }
.message-card__text { margin-block-start: 3px; white-space: pre-wrap; font-size: 0.8125rem; line-height: 1.4; opacity: 0.8; }
.message-card__link { display: block; margin-block-start: 6px; color: var(--thread-accent); font-size: 0.75rem; overflow-wrap: anywhere; }
.message-card.is-image .message-image-button + * { margin-block-start: 8px; }
/* The accent is made for a pale bubble: on a deep one the bubble's own color reads better. */
.is-messenger .message-row--outgoing :is(.message-card__kind, .message-card__link) { color: inherit; }
.is-messenger .message-row--outgoing :is(.message-note, .message-card__text) { opacity: 1; }

/* ---------- Messenger ---------- */
.is-messenger .message-sender { font-weight: 500; }

/* ---------- Zalo: the avatar stands at the first message of a burst, and one box holds the name, the words and the time ---------- */
.is-zalo { --face: 34px; }
.is-zalo .message-row { align-items: flex-start; }
.is-zalo .message-row--start { margin-block-start: 14px; }
.is-zalo .message-row:not(.message-row--start) { margin-block-start: 4px; }
.is-zalo .message-row:not(.message-row--system, .message-row--bare) .message-stack {
  gap: 3px;
  align-items: flex-start;
  padding: 8px 12px;
  border: 1px solid var(--bubble-border);
  border-radius: var(--bubble-radius);
  background: var(--bubble-in);
  box-shadow: 0 1px 1px rgba(8, 28, 54, 0.05);
}
.is-zalo .message-row--outgoing:not(.message-row--bare) .message-stack { background: var(--bubble-out); color: var(--bubble-out-text); }
.is-zalo .message-row:not(.message-row--system) .message-bubble { padding: 0; border: 0; border-radius: 0; background: none; }
.is-zalo .message-row:not(.message-row--system) .message-sender { margin: 0; font-size: 0.75rem; font-weight: 500; }
.is-zalo .message-row--end:not(.message-row--system) .message-meta,
.is-zalo .message-row--linked:not(.message-row--system) .message-meta { margin: 2px 0 0; }
.is-zalo .messages-thread-date span,
.is-zalo .message-row--system .message-bubble { padding: 3px 12px; border-radius: 999px; background: var(--thread-divider); color: var(--thread-divider-text); }

/* ---------- The message a piece of work came from ---------- */
.message-row--work-focused:focus-visible { outline: 2px solid var(--thread-accent); outline-offset: 2px; }
.message-row--work-focused .message-bubble,
.is-zalo .message-row--work-focused:not(.message-row--bare) .message-stack { outline: 2px solid var(--thread-accent); outline-offset: 2px; }
.is-zalo .message-row--work-focused:not(.message-row--bare) .message-bubble { outline: none; }

/* ---------- Waiting for the messages ---------- */
.chat-ghosts { display: flex; flex-direction: column; justify-content: flex-end; gap: 10px; min-block-size: 100%; }
.chat-ghost {
  inline-size: 46%;
  block-size: 38px;
  border: 1px solid var(--bubble-border);
  border-radius: var(--bubble-radius);
  background: var(--bubble-in);
}
.chat-ghost:nth-child(2) { inline-size: 58%; block-size: 56px; }
.chat-ghost:nth-child(3n) { align-self: flex-end; inline-size: 38%; background: var(--bubble-out); opacity: 0.55; }
.chat-ghost:nth-child(5) { inline-size: 32%; }

/* ---------- Picture on the whole screen ---------- */
.messages-lightbox { display: flex; flex-direction: column; align-items: flex-end; gap: 8px; padding: 8px; }
.messages-lightbox img { align-self: center; max-inline-size: 100%; max-block-size: 80dvh; border-radius: 12px; object-fit: contain; }

@media (prefers-reduced-motion: no-preference) {
  .message-row--late > * {
    animation: bubble-in 0.36s cubic-bezier(0.2, 0.8, 0.2, 1) backwards;
    animation-delay: calc((var(--late) - 1) * 26ms);
  }
  .message-row--late > .message-stack { transform-origin: 0 100%; }
  .message-row--late.message-row--outgoing > .message-stack { transform-origin: 100% 100%; }
  .chat-ghost { animation: ghost 1.1s ease-in-out infinite alternate; }
  .chat-ghost:nth-child(even) { animation-delay: 0.25s; }
  .message-sent { animation: sent-in 0.3s cubic-bezier(0.2, 0.9, 0.3, 1.4); }
  .message-row--typing { animation: bubble-in 0.25s cubic-bezier(0.2, 0.8, 0.2, 1) backwards; transform-origin: 0 100%; }
}
@keyframes bubble-in { from { opacity: 0; transform: scale(0.92); } }
@keyframes sent-in { from { opacity: 0; transform: scale(0.4); } }
@keyframes ghost { to { opacity: 0.35; } }
@media (prefers-reduced-motion: reduce) {
  .message-meta, .message-stack, .message-attachment-image { transition: none !important; }
}
</style>
