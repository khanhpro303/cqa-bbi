<template>
  <div>
    <ModuleHero ref="hero" scene="knowledge" :title="$t('nav_knowledge')" :description="$t('kb_page_desc')" />

    <v-tabs v-model="section" color="primary" class="mb-5" data-testid="knowledge-sections">
      <v-tab value="documents" prepend-icon="mdi-file-document-multiple-outline">{{ $t('kb_section_documents') }}</v-tab>
      <v-tab value="products" prepend-icon="mdi-package-variant-closed">{{ $t('kb_section_products') }}</v-tab>
      <v-tab v-if="isAdmin" value="drive" prepend-icon="mdi-google-drive" data-testid="tab-drive">{{ $t('kd_tab') }}</v-tab>
    </v-tabs>

    <ProductAdvisory v-if="section === 'products'" :tenant-id="tenantId" :can-edit="canEdit" />
    <KnowledgeDrive v-else-if="section === 'drive' && isAdmin" :key="tenantId" :tenant-id="tenantId" :can-edit="canEdit" />

    <div v-else class="knowledge">
    <v-alert v-if="parser === 'local'" type="info" variant="tonal" density="compact" class="mb-4" data-testid="kb-local-parser">
      {{ $t('kb_parser_local') }} <router-link :to="`/${tenantId}/ai-engines?section=parser`">{{ $t('nav_ai_engines') }}</router-link>.
    </v-alert>

    <v-alert v-if="vectorStore === 'none'" type="warning" variant="tonal" density="compact" class="mb-4" data-testid="kb-keyword-warning">
      {{ $t('kb_keyword_only') }}
    </v-alert>

    <div class="knowledge-columns">
    <v-card class="cqa-floating library" tag="section" aria-labelledby="kb-library-title">
      <div class="cqa-floating-head">
        <div class="library-title">
          <h2 id="kb-library-title">{{ $t('kb_library') }}</h2>
          <p>{{ $t('kb_library_desc') }}</p>
        </div>
        <v-btn class="to-playground text-none" variant="text" color="primary" prepend-icon="mdi-chat-outline" @click="toPlayground">{{ $t('kb_chat_tab') }}</v-btn>
        <div v-if="canEdit" class="library-add" data-guide="knowledge-add">
          <v-btn class="text-none" color="primary" variant="flat" prepend-icon="mdi-upload" @click="uploadDialog = true">{{ $t('kb_upload') }}</v-btn>
          <v-btn class="text-none" variant="tonal" prepend-icon="mdi-text-box-plus-outline" @click="textDialog = true">{{ $t('kb_add_text') }}</v-btn>
          <v-btn class="text-none" variant="tonal" prepend-icon="mdi-link-variant" data-testid="kb-add-link" @click="linkDialog = true">{{ $t('kb_add_link') }}</v-btn>
        </div>
      </div>

      <StatusTiles v-if="view === 'active'" v-model="stateFilter" class="library-tiles" :items="stateTiles" :label="$t('kb_col_status')" testid="kb-state" />

      <div class="cqa-tools library-tools">
        <v-text-field v-model="search" class="library-search" prepend-inner-icon="mdi-magnify" clearable single-line hide-details density="compact"
          :placeholder="$t('kb_find')" :aria-label="$t('kb_find')" data-testid="kb-find" />
        <v-select
          v-if="knownTags.length" v-model="tagFilter" :items="knownTags" :label="$t('kb_tags_filter')" prepend-inner-icon="mdi-tag-outline"
          density="compact" hide-details clearable single-line class="tag-filter" data-testid="kb-tag-filter"
        />
        <ViewModeToggle v-model="view" :label="$t('kb_library')" :options="viewOptions" @update:model-value="load" />
      </div>

      <v-alert v-if="listError" type="error" variant="tonal" density="compact" class="mx-5 mb-4">
        {{ $t('kb_list_failed') }}
        <v-btn variant="text" size="small" @click="load">{{ $t('kb_retry') }}</v-btn>
      </v-alert>

      <ul v-if="pagedDocuments.length" class="documents" :aria-label="$t('kb_library')">
        <li v-for="(d, index) in pagedDocuments" :key="d.id" class="document" :class="{ 'is-off': view === 'active' && !d.enabled }" :style="{ '--index': index, '--file': fileKind(d.file_name, d.source).color }">
          <span class="document-icon" aria-hidden="true"><v-icon :icon="fileKind(d.file_name, d.source).icon" size="22" /></span>
          <div class="document-main">
            <button type="button" class="document-link" aria-haspopup="dialog" @click="openDoc(d, $event)">{{ d.title }}</button>
            <div class="document-meta">
              <span>{{ documentSource(d) }}</span>
              <span>{{ formatDateTime(d.created_at) }}</span>
              <span v-if="d.created_by">{{ d.created_by }}</span>
              <span v-if="d.image_count"><v-icon icon="mdi-image-outline" size="14" aria-hidden="true" /> {{ $t('kb_images_count', { count: d.image_count }) }}</span>
            </div>
            <div v-if="d.status === 'failed'" class="document-problem cqa-state is-error">
              {{ $t(d.chunk_count ? 'kb_index_failed' : d.source === 'url' ? 'kb_link_extract_failed' : 'kb_extract_failed') }}
            </div>
            <div v-if="d.tags?.length || canTag" class="document-tags">
              <span v-for="tag in d.tags" :key="tag" class="tag" data-testid="kb-doc-tag">{{ tag }}</span>
              <button
                v-if="canTag" type="button" class="tag-edit" :class="{ 'is-first': !d.tags?.length }"
                :aria-label="`${$t(tagAction(d))}: ${d.title}`" aria-haspopup="dialog" data-testid="kb-row-tags" @click="openTags(d, $event)"
              >
                <v-icon :icon="d.tags?.length ? 'mdi-pencil-outline' : 'mdi-tag-plus-outline'" size="14" aria-hidden="true" />
                {{ $t(tagAction(d)) }}
              </button>
            </div>
          </div>
          <div class="document-states">
            <span class="cqa-pill" :class="pillTone(d)">{{ $t(statusLabel(d)) }}</span>
            <span class="document-audience"><v-icon :icon="d.audience === 'internal' ? 'mdi-shield-account-outline' : 'mdi-account-group-outline'" size="16" aria-hidden="true" />
              {{ d.audience === 'internal' ? $t('kb_audience_internal') : $t('kb_audience_public') }}
            </span>
          </div>
          <div class="document-actions cqa-row-actions">
            <v-switch v-if="view === 'active'" :model-value="d.enabled" :disabled="!canEdit" :aria-label="`${$t('kb_col_enabled')} ${d.title}`" color="success" density="compact" hide-details @update:model-value="(v) => patchDoc(d, { enabled: !!v })" />
            <template v-if="canEdit && view === 'active'">
              <v-btn icon="mdi-refresh" size="small" density="comfortable" variant="text" :color="d.status === 'failed' && d.enabled && d.chunk_count ? 'primary' : undefined" :title="$t('kb_reindex')" :aria-label="`${$t('kb_reindex')}: ${d.title}`" :disabled="!d.enabled || !d.chunk_count" @click="reindex(d)" />
              <v-btn icon="mdi-archive-arrow-down-outline" size="small" density="comfortable" variant="text" :title="$t('kb_archive')" :aria-label="`${$t('kb_archive')}: ${d.title}`" @click="archive(d)" />
            </template>
            <template v-if="canEdit && view === 'archived'">
              <v-btn icon="mdi-archive-arrow-up-outline" size="small" density="comfortable" variant="text" :title="$t('kb_restore')" :aria-label="`${$t('kb_restore')}: ${d.title}`" @click="restore(d)" />
              <v-btn v-if="isAdmin" icon="mdi-delete-forever" size="small" density="comfortable" variant="text" color="error" :title="$t('kb_purge')" :aria-label="`${$t('kb_purge')}: ${d.title}`" @click="purgeTarget = d" />
            </template>
          </div>
        </li>
      </ul>
      <v-skeleton-loader v-else-if="loading && !documents.length" type="list-item-avatar-two-line@6" />
      <div v-else-if="!listError" class="cqa-empty">
        <v-icon :icon="documents.length ? 'mdi-text-box-search-outline' : view === 'archived' ? 'mdi-archive-outline' : 'mdi-book-open-page-variant-outline'" size="36" aria-hidden="true" />
        <span>{{ $t(documents.length ? 'kb_no_match' : view === 'archived' ? 'kb_no_archived' : canEdit ? 'kb_empty' : 'kb_empty_view') }}</span>
        <v-btn v-if="documents.length" size="small" variant="tonal" class="text-none" @click="showAll">{{ $t('crm_cloudify_clear_filters') }}</v-btn>
      </div>

      <div v-if="visibleDocuments.length" class="cqa-foot">
        <span>{{ $t('kb_range', { from: (page - 1) * PER_PAGE + 1, to: (page - 1) * PER_PAGE + pagedDocuments.length, total: count(visibleDocuments.length) }) }}</span>
        <v-pagination v-if="pageCount > 1" v-model="page" :length="pageCount" :total-visible="5" density="compact" />
      </div>
    </v-card>

    <div ref="playground" class="knowledge-side">
      <KnowledgePlayground ref="chat" :base="base" :is-admin="isAdmin" :known-tags="knownTags" />
    </div>
    </div>

    <!-- Upload -->
    <v-dialog v-model="uploadDialog" :aria-label="$t('kb_upload')" max-width="680px" scrollable @after-leave="focusBack">
      <v-card class="cqa-dialog">
        <v-card-title><v-icon icon="mdi-tray-arrow-up" aria-hidden="true" />{{ $t('kb_upload') }}</v-card-title>
        <v-card-text>
          <KnowledgeFileDrop v-model="uploadFiles" :accept="supported" :max-mb="maxUploadMb" :states="uploadStates" :disabled="uploading" />
          <p class="upload-note">{{ $t('kb_scan_note') }}</p>
          <section class="upload-tags">
            <h3><v-icon icon="mdi-tag-multiple-outline" size="18" aria-hidden="true" />{{ $t('kb_upload_tags') }}</h3>
            <p>{{ $t('kb_upload_tags_desc') }}</p>
            <KnowledgeTagsInput v-model="uploadTags" :known="knownTags" :picks="popularTags" :limit="MAX_DOCUMENT_TAGS" :disabled="uploading" variant="outlined" />
          </section>
          <KnowledgeAudience v-model="uploadAudience" :disabled="uploading" />
        </v-card-text>
        <v-card-actions>
          <span class="upload-sum" role="status">{{ uploadSum }}</span>
          <v-spacer />
          <v-btn variant="text" @click="uploadDialog = false">{{ $t(uploading ? 'cm_close' : 'cancel') }}</v-btn>
          <v-btn color="primary" variant="flat" :loading="uploading" :disabled="uploadFiles.length === 0 || !!tagsProblem(uploadTags)" data-testid="kb-upload-submit" @click="upload">{{ $t('kb_upload') }}</v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>

    <!-- Text -->
    <v-dialog v-model="textDialog" :aria-label="$t('kb_add_text')" :persistent="savingText" max-width="760px" scrollable @after-leave="focusBack">
      <v-card class="cqa-dialog">
        <v-card-title><v-icon icon="mdi-note-text-outline" aria-hidden="true" />{{ $t('kb_add_text') }}</v-card-title>
        <v-card-text>
          <v-text-field v-model="textTitle" :label="$t('kb_col_title')" :disabled="savingText" density="compact" />
          <v-textarea v-model="textContent" :label="$t('kb_text_content')" :disabled="savingText" rows="10" auto-grow density="compact" />
          <KnowledgeTagsInput v-model="textTags" :known="knownTags" :limit="MAX_DOCUMENT_TAGS" :disabled="savingText" variant="outlined" class="mb-5" />
          <KnowledgeAudience v-model="textAudience" :disabled="savingText" class="mb-5" />
          <KnowledgeDocumentImages v-if="textDialog" v-model:drafts="textImageDrafts" :can-edit="canEdit" :disabled="savingText" />
        </v-card-text>
        <v-card-actions>
          <v-spacer />
          <v-btn variant="text" :disabled="savingText" @click="textDialog = false">{{ $t('cancel') }}</v-btn>
          <v-btn color="primary" variant="flat" :loading="savingText" :disabled="!textTitle.trim() || !textContent.trim() || !!tagsProblem(textTags)" data-testid="kb-text-save" @click="saveText">{{ $t('save') }}</v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>

    <v-dialog v-model="linkDialog" :aria-label="$t('kb_add_link')" :persistent="savingLink" max-width="600px" scrollable @after-leave="focusBack">
      <v-card class="cqa-dialog" tag="form" data-testid="kb-link-form" novalidate @submit.prevent="saveLink">
        <v-card-title><v-icon icon="mdi-web" aria-hidden="true" />{{ $t('kb_add_link') }}</v-card-title>
        <v-card-text>
          <v-alert v-if="firecrawlEnabled === false" type="info" variant="tonal" density="compact" class="mb-4" data-testid="kb-firecrawl-setup">
            {{ $t('kb_link_setup') }} <router-link :to="`/${tenantId}/ai-engines?section=firecrawl`">{{ $t('nav_ai_engines') }}</router-link>.
          </v-alert>
          <v-alert v-else-if="firecrawlEnabled === null && listError" type="error" variant="tonal" density="compact" class="mb-4">
            {{ $t('firecrawl_load_failed') }}
            <v-btn type="button" variant="text" size="small" @click="load">{{ $t('kb_retry') }}</v-btn>
          </v-alert>
          <v-text-field v-model="linkForm.url" :label="$t('kb_link_url')" :hint="$t('kb_link_public_hint')" persistent-hint type="url" placeholder="https://example.com" maxlength="2048" density="compact" class="mb-3" :disabled="savingLink" data-testid="kb-link-url" />
          <v-text-field v-model="linkForm.title" :label="$t('kb_link_title')" density="compact" maxlength="250" :disabled="savingLink" data-testid="kb-link-title" />
          <KnowledgeTagsInput v-model="linkTags" :known="knownTags" :limit="MAX_DOCUMENT_TAGS" :disabled="savingLink" variant="outlined" class="mb-5" />
          <KnowledgeAudience v-model="linkForm.audience" :disabled="savingLink" data-testid="kb-link-audience" />
          <v-alert v-if="linkError" ref="linkAlert" type="error" variant="tonal" density="compact" class="mt-4" data-testid="kb-link-error">
            {{ $t(linkError) }}
          </v-alert>
        </v-card-text>
        <v-card-actions>
          <v-spacer />
          <v-btn type="button" variant="text" :disabled="savingLink" @click="linkDialog = false">{{ $t('cancel') }}</v-btn>
          <v-btn type="submit" color="primary" variant="flat" :loading="savingLink" :disabled="!firecrawlEnabled || !linkForm.url.trim() || savingLink || !!tagsProblem(linkTags)">
            {{ $t('kb_link_run') }}
          </v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>

    <v-dialog v-model="docDialog" :aria-label="selected?.title" :persistent="imageChangePending || savingDoc" max-width="760px" scrollable @after-leave="restoreDocumentFocus">
      <v-card v-if="selected" class="cqa-dialog">
        <v-card-title class="document-head" :style="{ '--file': fileKind(selected.file_name, selected.source).color }">
          <span class="document-icon" aria-hidden="true"><v-icon :icon="fileKind(selected.file_name, selected.source).icon" size="22" /></span>
          <div class="document-heading">
            <h2>{{ selected.title }}</h2>
            <div class="document-meta">
              <span>{{ documentSource(selected) }}</span>
              <span>{{ $t(selected.audience === 'internal' ? 'kb_audience_internal' : 'kb_audience_public') }}</span>
              <span v-if="selectedSourceURL"><a :href="selectedSourceURL" target="_blank" rel="noopener noreferrer" data-testid="kb-source-url">{{ $t('kb_link_open_source') }}</a></span>
            </div>
          </div>
          <v-btn icon="mdi-close" variant="text" size="small" :disabled="imageChangePending || savingDoc" :aria-label="$t('cm_close')" @click="docDialog = false" />
        </v-card-title>
        <v-card-text>
          <div v-if="selected.tags?.length" class="document-tags mt-0 mb-5"><span v-for="tag in selected.tags" :key="tag" class="tag">{{ tag }}</span></div>
          <section aria-live="polite">
            <h3 class="text-subtitle-1 font-weight-bold mb-3">{{ $t('kb_summary_title') }}</h3>
            <p v-if="summary?.text" v-ascii-reveal="summary.text" class="document-summary">{{ summary.text }}</p>
            <template v-else-if="loadingDetail || generatingSummary || summary?.status === 'queued' || summary?.status === 'processing'">
              <div class="d-flex align-center ga-3 text-medium-emphasis" role="status">
                <v-progress-circular v-if="loadingDetail" indeterminate size="18" width="2" color="primary" />
                <BotWaiting v-else />
                {{ $t(loadingDetail ? 'kb_summary_loading' : summary?.status === 'queued' ? 'kb_summary_queued' : 'kb_summary_processing') }}
              </div>
            </template>
            <p v-else-if="!summaryError && summary?.status !== 'failed'" class="text-body-2 text-medium-emphasis">
              {{ $t(detailExtracting ? statusLabel(selected) : selected.chunk_count ? 'kb_summary_missing' : 'kb_summary_no_text') }}
            </p>
            <v-alert v-if="summaryError || summary?.status === 'failed'" type="error" variant="tonal" density="compact" class="mt-3">
              {{ $t(summaryDisplayError) }}
            </v-alert>
            <v-btn v-if="!editingDoc && canGenerateSummary" data-testid="kb-generate-summary" class="mt-4" color="primary" variant="flat" prepend-icon="mdi-text-box-check-outline" @click="generateSummary">
              {{ $t(summary?.status === 'failed' || summaryError ? 'kb_retry' : 'kb_summary_generate') }}
            </v-btn>
            <v-btn v-else-if="summaryError === 'kb_summary_load_failed'" class="mt-3" variant="text" @click="retryDetail">
              {{ $t('kb_retry') }}
            </v-btn>
          </section>
          <template v-if="docDialog && detailLoaded">
            <v-divider class="my-5" />
            <KnowledgeDocumentImages
              :key="selected.id" v-model:drafts="detailImageDrafts" :images="detailImages" :base="base"
              :document-id="selected.id" :can-edit="canEdit && selected.status !== 'archived'"
              @update:images="updateDocumentImages" @busy="imageChangePending = $event"
            />
          </template>
          <v-alert v-if="detailLoaded && canEditText && detailContent === null" type="error" variant="tonal" density="compact" class="mt-3">
            {{ $t('kb_text_load_failed') }}
            <v-btn variant="text" size="small" :loading="loadingDetail" @click="retryDetail">{{ $t('kb_retry') }}</v-btn>
          </v-alert>
          <section v-if="editingDoc" class="mt-6">
            <v-divider class="mb-4" />
            <v-text-field v-model="editTitle" :label="$t('kb_col_title')" density="compact" maxlength="250" :disabled="savingDoc" />
            <v-textarea v-if="canEditText" v-model="editContent" :label="$t('kb_text_content')"
              rows="6" max-rows="12" auto-grow autofocus :disabled="savingDoc" data-testid="kb-edit-content" />
            <KnowledgeTagsInput v-model="editTags" :known="knownTags" :limit="MAX_DOCUMENT_TAGS" variant="outlined" class="mb-5" :disabled="savingDoc" />
            <KnowledgeAudience v-model="editAudience" :disabled="savingDoc" />
          </section>
        </v-card-text>
        <v-card-actions v-if="canEdit && selected.status !== 'archived'">
          <v-btn variant="text" :prepend-icon="editButtonIcon" :disabled="savingDoc || generatingSummary || (canEditText && detailContent === null)" @click="toggleDocSettings" data-testid="kb-edit-document">
            {{ $t(editButtonLabel) }}
          </v-btn>
          <v-spacer />
          <v-btn v-if="editingDoc" color="primary" variant="flat" :disabled="!editTitle.trim() || (canEditText && !editContent.trim()) || !!tagsProblem(editTags)" :loading="savingDoc" @click="saveDoc" data-testid="kb-save-document">{{ $t('save') }}</v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>

    <!-- Topic tags of one document, straight from its row -->
    <v-dialog v-model="tagDialog" :aria-label="tagTarget && $t(tagAction(tagTarget))" :persistent="savingTags" max-width="520px" @after-leave="restoreTagFocus">
      <v-card v-if="tagTarget" class="cqa-dialog">
        <v-card-title><v-icon icon="mdi-tag-multiple-outline" aria-hidden="true" />{{ $t(tagAction(tagTarget)) }}</v-card-title>
        <v-card-text>
          <div class="document-heading text-medium-emphasis mb-4">{{ tagTarget.title }}</div>
          <KnowledgeTagsInput v-model="rowTags" :known="knownTags" :picks="popularTags" :limit="MAX_DOCUMENT_TAGS" variant="outlined" :disabled="savingTags" />
        </v-card-text>
        <v-card-actions>
          <v-spacer />
          <v-btn variant="text" :disabled="savingTags" @click="tagDialog = false">{{ $t('cancel') }}</v-btn>
          <v-btn color="primary" variant="flat" :loading="savingTags" :disabled="!!tagsProblem(rowTags)" data-testid="kb-save-tags" @click="saveTags">{{ $t('save') }}</v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>

    <v-dialog :model-value="!!purgeTarget" max-width="440px" @update:model-value="(v) => { if (!v) purgeTarget = null }">
      <v-card v-if="purgeTarget" class="cqa-dialog">
        <v-card-title><v-icon icon="mdi-delete-forever" color="error" aria-hidden="true" />{{ $t('kb_purge') }}</v-card-title>
        <v-card-text>{{ $t('kb_purge_confirm', { title: purgeTarget.title }) }}</v-card-text>
        <v-card-actions>
          <v-spacer />
          <v-btn variant="text" @click="purgeTarget = null">{{ $t('cancel') }}</v-btn>
          <v-btn color="error" variant="flat" :loading="purging" @click="purge">{{ $t('delete') }}</v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>
    </div>

    <KnowledgeSheets ref="sheets" />
    <v-snackbar :key="snackKey" v-model="snack" :color="snackColor" timeout="4000">{{ snackText }}</v-snackbar>
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, useTemplateRef, watch } from 'vue'
import { useRoute } from 'vue-router'
import { useI18n } from 'vue-i18n'
import api from '../api'
import { uploadKnowledgeImages, type KnowledgeImage, type KnowledgeImageDraft } from '../api/knowledgeImages'
import KnowledgeDrive from '../components/KnowledgeDrive.vue'
import KnowledgeDocumentImages from '../components/KnowledgeDocumentImages.vue'
import KnowledgeAudience from '../components/KnowledgeAudience.vue'
import KnowledgeFileDrop, { type FileState } from '../components/KnowledgeFileDrop.vue'
import KnowledgePlayground from '../components/KnowledgePlayground.vue'
import KnowledgeSheets from '../components/KnowledgeSheets.vue'
import KnowledgeTagsInput, { MAX_DOCUMENT_TAGS, tagsProblem } from '../components/KnowledgeTagsInput.vue'
import ProductAdvisory from '../components/ProductAdvisory.vue'
import { useAuthStore } from '../stores/auth'
import StatusTiles, { type StatusTile } from '../components/StatusTiles.vue'
import ViewModeToggle from '../components/ViewModeToggle.vue'
import { useFocusBack } from '../utils/focusBack'
import { matchesFoldedSearch } from '../components/chat-memory/labels'
import { fileKind, type FileKind } from '../components/knowledgeFiles'
import type { HeroGoal } from '../components/module-hero/goal'
import ModuleHero from '../components/module-hero/ModuleHero.vue'
import BotWaiting from '../components/BotWaiting.vue'
import { vAsciiReveal } from '../utils/asciiReveal'

