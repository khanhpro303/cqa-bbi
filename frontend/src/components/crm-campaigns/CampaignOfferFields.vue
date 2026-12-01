<template>
  <div>
    <v-row dense>
      <v-col cols="12" sm="6">
        <v-text-field
          v-model="offer.sku"
          :label="$t('campaign_offer_sku')"
          :rules="[required]"
          variant="outlined"
          density="comfortable"
        />
      </v-col>
      <v-col cols="12" sm="6">
        <v-text-field
          v-model.number="offer.historyMonths"
          type="number"
          min="1"
          max="24"
          step="1"
          :label="$t('campaign_offer_history')"
          :rules="[v => wholeNumber(v, 1, 24) || $t('campaign_offer_history_rule')]"
          variant="outlined"
          density="comfortable"
        />
      </v-col>
    </v-row>

    <v-select
      v-model="sourceType"
      :items="sourceOptions"
      item-title="title"
      item-value="value"
      :label="$t('campaign_offer_source')"
      variant="outlined"
      density="comfortable"
    />

    <template v-if="sourceType === 'document'">
      <v-autocomplete
        v-model="offer.documentId"
        v-model:search="documentSearch"
        :items="documentOptions"
        item-title="title"
        item-value="id"
        :label="$t('campaign_offer_document')"
        :no-data-text="$t('campaign_offer_document_empty')"
        :loading="documentsLoading"
        :rules="[required]"
        variant="outlined"
        density="comfortable"
        no-filter
      />
      <v-alert v-if="documentsError" type="error" variant="tonal" density="compact" class="mb-3">
        {{ $t('campaign_offer_document_error') }}
      </v-alert>
    </template>
    <template v-else>
      <div v-if="sourceType === 'website'" class="d-flex flex-wrap align-start ga-2">
        <v-text-field
          :model-value="offer.websiteUrl"
          :label="$t('campaign_offer_source_url')"
          :rules="[v => validWebsite(v) || $t('campaign_offer_source_url_rule')]"
          type="url"
          inputmode="url"
          variant="outlined"
          density="comfortable"
          class="flex-grow-1"
          @update:model-value="setWebsiteUrl"
        />
        <v-btn
          type="button"
          variant="tonal"
          color="primary"
          prepend-icon="mdi-web"
          :disabled="!validWebsite(offer.websiteUrl)"
          :loading="sourceLoading"
          @click="scrapeWebsite"
        >
          {{ $t('campaign_offer_scrape') }}
        </v-btn>
      </div>
      <div v-else class="d-flex flex-wrap align-center ga-2 mb-2">
        <v-btn
          type="button"
          variant="tonal"
          color="primary"
          prepend-icon="mdi-file-upload-outline"
          :loading="sourceLoading"
          @click="fileInput?.click()"
        >
          {{ $t('campaign_offer_upload') }}
        </v-btn>
        <input
          ref="fileInput"
          type="file"
          hidden
          accept=".pdf,.docx,.xlsx,.txt,.md,.csv,.html,.htm"
          @change="uploadFile"
        />
        <span class="text-caption text-medium-emphasis">{{ offer.sourceFilename || $t('campaign_offer_upload_info') }}</span>
      </div>
      <v-alert v-if="sourceError" type="error" variant="tonal" density="compact" class="mb-2">
        {{ sourceError }}
      </v-alert>
      <v-textarea
        v-model="offer.productMarkdown"
        :label="$t('campaign_offer_markdown')"
        :rules="[validateMarkdown]"
        :readonly="sourceLoading || (sourceType === 'website' && !offer.productMarkdown)"
        variant="outlined"
        density="comfortable"
        rows="4"
      />
    </template>

    <div class="d-flex flex-wrap align-start ga-2">
      <v-text-field
        v-model="offer.greetingTemplate"
        :label="$t('campaign_offer_greeting')"
        :hint="$t('campaign_offer_greeting_hint')"
        :rules="[v => String(v ?? '').includes(NAME_TOKEN) || $t('campaign_offer_greeting_required')]"
        variant="outlined"
        density="comfortable"
        class="flex-grow-1"
        persistent-hint
      />
      <v-btn type="button" variant="tonal" color="primary" :disabled="offer.greetingTemplate?.includes(NAME_TOKEN)" @click="insertName">
        {{ $t('campaign_offer_insert_name') }}
      </v-btn>
    </div>
    <v-textarea
      v-model="offer.prompt"
      :label="$t('campaign_offer_prompt')"
      :placeholder="$t('campaign_offer_prompt_hint')"
      :rules="[required]"
      variant="outlined"
      density="comfortable"
      rows="3"
      class="mt-2"
    />
    <v-switch v-model="remindersEnabled" color="primary" :label="$t('campaign_offer_reminder_enable')" hide-details />
    <template v-if="remindersEnabled">
      <v-text-field
        v-model.number="offer.maxReminders"
        type="number"
        min="1"
        max="10"
        step="1"
        :label="$t('campaign_offer_reminder_count')"
        :rules="[v => wholeNumber(v, 1, 10) || $t('campaign_offer_reminder_rule')]"
        variant="outlined"
        density="comfortable"
        class="mt-2"
      />
      <v-textarea
        v-model="offer.reminderPrompt"
        :label="$t('campaign_offer_reminder_prompt')"
        :hint="$t('campaign_offer_reminder_prompt_hint')"
        variant="outlined"
        density="comfortable"
        rows="2"
        persistent-hint
      />
    </template>
  </div>
