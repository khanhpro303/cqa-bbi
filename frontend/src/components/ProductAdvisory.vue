<template>
  <section aria-labelledby="product-advisory-heading">
    <v-alert
      v-if="latestImportJob?.status === 'running'"
      type="info"
      variant="tonal"
      density="compact"
      class="mb-4"
      data-testid="product-import-running"
    >
      <div class="d-flex flex-wrap align-center ga-2">
        <div class="flex-grow-1">
          {{ $t('product_advisory_import_running_banner', { processed: importProcessedCount, total: latestImportJob.total_rows }) }}
          <v-progress-linear :model-value="importProgress" height="5" rounded color="primary" class="mt-2" />
        </div>
        <v-btn variant="text" size="small" @click="openImportDialog">{{ $t('product_advisory_import_view_progress') }}</v-btn>
      </div>
    </v-alert>
    <v-alert
      v-else-if="canEdit && latestImportJob && latestImportJob.image_count > 0"
      :type="latestImportJob.pending_image_count > 0 ? 'warning' : 'success'"
      variant="tonal"
      density="compact"
      class="mb-4"
      data-testid="product-import-review-banner"
    >
      <div class="d-flex flex-wrap align-center ga-2">
        <span class="flex-grow-1">
          {{ $t(latestImportJob.pending_image_count > 0 ? 'product_advisory_import_review_pending_banner' : 'product_advisory_import_review_done_banner', { count: latestImportJob.pending_image_count || latestImportJob.image_count }) }}
        </span>
        <v-btn variant="text" size="small" @click="openImportReview">
          {{ $t(latestImportJob.pending_image_count > 0 ? 'product_advisory_import_review_images' : 'product_advisory_import_review_again') }}
        </v-btn>
      </div>
    </v-alert>

    <v-card class="cqa-floating products">
      <div class="cqa-floating-head">
        <div class="products-title">
          <h2 id="product-advisory-heading">{{ $t('product_advisory_title') }}</h2>
          <p>{{ $t('product_advisory_desc') }}</p>
        </div>
        <v-btn
          v-if="canEdit"
          class="text-none"
          color="primary"
          variant="flat"
          prepend-icon="mdi-file-import-outline"
          data-testid="product-import-open"
          @click="openImportDialog"
        >
          {{ $t('product_advisory_import_open') }}
        </v-btn>
      </div>

      <div class="cqa-tools products-tools">
        <v-text-field
          v-model="query"
          :placeholder="$t('product_advisory_search')"
          :aria-label="$t('product_advisory_search')"
          prepend-inner-icon="mdi-magnify"
          density="compact"
          clearable
          single-line
          hide-details
          data-testid="product-search"
          @update:model-value="debouncedLoad"
        />
        <ViewModeToggle v-model="configured" :label="$t('product_advisory_filter')" :options="configuredOptions" @update:model-value="loadProducts(1)" />
      </div>

      <v-alert v-if="loadError" type="error" variant="tonal" density="compact" class="mx-5 mb-4">
        {{ $t('product_advisory_load_failed') }}
        <v-btn variant="text" size="small" @click="loadProducts(page)">{{ $t('retry') }}</v-btn>
      </v-alert>

      <div class="products-body" :aria-busy="loading">
        <v-progress-linear v-if="loading && products.length" class="products-loading" indeterminate height="2" color="primary" />
        <ul v-if="products.length" class="product-grid" :class="{ 'is-loading': loading }">
          <li v-for="(product, index) in products" :key="productIdentity(product)" class="product" :style="{ '--index': index }">
            <div class="product-photo">
              <v-img v-if="displayURL(product.thumbnail_url || product.default_image_url)" :src="displayURL(product.thumbnail_url || product.default_image_url)" alt="" />
              <v-icon v-else icon="mdi-image-outline" size="34" aria-hidden="true" />
              <span class="cqa-pill product-state" :class="product.has_content && !product.catalog_missing ? 'is-success' : 'is-warning'">
                {{ $t(product.catalog_missing ? 'product_advisory_catalog_missing' : product.has_content ? 'product_advisory_ready' : 'product_advisory_missing') }}
              </span>
            </div>
            <div class="product-text">
              <span v-if="product.brand || product.product_category" class="product-kind">{{ [product.brand, product.product_category].filter(Boolean).join(' · ') }}</span>
              <button type="button" class="product-open" aria-haspopup="dialog" @click="openProduct(product)">{{ product.web_name || product.parent_code }}</button>
              <span class="product-code">{{ product.parent_code }} · {{ product.variant_count }} {{ $t('product_advisory_variants') }}</span>
              <span class="product-action" aria-hidden="true">
                <v-icon :icon="canEdit && !product.catalog_missing ? 'mdi-pencil-outline' : 'mdi-eye-outline'" size="16" />
                {{ $t(canEdit && !product.catalog_missing ? 'edit' : 'view') }}
              </span>
            </div>
          </li>
        </ul>
        <div v-else-if="loading" class="product-grid" aria-hidden="true">
          <v-skeleton-loader v-for="n in 10" :key="n" class="product" type="image, article" />
        </div>
        <div v-else-if="!loadError" class="cqa-empty">
          <v-icon icon="mdi-package-variant" size="36" aria-hidden="true" />
          <span>{{ $t('product_advisory_empty') }}</span>
        </div>
      </div>

      <div v-if="total" class="cqa-foot">
        <span>{{ $t('product_advisory_groups', { count: total.toLocaleString('vi') }) }}</span>
        <v-pagination v-if="totalPages > 1" v-model="page" :length="totalPages" :total-visible="5" density="compact" @update:model-value="loadProducts" />
      </div>
    </v-card>

    <v-dialog v-model="dialog" max-width="960px" scrollable aria-labelledby="product-advisory-dialog-title" @after-leave="resetEditor(); focusBack()">
      <v-card v-if="selected" class="cqa-dialog">
        <v-card-title class="editor-header">
          <v-avatar class="editor-thumbnail" rounded="lg" aria-hidden="true">
            <v-img v-if="editorThumbnail" :src="editorThumbnail" :cover="false">
              <template #placeholder>
                <div class="d-flex h-100 align-center justify-center">
                  <v-icon icon="mdi-image-outline" />
                </div>
              </template>
            </v-img>
            <v-icon v-else icon="mdi-image-outline" />
          </v-avatar>
          <div class="editor-identity flex-grow-1">
            <h3 id="product-advisory-dialog-title" class="editor-name">
              {{ selected.web_name || selected.parent_code }}
            </h3>
            <div class="editor-meta">
              <template v-if="selected.web_name && selected.web_name !== selected.parent_code">{{ selected.parent_code }} · </template>
              <template v-if="selected.product_category">{{ selected.product_category }} · </template>{{ $t('product_advisory_variant_count', { count: selected.variant_count }) }}
            </div>
          </div>
          <v-btn icon="mdi-close" variant="text" size="small" :aria-label="$t('cancel')" @click="dialog = false" />
        </v-card-title>
        <v-card-text>
          <v-alert v-if="detailError" type="error" variant="tonal" density="compact" class="mb-4">{{ $t('product_advisory_detail_failed') }}</v-alert>
          <template v-if="detail">
            <v-alert v-if="detail.catalog_missing" type="warning" variant="tonal" density="compact" class="mb-4">{{ $t('product_advisory_catalog_missing_hint') }}</v-alert>
            <v-textarea
              v-model="form.notes"
              :label="$t('product_advisory_notes')"
              :hint="$t('product_advisory_notes_hint')"
              persistent-hint
              rows="7"
              auto-grow
              maxlength="30000"
              variant="outlined"
              data-testid="product-notes"
              :readonly="!canEditSelected"
            />

            <h4 class="editor-section">{{ $t('product_advisory_web_source') }}</h4>
            <div class="d-flex flex-column flex-sm-row ga-2 align-sm-start">
              <v-text-field
                v-model="form.source_url"
                :label="$t('product_advisory_source_url')"
                :hint="$t('kb_link_public_hint')"
                persistent-hint
                type="url"
                :disabled="scraping || saving"
                maxlength="2048"
                variant="outlined"
                class="flex-grow-1"
                data-testid="product-source-url"
                :readonly="!canEditSelected"
              />
              <v-btn
                color="primary"
                variant="tonal"
                prepend-icon="mdi-web-sync"
                class="mt-sm-1"
                :loading="scraping"
                :disabled="!canEditSelected || !validSourceURL || saving || !!activeScrape"
                data-testid="product-scrape"
                @click="scrape"
              >
                {{ detail.source_url ? $t('product_advisory_rescrape') : $t('product_advisory_scrape') }}
              </v-btn>
            </div>
            <v-alert v-if="sourceError" type="error" variant="tonal" density="compact" class="mt-2">{{ $t(sourceError) }}</v-alert>
            <div v-if="scraping || detail.source_summary || detail.scraped_content || detail.source_title || detail.summary_error" class="source-card">
              <h4><v-icon icon="mdi-creation-outline" size="18" aria-hidden="true" />{{ $t('kb_summary_title') }}</h4>
              <div v-if="detail.source_title && !scraping" class="text-caption text-medium-emphasis mt-1">{{ detail.source_title }}</div>
              <div aria-live="polite">
                <p v-if="scraping" class="text-body-2 text-medium-emphasis mt-2">{{ $t('product_advisory_summary_reading') }}</p>
                <p v-else-if="detail.source_summary" class="text-body-2 source-summary mt-2">{{ detail.source_summary }}</p>
                <p v-else class="text-body-2 text-medium-emphasis mt-2">{{ $t(summaryMessage) }}</p>
              </div>
            </div>

            <div class="editor-section d-flex flex-wrap align-center justify-space-between ga-2">
              <div>
                <h4>{{ $t('product_advisory_images') }}</h4>
                <div class="text-caption text-medium-emphasis">{{ $t('product_advisory_images_hint') }}</div>
              </div>
              <template v-if="canEditSelected">
                <input ref="imageInput" type="file" accept="image/jpeg,image/png,image/webp,image/gif" multiple hidden @change="uploadImages" />
                <v-btn
                  color="primary"
                  variant="tonal"
                  prepend-icon="mdi-image-plus-outline"
                  :loading="uploadingImages"
                  :disabled="uploadingImages"
                  @click="imageInput?.click()"
                >
                  {{ $t('product_advisory_add_images') }}
                </v-btn>
              </template>
            </div>

            <div v-if="detail.images.length" class="product-images">
              <v-card v-for="image in detail.images" :key="image.id" class="cqa-panel image-card" :class="{ 'is-off': !image.enabled }">
                <v-img :src="displayURL(image.url)" :alt="image.caption || selected.web_name" height="140" cover />
                <div class="d-flex flex-wrap align-center ga-1 px-2 pt-2">
                  <v-chip size="x-small" variant="tonal">
                    {{ image.source === 'scraped' ? $t('product_advisory_scraped') : $t('product_advisory_manual') }}
                  </v-chip>
                  <v-chip v-if="!image.enabled" size="x-small" color="warning" variant="tonal">
                    <span class="image-review-label">{{ $t('product_advisory_pending_review') }}</span>
                  </v-chip>
                </div>
                <div class="d-flex align-center justify-space-between px-2">
                  <v-checkbox-btn
                    :model-value="image.enabled"
                    color="primary"
                    :aria-label="$t('product_advisory_use_image')"
                    :disabled="!canEditSelected || updatingImage === image.id"
                    @update:model-value="(enabled) => setImageEnabled(image, !!enabled)"
                  />
                  <v-btn v-if="canEditSelected" icon="mdi-delete-outline" size="x-small" variant="text" color="error" :aria-label="$t('delete')" @click="removeImage(image)" />
                </div>
                <v-text-field
                  v-model="image.caption"
                  :label="$t('product_advisory_image_caption')"
                  density="compact"
                  variant="underlined"
                  maxlength="500"
                  hide-details
                  class="px-2 pb-2"
                  :disabled="!canEditSelected || updatingImage === image.id"
                  @change="updateImageCaption(image)"
                />
              </v-card>
            </div>
            <div v-else class="cqa-empty cqa-panel">
              <v-icon icon="mdi-image-off-outline" size="32" aria-hidden="true" />
              <span>{{ $t('product_advisory_no_images') }}</span>
            </div>
          </template>
          <div v-else-if="loadingDetail" class="d-flex justify-center pa-8"><v-progress-circular indeterminate color="primary" /></div>
        </v-card-text>
        <v-card-actions>
          <v-spacer />
          <v-btn variant="text" @click="dialog = false">{{ $t('cancel') }}</v-btn>
          <v-btn color="primary" variant="flat" :loading="saving" :disabled="!canEditSelected || !detail || !sourceURLAcceptable || scraping || saving" data-testid="product-save" @click="save">
            {{ $t('save') }}
          </v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>

    <ProductAdvisoryLinkImportModal
      v-model="importDialog"
      :tenant-id="tenantId"
      :firecrawl-enabled="firecrawlEnabled"
      :job="latestImportJob"
      :items="importItems"
      @after-leave="focusBack"
      @started="handleImportStarted"
      @conflict="reloadLatestImport"
      @review="openImportReview"
    />
    <ProductAdvisoryImportImageReviewModal
      v-model="reviewDialog"
      :tenant-id="tenantId"
      :job-id="latestImportJob?.id || ''"
      :groups="reviewGroups"
      @after-leave="focusBack"
      @updated="handleImportReviewUpdated"
    />

    <v-snackbar v-model="snack" :color="snackColor" timeout="4000">{{ snackText }}</v-snackbar>
  </section>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../api'