export interface KnowledgeDoc {
  id: string
  title: string
  file_name: string
  source: string
  source_url?: string
  audience: 'public' | 'internal'
  tags?: string[]
  enabled: boolean
  status: 'processing' | 'ready' | 'failed' | 'archived'
  error?: string
  parser?: string
  char_count: number
  chunk_count: number
  image_count?: number
  summary_status?: 'queued' | 'processing' | 'ready' | 'failed'
  created_by: string
  created_at: string
}
type SummaryError = 'summary_no_text' | 'summary_no_ai' | 'summary_too_large' | 'summary_timeout' | 'summary_failed'
type Summary = { status: 'missing' | 'queued' | 'processing' | 'ready' | 'failed'; text?: string; error?: SummaryError }
type DocumentPatch = Partial<Pick<KnowledgeDoc, 'title' | 'audience' | 'enabled' | 'tags'>> & { content?: string }

const { t } = useI18n()
const route = useRoute()
const authStore = useAuthStore()
const tenantId = computed(() => route.params.tenantId as string)
const base = computed(() => `/tenants/${tenantId.value}/knowledge`)
const canEdit = computed(() => authStore.canEdit('knowledge'))
const isAdmin = computed(() => ['owner', 'admin'].includes(authStore.tenantPerms?.role || ''))

