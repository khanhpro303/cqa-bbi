<!-- Asking the chatbot as a customer (or a member of staff) would, with the documents it may read on a channel. -->
<template>
  <div class="knowledge-test">
    <details class="test-config">
      <summary><v-icon size="18" aria-hidden="true">mdi-tune-variant</v-icon><span>{{ summary }}</span><v-icon size="18" class="test-config__fold" aria-hidden="true">mdi-chevron-down</v-icon></summary>
      <div class="test-config__body">
        <div v-if="channelItems.length" class="test-config__named">
          <ChannelAvatar channel-type="zalo_oa" size="24" aria-hidden="true" />
          <ChannelSelect
            :model-value="channelId" :items="channelItems" :label="t('kb_chat_channel')" density="compact" variant="outlined" hide-details
            data-testid="kb-chat-channel" @update:model-value="selectChannel"
          />
        </div>
        <v-select v-model="role" :items="roles" :label="t('kb_as_label')" density="compact" variant="outlined" hide-details data-testid="kb-chat-role" />
        <p>{{ t('kb_chat_description') }}</p>
      </div>
    </details>
    <p v-if="channelsLoading" class="test-note" role="status">{{ t('kb_chat_channels_loading') }}</p>
    <v-alert v-else-if="channelsFailed && !channelId" type="warning" variant="tonal" density="compact" role="status" class="ma-3 mb-0">{{ t('kb_chat_channels_fallback') }}</v-alert>

    <TestPhone
      ref="phone" v-model="question" testid="kb-chat" :platform="skin" :title="channel?.name || t('kb_chat_bot')" :channel="channel" :subtitle="t('tc_online')" :lines="lines"
      :typing="!!request" :busy="!!request || channelsLoading" :error="error && t(error)"
      :placeholder="t(skin === 'messenger' ? 'tc_write_messenger' : 'tc_write_zalo', { name: channel?.name || t('kb_chat_bot') })" @send="send"
    >
      <template #head>
        <v-btn icon="mdi-restart" variant="text" size="small" :disabled="!lines.length && !question && !error" :aria-label="t('kb_chat_reset')" :title="t('kb_chat_reset')" data-testid="kb-chat-reset" @click="startNew" />
      </template>
      <template #empty>
        <p class="test-start">{{ t('kb_chat_starter') }}</p>
        <button v-for="key in EXAMPLES" :key="key" type="button" class="test-example" @click="useExample(key)">{{ t(key) }}</button>
      </template>
      <template #extra="{ line }">
        <figure v-for="image in line?.images" :key="image.id" class="test-image">
          <KnowledgeImagePreview :base="base" :image="image" :alt="image.caption ? '' : t('kb_images_chat_alt')" />
          <figcaption v-if="image.caption">{{ image.caption }}</figcaption>
        </figure>
      </template>
    </TestPhone>
  </div>
</template>

