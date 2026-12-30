<template>
  <div class="segments">
    <div class="segments__grid">
      <section v-for="group in groups" :key="group.kind" class="segment">
        <button class="segment-heading" type="button" @click="openSegment(group.kind)">
          <v-icon size="18" :icon="group.icon" /><span>{{ group.title }}</span>
          <v-icon class="segment-arrow" size="16">mdi-arrow-top-right</v-icon>
        </button>
        <!-- Phone: the cloud's words overlap at that width, so show a ranked list instead -->
        <ol v-if="group.items.length && isPhone" class="rank-list" :aria-label="group.title">
          <li v-for="item in group.items.slice(0, PHONE_RANK_LIMIT)" :key="item.key">
            <button type="button" class="rank-row" @click="openSegment(group.kind, item.key)">
              <span class="rank-label">{{ item.label }}</span>
              <strong class="rank-count">{{ item.count }}</strong>
              <span class="rank-bar" :style="{ width: `${Math.max(4, (item.count / maxCount(group)) * 100)}%` }" aria-hidden="true" />
            </button>
          </li>
        </ol>
        <ShapeWordcloud
          v-else-if="group.items.length"
          :items="group.items.slice(0, cloudLimit)"
          :title="group.title"
          @select="openSegment(group.kind, $event)"
        />
        <div v-else class="empty-cloud text-body-2 text-medium-emphasis">{{ t('qualityInsight.emptyPeriod') }}</div>
        <button v-if="group.items.length" class="segment-footer" type="button" @click="openSegment(group.kind)">
          {{ t('qualityInsight.keywordDetails', { count: group.items.length }) }}
          <span v-if="group.items.length > cloudLimit" class="d-block">{{ t('qualityInsight.cloudLimit', { count: cloudLimit }) }}</span>
        </button>
      </section>
    </div>
  </div>

  <v-dialog v-model="dialog" max-width="1100">
    <v-card v-if="selectedGroup" class="cqa-dialog sq-soft insight-detail-card">
      <v-card-title class="flex-nowrap">
        <v-icon :icon="selectedGroup.icon" color="primary" />
        <span>{{ selectedGroup.title }}</span>
        <v-spacer />
        <v-btn icon="mdi-close" variant="text" size="small" :title="t('qualityInsight.closeDetails')" @click="dialog = false" />
      </v-card-title>
      <v-card-text class="insight-detail-body">
        <p class="insight-detail-note">
          {{ t('qualityInsight.countExplanation') }}
        </p>
        <div class="detail-columns">
          <div class="detail-column">
            <h2 class="text-subtitle-2 mb-2">{{ t('qualityInsight.keywordCounts', { count: selectedGroup.items.length }) }}</h2>
            <v-text-field v-model="keywordSearch" :label="t('qualityInsight.searchKeyword')" prepend-inner-icon="mdi-magnify" density="compact" variant="outlined" hide-details class="keyword-search mb-2" />
            <div class="keyword-list scroll-region">
              <button
                v-for="item in visibleKeywords"
                :key="item.key"
                class="keyword-row"
                :class="{ selected: selectedKeyword?.key === item.key }"
                :aria-pressed="selectedKeyword?.key === item.key"
                type="button"
                @click="selectedKey = item.key"
              >
                <span class="keyword-label">{{ item.label }}</span><strong class="keyword-count">{{ item.count }}</strong>
              </button>
              <p v-if="!filteredKeywords.length" class="text-body-2 text-medium-emphasis pa-3">{{ t('qualityInsight.noKeywords') }}</p>
            </div>
            <nav v-if="keywordPageCount > 1" class="list-pagination" :aria-label="paginationLabel('keywords')">
              <button class="keyword-prev" type="button" :disabled="keywordPage === 1" :aria-label="previousPageLabel('keywords')" @click="keywordPage--">‹</button>
              <span aria-live="polite">{{ keywordPage }} / {{ keywordPageCount }}</span>
              <button class="keyword-next" type="button" :disabled="keywordPage === keywordPageCount" :aria-label="nextPageLabel('keywords')" @click="keywordPage++">›</button>
            </nav>
          </div>
          <div class="detail-column">
            <h2 class="text-subtitle-2 mb-2">
              {{ selectedKeyword ? t('qualityInsight.keywordConversations', { label: selectedKeyword.label, count: selectedKeyword.count }) : t('qualityInsight.selectKeyword') }}
            </h2>
            <div class="conversation-list scroll-region">
              <article v-for="row in visibleConversations" :key="row.conversation_id" class="conversation-card" :class="{ 'is-open': expandedConversationId === row.conversation_id }">
                <div class="conversation-card-header">
                  <button
                    class="conversation-toggle"
                    type="button"
                    :aria-expanded="expandedConversationId === row.conversation_id"
                    :aria-controls="`conversation-detail-${row.conversation_id}`"
                    @click="toggleConversation(row)"
                  >
                    <span class="conversation-heading">
                      <strong>{{ row.customer_name || t('qualityInsight.messengerCustomer') }}</strong>
                      <span class="text-caption text-medium-emphasis">
                        <ChannelLabel :channel-id="row.channel_id" channel-type="facebook" :name="row.channel_name" size="16">{{ row.channel_name }} · {{ row.conversation_id }}</ChannelLabel>
                      </span>
                      <span class="text-body-2 evidence conversation-summary">{{ row.insight?.summary || t('qualityInsight.noSummary') }}</span>
                    </span>
                    <v-icon class="conversation-chevron" size="small" icon="mdi-chevron-down" />
                  </button>
                  <v-btn
                    v-if="canViewMessages"
                    class="conversation-link"
                    icon="mdi-open-in-new"
                    size="small"
                    variant="text"
                    color="primary"
                    :title="t('qualityInsight.openMessages')"
                    :to="{ name: 'messages', params: { tenantId }, query: { conv: row.conversation_id, channel_id: row.channel_id, tab: 'messages' } }"
                  />
                </div>

                <div
                  v-if="expandedConversationId === row.conversation_id"
                  :id="`conversation-detail-${row.conversation_id}`"
                  class="conversation-detail"
                >
                  <div class="conversation-detail-grid" :class="{ 'conversation-detail-summary': !canViewMessages }">
                    <section v-if="canViewMessages">
                      <h3 class="detail-title"><v-icon size="small" icon="mdi-chat-outline" />{{ t('qualityInsight.transcript') }}</h3>
                      <div v-if="loadingConversation" class="detail-state">
                        <v-progress-circular indeterminate size="24" width="2" />
                        <span>{{ t('qualityInsight.loadingConversation') }}</span>
                      </div>
                      <div v-else-if="conversationError" class="detail-state text-error">
                        <span>{{ t('qualityInsight.loadConversationError') }}</span>
                        <v-btn size="small" variant="text" color="primary" @click="loadConversation(row, transcriptPage, true)">{{ t('qualityInsight.retry') }}</v-btn>
                      </div>
                      <div v-else-if="conversationMessages.length" class="chat-transcript">
                        <article
                          v-for="message in conversationMessages"
                          :key="message.id"
                          class="chat-message"
                          :class="[
                            message.sender_type === 'agent' ? 'chat-message-agent' : 'chat-message-customer',
                            { 'chat-message-highlight': isEvidenceMessage(row, message) },
                          ]"
                        >
                          <header>
                            <IdentityAvatar v-if="message.sender_type !== 'agent' || senderPhoto(message)" :name="message.sender_name || row.customer_name" :src="senderPhoto(message)" :size="22" />
                            <strong>{{ message.sender_name || (message.sender_type === 'agent' ? row.channel_name : row.customer_name) }}</strong>
                            <time>{{ formatMessageTime(message.sent_at) }}</time>
                          </header>
                          <p v-if="message.content" class="evidence">{{ message.content }}</p>
                          <span v-else class="text-caption text-medium-emphasis">[{{ message.content_type || t('qualityInsight.attachment') }}]</span>
                        </article>
                      </div>
                      <div v-else class="detail-state text-medium-emphasis">{{ t('qualityInsight.noMessages') }}</div>
                      <nav v-if="!loadingConversation && (transcriptPage > 1 || transcriptHasMore)" class="list-pagination transcript-pagination" :aria-label="paginationLabel('transcript')">
                        <button class="transcript-prev" type="button" :disabled="transcriptPage === 1" :aria-label="previousPageLabel('transcript')" @click="changeTranscriptPage(row, transcriptPage - 1)">‹</button>
                        <span aria-live="polite">{{ transcriptPage }}</span>
                        <button class="transcript-next" type="button" :disabled="!transcriptHasMore" :aria-label="nextPageLabel('transcript')" @click="changeTranscriptPage(row, transcriptPage + 1)">›</button>
                      </nav>
                    </section>

                    <section>
                      <h3 class="detail-title"><v-icon size="small" icon="mdi-alert-circle-outline" />{{ t('qualityInsight.evaluationDetail') }}</h3>
                      <v-alert v-ascii-reveal="row.insight?.summary || false" type="success" variant="tonal" density="compact" class="mb-3">
                        {{ row.insight?.summary || t('qualityInsight.noSummary') }}
                      </v-alert>
                      <div v-if="evaluationError" class="evaluation-error text-error">
                        <span>{{ t('qualityInsight.loadEvaluationError') }}</span>
                        <v-btn size="small" variant="text" color="primary" @click="loadConversation(row, transcriptPage, true)">{{ t('qualityInsight.retry') }}</v-btn>
                      </div>
                      <div v-for="(citation, index) in keywordCitations(row)" :key="`${citation.evidence}-${index}`" class="classification-citation">
                        <div class="d-flex align-center flex-wrap ga-2 mb-2">
                          <span class="cqa-pill is-warning">{{ t('qualityInsight.classified') }}</span>
                          <strong class="text-body-2">{{ citation.label }}</strong>
                        </div>
                        <blockquote class="classification-evidence evidence">{{ citation.evidence }}</blockquote>
                        <p v-if="citation.explanation" v-ascii-reveal="citation.explanation" class="classification-explanation text-body-2 text-medium-emphasis">
                          {{ citation.explanation }}
                        </p>
                      </div>
                      <p v-if="!loadingConversation && !evaluationError && !keywordCitations(row).length" class="text-body-2 text-medium-emphasis mb-0">
                        {{ t('qualityInsight.noEvidence') }}
                      </p>
                    </section>
                  </div>
                </div>
              </article>
              <p v-if="selectedKeyword && !sourceConversations.length" class="text-body-2 text-medium-emphasis">{{ t('qualityInsight.noConversations') }}</p>
            </div>
            <nav v-if="conversationPageCount > 1" class="list-pagination" :aria-label="paginationLabel('conversations')">
              <button class="conversation-prev" type="button" :disabled="conversationPage === 1" :aria-label="previousPageLabel('conversations')" @click="conversationPage--">‹</button>
              <span aria-live="polite">{{ conversationPage }} / {{ conversationPageCount }}</span>
              <button class="conversation-next" type="button" :disabled="conversationPage === conversationPageCount" :aria-label="nextPageLabel('conversations')" @click="conversationPage++">›</button>
            </nav>
          </div>
        </div>
      </v-card-text>
    </v-card>
  </v-dialog>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../api'