const section = ref<'documents' | 'products' | 'drive'>('documents')
const view = ref<'active' | 'archived'>('active')
const documents = ref<KnowledgeDoc[]>([])
// Tags in use (from the list response) and the optional list filter.
const knownTags = ref<string[]>([])
// The tags most documents carry, offered as one-press choices.
const popularTags = ref<string[]>([])
const tagFilter = ref<string | null>(null)
const search = ref<string | null>('')

// The server lists at most this many documents, the newest first; past it every count is a floor.
const LIST_LIMIT = 1000
const count = (n: number) => `${n.toLocaleString('vi')}${documents.value.length >= LIST_LIMIT ? '+' : ''}`

type DocState = 'all' | 'ready' | 'processing' | 'failed' | 'off'
const stateFilter = ref<DocState>('all')
// The bot skips a document that is off, whatever else is true of it.
const stateOf = (d: KnowledgeDoc): DocState => !d.enabled ? 'off' : d.status === 'archived' ? 'ready' : d.status
const stateTiles = computed<StatusTile<DocState>[]>(() => {
  const total = (state: DocState) => count(documents.value.filter((d) => stateOf(d) === state).length)
  return [
    { value: 'all', label: t('kb_state_all'), icon: 'mdi-file-document-multiple-outline', count: count(documents.value.length), tone: 'primary' },
    { value: 'ready', label: t('kb_status_ready'), icon: 'mdi-check-circle-outline', count: total('ready'), tone: 'success' },
    { value: 'processing', label: t('kb_state_processing'), icon: 'mdi-progress-clock', count: total('processing'), tone: 'info' },
    { value: 'failed', label: t('kb_status_failed'), icon: 'mdi-alert-circle-outline', count: total('failed'), tone: 'error' },
    { value: 'off', label: t('kb_status_paused'), icon: 'mdi-pause-circle-outline', count: total('off') },
  ]
})
const viewOptions = computed(() => [
  { value: 'active' as const, label: t('kb_tab_active') },
  { value: 'archived' as const, label: t('kb_tab_archived') },
])
const visibleDocuments = computed(() => documents.value.filter((d) =>
  (view.value === 'archived' || stateFilter.value === 'all' || stateOf(d) === stateFilter.value)
  && (!tagFilter.value || d.tags?.includes(tagFilter.value))
  && matchesFoldedSearch(search.value ?? '', [d.title, d.file_name, d.source_url, d.created_by])))

