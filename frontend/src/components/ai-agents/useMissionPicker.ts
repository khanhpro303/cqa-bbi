import { computed, ref, watch } from 'vue'
import api from '../../api'

export interface PickItem {
  title: string
  value: string
  price?: number
}

type Kind = 'customer' | 'product' | 'line'

interface LineChoice { code: string, name: string, variants: number, price_min: number, price_max: number }

function lineTitle(l: LineChoice): string {
  return `${l.code} - ${l.name} (${l.variants} mã)`
}

// useMissionPicker drives the customer, product or product-line
// autocomplete of the sales mission forms (missions page and sales test
// console). It loads the
// first choices as soon as the list opens, searches as the user types, and
// says why the list is empty: still loading, no match, the ERP cache job has
// not run, or the request failed. GET <base>/sales-missions/options?pick=&q=
export function useMissionPicker(kind: Kind, base: () => string, t: (key: string) => string) {
  const search = ref('')
  const items = ref<PickItem[]>([])
  const loading = ref(false)
  const state = ref<'idle' | 'done' | 'cache_empty' | 'error'>('idle')
  const lastQuery = ref<string | null>(null)
  let timer: ReturnType<typeof setTimeout> | undefined
  let seq = 0

  async function fetch(q: string) {
    const mine = ++seq
    loading.value = true
    try {
      const { data } = await api.get(`${base()}/sales-missions/options`, { params: { pick: kind, q } })
      if (mine !== seq) return
      if (kind === 'customer') {
        items.value = (data.customers || []).map((c: { code: string, name: string }) => ({ title: c.name ? `${c.code} - ${c.name}` : c.code, value: c.code }))
      } else if (kind === 'line') {
        items.value = (data.lines || []).map((l: LineChoice) => ({ title: lineTitle(l), value: l.code, price: l.price_min }))
      } else {
        items.value = (data.products || []).map((p: { sku: string, name: string, price: number }) => ({ title: `${p.sku} - ${p.name}`, value: p.sku, price: p.price }))
      }
      state.value = data.cache_empty ? 'cache_empty' : 'done'
      lastQuery.value = q
    } catch {
      if (mine !== seq) return
      items.value = []
      state.value = 'error'
    } finally {
      if (mine === seq) loading.value = false
    }
  }

  watch(search, value => {
    const q = (value || '').trim()
    clearTimeout(timer)
    // Picking an item puts its title in the search box: nothing to look up.
    if (items.value.some(i => i.title === q) || q === lastQuery.value) return
    timer = setTimeout(() => fetch(q), 250)
  })

  // onMenu loads the first choices when the list first opens.
  function onMenu(open: boolean) {
    if (open && state.value !== 'done' && !loading.value) fetch((search.value || '').trim())
  }

  // seed shows the current value (editing a saved mission) before any search.
  function seed(item: PickItem | null) {
    items.value = item ? [item] : []
    state.value = 'idle'
    lastQuery.value = null
  }

  const noDataText = computed(() => {
    if (loading.value) return t('sm_pick_loading')
    if (state.value === 'error') return t('sm_pick_error')
    if (state.value === 'cache_empty') return t(`sm_pick_cache_empty_${kind}`)
    if (state.value === 'done') return t('sm_pick_no_match')
    return t(`sm_pick_hint_${kind}`)
  })

  return { search, items, loading, noDataText, onMenu, seed }
}
