// @vitest-environment happy-dom
import { shallowMount } from '@vue/test-utils'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import ParcelToss from '../components/dropship/ParcelToss.vue'

let source: HTMLElement
beforeEach(() => {
  vi.useFakeTimers()
  source = document.createElement('div')
  source.getBoundingClientRect = () => new DOMRect(600, 400, 66, 66)
  vi.stubGlobal('scrollTo', vi.fn())
})
afterEach(() => {
  vi.useRealTimers()
  vi.unstubAllGlobals()
})

const run = (ms: number) => vi.advanceTimersByTimeAsync(ms)

it('throws the parcel into the scene and tidies up after itself', async () => {
  const wrapper = shallowMount(ParcelToss)
  const goal = { place: () => ({ x: 900, y: 80, size: 20 }), receive: vi.fn() }
  void wrapper.vm.toss(source, goal)
  await run(400)
  expect(wrapper.find('.parcel-toss').exists()).toBe(true)
  expect(source.style.visibility).toBe('hidden')
  expect(goal.receive.mock.calls).toEqual([['reach']])
  // A second order in the meantime does not start another flight.
  void wrapper.vm.toss(source, goal)
  await run(1500)
  expect(goal.receive.mock.calls).toEqual([['reach'], ['land']])
  expect(wrapper.find('.parcel-toss').exists()).toBe(false)
  expect(source.style.visibility).toBe('')
})

it('does nothing where the scene cannot catch it', async () => {
  const wrapper = shallowMount(ParcelToss)
  const goal = { place: () => null, receive: vi.fn() }
  await wrapper.vm.toss(source, goal)
  await wrapper.vm.toss(source, undefined)
  await wrapper.vm.toss(undefined, { ...goal, place: () => ({ x: 1, y: 1, size: 1 }) })
  await run(2000)
  expect(wrapper.find('.parcel-toss').exists()).toBe(false)
  expect(goal.receive).not.toHaveBeenCalled()
  expect(window.scrollTo).not.toHaveBeenCalled()
})

it('lets go when the scene closes or the page is left halfway', async () => {
  let open = true
  const goal = { place: () => open ? { x: 900, y: 80, size: 20 } : null, receive: vi.fn() }
  const wrapper = shallowMount(ParcelToss)
  void wrapper.vm.toss(source, goal)
  await run(400)
  open = false
  await run(100)
  expect(wrapper.find('.parcel-toss').exists()).toBe(false)
  expect(source.style.visibility).toBe('')
  open = true
  void wrapper.vm.toss(source, goal)
  await run(100)
  wrapper.unmount()
  await run(2000)
  expect(goal.receive).not.toHaveBeenCalledWith('land')
  expect(source.style.visibility).toBe('')
})