const PER_PAGE = 20
const page = ref(1)
const pageCount = computed(() => Math.max(1, Math.ceil(visibleDocuments.value.length / PER_PAGE)))
const pagedDocuments = computed(() => visibleDocuments.value.slice((page.value - 1) * PER_PAGE, page.value * PER_PAGE))
watch([stateFilter, tagFilter, search, view], () => { page.value = 1 })
// The list refreshes by itself while documents are read: stay on the page unless it is gone.
watch(pageCount, (pages) => { page.value = Math.min(page.value, pages) }, { flush: 'sync' })
function showAll() {
  stateFilter.value = 'all'
  tagFilter.value = null
  search.value = ''
  page.value = 1
}

const playground = useTemplateRef<HTMLElement>('playground')
const chat = useTemplateRef<InstanceType<typeof KnowledgePlayground>>('chat')
function toPlayground() {
  chat.value?.openChat?.()
  // The tab, not the box to write in: on a phone that would open the keyboard.
  document.getElementById('kb-chat-tab')?.focus({ preventScroll: true })
  playground.value?.scrollIntoView({ behavior: window.matchMedia('(prefers-reduced-motion: reduce)').matches ? 'auto' : 'smooth', block: 'start' })
}

// New knowledge flies from the dialog it was given in into the book of the scene.
const hero = useTemplateRef<HeroGoal>('hero')
const sheets = useTemplateRef<InstanceType<typeof KnowledgeSheets>>('sheets')
const cardOf = (event?: Event) => (event?.currentTarget as HTMLElement | null | undefined)?.closest('.v-card')?.getBoundingClientRect()
function teach(from: DOMRect | undefined, kinds: FileKind[]) {
  showAll()
  void nextTick(() => sheets.value?.toss?.(from, hero.value, kinds))
}

const loading = ref(false)
const listError = ref(false)
const vectorStore = ref('')
const parser = ref('')
const firecrawlEnabled = ref<boolean | null>(null)
const supported = ref<string[]>(['.pdf', '.docx', '.xlsx', '.txt', '.md', '.csv', '.html', '.htm'])
const maxUploadMb = ref(20)

const snack = ref(false)
const snackKey = ref(0)
const snackText = ref('')
const snackColor = ref('success')
function notify(text: string, color = 'success') {
  snackText.value = text
  snackColor.value = color
  snackKey.value++
  snack.value = true
}
function errMsg(e: any): string {
  return e?.response?.data?.message || e?.response?.data?.error || e?.message || 'error'
}

const pendingSummaries = new Map<string, number>()
function trackCreatedSummary(document: KnowledgeDoc | null | undefined, endpoint: string) {
  if (endpoint !== base.value || !document?.id || !['queued', 'processing'].includes(document.summary_status || '')) return false
  pendingSummaries.set(document.id, 0)
  return true
}

