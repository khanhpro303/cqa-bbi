import { effectScope, nextTick, ref } from 'vue'
import { flushPromises } from '@vue/test-utils'
import { afterEach, expect, it, vi } from 'vitest'
import api from '../api'
import { photosByName, useSenderPhotos, type SenderThread } from '../components/messages/useSenderPhotos'

const photo = (name: string) => `https://img.example/${name}.jpg`
const scopes: { stop: () => void }[] = []
afterEach(() => { vi.restoreAllMocks(); vi.useRealTimers(); scopes.splice(0).forEach(scope => scope.stop()) })

function use(threads: SenderThread[], answer: (url: string, ids: string[]) => Record<string, string>) {
  const get = vi.spyOn(api, 'get').mockImplementation(async (url: string, config) => ({ data: { data: answer(url, config!.params.message_ids.split(',')) } }))
  const tenant = ref('a'), shown = ref(threads)
  const scope = effectScope()
  scopes.push(scope)
  const photoOf = scope.run(() => useSenderPhotos(() => tenant.value, () => shown.value))!
  return { get, tenant, shown, photoOf }
}

it('asks once for each person and gives the photo to all their messages', async () => {
  const lan1 = { id: '1', sender_key: 'lan' }, lan2 = { id: '2', sender_key: 'lan' }, faceless = { id: '3', sender_key: 'minh' }
  const { get, shown, photoOf } = use([{ conversationId: 'c', messages: [lan1, lan2, faceless, { id: '4' }] }], (_, ids): Record<string, string> => (ids.includes('2') ? { 2: photo('lan') } : {}))
  await flushPromises()
  expect(get.mock.calls).toEqual([['/tenants/a/conversations/c/sender-avatars', { params: { message_ids: '2,3' } }]])
  expect([lan1, lan2, faceless].map(photoOf)).toEqual([photo('lan'), photo('lan'), ''])

  // A new message of someone known, or of someone without a photo, asks for nothing.
  shown.value = [{ conversationId: 'c', messages: [lan1, faceless, { id: '5', sender_key: 'minh' }, { id: '6', sender_key: 'lan' }] }]
  await flushPromises()
  expect(get).toHaveBeenCalledTimes(1)
})

it('uses the photo that came with one message for the others', async () => {
  const old = { id: '1', sender_key: 'lan' }
  const { get, photoOf } = use([{ conversationId: 'c', messages: [old, { id: '2', sender_key: 'lan', sender_avatar_url: photo('lan') }] }], () => ({}))
  await flushPromises()
  expect(get).not.toHaveBeenCalled()
  expect(photoOf(old)).toBe(photo('lan'))
  expect(photoOf({ id: '9', sender_avatar_url: photo('staff') })).toBe(photo('staff'))
})

it('asks each conversation by itself, a hundred people at a time, and drops the photos of another company', async () => {
  const many = Array.from({ length: 130 }, (_, i) => ({ id: `m${i}`, sender_key: `k${i}` }))
  const { get, tenant, shown, photoOf } = use([{ conversationId: 'c', messages: many }, { conversationId: 'd', messages: [{ id: 'x', sender_key: 'x' }] }], (url, ids) => (url.includes('/tenants/a/') ? Object.fromEntries(ids.map(id => [id, photo(id)])) : {}))
  await flushPromises()
  expect(get.mock.calls.map(([url, config]) => [url.split('/')[4], config!.params.message_ids.split(',').length])).toEqual([['c', 100], ['d', 1], ['c', 30]])
  expect(photoOf(many[129]!)).toBe(photo('m129'))
  tenant.value = 'b'
  shown.value = []
  await nextTick()
  expect(photoOf(many[129]!)).toBe('')
})

it('asks again after a request that failed', async () => {
  const { get, shown, photoOf } = use([], () => ({ 1: photo('lan') }))
  get.mockRejectedValueOnce(new Error('offline'))
  const lan = { id: '1', sender_key: 'lan' }
  shown.value = [{ conversationId: 'c', messages: [lan] }]
  await flushPromises()
  expect(photoOf(lan)).toBe('')
  shown.value = [{ conversationId: 'c', messages: [lan, { id: '2', sender_key: 'minh' }] }]
  await flushPromises()
  expect(get).toHaveBeenCalledTimes(2)
  expect(photoOf(lan)).toBe(photo('lan'))
})

it('gives no photo to a name that two people have', () => {
  const messages = [
    { id: '1', sender_name: 'Lan ', sender_avatar_url: photo('lan') }, { id: '2', sender_name: 'Lan', sender_avatar_url: photo('lan') },
    { id: '3', sender_name: 'Minh', sender_avatar_url: photo('minh') }, { id: '4', sender_name: 'Minh' }, { id: '5', sender_name: 'Minh', sender_avatar_url: photo('minh') },
  ]
  expect(photosByName(messages, message => message.sender_avatar_url ?? '')).toEqual({ Lan: photo('lan') })
})
