import { ref } from 'vue'
import api from '../api'

/** The server's question: the Zalo has personal memories taught before this link. */
export type WhitelistHandover = { zalo: string; user: string; taught: number; answer: (same: boolean | null) => void }

/**
 * Links a Zalo staff record to an app user. When somebody taught the AI on the
 * Zalo before, the server asks whether that is the same person: show
 * `handover` with WhitelistHandoverDialog and give its answer to
 * `answerHandover`.
 */
export function useWhitelistLink() {
  const handover = ref<WhitelistHandover | null>(null)

  function answerHandover(same: boolean | null) {
    const asked = handover.value
    handover.value = null
    asked?.answer(same)
  }

  /** The linked record, or null when the person took it back at the question. */
  async function linkWhitelist(url: string, userId: string, names: { zalo: string; user: string }): Promise<any | null> {
    try {
      return (await api.put(url, { user_id: userId })).data
    } catch (err: any) {
      if (err.response?.data?.error !== 'memory_owner_unconfirmed') throw err
      answerHandover(null) // One question at a time: an unanswered one is taken back.
      const same = await new Promise<boolean | null>(answer => {
        handover.value = { ...names, taught: err.response.data.taught, answer }
      })
      return same === null ? null : (await api.put(url, { user_id: userId, same_person: same })).data
    }
  }

  return { handover, answerHandover, linkWhitelist }
}