function reportSettledSummaries(items: KnowledgeDoc[]) {
  let completed = 0
  let failed = 0
  const byID = new Map(items.map((document) => [document.id, document]))
  for (const [id, misses] of pendingSummaries) {
    const document = byID.get(id)
    if (!document) {
      if (misses >= 2) pendingSummaries.delete(id)
      else pendingSummaries.set(id, misses + 1)
      continue
    }
    if (document.summary_status === 'ready') completed++
    else if (document.summary_status === 'failed') failed++
    else if (document.summary_status === 'queued' || document.summary_status === 'processing') {
      pendingSummaries.set(id, 0)
      continue
    }
    pendingSummaries.delete(id)
  }
  if (completed && failed) notify(t('kb_summary_auto_mixed', { completed, failed }), 'warning')
  else if (failed) notify(t('kb_summary_auto_failed', { count: failed }), 'error')
  else if (completed) notify(t('kb_summary_auto_ready', { count: completed }))
}

let poll: ReturnType<typeof setTimeout> | null = null
let listRequest = 0
let listScope = ''
async function load() {
  const request = ++listRequest
  if (poll) clearTimeout(poll)
  const scope = `${base.value}/${view.value}`
  if (scope !== listScope) {
    listScope = scope
    documents.value = []
    listError.value = false
    firecrawlEnabled.value = null
  }
  loading.value = true
  try {
    const { data } = await api.get(base.value, { params: { view: view.value } })
    if (request !== listRequest) return
    documents.value = data?.documents || []
    reportSettledSummaries(documents.value)
    const tags: { tag: string; documents: number }[] = Array.isArray(data?.tags) ? data.tags : []
    knownTags.value = tags.map((tag) => tag.tag)
    popularTags.value = [...tags].sort((a, b) => b.documents - a.documents).slice(0, 8).map((tag) => tag.tag)
    if (tagFilter.value && !documents.value.some((d) => d.tags?.includes(tagFilter.value as string))) {
      tagFilter.value = null
    }
    listError.value = false
    vectorStore.value = data?.vector_store || ''
    parser.value = data?.parser || ''
    firecrawlEnabled.value = data?.firecrawl_enabled === true
    if (data?.supported_extensions?.length) supported.value = data.supported_extensions
    if (data?.max_upload_mb) maxUploadMb.value = data.max_upload_mb
  } catch {
    if (request === listRequest) listError.value = true
  } finally {
    if (request === listRequest) {
      loading.value = false
      schedulePoll()
    }
  }
}
function schedulePoll() {
  if (poll) clearTimeout(poll)
  poll = null
  if ((view.value === 'active' && pendingSummaries.size) || documents.value.some((d) => d.enabled && (d.status === 'processing' || ['queued', 'processing'].includes(d.summary_status || '')))) {
    poll = setTimeout(load, 4000)
  }
}
onMounted(load)
onBeforeUnmount(() => {
  ++listRequest
  ++uploadRequest
  ++textRequest
  if (poll) clearTimeout(poll)
  closeDetail()
})

// Upload
const uploadDialog = ref(false)
const uploadFiles = ref<File[]>([])
const uploadAudience = ref<'public' | 'internal'>('public')
const uploadTags = ref<string[]>([])
const uploading = ref(false)
const uploadStates = ref(new Map<File, FileState>())
const uploadSum = computed(() => {
  const files = uploadFiles.value.length
  if (!files) return ''
  if (uploading.value) return t('kb_upload_progress', { done: [...uploadStates.value.values()].filter(({ state }) => state !== 'sending').length, total: files })
  return [t('kb_upload_files', { count: files }), uploadTags.value.join(', ') || t('kb_upload_no_tags')].join(' · ')
})
let uploadRequest = 0

function uploadProblem(error: any): string {
  const { status, data } = error?.response ?? {}
  // No answer, or none from the app itself: the file may have arrived, so sending it again could add it twice.
  if (!status || status >= 502) return t('kb_upload_no_answer')
  if (status === 413) return t('kb_upload_too_large')
  if (data?.error === 'invalid_tag') return t('kb_tags_invalid')
  if (data?.error === 'too_many_tags') return t('kb_tags_too_many', { max: data.max })
  if (data?.error === 'unsupported_type') return t('kb_upload_type')
  return t('kb_upload_failed')
}

async function upload(event?: Event) {
  if (uploading.value) return
  const request = ++uploadRequest
  const endpoint = base.value
  const from = cardOf(event)
  // What was chosen when the button was pressed holds for every file of the import.
  const files = [...uploadFiles.value]
  const audience = uploadAudience.value
  const tags = [...uploadTags.value]
  uploading.value = true
  uploadStates.value = new Map()
  const sent: File[] = []
  let summarizing = 0
  for (const file of files) {
    uploadStates.value.set(file, { state: 'sending' })
    const form = new FormData()
    form.append('file', file)
    form.append('audience', audience)
    for (const tag of tags) form.append('tags', tag)
    try {
      const { data: document } = await api.post<KnowledgeDoc>(`${endpoint}/upload`, form, { headers: { 'Content-Type': 'multipart/form-data' } })
      if (request !== uploadRequest || endpoint !== base.value) return
      if (trackCreatedSummary(document, endpoint)) summarizing++
      uploadStates.value.set(file, { state: 'done' })
      sent.push(file)
    } catch (e) {
      if (request !== uploadRequest || endpoint !== base.value) return
      uploadStates.value.set(file, { state: 'failed', error: uploadProblem(e) })
    }
  }
  uploading.value = false
  // The dialog can be closed while files are sent. Then the page is in use: no flight, no change of filters.
  const watched = uploadDialog.value
  const failed = files.length - sent.length
  if (failed && !watched) notify(t('kb_upload_left', { count: failed }), 'error')
  else if (summarizing > 0) notify(t('kb_summary_auto_started', { count: summarizing }))
  else if (sent.length) notify(t('kb_uploaded', { n: sent.length }))
  // Only what failed stays, so pressing the button again sends nothing twice.
  uploadFiles.value = files.filter((file) => !sent.includes(file))
  if (watched) showAll()
  if (!failed) {
    uploadDialog.value = false
    uploadTags.value = []
    if (watched) teach(from, sent.map((file) => fileKind(file.name)))
  }
  view.value = 'active'
  await load()
}

// Text
const textDialog = ref(false)
const textTitle = ref('')
const textContent = ref('')
const textAudience = ref<'public' | 'internal'>('public')
const textTags = ref<string[]>([])
const savingText = ref(false)
const textImageDrafts = ref<KnowledgeImageDraft[]>([])
let textRequest = 0

async function saveText(event?: Event) {
  if (savingText.value || !textTitle.value.trim() || !textContent.value.trim()) return
  const from = cardOf(event)
  const request = ++textRequest
  const endpoint = base.value
  savingText.value = true
  try {
    const { data: document } = await api.post<KnowledgeDoc>(`${endpoint}/text`, {
      title: textTitle.value, content: textContent.value, audience: textAudience.value,
      ...(textTags.value.length ? { tags: textTags.value } : {}),
    })
    if (request !== textRequest) return
    const summarizing = trackCreatedSummary(document, endpoint)
    let imageUploadFailed = false
    if (textImageDrafts.value.length) {
      try {
        await uploadKnowledgeImages(`${endpoint}/${document.id}`, textImageDrafts.value)
      } catch {
        if (request !== textRequest) return
        attachmentDrafts.value[document.id] = textImageDrafts.value
        imageUploadFailed = true
      }
      if (request !== textRequest) return
    }
    textDialog.value = false
    textTitle.value = ''
    textContent.value = ''
    textTags.value = []
    textImageDrafts.value = []
    view.value = 'active'
    if (imageUploadFailed) {
      showAll()
      notify(t('kb_images_partial_upload'), 'warning')
      void openDoc(document)
    } else {
      notify(t(summarizing ? 'kb_summary_auto_started' : 'kb_uploaded', summarizing ? { count: 1 } : { n: 1 }))
      teach(from, [fileKind('', 'text')])
    }
    await load()
  } catch (e) {
    if (request === textRequest) notify(errMsg(e), 'error')
  } finally {
    if (request === textRequest) savingText.value = false
  }
}

