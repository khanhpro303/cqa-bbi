<template>
  <v-dialog
    id="classification-drawer"
    :model-value="modelValue"
    scrollable
    :persistent="hasUnsavedChanges"
    no-click-animation
    scrim="#000000"
    opacity="0.3"
    transition="classification-drawer-slide"
    class="classification-drawer-overlay"
    content-class="classification-drawer-content"
    :aria-labelledby="titleId"
    @update:model-value="handleDialogModelUpdate"
    @click:outside="onClickOutside"
    @keydown="onOverlayKeydown"
    @after-enter="onAfterEnter"
    @after-leave="onAfterLeave"
  >
    <v-card class="classification-drawer-card sq-soft" rounded="0">
      <div class="classification-drawer-header">
        <span class="drawer-icon" aria-hidden="true"><v-icon size="20">mdi-tag-outline</v-icon></span>
        <div class="min-width-0 flex-grow-1">
          <h2 :id="titleId" ref="titleRef" tabindex="-1" class="text-subtitle-1 font-weight-bold drawer-title">
            {{ t('quality_drawer_title') }}
          </h2>
          <p class="text-caption text-medium-emphasis drawer-subtitle mb-0 mt-1">
            {{ t('quality_drawer_subtitle') }}
          </p>
        </div>
        <v-btn
          icon="mdi-close"
          variant="text"
          size="small"
          class="flex-shrink-0 ml-2"
          :aria-label="t('quality_drawer_close')"
          :disabled="saving"
          @click="requestClose"
        />
      </div>
      <v-divider />

      <v-card-text class="classification-drawer-body">
        <v-alert
          v-if="!canEditSettings"
          type="info"
          variant="tonal"
          density="compact"
          class="mb-4"
        >
          {{ t('quality_drawer_readonly_notice') }}
        </v-alert>

        <v-alert
          v-if="drawerError"
          type="error"
          variant="tonal"
          density="compact"
          closable
          class="mb-4"
          @click:close="drawerError = ''"
        >
          {{ drawerError }}
        </v-alert>

        <!-- a. Nguồn phân loại -->
        <section class="drawer-section" aria-labelledby="drawer-section-source">
          <div id="drawer-section-source" class="drawer-section-label">
            {{ t('quality_drawer_source_label') }}
          </div>
          <v-btn-toggle
            v-model="draftSource"
            class="source-toggle mt-2"
            density="compact"
            mandatory
            :disabled="saving"
            :aria-label="t('quality_label_source')"
          >
            <v-btn
              value="meta"
              class="source-option source-option--meta"
              :class="{ 'source-option--active': draftSource === 'meta' }"
              size="small"
              :variant="draftSource === 'meta' ? 'tonal' : 'text'"
            >
              <img class="source-logo" src="/assets/brand/meta-mark.svg" alt="" aria-hidden="true">
              <span>Meta</span>
            </v-btn>
            <v-btn
              value="pancake"
              class="source-option source-option--pancake"
              :class="{ 'source-option--active': draftSource === 'pancake' }"
              size="small"
              :variant="draftSource === 'pancake' ? 'tonal' : 'text'"
            >
              <img class="source-logo" src="/assets/brand/pancake-mark.svg" alt="" aria-hidden="true">
              <span>Pancake</span>
            </v-btn>
          </v-btn-toggle>
          <p class="text-caption text-medium-emphasis mt-2 mb-0">
            {{ draftIsPancake ? t('quality_drawer_source_pancake_hint') : t('quality_drawer_source_meta_hint') }}
          </p>
        </section>

        <v-divider class="my-4" />

        <!-- b. Fanpage -->
        <section class="drawer-section" aria-labelledby="drawer-section-page">
          <div id="drawer-section-page" class="drawer-section-label mb-2">
            {{ st('quality_meta_page') }}
          </div>
          <div class="d-flex align-center ga-2">
            <v-select
              v-model="draftChannelId"
              :items="pageOptions"
              item-title="title"
              item-value="value"
              :label="st('quality_meta_page')"
              density="compact"
              variant="outlined"
              hide-details
              :disabled="saving"
              class="flex-grow-1"
            />
            <v-tooltip :text="fanpageTooltipText" location="top" open-on-click max-width="320">
              <template #activator="{ props: tipProps }">
                <v-btn
                  v-bind="tipProps"
                  class="source-notice-trigger flex-shrink-0"
                  :color="fanpageTooltipColor"
                  icon="mdi-information-outline"
                  variant="text"
                  size="small"
                  :aria-label="fanpageTooltipText"
                />
              </template>
            </v-tooltip>
          </div>
        </section>

        <v-divider class="my-4" />

        <!-- c. Cấu hình nhãn (inline) -->
        <section class="drawer-section" aria-labelledby="drawer-section-config">
          <div id="drawer-section-config" class="drawer-section-label mb-2">
            {{ st('quality_meta_settings') }}
          </div>

          <v-alert
            v-if="!draftChannelId"
            type="info"
            variant="tonal"
            density="compact"
          >
            {{ t('quality_drawer_pick_page_to_config') }}
          </v-alert>

          <template v-else>
            <p class="text-caption text-medium-emphasis mb-3">
              {{ st('quality_meta_settings_description') }}
            </p>

            <v-alert
              v-if="draftIsPancake && draftData?.meta_enabled"
              type="warning"
              variant="tonal"
              density="compact"
              class="mb-3"
            >
              {{ t('quality_pancake_meta_enabled') }}
            </v-alert>

            <div v-if="draftIsPancake" class="pancake-tokens mb-4">
              <div class="text-subtitle-2 font-weight-bold mb-1">{{ t('quality_pancake_tokens_title') }}</div>
              <div class="text-caption text-medium-emphasis mb-3">{{ t('quality_pancake_tokens_description') }}</div>
              <template v-if="canEditTokens">
                <div class="d-flex align-start ga-2 mb-3">
                  <v-text-field
                    v-model="pageTokenInput"
                    type="password"
                    autocomplete="off"
                    class="min-width-0 flex-grow-1"
                    :label="t('quality_pancake_page_token')"
                    :hint="draftData?.has_page_token ? t('quality_pancake_token_saved') : t('quality_pancake_page_token_hint')"
                    :error-messages="tokenErrors.page"
                    persistent-hint
                    :disabled="saving || savingToken === 'page'"
                    variant="outlined"
                    density="compact"
                  />
                  <v-btn
                    variant="tonal"
                    color="primary"
                    class="token-save flex-shrink-0"
                    :loading="savingToken === 'page'"
                    :disabled="!pageTokenInput.trim() || Boolean(savingToken) || saving"
                    @click="saveToken('page')"
                  >
                    {{ t('quality_pancake_save_token') }}
                  </v-btn>
                </div>
                <div class="d-flex align-start ga-2">
                  <v-text-field
                    v-model="userTokenInput"
                    type="password"
                    autocomplete="off"
                    class="min-width-0 flex-grow-1"
                    :label="t('quality_pancake_user_token')"
                    :hint="draftData?.connection?.has_user_token ? t('quality_pancake_token_saved') : t('quality_pancake_user_token_hint')"
                    :error-messages="tokenErrors.user"
                    persistent-hint
                    :disabled="saving || savingToken === 'user'"
                    variant="outlined"
                    density="compact"
                  />
                  <v-btn
                    variant="tonal"
                    color="primary"
                    class="token-save flex-shrink-0"
                    :loading="savingToken === 'user'"
                    :disabled="!userTokenInput.trim() || Boolean(savingToken) || saving"
                    @click="saveToken('user')"
                  >
                    {{ t('quality_pancake_save_token') }}
                  </v-btn>
                </div>
              </template>
              <div v-else class="text-caption text-medium-emphasis d-flex flex-column ga-1 mb-1">
                <div>{{ t('quality_pancake_page_token') }}: <strong>{{ draftData?.has_page_token ? t('quality_drawer_token_status_saved') : t('quality_drawer_token_status_missing') }}</strong></div>
                <div>{{ t('quality_pancake_user_token') }}: <strong>{{ draftData?.connection?.has_user_token ? t('quality_drawer_token_status_saved') : t('quality_drawer_token_status_missing') }}</strong></div>
                <div v-if="canEditSettings">{{ t('quality_drawer_tokens_owner_only') }}</div>
              </div>
              <div v-if="socketStatusText" class="text-caption text-medium-emphasis mt-2">{{ socketStatusText }}</div>
            </div>

            <v-alert v-if="draftIntakeLabelIds.length" type="warning" variant="tonal" density="compact" class="mb-3">
              {{ st('quality_meta_intake_locked', { count: formatNumber(draftIntakeLabelIds.length) }) }}
            </v-alert>

            <div class="d-flex align-center justify-space-between flex-wrap ga-2 mb-3">
              <v-switch
                v-model="draftPolicyEnabled"
                :label="st('quality_meta_enable_tracking')"
                :disabled="!canEditSettings || isDrawerLoading || saving"
                color="primary"
                hide-details
              />
              <div v-if="canEditSettings" class="text-sm-right">
                <v-btn
                  variant="outlined"
                  size="small"
                  prepend-icon="mdi-download-outline"
                  :loading="refreshingCatalog"
                  :disabled="saving"
                  @click="refreshCatalog"
                >
                  {{ st('quality_meta_fetch_catalog') }}
                </v-btn>
                <div class="text-caption text-medium-emphasis mt-1">
                  {{ draftCatalogSyncedAt ? st('quality_meta_catalog_updated', { date: formatDateTime(draftCatalogSyncedAt) }) : st('quality_meta_catalog_never') }}
                </div>
              </div>
              <div v-else class="text-caption text-medium-emphasis">
                {{ draftCatalogSyncedAt ? st('quality_meta_catalog_updated', { date: formatDateTime(draftCatalogSyncedAt) }) : st('quality_meta_catalog_never') }}
              </div>
            </div>

            <v-alert v-if="!draftCatalog.length" type="warning" variant="tonal" density="compact" class="mb-3">
              {{ st('quality_meta_catalog_empty') }}
            </v-alert>

            <v-select
              v-model="draftSelections.qualified"
              :items="trackingCatalog"
              item-title="page_label_name"
              item-value="id"
              :label="st('quality_meta_qualified')"
              :hint="st('quality_meta_qualified_hint')"
              persistent-hint
              multiple
              chips
              :closable-chips="canEditSettings"
              :disabled="!canEditSettings || isDrawerLoading || saving"
              variant="outlined"
              density="comfortable"
              class="mb-3"
            />
            <v-select
              v-model="draftSelections.unqualified"
              :items="trackingCatalog"
              item-title="page_label_name"
              item-value="id"
              :label="st('quality_meta_unqualified')"
              :hint="st('quality_meta_unqualified_hint')"
              persistent-hint
              multiple
              chips
              :closable-chips="canEditSettings"
              :disabled="!canEditSettings || isDrawerLoading || saving"
              variant="outlined"
              density="comfortable"
              class="mb-3"
            />
            <v-select
              v-model="draftSelections.potential"
              :items="trackingCatalog"
              item-title="page_label_name"
              item-value="id"
              :label="st('quality_meta_potential')"
              :hint="st('quality_meta_potential_hint')"
              persistent-hint
              multiple
              chips
              :closable-chips="canEditSettings"
              :disabled="!canEditSettings || isDrawerLoading || saving"
              variant="outlined"
              density="comfortable"
            />

            <v-alert v-if="mappingValidation" type="error" variant="tonal" density="compact" class="mt-3">
              {{ mappingValidation }}
            </v-alert>
          </template>
        </section>

        <v-divider class="my-4" />

        <!-- d. Đối soát tag / Đồng bộ nhãn -->
        <section class="drawer-section" aria-labelledby="drawer-section-sync">
          <div id="drawer-section-sync" class="drawer-section-label mb-2">
            {{ st('quality_meta_sync') }}
          </div>
          <div class="d-flex align-center flex-wrap ga-3">
            <v-tooltip :disabled="!syncDisabledReason" :text="syncDisabledReason" location="top" open-on-click max-width="320">
              <template #activator="{ props: tipProps }">
                <span
                  v-bind="tipProps"
                  :tabindex="syncDisabledReason ? 0 : undefined"
                  :role="syncDisabledReason ? 'note' : undefined"
                  :aria-label="syncDisabledReason || undefined"
                  class="d-inline-block"
                >
                  <v-btn
                    color="primary"
                    variant="tonal"
                    size="small"
                    prepend-icon="mdi-cloud-sync-outline"
                    :loading="syncing"
                    :disabled="Boolean(syncDisabledReason) || saving"
                    @click="startSync"
                  >
                    {{ st('quality_meta_sync') }}
                  </v-btn>
                </span>
              </template>
            </v-tooltip>
            <span v-if="draftChannelId && draftData?.sync" class="text-caption text-medium-emphasis">
              {{ syncStatusLabel(draftData.sync.status) }}
            </span>
          </div>
        </section>

        <v-divider class="my-4" />

        <!-- e. Số liệu -->
        <section class="drawer-section" aria-labelledby="drawer-section-metrics">
          <div id="drawer-section-metrics" class="drawer-section-label mb-2">
            {{ t('quality_drawer_metrics_label') }}
          </div>
          <div class="d-flex align-center justify-space-between flex-wrap ga-2">
            <v-btn
              prepend-icon="mdi-refresh"
              variant="outlined"
              size="small"
              :loading="isDrawerLoading"
              :disabled="saving"
              @click="refreshMetrics"
            >
              {{ st('quality_meta_refresh') }}
            </v-btn>
            <span v-if="activeGeneratedAt" class="text-caption text-medium-emphasis">
              {{
                isViewingCurrent
                  ? st('quality_meta_updated', { date: formatDateTime(activeGeneratedAt), seconds: refreshSeconds })
                  : t('quality_drawer_preview_updated', { date: formatDateTime(activeGeneratedAt) })
              }}
            </span>
          </div>
        </section>
      </v-card-text>

      <v-divider />
      <v-card-actions class="classification-drawer-footer ga-2">
        <v-spacer />
        <template v-if="canEditSettings">
          <v-btn variant="text" :disabled="saving" @click="requestClose">
            {{ t('quality_meta_cancel') }}
          </v-btn>
          <v-btn
            color="primary"
            variant="flat"
            :loading="saving"
            :disabled="isDrawerLoading || Boolean(draftChannelId && isPolicyDirty && mappingValidation)"
            @click="saveAndApply"
          >
            {{ t('save') }}
          </v-btn>
        </template>
        <v-btn v-else variant="outlined" @click="closeImmediately">
          {{ t('pg_close') }}
        </v-btn>
      </v-card-actions>
    </v-card>

    <v-dialog v-model="confirmDiscard" max-width="400" aria-labelledby="discard-confirm-title">
      <v-card id="discard-confirm-dialog" class="cqa-dialog">
        <v-card-title id="discard-confirm-title">{{ t('quality_drawer_discard_title') }}</v-card-title>
        <v-card-text class="text-body-2">{{ t('quality_drawer_discard_body') }}</v-card-text>
        <v-card-actions class="justify-end ga-2">
          <v-btn variant="outlined" @click="confirmDiscard = false">{{ t('quality_drawer_keep_editing') }}</v-btn>
          <v-btn color="error" variant="flat" @click="discardAndClose">{{ t('quality_drawer_discard') }}</v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>
  </v-dialog>