</template>

<script setup lang="ts">
import { isAxiosError } from 'axios'
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { extractCampaignOfferSource, listCampaignOfferDocuments, scrapeCampaignOfferSource } from './campaignsApi'
import type { CampaignOffer, CampaignOfferSource } from './types'

const NAME_TOKEN = '{{name}}'
const MAX_SOURCE_CHARS = 24_000
const MAX_FILE_BYTES = 10 * 1024 * 1024
const { t, te } = useI18n()
const offer = defineModel<CampaignOffer>({ required: true })
const remindersEnabled = ref((offer.value.maxReminders ?? 0) > 0)
const fileInput = ref<HTMLInputElement | null>(null)
const documentSearch = ref('')
const documents = ref<{ id: string; title: string }[]>([])
const selectedDocument = ref<{ id: string; title: string }>()
const documentsLoading = ref(false)
const documentsError = ref(false)
const sourceLoading = ref(false)
const sourceError = ref('')
let sourceRequest: AbortController | undefined

const sourceOptions = computed(() => [
  { title: t('campaign_offer_source_manual'), value: 'manual' },
  { title: t('campaign_offer_source_document'), value: 'document' },
  { title: t('campaign_offer_source_website'), value: 'website' },
])
const sourceType = computed<CampaignOfferSource>({
  get: () => offer.value.sourceType,
  set: (sourceType) => {
    stopSourceRequest()
    offer.value = {
      ...offer.value,
      sourceType,
      documentId: undefined,
      productMarkdown: undefined,
      sourceFilename: undefined,
      websiteUrl: undefined,
    }
  },
})
const documentOptions = computed(() => {
  const id = offer.value.documentId
  if (!id || documents.value.some((doc) => doc.id === id)) return documents.value
  const selected = selectedDocument.value
  return [selected?.id === id ? selected : { id, title: id }, ...documents.value]
})

