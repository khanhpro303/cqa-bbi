<template>
  <div>
    <ModuleHero scene="chat-memory" :title="$t('nav_chat_memory')" :description="$t('cm_page_desc')" />

    <v-tabs v-model="tab" class="mb-4" color="primary" show-arrows>
      <v-tab v-if="canCases" value="cases" data-testid="tab-cases">{{ $t('cm_tab_cases') }}</v-tab>
      <v-tab v-if="canInternalWork" value="internal-work" data-testid="tab-internal-work">{{ $t('cm_tab_internal_work') }}</v-tab>
      <v-tab v-if="canMessages" value="profiles" data-testid="tab-profiles">{{ $t('cm_tab_profiles') }}</v-tab>
      <v-tab v-if="canMessages" value="sessions" data-testid="tab-sessions">{{ $t('cm_tab_sessions') }}</v-tab>
      <v-tab v-if="canRecommendations" value="recommendations" data-testid="tab-recommendations">{{ $t('cm_tab_recommendations') }}</v-tab>
    </v-tabs>

    <!-- Complaint cases -->
    <v-card v-if="tab === 'cases' && canCases" class="pa-3 pa-md-4" data-guide="cases">
      <div v-if="complaintView === 'list'" class="d-flex justify-end mb-3">
        <v-btn-toggle v-model="complaintView" mandatory density="compact" variant="outlined" color="primary">
          <v-btn value="board" prepend-icon="mdi-view-column-outline">Kanban</v-btn>
          <v-btn value="list" prepend-icon="mdi-format-list-bulleted">Danh sách</v-btn>
        </v-btn-toggle>
      </div>
      <ManagedInternalWorkBoard
        v-if="complaintView === 'board'"
        :tenant-id="tenantId"
        case-kind="complaint"
        :can-move-cards="canEditCases"
        :can-delete="canDeleteCases"
        :deleted-session-id="deletedSessionId"
        @open-session="openSessionById"
        @open-conversation="openConversation"
      >
        <template #view-switch>
          <v-btn-toggle v-model="complaintView" mandatory density="compact" variant="outlined" color="primary" class="internal-work-view-switch">
            <v-btn value="board" aria-label="Kanban"><v-icon>mdi-view-column-outline</v-icon><span class="d-none d-sm-inline ml-2">Kanban</span></v-btn>
            <v-btn value="list" aria-label="Danh sách"><v-icon>mdi-format-list-bulleted</v-icon><span class="d-none d-sm-inline ml-2">Danh sách</span></v-btn>
          </v-btn-toggle>
        </template>
      </ManagedInternalWorkBoard>
      <CasesPanel v-else :tenant-id="tenantId" :can-delete="canDeleteCases" :deleted-session-id="deletedSessionId" @open-session="openSessionById" @open-conversation="openConversation" />
    </v-card>

    <v-card v-if="tab === 'internal-work' && canInternalWork" class="pa-3 pa-md-4" data-guide="work">
      <div v-if="internalWorkView === 'list'" class="d-flex justify-end mb-3">
        <v-btn-toggle v-model="internalWorkView" mandatory density="compact" variant="outlined" color="primary">
          <v-btn value="board" prepend-icon="mdi-view-column-outline">Kanban</v-btn>
          <v-btn value="list" prepend-icon="mdi-format-list-bulleted">Danh sách</v-btn>
        </v-btn-toggle>
      </div>
      <ManagedInternalWorkBoard
        v-show="internalWorkView === 'board'"
        :tenant-id="tenantId"
        :can-delete="isAdmin"
        :can-open-source="canMessages"
        :deleted-case-id="workDeletedFromList"
        :deleted-session-id="deletedSessionId"
        @deleted="workDeletedFromBoard = $event"
        @open-session="openSessionById"
        @open-conversation="openConversation"
      >
        <template #view-switch>
          <v-btn-toggle v-model="internalWorkView" mandatory density="compact" variant="outlined" color="primary" class="internal-work-view-switch">
            <v-btn value="board" aria-label="Kanban"><v-icon>mdi-view-column-outline</v-icon><span class="d-none d-sm-inline ml-2">Kanban</span></v-btn>
            <v-btn value="list" aria-label="Danh sách"><v-icon>mdi-format-list-bulleted</v-icon><span class="d-none d-sm-inline ml-2">Danh sách</span></v-btn>
          </v-btn-toggle>
        </template>
      </ManagedInternalWorkBoard>
      <CasesPanel
        v-show="internalWorkView === 'list'"
        :tenant-id="tenantId"
        case-kind="internal_work"
        :can-manage-assignees="isAdmin"
        :can-delete="isAdmin"
        :deleted-case-id="workDeletedFromBoard"
        @deleted="workDeletedFromList = $event"
        :can-open-source="canMessages"
        :initial-case-id="internalWorkCaseId"
        :initial-attachment-id="internalWorkAttachmentId"
        :deleted-session-id="deletedSessionId"
        @open-session="openSessionById"
        @open-conversation="openConversation"
      />
    </v-card>

    <!-- Profiles -->
    <v-card v-if="tab === 'profiles'" class="pa-4">
      <v-row dense class="mb-2">
        <v-col cols="12" md="6">
          <v-text-field
            v-model="profileQuery"
            :label="$t('cm_search_profiles')"
            prepend-inner-icon="mdi-magnify"
            density="compact"
            clearable
            hide-details
            @update:model-value="debouncedProfiles"
          />
        </v-col>
        <v-col cols="12" md="3">
          <v-select v-model="profileType" :items="subjectTypeOptions" :label="$t('cm_subject_type')" density="compact" hide-details @update:model-value="loadProfiles(1)" />
        </v-col>
        <v-col cols="12" md="3">
          <ChannelSelect v-model="profileChannel" :items="channelOptions" :label="$t('cm_channel')" density="compact" hide-details data-testid="profile-channel-filter" @update:model-value="loadProfiles(1)" />
        </v-col>
      </v-row>
      <div style="overflow-x: auto; -webkit-overflow-scrolling: touch;">
        <v-table density="comfortable" hover style="min-width: 600px;">
        <thead>
          <tr>
            <th>{{ $t('cm_customer') }}</th>
            <th>{{ $t('cm_subject_type') }}</th>
            <th>{{ $t('cm_channel') }}</th>
            <th class="text-right">{{ $t('cm_sessions_count') }}</th>
            <th>{{ $t('cm_last_session') }}</th>
            <th>{{ $t('cm_card') }}</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="p in profiles" :key="p.id" class="cursor-pointer" @click="openProfile(p)">
            <td>
              <div class="font-weight-medium">{{ p.customer_name || p.subject_id }}</div>
            <div v-if="customerCodes(p).length" class="text-caption text-medium-emphasis code-list">{{ customerCodes(p).join(', ') }}</div>
            </td>
            <td>{{ p.subject_type === 'group' ? $t('cm_group_chat') : $t('cm_direct_chat') }}</td>
            <td><ChannelBadge :kind="p.channel_kind" :channel-id="p.channel_id" :name="p.channel_name" /></td>
            <td class="text-right">{{ p.sessions_count }}</td>
            <td>{{ formatDateTime(p.last_session_at) }}</td>
            <td class="card-cell">{{ p.card }}</td>
          </tr>
          <tr v-if="!loadingProfiles && profiles.length === 0">
            <td colspan="6" class="text-center text-medium-emphasis py-6">{{ $t('cm_no_profiles') }}</td>
          </tr>
        </tbody>
        </v-table>
      </div>
      <div class="d-flex justify-end mt-2">
        <v-pagination v-if="profileTotal > perPage" v-model="profilePage" :length="Math.ceil(profileTotal / perPage)" density="compact" @update:model-value="loadProfiles" />
      </div>
    </v-card>

    <!-- Sessions -->
    <v-card v-if="tab === 'sessions'" class="pa-4">
      <v-row dense class="mb-2">
        <v-col cols="12" md="4">
          <v-text-field
            v-model="sessionQuery"
            :label="$t('cm_search_sessions')"
            prepend-inner-icon="mdi-magnify"
            density="compact"
            clearable
            hide-details
            data-testid="session-search"
            @update:model-value="debouncedSessions"
          />
        </v-col>
        <v-col cols="12" md="2">
          <v-select v-model="issueFilter" :items="issueOptions" :label="$t('cm_issue_filter')" density="compact" hide-details data-testid="issue-filter" @update:model-value="loadSessions(1)" />
        </v-col>
        <v-col cols="12" md="2">
          <v-select v-model="statusFilter" :items="statusOptions" :label="$t('cm_status')" density="compact" hide-details @update:model-value="loadSessions(1)" />
        </v-col>
        <v-col cols="12" md="2">
          <ChannelSelect v-model="sessionChannel" :items="channelOptions" :label="$t('cm_channel')" density="compact" hide-details data-testid="session-channel-filter" @update:model-value="loadSessions(1)" />
        </v-col>
        <v-col cols="12" md="2" class="d-flex align-center">
          <v-switch v-model="alertedOnly" :label="$t('cm_alerted_only')" density="compact" color="primary" hide-details @update:model-value="loadSessions(1)" />
        </v-col>
      </v-row>
      <SessionTable :sessions="sessions" :loading="loadingSessions" @open="openSession" />
      <div class="d-flex justify-end mt-2">
        <v-pagination v-if="sessionTotal > perPage" v-model="sessionPage" :length="Math.ceil(sessionTotal / perPage)" density="compact" @update:model-value="loadSessions" />
      </div>
    </v-card>

    <!-- Product recommendation insights dashboard -->
    <RecommendationInsightsPanel
      v-if="tab === 'recommendations' && canRecommendations"
      :key="tenantId"
      :tenant-id="tenantId"
      :can-view-jobs="canViewJobs"
      :can-view-agents="canViewAgents"
      :customer-request="recommendCustomerRequest"
    />

    <!-- Profile dialog -->
    <v-dialog v-model="profileDialog" max-width="900px">
      <v-card v-if="selectedProfile">
        <v-card-title class="d-flex align-center">
          <v-icon start>mdi-account-heart-outline</v-icon>
          {{ selectedProfile.customer_name || selectedProfile.subject_id }}
          <v-spacer />
          <v-btn icon="mdi-close" variant="text" size="small" @click="profileDialog = false" />
        </v-card-title>
        <v-card-text>
          <div class="text-caption text-medium-emphasis mb-3">
            {{ selectedProfile.subject_type === 'group' ? $t('cm_group_chat') : $t('cm_direct_chat') }}
            <span v-if="customerCodes(selectedProfile).length"> · {{ customerCodes(selectedProfile).join(', ') }}</span>
            · {{ $t('cm_sessions_count') }}: {{ selectedProfile.sessions_count }}
          </div>
          <CustomerMemoryCard :card="selectedProfile.card" class="mb-5" />
          <AgentMemoryList
            v-if="customerCodes(selectedProfile).length"
            :key="`amem-${selectedProfile.subject_id}`"
            :tenant-id="tenantId"
            :customer-codes="customerCodes(selectedProfile)"
            compact
            :limit="20"
            class="mb-5"
          />
          <div class="text-subtitle-2 mb-1">{{ $t('cm_profile') }}</div>
          <v-table density="compact" class="mb-4">
            <tbody>
              <tr v-for="row in profileRows(selectedProfile.profile)" :key="row.key">
                <td class="text-medium-emphasis" style="width: 200px">{{ row.label }}</td>
                <td>{{ row.value }}</td>
              </tr>
            </tbody>
          </v-table>
          <div class="text-subtitle-2 mb-1">{{ $t('cc_customer_cases') }}</div>
          <CasesPanel
            :tenant-id="tenantId"
            compact
            :subject-type="selectedProfile.subject_type"
            :subject-id="selectedProfile.subject_id"
            :customer-code="selectedProfile.customer_code"
            :deleted-session-id="deletedSessionId"
            class="mb-4"
            @open-session="openSessionById"
            @open-conversation="openConversation"
          />
          <div class="text-subtitle-2 mb-1">{{ $t('cm_recent_sessions') }}</div>
          <SessionTable :sessions="profileSessions" :loading="loadingProfileSessions" compact @open="openSession" />
        </v-card-text>
        <v-card-actions>
          <v-btn
            v-if="canDeleteMemory"
            color="error"
            variant="text"
            prepend-icon="mdi-delete"
            data-testid="delete-chat-profile"
            @click="requestDelete({ kind: 'profile', row: selectedProfile })"
          >{{ $t('cm_delete_profile') }}</v-btn>
          <v-btn
            v-if="canRecommendations && selectedProfile.customer_code"
            color="primary"
            variant="tonal"
            prepend-icon="mdi-lightbulb-on-outline"
            @click="openCustomerRecommendations(selectedProfile)"
          >{{ $t('cm_view_customer_recommendations') }}</v-btn>
          <v-spacer />
          <v-btn variant="outlined" @click="profileDialog = false">{{ $t('cm_close') }}</v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>

    <!-- Session dialog -->
    <v-dialog v-model="sessionDialog" max-width="900px" scrollable aria-labelledby="chat-session-title" @after-leave="restoreSessionFocus">
      <v-card v-if="selectedSession" class="session-dialog-card">
        <v-card-title class="session-dialog-header">
          <v-icon>mdi-forum-outline</v-icon>
          <h2 id="chat-session-title" class="text-h6">{{ selectedSession.customer_name || selectedSession.subject_id }}</h2>
          <v-btn icon="mdi-close" variant="text" size="small" :aria-label="$t('cm_close')" @click="sessionDialog = false" />
        </v-card-title>
        <v-divider />
        <v-card-text class="session-dialog-body">
          <div class="session-meta text-caption text-medium-emphasis">
            <div class="d-flex align-center flex-wrap ga-2">
              <ChannelBadge :kind="selectedSession.channel_kind" :channel-id="selectedSession.channel_id" :name="selectedSession.channel_name" :title="selectedSession.channel_name" />
              <v-chip size="small" variant="tonal">{{ statusLabel(selectedSession.status) }}</v-chip>
            </div>
            <div>{{ formatDateTime(selectedSession.started_at) }} – {{ formatDateTime(selectedSession.last_activity_at) }}</div>
            <div v-if="sessionCustomerCodes">{{ sessionCustomerCodes }}</div>
            <div v-if="selectedSession.alerted_at">{{ $t('cm_alerted_at') }} {{ formatDateTime(selectedSession.alerted_at) }}</div>
          </div>
          <v-sheet v-if="selectedSession.summary" border rounded="lg" class="session-summary-panel pa-3">
            <h3 class="text-subtitle-2 mb-1">{{ $t('cm_summary') }}</h3>
            <p v-ascii-reveal="selectedSession.summary" class="session-summary-text">{{ selectedSession.summary }}</p>
            <div class="d-flex flex-wrap align-center ga-2 mt-2">
              <v-chip v-if="selectedSession.outcome" size="small" variant="tonal">{{ outcomeLabel(selectedSession.outcome) }}</v-chip>
              <v-chip v-if="selectedSession.sentiment" size="small" variant="tonal" :color="sentimentColor(selectedSession.sentiment)">{{ sentimentLabel(selectedSession.sentiment) }}</v-chip>
              <v-chip v-for="i in parseList(selectedSession.intents)" :key="'i' + i" size="small" variant="outlined">{{ i }}</v-chip>
              <v-chip v-for="p in parseList(selectedSession.products)" :key="'p' + p" size="small" variant="outlined" prepend-icon="mdi-package-variant">{{ p }}</v-chip>
            </div>
          </v-sheet>
          <v-alert v-if="selectedSession.summary_error" type="warning" variant="tonal" density="compact">{{ selectedSession.summary_error }}</v-alert>
          <section v-if="sessionIssues.length">
            <h3 class="text-subtitle-2 mb-2">{{ $t('cm_issues') }}</h3>
            <ul class="session-issue-list">
              <li v-for="(issue, idx) in sessionIssues" :key="idx" class="pa-3 rounded-lg border">
                <div class="d-flex align-center flex-wrap ga-2 mb-1">
                  <v-chip size="x-small" :color="severityColor(issue.severity)">{{ severityLabel(issue.severity) }}</v-chip>
                  <span class="font-weight-medium">{{ issueTypeLabel(issue.type) }}</span>
                </div>
                <p>{{ issue.detail }}</p>
                <EvidenceTranscript
                  v-if="issue.evidence"
                  :evidence="issue.evidence"
                  :tone="issue.severity === 'high' ? 'error' : issue.severity === 'medium' ? 'warning' : 'neutral'"
                  v-bind="sessionEvidenceChannel"
                  :photos="evidencePhotos"
                  class="mt-2"
                />
              </li>
            </ul>
          </section>
          <section>
            <h3 v-if="loadingTranscript || transcriptFailed || !transcriptMessages.length" class="text-subtitle-2 mb-2">{{ $t('cm_transcript') }}</h3>
            <div v-if="loadingTranscript" class="text-center py-4"><v-progress-circular indeterminate size="24" /></div>
            <v-alert v-else-if="transcriptFailed" density="compact" type="warning" variant="tonal">{{ $t('cm_load_failed') }}</v-alert>
            <EvidenceTranscript
              v-else-if="transcriptMessages.length"
              :transcript="transcriptMessages"
              :heading="$t('cm_transcript')"
              v-bind="sessionEvidenceChannel"
            />
            <div v-else class="text-medium-emphasis">—</div>
          </section>
        </v-card-text>
        <v-divider />
        <v-card-actions class="flex-wrap">
          <v-btn
            v-if="closedSessionStatuses.includes(selectedSession.status)"
            variant="text"
            prepend-icon="mdi-refresh"
            :loading="resummarizing"
            @click="resummarize"
          >{{ $t('cm_resummarize') }}</v-btn>
          <BotWaiting v-if="resummarizing" />
          <v-btn
            v-if="canDeleteMemory && closedSessionStatuses.includes(selectedSession.status)"
            color="error"
            variant="text"
            prepend-icon="mdi-delete"
            data-testid="delete-chat-session"
            :disabled="resummarizing"
            @click="requestDelete({ kind: 'session', row: selectedSession })"
          >{{ $t('cm_delete_session') }}</v-btn>
          <v-spacer />
          <v-btn variant="outlined" @click="sessionDialog = false">{{ $t('cm_close') }}</v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>

    <v-dialog
      v-model="confirmDelete"
      :persistent="deleting"
      max-width="440px"
      aria-labelledby="chat-memory-delete-title"
      aria-describedby="chat-memory-delete-description"
    >
      <v-card v-if="deleteTarget">
        <v-card-title id="chat-memory-delete-title">
          {{ $t(deleteTarget.kind === 'profile' ? 'cm_delete_profile' : 'cm_delete_session') }}
        </v-card-title>
        <v-card-text>
          <p class="font-weight-medium" style="overflow-wrap: anywhere">
            {{ deleteTarget.row.customer_name || deleteTarget.row.subject_id }}
            <span v-if="deleteTarget.row.channel_name"> · {{ deleteTarget.row.channel_name }}</span>
            <span v-if="deleteTarget.kind === 'session'"> · {{ formatDateTime(deleteTarget.row.started_at) }}</span>
          </p>
          <p id="chat-memory-delete-description" class="mt-2">
            {{ $t(deleteTarget.kind === 'profile' ? 'cm_delete_profile_confirm' : 'cm_delete_session_confirm') }}
          </p>
          <v-alert v-if="deleteError" type="error" density="compact" variant="tonal" class="mt-3" role="alert">
            {{ $t(deleteError) }}
          </v-alert>
        </v-card-text>
        <v-card-actions>
          <v-spacer />
          <v-btn autofocus variant="text" :disabled="deleting" data-testid="cancel-chat-memory-delete" @click="confirmDelete = false">
            {{ $t('cancel') }}
          </v-btn>
          <v-btn
            color="error"
            variant="flat"
            :loading="deleting"
            :disabled="deleteError === 'cm_session_delete_conflict'"
            data-testid="confirm-chat-memory-delete"
            @click="deleteChatMemory"
          >
            {{ $t('delete') }}
          </v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>

    <v-snackbar v-model="snack" :color="snackColor" timeout="2500">{{ snackText }}</v-snackbar>
  </div>
