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
//
// current returns the field's value. The chosen item stays in the list while
// the box shows it: leaving the field empties the search, which reloads the
// first choices, and without the chosen item there Vuetify can only show the
// bare code ("S084" instead of "S084 - Thuần").
export function useMissionPicker(kind: Kind, base: () => string, t: (key: string) => string, current?: () => string | null | undefined) {
  const search = ref('')
  const list = ref<PickItem[]>([])
  const known = new Map<string, PickItem>()
  const items = computed<PickItem[]>(() => {
    const value = current?.()
    if (!value || list.value.some(i => i.value === value)) return list.value
    const picked = known.get(value)
    const q = (search.value || '').trim()
    // While the user types another search the box shows their text, so the
    // chosen item is left out of the results.
    if (!picked || (q && q !== picked.title.trim())) return list.value
    return [picked, ...list.value]
  })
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
        list.value = (data.customers || []).map((c: { code: string, name: string }) => ({ title: c.name ? `${c.code} - ${c.name.trim()}` : c.code, value: c.code }))
      } else if (kind === 'line') {
        list.value = (data.lines || []).map((l: LineChoice) => ({ title: lineTitle(l), value: l.code, price: l.price_min }))
      } else {
        list.value = (data.products || []).map((p: { sku: string, name: string, price: number }) => ({ title: `${p.sku} - ${p.name.trim()}`, value: p.sku, price: p.price }))
      }
      list.value = unique(list.value)
      for (const i of list.value) known.set(i.value, i)
      state.value = data.cache_empty ? 'cache_empty' : 'done'
      lastQuery.value = q
    } catch {
      if (mine !== seq) return
      list.value = []
      state.value = 'error'
    } finally {
      if (mine === seq) loading.value = false
    }
  }

  watch(search, value => {
    const q = (value || '').trim()
    clearTimeout(timer)
    // Picking an item puts its title in the search box: nothing to look up.
    if (items.value.some(i => i.title.trim() === q) || q === lastQuery.value) return
    timer = setTimeout(() => fetch(q), 250)
  })

  // onMenu loads the first choices when the list first opens.
  function onMenu(open: boolean) {
    if (open && state.value !== 'done' && !loading.value) fetch((search.value || '').trim())
  }

  // seed shows the current value (editing a saved mission) before any search.
  function seed(item: PickItem | null) {
    list.value = item ? [item] : []
    if (item) known.set(item.value, item)
    state.value = 'idle'
    lastQuery.value = null
  }

  // find returns the item last listed for a value, if any.
  function find(value: string): PickItem | undefined {
    return known.get(value)
  }

  const noDataText = computed(() => {
    if (loading.value) return t('sm_pick_loading')
    if (state.value === 'error') return t('sm_pick_error')
    if (state.value === 'cache_empty') return t(`sm_pick_cache_empty_${kind}`)
    if (state.value === 'done') return t('sm_pick_no_match')
    return t(`sm_pick_hint_${kind}`)
  })

  return { search, items, loading, noDataText, onMenu, seed, find }
}

// unique keeps one choice per value, the one with the longest label: two
// choices with one value made the box show the other one's label.
function unique(list: PickItem[]): PickItem[] {
  const out: PickItem[] = []
  const at = new Map<string, number>()
  for (const item of list) {
    const i = at.get(item.value)
    if (i === undefined) {
      at.set(item.value, out.length)
      out.push(item)
    } else if (item.title.length > out[i].title.length) {
      out[i] = item
    }
  }
  return out
}