</template>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../api'
import './service-quality/quality.css'
import {
  buildMetaLabelRules,
  validateMetaLabelRules,
  type LabelPage,
  type LabelSource,
  type LabelSyncStatus,
  type LabelsReport,
  type MetaLabel,
  type MetaLabelCategory,
} from '../utils/meta-labels'

const props = defineProps<{
  modelValue: boolean
  tenantId: string
  source: LabelSource
  channelId: string
  data: LabelsReport | null
  pages: LabelPage[]
  parentLoading?: boolean
  canEditSettings: boolean
  canEditTokens: boolean
  canSync: boolean
  returnFocusEl?: HTMLElement | null
}>()

const emit = defineEmits<{
  'update:modelValue': [value: boolean]
  saved: [payload: { source: LabelSource; channelId: string; report: LabelsReport | null }]
  'apply-view': [payload: { source: LabelSource; channelId: string }]
  synced: [payload: { source: LabelSource; channelId: string; status: string }]
  refreshed: [payload: { source: LabelSource; channelId: string; report: LabelsReport }]
  'catalog-refreshed': [payload: { source: LabelSource; channelId: string; catalog: MetaLabel[]; catalogSyncedAt: string | null }]
  notify: [message: string, color: string]
}>()

const { t, te, locale } = useI18n()
const formatLocale = computed(() => locale.value === 'en' ? 'en-US' : 'vi-VN')
const titleId = 'classification-drawer-title'
const titleRef = ref<HTMLElement | null>(null)
let openerFocusEl: HTMLElement | null = null
let pendingFocusRestore = false