</template>

<script setup lang="ts">
import BotWaiting from '../components/BotWaiting.vue'
import { isAxiosError } from 'axios'
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import api from '../api'
import { hasTenantPermission, useAuthStore } from '../stores/auth'
import SessionTable from '../components/chat-memory/SessionTable.vue'
import ChannelBadge from '../components/chat-memory/ChannelBadge.vue'
import ChannelSelect from '../components/channels/ChannelSelect.vue'
import CasesPanel from '../components/chat-memory/CasesPanel.vue'
import ManagedInternalWorkBoard from '../components/chat-memory/ManagedInternalWorkBoard.vue'
import EvidenceTranscript from '../components/EvidenceTranscript.vue'
import CustomerMemoryCard from '../components/chat-memory/CustomerMemoryCard.vue'
import AgentMemoryList from '../components/agent-memory/AgentMemoryList.vue'
import RecommendationInsightsPanel from '../components/chat-memory/RecommendationInsightsPanel.vue'
import type { EvidenceMessage } from '../utils/evidence-transcript'
import { photosByName, useSenderPhotos, type SenderMessage } from '../components/messages/useSenderPhotos'
import {
  type ChatProfile, type ChatSession, type CustomerCase, type TranscriptLine, type ChatMemoryChannel,
  customerCodes, parseIssues, parseList, issueTypeLabelKey, severityColor, sentimentColor, profileFieldKeys,
} from '../components/chat-memory/labels'
import ModuleHero from '../components/module-hero/ModuleHero.vue'
import { vAsciiReveal } from '../utils/asciiReveal'

