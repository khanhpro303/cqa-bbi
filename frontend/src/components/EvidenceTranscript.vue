<template>
  <div
    v-if="messages"
    class="evidence-chat"
    :class="[`evidence-chat--${platform}`, `evidence-chat--${tone}`]"
    role="log"
    :aria-label="heading || t('evidence_chat_title')"
  >
    <div class="evidence-chat__head">
      <img :src="platformLogo" alt="" width="14" height="14" />
      <span>{{ heading || t('evidence_chat_title') }}</span>
    </div>
    <template v-for="row in rows" :key="row.key">
      <div v-if="row.timeLabel" class="evidence-chat__time" :title="row.message.at">
        <span>{{ row.timeLabel }}</span>
      </div>
      <div v-if="row.message.role === 'system'" class="evidence-chat__system">{{ row.message.text }}</div>
      <div
        v-else
        class="evidence-chat__row"
        :class="[row.outgoing ? 'is-outgoing' : 'is-incoming', { 'is-group-start': row.groupStart, 'is-group-end': row.groupEnd }]"
      >
        <div class="evidence-chat__avatar">
          <template v-if="row.groupEnd">
            <ChannelAvatar
              v-if="row.outgoing && channelType"
              :channel-type="channelType"
              :channel-id="channelId"
              :avatar-url="channelAvatarUrl"
              :name="row.displayName"
              size="28"
              variant="badge"
              :title="row.displayName"
            />
            <IdentityAvatar v-else :name="row.displayName" :src="photoOf(row)" size="28" :title="row.displayName" />
          </template>
        </div>
        <div class="evidence-chat__stack">
          <div v-if="row.groupStart && row.displayName" class="evidence-chat__name">{{ row.displayName }}</div>
          <div class="evidence-chat__bubble" :class="{ 'evidence-chat__bubble--notice': row.message.notice }" :title="row.exactTime || undefined">
            <div v-if="row.message.text">{{ row.message.text }}</div>
            <div v-if="row.message.attachments?.length" class="evidence-chat__attachments">
              <template v-for="(attachment, index) in row.message.attachments" :key="index">
                <ChatTranscriptImage v-if="attachment.type === 'image' || attachment.type === 'photo' || attachment.type?.startsWith('image/')" :attachment="attachment" />
                <ChatAttachmentLink
                  v-else
                  :file-name="attachment.name || t('cm_attachment')"
                  :local-path="attachment.local_path"
                  :external-url="attachment.url"
                />
              </template>
            </div>
          </div>
        </div>
      </div>
    </template>
  </div>
  <blockquote v-else-if="evidence" class="evidence-chat-fallback" :class="`evidence-chat-fallback--${tone}`">{{ evidence }}</blockquote>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { channelLogoUrl } from '../utils/channel'
import ChannelAvatar from './channels/ChannelAvatar.vue'
import IdentityAvatar from './channels/IdentityAvatar.vue'
import ChatAttachmentLink from './ChatAttachmentLink.vue'
import ChatTranscriptImage from './chat-memory/ChatTranscriptImage.vue'
import {
  formatEvidenceTime,
  parseEvidenceTranscript,
  type EvidenceMessage,
} from '../utils/evidence-transcript'

const props = withDefaults(defineProps<{
  evidence?: string | null
  transcript?: readonly EvidenceMessage[]
  heading?: string
  channelType?: string
  channelId?: string
  channelAvatarUrl?: string | null
  channelName?: string
  customerName?: string
  /** Photos by the name of who wrote. */
  photos?: Readonly<Record<string, string>>
  /** The photo of the customer, where the chat has only one. */
  customerPhoto?: string
  tone?: 'error' | 'warning' | 'neutral'
}>(), {
  evidence: '',
  channelType: '',
  channelId: '',
  channelAvatarUrl: '',
  channelName: '',
  customerName: '',
  photos: () => ({}),
  customerPhoto: '',
  tone: 'neutral',
})

const { t } = useI18n()

const platform = computed(() => {
  if (props.channelType === 'zalo_oa' || props.channelType === 'zalo' || props.channelType === 'personal_zalo_import') return 'zalo'
  return 'messenger'
})