<script setup lang="ts">
import { isAxiosError } from 'axios'
import { computed, onBeforeUnmount, ref, shallowRef, useTemplateRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../../api'
import type { KnowledgeImage } from '../../api/knowledgeImages'
import { useTestChatStore, type TestSkin } from '../../stores/testChat'
import { channelTypeLabel } from '../../utils/channel'
import ChannelAvatar from '../channels/ChannelAvatar.vue'
import ChannelSelect from '../channels/ChannelSelect.vue'
import KnowledgeImagePreview from '../KnowledgeImagePreview.vue'
import TestPhone from './TestPhone.vue'
import { testLine, type TestLine } from './types'

type Role = 'public' | 'private'
type PreviewChannel = { id: string; name: string; channel_type?: string }
const EXAMPLES = ['kb_chat_example_warranty', 'kb_chat_example_returns']

const props = defineProps<{ tenantId: string; skin: TestSkin }>()
const { t } = useI18n()
const store = useTestChatStore()
const base = `/tenants/${props.tenantId}/knowledge`

// ---------- Who asks, and where ----------
const role = ref<Role>('public')
/** Only owners and admins may ask as staff. */
const roles = computed(() => [
  { title: t('kb_as_customer'), value: 'public' },
  ...(store.isManager ? [{ title: t('kb_as_staff'), value: 'private' }] : []),
])
watch(() => store.isManager, manager => { if (!manager) role.value = 'public' }, { flush: 'sync' })

const channelId = ref('')
const channels = ref<PreviewChannel[]>([])
const channelsLoading = ref(false)
const channelsFailed = ref(false)
const channel = computed(() => channels.value.find(({ id }) => id === channelId.value))
const channelItems = computed(() => {
  const items = channels.value.map(({ id, name, channel_type }) => ({ title: channel_type ? name + ' · ' + channelTypeLabel(channel_type, t) : name, value: id, channel_type: channel_type || '' }))
  if (items.length > 1) items.unshift({ title: t('kb_chat_channel_default'), value: '', channel_type: '' })
  return items
})
const summary = computed(() => [channel.value?.name || t('kb_chat_channel_default'), roles.value.find(({ value }) => value === role.value)?.title].filter(Boolean).join(' · '))

let channelsRequest: AbortController | undefined
async function loadChannels() {
  channelsRequest?.abort()
  const request = channelsRequest = new AbortController()
  channelsLoading.value = true
  channelsFailed.value = false
  try {
    const { data } = await api.get<PreviewChannel[]>(`${base}/chat-preview/channels`, { signal: request.signal, timeout: 7000 })
    if (request.signal.aborted) return
    if (!Array.isArray(data)) {
      channelsFailed.value = true
      return
    }
    channels.value = data
    // The chat goes on in its channel for as long as that one is there.
    if (!channel.value) selectChannel(data.length === 1 ? data[0]!.id : '')
  } catch {
    if (!request.signal.aborted) channelsFailed.value = true
  } finally {
    if (!request.signal.aborted) channelsLoading.value = false
  }
}
watch(() => store.asked, loadChannels, { immediate: true })

// ---------- The chat ----------
const phone = useTemplateRef('phone')
const question = ref('')
const lines = ref<TestLine[]>([])
const sessionId = ref('')
const error = ref('')
const request = shallowRef<AbortController>()

function reset() {
  request.value?.abort()
  request.value = undefined
  question.value = ''
  lines.value = []
  sessionId.value = ''
  error.value = ''
}
watch(role, reset, { flush: 'sync' })
function selectChannel(id: string) {
  if (id === channelId.value) return
  channelId.value = id
  reset()
}
function startNew() {
  reset()
  phone.value?.focus?.()
}
function useExample(key: string) {
  question.value = t(key)
  phone.value?.focus?.()
}

async function send() {
  const text = question.value.trim()
  if (!text || request.value || channelsLoading.value) return
  const asking = new AbortController()
  request.value = asking
  error.value = ''
  question.value = ''
  lines.value.push(testLine('me', text))
  try {
    const { data } = await api.post<{ answer: string; session_id: string; images?: KnowledgeImage[] }>(`${base}/chat-preview`, {
      question: text,
      agent_type: role.value,
      ...(channelId.value && { channel_id: channelId.value }),
      ...(sessionId.value && { session_id: sessionId.value }),
    }, { signal: asking.signal })
    if (request.value !== asking) return
    sessionId.value = data.session_id
    lines.value.push(testLine('bot', data.answer, { images: data.images }))
  } catch (problem) {
    if (request.value !== asking) return
    lines.value.pop()
    // Something new may have been written meanwhile: it stays, after the question that failed.
    question.value = [text, question.value].filter(Boolean).join('\n')
    const response = isAxiosError(problem) ? problem.response : undefined
    if (response?.status === 429) error.value = 'kb_chat_rate_limited'
    else if (response?.data?.error === 'preview_flow_not_configured') error.value = 'kb_chat_unconfigured'
    else if (response?.data?.error === 'preview_agent_unavailable') error.value = 'kb_chat_agent_unavailable'
    else if (response?.data?.error === 'preview_channel_unavailable') error.value = 'kb_chat_channel_unavailable'
    else error.value = 'kb_chat_error'
  } finally {
    if (request.value === asking) request.value = undefined
  }
}
onBeforeUnmount(() => {
  request.value?.abort()
  channelsRequest?.abort()
})

defineExpose({ send, question, lines })
</script>

<style scoped>
.knowledge-test { display: flex; flex: 1 1 0; flex-direction: column; min-height: 0; }
.test-note { flex: none; margin: 0; padding: 8px 16px; color: var(--cqa-muted); font-size: 0.8125rem; }
.test-start { margin: 0 0 4px; font-size: 0.875rem; }
.test-example { max-width: 100%; min-height: 38px; padding: 8px 16px; border: 1px solid var(--bubble-border); border-radius: 19px; background: rgb(var(--v-theme-surface)); color: var(--thread-accent); font: inherit; font-size: 0.875rem; font-weight: 500; cursor: pointer; box-shadow: 0 1px 2px rgba(8, 28, 54, 0.1); }
@media (pointer: coarse) { .test-example { min-height: 44px; } }
.test-example:hover { background: var(--thread-tint); }
.test-example:focus-visible { outline: 2px solid var(--thread-accent); outline-offset: 2px; }
.test-image { margin: 8px 0 0; overflow-wrap: anywhere; }
.test-image :deep(img) { display: block; max-width: 100%; height: auto; border-radius: 8px; }
.test-image figcaption { margin-top: 4px; font-size: 0.75rem; opacity: 0.8; }
</style>
<!-- Shared with TeamTest.vue: one line that says what is tried, its fields folded under it. -->
<style src="./config.css"></style>
