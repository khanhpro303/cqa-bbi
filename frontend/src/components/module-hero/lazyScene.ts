import { defineAsyncComponent, onBeforeUnmount, onMounted, ref } from 'vue'

/** The 3D part, in its own chunk with three.js. */
export const ModuleScene = defineAsyncComponent(() => import('./ModuleScene.vue'))

/** True once the page has had its first moment. Stays false where the browser has no 3D. */
export function useSceneReady() {
  const ready = ref(false)
  let waiting = 0
  onMounted(() => {
    if (!('WebGL2RenderingContext' in window)) return
    waiting = window.setTimeout(() => { ready.value = true }, 120)
  })
  onBeforeUnmount(() => clearTimeout(waiting))
  return ready
}