const route = useRoute()
const router = useRouter()
const { t } = useI18n()
const tenantId = computed(() => route.params.tenantId as string)
// A phone has room for one column of a board at a time, so it opens on the list.
const defaultBoardView = (): 'board' | 'list' =>
  typeof window !== 'undefined' && window.innerWidth < 600 ? 'list' : 'board'
const complaintView = ref<'board' | 'list'>(defaultBoardView())
const internalWorkView = ref<'board' | 'list'>(defaultBoardView())
const perPage = 20

const authStore = useAuthStore()
// Complaint cases, chat history, and product recommendation insights have separate permissions.
const canCases = computed(() => authStore.canView('cases'))
const canEditCases = computed(() => hasTenantPermission(authStore.tenantPerms, 'cases', 'w'))
const canDeleteCases = computed(() => hasTenantPermission(authStore.tenantPerms, 'cases', 'd'))
const workDeletedFromList = ref('')
const workDeletedFromBoard = ref('')
const canInternalWork = computed(() => !!authStore.tenantPerms?.role)
const canMessages = computed(() => authStore.canView('messages'))
const canDeleteMemory = computed(() => hasTenantPermission(authStore.tenantPerms, 'messages', 'd'))
const isAdmin = computed(() => ['owner', 'admin'].includes(authStore.tenantPerms?.role || ''))
const canRecommendations = computed(() => isAdmin.value && authStore.canView('ai_agents') && authStore.canView('orders'))
const canViewJobs = computed(() => authStore.canView('jobs'))
const canViewAgents = computed(() => authStore.canView('ai_agents'))

