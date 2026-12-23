<template>
  <div class="av" data-testid="artifact-view">
    <div v-if="loading" class="av-state">
      <v-progress-circular indeterminate color="primary" size="28" />
    </div>
    <v-alert v-else-if="error" type="error" variant="tonal" density="compact" class="ma-4" data-testid="artifact-error">
      {{ $t('art_load_failed') }}
      <template #append>
        <v-btn size="small" variant="text" @click="load">{{ $t('art_retry') }}</v-btn>
      </template>
    </v-alert>

    <template v-else-if="preview">
      <v-alert v-if="preview.truncated" type="info" variant="tonal" density="compact" class="av-note" data-testid="artifact-truncated">
        {{ $t('art_truncated') }}
      </v-alert>

      <!-- Source of a markdown or html artifact -->
      <pre v-if="source && hasSource" class="av-pre" data-testid="artifact-source">{{ preview.text }}</pre>

      <!-- Document -->
      <!-- eslint-disable-next-line vue/no-v-html -- sanitized by DOMPurify -->
      <article v-else-if="preview.kind === 'markdown'" class="av-md" data-testid="artifact-markdown" v-html="markdownHTML" />

      <!-- Laid-out report: a frame that runs no script and loads nothing -->
      <iframe
        v-else-if="preview.kind === 'html'"
        class="av-frame"
        sandbox="allow-popups"
        referrerpolicy="no-referrer"
        :title="preview.name"
        :srcdoc="frameDoc"
        data-testid="artifact-html"
      />

      <!-- Word file: the same closed frame -->
      <iframe
        v-else-if="preview.kind === 'docx'"
        class="av-frame"
        sandbox="allow-popups"
        referrerpolicy="no-referrer"
        :title="preview.name"
        :srcdoc="docxDoc"
        data-testid="artifact-docx"
      />

      <PdfPages v-else-if="preview.kind === 'pdf' && file" :blob="file" />

      <!-- Sheets -->
      <div v-else-if="preview.kind === 'table'" class="av-tables" data-testid="artifact-table">
        <v-tabs v-if="tables.length > 1" v-model="sheet" density="compact" color="primary" show-arrows class="av-sheets">
          <v-tab v-for="(tb, i) in tables" :key="i" :value="i" :data-testid="`artifact-sheet-${i}`">{{ tb.name || `#${i + 1}` }}</v-tab>
        </v-tabs>
        <div v-if="table" class="av-table-wrap">
          <table class="av-table">
            <thead>
              <tr>
                <th class="av-rownum">#</th>
                <th v-for="(col, c) in table.columns" :key="c">{{ col }}</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="(row, r) in table.rows" :key="r">
                <td class="av-rownum">{{ r + 1 }}</td>
                <td v-for="(cell, c) in row" :key="c" :class="{ 'av-num': isNumber(cell) }">{{ cell }}</td>
              </tr>
            </tbody>
          </table>
          <div v-if="!table.rows.length" class="av-state text-medium-emphasis">{{ $t('art_empty_table') }}</div>
        </div>
        <div v-if="table" class="av-foot">{{ $t('art_rows', { shown: table.rows.length, total: table.total_rows }) }}</div>
      </div>

      <div v-else-if="preview.kind === 'image'" class="av-image">
        <img v-if="imageURL" :src="imageURL" :alt="preview.name" data-testid="artifact-image">
      </div>

      <pre v-else-if="preview.kind === 'text' || preview.kind === 'code'" class="av-pre" data-testid="artifact-text">{{ preview.text }}</pre>

      <div v-else class="av-state text-medium-emphasis" data-testid="artifact-binary">
        <v-icon size="40" class="mb-2">mdi-file-outline</v-icon>
        <div>{{ $t(preview.too_large ? 'art_too_large' : 'art_no_preview') }}</div>
      </div>
    </template>
  </div>
</template>

<script setup lang="ts">
import { computed, defineAsyncComponent, onBeforeUnmount, ref, shallowRef, watch } from 'vue'
import type { ArtifactRef } from '../../stores/artifactPanel'
import { framedHTML, loadBlob, loadPreview, renderMarkdown, type ArtifactPreview } from './artifactKinds'

const PdfPages = defineAsyncComponent(() => import('./PdfPages.vue'))

const props = defineProps<{ artifact: ArtifactRef, source?: boolean }>()
const emit = defineEmits<{ (e: 'loaded', preview: ArtifactPreview): void }>()

const preview = ref<ArtifactPreview | null>(null)
const loading = ref(false)
const error = ref(false)
const sheet = ref(0)
const imageURL = ref('')
// The file itself, for the kinds drawn here (pdf).
const file = shallowRef<Blob | null>(null)
const docxDoc = ref('')
let request = 0

const hasSource = computed(() => preview.value?.kind === 'markdown' || preview.value?.kind === 'html')
const tables = computed(() => preview.value?.tables || [])
const table = computed(() => tables.value[sheet.value] || tables.value[0] || null)

const markdownHTML = computed(() => preview.value?.kind === 'markdown' ? renderMarkdown(preview.value.text || '') : '')
const frameDoc = computed(() => preview.value?.kind === 'html' ? framedHTML(preview.value.text || '') : '')

function isNumber(cell: string): boolean {
  return /^-?[\d.,]+%?$/.test(cell.trim()) && /\d/.test(cell)
}

function dropImage() {
  if (imageURL.value) URL.revokeObjectURL(imageURL.value)
  imageURL.value = ''
}

