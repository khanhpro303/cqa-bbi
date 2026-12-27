<template>
  <div>
    <!-- On a phone an open conversation has the screen to itself. -->
    <ModuleHero v-show="mdAndUp || !selectedConvId" scene="messages" :title="$t('nav_messages')" :description="$t('msg_page_desc')">
      <template #beside>
        <span v-if="conversationStore.total" class="cqa-pill is-quiet messages-total">{{ $t('msg_total', { count: conversationStore.total.toLocaleString(locale) }) }}</span>
      </template>
    </ModuleHero>

    <v-card class="cqa-floating messages-desk" :class="{ 'is-reading': selectedConvId }">
      <!-- Conversation list -->
      <section v-if="mdAndUp || !selectedConvId" class="inbox" data-guide="messages" :aria-label="$t('msg_inbox')">
        <div class="cqa-tools inbox-tools">
          <v-text-field
            v-model="searchQuery"
            :placeholder="$t('msg_search')"
            :aria-label="$t('msg_search')"
            prepend-inner-icon="mdi-magnify"
            clearable
            density="compact"
            variant="outlined"
            hide-details
            @update:model-value="debouncedSearch"
          />
          <v-btn
            class="inbox-tool"
            :class="{ 'is-on': showFilters }"
            icon
            variant="outlined"
            rounded="lg"
            aria-controls="messages-filters"
            :aria-expanded="showFilters"
            :aria-label="foldedFilterCount ? `${$t('filter')} (${foldedFilterCount})` : $t('filter')"
            :title="$t('filter')"
            data-testid="messages-filter-toggle"
            @click="showFilters = !showFilters"
          >
            <v-icon size="20">mdi-filter-variant</v-icon>
            <span v-if="foldedFilterCount" class="inbox-tool__count" aria-hidden="true">{{ foldedFilterCount }}</span>
          </v-btn>
          <v-btn
            v-if="authStore.canEdit('messages')"
            class="inbox-tool"
            icon
            variant="outlined"
            rounded="lg"
            :aria-label="$t('msg_export')"
            :title="$t('msg_export')"
            data-testid="messages-export"
            @click="showExportDialog = true"
          >
            <v-icon size="20">mdi-export</v-icon>
          </v-btn>
        </div>

        <div class="inbox-kinds" role="group" :aria-label="$t('channel_type')">
          <button
            v-for="kind in channelKinds"
            :key="kind.value ?? ''"
            type="button"
            class="inbox-kind"
            :title="kind.title"
            :aria-pressed="(filterChannelType || null) === kind.value"
            @click="filterChannelType = kind.value"
          >
            <span class="inbox-kind__mark" aria-hidden="true">
              <ChannelAvatar v-if="kind.value" :channel-type="kind.value" size="24" />
              <v-icon v-else size="22">mdi-forum-outline</v-icon>
            </span>
            <span class="inbox-kind__name">{{ kind.title }}</span>
          </button>
        </div>

        <v-expand-transition>
          <div v-show="showFilters" id="messages-filters">
            <div class="inbox-filters">
              <ChannelSelect
                v-model="filterChannelId"
                :items="channelOptions"
                :label="$t('msg_channel')"
                clearable
                density="compact"
                variant="outlined"
                hide-details
              />
              <v-select
                v-model="filterEvaluation"
                :items="evaluationFilterOptions"
                :label="$t('evaluate')"
                clearable
                density="compact"
                variant="outlined"
                hide-details
              />
            </div>
          </div>
        </v-expand-transition>

        <div class="inbox-list" :aria-busy="loading">
          <v-progress-linear v-if="loading && filteredConversations.length" class="inbox-progress" indeterminate color="primary" height="2" />
          <v-list v-if="filteredConversations.length > 0" class="pa-2" bg-color="transparent">
            <v-list-item
              v-for="(conv, index) in filteredConversations"
              :key="conv.id"
              :active="selectedConvId === conv.id"
              :aria-current="selectedConvId === conv.id ? 'true' : undefined"
              color="primary"
              rounded="lg"
              class="conversation cqa-glow"
              :style="{ '--index': index }"
              @pointermove="glow"
              @click="openListedConversation(conv.id)"
            >
              <template #prepend>
                <span class="conversation-face">
                  <span v-if="conv.thread_type === 'group'" class="conversation-face__group" :title="$t('msg_group')"><v-icon size="24">mdi-account-group</v-icon></span>
                  <IdentityAvatar v-else :name="conv.customer_name" size="44" />
                  <ChannelAvatar
                    class="conversation-face__channel"
                    :channel-type="conv.channel_type"
                    :channel-id="conv.channel_id"
                    :avatar-url="channelAvatarUrlFor(conv.channel_id, conv.channel_type)"
                    :name="conv.channel_name || conv.customer_name"
                    size="20"
                    variant="badge"
                  />
                </span>
              </template>

              <div class="conversation-line">
                <strong class="conversation-name">{{ conv.customer_name || $t('msg_unknown_customer') }}</strong>
                <time class="conversation-when" :datetime="conv.last_message_at || undefined" :title="conv.last_message_at ? formatTime(conv.last_message_at) : undefined">{{ timeAgo(conv.last_message_at) }}</time>
              </div>
              <div class="conversation-line conversation-about">
                <span class="conversation-channel" :title="conv.channel_name || undefined">{{ conversationSource(conv) }}</span>
                <span
                  v-if="evaluationMap[conv.id]"
                  class="cqa-pill conversation-verdict"
                  :class="evaluationMap[conv.id] === 'PASS' ? 'is-success' : 'is-error'"
                >{{ $t(evaluationMap[conv.id] === 'PASS' ? 'filter_pass' : 'filter_fail') }}</span>
                <span class="conversation-count" :title="`${conv.message_count} ${$t('msg_messages_count')}`">
                  <v-icon size="13" aria-hidden="true">mdi-message-outline</v-icon>{{ conv.message_count }}<span class="d-sr-only"> {{ $t('msg_messages_count') }}</span>
                </span>
              </div>
            </v-list-item>
          </v-list>

          <v-skeleton-loader v-else-if="loading" type="list-item-avatar-two-line@6" color="transparent" role="status" :aria-label="$t('loading')" />

          <div v-else class="cqa-empty">
            <v-icon size="36" aria-hidden="true">{{ filtered ? 'mdi-text-box-search-outline' : 'mdi-message-text-outline' }}</v-icon>
            <span>{{ $t(filtered ? 'msg_empty_filtered' : 'msg_empty_desc') }}</span>
            <v-btn v-if="!filtered && authStore.canView('channels')" variant="tonal" color="primary" size="small" class="text-none" :to="`/${tenantId}/channels`">{{ $t('go_to_channels') }}</v-btn>
          </div>
        </div>

        <footer v-if="conversationStore.total && (filteredConversations.length || totalPages > 1)" class="cqa-foot">
          <span v-if="filteredConversations.length">{{ $t('msg_range', { from: (currentPage - 1) * perPage + 1, to: (currentPage - 1) * perPage + filteredConversations.length, total: conversationStore.total.toLocaleString(locale) }) }}</span>
          <v-pagination v-if="totalPages > 1" v-model="currentPage" :length="totalPages" :total-visible="mdAndUp ? 3 : 5" density="compact" size="small" active-color="primary" />
        </footer>
      </section>

      <!-- The conversation, in the look of the app it comes from -->
      <section v-if="selectedConvId" class="messages-detail-card" :data-platform="chatPlatform" :aria-label="shownConversation?.customer_name || $t('msg_unknown_customer')">
        <v-card-title class="messages-detail-header">
          <v-btn v-if="!mdAndUp" icon="mdi-arrow-left" variant="text" size="small" class="flex-shrink-0" :aria-label="t('back')" :title="t('back')" @click="closeConversation" />
          <span class="conversation-face">
            <span v-if="isGroup" class="conversation-face__group"><v-icon size="24">mdi-account-group</v-icon></span>
            <IdentityAvatar v-else :name="shownConversation?.customer_name" size="44" />
            <ChannelAvatar
              class="conversation-face__channel"
              :channel-type="selectedConvChannelType"
              :channel-id="selectedConvChannelId"
              :avatar-url="selectedConvAvatarUrl"
              :name="selectedConvChannelName || shownConversation?.customer_name"
              size="20"
              variant="badge"
            />
          </span>
          <div class="messages-detail-identity">
            <div class="messages-detail-name text-truncate" :title="shownConversation?.customer_name">
              {{ shownConversation?.customer_name || $t('msg_unknown_customer') }}
            </div>
            <div class="messages-detail-meta">
              <span v-if="selectedConvChannelType" class="messages-detail-platform">
                {{ chatPlatform === 'messenger' ? 'Messenger' : channelTypeLabel(selectedConvChannelType, t) }}
              </span>
              <span v-if="selectedConvChannelName" class="text-truncate" :title="selectedConvChannelName">{{ selectedConvChannelName }}</span>
              <span v-if="shownConversation" class="messages-detail-count">
                {{ shownConversation.message_count }} {{ t('msg_messages_count') }}
              </span>
            </div>
          </div>
          <div class="messages-detail-actions">
            <v-btn icon="mdi-share-variant" variant="text" size="small" :aria-label="t('msg_share_conversation')" :title="t('msg_share_conversation')" @click="shareConversation" />
            <v-btn icon="mdi-download" variant="text" size="small" :aria-label="t('msg_download_conversation')" :title="t('msg_download_conversation')" @click="downloadConversation" />
            <v-btn v-if="mdAndUp" icon="mdi-close" variant="text" size="small" :aria-label="t('msg_close_conversation')" :title="t('msg_close_conversation')" @click="closeConversation" />
          </div>
        </v-card-title>

        <!-- Tabs: Messages | QC | Classification -->
        <v-tabs v-model="detailTab" density="compact" class="messages-detail-tabs">
          <v-tab value="messages">
            <v-icon start size="small">mdi-chat</v-icon>
            {{ t('nav_messages') }}
          </v-tab>
          <v-tab value="qc">
            <v-icon start size="small">mdi-clipboard-check</v-icon>
            {{ $t('evaluate') }}
            <span v-if="qcGroups.length" class="messages-tab-count">{{ qcGroups.length }}</span>
          </v-tab>
          <v-tab value="classification">
            <v-icon start size="small">mdi-tag-multiple</v-icon>
            {{ t('msg_classification') }}
            <span v-if="classGroups.length" class="messages-tab-count">{{ classGroups.length }}</span>
          </v-tab>
        </v-tabs>

        <div class="messages-detail-journey">
          <MessengerJourneyPanel :tenant-id="tenantId" :conversation-id="selectedConvId" />
        </div>

        <!-- Messages tab -->
        <div
          v-if="workSourceRequested && !loadingMessages && detailTab === 'messages'"
          class="messages-work-navigation"
        >
          <v-icon icon="mdi-message-text-clock-outline" size="20" aria-hidden="true" />
          <div class="messages-work-navigation-label" role="status">
            <template v-if="workMessageIds.length">
              <span>{{ t('msg_work_sources') }}</span>
              <span v-if="workMessageIds.length > 1" class="messages-work-position">
                {{ t('msg_work_source_position', { current: workMessageIndex + 1, total: workMessageIds.length }) }}
              </span>
            </template>
            <span v-else>{{ t('msg_work_sources_unavailable') }}</span>
          </div>
          <template v-if="workMessageIds.length > 1">
            <v-btn
              icon="mdi-chevron-up" variant="text" size="small"
              :aria-label="t('msg_work_source_older')" :title="t('msg_work_source_older')"
              :disabled="workMessageIndex >= workMessageIds.length - 1"
              @click="moveWorkMessage(1, $event)"
            />
            <v-btn
              icon="mdi-chevron-down" variant="text" size="small"
              :aria-label="t('msg_work_source_newer')" :title="t('msg_work_source_newer')"
              :disabled="workMessageIndex === 0"
              @click="moveWorkMessage(-1, $event)"
            />
          </template>
        </div>
        <!-- Not on the component itself: a directive there would redraw every message with the page. -->
        <div v-show="detailTab === 'messages'" class="messages-chat">
          <ChatThread
            ref="thread"
            :messages="conversationStore.messages"
            :platform="chatPlatform"
            :loading="loadingMessages"
            :images="authImageCache"
            :work-ids="workMessageSet"
            :active-work-id="activeWorkMessageId"
          />
        </div>

        <!-- QC Evaluation tab -->
        <div v-show="detailTab === 'qc'" class="messages-tab-content" role="region" :aria-label="t('evaluate')" tabindex="0">
          <v-skeleton-loader v-if="loadingEvaluation" type="list-item-avatar-two-line, paragraph" color="transparent" role="status" :aria-label="t('loading')" />
          <div v-else-if="!latestQcSnapshot" class="cqa-empty">
            <v-icon size="36" aria-hidden="true">mdi-clipboard-text-off</v-icon>
            <span>{{ t('msg_qc_empty') }}</span>
          </div>
          <template v-else>
            <QcSnapshotCard
              :key="latestQcSnapshot.jobRunId"
              :snapshot="latestQcSnapshot"
              latest
              :channel="selectedChannel"
              :customer-name="shownConversation?.customer_name"
              :format-time="formatTime"
            >
              <v-btn
                v-if="qcHistory.length > 0"
                size="small"
                variant="text"
                color="primary"
                class="text-none"
                :append-icon="showQcHistory ? 'mdi-chevron-up' : 'mdi-chevron-down'"
                :aria-expanded="showQcHistory"
                @click="showQcHistory = !showQcHistory"
              >
                {{ showQcHistory ? t('msg_qc_history_hide') : t('msg_qc_history_show', { count: qcTimeline.length }) }}
              </v-btn>
            </QcSnapshotCard>
            <v-expand-transition>
              <ol v-if="showQcHistory && qcHistory.length" class="qc-timeline" :aria-label="t('msg_qc_history')">
                <li v-for="snapshot in qcHistory" :key="snapshot.jobRunId">
                  <QcSnapshotCard
                    :snapshot="snapshot"
                    :channel="selectedChannel"
                    :customer-name="shownConversation?.customer_name"
                    :format-time="formatTime"
                  />
                </li>
              </ol>
            </v-expand-transition>
          </template>
        </div>

        <!-- Classification tab -->
        <div v-show="detailTab === 'classification'" class="messages-tab-content" role="region" :aria-label="t('msg_classification')" tabindex="0">
          <v-skeleton-loader v-if="loadingEvaluation" type="list-item-two-line, chip@3" color="transparent" role="status" :aria-label="t('loading')" />
          <div v-else-if="classGroups.length === 0" class="cqa-empty">
            <v-icon size="36" aria-hidden="true">mdi-tag-off</v-icon>
            <span>{{ t('msg_class_empty') }}</span>
          </div>
          <template v-else>
            <article v-for="g in classGroups" :key="g.job_run_id" class="cqa-panel class-card">
              <header>
                <h3>{{ g.job_name }}</h3>
                <time :datetime="g.evaluated_at || undefined">{{ formatTime(g.evaluated_at) }}</time>
              </header>
              <div class="d-flex flex-wrap ga-1">
                <v-chip v-for="tag in getClassTags(g)" :key="tag" size="small" :color="msgTagColor(tag)" variant="tonal">
                  <v-icon start size="small">mdi-tag</v-icon>
                  {{ tag }}
                </v-chip>
                <span v-if="getClassTags(g).length === 0" class="cqa-pill is-quiet">{{ t('msg_class_none') }}</span>
              </div>
              <p v-if="getClassSummary(g)" v-ascii-reveal>{{ getClassSummary(g) }}</p>
            </article>
          </template>
        </div>
      </section>

      <!-- Nothing open yet -->
      <div v-else-if="mdAndUp" class="messages-blank">
        <div class="messages-blank__scene" aria-hidden="true">
          <span v-for="kind in channelTypes" :key="kind.value" class="messages-blank__bubble" :class="`is-${kind.value}`">
            <ChannelAvatar :channel-type="kind.value" size="30" />
            <span class="messages-blank__line" /><span class="messages-blank__line" />
          </span>
        </div>
        <template v-if="filteredConversations.length">
          <strong>{{ $t('msg_pick_title') }}</strong>
          <p>{{ $t('msg_pick_hint') }}</p>
        </template>
      </div>
    </v-card>

    <!-- Export Dialog -->
    <v-dialog v-model="showExportDialog" :aria-label="$t('msg_export')" max-width="480" @after-leave="focusBack">
      <v-card class="cqa-dialog">
        <v-card-title><v-icon icon="mdi-export" aria-hidden="true" />{{ $t('msg_export') }}</v-card-title>
        <v-card-subtitle>{{ $t('msg_export_desc') }}</v-card-subtitle>
        <v-card-text>
          <div class="messages-export">
            <v-text-field v-model="exportFrom" :label="$t('msg_export_from')" type="date" density="compact" variant="outlined" hide-details />
            <v-text-field v-model="exportTo" :label="$t('msg_export_to')" type="date" density="compact" variant="outlined" hide-details />
            <v-select
              v-model="exportFormat"
              class="is-wide"
              :items="[{ title: $t('msg_export_txt'), value: 'txt' }, { title: $t('msg_export_csv'), value: 'csv' }]"
              :label="$t('msg_export_format')"
              density="compact"
              variant="outlined"
              hide-details
            />
            <ChannelSelect
              v-model="exportChannelType"
              class="is-wide"
              :items="[{ title: $t('msg_export_all_channels'), value: '' }, ...channelTypes]"
              :label="$t('msg_channel')"
              density="compact"
              variant="outlined"
              hide-details
            />
          </div>
        </v-card-text>
        <v-card-actions>
          <v-spacer />
          <v-btn variant="text" @click="showExportDialog = false">{{ $t('cancel') }}</v-btn>
          <v-btn color="primary" variant="flat" prepend-icon="mdi-download" :loading="exporting" :disabled="!exportFrom || !exportTo" @click="doExport">{{ $t('msg_export_download') }}</v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>

    <v-snackbar v-model="snackbar" :color="snackColor" timeout="2000">{{ snackText }}</v-snackbar>
  </div>
