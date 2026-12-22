// @vitest-environment happy-dom
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { useAuthStore } from '../stores/auth'
import { readChosenLabelSource, rememberChosenLabelSource } from '../utils/meta-labels'

const apiMock = vi.hoisted(() => ({ get: vi.fn(), post: vi.fn() }))
vi.mock('../api', () => ({ default: apiMock }))

describe('label source chosen in a browser tab', () => {
  beforeEach(() => {
    sessionStorage.clear()
    setActivePinia(createPinia())
    apiMock.get.mockResolvedValue({ data: { id: 'user-2' } })
    apiMock.post.mockResolvedValue({ data: { access_token: 'token' } })
  })

  it.each([
    ['login', () => useAuthStore().login('a@example.com', 'secret')],
    ['Facebook login', () => useAuthStore().loginWithFacebook('fb-token')],
    ['registration', () => useAuthStore().register('A', 'a@example.com', 'secret')],
  ])('does not carry over to the next person after %s', async (_, signIn) => {
    rememberChosenLabelSource('tenant-one', 'meta')
    rememberChosenLabelSource('tenant-two', 'pancake')
    sessionStorage.setItem('other-key', 'kept')
    await signIn()
    expect(readChosenLabelSource('tenant-one')).toBeNull()
    expect(readChosenLabelSource('tenant-two')).toBeNull()
    expect(sessionStorage.getItem('other-key')).toBe('kept')
  })
})