const draftSource = ref<LabelSource>(props.source)
const draftChannelId = ref(props.channelId)
const draftData = ref<LabelsReport | null>(props.data)
const draftPages = ref<LabelPage[]>(props.pages)
const draftPolicyEnabled = ref(false)
const draftSelections = reactive<Record<MetaLabelCategory, string[]>>({ qualified: [], unqualified: [], potential: [] })
const draftCatalog = ref<MetaLabel[]>([])
const draftCatalogSyncedAt = ref<string | null>(null)
const policyBaseline = ref('')

const pageTokenInput = ref('')
const userTokenInput = ref('')
const savingToken = ref<'' | 'page' | 'user'>('')
// Why a token was not saved, beside its field until the next try.
const tokenErrors = ref({ page: '', user: '' })
const draftLoading = ref(false)
const refreshingCatalog = ref(false)
const saving = ref(false)
const syncing = ref(false)
const drawerError = ref('')
const confirmDiscard = ref(false)

let activeController: AbortController | null = null
let intakeTimer: number | undefined
let requestSequence = 0
let disposed = false
let suppressDraftWatch = false
const actionSequence = { catalog: 0, sync: 0, token: 0 }

function clearIntakeTimer() {
  if (intakeTimer) {
    window.clearTimeout(intakeTimer)
    intakeTimer = undefined
  }
}

