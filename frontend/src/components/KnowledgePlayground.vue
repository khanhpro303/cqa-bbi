<template>
  <v-card class="cqa-floating knowledge-playground" data-guide="knowledge-try">
    <v-tabs v-model="mode" color="primary" density="comfortable" grow class="playground-tabs" :aria-label="t('kb_playground_label')">
      <v-tab id="kb-chat-tab" value="chat" class="text-none" aria-controls="kb-chat-panel" prepend-icon="mdi-chat-outline">
        {{ t('kb_chat_tab') }}
      </v-tab>
      <v-tab id="kb-search-tab" value="search" class="text-none" aria-controls="kb-search-panel" prepend-icon="mdi-magnify">
        {{ t('kb_search_tab') }}
      </v-tab>
    </v-tabs>

    <section v-show="mode === 'chat'" id="kb-chat-panel" class="playground-panel" role="tabpanel" aria-labelledby="kb-chat-tab">
      <div class="playground-header">
        <div class="playground-title">
          <h2>{{ t('kb_chat_title') }}</h2>
          <v-btn
            class="text-none" size="small" variant="text" prepend-icon="mdi-plus" :disabled="!messages.length && !question && !chatError"
            @click="startNewChat"
          >{{ t('kb_chat_reset') }}</v-btn>
        </div>
        <p>{{ t('kb_chat_description') }}</p>
        <div class="playground-controls">
          <ChannelSelect
            v-if="previewChannelItems.length"
            :model-value="chatChannelID"
            :items="previewChannelItems"
            :label="t('kb_chat_channel')"
            density="compact" hide-details class="agent-select"
            data-testid="kb-chat-channel"
            @update:model-value="selectPreviewChannel"
          />
          <v-select v-model="chatAgent" :items="chatAgents" :label="t('kb_as_label')" density="compact" hide-details class="agent-select" />
        </div>
        <p v-if="previewChannelsLoading" role="status">{{ t('kb_chat_channels_loading') }}</p>
        <v-alert v-else-if="previewChannelsFailed" type="warning" variant="tonal" density="compact" role="status">
          {{ t('kb_chat_channels_fallback') }}
        </v-alert>
      </div>

      <div ref="transcript" class="transcript" :tabindex="messages.length ? 0 : undefined" :aria-label="t('kb_chat_transcript')" @scroll="trackChatScroll">
        <div v-if="!messages.length" class="chat-empty">
          <span class="chat-face" aria-hidden="true"><v-icon icon="mdi-robot-happy-outline" size="28" /></span>
          <p>{{ t('kb_chat_starter') }}</p>
          <button type="button" @click="useExample('kb_chat_example_warranty')">{{ t('kb_chat_example_warranty') }}<v-icon icon="mdi-arrow-top-left" size="16" aria-hidden="true" /></button>
          <button type="button" @click="useExample('kb_chat_example_returns')">{{ t('kb_chat_example_returns') }}<v-icon icon="mdi-arrow-top-left" size="16" aria-hidden="true" /></button>
        </div>
        <div class="chat-log" role="log" :aria-label="t('kb_chat_transcript')">
          <div v-for="(message, index) in messages" :key="index" class="message" :class="{ 'message-user': message.role === 'user' }">
            <span class="message-label">{{ t(message.role === 'user' ? 'kb_chat_you' : 'kb_chat_bot') }}</span>
            <div class="message-text">{{ message.text }}</div>
            <figure v-for="image in message.images" :key="image.id" class="message-image">
              <KnowledgeImagePreview :base="base" :image="image" :alt="image.caption ? '' : t('kb_images_chat_alt')" @load="followChatImage" />
              <figcaption v-if="image.caption">{{ image.caption }}</figcaption>
            </figure>
          </div>
          <div v-if="chatRequest" class="message">
            <span class="message-label">{{ t('kb_chat_bot') }}</span>
            <div class="message-text message-waiting">
              <span class="typing" aria-hidden="true"><i /><i /><i /></span>
              {{ t('kb_chat_waiting') }}
            </div>
          </div>
        </div>
      </div>
      <v-alert v-if="chatError" type="error" variant="tonal" density="compact" class="ma-3 mb-0" role="alert">
        {{ t(chatError) }}
      </v-alert>
      <form class="playground-form" @submit.prevent="sendQuestion">
        <v-text-field
          ref="chatInput" v-model="question" :placeholder="t('kb_chat_input')" :aria-label="t('kb_chat_input')" density="compact" hide-details single-line
          maxlength="2000" :readonly="!!chatRequest"
        />
        <v-btn type="submit" color="primary" variant="flat" icon="mdi-send" size="40" rounded="lg" :title="t('kb_chat_send')" :aria-label="t('kb_chat_send')"
          :disabled="!question.trim() || !!chatRequest || previewChannelsLoading" />
      </form>
    </section>

    <section v-show="mode === 'search'" id="kb-search-panel" class="playground-panel" role="tabpanel" aria-labelledby="kb-search-tab">
      <div class="playground-header">
        <h2>{{ t('kb_search_title') }}</h2>
        <p>{{ t('kb_search_description') }}</p>
        <div class="playground-controls">
          <v-select v-model="searchAgent" :items="agents" :label="t('kb_as_label')" density="compact" hide-details class="agent-select" />
        </div>
        <v-select
          v-if="knownTags.length"
          v-model="searchTags"
          :items="knownTags"
          :label="t('kb_search_tags')"
          :hint="t('kb_search_tags_hint')"
          persistent-hint
          multiple
          chips
          closable-chips
          clearable
          density="compact"
          prepend-inner-icon="mdi-tag-outline"
          data-testid="kb-search-tags"
        />
      </div>
      <form class="playground-form" @submit.prevent="runSearch">
        <v-text-field v-model="searchQuery" :placeholder="t('kb_search_input')" :aria-label="t('kb_search_input')" density="compact" hide-details single-line maxlength="2000" />
        <v-btn type="submit" color="primary" variant="flat" icon="mdi-magnify" size="40" rounded="lg" :title="t('kb_search_button')" :aria-label="t('kb_search_button')"
          :disabled="!searchQuery.trim() || !!searchRequest" />
      </form>
      <div v-if="searchRequest || hits || searchError" class="search-results">
        <p v-if="searchRequest" role="status" class="search-state">{{ t('kb_search_waiting') }}</p>
        <v-alert v-else-if="searchError" type="error" variant="tonal" density="compact" role="alert">{{ t('kb_search_error') }}</v-alert>
        <template v-else-if="hits">
          <p role="status" class="search-state">
            {{ hits.length ? t('kb_search_count', { count: hits.length }) : t('kb_search_no_hits') }}
          </p>
          <details v-for="(hit, index) in hits" :key="index" class="search-hit">
            <summary>
              <div class="hit-heading">
                <strong>{{ hit.title }}</strong>
                <span v-if="imageCounts[hit.document_id]" class="hit-image-count">
                  <v-icon icon="mdi-image-outline" size="14" aria-hidden="true" />
                  {{ t('kb_images_count', { count: imageCounts[hit.document_id] }) }}
                </span>
                <span class="hit-score">{{ t('kb_score') }} {{ hit.score.toFixed(3) }}</span>
                <v-icon icon="mdi-chevron-down" size="18" class="hit-chevron" aria-hidden="true" />
              </div>
              <div class="hit-excerpt hit-preview" aria-hidden="true">{{ hit.content }}</div>
            </summary>
            <p class="hit-excerpt hit-full">{{ hit.content }}</p>
          </details>
        </template>
      </div>
    </section>
  </v-card>
