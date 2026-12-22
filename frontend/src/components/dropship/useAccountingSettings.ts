import { reactive, ref, type Ref } from 'vue'
import api from '../../api'

export interface AccountingSettings {
  enabled: boolean
  branch_field: string
  branch_id: number | null
}

const off = (): AccountingSettings => ({ enabled: false, branch_field: '', branch_id: null })

// The company's saved accounting setting. It reads as off while loading, so a
// stale value never shows billing controls for another company.
export function useAccountingSettings(baseURL: Ref<string>) {
  const accounting = reactive(off())
  const loaded = ref(false)
  const loadError = ref(false)
  const saving = ref(false)
  let latest = 0

  async function load() {
    const request = ++latest
    const url = baseURL.value
    const current = () => request === latest && url === baseURL.value
    Object.assign(accounting, off())
    loaded.value = false
    loadError.value = false
    try {
      const { data } = await api.get<AccountingSettings>(`${url}/accounting`)
      if (!current()) return
      if (typeof data?.enabled !== 'boolean') throw new Error('invalid accounting settings')
      Object.assign(accounting, {
        enabled: data.enabled,
        branch_field: data.branch_field || '',
        branch_id: Number(data.branch_id) > 0 ? Number(data.branch_id) : null,
      })
      loaded.value = true
    } catch (error) {
      if (current()) loadError.value = true
      throw error
    }
  }

  async function save(settings: AccountingSettings) {
    saving.value = true
    try {
      await api.put(`${baseURL.value}/accounting`, settings)
      await load()
    } finally {
      saving.value = false
    }
  }

  return { accounting, loaded, loadError, saving, load, save }
}