function invalidateActions() {
  clearIntakeTimer()
  actionSequence.catalog++
  actionSequence.sync++
  actionSequence.token++
  refreshingCatalog.value = false
  syncing.value = false
  savingToken.value = ''
  tokenErrors.value = { page: '', user: '' }
}

const isViewingCurrent = computed(() =>
  draftSource.value === props.source && draftChannelId.value === props.channelId,
)
const isDrawerLoading = computed(() =>
  draftLoading.value || (isViewingCurrent.value && Boolean(props.parentLoading)),
)

const draftIsPancake = computed(() => draftSource.value === 'pancake')
const draftApiBase = computed(() => draftIsPancake.value ? 'pancake-labels' : 'messenger-labels')

function st(key: string, values?: Record<string, unknown>) {
  const override = key.replace('quality_meta_', 'quality_pancake_')
  const chosen = draftIsPancake.value && te(override) ? override : key
  return values ? t(chosen, values) : t(chosen)
}

const pageOptions = computed(() => {
  const list = draftPages.value.length ? draftPages.value : props.pages
  return [
    { title: t('quality_meta_all_pages'), value: '' },
    ...list.map(page => ({
      title: `${page.name}${page.is_active ? '' : t('quality_meta_inactive_suffix')}`,
      value: page.id,
    })),
  ]
})

const selectedDraftPage = computed(() => {
  const list = draftPages.value.length ? draftPages.value : props.pages
  return list.find(page => page.id === draftChannelId.value) || null
})

const draftIntakeLabelIds = computed(() => draftData.value?.intake_label_ids || [])
const intakeLabelIdSet = computed(() => new Set(draftIntakeLabelIds.value))
const trackingCatalog = computed(() => draftCatalog.value.filter(label => !intakeLabelIdSet.value.has(label.id)))
const draftMappingRules = computed(() => buildMetaLabelRules(draftSelections))

const validationMessageKeys: Record<string, string> = {
  'Chọn ít nhất một nhãn để bật theo dõi.': 'quality_meta_validation_select',
  'Có nhãn không còn tồn tại trong danh mục Meta.': 'quality_meta_validation_missing',
  'Nhãn mặc định đã có lúc tiếp nhận hội thoại không được dùng làm nhãn theo dõi.': 'quality_meta_validation_intake',
  'Một nhãn chỉ được gán cho một nhóm trạng thái.': 'quality_meta_validation_duplicate',
}

const mappingValidation = computed(() => {
  if (!draftChannelId.value) return ''
  const message = validateMetaLabelRules(
    draftPolicyEnabled.value,
    draftMappingRules.value,
    new Set(draftCatalog.value.map(label => label.id)),
    intakeLabelIdSet.value,
  )
  return message ? st(validationMessageKeys[message] || message) : ''
})

function serializePolicy(enabled = draftPolicyEnabled.value, selections = draftSelections): string {
  return JSON.stringify({
    enabled,
    qualified: [...selections.qualified].sort(),
    unqualified: [...selections.unqualified].sort(),
    potential: [...selections.potential].sort(),
  })
}

const isSourceOrPageDirty = computed(() =>
  props.canEditSettings && (draftSource.value !== props.source || draftChannelId.value !== props.channelId),
)
const isPolicyDirty = computed(() =>
  props.canEditSettings && Boolean(draftChannelId.value) && policyBaseline.value !== '' && serializePolicy() !== policyBaseline.value,
)
const isTokensDirty = computed(() =>
  props.canEditTokens && Boolean(pageTokenInput.value.trim() || userTokenInput.value.trim()),
)
const hasUnsavedChanges = computed(() =>
  isSourceOrPageDirty.value || isPolicyDirty.value || isTokensDirty.value,
)

const socketStatusText = computed(() => {
  const connection = draftData.value?.connection
  if (!connection) return ''
  if (!connection.socket_enabled) return t('quality_pancake_socket_off')
  if (!connection.has_user_token) return t('quality_pancake_socket_no_token')
  const status = connection.socket_status
  if (status === 'connected') {
    return t('quality_pancake_socket_connected', { date: connection.socket_event_at ? formatDateTime(connection.socket_event_at) : '—' })
  }
  if (status === 'error' || status === 'disconnected') return connection.socket_error || t('quality_pancake_socket_disconnected')
  return t('quality_pancake_socket_waiting')
})

