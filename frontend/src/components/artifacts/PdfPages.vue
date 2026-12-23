<template>
  <div ref="scroller" class="pdf" data-testid="artifact-pdf">
    <div v-if="state === 'loading'" class="pdf-state">
      <v-progress-circular indeterminate color="primary" size="28" />
    </div>
    <div v-else-if="state === 'locked' || state === 'failed'" class="pdf-state text-medium-emphasis" :data-testid="`artifact-pdf-${state}`">
      <v-icon size="36" class="mb-2">{{ state === 'locked' ? 'mdi-file-lock-outline' : 'mdi-file-alert-outline' }}</v-icon>
      <div>{{ $t(state === 'locked' ? 'art_pdf_locked' : 'art_pdf_failed') }}</div>
    </div>
    <template v-else>
      <div
        v-for="page in pages"
        :key="page.number"
        :ref="el => watchPage(el as Element | null, page.number)"
        class="pdf-page"
        :style="{ aspectRatio: String(page.ratio) }"
        :data-page="page.number"
      />
    </template>
  </div>
</template>

<script setup lang="ts">
import { onBeforeUnmount, ref, shallowRef, watch } from 'vue'
import type { PDFDocumentLoadingTask, PDFDocumentProxy, RenderTask } from 'pdfjs-dist'

// Draws a PDF page by page as pages scroll into view, so a long file costs
// only the pages a person looks at.
const props = defineProps<{ blob: Blob }>()

const scroller = ref<HTMLElement | null>(null)
const state = ref<'loading' | 'ready' | 'locked' | 'failed'>('loading')
const pages = shallowRef<{ number: number, ratio: number }[]>([])

let task: PDFDocumentLoadingTask | null = null
let doc: PDFDocumentProxy | null = null
let observer: IntersectionObserver | null = null
let request = 0
const nodes = new Map<number, Element>()
const drawn = new Set<number>()
const renders = new Set<RenderTask>()

function reset() {
  request++
  observer?.disconnect()
  observer = null
  for (const r of renders) r.cancel()
  renders.clear()
  nodes.clear()
  drawn.clear()
  pages.value = []
  void task?.destroy()
  task = null
  doc = null
}

async function load() {
  reset()
  const id = request
  state.value = 'loading'
  try {
    const [{ openPdf }, data] = await Promise.all([import('./pdf'), props.blob.arrayBuffer()])
    if (id !== request) return
    task = openPdf(new Uint8Array(data))
    const opened = await task.promise
    const first = (await opened.getPage(1)).getViewport({ scale: 1 })
    if (id !== request) return
    doc = opened
    observer = new IntersectionObserver(entries => {
      for (const e of entries) if (e.isIntersecting) void draw(Number((e.target as HTMLElement).dataset.page))
    }, { root: scroller.value, rootMargin: '300px 0px' })
    // Pages take the first one's shape until they are drawn.
    pages.value = Array.from({ length: opened.numPages }, (_, i) => ({ number: i + 1, ratio: first.width / first.height }))
    state.value = 'ready'
  } catch (e) {
    if (id !== request) return
    state.value = (e as Error)?.name === 'PasswordException' ? 'locked' : 'failed'
  }
}

function watchPage(el: Element | null, number: number) {
  const before = nodes.get(number)
  if (before === el) return
  if (before) observer?.unobserve(before)
  if (!el) {
    nodes.delete(number)
    return
  }
  nodes.set(number, el)
  observer?.observe(el)
}

async function draw(number: number) {
  const box = nodes.get(number) as HTMLElement | undefined
  if (!doc || !box || drawn.has(number)) return
  drawn.add(number)
  const id = request
  try {
    const page = await doc.getPage(number)
    if (id !== request) return
    const base = page.getViewport({ scale: 1 })
    const density = Math.min(window.devicePixelRatio || 1, 2)
    const viewport = page.getViewport({ scale: Math.min(box.clientWidth || base.width, 1600) * density / base.width })
    const canvas = document.createElement('canvas')
    canvas.width = Math.floor(viewport.width)
    canvas.height = Math.floor(viewport.height)
    const render = page.render({ canvas, viewport })
    renders.add(render)
    try {
      await render.promise
    } finally {
      renders.delete(render)
    }
    if (id !== request) return
    box.style.aspectRatio = String(base.width / base.height)
    box.replaceChildren(canvas)
  } catch {
    // Scrolling back to the page draws it again.
    if (id === request) drawn.delete(number)
  }
}

watch(() => props.blob, load, { immediate: true })
onBeforeUnmount(reset)
</script>

<style scoped>
.pdf { flex: 1; min-height: 0; overflow: auto; padding: 12px; background: rgba(var(--v-theme-on-surface), 0.06); }
.pdf-state { display: flex; flex-direction: column; align-items: center; justify-content: center; padding: 48px 16px; text-align: center; }
.pdf-page { width: 100%; background: #fff; border-radius: 4px; box-shadow: 0 1px 4px rgba(0, 0, 0, 0.18); overflow: hidden; }
/* A page still being drawn. */
.pdf-page:empty { animation: pdf-draw 1.2s ease-in-out infinite alternate; }
@keyframes pdf-draw { from { background: #fff; } to { background: #ececec; } }
.pdf-page + .pdf-page { margin-top: 12px; }
.pdf-page :deep(canvas) { display: block; width: 100%; height: auto; }
</style>
