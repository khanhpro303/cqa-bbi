// Shared time filter for the campaign dashboards (inline overview + per-campaign modal).
// Mirrors the home dashboard (Dashboard.vue): preset buttons + a free from/to date range.
import { ref, type Ref } from 'vue'

// Same choices as the home dashboard ("Tổng quan" filter); the words are `dash_range_<preset>`.
export const CAMPAIGN_DATE_PRESETS = ['today', '7days', '28days', 'month', 'quarter', 'year'] as const
export type CampaignDatePreset = typeof CAMPAIGN_DATE_PRESETS[number]

const DEFAULT_PRESET: CampaignDatePreset = '28days'

// Format as a LOCAL calendar date (YYYY-MM-DD). Using toISOString() here would
// shift to UTC and, for ICT (UTC+7) users near midnight, push the bound back a
// day — dropping today's sends out of the range. Backend treats these bounds in
// the tenant timezone, so local components are the correct source.
function formatDate(d: Date): string {
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`
}

export interface CampaignDateRange {
  dateFrom: Ref<string>
  dateTo: Ref<string>
  /** Empty when the days were typed by hand. */
  datePreset: Ref<CampaignDatePreset | ''>
  applyPreset: (preset: CampaignDatePreset) => void
  setFrom: (value: string) => void
  setTo: (value: string) => void
}

export function useCampaignDateRange(): CampaignDateRange {
  const now = new Date()
  const dateFrom = ref(formatDate(new Date(now.getFullYear(), now.getMonth(), now.getDate() - 28)))
  const dateTo = ref(formatDate(now))
  const datePreset = ref<CampaignDatePreset | ''>(DEFAULT_PRESET)

  function applyPreset(preset: CampaignDatePreset): void {
    const d = new Date()
    const y = d.getFullYear()
    const m = d.getMonth()
    datePreset.value = preset
    dateTo.value = formatDate(d)

    switch (preset) {
      case 'today':
        dateFrom.value = formatDate(new Date(y, m, d.getDate()))
        break
      case '7days':
        dateFrom.value = formatDate(new Date(y, m, d.getDate() - 7))
        break
      case '28days':
        dateFrom.value = formatDate(new Date(y, m, d.getDate() - 28))
        break
      case 'month':
        dateFrom.value = formatDate(new Date(y, m, 1))
        break
      case 'quarter': {
        const qm = Math.floor(m / 3) * 3
        dateFrom.value = formatDate(new Date(y, qm, 1))
        break
      }
      case 'year':
        dateFrom.value = formatDate(new Date(y, 0, 1))
        break
    }
  }

  // Manual date edits clear the active preset (custom range).
  function setFrom(value: string): void {
    dateFrom.value = value
    datePreset.value = ''
  }

  function setTo(value: string): void {
    dateTo.value = value
    datePreset.value = ''
  }

  return { dateFrom, dateTo, datePreset, applyPreset, setFrom, setTo }
}