const fanpageTooltip = computed<{ type: 'info' | 'warning'; text: string }>(() => {
  if (!draftIsPancake.value) {
    return { type: 'info', text: t('quality_drawer_fanpage_meta_tooltip') }
  }
  const report = draftData.value
  if (!draftChannelId.value) return { type: 'info', text: t('quality_pancake_pick_page') }
  if (!report) return { type: 'info', text: t('quality_drawer_fanpage_pancake_tooltip') }
  if (report.meta_enabled) return { type: 'warning', text: t('quality_pancake_meta_enabled') }
  const parts = [socketStatusText.value]
  if (report.reconciled_at) parts.push(t('quality_pancake_reconciled', { date: formatDateTime(report.reconciled_at) }))
  if (report.unmatched) parts.push(t('quality_pancake_unmatched', { count: formatNumber(report.unmatched) }))
  const warn = report.connection?.socket_status === 'error' || !report.has_page_token
  const text = parts.filter(Boolean).join(' · ') || t('quality_drawer_fanpage_pancake_tooltip')
  return { type: warn ? 'warning' : 'info', text }
})

const fanpageTooltipText = computed(() => fanpageTooltip.value.text)
const fanpageTooltipColor = computed(() => fanpageTooltip.value.type)

const syncDisabledReason = computed(() => {
  if (!props.canSync) return t('quality_sync_disabled_no_permission')
  if (!draftChannelId.value) return t('quality_sync_disabled_pick_page')
  if (selectedDraftPage.value && !selectedDraftPage.value.is_active) return t('quality_sync_disabled_inactive')
  if (draftData.value?.sync.status === 'syncing') return st('quality_meta_sync_busy')
  if (draftIsPancake.value && draftData.value && !draftData.value.has_page_token) return t('quality_sync_disabled_no_page_token')
  return ''
})

const activeGeneratedAt = computed(() =>
  draftData.value?.generated_at || (isViewingCurrent.value ? props.data?.generated_at : '') || '',
)
const refreshSeconds = computed(() => draftData.value?.sync.status === 'syncing' ? 5 : 60)

function applyReportToDraft(report: LabelsReport | null, resetPolicyDraft: boolean) {
  draftData.value = report
  if (report?.pages?.length) draftPages.value = report.pages
  if (!report) {
    if (resetPolicyDraft) {
      draftCatalog.value = []
      draftCatalogSyncedAt.value = null
      draftPolicyEnabled.value = false
      draftSelections.qualified = []
      draftSelections.unqualified = []
      draftSelections.potential = []
      policyBaseline.value = ''
    }
    return
  }
  draftCatalog.value = [...report.catalog]
  draftCatalogSyncedAt.value = report.catalog_synced_at
  if (resetPolicyDraft || !isPolicyDirty.value) {
    draftPolicyEnabled.value = report.enabled
    draftSelections.qualified = report.rules.filter(rule => rule.category === 'qualified').map(rule => rule.label_id)
    draftSelections.unqualified = report.rules.filter(rule => rule.category === 'unqualified').map(rule => rule.label_id)
    draftSelections.potential = report.rules.filter(rule => rule.category === 'potential').map(rule => rule.label_id)
    policyBaseline.value = serializePolicy()
  }
}

async function loadDraftData(resetPolicyDraft: boolean) {
  if (!props.tenantId) return
  activeController?.abort()
  const controller = new AbortController()
  activeController = controller
  const sequence = ++requestSequence
  const targetTenant = props.tenantId
  const targetSource = draftSource.value
  const targetChannel = draftChannelId.value
  draftLoading.value = true
  drawerError.value = ''
  try {
    const { data: response } = await api.get<LabelsReport>(`/tenants/${targetTenant}/${draftApiBase.value}`, {
      params: { channel_id: targetChannel || undefined },
      signal: controller.signal,
    })
    if (disposed || sequence !== requestSequence || props.tenantId !== targetTenant || draftSource.value !== targetSource || draftChannelId.value !== targetChannel) return
    applyReportToDraft(response, resetPolicyDraft)
    if (!resetPolicyDraft) {
      emit('refreshed', { source: targetSource, channelId: targetChannel, report: response })
    }
  } catch (error: any) {
    if (disposed || error?.code === 'ERR_CANCELED' || sequence !== requestSequence || props.tenantId !== targetTenant || draftSource.value !== targetSource || draftChannelId.value !== targetChannel) return
    if (error?.response?.status === 422 && error?.response?.data?.report?.channel_id === targetChannel) {
      applyReportToDraft(error.response.data.report, resetPolicyDraft)
    } else if (resetPolicyDraft) {
      applyReportToDraft(null, true)
    }
    drawerError.value = error?.response?.data?.error || t('quality_meta_load_error')
  } finally {
    if (sequence === requestSequence) draftLoading.value = false
  }
}

async function saveToken(kind: 'page' | 'user') {
  if (!props.canEditTokens || saving.value) return
  const value = (kind === 'page' ? pageTokenInput.value : userTokenInput.value).trim()
  const targetTenant = props.tenantId
  const targetSource = draftSource.value
  const targetChannel = draftChannelId.value
  if (!value || (kind === 'page' && !targetChannel)) return
  const sequence = ++actionSequence.token
  savingToken.value = kind
  tokenErrors.value = { ...tokenErrors.value, [kind]: '' }
  try {
    const path = kind === 'page'
      ? `/tenants/${targetTenant}/pancake-labels/${targetChannel}/token`
      : `/tenants/${targetTenant}/pancake-labels/connection`
    await api.put(path, { token: value })
    if (disposed || sequence !== actionSequence.token || props.tenantId !== targetTenant || draftSource.value !== targetSource || (kind === 'page' && draftChannelId.value !== targetChannel)) return
    if (kind === 'page') pageTokenInput.value = ''
    else userTokenInput.value = ''
    emit('notify', t('quality_pancake_token_saved_snack'), 'success')
    await loadDraftData(false)
  } catch (error: any) {
    if (disposed || sequence !== actionSequence.token || props.tenantId !== targetTenant || draftSource.value !== targetSource || (kind === 'page' && draftChannelId.value !== targetChannel)) return
    tokenErrors.value = { ...tokenErrors.value, [kind]: error?.response?.data?.error || t('quality_pancake_token_error') }
  } finally {
    if (sequence === actionSequence.token) savingToken.value = ''
  }
}