</template>

<script setup lang="ts">
import { channelTypeLabel } from '../utils/channel'
import { isAxiosError } from 'axios'
import { computed, onBeforeUnmount, ref, shallowRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../api'
import type { KnowledgeImage } from '../api/knowledgeImages'
import KnowledgeImagePreview from './KnowledgeImagePreview.vue'
import ChannelSelect from './channels/ChannelSelect.vue'

type Agent = 'public' | 'private'
type PreviewChannel = { id: string; name: string; channel_type?: string }
type Hit = { document_id: string; title: string; content: string; score: number }
type Message = { role: 'user' | 'bot'; text: string; images?: KnowledgeImage[] }

const props = withDefaults(defineProps<{ base: string; isAdmin: boolean; knownTags?: string[] }>(), { knownTags: () => [] })
const { t } = useI18n()
const mode = ref<'chat' | 'search'>('chat')
const agents = computed(() => [
  { title: t('kb_as_customer'), value: 'public' },
  { title: t('kb_as_staff'), value: 'private' },
])
const chatAgents = computed(() => props.isAdmin ? agents.value : agents.value.slice(0, 1))

const chatAgent = ref<Agent>('public')
const chatChannelID = ref('')
const previewChannels = ref<PreviewChannel[]>([])
const previewChannelsLoading = ref(false)
const previewChannelsFailed = ref(false)
const previewChannelItems = computed(() => {
  const items = previewChannels.value.map(({ id, name, channel_type }) => ({ title: channel_type ? name + ' · ' + channelTypeLabel(channel_type, t) : name, value: id, channel_type: channel_type || '' }))
  if (items.length > 1) items.unshift({ title: t('kb_chat_channel_default'), value: '', channel_type: '' })
  return items
})
const question = ref('')
const messages = ref<Message[]>([])
const sessionID = ref('')
const chatError = ref('')
const chatRequest = shallowRef<AbortController>()
const transcript = ref<HTMLElement>()
const chatInput = ref<{ focus: () => void }>()
let followTranscript = true

function useExample(key: string) {
  question.value = t(key)
  chatInput.value?.focus()
}

function resetChat() {
  chatRequest.value?.abort()
  chatRequest.value = undefined
  question.value = ''
  messages.value = []
  sessionID.value = ''
  chatError.value = ''
}

function startNewChat() {
  resetChat()
  chatInput.value?.focus()
}

function selectPreviewChannel(id: string) {
  if (id === chatChannelID.value) return
  chatChannelID.value = id
  resetChat()
}

async function loadPreviewChannels(base: string, signal: AbortSignal) {
  try {
    const { data } = await api.get<PreviewChannel[]>(`${base}/chat-preview/channels`, { signal, timeout: 7000 })
    if (signal.aborted) return
    if (!Array.isArray(data)) {
      previewChannelsFailed.value = true
      return
    }
    previewChannels.value = data
    chatChannelID.value = data.length === 1 ? data[0]!.id : ''
  } catch {
    if (!signal.aborted) previewChannelsFailed.value = true
  } finally {
    if (!signal.aborted) previewChannelsLoading.value = false
  }
}

watch(chatAgent, resetChat, { flush: 'sync' })
watch([() => messages.value.length, chatRequest, mode], () => {
  followTranscript = true
  followChatImage()
}, { flush: 'post' })

function trackChatScroll() {
  const log = transcript.value
  if (log) followTranscript = log.scrollHeight - log.clientHeight - log.scrollTop <= 16
}

function followChatImage() {
  if (followTranscript && mode.value === 'chat' && transcript.value) transcript.value.scrollTop = transcript.value.scrollHeight
}

async function sendQuestion() {
  const text = question.value.trim()
  if (!text || chatRequest.value || previewChannelsLoading.value) return
  chatInput.value?.focus()
  const request = new AbortController()
  chatRequest.value = request
  chatError.value = ''
  question.value = ''
  messages.value.push({ role: 'user', text })
  try {
    const { data } = await api.post<{ answer: string; session_id: string; images?: KnowledgeImage[] }>(`${props.base}/chat-preview`, {
      question: text,
      agent_type: chatAgent.value,
      ...(chatChannelID.value && { channel_id: chatChannelID.value }),
      ...(sessionID.value && { session_id: sessionID.value }),
    }, { signal: request.signal })
    if (chatRequest.value !== request) return
    sessionID.value = data.session_id
    messages.value.push({ role: 'bot', text: data.answer, images: data.images })
  } catch (error) {
    if (chatRequest.value !== request) return
    messages.value.pop()
    question.value = text
    const response = isAxiosError(error) ? error.response : undefined
    if (response?.status === 429) chatError.value = 'kb_chat_rate_limited'
    else if (response?.data?.error === 'preview_flow_not_configured') chatError.value = 'kb_chat_unconfigured'
    else if (response?.data?.error === 'preview_agent_unavailable') chatError.value = 'kb_chat_agent_unavailable'
    else if (response?.data?.error === 'preview_channel_unavailable') chatError.value = 'kb_chat_channel_unavailable'
    else chatError.value = 'kb_chat_error'
  } finally {
    if (chatRequest.value === request) chatRequest.value = undefined
  }
}

const searchAgent = ref<Agent>('public')
// Preview what a specialist agent with these knowledge tags finds.
const searchTags = ref<string[]>([])
const searchQuery = ref('')
const hits = ref<Hit[] | null>(null)
const imageCounts = ref<Record<string, number>>({})
const searchRequest = shallowRef<AbortController>()
const searchError = ref(false)

function clearSearch() {
  searchRequest.value?.abort()
  searchRequest.value = undefined
  hits.value = null
  imageCounts.value = {}
  searchError.value = false
}

watch(searchAgent, clearSearch, { flush: 'sync' })
watch(searchTags, clearSearch, { flush: 'sync' })
watch(() => props.base, (base, _, onCleanup) => {
  resetChat()
  clearSearch()
  chatAgent.value = 'public'
  chatChannelID.value = ''
  previewChannels.value = []
  previewChannelsFailed.value = false
  searchAgent.value = 'public'
  searchTags.value = []
  searchQuery.value = ''
  mode.value = 'chat'
  const request = new AbortController()
  onCleanup(() => request.abort())
  previewChannelsLoading.value = true
  void loadPreviewChannels(base, request.signal)
}, { flush: 'sync', immediate: true })
watch(() => props.isAdmin, (isAdmin) => {
  if (!isAdmin) chatAgent.value = 'public'
}, { flush: 'sync' })
onBeforeUnmount(() => {
  chatRequest.value?.abort()
  searchRequest.value?.abort()
})

defineExpose({ openChat: () => { mode.value = 'chat' } })

async function runSearch() {
  const query = searchQuery.value.trim()
  if (!query || searchRequest.value) return
  const request = new AbortController()
  searchRequest.value = request
  searchError.value = false
  hits.value = null
  try {
    const { data } = await api.post<{ hits: Hit[]; images?: KnowledgeImage[] }>(`${props.base}/search`, {
      query,
      agent_type: searchAgent.value,
      ...(searchTags.value.length ? { tags: searchTags.value } : {}),
    }, { signal: request.signal })
    if (searchRequest.value !== request) return
    hits.value = data.hits || []
    const counts: Record<string, number> = {}
    for (const image of data.images ?? []) counts[image.document_id] = (counts[image.document_id] ?? 0) + 1
    imageCounts.value = counts
  } catch {
    if (searchRequest.value === request) searchError.value = true
  } finally {
    if (searchRequest.value === request) searchRequest.value = undefined
  }
}
</script>

<style scoped>
/* The parent may give the card a height: the panel fills it and its middle scrolls. */
.knowledge-playground { display: flex; flex-direction: column; margin-bottom: 0; container: playground / inline-size; }
.playground-tabs { flex: none; border-bottom: 1px solid var(--cqa-line); }
.playground-panel { display: flex; flex: 1; flex-direction: column; min-height: 0; }
.playground-header { display: grid; flex: none; gap: 4px; padding: 14px 16px; }
.playground-header h2 { margin: 0; font-size: 1rem; font-weight: 650; line-height: 1.4; }
.playground-header p { margin: 0; color: var(--cqa-muted); font-size: .8125rem; line-height: 1.5; }
.playground-title { display: flex; align-items: center; justify-content: space-between; gap: 8px; }
.playground-title .v-btn { flex: none; margin-inline-end: -8px; }
.playground-controls { display: grid; grid-template-columns: repeat(auto-fit, minmax(200px, 1fr)); gap: 10px; margin-top: 12px; }
.playground-controls + * { margin-top: 10px; }
.playground-header :deep(.v-field) { border-radius: 10px; font-size: .875rem; }
.agent-select { min-width: 0; }
.agent-select :deep(.v-field__input) { flex-wrap: nowrap; }
.agent-select :deep(.v-select__selection-text) { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }

.transcript {
  display: flex; flex: 1 1 auto; flex-direction: column; min-height: 220px; max-height: min(28rem, 55vh); overflow-y: auto; padding: 16px;
  border-block: 1px solid var(--cqa-line); background: var(--cqa-tint);
}
.transcript:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: -2px; }
.chat-empty { display: grid; justify-items: center; gap: 8px; width: min(100%, 320px); margin: auto; text-align: center; }
.chat-empty p { margin: 2px 0 6px; color: var(--cqa-muted); font-size: .875rem; }
.chat-face { display: grid; place-items: center; width: 56px; height: 56px; border-radius: 18px; background: rgba(var(--v-theme-primary), .1); color: rgb(var(--v-theme-primary)); }
.chat-empty button {
  display: flex; align-items: center; justify-content: space-between; gap: 10px; width: 100%; min-height: 42px; padding: 8px 14px; cursor: pointer;
  border: 1px solid var(--cqa-line); border-radius: var(--cqa-radius-inner); background: rgb(var(--v-theme-surface)); color: inherit; font: inherit; font-size: .875rem; text-align: start;
  transition: border-color .15s ease, transform .15s ease;
}
.chat-empty button .v-icon { color: var(--cqa-muted); }
.chat-empty button:hover { border-color: rgba(var(--v-theme-primary), .5); transform: translateY(-1px); }
.chat-empty button:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: 2px; }
.chat-log { display: flex; flex-direction: column; gap: 14px; }
.chat-log:empty { display: none; }
.message { align-self: flex-start; max-width: min(44rem, 88%); animation: message-in .28s cubic-bezier(.2, .8, .2, 1); }
.message-user { align-self: flex-end; }
@keyframes message-in { from { opacity: 0; transform: translateY(8px); } }
.message-label { display: block; margin: 0 6px 3px; color: var(--cqa-muted); font-size: .75rem; font-weight: 600; }
.message-user .message-label { text-align: end; }
.message-text {
  padding: 9px 13px; border: 1px solid var(--cqa-line); border-radius: 4px 16px 16px 16px; background: rgb(var(--v-theme-surface));
  font-size: .9375rem; line-height: 1.55; white-space: pre-wrap; overflow-wrap: anywhere;
}
.message-user .message-text { border-color: transparent; border-radius: 16px 4px 16px 16px; background: rgba(var(--v-theme-primary), .12); }
.message-waiting { display: flex; align-items: center; gap: 10px; color: var(--cqa-muted); }
.typing { display: inline-flex; gap: 4px; }
.typing i { width: 6px; height: 6px; border-radius: 50%; background: rgb(var(--v-theme-primary)); animation: typing 1.2s ease-in-out infinite; }
.typing i:nth-child(2) { animation-delay: .15s; }
.typing i:nth-child(3) { animation-delay: .3s; }
@keyframes typing { 0%, 60%, 100% { opacity: .35; transform: none; } 30% { opacity: 1; transform: translateY(-3px); } }
.message-image { margin: 8px 0 0; overflow-wrap: anywhere; }
.message-image figcaption { margin-top: 4px; color: var(--cqa-muted); font-size: .75rem; }