async function load() {
  const id = ++request
  loading.value = true
  error.value = false
  preview.value = null
  sheet.value = 0
  file.value = null
  docxDoc.value = ''
  dropImage()
  try {
    const data = await loadPreview(props.artifact)
    if (id !== request) return
    if (data.kind === 'image' || data.kind === 'pdf' || data.kind === 'docx') {
      const blob = await loadBlob(props.artifact)
      if (id !== request) return
      if (data.kind === 'image') imageURL.value = URL.createObjectURL(blob)
      else if (data.kind === 'pdf') file.value = blob
      else {
        const html = await import('./docx').then(m => m.docxHTML(blob))
        if (id !== request) return
        docxDoc.value = framedHTML(html)
      }
    }
    preview.value = data
    emit('loaded', data)
  } catch {
    if (id === request) error.value = true
  } finally {
    if (id === request) loading.value = false
  }
}

watch(() => `${props.artifact.tenantId}${props.artifact.href}`, load, { immediate: true })
onBeforeUnmount(() => { request++; dropImage() })
</script>

<style scoped>
.av { height: 100%; display: flex; flex-direction: column; min-height: 0; }
.av-state { display: flex; flex-direction: column; align-items: center; justify-content: center; padding: 48px 16px; text-align: center; }
.av-note { margin: 12px 16px 0; flex: 0 0 auto; }
.av-pre {
  margin: 0;
  padding: 16px 20px;
  flex: 1;
  overflow: auto;
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  font-size: 12.5px;
  line-height: 1.55;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}
.av-md {
  padding: 20px 28px 32px;
  overflow: auto;
  flex: 1;
  font-size: 14.5px;
  line-height: 1.65;
  overflow-wrap: anywhere;
}
.av-md :deep(h1) { font-size: 1.6em; font-weight: 700; margin: .2em 0 .6em; line-height: 1.3; }
.av-md :deep(h2) { font-size: 1.3em; font-weight: 700; margin: 1.2em 0 .5em; }
.av-md :deep(h3) { font-size: 1.1em; font-weight: 600; margin: 1em 0 .4em; }
.av-md :deep(p), .av-md :deep(ul), .av-md :deep(ol) { margin: 0 0 .8em; }
.av-md :deep(ul), .av-md :deep(ol) { padding-left: 1.4em; }
.av-md :deep(a) { color: rgb(var(--v-theme-primary)); }
.av-md :deep(code) {
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  font-size: .9em;
  padding: 1px 4px;
  border-radius: 4px;
  background: rgba(var(--v-theme-on-surface), 0.06);
}
.av-md :deep(pre) { padding: 10px 12px; border-radius: 8px; background: rgba(var(--v-theme-on-surface), 0.05); overflow: auto; }
.av-md :deep(pre code) { padding: 0; background: none; }
.av-md :deep(blockquote) { margin: 0 0 .8em; padding-left: 12px; border-left: 3px solid rgba(var(--v-theme-on-surface), 0.15); color: rgba(var(--v-theme-on-surface), var(--v-medium-emphasis-opacity)); }
.av-md :deep(table) { border-collapse: collapse; margin: 0 0 1em; font-size: .92em; display: block; overflow-x: auto; }
.av-md :deep(th), .av-md :deep(td) { border: 1px solid rgba(var(--v-theme-on-surface), 0.12); padding: 6px 10px; text-align: left; }
.av-md :deep(th) { background: rgba(var(--v-theme-on-surface), 0.04); font-weight: 600; }
.av-md :deep(hr) { border: 0; border-top: 1px solid rgba(var(--v-theme-on-surface), 0.12); margin: 1.2em 0; }
.av-frame { flex: 1; width: 100%; border: 0; background: #fff; min-height: 0; }
.av-tables { display: flex; flex-direction: column; flex: 1; min-height: 0; }
.av-sheets { flex: 0 0 auto; border-bottom: 1px solid rgba(var(--v-theme-on-surface), 0.08); }
.av-table-wrap { flex: 1; overflow: auto; min-height: 0; }
.av-table { border-collapse: separate; border-spacing: 0; font-size: 13px; min-width: 100%; }
.av-table th, .av-table td {
  padding: 6px 12px;
  border-bottom: 1px solid rgba(var(--v-theme-on-surface), 0.08);
  border-right: 1px solid rgba(var(--v-theme-on-surface), 0.05);
  white-space: nowrap;
  max-width: 420px;
  overflow: hidden;
  text-overflow: ellipsis;
  text-align: left;
}
.av-table th {
  position: sticky;
  top: 0;
  z-index: 1;
  font-weight: 600;
  background: rgb(var(--v-theme-surface));
  box-shadow: inset 0 -1px 0 rgba(var(--v-theme-on-surface), 0.12);
}
.av-table tbody tr:hover td { background: rgba(var(--v-theme-primary), 0.04); }
.av-rownum { color: rgba(var(--v-theme-on-surface), var(--v-disabled-opacity)); font-variant-numeric: tabular-nums; width: 1%; text-align: right !important; }
.av-num { text-align: right !important; font-variant-numeric: tabular-nums; }
.av-foot {
  flex: 0 0 auto;
  padding: 6px 16px;
  font-size: 12px;
  color: rgba(var(--v-theme-on-surface), var(--v-medium-emphasis-opacity));
  border-top: 1px solid rgba(var(--v-theme-on-surface), 0.08);
}
.av-image { flex: 1; overflow: auto; display: flex; align-items: flex-start; justify-content: center; padding: 16px; }
.av-image img { max-width: 100%; height: auto; border-radius: 6px; }
</style>
