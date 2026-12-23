<template>
  <v-card variant="outlined" class="knowledge-playground mb-5" data-guide="knowledge-try">
    <v-tabs v-model="mode" color="primary" density="compact" class="playground-tabs" :aria-label="t('kb_playground_label')">
      <v-tab id="kb-chat-tab" value="chat" aria-controls="kb-chat-panel" prepend-icon="mdi-chat-outline">
        {{ t('kb_chat_tab') }}
      </v-tab>
      <v-tab id="kb-search-tab" value="search" aria-controls="kb-search-panel" prepend-icon="mdi-magnify">
        {{ t('kb_search_tab') }}
      </v-tab>
    </v-tabs>

    <section v-show="mode === 'chat'" id="kb-chat-panel" role="tabpanel" aria-labelledby="kb-chat-tab">
      <div class="playground-header">
        <div>
          <h2>{{ t('kb_chat_title') }}</h2>
          <p>{{ t('kb_chat_description') }}</p>
        </div>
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
          <v-btn
            variant="text" prepend-icon="mdi-plus" :disabled="!messages.length && !question && !chatError"
            @click="startNewChat"
          >{{ t('kb_chat_reset') }}</v-btn>
        </div>
      </div>

      <p v-if="previewChannelsLoading" class="text-caption text-medium-emphasis mx-4 mb-3" role="status">
        {{ t('kb_chat_channels_loading') }}
      </p>
      <v-alert v-else-if="previewChannelsFailed" type="warning" variant="tonal" density="compact" class="mx-4 mb-3" role="status">
        {{ t('kb_chat_channels_fallback') }}
      </v-alert>
      <div ref="transcript" class="transcript" :tabindex="messages.length ? 0 : undefined" :aria-label="t('kb_chat_transcript')" @scroll="trackChatScroll">
        <div v-if="!messages.length" class="chat-empty">
          <v-icon icon="mdi-message-processing-outline" size="22" aria-hidden="true" />
          <p>{{ t('kb_chat_starter') }}</p>
          <div class="d-flex justify-center flex-wrap ga-2">
            <v-btn variant="outlined" size="small" rounded="pill" @click="useExample('kb_chat_example_warranty')">
              {{ t('kb_chat_example_warranty') }}
            </v-btn>
            <v-btn variant="outlined" size="small" rounded="pill" @click="useExample('kb_chat_example_returns')">
              {{ t('kb_chat_example_returns') }}
            </v-btn>
          </div>
        </div>
        <div class="chat-log" role="log" :aria-label="t('kb_chat_transcript')">
          <div v-for="(message, index) in messages" :key="index" class="message" :class="{ 'message-user': message.role === 'user' }">
            <span class="message-label">{{ t(message.role === 'user' ? 'kb_chat_you' : 'kb_chat_bot') }}</span>
            <div class="message-text">{{ message.text }}</div>
            <figure v-for="image in message.images" :key="image.id" class="message-image">
              <KnowledgeImagePreview :base="base" :image="image" :alt="image.caption ? '' : t('kb_images_chat_alt')" @load="followChatImage" />
              <figcaption v-if="image.caption" class="text-caption text-medium-emphasis">{{ image.caption }}</figcaption>
            </figure>
          </div>
          <div v-if="chatRequest" class="message">
            <span class="message-label">{{ t('kb_chat_bot') }}</span>
            <div class="message-text d-flex align-center ga-2">
              <v-progress-circular indeterminate size="15" width="2" color="primary" aria-hidden="true" />
              {{ t('kb_chat_waiting') }}
            </div>
          </div>
        </div>
      </div>
      <v-alert v-if="chatError" type="error" variant="tonal" density="compact" class="mx-4 mt-3" role="alert">
        {{ t(chatError) }}
      </v-alert>
      <form class="playground-form" @submit.prevent="sendQuestion">
        <v-text-field
          ref="chatInput" v-model="question" :label="t('kb_chat_input')" density="compact" hide-details
          maxlength="2000" :readonly="!!chatRequest"
        />
        <v-btn type="submit" color="primary" variant="flat" prepend-icon="mdi-send-outline" :disabled="!question.trim() || !!chatRequest || previewChannelsLoading">
          {{ t('kb_chat_send') }}
        </v-btn>
      </form>
    </section>

    <section v-show="mode === 'search'" id="kb-search-panel" role="tabpanel" aria-labelledby="kb-search-tab">
      <div class="playground-header">
        <div>
          <h2>{{ t('kb_search_title') }}</h2>
          <p>{{ t('kb_search_description') }}</p>
        </div>
        <v-select v-model="searchAgent" :items="agents" :label="t('kb_as_label')" density="compact" hide-details class="agent-select" />
      </div>
      <div v-if="knownTags.length" class="playground-form pb-0">
        <v-select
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
      <form class="playground-form search-form" @submit.prevent="runSearch">
        <v-text-field v-model="searchQuery" :label="t('kb_search_input')" density="compact" hide-details maxlength="2000" />
        <v-btn type="submit" color="primary" variant="flat" prepend-icon="mdi-magnify" :disabled="!searchQuery.trim() || !!searchRequest">
          {{ t('kb_search_button') }}
        </v-btn>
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
                <span>{{ t('kb_score') }} {{ hit.score.toFixed(3) }}</span>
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
.knowledge-playground {
  border-color: rgba(var(--v-border-color), var(--v-border-opacity));
}
.playground-tabs {
  padding-inline: 0.5rem;
  border-bottom: 1px solid rgba(var(--v-border-color), var(--v-border-opacity));
}
.playground-header {
  display: flex;
  justify-content: space-between;
  align-items: center;
  flex-wrap: wrap;
  gap: 0.85rem 1.5rem;
  padding: 1rem;
}
.playground-header h2 {
  font-size: 1rem;
  font-weight: 650;
}
.playground-header p, .chat-empty p {
  opacity: 0.8;
  font-size: 0.875rem;
}
.playground-controls {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 0.5rem;
}
.agent-select {
  flex: 0 0 12.5rem;
  min-width: 12.5rem;
}
.transcript {
  display: flex;
  flex-direction: column;
  gap: 1rem;
  min-height: 10rem;
  max-height: min(24rem, 50vh);
  overflow-y: auto;
  margin-inline: 1rem;
  padding: 1rem;
  border: 1px solid rgba(var(--v-border-color), var(--v-border-opacity));
  border-radius: 0.65rem;
  background: rgba(var(--v-theme-on-surface), 0.035);
}
.chat-empty {
  margin: auto;
  text-align: center;
}
.transcript:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: 2px; }
.chat-log { display: flex; flex-direction: column; gap: 1rem; }
.chat-log:empty { display: none; }
.chat-empty p { margin: 0.35rem 0 0.75rem; }
.chat-empty .v-btn { text-transform: none; letter-spacing: normal; }
.message {
  align-self: flex-start;
  max-width: min(48rem, 88%);
}
.message-user { align-self: flex-end; }
.message-label {
  display: block;
  margin: 0 0.35rem 0.25rem;
  font-size: 0.75rem;
  font-weight: 600;
}
.message-user .message-label { text-align: end; }
.message-text {
  padding: 0.65rem 0.85rem;
  border-radius: 0.75rem;
  border: 1px solid rgba(var(--v-border-color), var(--v-border-opacity));
  background: rgb(var(--v-theme-surface));
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  line-height: 1.6;
}
.message-user .message-text { background: rgba(var(--v-theme-primary), 0.09); }
.message-image { margin: 0.5rem 0 0; overflow-wrap: anywhere; }
.message-image figcaption { margin-top: 0.25rem; }
.playground-form {
  display: flex;
  align-items: center;
  gap: 0.6rem;
  padding: 1rem;
}
.search-form { padding-top: 0; }
.search-results {
  display: grid;
  gap: 0.5rem;
  padding: 0 1rem 1rem;
}
.search-state { font-size: 0.875rem; }
.search-hit {
  border: 1px solid rgba(var(--v-border-color), var(--v-border-opacity));
  border-radius: 0.5rem;
}
.search-hit summary {
  padding: 0.65rem 0.85rem;
  cursor: pointer;
  list-style: none;
}
.search-hit summary::-webkit-details-marker { display: none; }
.search-hit summary:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: 2px; }
.hit-heading {
  display: flex;
  align-items: center;
  gap: 0.45rem;
  font-size: 0.875rem;
}
.hit-heading strong { flex: 1; overflow-wrap: anywhere; }
.hit-heading span { color: rgba(var(--v-theme-on-surface), 0.75); white-space: nowrap; font-size: 0.75rem; }
.hit-image-count { display: inline-flex; align-items: center; gap: 0.2rem; }
.search-hit[open] .hit-chevron { transform: rotate(180deg); }
.hit-excerpt { margin-top: 0.25rem; white-space: pre-wrap; overflow-wrap: anywhere; font-size: 0.875rem; line-height: 1.55; }
.hit-preview { display: -webkit-box; -webkit-box-orient: vertical; -webkit-line-clamp: 2; overflow: hidden; }
.search-hit[open] .hit-preview { display: none; }
.hit-full { margin: 0; padding: 0 0.85rem 0.75rem; }
@media (max-width: 600px) {
  .playground-controls { width: 100%; }
  .playground-controls .agent-select { flex: 1; min-width: 0; }
  .playground-controls .v-btn { padding-inline: 0.55rem; }
}
</style>
