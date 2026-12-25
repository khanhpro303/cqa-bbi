// @vitest-environment happy-dom
import axios, { AxiosError, type InternalAxiosRequestConfig } from 'axios'
import { afterEach, expect, it, vi } from 'vitest'
import api from '../api'

const refuse = async (config: InternalAxiosRequestConfig) => {
  throw new AxiosError('refused', 'ERR_BAD_REQUEST', config, null, { status: 401, data: { error: 'invalid_credentials' }, statusText: '', headers: {}, config })
}
afterEach(() => { vi.restoreAllMocks() })

it('hands a wrong password back to the sign-in page', async () => {
  const refresh = vi.spyOn(axios, 'post')
  await expect(api.post('/auth/login', {}, { adapter: refuse })).rejects.toMatchObject({ response: { status: 401 } })
  expect(refresh).not.toHaveBeenCalled()
})

it('still renews an expired session for every other request', async () => {
  const refresh = vi.spyOn(axios, 'post').mockResolvedValue({ data: { access_token: 'new' } })
  await expect(api.get('/tenants', { adapter: refuse })).rejects.toMatchObject({ response: { status: 401 } })
  expect(refresh).toHaveBeenCalledOnce()
  localStorage.clear()
})