import ShapeWordcloud from './ShapeWordcloud.vue'
import ChannelLabel from './channels/ChannelLabel.vue'
import IdentityAvatar from './channels/IdentityAvatar.vue'
import { useSenderPhotos } from './messages/useSenderPhotos'
import './service-quality/quality.css'
import { messengerIntentEntry, normalizeInsightLabel, type AggregateItem, type InsightRow } from '../utils/service-quality'
import { vAsciiReveal } from '../utils/asciiReveal'

const PHONE_RANK_LIMIT = 15
const isPhone = ref(false)
let phoneQuery: MediaQueryList | undefined
const syncPhone = () => { isPhone.value = !!phoneQuery?.matches }
onMounted(() => {
  if (typeof window === 'undefined' || !window.matchMedia) return
  phoneQuery = window.matchMedia('(max-width: 599.98px)')
  syncPhone()
  phoneQuery.addEventListener?.('change', syncPhone)
})
onBeforeUnmount(() => phoneQuery?.removeEventListener?.('change', syncPhone))
function maxCount(group: { items: { count: number }[] }) {
  return Math.max(1, ...group.items.slice(0, PHONE_RANK_LIMIT).map(item => item.count))
}

interface InsightGroup {
  kind: string
  title: string
  icon: string
  items: AggregateItem[]
}

