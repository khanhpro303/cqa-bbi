import { watch, type Ref } from 'vue'
import { useAppChatStore } from '../stores/appChat'
import { useArtifactPanelStore } from '../stores/artifactPanel'
import { useTestChatStore } from '../stores/testChat'

// An open artifact, the chat or the test chat takes the room: the side menu folds to its
// rail while one of them is open and comes back as it was when the last one
// closes. A menu the person folded or unfolded by hand meanwhile stays so.
export function useArtifactRail(rail: Ref<boolean>) {
  const panel = useArtifactPanelStore()
  const chat = useAppChatStore()
  const test = useTestChatStore()
  let before: boolean | null = null
  let ours = false
  const set = (value: boolean) => {
    ours = true
    rail.value = value
    ours = false
  }
  watch(rail, value => { if (!ours && before !== null) before = value }, { flush: 'sync' })
  watch(() => panel.isOpen || chat.visible || test.visible, open => {
    if (open && before === null) {
      before = rail.value
      set(true)
    } else if (!open && before !== null) {
      set(before)
      before = null
    }
  }, { immediate: true })
  return panel
}