watch([sourceType, documentSearch], ([type, query], _, onCleanup) => {
  if (type !== 'document') return
  const request = new AbortController()
  documentsLoading.value = true
  documentsError.value = false
  const timer = setTimeout(async () => {
    try {
      const found = await listCampaignOfferDocuments(query.trim(), request.signal)
      if (request.signal.aborted) return
      documents.value = found
      selectedDocument.value = found.find((doc) => doc.id === offer.value.documentId) ?? selectedDocument.value
    } catch {
      if (!request.signal.aborted) documentsError.value = true
    } finally {
      if (!request.signal.aborted) documentsLoading.value = false
    }
  }, query ? 250 : 0)
  onCleanup(() => {
    clearTimeout(timer)
    request.abort()
    documentsLoading.value = false
  })
}, { immediate: true })

watch(() => offer.value.documentId, async (id, _, onCleanup) => {
  if (!id || id === selectedDocument.value?.id) return
  const selected = documents.value.find((doc) => doc.id === id)
  if (selected) {
    selectedDocument.value = selected
    return
  }
  const request = new AbortController()
  onCleanup(() => request.abort())
  try {
    const [found] = await listCampaignOfferDocuments('', request.signal, id)
    if (!request.signal.aborted && found) selectedDocument.value = found
  } catch {
    // Keep the saved ID visible while document search is unavailable.
  }
}, { immediate: true })

watch(remindersEnabled, (enabled) => {
  offer.value.maxReminders = enabled ? 1 : 0
})

function required(value: unknown) {
  return !!String(value ?? '').trim() || t('required')
}

function wholeNumber(value: unknown, low: number, high: number) {
  const number = Number(value)
  return Number.isInteger(number) && number >= low && number <= high
}

function validWebsite(value: unknown) {
  try {
    const url = new URL(String(value ?? '').trim())
    return url.protocol === 'https:' || url.protocol === 'http:'
  } catch {
    return false
  }
}

function validateMarkdown(value: unknown) {
  if (sourceLoading.value) return t('campaign_offer_source_pending')
  const count = [...String(value ?? '').trim()].length
  if (!count && sourceType.value === 'website') return t('campaign_offer_website_markdown_rule')
  return (count > 0 && count <= MAX_SOURCE_CHARS) || t('campaign_offer_markdown_rule')
}

function insertName() {
  const greeting = (offer.value.greetingTemplate ?? '').trimEnd()
  offer.value.greetingTemplate = greeting ? `${greeting} ${NAME_TOKEN}` : NAME_TOKEN
}

function stopSourceRequest() {
  sourceRequest?.abort()
  sourceLoading.value = false
  sourceError.value = ''
}

function setWebsiteUrl(value: string) {
  if (value === offer.value.websiteUrl) return
  stopSourceRequest()
  offer.value.websiteUrl = value
  offer.value.productMarkdown = undefined
}

async function readSource(read: (signal: AbortSignal) => Promise<string>, fileName?: string) {
  stopSourceRequest()
  const request = new AbortController()
  sourceRequest = request
  sourceLoading.value = true
  try {
    const markdown = await read(request.signal)
    if (request.signal.aborted) return
    offer.value.productMarkdown = markdown
    offer.value.sourceFilename = fileName
  } catch (error) {
    if (request.signal.aborted) return
    const code = isAxiosError<{ error?: string }>(error) ? error.response?.data?.error : undefined
    const key = `campaign_offer_error_${code}`
    sourceError.value = t(te(key) ? key : 'campaign_offer_source_error')
  } finally {
    if (!request.signal.aborted) sourceLoading.value = false
  }
}

async function uploadFile(event: Event) {
  const input = event.currentTarget as HTMLInputElement
  const file = input.files?.[0]
  input.value = ''
  if (!file) return
  if (file.size > MAX_FILE_BYTES) {
    sourceError.value = t('campaign_offer_error_file_too_large')
    return
  }
  await readSource((signal) => extractCampaignOfferSource(file, signal), file.name)
}

async function scrapeWebsite() {
  const url = offer.value.websiteUrl?.trim() ?? ''
  if (validWebsite(url)) await readSource(async (signal) => (await scrapeCampaignOfferSource(url, signal)).markdown)
}

onBeforeUnmount(stopSourceRequest)
</script>
