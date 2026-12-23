<template>
  <v-menu
    v-if="localPath"
    v-model="peek"
    :disabled="!artifact"
    :open-on-click="false"
    :open-on-hover="canHover"
    :open-delay="300"
    :close-delay="200"
    :close-on-content-click="false"
    location="top"
    max-width="none"
  >
    <template #activator="{ props: hover }">
      <v-chip
        v-bind="hover"
        ref="chip"
        tag="button"
        type="button"
        size="x-small"
        variant="tonal"
        class="mr-1"
        :disabled="downloading"
        :title="artifact ? undefined : $t('attachment_no_preview')"
        data-testid="chat-attachment"
        @click="open"
      >
        <v-icon start size="12">{{ artifact ? artifactIcon(artifact) : 'mdi-paperclip' }}</v-icon>
        {{ fileName }}
      </v-chip>
    </template>
    <v-card v-if="artifact" class="peek" elevation="8" data-testid="attachment-peek">
      <header class="peek-head">
        <v-icon size="18" color="primary">{{ artifactIcon(artifact) }}</v-icon>
        <span class="peek-name" :title="fileName">{{ fileName }}</span>
        <v-btn icon variant="text" size="x-small" :loading="downloading" :aria-label="$t('art_download')" :title="$t('art_download')" data-testid="attachment-peek-download" @click="download">
          <v-icon size="18">mdi-download</v-icon>
        </v-btn>
        <v-btn v-if="!inOverlay" icon variant="text" size="x-small" :aria-label="$t('art_open_large')" :title="$t('art_open_large')" data-testid="attachment-peek-open" @click="open">
          <v-icon size="18">mdi-arrow-expand</v-icon>
        </v-btn>
        <v-btn v-else icon variant="text" size="x-small" :aria-label="$t('art_close')" :title="$t('art_close')" @click="peek = false">
          <v-icon size="18">mdi-close</v-icon>
        </v-btn>
      </header>
      <div class="peek-body">
        <ArtifactView :artifact="artifact" />
      </div>
    </v-card>
  </v-menu>
  <v-chip v-else size="x-small" variant="tonal" class="mr-1" :href="safeExternalUrl" :target="safeExternalUrl ? '_blank' : undefined" rel="noopener noreferrer">
    <v-icon start size="12">mdi-paperclip</v-icon>
    {{ fileName }}
  </v-chip>
  <span v-if="downloadFailed" role="status" class="text-caption ml-1">
    {{ $t('attachment_download_failed') }}
  </span>
</template>

<script setup lang="ts">
import { computed, defineAsyncComponent, onMounted, ref, type ComponentPublicInstance } from 'vue'
import api from '../api'
import { useArtifactPanelStore } from '../stores/artifactPanel'
import { artifactIcon, artifactOfMessageFile } from './artifacts/artifactKinds'

const ArtifactView = defineAsyncComponent(() => import('./artifacts/ArtifactView.vue'))

const props = defineProps<{ fileName: string; localPath?: string; externalUrl?: string }>()
const safeExternalUrl = computed(() => {
  const value = props.externalUrl?.trim()
  if (!value || !/^https?:\/\//i.test(value)) return undefined
  try {
    const parsed = new URL(value)
    return parsed.username || parsed.password ? undefined : parsed.href
  } catch {
    return undefined
  }
})
const downloading = ref(false)
const downloadFailed = ref(false)

// The file as the artifact panel reads it; null when it has no preview.
const artifact = computed(() => artifactOfMessageFile(props.fileName, props.localPath))
const peek = ref(false)
const chip = ref<ComponentPublicInstance | null>(null)
// A tap also raises mouseenter, so a touch screen opens only by tapping.
const canHover = window.matchMedia?.('(hover: hover) and (pointer: fine)').matches ?? false
// The panel lies under a dialog: in one, the card is the preview.
const inOverlay = ref(false)
onMounted(() => { inOverlay.value = !!(chip.value?.$el as HTMLElement | undefined)?.closest?.('.v-overlay') })

function open() {
  if (!artifact.value) return download()
  if (inOverlay.value) {
    peek.value = true
    return
  }
  peek.value = false
  useArtifactPanelStore().open(artifact.value)
}

async function download() {
  if (!props.localPath || downloading.value) return
  const segments = props.localPath.split('/')
  if (segments.some(part => !part || part === '.' || part === '..')) {
    downloadFailed.value = true
    return
  }

  downloading.value = true
  downloadFailed.value = false
  const fileName = props.fileName
  try {
    const path = segments.map(part => encodeURIComponent(part)).join('/')
    const { data } = await api.get<Blob>('/files/' + path, { responseType: 'blob' })
    const url = URL.createObjectURL(data)
    try {
      const link = document.createElement('a')
      link.href = url
      link.download = fileName
      link.click()
    } finally {
      window.setTimeout(() => URL.revokeObjectURL(url), 0)
    }
  } catch {
    downloadFailed.value = true
  } finally {
    downloading.value = false
  }
}
</script>

<style scoped>
.peek { display: flex; flex-direction: column; width: min(460px, calc(100vw - 24px)); height: min(440px, 70vh); }
.peek-head { display: flex; align-items: center; gap: 4px; padding: 6px 6px 6px 12px; border-bottom: 1px solid rgba(var(--v-theme-on-surface), 0.1); flex: 0 0 auto; }
.peek-name { flex: 1; min-width: 0; margin-left: 4px; font-size: 13px; font-weight: 600; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
.peek-body { flex: 1; min-height: 0; }
</style>
