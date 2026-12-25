<!--
  A place where the 3D mascot stands. Its moves are in their own chunk with
  three.js; without 3D, or for a person who asked for less motion, the picture
  of the mascot stands there instead.
-->
<template>
  <div ref="host" class="mascot-stage" :class="{ 'mascot-stage--on': shown }" aria-hidden="true">
    <img v-if="flat" :src="picture" alt="" draggable="false">
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, useTemplateRef, watch } from 'vue'
import { useTheme } from 'vuetify'
import { safeAvatarUrl } from '../../utils/avatar'
import type { ActName, Player } from './mascot/player'

const props = withDefaults(defineProps<{
  name: string
  /** What it does as it appears. */
  first?: ActName[]
  working?: boolean
  /** The person turned the 3D off. */
  plain?: boolean
}>(), { first: () => [], working: false, plain: false })
/** It stands there and can be spoken for. */
const emit = defineEmits<{ ready: [] }>()

const host = useTemplateRef('host')
const theme = useTheme()
const shown = ref(false)
const failed = ref(false)
const picture = computed(() => safeAvatarUrl(`mascot:${props.name}`))
const calm = window.matchMedia?.('(prefers-reduced-motion: reduce)')
const still = props.plain || !!calm?.matches || !('WebGL2RenderingContext' in window)
const flat = computed(() => still || failed.value)
const look = computed(() => ({ dark: theme.current.value.dark }))

let player: Player | null = null
let gone = false

async function show(first: ActName[]) {
  if (still || !host.value) { emit('ready'); return }
  try {
    player ??= (await import('./mascot/player')).usePlayer()
    if (gone || !host.value) return
    const element = host.value
    const on = await player.open({
      element, name: props.name,
      onShown: value => { shown.value = value; failed.value = !value },
      onStanding: () => emit('ready'),
    }, look.value, first)
    if (gone) return
    failed.value = !on && !shown.value
    if (on && props.working) player.work(element, true)
    if (on) return
  } catch {
    // The chunk did not load: the picture is enough.
    failed.value = true
  }
  emit('ready')
}

onMounted(() => { void show(props.first) })
onBeforeUnmount(() => {
  gone = true
  if (host.value) player?.close(host.value)
})
watch(() => props.name, () => { void show(['greet']) })
watch(() => props.working, on => { if (host.value) player?.work(host.value, on) })
watch(look, value => { if (shown.value) player?.setLook(value) })

defineExpose({
  play(act: ActName) { if (host.value) player?.play(host.value, act) },
})
</script>

<style scoped>
.mascot-stage { position: relative; display: grid; place-items: center; }
/* What comes from above or from the side fades in there instead of being cut off. */
.mascot-stage :deep(canvas) {
  position: absolute;
  inset: 0;
  mask: linear-gradient(transparent, #000 11%), linear-gradient(90deg, transparent, #000 7%, #000 93%, transparent);
  mask-composite: intersect;
  animation: mascot-shown 0.25s ease-out;
}
@keyframes mascot-shown { from { opacity: 0; } }
.mascot-stage img { width: 62%; aspect-ratio: 1; border-radius: 50%; object-fit: cover; animation: mascot-in 0.35s cubic-bezier(0.2, 0.9, 0.3, 1.2); }
@keyframes mascot-in { from { opacity: 0; transform: scale(0.8); } }
@media (prefers-reduced-motion: reduce) { .mascot-stage img { animation: none; } }
</style>
