<template>
  <div ref="preview" class="transcript-image">
    <a v-if="src" :href="src" target="_blank" rel="noopener noreferrer" :aria-label="$t('cm_open_image')">
      <img :src="src" :alt="$t('cm_transcript_image')" loading="lazy" referrerpolicy="no-referrer" @error="useOriginal" />
    </a>
    <span v-else-if="loading || !nearViewport" class="text-caption">{{ $t('cm_image_loading') }}</span>
    <span v-else class="text-caption">{{ $t('cm_image_unavailable') }}</span>
  </div>
</template>

<script setup lang="ts">
import { computed, ref, useTemplateRef, watch } from 'vue'
import api from '../../api'
import type { TranscriptAttachment } from '../../utils/evidence-transcript'

const props = defineProps<{ attachment: TranscriptAttachment }>()
const preview = useTemplateRef('preview')
const nearViewport = ref(typeof IntersectionObserver === 'undefined')
const rasterTypes = new Set(['image/jpeg', 'image/png', 'image/webp', 'image/gif', 'image/bmp', 'image/avif'])
const src = ref('')
const loading = ref(false)
const original = computed(() => {
  try {
    const url = new URL(props.attachment.url || '')
    if ((url.protocol === 'https:' || url.protocol === 'http:') && !url.username && !url.password) {
      return url.href
    }
  } catch {
    return ''
  }
  return ''
})

function useOriginal() {
  src.value = src.value === original.value ? '' : original.value
}

watch(preview, (element, _, onCleanup) => {
  if (!element || nearViewport.value) return
  const observer = new IntersectionObserver(entries => {
    if (entries.some(entry => entry.isIntersecting)) {
      nearViewport.value = true
      observer.disconnect()
    }
  }, { rootMargin: '180px' })
  observer.observe(element)
  onCleanup(() => observer.disconnect())
})

watch([() => props.attachment.local_path, original, nearViewport], async ([path, remote, visible], _, onCleanup) => {
  const segments = path?.split('/')
  if (!segments || segments.some(part => !part || part === '.' || part === '..')) {
    src.value = remote
    loading.value = false
    return
  }
  if (!visible) return

  let blobUrl = ''
  const controller = new AbortController()
  onCleanup(() => {
    controller.abort()
    if (blobUrl) URL.revokeObjectURL(blobUrl)
  })
  src.value = ''
  loading.value = true
  try {
    const { data } = await api.get<Blob>('/files/' + segments.map(encodeURIComponent).join('/'), {
      responseType: 'blob',
      signal: controller.signal,
    })
    if (!controller.signal.aborted) {
      if (rasterTypes.has(data.type)) blobUrl = URL.createObjectURL(data)
      src.value = blobUrl || remote
    }
  } catch {
    if (!controller.signal.aborted) src.value = remote
  } finally {
    if (!controller.signal.aborted) loading.value = false
  }
}, { immediate: true })
</script>

<style scoped>
.transcript-image { display: block; min-width: 0; }
.transcript-image a { display: block; }
.transcript-image a:focus-visible { outline: 2px solid currentColor; outline-offset: 2px; }
.transcript-image img {
  display: block;
  max-width: min(100%, 20rem);
  max-height: 20rem;
  width: auto;
  height: auto;
  border-radius: 6px;
  object-fit: contain;
}
</style>