import ProductAdvisoryImportImageReviewModal from './ProductAdvisoryImportImageReviewModal.vue'
import ProductAdvisoryLinkImportModal from './ProductAdvisoryLinkImportModal.vue'
import ViewModeToggle from './ViewModeToggle.vue'
import { useFocusBack } from '../utils/focusBack'
import {
  importReviewGroups,
  type ProductAdvisoryImportItem,
  type ProductAdvisoryImportJob,
  type ProductAdvisoryImportResponse,
} from './productAdvisoryImport'

type ProductGroup = {
  group_key?: string
  parent_code: string
  web_name: string
  product_category?: string
  catalog_missing?: boolean
  brand?: string
  variant_count: number
  has_content: boolean
  default_image_url?: string
  thumbnail_url?: string
  updated_at?: string
}

type ProductImage = {
  id: string
  url: string
  source: 'scraped' | 'upload'
  enabled: boolean
  sort_order: number
  caption: string
}

type ProductDetail = ProductGroup & {
  notes: string
  source_url: string
  source_title: string
  scraped_content: string
  source_summary?: string
  summary_error?: string
  images: ProductImage[]
}

const props = defineProps<{ tenantId: string; canEdit: boolean }>()
const { t } = useI18n()
const base = computed(() => `/tenants/${props.tenantId}/product-advisory`)
const products = ref<ProductGroup[]>([])
const total = ref(0)
const page = ref(1)
const perPage = 20
const totalPages = computed(() => Math.ceil(total.value / perPage))
const query = ref('')
const configured = ref<'all' | 'yes' | 'no'>('all')
const configuredOptions = computed(() => [
  { label: t('product_advisory_filter_all'), value: 'all' as const },
  { label: t('product_advisory_filter_ready'), value: 'yes' as const },
  { label: t('product_advisory_filter_missing'), value: 'no' as const },
])
const loading = ref(false)
const loadError = ref(false)
let listRequest = 0
let searchTimer: ReturnType<typeof setTimeout> | undefined