.playground-form { display: flex; flex: none; align-items: center; gap: 8px; padding: 12px; }
.playground-form :deep(.v-field) { border-radius: 12px; }
.playground-header + .playground-form { padding: 0 16px 14px; }

.search-results { display: grid; align-content: start; gap: 8px; min-height: 0; padding: 14px 16px 16px; overflow-y: auto; border-top: 1px solid var(--cqa-line); background: var(--cqa-tint); }
.search-state { margin: 0; color: var(--cqa-muted); font-size: .8125rem; }
.search-hit { border: 1px solid var(--cqa-line); border-radius: var(--cqa-radius-inner); background: rgb(var(--v-theme-surface)); }
.search-hit summary { padding: 11px 14px; border-radius: inherit; cursor: pointer; list-style: none; }
.search-hit summary::-webkit-details-marker { display: none; }
.search-hit summary:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: 2px; }
.hit-heading { display: flex; flex-wrap: wrap; align-items: center; gap: 3px 8px; font-size: .875rem; }
.hit-heading strong { flex: 1 1 140px; font-weight: 650; overflow-wrap: anywhere; }
.hit-heading span { color: var(--cqa-muted); font-size: .75rem; font-variant-numeric: tabular-nums; white-space: nowrap; }
.hit-image-count { display: inline-flex; align-items: center; gap: 3px; }
.hit-chevron { transition: transform .2s ease; }
.search-hit[open] .hit-chevron { transform: rotate(180deg); }
.hit-excerpt { margin-top: 4px; font-size: .875rem; line-height: 1.55; white-space: pre-wrap; overflow-wrap: anywhere; }
.hit-preview { display: -webkit-box; overflow: hidden; color: var(--cqa-muted); -webkit-box-orient: vertical; -webkit-line-clamp: 2; }
.search-hit[open] .hit-preview { display: none; }
.hit-full { margin: 0; padding: 0 14px 12px; }
@media (prefers-reduced-motion: reduce) { .message, .typing i { animation: none; } .hit-chevron, .chat-empty button { transition: none; } }
</style>
