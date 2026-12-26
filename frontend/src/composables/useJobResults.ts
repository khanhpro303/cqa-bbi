import { computed, ref, shallowRef, watch, type Ref } from 'vue'
import api from '../api'
import type { JobResult } from '../stores/jobs'

export type JobResultFilter = 'all' | 'fail' | 'pass' | 'skip' | 'classified'

/** The newest evaluation of one conversation, as the server sends it. */
export interface JobResultConversation {
  conversation_id: string
  customer_name: string
  channel_id: string
  conversation_date: string
  verdict: string
  score: number | null
  review: string
  tags: string[]
  violations: JobResult[]
}

export interface JobResultsPage {
  summary: {
    conversations: number
    evaluated: number
    passed: number
    failed: number
    skipped: number
    issues: number
    average_score: number
  }
  tags: string[]
  trend: { date: string; passed: number; failed: number }[]
  total: number
  page: number
  page_size: number
  conversations: JobResultConversation[]
}

/**
 * The results of one job, one page at a time. The server counts, filters and
 * sorts: a job can hold tens of thousands of results, too many for a browser.
 */
export function useJobResults(tenantId: Ref<string>, jobId: Ref<string>) {
  const filter = ref<JobResultFilter>('all')
  const tag = ref<string | null>(null)
  const page = ref(1)
  const runId = ref<string | null>(null)
  const data = shallowRef<JobResultsPage | null>(null)
  const loading = ref(false)
  const failed = ref(false)
  let request = 0
  let shown = ''

  const params = () => ({
    status: filter.value,
    page: page.value,
    ...(tag.value ? { tag: tag.value } : {}),
    ...(runId.value ? { run_id: runId.value } : {}),
  })
  const query = () => JSON.stringify([tenantId.value, jobId.value, params()])

  async function load() {
    const current = ++request
    shown = query()
    loading.value = true
    failed.value = false
    try {
      const response = await api.get<JobResultsPage>(`/tenants/${tenantId.value}/jobs/${jobId.value}/results`, { params: params() })
      if (current !== request) return
      data.value = response.data
      // The server gives the last page when the one asked for no longer exists.
      page.value = response.data.page
      shown = query()
    } catch {
      if (current === request) failed.value = true
    } finally {
      if (current === request) loading.value = false
    }
  }

  // Nothing is asked before the page calls load() for the first time.
  watch([filter, tag, page, runId], () => { if (shown && query() !== shown) void load() })

  /** Results of one run, or of every run when run is null. */
  async function showRun(run: string | null) {
    runId.value = run
    filter.value = 'all'
    page.value = 1
    data.value = null
    await load()
  }

  /** After a run ended: its results are among those of every run. */
  async function loadNewest() {
    if (runId.value) page.value = 1
    runId.value = null
    await load()
  }

  /** The results were deleted: forget them, and the run they were read from. */
  function clear() {
    request++
    shown = ''
    runId.value = null
    page.value = 1
    data.value = null
    loading.value = failed.value = false
  }

  return {
    filter, tag, page, runId, loading, failed, load, loadNewest, showRun, clear,
    summary: computed(() => data.value?.summary ?? null),
    tags: computed(() => data.value?.tags ?? []),
    trend: computed(() => data.value?.trend ?? []),
    total: computed(() => data.value?.total ?? 0),
    pages: computed(() => data.value ? Math.ceil(data.value.total / data.value.page_size) : 0),
    conversations: computed(() => data.value?.conversations ?? []),
  }
}