function productIdentity(product: ProductGroup) {
  return product.group_key || `${product.parent_code}\u0000${product.web_name}`
}

function productRouteKey(product: ProductGroup) {
  return product.group_key || product.parent_code
}

const importDialog = ref(false)
const reviewDialog = ref(false)
const firecrawlEnabled = ref<boolean | null>(null)
const latestImportJob = ref<ProductAdvisoryImportJob | null>(null)
const importItems = ref<ProductAdvisoryImportItem[]>([])
const importBase = computed(() => `/tenants/${props.tenantId}/product-advisory-imports`)
const importProcessedCount = computed(() => latestImportJob.value
  ? latestImportJob.value.succeeded_count + latestImportJob.value.failed_count + latestImportJob.value.unmatched_count + latestImportJob.value.skipped_count
  : 0)
const importProgress = computed(() => latestImportJob.value?.total_rows
  ? (importProcessedCount.value / latestImportJob.value.total_rows) * 100
  : 0)
const reviewGroups = computed(() => importReviewGroups(importItems.value))
let importRequest = 0
let importPollTimer: ReturnType<typeof setTimeout> | undefined

function stopImportPolling() {
  clearTimeout(importPollTimer)
  importPollTimer = undefined
}

function scheduleImportPoll() {
  stopImportPolling()
  if (latestImportJob.value?.status === 'running') {
    importPollTimer = setTimeout(() => { void pollImportJob() }, 2000)
  }
}