async function refreshCatalog() {
  if (!draftChannelId.value || !props.canEditSettings || saving.value) return
  const sequence = ++actionSequence.catalog
  refreshingCatalog.value = true
  const targetTenant = props.tenantId
  const targetSource = draftSource.value
  const targetChannel = draftChannelId.value
  const targetApiBase = draftApiBase.value
  try {
    const { data: response } = await api.post(`/tenants/${targetTenant}/${targetApiBase}/${targetChannel}/catalog`)
    if (disposed || sequence !== actionSequence.catalog || props.tenantId !== targetTenant || draftSource.value !== targetSource || draftChannelId.value !== targetChannel) return
    const nextCatalog = response.catalog || []
    const nextSyncedAt = response.catalog_synced_at || null
    draftCatalog.value = nextCatalog
    draftCatalogSyncedAt.value = nextSyncedAt
    emit('catalog-refreshed', {
      source: targetSource,
      channelId: targetChannel,
      catalog: nextCatalog,
      catalogSyncedAt: nextSyncedAt,
    })
    emit('notify', st('quality_meta_catalog_success'), 'success')
  } catch (error: any) {
    if (disposed || sequence !== actionSequence.catalog || props.tenantId !== targetTenant || draftSource.value !== targetSource || draftChannelId.value !== targetChannel) return
    emit('notify', error?.response?.data?.error || st('quality_meta_catalog_error'), 'error')
  } finally {
    if (sequence === actionSequence.catalog) refreshingCatalog.value = false
  }
}

async function startSync() {
  if (syncDisabledReason.value || saving.value) return
  const sequence = ++actionSequence.sync
  syncing.value = true
  const targetTenant = props.tenantId
  const targetChannel = draftChannelId.value
  const targetSource = draftSource.value
  const targetApiBase = draftApiBase.value
  try {
    const { data: response } = await api.post(`/tenants/${targetTenant}/${targetApiBase}/${targetChannel}/sync`)
    if (disposed || sequence !== actionSequence.sync || props.tenantId !== targetTenant || draftSource.value !== targetSource || draftChannelId.value !== targetChannel) return
    if (draftData.value && response.status === 'syncing') {
      draftData.value.sync.status = 'syncing'
    }
    emit('notify', response.status === 'capturing_intake' ? t('quality_meta_backfill_started') : st('quality_meta_sync_started'), 'success')
    emit('synced', { source: targetSource, channelId: targetChannel, status: response.status })
    clearIntakeTimer()
    if (response.status === 'capturing_intake') {
      intakeTimer = window.setTimeout(() => {
        intakeTimer = undefined
        if (props.modelValue && !disposed && props.tenantId === targetTenant && draftSource.value === targetSource && draftChannelId.value === targetChannel) {
          void loadDraftData(false)
        }
      }, 3000)
    }
  } catch (error: any) {
    if (disposed || sequence !== actionSequence.sync || props.tenantId !== targetTenant || draftSource.value !== targetSource || draftChannelId.value !== targetChannel) return
    emit('notify', error?.response?.data?.error || (error?.response?.status === 409 ? st('quality_meta_sync_busy') : st('quality_meta_sync_error')), 'error')
  } finally {
    if (sequence === actionSequence.sync) syncing.value = false
  }
}

async function refreshMetrics() {
  await loadDraftData(false)
}

async function saveAndApply() {
  if (!props.canEditSettings || isDrawerLoading.value || saving.value) return
  if (draftChannelId.value && isPolicyDirty.value && mappingValidation.value) {
    drawerError.value = mappingValidation.value
    return
  }
  saving.value = true
  drawerError.value = ''
  tokenErrors.value = { page: '', user: '' }
  let token: '' | 'page' | 'user' = '' // the one being saved
  const targetTenant = props.tenantId
  const targetChannel = draftChannelId.value
  const targetSource = draftSource.value
  const targetApiBase = draftApiBase.value
  const targetUserToken = (targetSource === 'pancake' && props.canEditTokens) ? userTokenInput.value.trim() : ''
  const targetPageToken = (targetSource === 'pancake' && props.canEditTokens && targetChannel) ? pageTokenInput.value.trim() : ''
  const policySaved = Boolean(targetChannel && isPolicyDirty.value)
  try {
    if (targetUserToken) {
      token = 'user'
      await api.put(`/tenants/${targetTenant}/pancake-labels/connection`, { token: targetUserToken })
      if (disposed || props.tenantId !== targetTenant || draftSource.value !== targetSource || draftChannelId.value !== targetChannel) return
      userTokenInput.value = ''
    }
    if (targetPageToken) {
      token = 'page'
      await api.put(`/tenants/${targetTenant}/pancake-labels/${targetChannel}/token`, { token: targetPageToken })
      if (disposed || props.tenantId !== targetTenant || draftSource.value !== targetSource || draftChannelId.value !== targetChannel) return
      pageTokenInput.value = ''
    }
    token = ''
    if (policySaved) {
      await api.put(`/tenants/${targetTenant}/${targetApiBase}/${targetChannel}/policy`, {
        enabled: draftPolicyEnabled.value,
        rules: draftMappingRules.value,
      })
      if (disposed || props.tenantId !== targetTenant || draftSource.value !== targetSource || draftChannelId.value !== targetChannel) return
      policyBaseline.value = serializePolicy()
    }
    const toastMessage = policySaved
      ? st('quality_meta_save_success')
      : (targetUserToken || targetPageToken ? t('quality_pancake_token_saved_snack') : t('quality_drawer_saved'))
    emit('notify', toastMessage, 'success')
    emit('saved', { source: targetSource, channelId: targetChannel, report: draftData.value })
    pendingFocusRestore = true
    emit('update:modelValue', false)
  } catch (error: any) {
    if (disposed || props.tenantId !== targetTenant || draftSource.value !== targetSource || draftChannelId.value !== targetChannel) return
    const msg = error?.response?.data?.error || t('quality_meta_save_error')
    drawerError.value = msg
    if (token) tokenErrors.value = { ...tokenErrors.value, [token]: msg }
    emit('notify', msg, 'error')
  } finally {
    saving.value = false
  }
}