interface SourceConversation extends InsightRow {
  customer_name: string
  channel_id: string
  channel_name: string
}

interface ConversationMessage {
  id: string
  sender_type: string
  sender_name: string
  sender_key?: string
  sender_avatar_url?: string
  content: string
  content_type: string
  sent_at: string
}

interface EvaluationResult {
  result_type: string
  rule_name?: string
  evidence?: string
  detail?: string
}

interface EvaluationGroup {
  job_type: string
  results?: EvaluationResult[]
}

interface KeywordCitation {
  label: string
  evidence: string
  explanation?: string
}

const props = defineProps<{ groups: InsightGroup[]; conversations: SourceConversation[]; tenantId: string; canViewMessages: boolean }>()
const { t, locale } = useI18n()
const cloudLimit = 40
const keywordPageSize = 25
const conversationPageSize = 10
const dialog = ref(false)
const selectedKind = ref('')
const selectedKey = ref('')
const keywordSearch = ref('')
const keywordPage = ref(1)
const conversationPage = ref(1)
const expandedConversationId = ref('')
const conversationMessages = ref<ConversationMessage[]>([])
const senderPhoto = useSenderPhotos(() => props.tenantId, () => (expandedConversationId.value ? [{ conversationId: expandedConversationId.value, messages: conversationMessages.value }] : []))
const conversationEvaluations = ref<EvaluationGroup[]>([])
const loadingConversation = ref(false)
const conversationError = ref(false)
const evaluationError = ref(false)
const transcriptPage = ref(1)
const transcriptHasMore = ref(false)
let loadController: AbortController | undefined
let loadSequence = 0
const selectedGroup = computed(() => props.groups.find(group => group.kind === selectedKind.value))
const selectedKeyword = computed(() => selectedGroup.value?.items.find(item => item.key === selectedKey.value))
const filteredKeywords = computed(() => {
  const term = normalizeInsightLabel(keywordSearch.value)
  return selectedGroup.value?.items.filter(item => normalizeInsightLabel(item.label).includes(term)) || []
})
const keywordPageCount = computed(() => Math.max(1, Math.ceil(filteredKeywords.value.length / keywordPageSize)))
const visibleKeywords = computed(() => filteredKeywords.value.slice((keywordPage.value - 1) * keywordPageSize, keywordPage.value * keywordPageSize))
const sourceConversations = computed(() => {
  const ids = new Set(selectedKeyword.value?.conversationIds || [])
  return props.conversations.filter(row => ids.has(row.conversation_id))
})
const conversationPageCount = computed(() => Math.max(1, Math.ceil(sourceConversations.value.length / conversationPageSize)))
const visibleConversations = computed(() => sourceConversations.value.slice((conversationPage.value - 1) * conversationPageSize, conversationPage.value * conversationPageSize))