function setImportResponse(response: ProductAdvisoryImportResponse) {
  latestImportJob.value = response.job
  importItems.value = response.items || []
  scheduleImportPoll()
}

async function reloadLatestImport() {
  if (!props.canEdit) return
  const request = importRequest
  try {
    const { data } = await api.get<ProductAdvisoryImportResponse>(`${importBase.value}/latest`, { params: { review_queue: 1 } })
    if (request === importRequest) setImportResponse({ job: data?.job || null, items: data?.items || [] })
  } catch {
    if (request === importRequest) scheduleImportPoll()
  }
}

async function openImportDialog() {
  importDialog.value = true
  const request = importRequest
  try {
    const { data } = await api.get<{ enabled: boolean }>(`/tenants/${props.tenantId}/knowledge/firecrawl`)
    if (request === importRequest) firecrawlEnabled.value = !!data?.enabled
  } catch {
    if (request === importRequest) firecrawlEnabled.value = null
  }
}

async function pollImportJob() {
  const active = latestImportJob.value
  if (!active || active.status !== 'running') return
  const request = importRequest
  const baseURL = importBase.value
  const summaryOnly = !importDialog.value
  try {
    const { data } = await api.get<ProductAdvisoryImportResponse>(`${baseURL}/${encodeURIComponent(active.id)}`, {
      params: summaryOnly ? { summary: 1 } : undefined,
    })
    if (request !== importRequest || baseURL !== importBase.value || latestImportJob.value?.id !== active.id) return
    const summaryJob = data?.job
    if (!summaryJob) {
      scheduleImportPoll()
      return
    }
    if (summaryJob.status === 'running') {
      setImportResponse({ job: summaryJob, items: summaryOnly ? importItems.value : data.items })
      return
    }
    const completed = summaryOnly
      ? (await api.get<ProductAdvisoryImportResponse>(`${baseURL}/${encodeURIComponent(active.id)}`)).data
      : data
    if (request !== importRequest || baseURL !== importBase.value || latestImportJob.value?.id !== active.id) return
    setImportResponse({ job: completed?.job || summaryJob, items: completed?.items || [] })
    void loadProducts(page.value)
    if (!dialog.value && latestImportJob.value?.pending_image_count) openImportReview()
  } catch {
    if (request === importRequest && baseURL === importBase.value) scheduleImportPoll()
  }
}