</template>

<script setup lang="ts">
import { ref, computed, nextTick, onMounted, onUnmounted, useTemplateRef, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { useDisplay } from 'vuetify'
import { useConversationStore, type Conversation } from '../stores/conversations'
import { useChannelStore, type Channel } from '../stores/channels'
import { useAuthStore } from '../stores/auth'
import api from '../api'
import { channelTypeLabel, isZaloOaChannel } from '../utils/channel'
import { useFocusBack } from '../utils/focusBack'
import { glow } from '../utils/glow'
import { buildQcTimeline } from '../utils/qc-evaluation'
import MessengerJourneyPanel from '../components/MessengerJourneyPanel.vue'
import ChannelAvatar from '../components/channels/ChannelAvatar.vue'
import ChannelSelect from '../components/channels/ChannelSelect.vue'
import IdentityAvatar from '../components/channels/IdentityAvatar.vue'
import ChatThread from '../components/messages/ChatThread.vue'
import QcSnapshotCard from '../components/messages/QcSnapshotCard.vue'
import { isImageFile, messageFiles, messageFileUrl } from '../components/messages/messageFiles'
import { exactTime, shortTimeAgo } from '../components/messages/messageTime'
import { qcDeltaLabel, qcVerdictLabel } from '../components/messages/qcLabels'
import { useChannelAvatarRefresh } from '../composables/useChannelAvatarRefresh'
import ModuleHero from '../components/module-hero/ModuleHero.vue'
import { vAsciiReveal } from '../utils/asciiReveal'

const route = useRoute()
const router = useRouter()
const { mdAndUp } = useDisplay()
const conversationStore = useConversationStore()
const channelStore = useChannelStore()
const authStore = useAuthStore()
const { t, locale } = useI18n()

const tenantId = computed(() => route.params.tenantId as string)
const refreshChannelAvatars = computed(() =>
  authStore.canView('channels') &&
  channelStore.channels.some(channel => channel.channel_type === 'personal_zalo_import'),
)
const refreshedChannelAvatarUrl = useChannelAvatarRefresh(tenantId, refreshChannelAvatars)

const loading = ref(true)
const loadingMessages = ref(false)
const selectedConvId = ref<string | null>(null)
const selectedConvChannelId = ref('')
const selectedConvChannelType = ref('')
const selectedConvChannelName = ref('')
const currentPage = ref(1)
const detailTab = ref('messages')
const chatPlatform = computed(() => {
  const channelType = selectedConvChannelType.value
  if (channelType === 'facebook') return 'messenger'
  if (isZaloOaChannel(channelType) || channelType === 'personal_zalo_import') return 'zalo'
  return 'default'
})

const channelById = computed(() => {
  const map: Record<string, Channel> = {}
  for (const ch of channelStore.channels) {
    map[ch.id] = ch
  }
  return map
})

function channelAvatarUrlFor(channelId?: string, channelType?: string): string {
  if (!channelId || (channelType !== 'personal_zalo_import' && channelType !== 'facebook')) return ''
  const listedAvatarUrl = channelById.value[channelId]?.avatar_url || ''
  return channelType === 'personal_zalo_import'
    ? refreshedChannelAvatarUrl(channelId, listedAvatarUrl)
    : listedAvatarUrl
}

const selectedConvAvatarUrl = computed(() =>
  channelAvatarUrlFor(selectedConvChannelId.value, selectedConvChannelType.value),
)

const selectedChannel = computed(() => ({
  id: selectedConvChannelId.value,
  type: selectedConvChannelType.value,
  name: selectedConvChannelName.value,
  avatarUrl: selectedConvAvatarUrl.value,
}))

/** What the header says: the list already knows it while the messages are on their way. */
const shownConversation = computed(() => {
  const loaded = conversationStore.currentConversation
  if (loaded?.id === selectedConvId.value) return loaded
  return conversationStore.conversations.find(conv => conv.id === selectedConvId.value) ?? null
})

const isGroup = computed(() => shownConversation.value?.thread_type === 'group')

// Evaluation state
const loadingEvaluation = ref(false)
const evaluation = ref<any>(null)

// Evaluation map: conversation_id -> verdict (PASS/FAIL)
const evaluationMap = ref<Record<string, string>>({})

async function loadEvaluationMap() {
  try {
    const { data } = await api.get(`/tenants/${tenantId.value}/conversations/evaluated`)
    evaluationMap.value = data || {}
  } catch { /* ignore */ }
}

const filteredConversations = computed(() => conversationStore.conversations)

function shareConversation() {
  const { href } = router.resolve({ path: `/${tenantId.value}/messages`, query: { conv: selectedConvId.value } })
  const url = `${window.location.origin}${href}`
  navigator.clipboard.writeText(url)
  notify(t('msg_link_copied'))
}

async function doExport() {
  exporting.value = true
  try {
    let url = `/tenants/${tenantId.value}/conversations/export?from=${exportFrom.value}&to=${exportTo.value}&format=${exportFormat.value}`
    if (exportChannelType.value) url += `&channel_type=${exportChannelType.value}`
    const { data } = await api.get(url, { responseType: exportFormat.value === 'csv' ? 'text' : 'text' })
    if (data?.error) {
      notify(data.error, 'error')
      return
    }
    const blob = new Blob([data], { type: exportFormat.value === 'csv' ? 'text/csv;charset=utf-8' : 'text/plain;charset=utf-8' })
    const a = document.createElement('a')
    a.href = URL.createObjectURL(blob)
    a.download = `messages_${exportFrom.value}_${exportTo.value}.${exportFormat.value}`
    a.click()
    URL.revokeObjectURL(a.href)
    showExportDialog.value = false
  } catch {
    notify(t('msg_export_failed'), 'error')
  } finally {
    exporting.value = false
  }
}

function downloadConversation() {
  const conv = conversationStore.currentConversation
  const msgs = conversationStore.messages
  if (!conv || !msgs.length) return

  let text = `${t('msg_download_name', { name: conv.customer_name || t('msg_download_unknown') })}\n`
  text += `${t('msg_download_count', { count: msgs.length })}\n`
  text += '─'.repeat(50) + '\n\n'
  for (const m of msgs) {
    const time = new Date(m.sent_at).toLocaleString(locale.value)
    text += `[${time}] ${m.sender_name || m.sender_type}: ${m.content || ''}\n\n`
  }

  // Add evaluation if available
  if (qcTimeline.value.length > 0) {
    text += '─'.repeat(50) + '\n'
    for (const snapshot of qcTimeline.value) {
      text += `${t('evaluate')} (${snapshot.jobName}): ${qcVerdictLabel(snapshot.verdict, t)}`
      if (snapshot.score != null) text += ` · ${snapshot.score}/100`
      if (snapshot.scoreDelta != null) text += ` · ${qcDeltaLabel(snapshot.scoreDelta, t)}`
      text += '\n'
      if (snapshot.review) text += `${t('msg_download_review', { text: snapshot.review })}\n`
    }
  }

  const blob = new Blob([text], { type: 'text/plain;charset=utf-8' })
  const url = URL.createObjectURL(blob)
  const a = document.createElement('a')
  a.href = url
  a.download = `chat-${conv.customer_name || conv.id}.txt`
  a.click()
  URL.revokeObjectURL(url)
}

// Evaluation groups by type
const qcGroups = computed(() => {
  if (!evaluation.value?.groups) return []
  return evaluation.value.groups.filter((g: any) => g.job_type === 'qc_analysis')
})
const qcTimeline = computed(() => buildQcTimeline(qcGroups.value))
const latestQcSnapshot = computed(() => qcTimeline.value[0] || null)
const qcHistory = computed(() => qcTimeline.value.slice(1))
const showQcHistory = ref(false)
const classGroups = computed(() => {
  if (!evaluation.value?.groups) return []
  return evaluation.value.groups.filter((g: any) => g.job_type === 'classification')
})

const MSG_TAG_COLORS = ['#7E57C2', '#1E88E5', '#00897B', '#FB8C00', '#D81B60', '#00ACC1', '#3949AB', '#E64A19', '#7CB342', '#6D4C41']
const allClassTags = computed(() => {
  const tagSet = new Set<string>()
  for (const g of classGroups.value) {
    for (const t of getClassTags(g)) tagSet.add(t)
  }
  return Array.from(tagSet).sort()
})
function msgTagColor(tag: string): string {
  const idx = allClassTags.value.indexOf(tag)
  return idx >= 0 ? MSG_TAG_COLORS[idx % MSG_TAG_COLORS.length] : MSG_TAG_COLORS[0]
}

// Classification group helpers
function getClassTags(g: any): string[] {
  return (g.results || [])
    .filter((r: any) => r.result_type === 'classification_tag')
    .map((r: any) => r.rule_name || r.evidence || '')
    .filter(Boolean)
}
function getClassSummary(g: any): string {
  const ev = g.results?.find((r: any) => r.result_type === 'conversation_evaluation')
  if (!ev?.detail) return ''
  try { return JSON.parse(ev.detail)?.summary ?? '' } catch { return ev?.evidence || '' }
}

const filterChannelType = ref<string | null>(null)
const filterChannelId = ref<string | null>(null)
const filterEvaluation = ref<string | null>(null)
// The channel and the evaluation are folded behind a button, open when a link comes with one.
const showFilters = ref(Boolean(route.query.channel_id))

// Export
const showExportDialog = ref(false)
const focusBack = useFocusBack(() => showExportDialog.value)
const exporting = ref(false)
const exportFormat = ref('txt')
const exportChannelType = ref('')
const exportFrom = ref(new Date(Date.now() - 7 * 86400000).toISOString().slice(0, 10))
const exportTo = ref(new Date().toISOString().slice(0, 10))
const evaluationFilterOptions = computed(() => [
  { title: t('filter_evaluated'), value: 'evaluated' },
  { title: t('filter_not_evaluated'), value: 'not_evaluated' },
  { title: t('filter_pass'), value: 'PASS' },
  { title: t('filter_fail'), value: 'FAIL' },
])
const snackbar = ref(false)
const snackText = ref('')
const snackColor = ref<'success' | 'error'>('success')
function notify(text: string, color: 'success' | 'error' = 'success') {
  snackText.value = text
  snackColor.value = color
  snackbar.value = true
}

const searchQuery = ref('')
const foldedFilterCount = computed(() => [filterChannelId.value, filterEvaluation.value].filter(Boolean).length)
const filtered = computed(() => Boolean(filterChannelType.value || searchQuery.value || foldedFilterCount.value))
const thread = useTemplateRef<InstanceType<typeof ChatThread>>('thread')
const workSourceRequested = ref(false)
const workMessageIds = ref<string[]>([])
const workMessageIndex = ref(0)
const workMessageSet = computed(() => new Set(workMessageIds.value))
const activeWorkMessageId = computed(() => workMessageIds.value[workMessageIndex.value])
let workMessageJumpPending = false
let messagesRequest: AbortController | undefined

async function scrollToWorkMessage(smooth = false) {
  const id = activeWorkMessageId.value
  if (!id) return
  await nextTick()
  if (id !== activeWorkMessageId.value) return
  if (detailTab.value !== 'messages') {
    workMessageJumpPending = true
    return
  }
  if (thread.value?.showWorkMessage(smooth)) workMessageJumpPending = false
}

async function moveWorkMessage(step: number, event: MouseEvent) {
  const index = workMessageIndex.value + step
  if (index < 0 || index >= workMessageIds.value.length) return
  workMessageIndex.value = index
  if (event.detail === 0 && (index === 0 || index === workMessageIds.value.length - 1)) {
    // Keep keyboard users in the controls when the button they just pressed becomes disabled.
    const button = event.currentTarget as HTMLElement | null
    const other = step > 0 ? button?.nextElementSibling : button?.previousElementSibling
    await nextTick()
    if (other instanceof HTMLElement) other.focus({ preventScroll: true })
  }
  void scrollToWorkMessage(true)
}

watch(detailTab, tab => {
  if (tab === 'messages' && workMessageJumpPending) void scrollToWorkMessage()
})

const perPage = 9

const channelTypes = computed(() => ['facebook', 'zalo_oa', 'personal_zalo_import'].map(type => ({
  title: channelTypeLabel(type, t), value: type, channel_type: type,
})))
/** The same types as tiles that filter: a fanpage goes by the name of its chat app. */
const channelKinds = computed(() => [
  { title: t('all'), value: null },
  ...channelTypes.value.map(({ title, value }) => ({ title: value === 'facebook' ? 'Messenger' : title, value })),
])

const channelOptions = computed(() => {
  let filtered = channelStore.channels
  if (filterChannelType.value) {
    filtered = filtered.filter(c => c.channel_type === filterChannelType.value)
  }
  return filtered.map(c => ({ title: c.name, value: c.id, channel_type: c.channel_type, avatar_url: channelAvatarUrlFor(c.id, c.channel_type) }))
})

const totalPages = computed(() => Math.ceil(conversationStore.total / perPage))

let searchTimeout: ReturnType<typeof setTimeout> | null = null
function debouncedSearch() {
  if (searchTimeout) clearTimeout(searchTimeout)
  searchTimeout = setTimeout(() => {
    currentPage.value = 1
    loadConversations()
  }, 300)
}

function conversationFilterParams(): Record<string, string> {
  const params: Record<string, string> = {}
  if (filterChannelType.value) params.channel_type = filterChannelType.value
  if (filterChannelId.value) params.channel_id = filterChannelId.value
  if (searchQuery.value) params.search = searchQuery.value
  if (filterEvaluation.value) params.evaluation = filterEvaluation.value
  return params
}

async function loadConversations() {
  loading.value = true
  try {
    const params: Record<string, string | number> = {
      page: currentPage.value,
      per_page: perPage,
      ...conversationFilterParams(),
    }

    await conversationStore.fetchConversations(tenantId.value, params)
  } finally {
    loading.value = false
  }
}

async function selectConversation(convId: string, tab?: string, workId?: string) {
  messagesRequest?.abort()
  const request = new AbortController()
  messagesRequest = request
  workSourceRequested.value = Boolean(workId)
  workMessageIds.value = []
  workMessageIndex.value = 0
  workMessageJumpPending = false
  selectedConvId.value = convId
  showQcHistory.value = false
  detailTab.value = workId ? 'messages' : tab === 'evaluation' ? 'qc' : tab === 'classification' ? 'classification' : 'messages'
  const conv = conversationStore.conversations.find(c => c.id === convId)
  if (conv) {
    selectedConvChannelId.value = conv.channel_id || ''
    selectedConvChannelType.value = conv.channel_type
    selectedConvChannelName.value = conv.channel_name || ''
  } else {
    selectedConvChannelId.value = ''
    selectedConvChannelType.value = ''
    selectedConvChannelName.value = ''
  }

  loadingMessages.value = true
  loadingEvaluation.value = true
  evaluation.value = null
  try {
    const sourceIds = await conversationStore.fetchMessages(tenantId.value, convId, workId, request.signal)
    if (request.signal.aborted) return
    workMessageIds.value = [...sourceIds].reverse()
    if (!selectedConvChannelId.value && conversationStore.currentConversation?.channel_id) {
      const ch = channelById.value[conversationStore.currentConversation.channel_id]
      selectedConvChannelId.value = conversationStore.currentConversation.channel_id
      if (ch) {
        selectedConvChannelType.value = ch.channel_type
        selectedConvChannelName.value = ch.name
      }
    }
  } catch {
    if (!request.signal.aborted) {
      conversationStore.messages = []
      conversationStore.currentConversation = null
    }
  } finally {
    if (!request.signal.aborted) loadingMessages.value = false
  }
  if (request.signal.aborted) return
  void scrollToWorkMessage()

  // Load evaluation in background
  try {
    const { data } = await api.get(`/tenants/${tenantId.value}/conversations/${convId}/evaluations`, { signal: request.signal })
    if (!request.signal.aborted) evaluation.value = data
  } catch {
    // The conversation remains available when evaluation is unavailable.
  } finally {
    if (!request.signal.aborted) loadingEvaluation.value = false
  }
}

function clearConversationLink() {
  if (!route.query.conv && !route.query.tab && !route.query.work) return
  const query = { ...route.query }
  delete query.conv
  delete query.tab
  delete query.work
  void router.replace({ query })
}

function openListedConversation(convId: string) {
  if (route.query.work) clearConversationLink()
  void selectConversation(convId)
}

function closeConversation() {
  messagesRequest?.abort()
  workSourceRequested.value = false
  workMessageIds.value = []
  selectedConvId.value = null
  detailTab.value = 'messages'
  evaluation.value = null
  showQcHistory.value = false
  clearConversationLink()
}

function conversationSource(conv: Conversation): string {
  return [channelTypeLabel(conv.channel_type, t), conv.channel_name].filter(Boolean).join(' · ')
}
const formatTime = (value: string | null | undefined) => exactTime(value, locale.value)
const timeAgo = (value: string | null) => shortTimeAgo(value, locale.value)

// Auth image loading: fetch with JWT header, create blob URL
const authImageCache = ref<Record<string, string>>({})

async function loadAuthImage(url: string) {
  if (!url || authImageCache.value[url]) return
  // For external URLs (not /api/), load directly
  if (!url.startsWith('/api/')) {
    authImageCache.value[url] = url
    return
  }
  authImageCache.value[url] = 'loading'
  try {
    const token = localStorage.getItem('cqa_access_token')
    const resp = await fetch(url, {
      headers: token ? { 'Authorization': `Bearer ${token}` } : {},
    })
    if (resp.ok) {
      const blob = await resp.blob()
      authImageCache.value[url] = URL.createObjectURL(blob)
    } else {
      delete authImageCache.value[url] // allow retry
    }
  } catch {
    delete authImageCache.value[url] // allow retry
  }
}

// Load auth images when messages change
watch(() => conversationStore.messages, (messages) => {
  for (const msg of messages ?? []) {
    for (const file of messageFiles(msg.attachments)) {
      const url = isImageFile(file) && messageFileUrl(file)
      if (url) loadAuthImage(url)
    }
  }
}, { immediate: true })

onUnmounted(() => {
  messagesRequest?.abort()
  // Cleanup blob URLs to prevent memory leaks
  for (const blobUrl of Object.values(authImageCache.value)) {
    if (blobUrl && blobUrl.startsWith('blob:')) URL.revokeObjectURL(blobUrl)
  }
})

watch(currentPage, () => loadConversations())
watch(filterChannelType, () => {
  currentPage.value = 1
  filterChannelId.value = null
  loadConversations()
})
watch(filterChannelId, () => {
  currentPage.value = 1
  loadConversations()
})

watch(filterEvaluation, () => {
  currentPage.value = 1
  loadConversations()
})

let deepLinksReady = false
watch([() => route.query.conv, () => route.query.tab, () => route.query.work], ([convId, tab, workId]) => {
  if (!deepLinksReady) return
  if (typeof convId === 'string') {
    void selectConversation(convId, typeof tab === 'string' ? tab : undefined, typeof workId === 'string' ? workId : undefined)
  } else if (workSourceRequested.value) {
    closeConversation()
  }
})

onMounted(async () => {
  // Reset pagination state
  currentPage.value = 1
  conversationStore.total = 0

  // Pre-fill filter from query params (e.g. from channels page)
  if (route.query.channel_id) {
    filterChannelId.value = route.query.channel_id as string
  }

  // Staff who read messages may not see the channel list: it only fills a filter.
  try {
    if (authStore.canView('channels')) await channelStore.fetchChannels(tenantId.value)
  } catch (cause) {
    loading.value = false
    throw cause
  }
  await loadConversations()
  await loadEvaluationMap()

  // Auto-select conversation from query param (deep link)
  const { conv: convId, tab, work: workId } = route.query
  deepLinksReady = true
  if (typeof convId === 'string') {
    const sameLink = () => route.query.conv === convId && route.query.tab === tab && route.query.work === workId
    try {
      // Find this conversation inside the same filtered list currently shown.
      const { data } = await api.get(`/tenants/${tenantId.value}/conversations/${convId}/page`, {
        params: { per_page: perPage, ...conversationFilterParams() },
      })
      if (sameLink() && data?.page && data.page !== currentPage.value) {
        currentPage.value = data.page
        await loadConversations()
      }
    } catch { /* fallback: stay on page 1 */ }
    if (sameLink()) {
      void selectConversation(convId, typeof tab === 'string' ? tab : undefined, typeof workId === 'string' ? workId : undefined)
    }
  }
})
</script>

<style scoped>
.messages-total { font-variant-numeric: tabular-nums; }

/* One card, two panes: the list and what it opens. It takes the height the window has
   left under the title, and each pane scrolls on its own. */
.messages-desk {
  display: grid;
  grid-template: minmax(0, 1fr) / clamp(272px, 34%, 400px) minmax(0, 1fr);
  block-size: max(560px, 100dvh - var(--v-layout-top, 0px) - 248px);
  margin-bottom: 0;
}

/* ---------- The list ---------- */
.inbox {
  container: inbox / inline-size;
  display: flex;
  flex-direction: column;
  min-block-size: 0;
  min-inline-size: 0;
  border-inline-end: 1px solid var(--cqa-line);
}
.inbox-tools { flex: none; gap: 8px; padding: 14px 14px 8px; }
.inbox-tool.v-btn { position: relative; flex: none; inline-size: 40px; color: var(--cqa-muted); }
.inbox-tool.is-on { border-color: rgba(var(--v-theme-primary), 0.4); background: rgba(var(--v-theme-primary), 0.08); color: rgb(var(--v-theme-primary)); }
.inbox-tool__count {
  position: absolute;
  inset-block-start: -7px;
  inset-inline-end: -7px;
  min-inline-size: 18px;
  padding-inline: 5px;
  border-radius: 9px;
  background: rgb(var(--v-theme-primary));
  color: rgb(var(--v-theme-on-primary));
  font-size: 0.6875rem;
  font-weight: 700;
  line-height: 18px;
}

.inbox-kinds {
  display: grid;
  flex: none;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  padding-inline: 8px;
  border-block-end: 1px solid var(--cqa-line);
}
.inbox-kind {
  position: relative;
  display: grid;
  justify-items: center;
  gap: 3px;
  min-inline-size: 0;
  padding: 6px 2px 10px;
  border: 0;
  border-radius: 10px 10px 0 0;
  background: none;
  color: var(--cqa-muted);
  font: inherit;
  font-size: 0.75rem;
  line-height: 1.3;
  cursor: pointer;
  transition: color 0.2s ease, background-color 0.2s ease;
}
.inbox-kind::after {
  content: '';
  position: absolute;
  inset: auto 16% 0;
  block-size: 3px;
  border-radius: 3px 3px 0 0;
  background: rgb(var(--v-theme-primary));
  transform: scaleX(0);
  transition: transform 0.25s cubic-bezier(0.2, 0.8, 0.2, 1);
}
.inbox-kind:hover { background: var(--cqa-tint); }
.inbox-kind[aria-pressed='true'] { color: rgb(var(--v-theme-on-surface)); font-weight: 650; }
.inbox-kind[aria-pressed='true']::after { transform: none; }
.inbox-kind:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: -2px; }
.inbox-kind__mark { display: grid; place-items: center; block-size: 28px; transition: transform 0.25s cubic-bezier(0.2, 0.8, 0.2, 1); }
.inbox-kind:hover .inbox-kind__mark, .inbox-kind[aria-pressed='true'] .inbox-kind__mark { transform: scale(1.08); }
.inbox-kind__name { max-inline-size: 100%; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }

.inbox-filters {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(200px, 100%), 1fr));
  gap: 10px;
  padding: 12px 14px;
  border-block-end: 1px solid var(--cqa-line);
  background: var(--cqa-tint);
}
.inbox-filters > * { min-inline-size: 0; }

.inbox-list { position: relative; flex: 1 1 0; min-block-size: 0; overflow-y: auto; overscroll-behavior: contain; }
.inbox-list > .v-list { overflow: visible; }
.inbox-progress.v-progress-linear { position: sticky; inset-block-start: 0; z-index: 1; margin-block-end: -2px; }
.inbox > .cqa-foot { flex: none; padding: 6px 6px 6px 16px; }
/* No room for page numbers beside the range: previous, this page, next. */
@container inbox (max-width: 430px) {
  .cqa-foot :deep(.v-pagination__item:not(.v-pagination__item--is-active)) { display: none; }
}

.conversation.v-list-item { min-block-size: 64px; padding: 9px 12px 9px 10px; }
.conversation + .conversation { margin-block-start: 2px; }
.conversation.v-list-item--active { box-shadow: inset 3px 0 0 rgb(var(--v-theme-primary)); }
.conversation :deep(.v-list-item__spacer) { display: none; }
.conversation-face { position: relative; display: grid; flex: none; margin-inline-end: 12px; }
.conversation-face__group {
  display: grid;
  place-items: center;
  inline-size: 44px;
  aspect-ratio: 1;
  border-radius: 50%;
  background: color-mix(in srgb, rgb(var(--v-theme-info)) 14%, rgb(var(--v-theme-surface)));
  color: color-mix(in srgb, rgb(var(--v-theme-info)) 62%, rgb(var(--v-theme-on-surface)));
}
.conversation-face__channel { position: absolute; inset: auto -4px -2px auto; box-shadow: 0 0 0 2px rgb(var(--v-theme-surface)); }
.conversation-line { display: flex; align-items: center; gap: 8px; min-inline-size: 0; }
.conversation-name { flex: 1; min-inline-size: 0; overflow: hidden; font-size: 0.9063rem; font-weight: 600; line-height: 1.45; text-overflow: ellipsis; white-space: nowrap; }
.conversation-when, .conversation-count { flex: none; color: var(--cqa-muted); font-size: 0.75rem; font-variant-numeric: tabular-nums; }
.conversation-about { margin-block-start: 2px; color: var(--cqa-muted); font-size: 0.8125rem; line-height: 1.45; }
.conversation-channel { flex: 1; min-inline-size: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.conversation-verdict { flex: none; min-height: 20px; padding: 1px 8px; font-size: 0.6875rem; }
.conversation-count { display: inline-flex; align-items: center; gap: 3px; }

/* ---------- The conversation ---------- */
/* One set of colors for each app, for the header here and the messages in ChatThread.vue. */
.messages-detail-card {
  --thread-bg: rgb(var(--v-theme-background));
  --thread-text: rgb(var(--v-theme-on-surface));
  --thread-muted: rgba(var(--v-theme-on-surface), 0.72);
  --thread-accent: var(--thread-text);
  --thread-tint: rgba(var(--v-theme-on-surface), 0.08);
  --thread-divider: var(--thread-tint);
  --thread-divider-text: var(--thread-muted);
  --bubble-in: rgb(var(--v-theme-surface));
  --bubble-out: rgba(var(--v-theme-primary), 0.12);
  --bubble-out-text: var(--thread-text);
  --bubble-border: rgba(var(--v-theme-on-surface), 0.10);
  --bubble-radius: 13px;
  --bubble-join: 6px;
  --head-bg: rgb(var(--v-theme-surface));
  --head-text: rgb(var(--v-theme-on-surface));
  --head-muted: var(--cqa-muted);
  --head-accent: var(--thread-accent);
  --head-pill: var(--thread-tint);
  container: conversation / inline-size;
  display: flex;
  flex-direction: column;
  min-block-size: 0;
  min-inline-size: 0;
}
.messages-detail-card[data-platform='messenger'] {
  --thread-bg: rgb(var(--v-theme-surface));
  --thread-muted: #65676b;
  --thread-accent: #0866e0;
  --thread-tint: #e7f1ff;
  --thread-divider: transparent;
  --bubble-in: #f0f2f5;
  --bubble-out: linear-gradient(180deg, #1b74e4, #0b5fd0);
  --bubble-out-text: #fff;
  --bubble-border: transparent;
  --bubble-radius: 18px;
  --bubble-join: 4px;
}
.messages-detail-card[data-platform='zalo'] {
  --thread-bg: linear-gradient(180deg, #e9f0f8, #dfe9f3);
  --thread-text: #081c36;
  --thread-muted: #53647d;
  --thread-accent: #0055cc;
  --thread-tint: #e3eeff;
  --thread-divider: #5f7089;
  --thread-divider-text: #fff;
  --bubble-in: #fff;
  --bubble-out: #dbebff;
  --bubble-border: rgba(8, 28, 54, 0.05);
  --bubble-radius: 10px;
  --bubble-join: 10px;
}
.v-theme--dark .messages-detail-card[data-platform='messenger'] {
  --thread-muted: #b0b3b8;
  --thread-accent: #7cb8ff;
  --thread-tint: #203855;
  --bubble-in: #303338;
}
.v-theme--dark .messages-detail-card[data-platform='zalo'] {
  --thread-bg: linear-gradient(180deg, #1a2430, #151d27);
  --thread-text: #e6edf7;
  --thread-muted: #b9c8dc;
  --thread-accent: #a9cfff;
  --thread-tint: #233a55;
  --thread-divider: #33414f;
  --thread-divider-text: #d5dfeb;
  --bubble-in: #253040;
  --bubble-out: #1b4a80;
  --bubble-border: rgba(255, 255, 255, 0.05);
}

.messages-detail-header {
  display: flex;
  flex: none;
  align-items: center;
  gap: 4px;
  min-inline-size: 0;
  padding: 10px 10px 10px 16px;
  background: var(--head-bg);
  color: var(--head-text);
  letter-spacing: normal;
}
.messages-detail-header .conversation-face__channel { box-shadow: 0 0 0 2px var(--head-ring, rgb(var(--v-theme-surface))); }
.messages-detail-identity { flex: 1; min-inline-size: 0; }
.messages-detail-name { font-size: 1.0313rem; font-weight: 700; line-height: 1.35; }
.messages-detail-meta { display: flex; align-items: center; gap: 6px; margin-block-start: 2px; color: var(--head-muted); font-size: 0.75rem; font-weight: 400; line-height: 1.4; }
.messages-detail-platform { flex: none; padding: 2px 8px; border-radius: 999px; background: var(--head-pill); color: var(--head-accent); font-weight: 650; }
.messages-detail-count { flex: none; }
@container conversation (max-width: 440px) { .messages-detail-count { display: none; } }
.messages-detail-count::before { margin-inline-end: 6px; content: '·'; }
.messages-detail-actions { display: flex; flex: none; align-items: center; color: var(--head-accent); }

.messages-detail-tabs { flex: none; padding-inline: 8px; border-block-end: 1px solid var(--cqa-line); background: rgb(var(--v-theme-surface)); }
.messages-detail-tabs :deep(.v-tab) { letter-spacing: normal; text-transform: none; }
.messages-detail-tabs :deep(.v-tab--selected) { color: var(--thread-accent); }
.messages-tab-count { min-inline-size: 18px; margin-inline-start: 6px; padding-inline: 6px; border-radius: 9px; background: var(--thread-tint); color: var(--thread-accent); font-size: 0.6875rem; font-weight: 700; line-height: 18px; text-align: center; }

.messages-chat { display: contents; }
.messages-detail-journey { flex: none; max-block-size: 36%; overflow: auto; overscroll-behavior: contain; }
.messages-tab-content {
  display: grid;
  flex: 1 1 0;
  align-content: start;
  gap: 12px;
  min-block-size: 0;
  min-inline-size: 0;
  overflow-y: auto;
  overscroll-behavior-y: contain;
  padding: 16px;
}
.messages-tab-content > * { min-inline-size: 0; }
.messages-tab-content:focus-visible { outline: 2px solid var(--thread-accent); outline-offset: -2px; }

.messages-work-navigation {
  display: flex;
  flex: none;
  align-items: center;
  gap: 8px;
  padding: 4px 16px;
  border-block-end: 1px solid var(--cqa-line);
  background: var(--thread-tint);
  color: var(--thread-text);
  font-size: 0.8125rem;
}
.messages-work-navigation-label { display: flex; flex: 1; flex-wrap: wrap; align-items: baseline; gap: 0 8px; padding-block: 4px; }
.messages-work-position { color: var(--thread-muted); font-variant-numeric: tabular-nums; }

/* ---------- Evaluation and classification ---------- */
.qc-timeline { display: grid; gap: 12px; margin: 0; padding: 0; list-style: none; }
.qc-timeline > li { position: relative; padding-inline-start: 24px; }
.qc-timeline > li::before { content: ''; position: absolute; inset: 0 auto -12px 7px; inline-size: 2px; background: rgba(var(--v-theme-primary), 0.22); }
.qc-timeline > li:last-child::before { inset-block-end: 0; }
.qc-timeline > li::after {
  content: '';
  position: absolute;
  inset: 26px auto auto 2px;
  box-sizing: border-box;
  inline-size: 12px;
  block-size: 12px;
  border: 3px solid rgb(var(--v-theme-surface));
  border-radius: 50%;
  background: rgb(var(--v-theme-primary));
  box-shadow: 0 0 0 1px rgba(var(--v-theme-primary), 0.35);
}
.class-card { display: grid; gap: 10px; padding: 14px 16px; }
.class-card header { display: flex; flex-wrap: wrap; align-items: baseline; gap: 2px 12px; }
.class-card h3 { flex: 1; min-inline-size: 0; margin: 0; font-size: 0.9375rem; font-weight: 650; line-height: 1.4; }
.class-card time { color: var(--cqa-muted); font-size: 0.75rem; font-variant-numeric: tabular-nums; }
.class-card p { margin: 0; font-size: 0.875rem; line-height: 1.55; overflow-wrap: anywhere; }

/* ---------- Nothing open yet ---------- */
.messages-blank {
  display: grid;
  place-content: center;
  justify-items: center;
  gap: 6px;
  min-inline-size: 0;
  padding: 32px;
  background: radial-gradient(56% 46% at 50% 42%, rgba(var(--v-theme-info), 0.12), transparent 72%), var(--cqa-tint);
  text-align: center;
}
.messages-blank strong { margin-block-start: 22px; font-size: 1.0625rem; font-weight: 650; line-height: 1.4; }
.messages-blank p { max-inline-size: 340px; margin: 0; color: var(--cqa-muted); font-size: 0.875rem; line-height: 1.5; text-wrap: balance; }
.messages-blank__scene { position: relative; inline-size: 250px; block-size: 168px; }
.messages-blank__bubble {
  position: absolute;
  display: grid;
  grid-template: 1fr 1fr / auto 1fr;
  align-items: center;
  gap: 6px 10px;
  inline-size: 168px;
  padding: 10px 14px 10px 10px;
  border: 1px solid var(--cqa-line);
  border-radius: 20px 20px 20px 6px;
  background: rgb(var(--v-theme-surface));
  box-shadow: var(--cqa-shadow-float);
}
.messages-blank__bubble > :first-child { grid-row: 1 / -1; }
.messages-blank__bubble.is-facebook { inset: 0 auto auto 0; }
.messages-blank__bubble.is-zalo_oa { inset: 58px 0 auto auto; border-radius: 20px 20px 6px 20px; }
.messages-blank__bubble.is-personal_zalo_import { inset: 116px auto auto 18px; }
.messages-blank__line { inline-size: 100%; block-size: 7px; border-radius: 4px; background: rgba(var(--v-theme-on-surface), 0.12); }
.messages-blank__line:last-child { inline-size: 62%; background: rgba(var(--v-theme-on-surface), 0.07); }

.messages-export { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 14px 12px; }
.messages-export .is-wide { grid-column: 1 / -1; }

/* ---------- A phone or a small tablet: one pane at a time ---------- */
@media (max-width: 839.98px) {
  .messages-desk { display: block; block-size: auto; overflow: clip; }
  .inbox { border: 0; }
  .inbox-list { flex: none; overflow: visible; }
  /* The open conversation fills the screen under the top bar. */
  .messages-desk.is-reading { display: flex; block-size: max(320px, 100dvh - var(--v-layout-top, 48px) - 16px); margin: -8px; }
  .messages-detail-card { flex: 1; }
  .messages-detail-header { padding-inline: 6px 4px; }
  /* On a phone Zalo wears its blue. */
  .messages-detail-card[data-platform='zalo'] {
    --head-bg: linear-gradient(100deg, #0062e6, #0a56c9);
    --head-ring: #0062e6;
    --head-text: #fff;
    --head-muted: #fff;
    --head-accent: #fff;
    --head-pill: rgba(0, 0, 0, 0.18);
  }
}
@media (max-width: 599.98px) {
  .messages-detail-tabs :deep(.v-tab .v-icon) { display: none; }
  .messages-tab-content { padding: 12px; }
}

@media (prefers-reduced-motion: no-preference) {
  .conversation { animation: conversation-in 0.4s cubic-bezier(0.2, 0.8, 0.2, 1) backwards; animation-delay: calc(var(--index) * 30ms); }
  .conversation-face > :first-child { transition: transform 0.25s cubic-bezier(0.2, 0.8, 0.2, 1); }
  .conversation:hover .conversation-face > :first-child { transform: scale(1.05); }
  .messages-blank__bubble { animation: blank-in 0.5s cubic-bezier(0.2, 0.9, 0.3, 1.2) backwards; }
  .messages-blank__bubble.is-zalo_oa { animation-delay: 0.12s; }
  .messages-blank__bubble.is-personal_zalo_import { animation-delay: 0.24s; }
}
@keyframes conversation-in { from { opacity: 0; transform: translateY(10px); } }
@keyframes blank-in { from { opacity: 0; transform: scale(0.8); } }
@media (prefers-reduced-motion: reduce) {
  .inbox-kind, .inbox-kind::after, .inbox-kind__mark { transition: none; }
}
</style>