function openSegment(kind: string, key?: string) {
  selectedKind.value = kind
  const items = props.groups.find(group => group.kind === kind)?.items || []
  selectedKey.value = key || items[0]?.key || ''
  keywordSearch.value = ''
  const selectedIndex = items.findIndex(item => item.key === selectedKey.value)
  keywordPage.value = selectedIndex < 0 ? 1 : Math.floor(selectedIndex / keywordPageSize) + 1
  conversationPage.value = 1
  dialog.value = true
}

async function toggleConversation(row: SourceConversation) {
  const id = row.conversation_id
  if (expandedConversationId.value === id) {
    cancelConversationLoad()
    expandedConversationId.value = ''
    return
  }
  cancelConversationLoad()
  expandedConversationId.value = id
  conversationMessages.value = []
  conversationEvaluations.value = []
  transcriptPage.value = 1
  transcriptHasMore.value = false
  if (props.canViewMessages) {
    await loadConversation(row, 1)
  }
}

async function loadConversation(row: SourceConversation, page = 1, force = false) {
  const id = row.conversation_id
  const tenantId = props.tenantId
  if (!force && loadingConversation.value) return
  cancelConversationLoad()
  const controller = new AbortController()
  loadController = controller
  const sequence = ++loadSequence
  loadingConversation.value = true
  conversationError.value = false
  evaluationError.value = false
  try {
    const [messagesResult, evaluationsResult] = await Promise.allSettled([
      api.get(`/tenants/${tenantId}/conversations/${id}/messages`, { params: { transcript_page: page }, signal: controller.signal }),
      page === 1 || force
        ? api.get(`/tenants/${tenantId}/conversations/${id}/evaluations`, { signal: controller.signal })
        : Promise.resolve(null),
    ])
    if (controller.signal.aborted || sequence !== loadSequence || props.tenantId !== tenantId || expandedConversationId.value !== id) return
    if (messagesResult.status === 'fulfilled') {
      const messages = messagesResult.value.data.messages
      conversationMessages.value = Array.isArray(messages) ? messages : []
      transcriptPage.value = page
      transcriptHasMore.value = messagesResult.value.data.has_more === true
    } else {
      conversationError.value = true
    }
    if (evaluationsResult.status === 'fulfilled' && evaluationsResult.value) {
      const groups = evaluationsResult.value.data.groups
      conversationEvaluations.value = Array.isArray(groups) ? groups : []
    } else if (evaluationsResult.status === 'rejected') {
      evaluationError.value = true
    }
  } finally {
    if (sequence === loadSequence) loadingConversation.value = false
  }
}

