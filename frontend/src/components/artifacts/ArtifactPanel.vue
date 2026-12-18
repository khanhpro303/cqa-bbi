<template>
  <v-navigation-drawer
    :model-value="panel.isOpen"
    location="end"
    :permanent="mdAndUp"
    :temporary="!mdAndUp"
    :width="drawerWidth"
    :touchless="true"
    class="artifact-panel border-s"
    :class="{ 'artifact-panel--resizing': resizing }"
    data-testid="artifact-panel"
    @update:model-value="v => { if (!v) panel.close() }"
  >
    <div
      v-if="mdAndUp && !panel.expanded"
      class="ap-resize"
      role="separator"
      aria-orientation="vertical"
      :aria-label="$t('art_resize')"
      data-testid="artifact-resize"
      @pointerdown="startResize"
    />
    <div v-if="artifact" class="ap">
      <header class="ap-head">
        <v-icon class="ap-icon" color="primary">{{ artifactIcon(artifact) }}</v-icon>
        <div class="ap-title">
          <div class="ap-name" :title="artifact.name" data-testid="artifact-name">{{ artifact.name }}</div>
          <div class="ap-sub">
            {{ $t(kindKey(artifact)) }}<template v-if="artifact.size"> · {{ formatSize(artifact.size) }}</template>
          </div>
        </div>

        <v-menu v-if="panel.items.length > 1" location="bottom end">
          <template #activator="{ props: menu }">
            <v-btn v-bind="menu" size="small" variant="tonal" append-icon="mdi-chevron-down" class="ap-switch" data-testid="artifact-switch">
              {{ position }}/{{ panel.items.length }}
            </v-btn>
          </template>
          <v-list density="compact" max-width="360" data-testid="artifact-switch-list">
            <v-list-item
              v-for="item in panel.items"
              :key="item.id"
              :active="item.id === artifact.id"
              :prepend-icon="artifactIcon(item)"
              :title="item.name"
              :subtitle="formatSize(item.size)"
              @click="panel.select(item.id)"
            />
          </v-list>
        </v-menu>

        <v-btn-toggle v-if="hasSource" v-model="mode" mandatory density="compact" variant="outlined" divided class="ap-mode">
          <v-btn value="preview" size="small" :aria-label="$t('art_preview')" :title="$t('art_preview')" data-testid="artifact-mode-preview">
            <v-icon size="18">mdi-eye-outline</v-icon>
          </v-btn>
          <v-btn value="source" size="small" :aria-label="$t('art_source')" :title="$t('art_source')" data-testid="artifact-mode-source">
            <v-icon size="18">mdi-code-tags</v-icon>
          </v-btn>
        </v-btn-toggle>
        <v-btn v-if="copyText" icon variant="text" size="small" :aria-label="$t('art_copy')" :title="$t('art_copy')" data-testid="artifact-copy" @click="copy">
          <v-icon size="18">{{ copied ? 'mdi-check' : 'mdi-content-copy' }}</v-icon>
        </v-btn>
        <v-btn icon variant="text" size="small" :loading="downloading" :aria-label="$t('art_download')" :title="$t('art_download')" data-testid="artifact-download" @click="download">
          <v-icon size="18">mdi-download</v-icon>
        </v-btn>
        <v-btn
          v-if="mdAndUp"
          icon
          variant="text"
          size="small"
          :aria-label="$t(panel.expanded ? 'art_collapse' : 'art_expand')"
          :title="$t(panel.expanded ? 'art_collapse' : 'art_expand')"
          data-testid="artifact-expand"
          @click="panel.expanded = !panel.expanded"
        >
          <v-icon size="18">{{ panel.expanded ? 'mdi-arrow-collapse' : 'mdi-arrow-expand' }}</v-icon>
        </v-btn>
        <v-btn icon variant="text" size="small" :aria-label="$t('art_close')" :title="$t('art_close')" data-testid="artifact-close" @click="panel.close()">
          <v-icon size="20">mdi-close</v-icon>
        </v-btn>
      </header>
      <v-alert v-if="failed" type="error" variant="tonal" density="compact" class="mx-4 mt-2">{{ $t('art_download_failed') }}</v-alert>
      <div class="ap-body">
        <ArtifactView :key="`${artifact.tenantId}${artifact.href}`" :artifact="artifact" :source="mode === 'source'" @loaded="preview = $event" />
      </div>
    </div>
  </v-navigation-drawer>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useDisplay } from 'vuetify'
import ArtifactView from './ArtifactView.vue'
import { MIN_PANEL_WIDTH, useArtifactPanelStore } from '../../stores/artifactPanel'
import { artifactIcon, downloadArtifact, formatSize, kindKey, type ArtifactPreview } from './artifactKinds'

const panel = useArtifactPanelStore()
const { mdAndUp, width: viewport } = useDisplay()

