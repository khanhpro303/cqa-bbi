import { onUnmounted, ref, watch } from 'vue'
import type { Message } from '../../stores/conversations'
import { isImageFile, messageFiles, messageFileUrl } from './messageFiles'

/**
 * The pictures of the messages, by their address: what an <img> can show for it, or
 * 'loading'. Those the app keeps itself need the access token, so they are fetched.
 */
export function useAuthImages(messages: () => readonly Message[]) {
  const images = ref<Record<string, string>>({})

  async function load(url: string) {
    if (images.value[url]) return
    if (!url.startsWith('/api/')) {
      images.value[url] = url
      return
    }
    images.value[url] = 'loading'
    try {
      const token = localStorage.getItem('cqa_access_token')
      const response = await fetch(url, { headers: token ? { Authorization: `Bearer ${token}` } : {} })
      if (!response.ok) throw new Error(String(response.status))
      images.value[url] = URL.createObjectURL(await response.blob())
    } catch {
      delete images.value[url] // asked again with the next messages
    }
  }
  watch(messages, now => {
    for (const message of now) {
      const preview = message.quote?.file?.preview
      if (preview) void load(preview)
      for (const file of messageFiles(message.attachments)) {
        const url = isImageFile(file) && messageFileUrl(file)
        if (url) void load(url)
      }
    }
  }, { immediate: true })
  onUnmounted(() => {
    for (const url of Object.values(images.value)) if (url.startsWith('blob:')) URL.revokeObjectURL(url)
  })
  return images
}