function changeTranscriptPage(row: SourceConversation, page: number) {
  if (page < 1 || loadingConversation.value) return
  void loadConversation(row, page)
}

function cancelConversationLoad() {
  loadSequence++
  loadController?.abort()
  loadController = undefined
  loadingConversation.value = false
}

function paginationLabel(kind: 'keywords' | 'conversations' | 'transcript') {
  const labels = locale.value === 'en'
    ? { keywords: 'Keyword pages', conversations: 'Conversation pages', transcript: 'Transcript pages' }
    : { keywords: 'Các trang từ khóa', conversations: 'Các trang hội thoại', transcript: 'Các trang tin nhắn' }
  return labels[kind]
}

function previousPageLabel(kind: 'keywords' | 'conversations' | 'transcript') {
  return locale.value === 'en' ? `Previous ${kind} page` : `Trang ${kind === 'keywords' ? 'từ khóa' : kind === 'conversations' ? 'hội thoại' : 'tin nhắn'} trước`
}

function nextPageLabel(kind: 'keywords' | 'conversations' | 'transcript') {
  return locale.value === 'en' ? `Next ${kind} page` : `Trang ${kind === 'keywords' ? 'từ khóa' : kind === 'conversations' ? 'hội thoại' : 'tin nhắn'} sau`
}

function formatMessageTime(value: string) {
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return '—'
  return date.toLocaleString(locale.value === 'en' ? 'en-US' : 'vi-VN', { dateStyle: 'short', timeStyle: 'short' })
}

function parseEvaluationDetail(detail?: string): Record<string, unknown> {
  if (!detail) return {}
  try {
    const parsed = JSON.parse(detail)
    return parsed && typeof parsed === 'object' ? parsed : {}
  } catch {
    return {}
  }
}

function latestClassificationTags(row: SourceConversation): EvaluationResult[] {
  if (expandedConversationId.value !== row.conversation_id) return []
  const groups = conversationEvaluations.value
  const classificationGroups = groups.filter(group =>
    group.job_type === 'classification' && group.results?.some(result => result.result_type === 'conversation_insight')
  )
  const matchingGroup = classificationGroups.find(group => group.results?.some(result => {
    if (result.result_type !== 'conversation_insight') return false
    const summary = parseEvaluationDetail(result.detail).summary
    return typeof summary === 'string' && summary === row.insight?.summary
  })) || classificationGroups[0]
  return matchingGroup?.results?.filter(result => result.result_type === 'classification_tag') || []
}

function keywordCitations(row: SourceConversation): KeywordCitation[] {
  const key = selectedKeyword.value?.key
  if (!key || !row.insight) return []
  let citations: KeywordCitation[] = []
  if (selectedKind.value === 'product') {
    citations = (row.insight.products || []).filter(product => {
      const productKey = product.sku?.trim()
        ? `sku:${normalizeInsightLabel(product.sku)}`
        : `name:${normalizeInsightLabel(product.name)}`
      return productKey === key
    }).filter(product => Boolean(product.evidence)).map(product => ({
      label: selectedKeyword.value?.label || product.name,
      evidence: product.evidence!,
    }))
  } else if (selectedKind.value === 'feedback') {
    citations = (row.insight.feedback || []).filter(feedback =>
      `${normalizeInsightLabel(feedback.category)}:${feedback.sentiment.trim().toLowerCase()}` === key
    ).filter(feedback => Boolean(feedback.evidence)).map(feedback => ({
      label: selectedKeyword.value?.label || feedback.category,
      evidence: feedback.evidence!,
    }))
  } else if (selectedKind.value === 'lead') {
    const lead = row.insight.lead_quality
    if (lead?.evidence) citations = [{
      label: selectedKeyword.value?.label || '',
      evidence: lead.evidence,
      explanation: lead.reason,
    }]
  } else if (selectedKind.value === 'intent') {
    const normalizedKeyword = messengerIntentEntry(selectedKeyword.value?.label || key).key
    citations = latestClassificationTags(row).flatMap(result => {
      const rule = messengerIntentEntry(result.rule_name || '')
      if (!result.evidence || !rule.key || (!rule.key.includes(normalizedKeyword) && !normalizedKeyword.includes(rule.key))) return []
      const explanation = parseEvaluationDetail(result.detail).explanation
      return [{
        label: rule.label,
        evidence: result.evidence,
        explanation: typeof explanation === 'string' ? explanation : undefined,
      }]
    })
  }
  return citations.filter((citation, index, all) =>
    all.findIndex(item => normalizeQuote(item.evidence) === normalizeQuote(citation.evidence)) === index
  )
}