function handleImportStarted(response: ProductAdvisoryImportResponse) {
  ++importRequest
  setImportResponse(response)
  if (response.job?.status !== 'running') {
    void loadProducts(page.value)
    if (response.job?.pending_image_count) openImportReview()
  }
}

function openImportReview() {
  if (!props.canEdit || !latestImportJob.value?.id || reviewGroups.value.length === 0) return
  importDialog.value = false
  reviewDialog.value = true
}

async function handleImportReviewUpdated() {
  const jobID = latestImportJob.value?.id
  const baseURL = importBase.value
  if (!jobID) return
  const request = importRequest
  try {
    const { data } = await api.get<ProductAdvisoryImportResponse>(`${baseURL}/${encodeURIComponent(jobID)}`)
    if (request !== importRequest || baseURL !== importBase.value || latestImportJob.value?.id !== jobID) return
    setImportResponse({ job: data?.job || latestImportJob.value, items: data?.items || [] })
    if (!reviewDialog.value && latestImportJob.value?.pending_image_count === 0) void reloadLatestImport()
  } catch {
    // The review modal keeps its own error state. The banner refreshes on the next page load.
  }
  if (request === importRequest) void loadProducts(page.value)
}

function safeURL(raw?: string) {
  const value = raw?.trim()
  if (!value) return ''
  try {
    const parsed = new URL(value)
    return ['https:', 'http:'].includes(parsed.protocol) ? parsed.toString() : ''
  } catch {
    return ''
  }
}

const protectedImages = ref<Record<string, string>>({})
const pendingImages = new Set<string>()
let imageGeneration = 0
function displayURL(raw?: string) {
  return safeURL(raw) || (raw ? protectedImages.value[raw] || '' : '')
}

async function prepareImage(raw?: string) {
  const prefix = `/api/v1${base.value}/`
  if (!raw?.startsWith(prefix) || protectedImages.value[raw] || pendingImages.has(raw)) return
  const generation = imageGeneration
  pendingImages.add(raw)
  try {
    const { data } = await api.get(raw.slice('/api/v1'.length), { responseType: 'blob' })
    if (generation !== imageGeneration) return
    protectedImages.value = { ...protectedImages.value, [raw]: URL.createObjectURL(data) }
  } catch {
    // The card keeps its image placeholder when the protected image cannot be read.
  } finally {
    if (generation === imageGeneration) pendingImages.delete(raw)
  }
}

function prepareImages(urls: Array<string | undefined>) {
  urls.forEach((url) => { void prepareImage(url) })
}

function releaseProtectedImages() {
  ++imageGeneration
  pendingImages.clear()
  Object.values(protectedImages.value).forEach((url) => URL.revokeObjectURL(url))
  protectedImages.value = {}
}

async function loadProducts(targetPage = page.value) {
  const request = ++listRequest
  page.value = targetPage
  loading.value = true
  try {
    const { data } = await api.get(base.value, {
      params: { page: targetPage, per_page: perPage, q: (query.value || '').trim() || undefined, configured: configured.value },
    })
    if (request !== listRequest) return
    products.value = data?.items || []
    total.value = data?.total || 0
    prepareImages(products.value.map((product) => product.thumbnail_url || product.default_image_url))
    loadError.value = false
  } catch {
    if (request === listRequest) loadError.value = true
  } finally {
    if (request === listRequest) loading.value = false
  }
}

function debouncedLoad() {
  clearTimeout(searchTimer)
  searchTimer = setTimeout(() => loadProducts(1), 300)
}

const dialog = ref(false)
const selected = ref<ProductGroup | null>(null)
const canEditSelected = computed(() => props.canEdit && !!selected.value && !selected.value.catalog_missing)
const detail = ref<ProductDetail | null>(null)
const summaryMessage = computed(() => {
  switch (detail.value?.summary_error) {
    case 'summary_no_ai': return 'kb_summary_no_ai'
    case 'summary_no_text': return 'kb_summary_no_text'
    case 'summary_failed': return 'kb_summary_failed'
    default: return 'product_advisory_summary_missing'
  }
})
const loadingDetail = ref(false)
const detailError = ref(false)
const form = ref({ notes: '', source_url: '' })
const editorThumbnail = computed(() => {
  const thumbnail = detail.value
    ? detail.value.images.find((image) => image.enabled)?.url
    : selected.value?.thumbnail_url
  return displayURL(thumbnail) || displayURL(detail.value?.default_image_url || selected.value?.default_image_url)
})
let detailRequest = 0

