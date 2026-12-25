<template>
  <v-row class="segments">
    <v-col v-for="group in groups" :key="group.kind" class="segments__one" cols="12" md="6" lg="3">
      <section class="segment h-100">
        <button class="segment-heading" type="button" @click="openSegment(group.kind)">
          <v-icon start size="small" :icon="group.icon" />{{ group.title }}
          <v-icon end size="16">mdi-arrow-top-right</v-icon>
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
    </v-col>
  </v-row>

  <v-dialog v-model="dialog" max-width="1100">
    <v-card v-if="selectedGroup" class="insight-detail-card">
      <v-card-title class="d-flex align-center ga-2">
        <v-icon :icon="selectedGroup.icon" color="primary" />
        <span>{{ selectedGroup.title }}</span>
        <v-spacer />
        <v-btn icon="mdi-close" variant="text" :title="t('qualityInsight.closeDetails')" @click="dialog = false" />
      </v-card-title>
      <v-divider />
      <v-card-text class="insight-detail-body">
        <p class="text-body-2 text-medium-emphasis mb-4">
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
              <v-card v-for="row in visibleConversations" :key="row.conversation_id" variant="outlined" class="conversation-card mb-3">
                <div class="conversation-card-header">
                  <button
                    class="conversation-toggle"
                    type="button"
                    :aria-expanded="expandedConversationId === row.conversation_id"
                    :aria-controls="`conversation-detail-${row.conversation_id}`"
                    @click="toggleConversation(row)"
                  >
                    <span class="conversation-heading">
                      <strong class="text-primary">{{ row.customer_name || t('qualityInsight.messengerCustomer') }}</strong>
                      <span class="text-caption text-medium-emphasis">
                        <ChannelLabel :channel-id="row.channel_id" channel-type="facebook" :name="row.channel_name" size="16">{{ row.channel_name }} · {{ row.conversation_id }}</ChannelLabel>
                      </span>
                      <span class="text-body-2 evidence conversation-summary">{{ row.insight?.summary || t('qualityInsight.noSummary') }}</span>
                    </span>
                    <v-icon size="small" :icon="expandedConversationId === row.conversation_id ? 'mdi-chevron-up' : 'mdi-chevron-down'" />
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
                  <v-divider />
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
                      <v-alert type="success" variant="tonal" density="compact" class="mb-3">
                        {{ row.insight?.summary || t('qualityInsight.noSummary') }}
                      </v-alert>
                      <div v-if="evaluationError" class="evaluation-error text-error">
                        <span>{{ t('qualityInsight.loadEvaluationError') }}</span>
                        <v-btn size="small" variant="text" color="primary" @click="loadConversation(row, transcriptPage, true)">{{ t('qualityInsight.retry') }}</v-btn>
                      </div>
                      <div v-for="(citation, index) in keywordCitations(row)" :key="`${citation.evidence}-${index}`" class="classification-citation">
                        <div class="d-flex align-center flex-wrap ga-2 mb-2">
                          <v-chip size="x-small" color="warning" variant="tonal">{{ t('qualityInsight.classified') }}</v-chip>
                          <strong class="text-body-2">{{ citation.label }}</strong>
                        </div>
                        <blockquote class="classification-evidence evidence">{{ citation.evidence }}</blockquote>
                        <p v-if="citation.explanation" class="classification-explanation text-body-2 text-medium-emphasis">
                          {{ citation.explanation }}
                        </p>
                      </div>
                      <p v-if="!loadingConversation && !evaluationError && !keywordCitations(row).length" class="text-body-2 text-medium-emphasis mb-0">
                        {{ t('qualityInsight.noEvidence') }}
                      </p>
                    </section>
                  </div>
                </div>
              </v-card>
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
import { messengerIntentEntry, normalizeInsightLabel, type AggregateItem, type InsightRow } from '../utils/service-quality'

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
/* A wide screen whose page is narrow, as beside the in-app chat: the words need two columns. */
@media (min-width: 840px) { @container segments (max-width: 900px) { .segments__one { --v-col-size: 6; } } }
.segment { border: 1px solid rgba(var(--v-theme-on-surface), .12); border-radius: 12px; padding: 16px; --cloud-1: #3949ab; --cloud-2: #00796b; --cloud-3: #7b1fa2; --cloud-4: #1565c0; --cloud-5: #ad4510; }
.v-theme--dark .segment { --cloud-1: #9fa8da; --cloud-2: #80cbc4; --cloud-3: #ce93d8; --cloud-4: #90caf9; --cloud-5: #ffcc80; }
button { background: transparent; border: 0; font-family: inherit; }
.segment-heading, .segment-footer { width: 100%; text-align: left; cursor: pointer; color: rgb(var(--v-theme-primary)); }
.segment-heading { font-size: 14px; font-weight: 600; }
.segment-footer { font-size: 12px; line-height: 1.6; padding-top: 12px; }
button:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: 3px; border-radius: 3px; }
.rank-list { list-style: none; margin: 8px 0 0; padding: 0; }
.rank-row { position: relative; display: flex; align-items: baseline; justify-content: space-between; gap: 12px; width: 100%; min-height: 40px; padding: 8px 4px 10px; text-align: left; cursor: pointer; font-size: 14px; color: inherit; }
.rank-label { min-width: 0; overflow-wrap: anywhere; }
.rank-count { flex: none; font-variant-numeric: tabular-nums; white-space: nowrap; }
.rank-bar { position: absolute; left: 4px; bottom: 2px; height: 3px; max-width: calc(100% - 8px); border-radius: 2px; background: var(--cloud-1); opacity: .55; }
.empty-cloud { min-height: 220px; display: grid; place-content: center; }
.insight-detail-card { display: flex; flex-direction: column; height: min(86vh, 780px); }
.insight-detail-body { display: flex; flex: 1 1 auto; flex-direction: column; min-height: 0; overflow: hidden; }
.detail-columns { display: grid; flex: 1 1 auto; grid-template-columns: minmax(0, 1fr) minmax(0, 1.7fr); gap: 24px; min-height: 0; }
.detail-column { display: flex; flex-direction: column; min-height: 0; min-width: 0; }
.keyword-search { flex: 0 0 auto; }
.keyword-list, .conversation-list { flex: 1 1 auto; min-height: 0; overflow-y: auto; }
.list-pagination { display: flex; flex: 0 0 auto; align-items: center; justify-content: center; gap: 12px; padding: 8px 4px; font-size: 12px; }
.list-pagination button { min-width: 32px; min-height: 28px; cursor: pointer; border: 1px solid rgba(var(--v-theme-on-surface), .2); border-radius: 6px; color: rgb(var(--v-theme-primary)); }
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
.keyword-row { display: flex; align-items: center; justify-content: space-between; gap: 16px; padding: 12px; width: 100%; text-align: left; cursor: pointer; border-bottom: 1px solid rgba(var(--v-theme-on-surface), .1); }
.keyword-label { min-width: 0; overflow-wrap: anywhere; }
.keyword-count { flex: 0 0 auto; white-space: nowrap; font-variant-numeric: tabular-nums; }
.keyword-row.selected, .keyword-row:hover { background: rgba(var(--v-theme-primary), .09); color: rgb(var(--v-theme-primary)); }
.conversation-card { overflow: hidden; }
.conversation-card-header { display: flex; align-items: stretch; }
.conversation-toggle { display: flex; flex: 1 1 auto; align-items: center; justify-content: space-between; gap: 16px; min-width: 0; padding: 16px; text-align: left; cursor: pointer; }
.conversation-heading { display: flex; flex-direction: column; gap: 4px; min-width: 0; }
.conversation-summary { display: -webkit-box; overflow: hidden; -webkit-box-orient: vertical; -webkit-line-clamp: 2; }
.conversation-link { align-self: center; flex: 0 0 auto; margin-inline-end: 8px; }
.conversation-detail { padding: 0 16px 16px; }
.conversation-detail-grid { display: grid; grid-template-columns: minmax(0, 1.45fr) minmax(260px, 1fr); gap: 20px; padding-top: 16px; }
.conversation-detail-summary { grid-template-columns: minmax(0, 1fr); }
.detail-title { display: flex; align-items: center; gap: 6px; margin-bottom: 10px; color: rgb(var(--v-theme-on-surface)); font-size: 13px; font-weight: 700; }
.detail-state { display: flex; align-items: center; justify-content: center; gap: 8px; min-height: 120px; font-size: 13px; }
.chat-transcript { max-height: 420px; overflow-y: auto; padding: 8px; border-radius: 8px; background: rgba(var(--v-theme-on-surface), .04); }
.chat-message { margin-bottom: 8px; padding: 10px; border: 1px solid rgba(var(--v-theme-on-surface), .12); border-radius: 8px; }
.chat-message:last-child { margin-bottom: 0; }
.chat-message-agent { margin-left: 28px; border-color: rgba(var(--v-theme-info), .3); background: rgba(var(--v-theme-info), .12); }
.chat-message-agent header strong { color: rgb(var(--v-theme-info)); }
.chat-message-customer { margin-right: 28px; background: rgb(var(--v-theme-surface)); }
.chat-message-highlight { border: 2px solid rgb(var(--v-theme-warning)); box-shadow: 0 0 0 1px rgba(var(--v-theme-warning), .14); }
.chat-message header { display: flex; align-items: center; justify-content: space-between; gap: 12px; margin-bottom: 4px; font-size: 12px; }
.chat-message time { flex: 0 0 auto; color: rgba(var(--v-theme-on-surface), .58); }
.chat-message p { margin: 0; font-size: 13px; }
.classification-citation { margin-bottom: 14px; }
.classification-evidence { margin: 0 0 6px; padding: 10px; border-left: 3px solid rgb(var(--v-theme-warning)); border-radius: 4px; background: rgba(var(--v-theme-warning), .11); font-size: 13px; }
.classification-explanation { margin: 0; }
.evaluation-error { display: flex; align-items: center; gap: 6px; margin-bottom: 10px; font-size: 13px; }
.evidence { white-space: pre-wrap; overflow-wrap: anywhere; }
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