function handleDialogModelUpdate(value: boolean) {
  if (value) {
    emit('update:modelValue', true)
    return
  }
  requestClose()
}

function onClickOutside() {
  if (hasUnsavedChanges.value) requestClose()
}

function onOverlayKeydown(event: KeyboardEvent) {
  const target = event.target as HTMLElement | null
  if (confirmDiscard.value || target?.closest?.('#discard-confirm-dialog')) return
  if (event.key === 'Escape' && hasUnsavedChanges.value) {
    event.preventDefault()
    event.stopPropagation()
    requestClose()
  }
}

function requestClose() {
  if (saving.value) return
  if (hasUnsavedChanges.value) {
    confirmDiscard.value = true
    return
  }
  closeImmediately()
}

function discardAndClose() {
  confirmDiscard.value = false
  closeImmediately()
}

function closeImmediately() {
  invalidateActions()
  requestSequence++
  activeController?.abort()
  confirmDiscard.value = false
  pageTokenInput.value = ''
  userTokenInput.value = ''
  drawerError.value = ''
  pendingFocusRestore = true
  emit('update:modelValue', false)
}

function focusTitle() {
  titleRef.value?.focus({ preventScroll: true })
}

function resolveReturnTarget(): HTMLElement | null {
  if (openerFocusEl?.isConnected) return openerFocusEl
  if (props.returnFocusEl?.isConnected) return props.returnFocusEl
  return null
}

function restoreFocusOnce() {
  if (!pendingFocusRestore || disposed) return
  pendingFocusRestore = false
  const active = typeof document !== 'undefined' ? (document.activeElement as HTMLElement | null) : null
  const activeInsideDrawer = Boolean(active?.closest?.('.classification-drawer-overlay'))
  if (!active || active === document.body || activeInsideDrawer) {
    const target = resolveReturnTarget()
    if (target && typeof target.focus === 'function') {
      target.focus({ preventScroll: true })
    }
  }
  openerFocusEl = null
}

function onAfterEnter() {
  const card = titleRef.value?.closest('.classification-drawer-card')
  const active = typeof document !== 'undefined' ? (document.activeElement as HTMLElement | null) : null
  if (!card || !active || !card.contains(active)) {
    focusTitle()
  }
}

function onAfterLeave() {
  restoreFocusOnce()
}

function syncStatusLabel(status: LabelSyncStatus) {
  return ({
    never: t('quality_meta_sync_never'),
    syncing: t('quality_meta_sync_running'),
    success: t('quality_meta_sync_success'),
    partial: t('quality_meta_sync_partial'),
    error: t('quality_meta_sync_failed'),
  } as Record<LabelSyncStatus, string>)[status]
}

function formatNumber(value: number) {
  return value.toLocaleString(formatLocale.value)
}

function formatDateTime(value: string) {
  const date = new Date(value)
  return Number.isNaN(date.getTime()) ? '—' : date.toLocaleString(formatLocale.value, { dateStyle: 'short', timeStyle: 'short', timeZone: 'Asia/Ho_Chi_Minh' })
}

function initOnOpen() {
  const active = typeof document !== 'undefined' ? (document.activeElement as HTMLElement | null) : null
  openerFocusEl = active && active !== document.body && typeof active.focus === 'function'
    ? active
    : (props.returnFocusEl || null)
  pendingFocusRestore = false
  invalidateActions()
  suppressDraftWatch = true
  try {
    drawerError.value = ''
    confirmDiscard.value = false
    pageTokenInput.value = ''
    userTokenInput.value = ''
    draftSource.value = props.source
    draftChannelId.value = props.channelId
    draftPages.value = props.pages
    applyReportToDraft(props.data, true)
  } finally {
    suppressDraftWatch = false
  }
  if (!props.data || props.data.channel_id !== props.channelId) {
    if (props.canEditSettings) {
      void loadDraftData(true)
    }
  }
  void nextTick(() => {
    if (props.modelValue && !disposed) focusTitle()
  })
}

watch(() => props.modelValue, (open, prev) => {
  if (open && !prev) {
    initOnOpen()
  } else if (!open && prev) {
    invalidateActions()
    requestSequence++
    activeController?.abort()
    confirmDiscard.value = false
    pendingFocusRestore = true
    void nextTick(() => {
      // Test stubs unmount dialog DOM immediately without firing @after-leave.
      if (!titleRef.value?.isConnected) {
        restoreFocusOnce()
      }
    })
  }
}, { immediate: true })

watch(confirmDiscard, (open, prev) => {
  if (!open && prev && props.modelValue && !pendingFocusRestore) {
    void nextTick(() => {
      if (props.modelValue && !pendingFocusRestore && !disposed) focusTitle()
    })
  }
})

watch(draftSource, (value, prev) => {
  if (suppressDraftWatch || !props.modelValue || value === prev) return
  invalidateActions()
  requestSequence++
  activeController?.abort()
  pageTokenInput.value = ''
  userTokenInput.value = ''
  drawerError.value = ''
  applyReportToDraft(null, true)
  if (!props.canEditSettings) {
    emit('apply-view', { source: value, channelId: draftChannelId.value })
    return
  }
  void loadDraftData(true)
}, { flush: 'sync' })

watch(draftChannelId, (value, prev) => {
  if (suppressDraftWatch || !props.modelValue || value === prev) return
  invalidateActions()
  requestSequence++
  activeController?.abort()
  pageTokenInput.value = ''
  drawerError.value = ''
  applyReportToDraft(null, true)
  if (!props.canEditSettings) {
    emit('apply-view', { source: draftSource.value, channelId: value })
    return
  }
  void loadDraftData(true)
}, { flush: 'sync' })