function normalizeQuote(value: string) {
  return normalizeInsightLabel(value).replace(/\s+/g, ' ').trim()
}

function isEvidenceMessage(row: SourceConversation, message: ConversationMessage) {
  const content = normalizeQuote(message.content || '')
  if (!content) return false
  return keywordCitations(row).some(citation => {
    const evidence = normalizeQuote(citation.evidence)
    return evidence.length > 2 && (evidence.includes(content) || content.includes(evidence))
  })
}

watch(() => props.tenantId, () => {
  cancelConversationLoad()
  dialog.value = false
  expandedConversationId.value = ''
  conversationMessages.value = []
  conversationEvaluations.value = []
  conversationError.value = false
  evaluationError.value = false
})
watch(dialog, open => {
  if (open) return
  cancelConversationLoad()
  expandedConversationId.value = ''
  conversationMessages.value = []
  conversationEvaluations.value = []
})
watch(keywordSearch, () => { keywordPage.value = 1 })
watch(keywordPageCount, count => { if (keywordPage.value > count) keywordPage.value = count })
watch(conversationPageCount, count => { if (conversationPage.value > count) conversationPage.value = count })
watch(selectedKey, () => {
  cancelConversationLoad()
  expandedConversationId.value = ''
  conversationMessages.value = []
  conversationEvaluations.value = []
  conversationPage.value = 1
})
watch(conversationPage, () => {
  cancelConversationLoad()
  expandedConversationId.value = ''
  conversationMessages.value = []
  conversationEvaluations.value = []
})
// Keep the open detail in sync with refreshed report data.
watch(selectedGroup, group => {
  if (!group?.items.length) dialog.value = false
  else if (!group.items.some(item => item.key === selectedKey.value)) selectedKey.value = group.items[0]!.key
})
onBeforeUnmount(cancelConversationLoad)
</script>