const linkDialog = ref(false)
const linkAlert = useTemplateRef<{ $el?: HTMLElement }>('linkAlert')
const linkForm = ref<{ url: string; title: string; audience: 'public' | 'internal' }>({ url: '', title: '', audience: 'public' })
const linkTags = ref<string[]>([])
const savingLink = ref(false)
const linkError = ref('')
watch(linkError, () => { linkAlert.value?.$el?.scrollIntoView?.({ block: 'nearest' }) }, { flush: 'post' })
let linkRequest = 0

function httpURL(raw: string) {
  if (!/^https?:\/\//i.test(raw)) return null
  try {
    const url = new URL(raw)
    return url.hostname && !url.username && !url.password ? url.href : null
  } catch {
    return null
  }
}

async function saveLink(event?: Event) {
  if (savingLink.value || !firecrawlEnabled.value) return
  const from = cardOf(event)
  const url = linkForm.value.url.trim()
  if (!httpURL(url) || new TextEncoder().encode(url).length > 2048) {
    linkError.value = 'kb_link_invalid'
    return
  }
  const request = ++linkRequest
  const endpoint = base.value
  savingLink.value = true
  linkError.value = ''
  try {
    const { data: document } = await api.post<KnowledgeDoc>(`${endpoint}/url`, {
      ...linkForm.value, url, title: linkForm.value.title.trim(),
      ...(linkTags.value.length ? { tags: linkTags.value } : {}),
    })
    if (request !== linkRequest) return
    const summarizing = trackCreatedSummary(document, endpoint)
    linkDialog.value = false
    linkForm.value = { url: '', title: '', audience: 'public' }
    linkTags.value = []
    if (summarizing) notify(t('kb_summary_auto_started', { count: 1 }))
    else notify(t('kb_link_submitted'))
    teach(from, [fileKind('', 'url')])
    view.value = 'active'
    await load()
  } catch (e: any) {
    if (request !== linkRequest) return
    switch (e?.response?.data?.error) {
      case 'firecrawl_not_configured':
        firecrawlEnabled.value = false
        break
      case 'invalid_url':
        linkError.value = 'kb_link_invalid'
        break
      default:
        linkError.value = 'kb_link_submit_failed'
    }
  } finally {
    if (request === linkRequest) savingLink.value = false
  }
}

// Row actions
async function patchDoc(d: KnowledgeDoc, body: DocumentPatch) {
  try {
    const { data } = await api.patch<KnowledgeDoc>(`${base.value}/${d.id}`, body)
    await load()
    return data
  } catch (e) {
    const message: Record<string, string> = {
      index_busy: 'kb_index_busy', content_required: 'kb_text_required', too_long: 'kb_text_too_long',
      invalid_tag: 'kb_tags_invalid', too_many_tags: 'kb_tags_too_many',
    }
    const { error, max } = (e as any)?.response?.data ?? {}
    notify(t(message[error] ?? 'kb_update_failed', { max }), 'error')
    return null
  }
}

// Tags from the list. Only the tags are sent, so the document's text and
// index stay as they are.
const canTag = computed(() => canEdit.value && view.value === 'active')
const tagDialog = ref(false)
const tagTarget = ref<KnowledgeDoc | null>(null)
const rowTags = ref<string[]>([])
const savingTags = ref(false)
let tagOpener: HTMLElement | null = null
const tagAction = (d: KnowledgeDoc) => d.tags?.length ? 'kb_tags_edit' : 'kb_tags_add'
function openTags(d: KnowledgeDoc, event?: MouseEvent) {
  tagOpener = event?.currentTarget instanceof HTMLElement ? event.currentTarget : null
  tagTarget.value = d
  rowTags.value = [...(d.tags || [])]
  tagDialog.value = true
}
async function saveTags() {
  const target = tagTarget.value
  if (!target || savingTags.value) return
  if (sameTags(rowTags.value, target.tags)) {
    tagDialog.value = false
    return
  }
  savingTags.value = true
  const updated = await patchDoc(target, { tags: rowTags.value })
  if (tagTarget.value !== target) return
  savingTags.value = false
  if (updated) tagDialog.value = false
}
function sameTags(a: string[], b: string[] = []) {
  return [...a].sort().join('\n') === [...b].sort().join('\n')
}
function restoreTagFocus() {
  if (!tagDialog.value && tagOpener?.isConnected) tagOpener.focus()
}
async function reindex(d: KnowledgeDoc) {
  try {
    await api.post(`${base.value}/${d.id}/reindex`)
    await load()
  } catch (e) {
    notify(t(errMsg(e) === 'index_busy' ? 'kb_index_busy' : 'kb_reindex_failed'), 'error')
  }
}
async function archive(d: KnowledgeDoc) {
  try {
    await api.post(`${base.value}/${d.id}/archive`)
    notify(t('kb_archived_msg', { title: d.title }))
    await load()
  } catch (e) {
    notify(t(errMsg(e) === 'index_busy' ? 'kb_index_busy' : 'kb_archive_failed'), 'error')
  }
}
async function restore(d: KnowledgeDoc) {
  try {
    await api.post(`${base.value}/${d.id}/restore`)
    notify(t('kb_restored_msg', { title: d.title }))
    await load()
  } catch (e) {
    notify(t(errMsg(e) === 'index_busy' ? 'kb_index_busy' : 'kb_restore_failed'), 'error')
  }
}
const purgeTarget = ref<KnowledgeDoc | null>(null)
const purging = ref(false)
async function purge() {
  if (!purgeTarget.value) return
  purging.value = true
  try {
    await api.delete(`${base.value}/${purgeTarget.value.id}`)
    purgeTarget.value = null
    await load()
  } catch (e) {
    notify(t(errMsg(e) === 'index_busy' ? 'kb_index_busy' : 'kb_purge_failed'), 'error')
  } finally {
    purging.value = false
  }
}

// Document dialog
const docDialog = ref(false)
const focusBack = useFocusBack(() => uploadDialog.value || textDialog.value || linkDialog.value || docDialog.value)
const selected = ref<KnowledgeDoc | null>(null)
const detailImages = ref<KnowledgeImage[]>([])
const imageChangePending = ref(false)
const attachmentDrafts = ref<Record<string, KnowledgeImageDraft[]>>({})
const detailImageDrafts = computed({
  get: () => attachmentDrafts.value[selected.value?.id ?? ''] ?? [],
  set: (drafts) => {
    const id = selected.value?.id
    if (!id) return
    if (drafts.length) attachmentDrafts.value[id] = drafts
    else delete attachmentDrafts.value[id]
  },
})
const selectedSourceURL = computed(() => httpURL(selected.value?.source_url || ''))
const summary = ref<Summary | null>(null)
const detailContent = ref<string | null>(null)
const detailLoaded = ref(false)
const loadingDetail = ref(false)
const generatingSummary = ref(false)
const summaryError = ref('')
const summaryDisplayError = computed(() => {
  if (summaryError.value) return summaryError.value
  const code = summary.value?.error
  return code && ['summary_no_text', 'summary_no_ai', 'summary_too_large', 'summary_timeout'].includes(code)
    ? `kb_${code}`
    : 'kb_summary_failed'
})
const editingDoc = ref(false)
const editTitle = ref('')
const editContent = ref('')
const editAudience = ref<'public' | 'internal'>('public')
const editTags = ref<string[]>([])
let editOriginal: Pick<KnowledgeDoc, 'title' | 'audience' | 'tags'> | null = null
const savingDoc = ref(false)
const canEditText = computed(() => canEdit.value && selected.value?.source === 'text' && selected.value.status !== 'archived')
const editButtonLabel = computed(() => editingDoc.value ? 'cancel' : canEditText.value ? 'kb_edit_text' : 'kb_document_settings')
const editButtonIcon = computed(() => editingDoc.value ? undefined : canEditText.value ? 'mdi-pencil-outline' : 'mdi-cog-outline')
const detailExtracting = computed(() => selected.value?.status === 'processing' && !selected.value.chunk_count)
const canGenerateSummary = computed(() => canEdit.value && !!selected.value?.chunk_count && !summary.value?.text &&
  !loadingDetail.value && !generatingSummary.value && summary.value?.status !== 'processing' &&
  summary.value?.status !== 'queued' && summary.value?.error !== 'summary_too_large' &&
  !['kb_summary_load_failed', 'kb_summary_too_large'].includes(summaryError.value))
let detailRequest = 0
let documentRevision = 0
let imageRevision = 0
let detailPoll: ReturnType<typeof setTimeout> | undefined
let docOpener: HTMLElement | null = null

function closeDetail() {
  ++detailRequest
  clearTimeout(detailPoll)
}
watch(docDialog, (open) => { if (!open) closeDetail() })
watch(base, () => {
  uploadRequest++
  uploadDialog.value = false
  uploadFiles.value = []
  uploadStates.value = new Map()
  uploading.value = false
  showAll()
  closeDetail()
  docDialog.value = false
  tagDialog.value = false
  tagTarget.value = null
  savingTags.value = false
  ++textRequest
  textDialog.value = false
  savingText.value = false
  textTitle.value = ''
  textContent.value = ''
  textImageDrafts.value = []
  attachmentDrafts.value = {}
  pendingSummaries.clear()
  linkRequest++
  linkDialog.value = false
  linkForm.value = { url: '', title: '', audience: 'public' }
  savingLink.value = false
  linkError.value = ''
  documents.value = []
  view.value = 'active'
  void load()
})

function restoreDocumentFocus() {
  if (!docDialog.value && docOpener?.isConnected) docOpener.focus()
}

async function openDoc(d: KnowledgeDoc, event?: MouseEvent) {
  closeDetail()
  if (selected.value?.id !== d.id) docOpener = null
  if (event?.currentTarget instanceof HTMLElement) docOpener = event.currentTarget
  detailImages.value = []
  detailLoaded.value = false
  selected.value = d
  summary.value = null
  detailContent.value = null
  summaryError.value = ''
  loadingDetail.value = true
  generatingSummary.value = false
  savingDoc.value = false
  editingDoc.value = false
  docDialog.value = true
  await loadDetail(d.id, detailRequest, canEditText.value)
}

function retryDetail() {
  if (!selected.value || loadingDetail.value) return
  clearTimeout(detailPoll)
  loadingDetail.value = true
  summaryError.value = ''
  return loadDetail(selected.value.id, detailRequest, canEditText.value && detailContent.value === null)
}

async function loadDetail(id: string, request: number, includeContent = false) {
  const revision = documentRevision
  const imagesAtRequest = imageRevision
  try {
    const { data } = await api.get<{ document: KnowledgeDoc; summary: Summary; images?: KnowledgeImage[]; content?: string }>(
      `${base.value}/${id}`, includeContent ? { params: { include_content: true } } : undefined,
    )
    if (!docDialog.value || request !== detailRequest) return
    if (revision === documentRevision) {
      selected.value = data.document
      summary.value = data.summary
      if (includeContent && typeof data.content === 'string') detailContent.value = data.content
    }
    if (imagesAtRequest === imageRevision) detailImages.value = data.images ?? []
    detailLoaded.value = true
    summaryError.value = ''
  } catch {
    if (docDialog.value && request === detailRequest) summaryError.value = 'kb_summary_load_failed'
  } finally {
    if (docDialog.value && request === detailRequest) {
      loadingDetail.value = false
      scheduleDetailPoll(id, request)
    }
  }
}

function updateDocumentImages(images: KnowledgeImage[]) {
  if (!selected.value) return
  ++imageRevision
  detailImages.value = images
  const document = documents.value.find(({ id }) => id === selected.value?.id)
  if (document) document.image_count = images.length
}

function scheduleDetailPoll(id: string, request: number) {
  clearTimeout(detailPoll)
  if (summary.value?.status === 'queued' || summary.value?.status === 'processing' || detailExtracting.value) {
    detailPoll = setTimeout(() => loadDetail(id, request), 4000)
  }
}

async function generateSummary() {
  if (!selected.value || !canGenerateSummary.value) return
  const { id } = selected.value
  const request = detailRequest
  generatingSummary.value = true
  summaryError.value = ''
  clearTimeout(detailPoll)
  try {
    const { data } = await api.post<{ summary: Summary }>(`${base.value}/${id}/summary`)
    if (!docDialog.value || request !== detailRequest) return
    summary.value = data.summary
    scheduleDetailPoll(id, request)
  } catch (e) {
    if (!docDialog.value || request !== detailRequest) return
    const code = errMsg(e)
    switch (code) {
      case 'summary_no_ai':
      case 'summary_no_text':
      case 'summary_too_large':
      case 'summary_busy':
        summaryError.value = `kb_${code}`
        break
      default:
        summaryError.value = 'kb_summary_failed'
    }
  } finally {
    if (request === detailRequest) generatingSummary.value = false
  }
}

function toggleDocSettings() {
  if (!selected.value || (canEditText.value && detailContent.value === null)) return
  editingDoc.value = !editingDoc.value
  if (editingDoc.value) {
    const { title, audience } = selected.value
    const tags = [...(selected.value.tags || [])]
    editOriginal = { title, audience, tags }
    editTitle.value = title
    editContent.value = detailContent.value ?? ''
    editAudience.value = audience
    editTags.value = tags
  }
}

async function saveDoc() {
  if (!selected.value || !editOriginal || savingDoc.value || (canEditText.value && !editContent.value.trim())) return
  const request = detailRequest
  const body: DocumentPatch = {}
  const title = editTitle.value.trim()
  if (title && title !== editOriginal.title) body.title = title
  if (canEditText.value && editContent.value !== detailContent.value) body.content = editContent.value
  if (editAudience.value !== editOriginal.audience) body.audience = editAudience.value
  if (!sameTags(editTags.value, editOriginal.tags)) body.tags = editTags.value
  if (Object.keys(body).length === 0) {
    editingDoc.value = false
    return
  }
  savingDoc.value = true
  try {
    const updated = await patchDoc(selected.value, body)
    if (updated && docDialog.value && request === detailRequest) {
      ++documentRevision
      selected.value = updated
      if (body.content !== undefined) {
        detailContent.value = body.content
        const status = updated.summary_status
        summary.value = { status: status === 'queued' || status === 'processing' ? status : 'missing' }
        summaryError.value = ''
        notify(t('kb_text_saved'))
        if (status) {
          clearTimeout(detailPoll)
          void loadDetail(updated.id, request)
        }
      }
      editingDoc.value = false
    }
  } finally {
    if (request === detailRequest) savingDoc.value = false
  }
}

function pillTone(doc: KnowledgeDoc) {
  if (doc.status === 'archived' || !doc.enabled) return 'is-quiet'
  return { ready: 'is-success', processing: 'is-info is-live', failed: 'is-error' }[doc.status]
}
function statusLabel(doc: KnowledgeDoc) {
  if (doc.status !== 'archived' && !doc.enabled) return 'kb_status_paused'
  if (doc.status === 'processing' && !doc.chunk_count) return doc.source === 'url' ? 'kb_link_extracting' : 'kb_status_extracting'
  return 'kb_status_' + doc.status
}
function documentSource(doc: KnowledgeDoc) {
  return doc.file_name && doc.file_name !== doc.title ? doc.file_name : sourceLabel(doc.source)
}
function sourceLabel(s: string) {
  if (s === 'url') return t('kb_source_link')
  return s === 'text' ? t('kb_source_text') : s === 'astra_import' ? t('kb_source_astra') : t('kb_source_upload')
}
function formatDateTime(v: string) {
  if (!v) return ''
  return new Date(v).toLocaleString('vi-VN', { dateStyle: 'short', timeStyle: 'short' })
}

defineExpose({ load, documents, parser, upload, uploadFiles, patchDoc, archive, vectorStore })
</script>

<style scoped>
.knowledge { container: knowledge / inline-size; }
.knowledge-columns { display: grid; gap: 20px; }
.knowledge-columns > * { min-width: 0; }
.knowledge-side { scroll-margin-top: 72px; }
/* The library is long: its foot stays in view, so the card may clip but not scroll. */
.library { overflow: clip; margin-bottom: 0; }
.library-title { flex: 1 1 220px; min-width: 0; }
.library-title h2 { margin: 0; font-size: 1.125rem; font-weight: 700; line-height: 1.35; letter-spacing: -.01em; }
.library-add { display: flex; flex-wrap: wrap; gap: 8px; }
.library-tiles { border-top: 1px solid var(--cqa-line); }
.library-tools { flex-wrap: wrap; }
.library-tools > .library-search { flex: 1 1 200px; }
.tag-filter { flex: 0 1 200px; min-width: 150px; }
.tag-filter :deep(.v-field-label) { font-size: .875rem; }

.documents { margin: 0; padding: 0; list-style: none; border-top: 1px solid var(--cqa-line); }
.document {
  display: grid; grid-template-columns: auto minmax(0, 1fr) auto auto; align-items: center; gap: 6px 16px; padding: 14px 14px 14px 20px;
  transition: background-color .15s ease; animation: document-in .4s cubic-bezier(.2, .8, .2, 1) backwards; animation-delay: calc(min(var(--index), 10) * 25ms);
}
.document + .document { border-top: 1px solid var(--cqa-line); }
.document:hover { background: var(--cqa-tint); }
@keyframes document-in { from { opacity: 0; transform: translateY(8px); } }
.document-icon {
  display: grid; place-items: center; align-self: start; flex: none; width: 42px; height: 42px; border-radius: 12px;
  background: color-mix(in srgb, var(--file) 13%, transparent); color: var(--file); transition: transform .25s cubic-bezier(.2, .8, .2, 1);
}
.document:hover .document-icon { transform: scale(1.06) rotate(-3deg); }
.document-main, .document-heading { min-width: 0; overflow-wrap: anywhere; }
.document-link {
  appearance: none; padding: 0; border: 0; border-radius: 4px; background: transparent; color: inherit; cursor: pointer;
  font: inherit; font-size: .9375rem; font-weight: 650; line-height: 1.4; text-align: start; overflow-wrap: anywhere;
}
.document:hover .document-link { color: rgb(var(--v-theme-primary)); }
.document-link:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: 3px; }
.document-meta { display: flex; flex-wrap: wrap; margin-top: 2px; color: var(--cqa-muted); font-size: .8125rem; font-weight: 400; line-height: 1.5; }
.document-meta > span { min-width: 0; overflow-wrap: anywhere; }
.document-meta > span:not(:last-child)::after { content: '·'; margin-inline: 7px; }
.document-problem { margin-top: 3px; font-size: .8125rem; }
.document-tags { display: flex; flex-wrap: wrap; align-items: center; gap: 6px; margin-top: 8px; }
.tag { padding: 2px 9px; border-radius: 8px; background: rgba(var(--v-theme-on-surface), .06); font-size: .75rem; font-weight: 500; line-height: 1.5; overflow-wrap: anywhere; }
.tag::before { content: '#'; margin-inline-end: 1px; color: var(--cqa-muted); }
.tag-edit {
  display: inline-flex; align-items: center; gap: 4px; min-height: 24px; padding: 2px 8px; border: 0; border-radius: 8px;
  background: transparent; color: var(--cqa-muted); font: inherit; font-size: .75rem; cursor: pointer;
}
.tag-edit.is-first { box-shadow: inset 0 0 0 1px rgba(var(--v-theme-on-surface), .16); }
.tag-edit:hover { background: rgba(var(--v-theme-primary), .08); color: rgb(var(--v-theme-primary)); }
.tag-edit:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: 1px; }
.document-states { display: grid; justify-items: end; gap: 5px; }
.document-audience { display: inline-flex; align-items: center; gap: 5px; color: var(--cqa-muted); font-size: .75rem; white-space: nowrap; }
.document-actions { gap: 4px; }
.document-actions .v-btn:not(.text-error, .text-primary) { color: var(--cqa-muted); }
.document-actions .v-switch { flex: none; margin-inline-end: 4px; }
.document.is-off .document-icon { filter: grayscale(1); opacity: .6; }
.document.is-off .document-link { color: var(--cqa-muted); }

