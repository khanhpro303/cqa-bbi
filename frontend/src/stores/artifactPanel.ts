import { defineStore } from 'pinia'
import { computed, ref } from 'vue'

// An artifact is a file an AI agent made for a person (a sheet, a report).
// Any page opens one here; the layout shows it in the side panel.
export interface ArtifactRef {
  id: string
  name: string
  contentType?: string
  size?: number
  // Where it is read: a path under /tenants/:tenantId (?view=1: preview).
  href: string
  tenantId: string
  // When it was made (for the switcher).
  at?: string
}

const WIDTH_KEY = 'cqa_artifact_panel_width'
export const MIN_PANEL_WIDTH = 360
export const DEFAULT_PANEL_WIDTH = 640

function savedWidth(): number {
  const n = Number(localStorage.getItem(WIDTH_KEY))
  return Number.isFinite(n) && n >= MIN_PANEL_WIDTH ? n : DEFAULT_PANEL_WIDTH
}

export const useArtifactPanelStore = defineStore('artifactPanel', () => {
  // The artifacts of what the person looks at (a run, a task tree): the
  // panel switches between them.
  const items = ref<ArtifactRef[]>([])
  const activeId = ref('')
  // Fills the content area (the side menu stays a rail).
  const expanded = ref(false)
  const width = ref(savedWidth())

  const active = computed(() => items.value.find(a => a.id === activeId.value) || null)
  const isOpen = computed(() => active.value !== null)

  // open shows artifact; siblings (which should include it) fill the switcher.
  function open(artifact: ArtifactRef, siblings: ArtifactRef[] = []) {
    const list = siblings.some(a => a.id === artifact.id) ? siblings : [...siblings, artifact]
    items.value = list.filter((a, i) => list.findIndex(b => b.id === a.id) === i)
    activeId.value = artifact.id
  }

  function select(id: string) {
    if (items.value.some(a => a.id === id)) activeId.value = id
  }

  function close() {
    activeId.value = ''
    items.value = []
    expanded.value = false
  }

  function setWidth(px: number) {
    width.value = Math.max(MIN_PANEL_WIDTH, Math.round(px))
    localStorage.setItem(WIDTH_KEY, String(width.value))
  }

  return { items, activeId, active, isOpen, expanded, width, open, select, close, setWidth }
})