async function openProduct(product: ProductGroup) {
  selected.value = product
  detail.value = null
  sourceError.value = ''
  detailError.value = false
  dialog.value = true
  const request = ++detailRequest
  const routeKey = productRouteKey(product)
  loadingDetail.value = true
  try {
    const { data } = await api.get(`${base.value}/${encodeURIComponent(routeKey)}`)
    if (request !== detailRequest || !dialog.value) return
    const loaded = { ...product, ...data, images: data?.images || [] } as ProductDetail
    detail.value = loaded
    form.value = { notes: loaded.notes || '', source_url: loaded.source_url || '' }
    prepareImages(loaded.images.map((image) => image.url))
  } catch {
    if (request === detailRequest) detailError.value = true
  } finally {
    if (request === detailRequest) loadingDetail.value = false
  }
}

const focusBack = useFocusBack(() => dialog.value || importDialog.value || reviewDialog.value)
function resetEditor() {
  ++detailRequest
  selected.value = null
  detail.value = null
  sourceError.value = ''
}

const snack = ref(false)
const snackText = ref('')
const snackColor = ref('success')
function notify(message: string, color = 'success') {
  snackText.value = message
  snackColor.value = color
  snack.value = true
}

const saving = ref(false)
async function save() {
  if (!selected.value || !detail.value || !props.canEdit || !sourceURLAcceptable.value || saving.value || scraping.value) return
  const requestBase = base.value
  const routeKey = productRouteKey(selected.value)
  saving.value = true
  try {
    const { data } = await api.put(`${requestBase}/${encodeURIComponent(routeKey)}`, {
      notes: form.value.notes.trim(),
      source_url: form.value.source_url.trim(),
    })
    if (base.value !== requestBase || !selected.value || productRouteKey(selected.value) !== routeKey || !dialog.value || !detail.value) return
    const updated: ProductDetail = { ...detail.value, ...data }
    detail.value = updated
    form.value.source_url = updated.source_url
    notify(t('product_advisory_saved'))
    await loadProducts(page.value)
  } catch {
    notify(t('product_advisory_save_failed'), 'error')
  } finally {
    saving.value = false
  }
}

const validSourceURL = computed(() => !!safeURL(form.value.source_url))
const sourceURLAcceptable = computed(() => !form.value.source_url.trim() || validSourceURL.value)
const activeScrape = ref<{ base: string; routeKey: string } | null>(null)
const scraping = computed(() => !!selected.value && activeScrape.value?.base === base.value && activeScrape.value?.routeKey === productRouteKey(selected.value))
const sourceError = ref('')
async function scrape() {
  if (!selected.value || !detail.value || !validSourceURL.value || !props.canEdit || saving.value || activeScrape.value) return
  const requestBase = base.value
  const routeKey = productRouteKey(selected.value)
  const request = detailRequest
  activeScrape.value = { base: requestBase, routeKey }
  sourceError.value = ''
  try {
    const { data } = await api.post(`${requestBase}/${encodeURIComponent(routeKey)}/scrape`, {
      url: form.value.source_url.trim(),
    })
    if (base.value !== requestBase || !selected.value || productRouteKey(selected.value) !== routeKey || !dialog.value || !detail.value) return
    const updated: ProductDetail = {
      ...detail.value,
      ...data,
      summary_error: data?.summary_error,
      images: data?.images || detail.value.images,
    }
    detail.value = updated
    form.value.source_url = updated.source_url || form.value.source_url
    prepareImages(updated.images.map((image) => image.url))
    notify(t('product_advisory_scraped_ok'))
    void loadProducts(page.value)
  } catch (error: any) {
    if (request !== detailRequest || !dialog.value) return
    const code = error?.response?.data?.error || error?.response?.data?.message
    sourceError.value = code === 'firecrawl_not_configured' ? 'product_advisory_firecrawl_missing' : 'product_advisory_scrape_failed'
  } finally {
    activeScrape.value = null
  }
}

