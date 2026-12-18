import { watch, type Ref } from 'vue'
import { useArtifactPanelStore } from '../stores/artifactPanel'

// An open artifact takes the room: the side menu folds to its rail while
// the panel is open and comes back as it was when the panel closes (a menu
// the person folded stays folded).
export function useArtifactRail(rail: Ref<boolean>) {
  const panel = useArtifactPanelStore()
  let before: boolean | null = null
  watch(() => panel.isOpen, open => {
    if (open && before === null) {
      before = rail.value
      rail.value = true
    } else if (!open && before !== null) {
      rail.value = before
      before = null
    }
  }, { immediate: true })
  return panel
}