<style scoped>
.segments { container: segments / inline-size; }
/* Soft zones on the card instead of boxes in a box. */
.segments__grid { display: grid; grid-template-columns: minmax(0, 1fr); gap: 12px; }
@container segments (min-width: 560px) { .segments__grid { grid-template-columns: repeat(2, minmax(0, 1fr)); } }
@container segments (min-width: 1040px) { .segments__grid { grid-template-columns: repeat(4, minmax(0, 1fr)); } }
.segment { display: flex; flex-direction: column; min-width: 0; padding: 14px 16px; border-radius: 14px; background: var(--cqa-tint); --cloud-1: #3949ab; --cloud-2: #00796b; --cloud-3: #7b1fa2; --cloud-4: #1565c0; --cloud-5: #ad4510; }
.v-theme--dark .segment { --cloud-1: #9fa8da; --cloud-2: #80cbc4; --cloud-3: #ce93d8; --cloud-4: #90caf9; --cloud-5: #ffcc80; }
button { background: transparent; border: 0; font-family: inherit; }
.segment-heading, .segment-footer { text-align: start; cursor: pointer; color: color-mix(in srgb, rgb(var(--v-theme-primary)) 76%, rgb(var(--v-theme-on-surface))); }
.segment-heading { display: flex; align-items: center; gap: 8px; margin: -4px -6px 0; padding: 6px; border-radius: 10px; font-size: .875rem; font-weight: 650; line-height: 1.4; }
.segment-heading > span { min-width: 0; }
.segment :deep(.shape-select .v-field) { border-radius: 10px; font-size: .875rem; }
.segment-arrow { margin-inline-start: auto; opacity: .7; transition: transform .25s cubic-bezier(.2, .8, .2, 1), opacity .25s ease; }
.segment-footer { align-self: flex-start; margin-top: auto; padding-top: 12px; font-size: .75rem; line-height: 1.6; }
@media (hover: hover) {
  .segment-heading:hover, .segment-footer:hover { text-decoration: underline; text-underline-offset: 3px; }
  .segment-heading:hover .segment-arrow { opacity: 1; transform: translate(2px, -2px); }
}
button:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: 3px; border-radius: 3px; }
.rank-list { list-style: none; margin: 8px 0 0; padding: 0; }
.rank-row { position: relative; display: flex; align-items: baseline; justify-content: space-between; gap: 12px; width: 100%; min-height: 40px; padding: 8px 4px 10px; text-align: left; cursor: pointer; font-size: 14px; color: inherit; }
.rank-label { min-width: 0; overflow-wrap: anywhere; }
.rank-count { flex: none; font-variant-numeric: tabular-nums; white-space: nowrap; }
.rank-list li { border-radius: 10px; }
.rank-bar { position: absolute; left: 4px; bottom: 2px; height: 3px; max-width: calc(100% - 8px); border-radius: 2px; background: var(--cloud-1); opacity: .55; }
.empty-cloud { flex: 1; min-height: 220px; display: grid; place-content: center; }
.insight-detail-note { margin: 0 0 16px; color: var(--cqa-muted); font-size: .8125rem; }
.insight-detail-card { display: flex; flex-direction: column; height: min(86vh, 780px); }
.insight-detail-body { display: flex; flex: 1 1 auto; flex-direction: column; min-height: 0; overflow: hidden; }
.detail-columns { display: grid; flex: 1 1 auto; grid-template-columns: minmax(0, 1fr) minmax(0, 1.7fr); gap: 24px; min-height: 0; }
.detail-column { display: flex; flex-direction: column; min-height: 0; min-width: 0; }
.detail-column > h2 { font-weight: 650 !important; letter-spacing: normal !important; }
.keyword-search { flex: 0 0 auto; }
.keyword-list, .conversation-list { flex: 1 1 auto; min-height: 0; overflow-y: auto; }
.list-pagination { display: flex; flex: 0 0 auto; align-items: center; justify-content: center; gap: 12px; padding: 8px 4px; font-size: 12px; }
.list-pagination button { min-width: 32px; min-height: 28px; cursor: pointer; border-radius: 9px; background: var(--cqa-tint); color: rgb(var(--v-theme-primary)); }
.list-pagination button:disabled { cursor: default; opacity: .38; }
.scroll-region {
  overscroll-behavior: contain;
  padding-inline-end: 4px;
}
.scroll-region::-webkit-scrollbar-thumb {
  background-color: transparent;
}
.scroll-region:hover::-webkit-scrollbar-thumb,
.scroll-region:focus-within::-webkit-scrollbar-thumb {
  background-color: var(--app-scrollbar-thumb-emphasis, rgba(var(--v-theme-on-surface), .24));
}
.scroll-region::-webkit-scrollbar-thumb:hover {
  background-color: var(--app-scrollbar-thumb-hover, rgba(var(--v-theme-on-surface), .34));
}
.scroll-region::-webkit-scrollbar-thumb:active {
  background-color: var(--app-scrollbar-thumb-active, rgba(var(--v-theme-on-surface), .5));
}
@media (hover: none) {
  .scroll-region::-webkit-scrollbar-thumb {
    background-color: var(--app-scrollbar-thumb, rgba(var(--v-theme-on-surface), .16));
  }
}
@supports not selector(::-webkit-scrollbar) {
  .scroll-region {
    scrollbar-color: transparent transparent;
    scrollbar-width: thin;
  }
  .scroll-region:hover,
  .scroll-region:focus-within {
    scrollbar-color: var(--app-scrollbar-thumb-emphasis, rgba(var(--v-theme-on-surface), .24)) transparent;
  }
}
.keyword-row { display: flex; align-items: center; justify-content: space-between; gap: 16px; padding: 10px 12px; width: 100%; text-align: start; cursor: pointer; border-radius: 10px; font-size: .875rem; transition: background-color .18s ease, color .18s ease; }
.keyword-label { min-width: 0; overflow-wrap: anywhere; }
.keyword-count { flex: 0 0 auto; white-space: nowrap; font-variant-numeric: tabular-nums; }
.keyword-row + .keyword-row { margin-top: 2px; }
.keyword-row:hover { background: var(--cqa-tint); }
.keyword-row.selected { background: rgba(var(--v-theme-primary), .1); color: color-mix(in srgb, rgb(var(--v-theme-primary)) 82%, rgb(var(--v-theme-on-surface))); }
/* The outline of a focused button stays inside the card, which clips. */
.keyword-row:focus-visible, .conversation-toggle:focus-visible { outline-offset: -2px; border-radius: 10px; }
.conversation-card { overflow: hidden; border-radius: 14px; background: var(--cqa-tint); transition: box-shadow .25s ease, background-color .25s ease; }
.conversation-card + .conversation-card { margin-top: 10px; }
.conversation-card.is-open { background: rgb(var(--v-theme-surface)); box-shadow: inset 0 0 0 1px var(--cqa-line), var(--cqa-shadow-float); }
.conversation-heading strong { color: color-mix(in srgb, rgb(var(--v-theme-primary)) 76%, rgb(var(--v-theme-on-surface))); }
.conversation-chevron { flex: none; color: var(--cqa-muted); transition: rotate .25s cubic-bezier(.2, .8, .2, 1); }
.is-open .conversation-chevron { rotate: 180deg; }
.conversation-card-header { display: flex; align-items: stretch; }
.conversation-toggle { display: flex; flex: 1 1 auto; align-items: center; justify-content: space-between; gap: 16px; min-width: 0; padding: 16px; text-align: left; cursor: pointer; }
.conversation-heading { display: flex; flex-direction: column; gap: 4px; min-width: 0; }
.conversation-summary { display: -webkit-box; overflow: hidden; -webkit-box-orient: vertical; -webkit-line-clamp: 2; }
.conversation-link { align-self: center; flex: 0 0 auto; margin-inline-end: 8px; }
.conversation-detail { margin: 0 16px; padding-bottom: 16px; border-top: 1px solid var(--cqa-line); }
@media (prefers-reduced-motion: no-preference) { .conversation-detail { animation: detail-in .3s cubic-bezier(.2, .8, .2, 1); } }
@keyframes detail-in { from { opacity: 0; transform: translateY(-6px); } }
.conversation-detail-grid { display: grid; grid-template-columns: minmax(0, 1.45fr) minmax(260px, 1fr); gap: 20px; padding-top: 16px; }
.conversation-detail-summary { grid-template-columns: minmax(0, 1fr); }
.detail-title { display: flex; align-items: center; gap: 6px; margin-bottom: 10px; color: rgb(var(--v-theme-on-surface)); font-size: 13px; font-weight: 700; }
.detail-state { display: flex; align-items: center; justify-content: center; gap: 8px; min-height: 120px; font-size: 13px; }
.chat-transcript { max-height: 420px; overflow-y: auto; padding: 10px; border-radius: 12px; background: var(--cqa-tint); }
.chat-message { margin-bottom: 8px; padding: 9px 12px; border-radius: 4px 14px 14px 14px; box-shadow: 0 1px 2px rgba(15, 23, 42, .06); }
.chat-message:last-child { margin-bottom: 0; }
.chat-message-agent { margin-left: 28px; border-radius: 14px 4px 14px 14px; background: rgba(var(--v-theme-info), .13); }
.chat-message-agent header strong { color: color-mix(in srgb, rgb(var(--v-theme-info)) 66%, rgb(var(--v-theme-on-surface))); }
.chat-message-customer { margin-right: 28px; background: rgb(var(--v-theme-surface)); }
.chat-message-highlight { border: 2px solid rgb(var(--v-theme-warning)); }
.chat-message header { display: flex; align-items: center; justify-content: space-between; gap: 12px; margin-bottom: 4px; font-size: 12px; }
.chat-message header strong { flex: 1 1 auto; min-width: 0; overflow-wrap: anywhere; }
.chat-message time { flex: 0 0 auto; color: rgba(var(--v-theme-on-surface), .58); }
.chat-message p { margin: 0; font-size: 13px; }
.classification-citation { margin-bottom: 14px; }
.classification-evidence { margin: 0 0 6px; padding: 10px; border-left: 3px solid rgb(var(--v-theme-warning)); border-radius: 4px 10px 10px 4px; background: rgba(var(--v-theme-warning), .11); font-size: 13px; }
.classification-explanation { margin: 0; }
.evaluation-error { display: flex; align-items: center; gap: 6px; margin-bottom: 10px; font-size: 13px; }
.evidence { white-space: pre-wrap; overflow-wrap: anywhere; }
@media (prefers-reduced-motion: reduce) {
  .segment-arrow, .keyword-row, .conversation-card, .conversation-chevron { transition: none; }
}
@media (max-width: 600px) {
  .insight-detail-card { height: auto; max-height: 90vh; }
  .insight-detail-body { display: block; overflow-y: auto; }
  .detail-columns { display: grid; grid-template-columns: minmax(0, 1fr); gap: 20px; overflow: visible; }
  .keyword-list { max-height: 220px; }
  .conversation-list { max-height: none; }
  .conversation-detail-grid { grid-template-columns: minmax(0, 1fr); }
  .conversation-toggle { padding: 12px; }
  .chat-message-agent { margin-left: 16px; }
  .chat-message-customer { margin-right: 16px; }
}
</style>