const imageInput = ref<HTMLInputElement | null>(null)
const uploadingImages = ref(false)
async function uploadImages(event: Event) {
  const input = event.currentTarget as HTMLInputElement
  const files = Array.from(input.files ?? [])
  input.value = ''
  if (!files.length || !selected.value || !props.canEdit || uploadingImages.value) return
  if (files.length > 8 || files.some((file) => file.size > 5 * 1024 ** 2) || files.reduce((sum, file) => sum + file.size, 0) > 11 * 1024 ** 2) {
    notify(t('product_advisory_image_size'), 'error')
    return
  }
  const body = new FormData()
  files.forEach((file) => body.append('images', file))
  const requestBase = base.value
  const routeKey = productRouteKey(selected.value)
  uploadingImages.value = true
  try {
    const { data } = await api.post(`${requestBase}/${encodeURIComponent(routeKey)}/images`, body, {
      headers: { 'Content-Type': 'multipart/form-data' },
    })
    if (base.value !== requestBase || !selected.value || productRouteKey(selected.value) !== routeKey || !detail.value) return
    const added = data?.images || []
    detail.value!.images.push(...added)
    prepareImages(added.map((image: ProductImage) => image.url))
    notify(t('product_advisory_images_added'))
    await loadProducts(page.value)
  } catch {
    notify(t('product_advisory_image_failed'), 'error')
  } finally {
    uploadingImages.value = false
  }
}

const updatingImage = ref('')
async function setImageEnabled(image: ProductImage, enabled: boolean) {
  if (!selected.value || !props.canEdit) return
  const requestBase = base.value
  const routeKey = productRouteKey(selected.value)
  updatingImage.value = image.id
  try {
    await api.patch(`${requestBase}/${encodeURIComponent(routeKey)}/images/${encodeURIComponent(image.id)}`, { enabled })
    if (base.value !== requestBase || !selected.value || productRouteKey(selected.value) !== routeKey) return
    image.enabled = enabled
    await loadProducts(page.value)
  } catch {
    notify(t('product_advisory_image_failed'), 'error')
  } finally {
    updatingImage.value = ''
  }
}

async function updateImageCaption(image: ProductImage) {
  if (!selected.value || !props.canEdit) return
  const requestBase = base.value
  const routeKey = productRouteKey(selected.value)
  updatingImage.value = image.id
  try {
    await api.patch(`${requestBase}/${encodeURIComponent(routeKey)}/images/${encodeURIComponent(image.id)}`, {
      caption: image.caption.trim(),
    })
  } catch {
    notify(t('product_advisory_image_failed'), 'error')
  } finally {
    updatingImage.value = ''
  }
}

async function removeImage(image: ProductImage) {
  if (!selected.value || !props.canEdit) return
  const requestBase = base.value
  const routeKey = productRouteKey(selected.value)
  try {
    await api.delete(`${requestBase}/${encodeURIComponent(routeKey)}/images/${encodeURIComponent(image.id)}`)
    if (base.value !== requestBase || !selected.value || productRouteKey(selected.value) !== routeKey || !detail.value) return
    detail.value!.images = detail.value!.images.filter((item) => item.id !== image.id)
    await loadProducts(page.value)
  } catch {
    notify(t('product_advisory_image_failed'), 'error')
  }
}

watch(() => props.tenantId, () => {
  ++listRequest
  ++detailRequest
  releaseProtectedImages()
  dialog.value = false
  products.value = []
  total.value = 0
  page.value = 1
  query.value = ''
  void loadProducts(1)
})
onMounted(() => loadProducts(1))
watch(() => [props.tenantId, props.canEdit] as const, () => {
  ++importRequest
  stopImportPolling()
  importDialog.value = false
  reviewDialog.value = false
  firecrawlEnabled.value = null
  setImportResponse({ job: null, items: [] })
  void reloadLatestImport()
}, { immediate: true })
watch(reviewDialog, (open) => {
  if (!open && latestImportJob.value?.pending_image_count === 0) void reloadLatestImport()
})
onBeforeUnmount(() => {
  ++listRequest
  ++detailRequest
  ++importRequest
  stopImportPolling()
  clearTimeout(searchTimer)
  releaseProtectedImages()
})

defineExpose({ loadProducts, products, openProduct, detail, form, save, scrape })
</script>

