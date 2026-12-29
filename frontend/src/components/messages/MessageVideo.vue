<!--
  A video of a message: a still tile that plays where it stands. Our copy needs the
  access token and can be large, so it is read only when the person presses play.
-->
<template>
  <div class="message-video">
    <video v-if="source && !failed" :src="source" :poster="poster || undefined" class="message-video__frame" controls autoplay playsinline @error="failed = true" />
    <button v-else type="button" class="message-video__frame" :disabled="loading" :aria-label="t('msg_play_video')" :title="t('msg_play_video')" @click="play">
      <img v-if="poster && !posterFailed" :src="poster" alt="" @error="posterFailed = true">
      <v-progress-circular v-if="loading" indeterminate size="32" width="3" />
      <v-icon v-else :icon="failed ? 'mdi-video-off-outline' : 'mdi-play-circle'" size="48" aria-hidden="true" />
    </button>
    <div v-if="failed" class="message-video__failed" role="status">{{ t('msg_video_failed') }}</div>
    <ChatAttachmentLink :file-name="file.name || 'video.mp4'" :local-path="file.local_path" :external-url="file.url" />
  </div>
</template>

<script setup lang="ts">
import { onUnmounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../../api'
import ChatAttachmentLink from '../ChatAttachmentLink.vue'
import type { MessageFile } from './messageFiles'

const props = defineProps<{ file: MessageFile; poster?: string }>()
const { t } = useI18n()

const source = ref('')
const loading = ref(false)
const failed = ref(false)
const posterFailed = ref(false)
let gone = false

async function play() {
  const { local_path: path, url } = props.file
  // Pressed again after it failed: read anew.
  if (source.value.startsWith('blob:')) URL.revokeObjectURL(source.value)
  source.value = ''
  failed.value = false
  if (!path) {
    if (url?.startsWith('https://')) source.value = url
    else failed.value = true
    return
  }
  loading.value = true
  try {
    const { data } = await api.get<Blob>('/files/' + path.split('/').map(encodeURIComponent).join('/'), { responseType: 'blob', timeout: 0 })
    // A copy kept for download only comes without a video type.
    const type = /\.webm$/i.test(path) ? 'video/webm' : 'video/mp4'
    if (!gone) source.value = URL.createObjectURL(new Blob([data], { type }))
  } catch {
    failed.value = true
  } finally {
    loading.value = false
  }
}

onUnmounted(() => {
  gone = true
  if (source.value.startsWith('blob:')) URL.revokeObjectURL(source.value)
})
</script>

<style scoped>
.message-video { display: grid; justify-items: start; gap: 4px; inline-size: 280px; max-inline-size: 100%; }
.message-video__frame { display: grid; place-items: center; inline-size: 100%; aspect-ratio: 16 / 9; max-block-size: 360px; overflow: hidden; border: 0; border-radius: 12px; background: #111; color: #fff; }
video.message-video__frame { aspect-ratio: auto; object-fit: contain; }
button.message-video__frame { cursor: pointer; }
button.message-video__frame:disabled { cursor: progress; }
button.message-video__frame:focus-visible { outline: 2px solid var(--thread-accent); outline-offset: 2px; }
.message-video__frame > * { grid-area: 1 / 1; }
.message-video__frame img { inline-size: 100%; block-size: 100%; object-fit: cover; }
.message-video__frame .v-icon { position: relative; filter: drop-shadow(0 0 4px rgb(0 0 0 / 0.6)); }
.message-video__failed { font-size: 0.8125rem; font-style: italic; opacity: 0.8; }
</style>
