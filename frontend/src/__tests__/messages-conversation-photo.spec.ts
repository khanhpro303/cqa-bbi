import { effectScope, nextTick, ref } from 'vue'
import { flushPromises } from '@vue/test-utils'
import { afterEach, expect, it, vi } from 'vitest'
import api from '../api'
import { useConversationPhotos } from '../components/messages/useConversationPhotos'

afterEach(() => vi.restoreAllMocks())

it('asks once for each conversation and drops the photos of another company', async () => {
  const get = vi.spyOn(api, 'get').mockImplementation(async (url: string) => ({
    data: { data: url.includes('/tenants/a/') ? { one: 'https://img.example/one.jpg' } : {} },
  }))
  const tenant = ref('a'), ids = ref<string[]>([])
  const scope = effectScope()
  const photoOf = scope.run(() => useConversationPhotos(() => tenant.value, () => ids.value))!

  await flushPromises()
  expect(get).not.toHaveBeenCalled()

  ids.value = ['one', 'two']
  await flushPromises()
  expect(photoOf('one')).toBe('https://img.example/one.jpg')
  expect(photoOf('two')).toBe('')

  ids.value = ['three', 'one', 'two']
  await flushPromises()
  expect(get).toHaveBeenCalledTimes(2)
  expect(get.mock.calls[1]![1]).toEqual({ params: { ids: 'three' } })

  tenant.value = 'b'
  ids.value = []
  await nextTick()
  expect(photoOf('one')).toBe('')
  scope.stop()
})

it('asks again after a request that failed', async () => {
  const get = vi.spyOn(api, 'get').mockRejectedValueOnce(new Error('offline')).mockResolvedValue({ data: { data: {} } })
  const ids = ref(['one'])
  const scope = effectScope()
  scope.run(() => useConversationPhotos(() => 'a', () => ids.value))
  await flushPromises()
  ids.value = ['one', 'two']
  await flushPromises()
  expect(get.mock.calls[1]![1]).toEqual({ params: { ids: 'one,two' } })
  scope.stop()
})