/* Wide enough for both: the chat stays beside the list while it scrolls. */
@container knowledge (min-width: 1060px) {
  .knowledge-columns { grid-template-columns: minmax(0, 1fr) 372px; align-items: start; }
  .knowledge-side { position: sticky; top: 16px; }
  .knowledge-side > :deep(.knowledge-playground) { height: min(640px, calc(100dvh - 32px)); }
  .knowledge-side :deep(.transcript) { min-height: 120px; max-height: none; }
  .to-playground { display: none; }
}
@container knowledge (max-width: 640px) {
  .library-add { width: 100%; }
  .library-add > .v-btn { flex: 1 1 auto; }
  .to-playground { order: -1; margin-inline-start: auto; }
  .library-title { flex-basis: 0; order: -2; }
  .library-title p { display: none; }
  .tag-filter { flex: 1 1 190px; }
  .document { grid-template-columns: auto minmax(0, 1fr) auto; gap: 10px 12px; padding: 14px; }
  .document-main { grid-column: 2 / -1; }
  .document-states { grid-column: 1 / 3; display: flex; flex-wrap: wrap; align-items: center; gap: 4px 10px; }
}

.upload-note { margin: 8px 2px 0; color: var(--cqa-muted); font-size: .8125rem; }
.upload-tags { margin: 20px 0; padding: 16px; border: 1px solid var(--cqa-line); border-radius: var(--cqa-radius-inner); background: var(--cqa-tint); }
.upload-tags h3 { margin: 0; display: flex; align-items: center; gap: 8px; font-size: .9375rem; font-weight: 650; }
.upload-tags h3 .v-icon { color: rgb(var(--v-theme-primary)); }
.upload-tags p { margin: 2px 0 14px; color: var(--cqa-muted); font-size: .8125rem; }
.upload-sum { min-width: 0; padding-inline-start: 4px; color: var(--cqa-muted); font-size: .8125rem; overflow-wrap: anywhere; }

.document-head { align-items: flex-start !important; flex-wrap: nowrap !important; }
.document-heading { flex: 1; }
.document-heading h2 { margin: 0; font-size: 1.125rem; font-weight: 700; line-height: 1.4; }
.document-summary { white-space: pre-wrap; overflow-wrap: anywhere; font-size: 1rem; line-height: 1.75; }
@media (prefers-reduced-motion: reduce) {
  .document { animation: none; }
  .document-icon { transition: none; }
}
</style>
