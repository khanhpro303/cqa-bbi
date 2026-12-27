import { beforeEach, expect, it, vi } from 'vitest'
import { effectScope, nextTick, ref } from 'vue'
import { useJobResults } from '../composables/useJobResults'

const api = vi.hoisted(() => ({ get: vi.fn() }))
vi.mock('../api', () => ({ default: api }))

const answer = (total: number, page: number) => ({
  data: { summary: { conversations: total }, tags: [], trend: [], total, page, page_size: 10, conversations: [{ conversation_id: `p${page}` }] },
})
const asked = () => api.get.mock.calls.map(call => call[1].params)
const settle = async () => { for (let i = 0; i < 5; i++) await nextTick() }
const setup = () => effectScope().run(() => useJobResults(ref('t'), ref('j')))!

beforeEach(() => {
  api.get.mockReset().mockImplementation(async (_: string, { params }: any) => answer(35, params.page))
})

it('asks once for the first page, with the filter the page starts with', async () => {
  const results = setup()
  results.filter.value = 'classified'
  await results.load()
  await settle()
  expect(asked()).toEqual([{ status: 'classified', page: 1 }])
  expect(results.pages.value).toBe(4)
})

it('asks for one page when a filter changes together with the page', async () => {
  const results = setup()
  await results.load()
  results.page.value = 3
  await settle()
  results.tag.value = 'Hỏi giá'
  results.page.value = 1
  await settle()
  expect(asked().slice(1)).toEqual([{ status: 'all', page: 3 }, { status: 'all', page: 1, tag: 'Hỏi giá' }])
})

it('ignores an answer that arrives after a newer question', async () => {
  const results = setup()
  await results.load()
  let late!: (value: unknown) => void
  api.get.mockImplementationOnce(() => new Promise(resolve => { late = resolve }))
  results.page.value = 2
  await settle()
  results.page.value = 3
  await settle()
  late(answer(35, 2))
  await settle()
  expect(results.conversations.value[0].conversation_id).toBe('p3')
  expect(results.page.value).toBe(3)
})

it('follows the server to the last page without asking again', async () => {
  const results = setup()
  await results.load()
  api.get.mockResolvedValueOnce(answer(11, 2))
  results.page.value = 4
  await settle()
  expect(results.page.value).toBe(2)
  expect(api.get).toHaveBeenCalledTimes(2)
})

it('reads every run again after a run ended or the results were deleted', async () => {
  const results = setup()
  await results.showRun('run-1')
  results.page.value = 2
  await settle()
  await results.loadNewest()
  await settle()
  expect(asked().slice(2)).toEqual([{ status: 'all', page: 1 }])
  await results.showRun('run-2')
  results.clear()
  await settle()
  expect(api.get).toHaveBeenCalledTimes(4)
  await results.load()
  expect(asked().at(-1)).toEqual({ status: 'all', page: 1 })
})

it('shows one run from its first page, and says when loading failed', async () => {
  const results = setup()
  await results.load()
  results.page.value = 2
  await settle()
  await results.showRun('run-1')
  await settle()
  expect(asked().at(-1)).toEqual({ status: 'all', page: 1, run_id: 'run-1' })
  expect(api.get).toHaveBeenCalledTimes(3)
  api.get.mockRejectedValueOnce(new Error('500'))
  await results.load()
  expect(results.failed.value).toBe(true)
  expect(results.loading.value).toBe(false)
})