const platformLogo = computed(() => channelLogoUrl(props.channelType) || channelLogoUrl('facebook'))

const messages = computed(() => {
  if (props.transcript?.length) return props.transcript
  const parsed = parseEvidenceTranscript(props.evidence, { customerName: props.customerName, agentName: props.channelName })
  return parsed && parsed.length ? parsed : null
})

interface Row {
  key: string
  message: EvidenceMessage
  outgoing: boolean
  displayName: string
  timeLabel: string
  exactTime: string
  groupStart: boolean
  groupEnd: boolean
}

function displayNameOf(message: EvidenceMessage): string {
  if (message.name) return message.name
  if (message.role === 'agent') return props.channelName
  if (message.role === 'customer') return props.customerName
  return ''
}

const photoOf = ({ message, displayName }: Row): string =>
  message.avatarUrl || props.photos[displayName] || (message.role === 'customer' ? props.customerPhoto : '')

const BURST_GAP_MS = 10 * 60 * 1000

function startsNewBurst(previous: EvidenceMessage, message: EvidenceMessage, now: number): boolean {
  if (previous.atMs == null || message.atMs == null) return formatEvidenceTime(previous, now) !== formatEvidenceTime(message, now)
  const previousDay = formatEvidenceTime(previous, now).split(' ')[0]
  const day = formatEvidenceTime(message, now).split(' ')[0]
  return previousDay !== day || Math.abs(message.atMs - previous.atMs) >= BURST_GAP_MS
}

const rows = computed<Row[]>(() => {
  const list = messages.value || []
  const now = Date.now()
  let previous: EvidenceMessage | null = null
  const built = list.map((message, index): Row => {
    const label = message.at ? formatEvidenceTime(message, now) : ''
    // Like Messenger and Zalo, a time divider opens each burst of messages;
    // the exact time of every message stays in the bubble tooltip.
    const timeLabel = label && (!previous || startsNewBurst(previous, message, now)) ? label : ''
    if (label) previous = message
    return {
      key: `${index}-${message.at}`,
      message,
      outgoing: message.role === 'agent',
      displayName: displayNameOf(message),
      timeLabel,
      exactTime: label,
      groupStart: true,
      groupEnd: true,
    }
  })
  for (let index = 1; index < built.length; index += 1) {
    const previous = built[index - 1]
    const current = built[index]
    const sameSender = previous.message.role === current.message.role && previous.displayName === current.displayName
    if (sameSender && !current.timeLabel && current.message.role !== 'system') {
      previous.groupEnd = false
      current.groupStart = false
    }
  }
  return built
})
</script>

<style scoped>
.evidence-chat {
  --chat-bg: rgb(var(--v-theme-surface));
  --chat-in-bg: rgba(var(--v-theme-on-surface), 0.07);
  --chat-in-fg: rgb(var(--v-theme-on-surface));
  --chat-out-bg: #0084ff;
  --chat-out-fg: #fff;
  --chat-radius: 18px;
  --chat-tight: 4px;
  --chat-accent: rgba(var(--v-theme-on-surface), 0.12);
  display: flex;
  flex-direction: column;
  gap: 2px;
  padding: 8px 12px 12px;
  border: 1px solid rgba(var(--v-theme-on-surface), 0.08);
  border-left: 3px solid var(--chat-accent);
  border-radius: 12px;
  background: var(--chat-bg);
  font-size: 14px;
  line-height: 1.4;
}
.evidence-chat--warning { --chat-accent: rgb(var(--v-theme-warning)); }
.evidence-chat--error { --chat-accent: rgb(var(--v-theme-error)); }

.evidence-chat--zalo {
  --chat-bg: #e9eef5;
  --chat-in-bg: #fff;
  --chat-in-fg: #081c36;
  --chat-out-bg: #dbebff;
  --chat-out-fg: #081c36;
  --chat-radius: 10px;
  --chat-tight: 10px;
}
.v-theme--dark .evidence-chat--zalo {
  --chat-bg: rgba(var(--v-theme-on-surface), 0.06);
  --chat-in-bg: rgba(var(--v-theme-on-surface), 0.12);
  --chat-in-fg: rgb(var(--v-theme-on-surface));
}

