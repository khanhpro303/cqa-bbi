<!-- Which passages a question finds, as the bots would. Chatting with them is in components/test-chat. -->
<template>
  <v-card class="cqa-floating knowledge-playground">
    <section class="playground-panel" aria-labelledby="kb-search-title">
      <div class="playground-header">
        <h2 id="kb-search-title">{{ t('kb_search_title') }}</h2>
        <p>{{ t('kb_search_description') }}</p>
        <div class="playground-controls">
          <v-select v-model="searchAgent" :items="agents" :label="t('kb_as_label')" density="compact" hide-details class="agent-select" />
        </div>
        <v-select
          v-if="knownTags.length"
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
      <form class="playground-form" @submit.prevent="runSearch">
        <v-text-field v-model="searchQuery" :placeholder="t('kb_search_input')" :aria-label="t('kb_search_input')" density="compact" hide-details single-line maxlength="2000" />
        <v-btn type="submit" color="primary" variant="flat" icon="mdi-magnify" size="40" rounded="lg" :title="t('kb_search_button')" :aria-label="t('kb_search_button')"
          :disabled="!searchQuery.trim() || !!searchRequest" />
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
                <span class="hit-score">{{ t('kb_score') }} {{ hit.score.toFixed(3) }}</span>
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
import { computed, onBeforeUnmount, ref, shallowRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../api'
import type { KnowledgeImage } from '../api/knowledgeImages'

type Agent = 'public' | 'private'
type Hit = { document_id: string; title: string; content: string; score: number }

const props = withDefaults(defineProps<{ base: string; knownTags?: string[] }>(), { knownTags: () => [] })
const { t } = useI18n()
const agents = computed(() => [
  { title: t('kb_as_customer'), value: 'public' },
  { title: t('kb_as_staff'), value: 'private' },
])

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
watch(() => props.base, () => {
  clearSearch()
  searchAgent.value = 'public'
  searchTags.value = []
  searchQuery.value = ''
}, { flush: 'sync' })
onBeforeUnmount(() => searchRequest.value?.abort())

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

<style scoped src="./knowledgePlayground.css"></style>