type InsightTab = 'cases' | 'internal-work' | 'profiles' | 'sessions' | 'recommendations'
function resolveTab(requested: unknown): InsightTab {
  if (requested === 'recommendations' && canRecommendations.value) return 'recommendations'
  if (requested === 'sessions' && canMessages.value) return 'sessions'
  if (requested === 'profiles' && canMessages.value) return 'profiles'
  if (requested === 'internal-work' && canInternalWork.value) return 'internal-work'
  if (requested === 'cases' && canCases.value) return 'cases'
  if (canCases.value) return 'cases'
  if (canMessages.value) return 'profiles'
  if (canRecommendations.value) return 'recommendations'
  return 'internal-work'
}
const tab = ref<InsightTab>(resolveTab(route.query.tab))
const uuidQuery = /^[0-9a-f]{8}-[0-9a-f]{4}-[1-8][0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/i
const attachmentQuery = /^[0-9a-f]{32}$/i
const internalWorkCaseId = computed(() => {
  const value = route.query.tab === 'internal-work' && typeof route.query.case === 'string' ? route.query.case : ''
  return uuidQuery.test(value) ? value : ''
})
const internalWorkAttachmentId = computed(() => {
  const value = internalWorkCaseId.value && typeof route.query.attachment === 'string' ? route.query.attachment : ''
  return attachmentQuery.test(value) ? value : ''
})
let recommendRequestSeq = 0
const recommendCustomerRequest = ref<{ code: string; name?: string; seq: number } | null>(
  typeof route.query.customer === 'string' && route.query.customer.trim() && canRecommendations.value
    ? { code: route.query.customer.trim(), seq: ++recommendRequestSeq }
    : null,
)

const profiles = ref<ChatProfile[]>([])
const profileTotal = ref(0)
const profilePage = ref(1)
const profileQuery = ref('')
const profileType = ref('')
const profileChannel = ref('')
const loadingProfiles = ref(false)

const sessions = ref<ChatSession[]>([])
const sessionTotal = ref(0)
const sessionPage = ref(1)
const sessionQuery = ref('')
const issueFilter = ref(route.query.issues === 'high' ? 'high' : '')
const statusFilter = ref('')
const alertedOnly = ref(false)
const sessionChannel = ref('')
// Channels that keep chat memory (Zalo OA, personal Zalo chatbot, Internbot),
// as the lists return them, for the channel filter.
const memoryChannels = ref<ChatMemoryChannel[]>([])
const loadingSessions = ref(false)

const profileDialog = ref(false)
const selectedProfile = ref<ChatProfile | null>(null)
const profileSessions = ref<ChatSession[]>([])
const loadingProfileSessions = ref(false)

type ChatMemoryDeleteRecord = { kind: 'profile'; row: ChatProfile } | { kind: 'session'; row: ChatSession }
const deleteTarget = ref<(ChatMemoryDeleteRecord & { tenantId: string }) | null>(null)
const deleteError = ref('')
const deleting = ref(false)
const deletedSessionId = ref('')
const confirmDelete = computed({
  get: () => deleteTarget.value !== null,
  set: open => {
    if (!open && !deleting.value) deleteTarget.value = null
  },
})

const sessionDialog = ref(false)
const closedSessionStatuses = ['summarized', 'skipped', 'failed']
let sessionOpener: HTMLElement | null = null
const selectedSession = ref<ChatSession | null>(null)
const transcript = ref<TranscriptLine[]>([])
const loadingTranscript = ref(false)
const transcriptFailed = ref(false)
let transcriptRequest = 0
const resummarizing = ref(false)
const sessionCustomerCodes = computed(() => selectedSession.value ? customerCodes(selectedSession.value).join(', ') : '')
const sessionIssues = computed(() => parseIssues(selectedSession.value?.issues))
const sessionEvidenceChannel = computed(() => {
  const session = selectedSession.value
  const kind = session?.channel_kind || session?.source
  return {
    channelType: kind === 'personal_zalo' || kind === 'internbot' ? 'personal_zalo_import' : 'zalo_oa',
    channelId: session?.channel_id,
    channelName: session?.channel_name,
    customerName: session?.customer_name,
  }
})
const transcriptPlaceholders: Record<string, string> = {
  image: 'cm_image_unavailable',
  file: 'cm_file_unavailable',
  sticker: 'cm_sticker',
  rich: 'cm_rich_message',
}
// A session does not tell its people apart, so each message of the customers is asked for by itself.
const transcriptSenders = computed<(SenderMessage & { sender_name: string })[]>(() => transcript.value
  .filter(message => message.speaker === 'customer').map(message => ({ id: message.id, sender_key: message.id, sender_name: message.sender_name })))
const senderPhoto = useSenderPhotos(() => tenantId.value, () => {
  const conversationId = selectedSession.value?.conversation_id
  return conversationId && canMessages.value ? [{ conversationId, messages: transcriptSenders.value }] : []
})
const evidencePhotos = computed(() => photosByName(transcriptSenders.value, senderPhoto))
const transcriptMessages = computed<EvidenceMessage[]>(() => transcript.value.map(message => {
  const atMs = Date.parse(message.sent_at)
  const attachments = message.attachments || []
  const notice = message.content_type === 'recalled'
  const placeholder = !attachments.length && transcriptPlaceholders[message.content_type]
  return {
    at: message.sent_at,
    atMs: Number.isFinite(atMs) ? atMs : null,
    name: speakerLabel(message),
    role: message.speaker === 'customer' ? 'customer' : 'agent',
    avatarUrl: message.speaker === 'customer' ? senderPhoto({ id: message.id, sender_key: message.id }) : '',
    text: notice ? t('cm_message_recalled') : message.content || (placeholder ? t(placeholder) : ''),
    attachments,
    notice,
  }
}))

const snack = ref(false)
const snackText = ref('')
const snackColor = ref('success')

const subjectTypeOptions = computed(() => [
  { title: t('all'), value: '' },
  { title: t('cm_direct_chat'), value: 'user' },
  { title: t('cm_group_chat'), value: 'group' },
])
const channelOptions = computed(() => [
  { title: t('all'), value: '' },
  ...memoryChannels.value.map(ch => ({ title: `${ch.name} · ${t(`cm_kind_${ch.kind}`)}`, value: ch.id, channel_type: ch.kind })),
])
const issueOptions = computed(() => [
  { title: t('all'), value: '' },
  { title: t('cm_issue_any'), value: 'any' },
  { title: t('cm_issue_high'), value: 'high' },
])
const statusOptions = computed(() => [
  { title: t('all'), value: '' },
  ...['summarized', 'open', 'skipped', 'failed'].map(s => ({ title: statusLabel(s), value: s })),
])

function notify(text: string, color = 'success') {
  snackText.value = text
  snackColor.value = color
  snack.value = true
}

let profileRequest = 0
async function loadProfiles(page = profilePage.value) {
  const request = ++profileRequest
  profilePage.value = page
  loadingProfiles.value = true
  try {
    const { data } = await api.get(`/tenants/${tenantId.value}/chat-memory/profiles`, {
      params: {
        page, per_page: perPage, q: profileQuery.value || undefined, subject_type: profileType.value || undefined,
        channel_id: profileChannel.value || undefined,
      },
    })
    if (request !== profileRequest) return
    profiles.value = data?.data || []
    if (Array.isArray(data?.channels)) memoryChannels.value = data.channels
    profileTotal.value = data?.total || 0
  } catch {
    if (request === profileRequest) notify(t('cm_load_failed'), 'error')
  } finally {
    if (request === profileRequest) loadingProfiles.value = false
  }
}

let profileTimer: ReturnType<typeof setTimeout> | undefined
function debouncedProfiles() {
  clearTimeout(profileTimer)
  profileTimer = setTimeout(() => loadProfiles(1), 300)
}

let sessionRequest = 0
let sessionTimer: ReturnType<typeof setTimeout> | undefined
function debouncedSessions() {
  clearTimeout(sessionTimer)
  sessionTimer = setTimeout(() => loadSessions(1), 300)
}

async function loadSessions(page = sessionPage.value) {
  const request = ++sessionRequest
  sessionPage.value = page
  loadingSessions.value = true
  try {
    const { data } = await api.get(`/tenants/${tenantId.value}/chat-memory/sessions`, {
      params: {
        page, per_page: perPage,
        q: sessionQuery.value || undefined,
        issues: issueFilter.value || undefined,
        status: statusFilter.value || undefined,
        alerted: alertedOnly.value ? 'true' : undefined,
        channel_id: sessionChannel.value || undefined,
      },
    })
    if (request !== sessionRequest) return
    sessions.value = data?.data || []
    if (Array.isArray(data?.channels)) memoryChannels.value = data.channels
    sessionTotal.value = data?.total || 0
  } catch {
    if (request === sessionRequest) notify(t('cm_load_failed'), 'error')
  } finally {
    if (request === sessionRequest) loadingSessions.value = false
  }
}

let profileSessionsRequest = 0
async function openProfile(p: ChatProfile) {
  const request = ++profileSessionsRequest
  selectedProfile.value = p
  profileDialog.value = true
  loadingProfileSessions.value = true
  profileSessions.value = []
  try {
    const { data } = await api.get(`/tenants/${tenantId.value}/chat-memory/sessions`, {
      params: { subject_type: p.subject_type, subject_id: p.subject_id, channel_id: p.channel_id, per_page: 10 },
    })
    if (request === profileSessionsRequest) profileSessions.value = data?.data || []
  } catch {
    if (request === profileSessionsRequest && profileDialog.value) notify(t('cm_load_failed'), 'error')
  } finally {
    if (request === profileSessionsRequest) loadingProfileSessions.value = false
  }
}

function requestDelete(record: ChatMemoryDeleteRecord) {
  if (!canDeleteMemory.value || deleting.value) return
  if (record.kind === 'session' && (!closedSessionStatuses.includes(record.row.status) || resummarizing.value)) return
  deleteError.value = ''
  deleteTarget.value = { ...record, tenantId: tenantId.value }
}

async function deleteChatMemory() {
  const target = deleteTarget.value
  if (!target || target.tenantId !== tenantId.value || !canDeleteMemory.value || deleting.value) return
  if (deleteError.value === 'cm_session_delete_conflict') return
  deleting.value = true
  deleteError.value = ''
  let vectorCleanupPending = false
  try {
    const resource = target.kind === 'profile' ? 'profiles' : 'sessions'
    const { data } = await api.delete<{ vector_cleanup_pending?: boolean }>(
      `/tenants/${target.tenantId}/chat-memory/${resource}/${encodeURIComponent(target.row.id)}`,
    )
    vectorCleanupPending = data?.vector_cleanup_pending === true
  } catch (error) {
    let errorKey = target.kind === 'profile' ? 'cm_delete_failed' : 'cm_session_delete_failed'
    if (target.kind === 'session' && isAxiosError(error) && error.response?.status === 409) {
      errorKey = 'cm_session_delete_conflict'
      if (target.tenantId === tenantId.value) {
        void loadSessions()
        if (profileDialog.value && selectedProfile.value) void openProfile(selectedProfile.value)
      }
    }
    deleteError.value = errorKey
    return
  } finally {
    deleting.value = false
  }

  deleteTarget.value = null
  if (target.tenantId !== tenantId.value) return
  const profileMayBeAffected = target.kind === 'session' || selectedProfile.value?.id === target.row.id
  if (profileMayBeAffected) {
    profileDialog.value = false
    selectedProfile.value = null
    profileSessionsRequest++
    profileSessions.value = []
    loadingProfileSessions.value = false
  }
  // A session can contribute learned memory to profiles from other groups.
  profiles.value = target.kind === 'session'
    ? []
    : profiles.value.filter(profile => profile.id !== target.row.id)
  const success = t(target.kind === 'profile' ? 'cm_profile_deleted' : 'cm_session_deleted')
  notify(vectorCleanupPending ? `${success}. ${t('cm_delete_search_cleanup_pending')}` : success)
  void loadProfiles(1)

  if (target.kind === 'session') {
    deletedSessionId.value = target.row.id
    if (selectedSession.value?.id === target.row.id) {
      sessionDialog.value = false
      selectedSession.value = null
      transcriptRequest++
      transcript.value = []
      loadingTranscript.value = false
    }
    sessions.value = sessions.value.filter(session => session.id !== target.row.id)
    void loadSessions(1)
  }
}

async function openSession(s: ChatSession) {
  if (!sessionDialog.value && document.activeElement instanceof HTMLElement) {
    sessionOpener = document.activeElement
  }
  const request = ++transcriptRequest
  selectedSession.value = s
  sessionDialog.value = true
  loadingTranscript.value = true
  transcriptFailed.value = false
  transcript.value = []
  try {
    const { data } = await api.get<{ messages: TranscriptLine[] }>(`/tenants/${tenantId.value}/chat-memory/sessions/${s.id}/messages`)
    if (request === transcriptRequest) transcript.value = data?.messages || []
  } catch {
    if (request === transcriptRequest) transcriptFailed.value = true
  } finally {
    if (request === transcriptRequest) loadingTranscript.value = false
  }
}

function restoreSessionFocus() {
  if (sessionDialog.value) return
  sessionOpener?.focus({ preventScroll: true })
  sessionOpener = null
}

async function openSessionById(id: string) {
  try {
    const { data } = await api.get(`/tenants/${tenantId.value}/chat-memory/sessions`, { params: { id } })
    const s = (data?.data || [])[0] as ChatSession | undefined
    if (s) await openSession(s)
    else notify(t('cm_load_failed'), 'error')
  } catch {
    notify(t('cm_load_failed'), 'error')
  }
}

function openConversation(c: CustomerCase) {
  if (!c.conversation_id) return
  router.push({
    name: 'messages',
    params: { tenantId: tenantId.value },
    query: {
      conv: c.conversation_id,
      channel_id: c.channel_id,
      tab: 'messages',
      ...(c.case_kind === 'internal_work' ? { work: c.id } : {}),
    },
  })
}

function openCustomerRecommendations(p: ChatProfile) {
  if (!p.customer_code || !canRecommendations.value) return
  profileDialog.value = false
  recommendCustomerRequest.value = {
    code: p.customer_code,
    name: p.customer_name || undefined,
    seq: ++recommendRequestSeq,
  }
  tab.value = 'recommendations'
}

async function resummarize() {
  if (!selectedSession.value) return
  resummarizing.value = true
  try {
    await api.post(`/tenants/${tenantId.value}/chat-memory/sessions/${selectedSession.value.id}/resummarize`)
    selectedSession.value.status = 'open'
    notify(t('cm_resummarize_queued'))
  } catch {
    notify(t('cm_resummarize_failed'), 'error')
  } finally {
    resummarizing.value = false
  }
}

function profileRows(raw: string) {
  let obj: Record<string, unknown> = {}
  try { obj = JSON.parse(raw || '{}') || {} } catch { obj = {} }
  const rows: { key: string; label: string; value: string }[] = []
  const keys = [...profileFieldKeys, ...Object.keys(obj).filter(k => !profileFieldKeys.includes(k))]
  for (const key of keys) {
    const v = obj[key]
    const text = Array.isArray(v) ? v.join(', ') : (v == null ? '' : String(v))
    if (!text.trim()) continue
    // Known fields are translated; extra fields a custom prompt adds show their key.
    const label = profileFieldKeys.includes(key) ? t(`cm_profile_${key}`) : key
    rows.push({ key, label, value: text })
  }
  return rows
}

function statusLabel(s: string) { return t(`cm_status_${s}`) }
function outcomeLabel(s: string) { const k = `cm_outcome_${s}`; const v = t(k); return v === k ? s : v }
function sentimentLabel(s: string) { const k = `cm_sentiment_${s}`; const v = t(k); return v === k ? s : v }
function severityLabel(s: string) { const k = `cm_severity_${s}`; const v = t(k); return v === k ? s : v }
function issueTypeLabel(s: string) { return t(issueTypeLabelKey(s)) }
function speakerLabel(m: TranscriptLine) {
  if (m.speaker === 'customer') return m.sender_name || t('cm_speaker_customer')
  if (m.speaker === 'bot') return t('cm_speaker_bot')
  return m.sender_name || t('cm_speaker_staff')
}
function formatDateTime(v?: string | null) {
  if (!v) return '—'
  return new Date(v).toLocaleString('vi-VN', { hour: '2-digit', minute: '2-digit', day: '2-digit', month: '2-digit', year: 'numeric' })
}
watch(tenantId, () => {
  clearTimeout(sessionTimer)
  deleteTarget.value = null
  deletedSessionId.value = ''
  recommendCustomerRequest.value = null
})
watch(tab, v => {
  if (v === 'sessions' && sessions.value.length === 0) loadSessions(1)
  if (v === 'profiles' && profiles.value.length === 0) loadProfiles(1)
})
watch(
  () => route.query.tab,
  next => {
    if (next) tab.value = resolveTab(next)
  },
)
watch(
  () => route.query.customer,
  next => {
    if (typeof next === 'string' && next.trim() && canRecommendations.value) {
      recommendCustomerRequest.value = { code: next.trim(), seq: ++recommendRequestSeq }
      tab.value = 'recommendations'
    }
  },
)
onMounted(() => {
  if (tab.value === 'sessions') loadSessions(1)
  else if (tab.value === 'profiles') loadProfiles(1)
})
onUnmounted(() => clearTimeout(sessionTimer))

defineExpose({ loadProfiles, loadSessions, profileRows, openSession, openSessionById, openConversation, openProfile, openCustomerRecommendations, canRecommendations, sessions, profiles, issueFilter, tab, sessionQuery, sessionChannel, profileChannel, channelOptions })
</script>

<style scoped>
@media (max-width: 600px) {
  .internal-work-view-switch .v-btn { min-width: 0; padding-inline: 12px; }
}
.code-list {
  max-width: 260px;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.card-cell {
  max-width: 420px;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.cursor-pointer { cursor: pointer; }
.session-dialog-header {
  display: flex;
  align-items: center;
  gap: 12px;
  white-space: normal;
}
.session-dialog-header h2 { flex: 1; min-width: 0; overflow-wrap: anywhere; }
.session-dialog-header > :is(.v-icon, .v-btn) { flex-shrink: 0; }
.session-dialog-body { display: grid; align-content: start; gap: 16px; overflow-wrap: anywhere; }
.session-meta { display: grid; gap: 4px; }
.session-meta :deep(.channel-badge-name) { max-width: none; white-space: normal; }
.session-summary-text {
  color: rgb(var(--v-theme-on-surface));
  line-height: 1.6;
  white-space: pre-wrap;
}
.session-summary-panel :deep(.v-chip) {
  height: auto;
  min-height: 24px;
  max-width: 100%;
  padding-block: 3px;
  white-space: normal;
}
.session-summary-panel :deep(.v-chip__content) { min-width: 0; }
.session-issue-list { display: grid; gap: 8px; list-style: none; padding: 0; }
</style>