// The side menu's rail and the least room the page keeps beside the panel.
const RAIL = 56
const PAGE_MIN = 360

const artifact = computed(() => panel.active)
const preview = ref<ArtifactPreview | null>(null)
const mode = ref<'preview' | 'source'>('preview')
const downloading = ref(false)
const failed = ref(false)
const copied = ref(false)
const resizing = ref(false)

const maxWidth = computed(() => Math.max(MIN_PANEL_WIDTH, viewport.value - RAIL - PAGE_MIN))
const drawerWidth = computed(() => {
  if (!mdAndUp.value) return viewport.value
  if (panel.expanded) return Math.max(MIN_PANEL_WIDTH, viewport.value - RAIL)
  return Math.min(panel.width, maxWidth.value)
})
const position = computed(() => panel.items.findIndex(a => a.id === artifact.value?.id) + 1)
const hasSource = computed(() => preview.value?.kind === 'markdown' || preview.value?.kind === 'html')
// What "copy" copies: the text, or a sheet as tab-separated rows.
const copyText = computed(() => {
  const p = preview.value
  if (!p) return ''
  if (p.text) return p.text
  const tb = p.tables?.[0]
  if (!tb) return ''
  return [tb.columns, ...tb.rows].map(row => row.join('\t')).join('\n')
})

watch(() => artifact.value?.id, () => {
  preview.value = null
  mode.value = 'preview'
  failed.value = false
  copied.value = false
})

async function download() {
  if (!artifact.value) return
  downloading.value = true
  failed.value = false
  try {
    await downloadArtifact(artifact.value)
  } catch {
    failed.value = true
  } finally {
    downloading.value = false
  }
}

async function copy() {
  try {
    await navigator.clipboard.writeText(copyText.value)
    copied.value = true
    setTimeout(() => { copied.value = false }, 1500)
  } catch {
    copied.value = false
  }
}

// The handle captures the pointer while it drags, so a frame under the
// pointer (an html report) cannot swallow the move or the release.
let handle: HTMLElement | null = null

function onMove(e: PointerEvent) {
  panel.setWidth(Math.min(maxWidth.value, window.innerWidth - e.clientX))
}

function stopResize(e?: PointerEvent) {
  resizing.value = false
  if (handle) {
    handle.removeEventListener('pointermove', onMove)
    handle.removeEventListener('pointerup', stopResize)
    handle.removeEventListener('pointercancel', stopResize)
    if (e && handle.hasPointerCapture?.(e.pointerId)) handle.releasePointerCapture(e.pointerId)
  }
  handle = null
}

function startResize(e: PointerEvent) {
  e.preventDefault()
  stopResize()
  handle = e.currentTarget as HTMLElement
  handle.setPointerCapture?.(e.pointerId)
  resizing.value = true
  handle.addEventListener('pointermove', onMove)
  handle.addEventListener('pointerup', stopResize)
  handle.addEventListener('pointercancel', stopResize)
}

function onKey(e: KeyboardEvent) {
  if (e.key === 'Escape' && panel.isOpen && !document.querySelector('.v-overlay--active')) panel.close()
}
window.addEventListener('keydown', onKey)
onBeforeUnmount(() => {
  stopResize()
  window.removeEventListener('keydown', onKey)
})
</script>

<style scoped>
.artifact-panel { overflow: visible; }
.artifact-panel--resizing { transition: none !important; user-select: none; }
.artifact-panel--resizing :deep(iframe) { pointer-events: none; }
.artifact-panel :deep(.v-navigation-drawer__content) { overflow: hidden; display: flex; flex-direction: column; }
.ap-resize {
  position: absolute;
  top: 0;
  bottom: 0;
  left: -4px;
  width: 8px;
  cursor: col-resize;
  z-index: 2;
}
.ap-resize:hover, .artifact-panel--resizing .ap-resize { background: rgba(var(--v-theme-primary), 0.25); }
.ap { display: flex; flex-direction: column; height: 100%; min-height: 0; }
.ap-head {
  display: flex;
  align-items: center;
  gap: 6px;
  padding: 10px 10px 10px 16px;
  border-bottom: 1px solid rgba(var(--v-theme-on-surface), 0.1);
  flex: 0 0 auto;
}
.ap-icon { flex: 0 0 auto; }
.ap-title { flex: 1; min-width: 0; margin-left: 4px; }
.ap-name { font-weight: 600; font-size: 14.5px; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
.ap-sub { font-size: 12px; color: rgba(var(--v-theme-on-surface), var(--v-medium-emphasis-opacity)); }
.ap-switch { text-transform: none; letter-spacing: 0; }
.ap-mode { height: 30px !important; }
.ap-body { flex: 1; min-height: 0; display: flex; flex-direction: column; }
</style>