.evidence-chat__head {
  display: flex;
  align-items: center;
  gap: 4px;
  margin-bottom: 2px;
  color: rgba(var(--v-theme-on-surface), 0.55);
  font-size: 11px;
  font-weight: 500;
  letter-spacing: 0.02em;
  text-transform: uppercase;
}

.evidence-chat__time {
  display: flex;
  justify-content: center;
  margin: 10px 0 6px;
  color: rgba(var(--v-theme-on-surface), 0.55);
  font-size: 11px;
  font-weight: 500;
}
.evidence-chat--zalo .evidence-chat__time span {
  padding: 2px 10px;
  border-radius: 999px;
  background: rgba(var(--v-theme-on-surface), 0.1);
  color: rgb(var(--v-theme-on-surface));
}

.evidence-chat__system {
  align-self: center;
  max-width: 85%;
  margin: 4px 0;
  color: rgba(var(--v-theme-on-surface), 0.6);
  font-size: 12px;
  font-style: italic;
  text-align: center;
  white-space: pre-wrap;
}

.evidence-chat__row {
  display: flex;
  align-items: flex-end;
  gap: 8px;
}
.evidence-chat__row.is-outgoing { flex-direction: row-reverse; }
.evidence-chat__row.is-group-start:not(:first-child) { margin-top: 6px; }

.evidence-chat__avatar {
  flex: 0 0 28px;
  width: 28px;
  min-height: 1px;
}

.evidence-chat__stack {
  display: flex;
  flex-direction: column;
  min-width: 0;
  max-width: min(78%, 520px);
}
.is-outgoing .evidence-chat__stack { align-items: flex-end; }
.is-incoming .evidence-chat__stack { align-items: flex-start; }

.evidence-chat__name {
  margin: 0 12px 2px;
  color: rgba(var(--v-theme-on-surface), 0.6);
  font-size: 11px;
  overflow-wrap: anywhere;
}

.evidence-chat__bubble {
  padding: 8px 12px;
  border-radius: var(--chat-radius);
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}
.is-incoming .evidence-chat__bubble { background: var(--chat-in-bg); color: var(--chat-in-fg); }
.is-outgoing .evidence-chat__bubble { background: var(--chat-out-bg); color: var(--chat-out-fg); }
.evidence-chat__bubble--notice { font-style: italic; }
.evidence-chat__attachments { display: grid; gap: 6px; justify-items: start; min-width: 0; }
.evidence-chat__attachments:not(:first-child) { margin-top: 6px; }
.evidence-chat__attachments :deep(.v-chip) { max-width: 100%; }
.evidence-chat__attachments :deep(.v-chip__content) { overflow: hidden; text-overflow: ellipsis; }

/* Messenger joins bubbles of one burst by tightening the inner corners. */
.is-incoming:not(.is-group-start) .evidence-chat__bubble { border-top-left-radius: var(--chat-tight); }
.is-incoming:not(.is-group-end) .evidence-chat__bubble { border-bottom-left-radius: var(--chat-tight); }
.is-outgoing:not(.is-group-start) .evidence-chat__bubble { border-top-right-radius: var(--chat-tight); }
.is-outgoing:not(.is-group-end) .evidence-chat__bubble { border-bottom-right-radius: var(--chat-tight); }
.evidence-chat__row:not(.is-group-start) { margin-top: 0; }

.evidence-chat--zalo .evidence-chat__bubble {
  border: 1px solid rgba(0, 0, 0, 0.06);
  box-shadow: 0 1px 1px rgba(0, 0, 0, 0.04);
}

.evidence-chat-fallback {
  margin: 0;
  padding: 8px 12px;
  border-left: 3px solid rgba(var(--v-theme-on-surface), 0.2);
  border-radius: 0 8px 8px 0;
  background: rgba(var(--v-theme-on-surface), 0.04);
  font-size: 13px;
  line-height: 1.6;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}
.evidence-chat-fallback--warning { border-left-color: rgb(var(--v-theme-warning)); background: rgba(var(--v-theme-warning), 0.08); }
.evidence-chat-fallback--error { border-left-color: rgb(var(--v-theme-error)); background: rgba(var(--v-theme-error), 0.06); }
</style>