<style scoped>
/* The list is long: its foot stays in view, so the card may clip but not scroll. */
.products { overflow: clip; margin-bottom: 0; container: products / inline-size; }
.products-title { flex: 1 1 300px; min-width: 0; }
.products-title h2 { margin: 0; font-size: 1.125rem; font-weight: 700; line-height: 1.35; letter-spacing: -.01em; }
.products-title p { max-width: 74ch; }
.products-tools { flex-wrap: wrap; padding-top: 0; }
.products-tools > .v-text-field { flex: 1 1 240px; }
.products-body { position: relative; border-top: 1px solid var(--cqa-line); background: var(--cqa-tint); }
.products-loading { position: absolute; top: 0; z-index: 1; }
.product-grid { display: grid; grid-template-columns: repeat(auto-fill, minmax(200px, 1fr)); gap: 16px; margin: 0; padding: 20px; list-style: none; transition: opacity .2s ease; }
.product-grid.is-loading { opacity: .55; }
.product {
  position: relative; display: flex; flex-direction: column; min-width: 0; overflow: hidden;
  border: 1px solid var(--cqa-line); border-radius: 14px; background: rgb(var(--v-theme-surface));
  transition: transform .22s cubic-bezier(.2, .8, .2, 1), box-shadow .22s ease, border-color .22s ease;
  animation: product-in .42s cubic-bezier(.2, .8, .2, 1) backwards; animation-delay: calc(var(--index, 0) * 22ms);
}
@keyframes product-in { from { opacity: 0; transform: translateY(12px); } }
.product:hover, .product:focus-within { border-color: rgba(var(--v-theme-primary), .35); box-shadow: var(--cqa-shadow-float); transform: translateY(-3px); }
/* Shop photos come on white, in dark mode too. */
.product-photo { position: relative; display: grid; place-items: center; aspect-ratio: 4 / 3; overflow: hidden; background: #fff; color: #98a2b3; }
.product-photo .v-img { width: 100%; height: 100%; transition: transform .4s cubic-bezier(.2, .8, .2, 1); }
.product:hover .product-photo .v-img { transform: scale(1.05); }
.product-state { position: absolute; top: 10px; inset-inline-start: 10px; max-width: calc(100% - 20px); background: color-mix(in srgb, rgb(var(--tone)) 14%, rgb(var(--v-theme-surface))); }
.product-text { display: flex; flex: 1; flex-direction: column; gap: 3px; padding: 12px 14px 13px; border-top: 1px solid var(--cqa-line); overflow-wrap: anywhere; }
.product-kind, .product-code { color: var(--cqa-muted); font-size: .75rem; line-height: 1.45; }
.product-open { padding: 0; border: 0; background: transparent; color: inherit; font: inherit; font-size: .9375rem; font-weight: 650; line-height: 1.35; text-align: start; cursor: pointer; overflow-wrap: anywhere; }
/* The whole card opens the product, but its code can still be selected. */
.product-code { position: relative; z-index: 1; align-self: flex-start; }
.product-open::after { content: ''; position: absolute; inset: 0; border-radius: inherit; }
.product-open:focus-visible { outline: none; }
.product:has(.product-open:focus-visible) { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: 2px; }
.product-action { display: inline-flex; align-items: center; gap: 5px; margin-top: auto; padding-top: 8px; color: color-mix(in srgb, rgb(var(--v-theme-primary)) 75%, rgb(var(--v-theme-on-surface))); font-size: .8125rem; font-weight: 600; }
@container products (max-width: 560px) {
  .product-grid { grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 10px; padding: 12px; }
  .product-text { padding: 10px 11px 11px; }
  .product-state { top: 7px; inset-inline-start: 7px; padding-inline: 8px; font-size: .6875rem; }
  .products-title p { display: none; }
}

.editor-header { flex-wrap: nowrap !important; }
.editor-thumbnail { flex: none; width: 5rem; height: 5rem; background: #fff; border: 1px solid var(--cqa-line); color: #98a2b3; }
.editor-identity { min-width: 0; overflow-wrap: anywhere; }
.editor-name { margin: 0; font-size: 1.125rem; font-weight: 700; line-height: 1.35; }
.editor-meta { margin-top: 4px; color: var(--cqa-muted); font-size: .8125rem; font-weight: 400; line-height: 1.4; }
.editor-section { margin-block: 24px 14px; padding-top: 20px; border-top: 1px solid var(--cqa-line); }
h4 { margin: 0; font-size: .9375rem; font-weight: 650; line-height: 1.4; }
.source-card { margin-top: 12px; padding: 14px 16px; border-radius: var(--cqa-radius-inner); background: var(--cqa-tint); border: 1px solid var(--cqa-line); }
.source-card h4 { display: flex; align-items: center; gap: 7px; }
.source-card h4 .v-icon { color: rgb(var(--v-theme-primary)); }
.source-card p { margin-bottom: 0; }
.source-summary { white-space: pre-line; overflow-wrap: anywhere; }
.product-images { display: grid; grid-template-columns: repeat(auto-fill, minmax(150px, 1fr)); gap: 12px; }
.image-card { min-width: 0; }
.image-card.is-off .v-img { opacity: .55; }
.image-review-label { color: rgb(var(--v-theme-on-surface)); }
@media (max-width: 600px) { .editor-thumbnail { width: 4rem; height: 4rem; } }
@media (prefers-reduced-motion: reduce) {
  .product { animation: none; }
  .product, .product-photo .v-img { transition: none; }
}
</style>
