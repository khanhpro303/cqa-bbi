import { computed, ref } from 'vue'
import { getStats } from './campaignsApi'
import type { CampaignStats } from './types'
import { useCampaignDateRange, type CampaignDatePreset } from './useCampaignDateRange'

/** Numbers over days the reader picks, of one campaign or of all; every new choice asks again. */
export function useCampaignStats(campaignId?: () => string | undefined) {
  const range = useCampaignDateRange()
  const stats = ref<CampaignStats | null>(null)
  const loading = ref(false)
  const failed = ref(false)
  let latest = 0

  async function load() {
    const request = ++latest
    loading.value = true
    try {
      const data = await getStats(range.dateFrom.value, range.dateTo.value, campaignId?.())
      if (request !== latest) return
      stats.value = data
      failed.value = false
    } catch {
      if (request !== latest) return
      stats.value = null
      failed.value = true
    } finally {
      if (request === latest) loading.value = false
    }
  }

  const choice = <T>(get: () => T, set: (value: T) => void) => computed<T>({
    get,
    set: value => {
      set(value)
      void load()
    },
  })
  return {
    stats, loading, failed, load,
    dateFrom: choice(() => range.dateFrom.value, range.setFrom),
    dateTo: choice(() => range.dateTo.value, range.setTo),
    preset: choice<CampaignDatePreset | ''>(() => range.datePreset.value, preset => { if (preset) range.applyPreset(preset) }),
  }
}
