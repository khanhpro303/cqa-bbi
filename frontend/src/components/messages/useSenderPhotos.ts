import { computed, ref, watch } from 'vue'
import api from '../../api'

const BATCH = 100
/** Someone without a photo is asked about again after this long: the server keeps the answers. */
const ASK_AGAIN = 10 * 60 * 1000

export interface SenderMessage {
  id: string
  /** Tells who wrote it apart; only there when their channel can give a photo. */
  sender_key?: string
  sender_avatar_url?: string
}
export interface SenderThread { conversationId: string; messages: readonly SenderMessage[] }

/**
 * The photos of who wrote the messages. Those the server has at hand come with
 * the messages; the others are asked for after, one message for each person, so
 * no conversation waits for Zalo or Meta. All messages of a person get the same
 * photo. Without one, they keep their initials.
 */
export function useSenderPhotos(tenantId: () => string, threads: () => readonly SenderThread[]) {
  const found = ref<Record<string, string>>({})
  const asked = new Map<string, number>()

  const given = computed(() => {
    const photos: Record<string, string> = {}
    for (const { messages } of threads()) {
      for (const message of messages) if (message.sender_key && message.sender_avatar_url) photos[message.sender_key] = message.sender_avatar_url
    }
    return photos
  })
  /** Who has no photo yet, with a message of theirs to ask by. */
  const missing = computed(() => {
    const people = new Map<string, { conversationId: string; messageId: string }>()
    for (const { conversationId, messages } of threads()) {
      for (const { id, sender_key: key } of messages) {
        if (key && !given.value[key] && !found.value[key]) people.set(key, { conversationId, messageId: id })
      }
    }
    return people
  })

  watch(tenantId, () => { asked.clear(); found.value = {} })
  watch(() => [tenantId(), [...missing.value.keys()].join(',')], () => {
    const tenant = tenantId(), now = Date.now()
    const byConversation = new Map<string, Map<string, string>>()
    for (const [key, { conversationId, messageId }] of missing.value) {
      if (now - (asked.get(key) ?? 0) < ASK_AGAIN) continue
      asked.set(key, now)
      byConversation.set(conversationId, (byConversation.get(conversationId) ?? new Map<string, string>()).set(messageId, key))
    }
    for (const [conversationId, keys] of byConversation) void ask(tenant, conversationId, keys)
  }, { immediate: true })

  async function ask(tenant: string, conversationId: string, keys: Map<string, string>) {
    const ids = [...keys.keys()]
    for (let at = 0; at < ids.length; at += BATCH) {
      const batch = ids.slice(at, at + BATCH)
      try {
        const { data } = await api.get(`/tenants/${tenant}/conversations/${conversationId}/sender-avatars`, { params: { message_ids: batch.join(',') } })
        if (tenant !== tenantId()) return
        const photos = Object.entries((data?.data ?? {}) as Record<string, string>).flatMap(([id, url]) => (keys.has(id) ? [[keys.get(id)!, url]] : []))
        if (photos.length) found.value = { ...found.value, ...Object.fromEntries(photos) }
      } catch {
        // Asked again when the messages next change.
        for (const id of batch) asked.delete(keys.get(id)!)
      }
    }
  }

  return (message: SenderMessage): string =>
    (message.sender_key && (given.value[message.sender_key] || found.value[message.sender_key])) || message.sender_avatar_url || ''
}

/** The photos by the name in the message, for words that name only who said them. A name of two people gets none. */
export function photosByName<T extends SenderMessage & { sender_name?: string }>(messages: readonly T[], photoOf: (message: T) => string): Record<string, string> {
  const people = new Map<string, string>()
  for (const message of messages) {
    const name = message.sender_name?.trim()
    if (!name) continue
    const photo = photoOf(message)
    people.set(name, people.has(name) && people.get(name) !== photo ? '' : photo)
  }
  return Object.fromEntries([...people].filter(([, photo]) => photo))
}