watch(() => [props.source, props.channelId] as const, ([nextSource, nextChannel]) => {
  if (!props.modelValue || props.canEditSettings) return
  suppressDraftWatch = true
  try {
    if (draftSource.value !== nextSource) draftSource.value = nextSource
    if (draftChannelId.value !== nextChannel) draftChannelId.value = nextChannel
  } finally {
    suppressDraftWatch = false
  }
})

watch(() => props.data, nextData => {
  if (!props.modelValue || !nextData) return
  if (isViewingCurrent.value) {
    applyReportToDraft(nextData, !props.canEditSettings)
  }
})

onBeforeUnmount(() => {
  disposed = true
  invalidateActions()
  requestSequence++
  activeController?.abort()
  openerFocusEl = null
})

defineExpose({
  requestClose,
  hasUnsavedChanges,
  draftSource,
  draftChannelId,
  draftPolicyEnabled,
  draftSelections,
  confirmDiscard,
})
</script>

<style scoped>
.min-width-0 {
  min-width: 0;
}

.classification-drawer-card {
  display: flex;
  flex-direction: column;
  height: 100%;
  overflow: hidden;
  letter-spacing: normal;
}

.classification-drawer-card :deep(.v-divider) {
  border-color: var(--cqa-line);
  opacity: 1;
}

.classification-drawer-card :deep(.v-field) {
  border-radius: 10px;
}

.drawer-icon {
  display: grid;
  place-items: center;
  flex: none;
  width: 36px;
  height: 36px;
  border-radius: 10px;
  background: rgba(var(--v-theme-primary), 0.1);
  color: rgb(var(--v-theme-primary));
}

.classification-drawer-header {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 12px;
  padding: 18px 20px 16px;
  flex: 0 0 auto;
  background: rgb(var(--v-theme-surface));
}

.drawer-title {
  outline: none;
  line-height: 1.35;
}

.drawer-title:focus-visible {
  outline: 2px solid rgb(var(--v-theme-primary));
  outline-offset: 2px;
  border-radius: 4px;
}

.drawer-subtitle {
  line-height: 1.4;
}

.classification-drawer-card > .classification-drawer-body {
  flex: 1 1 auto;
  min-height: 0;
  overflow-y: auto;
  padding: 20px;
}

.classification-drawer-card > .classification-drawer-footer {
  flex: 0 0 auto;
  padding: 12px 20px;
  background: rgb(var(--v-theme-surface));
}

.drawer-section-label {
  font-size: 0.8125rem;
  font-weight: 700;
  letter-spacing: 0.01em;
  color: rgba(var(--v-theme-on-surface), 0.88);
}

.source-toggle {
  height: 38px;
  padding: 3px;
  gap: 4px;
  border: 1px solid rgba(var(--v-border-color), var(--v-border-opacity));
  border-radius: 10px;
  background: rgb(var(--v-theme-surface));
  box-shadow: inset 0 0 0 1px rgba(var(--v-theme-on-surface), 0.02);
}

.source-toggle .source-option {
  min-width: 104px;
  height: 30px;
  padding-inline: 12px;
  border-radius: 7px;
  font-size: 0.875rem;
  font-weight: 600;
  line-height: 1.25;
  letter-spacing: 0.01em;
  text-transform: none;
  color: rgba(var(--v-theme-on-surface), 0.76);
}

.source-option--active {
  color: rgb(var(--v-theme-on-surface));
}

.source-option--meta.source-option--active {
  background: rgba(var(--v-theme-info), 0.14);
}

.source-option--pancake.source-option--active {
  background: rgba(var(--v-theme-primary), 0.14);
}

.source-logo {
  width: 18px;
  height: 18px;
  margin-inline-end: 7px;
  object-fit: contain;
  flex: 0 0 auto;
}

.token-save {
  margin-top: 2px;
}

@media (max-width: 767px) {
  .source-toggle {
    width: 100%;
  }

  .source-option {
    flex: 1 1 50%;
  }
}
</style>

<style>
.classification-drawer-overlay {
  --v-overlay-opacity: 0.3;
  justify-content: flex-end;
  align-items: stretch;
}

.classification-drawer-overlay > .classification-drawer-content {
  position: fixed;
  top: 12px;
  right: 12px;
  bottom: 12px;
  width: 480px;
  max-width: calc(100vw - 24px);
  height: auto;
  max-height: none;
  margin: 0;
  border-radius: 20px;
}

/* It floats beside the page, also on a phone; only between the two does it fill the screen. */
.classification-drawer-overlay > .classification-drawer-content > .classification-drawer-card {
  border-radius: 20px;
  box-shadow: 0 24px 64px -20px rgba(15, 23, 42, 0.45);
}

/* The app's own dialogs leave 8px around on a phone (styles/mobile.css). */
@media (max-width: 599.98px) {
  .classification-drawer-overlay > .classification-drawer-content { inset: 0; }
}

@media (min-width: 600px) and (max-width: 767px) {
  .classification-drawer-overlay > .classification-drawer-content {
    inset: 0;
    width: 100vw;
    max-width: 100vw;
    border-radius: 0;
  }

  .classification-drawer-overlay > .classification-drawer-content > .classification-drawer-card {
    border-radius: 0;
  }
}

.classification-drawer-slide-enter-active,
.classification-drawer-slide-leave-active {
  transition: transform 280ms cubic-bezier(0.22, 1, 0.36, 1);
}

.classification-drawer-slide-enter-from,
.classification-drawer-slide-leave-to {
  transform: translateX(calc(100% + 24px));
}

@media (prefers-reduced-motion: reduce) {
  .classification-drawer-slide-enter-active,
  .classification-drawer-slide-leave-active {
    transition-duration: 0.01ms;
  }
}
</style>
