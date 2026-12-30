// @vitest-environment happy-dom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { config, enableAutoUnmount, flushPromises, shallowMount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { defineComponent, h } from 'vue'
import BrowserSettingsCard from '../components/ai-agents/BrowserSettingsCard.vue'
import BrowserAgentSettings from '../components/ai-agents/BrowserAgentSettings.vue'
import BrowserLogins from '../components/ai-agents/BrowserLogins.vue'
import BrowserVendors from '../components/ai-agents/BrowserVendors.vue'
import i18n from '../i18n'
import { useAuthStore } from '../stores/auth'

const api = vi.hoisted(() => ({ get: vi.fn(), put: vi.fn(), post: vi.fn(), delete: vi.fn() }))
vi.mock('../api', () => ({ default: api }))

config.global.plugins = [i18n]
enableAutoUnmount(afterEach)

const tenantSettings = {
  version: 'v1',
  enabled: true,
  max_tokens: 30000,
  max_seconds: 300,
  sites: [{
    entry_url: 'https://portal.example.com/reports?tab=all#today',
    actions: {
      'https://sso.example.com/login?return=reports#form': ['browser_type', 'browser_click'],
    },
  }],
  health: { active: 1, parked: 2, capacity: 3, parked_capacity: 4 },
}

beforeEach(() => {
  vi.stubGlobal('localStorage', { getItem: () => null, setItem: vi.fn(), removeItem: vi.fn() })
  vi.stubGlobal('sessionStorage', { getItem: () => null, setItem: vi.fn(), removeItem: vi.fn() })
  setActivePinia(createPinia())
  useAuthStore().tenantPerms = { role: 'owner', permissions: {} }
  api.get.mockReset()
  api.put.mockReset()
  api.post.mockReset()
  api.delete.mockReset()
})

describe('Shared browser settings', () => {
  const root = '/tenants/t1/browser-tasks'
  const steel = { has_key: false, required: true }
  // The settings, the sign-ins and the list of agents with access.
  const serve = (settings: Record<string, unknown>, agents: unknown[] = []) => api.get.mockImplementation(async (url: string) =>
    ({ data: url.endsWith('/logins') ? { logins: [] } : url.endsWith('/settings') ? settings : { tasks: [], agents } }))
  const mountCard = async (props = {}) => {
    const wrapper = shallowMount(BrowserSettingsCard, { props: { tenantId: 't1', ...props }, global: { renderStubDefaultSlot: true, stubs: { BrowserVendors: false } } })
    await flushPromises()
    return wrapper
  }

  it('keeps exact HTTPS action URLs, query, hash and the optimistic version', async () => {
    serve(tenantSettings)
    const putHealth = { active: 2, parked: 0, capacity: 3, parked_capacity: 4 }
    api.put.mockImplementation(async (_url: string, body: any) => ({ data: { ...body, health: putHealth } }))
    const wrapper = await mountCard()
    const vm = wrapper.vm as any
    expect(vm.settings.health).toEqual(tenantSettings.health)
    await vm.save()
    expect(api.put).not.toHaveBeenCalled()

    vm.settings.max_seconds = 180
    expect(vm.unsaved).toEqual(['Bật Trình duyệt MCP'])
    await vm.save()
    expect(api.put).toHaveBeenCalledExactlyOnceWith(`${root}/settings`, {
      version: 'v1', enabled: true, max_tokens: 30000, max_seconds: 180, open_sites: false, sites: tenantSettings.sites,
    })
    expect(vm.settings.health).toEqual(putHealth)
    expect(vm.dirty).toBe(false)
  })

  it('saves a pasted key and the settings that need it with one button, key first', async () => {
    serve({ ...tenantSettings, enabled: false, steel })
    api.put.mockImplementation(async (url: string, body: any) => ({ data: url.endsWith('/steel')
      ? { has_key: true }
      : { ...body, version: 'v2', health: tenantSettings.health, steel: { ...steel, has_key: true } } }))
    const wrapper = await mountCard()
    const vm = wrapper.vm as any
    expect(vm.steps.map((step: any) => step.key)).toEqual(['key', 'sites', 'service', 'agents'])
    expect(vm.missing).toEqual(['key', 'service', 'agents'])

    vm.settings.enabled = true
    await vm.save()
    expect(vm.fieldErrors.key).toContain('Steel')
    expect(api.put).not.toHaveBeenCalled()

    vm.apiKey = ' ste-key '
    await vm.save()
    expect(api.put.mock.calls.map(call => call[0])).toEqual([`${root}/settings/steel`, `${root}/settings`])
    expect(api.put.mock.calls[0][1]).toEqual({ api_key: 'ste-key' })
    expect(vm.apiKey).toBe('')
    expect(vm.dirty).toBe(false)
    await flushPromises()
    expect(vm.missing).toEqual(['agents'])
  })

  it('sends only the key when nothing else changed', async () => {
    serve({ ...tenantSettings, steel })
    api.put.mockResolvedValue({ data: { has_key: true } })
    const vm = (await mountCard()).vm as any
    vm.apiKey = 'ste-key'
    await vm.save()
    expect(api.put).toHaveBeenCalledExactlyOnceWith(`${root}/settings/steel`, { api_key: 'ste-key' })
    expect(vm.settings.version).toBe('v1')
    expect(vm.settings.steel.has_key).toBe(true)
  })

  it('stops at a key that Steel refuses and keeps every edit', async () => {
    serve({ ...tenantSettings, enabled: false, steel })
    api.put.mockRejectedValue({ response: { status: 400, data: { message: 'Steel không nhận API key này.' } } })
    const vm = (await mountCard()).vm as any
    vm.settings.enabled = true
    vm.apiKey = 'wrong'
    await vm.save()
    expect(api.put).toHaveBeenCalledTimes(1)
    expect(vm.fieldErrors.key).toBe('Steel không nhận API key này.')
    expect(vm.apiKey).toBe('wrong')
    expect(vm.settings.enabled).toBe(true)
    expect(vm.dirty).toBe(true)
  })

  it('does not send a saved key again when the settings after it fail', async () => {
    serve({ ...tenantSettings, enabled: false, steel })
    api.put.mockResolvedValueOnce({ data: { has_key: true } })
      .mockRejectedValueOnce({ response: { status: 503, data: { message: 'Chưa kết nối được với runner.' } } })
    const vm = (await mountCard()).vm as any
    vm.settings.enabled = true
    vm.apiKey = 'ste-key'
    await vm.save()
    expect(vm.error).toBe('Đã lưu API key Steel. Chưa kết nối được với runner.')
    expect(vm.settings.steel.has_key).toBe(true)
    expect(vm.unsaved).toEqual(['Bật Trình duyệt MCP'])
    api.put.mockResolvedValueOnce({ data: { ...tenantSettings, version: 'v2', steel: { ...steel, has_key: true } } })
    await vm.save()
    expect(api.put.mock.calls.map(call => call[0].split('/').at(-1))).toEqual(['steel', 'settings', 'settings'])
  })

  it('asks before it removes the key and leaves the other settings alone', async () => {
    serve({ ...tenantSettings, steel: { has_key: true, required: true } })
    api.put.mockResolvedValue({ data: { has_key: false } })
    const wrapper = await mountCard()
    await wrapper.get('[data-testid="steel-clear"]').trigger('click')
    expect(api.put).not.toHaveBeenCalled()
    await wrapper.get('[data-testid="key-confirm-remove"]').trigger('click')
    await flushPromises()
    expect(api.put).toHaveBeenCalledExactlyOnceWith(`${root}/settings/steel`, { clear_key: true })
    expect((wrapper.vm as any).missing).toContain('key')
  })

  describe('with two vendors', () => {
    const account = 'a'.repeat(32)
    const none = { has_key: false }
    const saved = { has_key: true }
    const steelSaved = { has_key: true, required: true }
    const paths = () => api.put.mock.calls.map(call => call[0].split('/').at(-1))

    it('saves a Kitesurf key alone, which is enough to turn the service on', async () => {
      serve({ ...tenantSettings, enabled: false, steel, kitesurf: none, vendor: '' })
      api.put.mockImplementation(async (url: string, body: any) => ({ data: url.endsWith('/kitesurf')
        ? { has_key: true, vendor: 'kitesurf' }
        : { ...body, version: 'v2', health: tenantSettings.health, steel, kitesurf: saved, vendor: 'kitesurf' } }))
      const wrapper = await mountCard()
      const vm = wrapper.vm as any
      vm.settings.enabled = true
      vm.accountId = ` ${account} `
      await vm.save()
      expect(vm.fieldErrors.kitesurf_token).toContain('API token')
      vm.apiToken = 'token\n'
      vm.accountId = 'https://dash.cloudflare.com'
      await vm.save()
      expect(vm.fieldErrors.kitesurf_account).toContain('32')
      expect(api.put).not.toHaveBeenCalled()

      vm.accountId = ` ${account} `
      await vm.save()
      expect(api.put.mock.calls).toEqual([
        [`${root}/settings/kitesurf`, { account_id: account, api_token: 'token' }],
        [`${root}/settings`, expect.objectContaining({ enabled: true, vendor: undefined })],
      ])
      expect([vm.accountId, vm.apiToken, vm.dirty]).toEqual(['', '', false])
      expect(vm.missing).not.toContain('key')
      // Sign-ins still need Steel, and one vendor leaves nothing to choose.
      expect(wrapper.findComponent(BrowserLogins).props('hasKey')).toBe(false)
      expect(wrapper.find('[data-testid="vendor-choice"]').exists()).toBe(false)
    })

    it('shows each vendor with its logo and lets an editor choose the default', async () => {
      useAuthStore().tenantPerms = { role: 'admin', permissions: { ai_engines: 'rw' } }
      serve({ ...tenantSettings, steel: steelSaved, kitesurf: saved, vendor: 'steel' })
      api.put.mockImplementation(async (_url: string, body: any) => ({ data: { ...body, version: 'v2', steel: steelSaved, kitesurf: saved } }))
      const wrapper = await mountCard()
      expect(wrapper.get('[data-testid="vendor-steel"] img').attributes('src')).toContain('steel-logo')
      expect(wrapper.get('[data-testid="vendor-kitesurf"] img').attributes('src')).toContain('cloudflare-logo')
      expect(wrapper.find('[data-testid="kitesurf-key"]').exists()).toBe(false)
      expect(wrapper.find('[data-testid="vendor-choice"]').exists()).toBe(true)
      const vm = wrapper.vm as any
      expect(vm.dirty).toBe(false)
      vm.settings.vendor = 'kitesurf'
      expect(vm.unsaved).toEqual(['Nhà cung cấp trình duyệt'])
      await vm.save()
      expect(api.put).toHaveBeenCalledExactlyOnceWith(`${root}/settings`, expect.objectContaining({ vendor: 'kitesurf' }))
      expect(vm.dirty).toBe(false)
    })

    // Real inputs in place of Vuetify's, to type and choose as a person does.
    const Field = defineComponent({ props: ['modelValue'], emits: ['update:modelValue'], setup: (props, { emit }) => () =>
      h('label', h('input', { value: props.modelValue, onInput: (event: Event) => emit('update:modelValue', (event.target as HTMLInputElement).value) })) })
    const Group = defineComponent({ props: ['modelValue'], emits: ['update:modelValue'], setup: (props, { emit }) => () =>
      h('div', { 'data-value': props.modelValue }, h('button', { onClick: () => emit('update:modelValue', 'kitesurf') })) })
    const Card = defineComponent({ setup: (_, { slots }) => () => h('div', slots.default?.()) })
    const mountFields = async () => {
      const wrapper = shallowMount(BrowserSettingsCard, { attachTo: document.body, props: { tenantId: 't1' }, global: { renderStubDefaultSlot: true,
        stubs: { BrowserVendors: false, VTextField: Field, VRadioGroup: Group, VCard: Card } } })
      await flushPromises()
      const type = (id: string, value: string) => wrapper.get(`[data-testid="${id}"] input`).setValue(value)
      const chosen = () => wrapper.get('[data-testid="vendor-choice"]').attributes('data-value')
      const save = async () => { await wrapper.get('[data-testid="browser-save"]').trigger('click'); await flushPromises() }
      return { wrapper, vm: wrapper.vm as any, type, chosen, save }
    }

    it('saves the default on screen when a key for the other vendor arrives', async () => {
      // Nobody has chosen yet, so the server turns to Steel once it has a key.
      serve({ ...tenantSettings, steel: { has_key: false, required: true }, kitesurf: saved, vendor: 'kitesurf' })
      api.put.mockImplementation(async (url: string, body: any) => ({ data: url.endsWith('/steel')
        ? { has_key: true, vendor: 'steel' }
        : { ...body, version: 'v2', steel: steelSaved, kitesurf: saved } }))
      const { vm, type, chosen, save } = await mountFields()
      await type('steel-key', 'ste-key')
      expect(chosen()).toBe('kitesurf')
      await save()
      expect(api.put.mock.calls).toEqual([
        [`${root}/settings/steel`, { api_key: 'ste-key' }],
        [`${root}/settings`, expect.objectContaining({ vendor: 'kitesurf' })],
      ])
      expect([chosen(), vm.dirty]).toEqual(['kitesurf', false])
    })

    it('starts at Steel when both keys are new, and takes the choice and the keys from the fields', async () => {
      serve({ ...tenantSettings, steel, kitesurf: none, vendor: '' })
      api.put.mockImplementation(async (url: string, body: any) => ({ data: url.endsWith('/settings')
        ? { ...body, version: 'v2', steel: steelSaved, kitesurf: saved } : { has_key: true, vendor: 'steel' } }))
      const { wrapper, vm, type, chosen, save } = await mountFields()
      await type('steel-key', 'ste-key')
      expect(wrapper.find('[data-testid="vendor-choice"]').exists()).toBe(false)
      await type('kitesurf-account', account)
      await type('kitesurf-key', 'token')
      expect(chosen()).toBe('steel')
      await wrapper.get('[data-testid="vendor-choice"] button').trigger('click')
      expect(chosen()).toBe('kitesurf')
      await save()
      expect(api.put.mock.calls.map(call => call[1])).toEqual([
        { api_key: 'ste-key' }, { account_id: account, api_token: 'token' }, expect.objectContaining({ vendor: 'kitesurf' }),
      ])
      expect(vm.dirty).toBe(false)
    })

    it('leaves the stored choice alone when only a limit changes', async () => {
      // The key of the chosen vendor is gone for now, so Steel is in use.
      serve({ ...tenantSettings, steel: steelSaved, kitesurf: none, vendor: 'steel' })
      api.put.mockImplementation(async (_url: string, body: any) => ({ data: { ...body, version: 'v2', steel: steelSaved, kitesurf: none, vendor: 'steel' } }))
      const { vm, save } = await mountFields()
      vm.settings.max_seconds = 120
      await flushPromises()
      await save()
      expect(api.put).toHaveBeenCalledExactlyOnceWith(`${root}/settings`, expect.objectContaining({ max_seconds: 120, vendor: undefined }))
    })

    it('asks for either key, and goes to the first field after a removal', async () => {
      serve({ ...tenantSettings, enabled: false, steel, kitesurf: none, vendor: '' })
      const missing = await mountFields()
      missing.vm.settings.enabled = true
      await flushPromises()
      await missing.save()
      expect(missing.vm.fieldErrors.key).toContain('Kitesurf')
      await missing.type('kitesurf-account', account)
      expect(missing.vm.fieldErrors.key).toBeUndefined()

      serve({ ...tenantSettings, steel, kitesurf: saved, vendor: 'kitesurf' })
      api.put.mockResolvedValue({ data: { has_key: false, vendor: '' } })
      const { wrapper, vm } = await mountFields()
      await vm.clearKey('kitesurf')
      expect(document.activeElement).toBe(wrapper.get('[data-testid="kitesurf-account"] input').element)
    })

    it('follows the vendor that is left after a key is removed', async () => {
      serve({ ...tenantSettings, steel: steelSaved, kitesurf: saved, vendor: 'kitesurf' })
      api.put.mockResolvedValue({ data: { has_key: false, vendor: 'steel' } })
      const wrapper = await mountCard()
      await wrapper.get('[data-testid="kitesurf-clear"]').trigger('click')
      expect(wrapper.get('[data-testid="key-confirm"]').text()).toContain('Kitesurf')
      expect(wrapper.get('[data-testid="key-confirm"] img').attributes('src')).toContain('cloudflare-logo')
      await wrapper.get('[data-testid="key-confirm-remove"]').trigger('click')
      await flushPromises()
      expect(api.put).toHaveBeenCalledExactlyOnceWith(`${root}/settings/kitesurf`, { clear_key: true })
      const vm = wrapper.vm as any
      expect([vm.settings.vendor, vm.dirty]).toEqual(['steel', false])
      expect(vm.missing).not.toContain('key')
    })

    it('keeps a choice made with a pasted key, and names the key that was saved when the other is refused', async () => {
      serve({ ...tenantSettings, enabled: false, steel, kitesurf: none, vendor: '' })
      api.put.mockResolvedValueOnce({ data: { has_key: true, vendor: 'steel' } })
        .mockRejectedValueOnce({ response: { status: 400, data: { message: 'Cloudflare không nhận key.' } } })
      const vm = (await mountCard()).vm as any
      Object.assign(vm, { apiKey: 'ste-key', accountId: account, apiToken: 'wrong' })
      vm.settings.vendor = 'kitesurf'
      await vm.save()
      expect(vm.fieldErrors).toEqual({ kitesurf_token: 'Cloudflare không nhận key.' })
      expect(vm.error).toContain('Đã lưu API key Steel.')
      expect([vm.apiKey, vm.apiToken, vm.settings.vendor]).toEqual(['', 'wrong', 'kitesurf'])

      vm.apiToken = 'right'
      api.put.mockResolvedValueOnce({ data: { has_key: true, vendor: 'steel' } })
        .mockImplementationOnce(async (_url: string, body: any) => ({ data: { ...body, version: 'v2', steel: steelSaved, kitesurf: saved } }))
      await vm.save()
      expect(paths()).toEqual(['steel', 'kitesurf', 'kitesurf', 'settings'])
      expect(api.put.mock.calls[3][1].vendor).toBe('kitesurf')
      expect(vm.dirty).toBe(false)
    })

    it('keeps the choice when somebody else changed other settings meanwhile', async () => {
      const both = { ...tenantSettings, steel: steelSaved, kitesurf: saved, vendor: 'steel' }
      serve(both)
      const vm = (await mountCard()).vm as any
      vm.settings.vendor = 'kitesurf'
      serve({ ...both, version: 'v2', max_seconds: 90 })
      api.put.mockRejectedValueOnce({ response: { status: 409, data: {} } })
        .mockImplementationOnce(async (_url: string, body: any) => ({ data: { ...both, ...body, version: 'v3' } }))
      await vm.save()
      expect(api.put.mock.calls[1][1]).toMatchObject({ version: 'v2', max_seconds: 90, vendor: 'kitesurf' })
      expect([vm.conflict, vm.dirty]).toEqual([false, false])

      // Without an own choice, the one made elsewhere shows up here.
      serve({ ...both, version: 'v4', max_seconds: 90 })
      await vm.refresh()
      expect([vm.settings.vendor, vm.dirty]).toEqual(['steel', false])
    })

    it('offers a reader neither keys nor the choice', async () => {
      serve({ ...tenantSettings, steel: steelSaved, kitesurf: saved, vendor: 'steel' })
      const vendors = (await mountCard({ readonly: true })).findComponent(BrowserVendors)
      expect(vendors.props()).toMatchObject({ canSetKey: false, readonly: true })
      for (const id of ['steel-key', 'kitesurf-account', 'kitesurf-key', 'steel-clear', 'kitesurf-clear']) {
        expect(vendors.find(`[data-testid="${id}"]`).exists()).toBe(false)
      }
    })
  })

  it('turns on open websites without a saved start page', async () => {
    serve({ ...tenantSettings, enabled: false, sites: [], health: { ...tenantSettings.health, task_origins: true } })
    api.put.mockImplementation(async (_url: string, body: any) => ({ data: { ...body, version: 'v2' } }))
    const wrapper = await mountCard()
    const vm = wrapper.vm as any
    vm.settings.enabled = true
    expect(vm.validate()).toBe(false)
    vm.settings.open_sites = true
    expect(vm.validate()).toBe(true)
    await vm.save()
    expect(api.put.mock.calls[0][1]).toMatchObject({ enabled: true, open_sites: true, sites: [] })
    expect(wrapper.find('[data-testid="browser-open-sites-runner"]').exists()).toBe(false)
  })

  it('rejects non-HTTPS URLs, duplicate pages and invalid limits before saving', async () => {
    serve(tenantSettings)
    const wrapper = await mountCard()
    const vm = wrapper.vm as any
    vm.settings.max_tokens = 999
    vm.settings.sites[0].entry_url = 'http://portal.example.com'
    vm.settings.sites[0].pages.push({ key: 99, url: vm.settings.sites[0].pages[0].url, tools: [] })
    await vm.save()
    expect(vm.fieldErrors.max_tokens).toContain('1.000')
    const site = vm.settings.sites[0]
    expect(vm.fieldErrors[`site_${site.key}`]).toContain('HTTPS')
    expect(vm.fieldErrors.page_99).toContain('đã có')
    expect(vm.fieldErrors.tools_99).toContain('thao tác')
    expect(vm.error).toContain('Sửa các ô báo đỏ')
    // What hides a field in red is opened.
    expect(wrapper.findAll('details').map(fold => (fold.element as HTMLDetailsElement).open)).toEqual([true, true])
    expect(api.put).not.toHaveBeenCalled()
  })

  it('accepts valid numeric field values even when the UI component supplies strings', async () => {
    serve(tenantSettings)
    const vm = (await mountCard()).vm as any
    vm.settings.max_tokens = '12000'
    vm.settings.max_seconds = '90'
    expect(vm.validate()).toBe(true)
  })

  it('leaves the key to the owner, and offers no changes to a reader', async () => {
    useAuthStore().tenantPerms = { role: 'admin', permissions: { ai_engines: 'rw' } }
    serve({ ...tenantSettings, enabled: false, steel })
    const admin = await mountCard()
    expect(admin.find('[data-testid="steel-key"]').exists()).toBe(false)
    expect(admin.get('[data-testid="vendor-owner-only"]').text()).toContain('Chỉ Owner')
    expect(admin.find('[data-testid="browser-save"]').exists()).toBe(true)
    const vm = admin.vm as any
    vm.settings.enabled = true
    await vm.save()
    expect(vm.fieldErrors.enabled).toContain('Owner')
    // This admin has no access to the agents, so the last step says who does.
    expect(admin.find('[data-testid="browser-open-agents"]').exists()).toBe(false)
    expect(api.get.mock.calls.map(call => call[0])).not.toContain(root)

    const reader = await mountCard({ readonly: true })
    for (const id of ['steel-key', 'browser-save', 'browser-site-add']) expect(reader.find(`[data-testid="${id}"]`).exists()).toBe(false)
    ;(reader.vm as any).settings.enabled = true
    await (reader.vm as any).save()
    expect(api.put).not.toHaveBeenCalled()
  })

  it('follows access given in another tab, and saves over it without a conflict', async () => {
    serve({ ...tenantSettings, steel: { has_key: true, required: true } })
    const vm = (await mountCard()).vm as any
    expect(vm.missing).toEqual(['agents'])
    vm.settings.max_seconds = 120
    // The grant of an agent moved the version. The settings are the same.
    serve({ ...tenantSettings, version: 'v2', steel: { has_key: true, required: true } }, [{ agent_id: 'a1' }])
    window.dispatchEvent(new Event('focus'))
    await flushPromises()
    expect(vm.settings).toMatchObject({ version: 'v2', max_seconds: 120 })
    expect(vm.missing).toEqual([])

    serve({ ...tenantSettings, version: 'v3', steel: { has_key: true, required: true } })
    api.put.mockRejectedValueOnce({ response: { status: 409, data: { message: 'Cấu hình đã thay đổi.' } } })
      .mockImplementationOnce(async (_url: string, body: any) => ({ data: { ...body, version: 'v4' } }))
    await vm.save()
    expect(api.put.mock.calls.map(call => call[1].version)).toEqual(['v2', 'v3'])
    expect(vm.dirty).toBe(false)
    expect(vm.error).toBe('')
  })

  it('never saves over settings that somebody else changed, and offers a reload', async () => {
    serve(tenantSettings)
    const wrapper = await mountCard()
    const vm = wrapper.vm as any
    vm.settings.max_seconds = 120
    serve({ ...tenantSettings, version: 'v2', max_tokens: 5000 })
    api.put.mockRejectedValue({ response: { status: 409, data: { message: 'Cấu hình đã thay đổi.' } } })
    await vm.save()
    expect(api.put).toHaveBeenCalledTimes(1)
    expect(wrapper.get('[data-testid="browser-settings-error"]').text()).toContain('Người khác vừa đổi')
    // Removing the key meanwhile must not take the way out away.
    vm.error = ''
    await flushPromises()
    await vm.save()
    expect(api.put).toHaveBeenCalledTimes(1)
    await wrapper.get('[data-testid="browser-reload"]').trigger('click')
    await flushPromises()
    expect(vm.settings).toMatchObject({ version: 'v2', max_tokens: 5000, max_seconds: 300 })
    expect(vm.error).toBe('')
  })

  it('takes a save whose answer got lost as done, and duplicate tools as no change', async () => {
    const twice = { ...tenantSettings, sites: [{ entry_url: 'https://a.example.com', actions: { 'https://a.example.com': ['browser_click', 'browser_click'] } }] }
    serve(twice)
    const vm = (await mountCard()).vm as any
    expect(vm.dirty).toBe(false)
    vm.settings.max_seconds = 120
    await vm.refresh()
    expect(vm.conflict).toBe(false)
    api.put.mockRejectedValueOnce(new Error('timeout')).mockRejectedValueOnce({ response: { status: 409, data: {} } })
    await vm.save()
    serve({ ...twice, version: 'v2', max_seconds: 120 })
    await vm.save()
    expect(api.put).toHaveBeenCalledTimes(2)
    expect(vm.conflict).toBe(false)
    expect(vm.dirty).toBe(false)
  })

  it('does not take a cleared limit for the saved one', async () => {
    serve({ ...tenantSettings, max_tokens: 40000 })
    const vm = (await mountCard()).vm as any
    vm.settings.max_tokens = ''
    expect(vm.dirty).toBe(true)
    expect(vm.validate()).toBe(false)
  })

  it('keeps the actions of a website on screen while they are corrected', async () => {
    serve({ ...tenantSettings, open_sites: true, health: { ...tenantSettings.health, task_origins: true } })
    const wrapper = await mountCard()
    const vm = wrapper.vm as any
    expect(wrapper.find('.site-actions').exists()).toBe(false)
    vm.settings.sites[0].pages[0].url = 'http://bad'
    await vm.save()
    expect(wrapper.find('.site-actions').exists()).toBe(true)
    vm.fieldErrors = {}
    await flushPromises()
    expect(wrapper.find('.site-actions').exists()).toBe(true)
  })

  it('ignores an answer that a save has overtaken', async () => {
    serve({ ...tenantSettings, steel })
    const vm = (await mountCard()).vm as any
    let late!: (value: unknown) => void
    api.get.mockImplementationOnce(() => new Promise(resolve => { late = resolve }))
    const refreshing = vm.refresh()
    api.put.mockResolvedValue({ data: { has_key: true } })
    vm.apiKey = 'ste-key'
    await vm.save()
    late({ data: { ...tenantSettings, steel } })
    await refreshing
    expect(vm.settings.steel.has_key).toBe(true)
  })

  it('reads the sign-ins again after the key changed', async () => {
    serve({ ...tenantSettings, steel })
    api.put.mockResolvedValue({ data: { has_key: true } })
    const wrapper = shallowMount(BrowserSettingsCard, { props: { tenantId: 't1' }, global: { renderStubDefaultSlot: true, stubs: { BrowserLogins: false } } })
    await flushPromises()
    const asked = () => api.get.mock.calls.filter(call => call[0].endsWith('/logins')).length
    expect(asked()).toBe(1)
    ;(wrapper.vm as any).apiKey = 'ste-key'
    await (wrapper.vm as any).save()
    expect(asked()).toBe(2)
  })

  it('says when Steel does not answer instead of blaming the key', async () => {
    serve({ ...tenantSettings, steel })
    api.put.mockRejectedValue({ response: { status: 502, data: { message: 'Chưa kết nối được với Steel. Vui lòng thử lại.' } } })
    const vm = (await mountCard()).vm as any
    vm.apiKey = 'ste-key'
    await vm.save()
    expect(vm.fieldErrors).toEqual({})
    expect(vm.error).toContain('Chưa kết nối được với Steel')
  })

  it('claims no more than it knows about the whole setup', async () => {
    const done = { ...tenantSettings, steel: { has_key: true, required: true } }
    serve({ ...done, health: null }, [{ agent_id: 'a1' }])
    expect(((await mountCard()).vm as any).overall.text).toBe('Dịch vụ chưa phản hồi')
    // This admin may not see Sales agents, so an empty list proves nothing.
    useAuthStore().tenantPerms = { role: 'admin', permissions: { ai_engines: 'rw', ai_agent_management: 'r' } }
    serve(done)
    expect(((await mountCard()).vm as any).overall.text).toBe('Đang bật, quyền ở từng agent')
    useAuthStore().tenantPerms = { role: 'admin', permissions: { ai_engines: 'rw', ai_agent_management: 'r', sales_agent_management: 'r' } }
    expect(((await mountCard()).vm as any).overall.text).toBe('Còn 1 bước')
  })

  it('counts the agents with access and is ready once every step is done', async () => {
    serve({ ...tenantSettings, steel: { has_key: true, required: true } }, [{ agent_id: 'a1' }, { agent_id: 'a2' }])
    const wrapper = await mountCard()
    expect((wrapper.vm as any).missing).toEqual([])
    expect(wrapper.get('[data-testid="browser-state"]').text()).toBe('Đã thiết lập xong')
    expect(wrapper.get('[data-testid="browser-step-agents-state"]').text()).toBe('2 agent')
  })

  it('shows no key step on a server without Steel, and checks the service again without losing edits', async () => {
    serve({ ...tenantSettings, enabled: false, health: null })
    const wrapper = await mountCard()
    const vm = wrapper.vm as any
    expect(vm.steps.map((step: any) => step.key)).toEqual(['sites', 'service', 'agents'])
    expect(wrapper.find('[data-testid="browser-runner-offline"]').exists()).toBe(true)
    vm.settings.max_seconds = 120
    serve({ ...tenantSettings, enabled: false })
    await vm.refresh()
    expect(vm.settings.health).toEqual(tenantSettings.health)
    expect(vm.settings.max_seconds).toBe(120)
    expect(vm.dirty).toBe(true)
  })

  it('tells a missing service from a failed load', async () => {
    api.get.mockRejectedValue({ response: { status: 404, data: '404 page not found' } })
    const missing = await mountCard()
    expect((missing.vm as any).unavailable).toBe(true)
    expect(missing.text()).toContain('Máy chủ chưa mở Trình duyệt MCP')
    api.get.mockRejectedValue({ response: { status: 503, data: { message: 'Tạm thời không tải được' } } })
    const failed = await mountCard()
    expect((failed.vm as any).loadFailed).toBe(true)
    expect(failed.text()).toContain('Tạm thời không tải được')
    expect(failed.find('[data-testid="browser-save"]').exists()).toBe(false)
  })
})

describe('Browser access of an agent', () => {
  const grant = {
    version: 'g1',
    enabled: true,
    runtime: 'langflow',
    entries: [tenantSettings.sites[0].entry_url],
    tools: ['browser_click'],
    flow_id: 'browser-decision-flow',
    logins: [],
    login_options: [],
    sites: tenantSettings.sites,
    tenant_enabled: true,
    open_sites: false,
  }
  const url = '/tenants/t1/browser-tasks/agents/a1'
  const mountGrant = async (props = {}) => {
    const wrapper = shallowMount(BrowserAgentSettings, {
      props: { tenantId: 't1', agentId: 'a1', runtime: 'langflow', ...props },
      global: { renderStubDefaultSlot: true },
    })
    await flushPromises()
    return wrapper
  }

  it('saves only the agent grant contract, then tests the saved entry', async () => {
    api.get.mockResolvedValue({ data: grant })
    api.put.mockResolvedValue({ data: { version: 'g2' } })
    api.post.mockResolvedValue({ data: { ok: true, page: grant.entries[0], interaction_allowed: true } })
    const wrapper = await mountGrant()
    const vm = wrapper.vm as any
    expect(vm.grantDirty).toBe(false)
    vm.grant.tools = ['browser_type']
    await vm.testConnection()
    expect(api.post).not.toHaveBeenCalled()
    await vm.saveAndTest()
    expect(api.put).toHaveBeenCalledExactlyOnceWith(url, {
      version: 'g1', enabled: true, runtime: 'langflow', entries: grant.entries, tools: ['browser_type'], flow_id: 'browser-decision-flow', logins: [],
    })
    expect(vm.grant.version).toBe('g2')
    expect(vm.grantDirty).toBe(false)
    expect(api.post).toHaveBeenCalledWith(`${url}/test`, { entry_url: grant.entries[0] })
    expect(wrapper.text()).toContain('Agent có thể xin duyệt')
    expect(wrapper.emitted('grant-saved')).toHaveLength(1)
  })

  it('saves over a version that moved for another reason', async () => {
    api.get.mockResolvedValueOnce({ data: grant })
    const wrapper = await mountGrant()
    const vm = wrapper.vm as any
    vm.grant.tools = []
    api.put.mockRejectedValueOnce({ response: { status: 409, data: { message: 'Hãy tải lại trước khi lưu.' } } }).mockResolvedValueOnce({ data: { version: 'g8' } })
    api.get.mockResolvedValueOnce({ data: { ...grant, version: 'g7' } })
    expect(await vm.save()).toBe(true)
    expect(api.put.mock.calls.map(call => call[1].version)).toEqual(['g1', 'g7'])
    expect(wrapper.text()).not.toContain('Hãy tải lại')
  })

  it('does not test after a save that failed', async () => {
    api.get.mockResolvedValue({ data: grant })
    api.put.mockRejectedValue({ response: { status: 500, data: { message: 'Không lưu được.' } } })
    const wrapper = await mountGrant()
    const vm = wrapper.vm as any
    vm.grant.tools = []
    await vm.saveAndTest()
    expect(api.post).not.toHaveBeenCalled()
    expect(wrapper.text()).toContain('Không lưu được.')
    expect(vm.grantDirty).toBe(true)
  })

  it('blocks access changes until a changed runtime is saved on the agent', async () => {
    api.get.mockResolvedValue({ data: grant })
    const wrapper = await mountGrant({ runtime: 'native' })
    const vm = wrapper.vm as any
    expect(vm.runtimeChanged).toBe(true)
    expect(await vm.save()).toBe(false)
    expect(api.put).not.toHaveBeenCalled()
    expect(wrapper.find('[data-testid="browser-runtime-changed"]').exists()).toBe(true)
  })

  it('keeps members read-only even if a parent accidentally enables editing', async () => {
    useAuthStore().tenantPerms = { role: 'member', permissions: { ai_agent_management: 'rw' } }
    api.get.mockResolvedValue({ data: grant })
    const wrapper = await mountGrant({ readonly: false })
    await (wrapper.vm as any).save()
    expect(api.put).not.toHaveBeenCalled()
  })

  it('lets a manager take access away while the service is off', async () => {
    api.get.mockResolvedValue({ data: { ...grant, tenant_enabled: false } })
    api.put.mockResolvedValue({ data: { version: 'g2' } })
    const vm = (await mountGrant()).vm as any
    vm.grant.enabled = false
    expect(await vm.save()).toBe(true)
    expect(api.put).toHaveBeenCalledExactlyOnceWith(url, expect.objectContaining({ version: 'g1', enabled: false }))
  })

  it('takes the access as the server keeps it, so its order is no conflict later', async () => {
    const signIns = [{ id: 'l1', name: 'A', site: 'https://a.example.com', state: 'ready' }, { id: 'l2', name: 'B', site: 'https://b.example.com', state: 'ready' }]
    const stored = { ...grant, login_options: signIns }
    api.get.mockResolvedValue({ data: stored })
    api.put.mockResolvedValue({ data: { ...stored, version: 'g2', logins: ['l1', 'l2'] } })
    const wrapper = await mountGrant()
    const vm = wrapper.vm as any
    vm.grant.logins = ['l2', 'l1']
    await vm.save()
    vm.grant.tools = []
    api.get.mockResolvedValue({ data: { ...stored, version: 'g2', logins: ['l1', 'l2'] } })
    await vm.refresh()
    expect(wrapper.text()).not.toContain('Người khác vừa đổi')
    expect(vm.grant.tools).toEqual([])
  })

  it('keeps the selected test entry valid', async () => {
    const second = 'https://portal.example.com/other'
    api.get.mockResolvedValue({ data: { ...grant, entries: [...grant.entries, second], sites: [...grant.sites, { entry_url: second, actions: {} }] } })
    const vm = (await mountGrant()).vm as any
    vm.testEntry = second
    vm.grant.entries = [grant.entries[0]]
    await flushPromises()
    expect(vm.testEntry).toBe(grant.entries[0])
  })

  it('links to the shared settings only for managers who can open them', async () => {
    api.get.mockResolvedValue({ data: grant })
    useAuthStore().tenantPerms = { role: 'admin', permissions: { ai_agent_management: 'rw', ai_engines: '' } }
    const wrapper = await mountGrant()
    expect(wrapper.find('[data-testid="browser-open-setup"]').exists()).toBe(false)
    useAuthStore().tenantPerms = { role: 'admin', permissions: { ai_agent_management: 'rw', ai_engines: 'r' } }
    await flushPromises()
    const link = wrapper.get('[data-testid="browser-open-setup"]')
    expect(link.attributes('to')).toBe('/t1/ai-engines?section=browser')
    expect(link.attributes('target')).toBe('_blank')
  })

  it('takes new shared settings on return to the tab without losing edits', async () => {
    const added = 'https://portal.example.com/new'
    api.get.mockResolvedValueOnce({ data: { ...grant, tenant_enabled: false } })
    const wrapper = await mountGrant()
    const vm = wrapper.vm as any
    vm.grant.tools = ['browser_click', 'browser_type']
    vm.grant.flow_id = 'unsaved-flow'
    api.get.mockResolvedValueOnce({ data: { ...grant, version: 'g2', sites: [...grant.sites, { entry_url: added, actions: {} }] } })
    window.dispatchEvent(new Event('focus'))
    await flushPromises()
    expect(vm.tenantEnabled).toBe(true)
    expect(vm.sites.map((site: any) => site.entry_url)).toContain(added)
    expect(vm.grant).toMatchObject({ version: 'g2', tools: ['browser_click', 'browser_type'], flow_id: 'unsaved-flow' })
    expect(vm.grantDirty).toBe(true)
    wrapper.unmount()
    const calls = api.get.mock.calls.length
    window.dispatchEvent(new Event('focus'))
    expect(api.get).toHaveBeenCalledTimes(calls)
  })

  it('keeps an unsaved enable choice while a manager adds the first website', async () => {
    api.get.mockResolvedValueOnce({ data: { ...grant, entries: [], sites: [], enabled: false } })
    const wrapper = await mountGrant()
    const vm = wrapper.vm as any
    vm.grant.enabled = true
    api.get.mockResolvedValueOnce({ data: { ...grant, entries: [], enabled: false, version: 'g2' } })
    await vm.refresh()
    expect(vm.grant).toMatchObject({ enabled: true, version: 'g2' })
    expect(vm.grantDirty).toBe(true)
    wrapper.unmount()
  })

  it('never carries edits over access that somebody else changed', async () => {
    api.get.mockResolvedValueOnce({ data: grant })
    const wrapper = await mountGrant()
    const vm = wrapper.vm as any
    vm.grant.flow_id = 'mine'
    api.get.mockResolvedValueOnce({ data: { ...grant, version: 'g9', tools: ['browser_press_key'] } })
    await vm.refresh()
    expect(vm.grant.version).toBe('g1')
    expect(wrapper.text()).toContain('Người khác vừa đổi')
    wrapper.unmount()
  })

  it('reflects a removed website and a deleted sign-in', async () => {
    const erp = { id: 'l1', name: 'ERP', site: 'https://erp.example.com', state: 'ready' }
    api.get.mockResolvedValueOnce({ data: { ...grant, logins: ['l1'], login_options: [erp] } })
    const wrapper = await mountGrant()
    const vm = wrapper.vm as any
    vm.grant.tools = []
    api.get.mockResolvedValueOnce({ data: { ...grant, version: 'g2', enabled: false, entries: [], sites: [] } })
    await vm.refresh()
    expect(vm.grant).toMatchObject({ version: 'g2', enabled: false, entries: [], logins: [], tools: [] })
    wrapper.unmount()
  })

  it('lets an agent work without saved start pages when open websites are on', async () => {
    api.get.mockResolvedValue({ data: { ...grant, entries: [], open_sites: true } })
    expect(((await mountGrant()).vm as any).validate()).toBe(true)
  })

  it('allows one sign-in per website', async () => {
    const erp = { id: 'l1', name: 'ERP', site: 'https://erp.example.com', state: 'ready' }
    api.get.mockResolvedValue({ data: { ...grant, login_options: [erp, { ...erp, id: 'l2', name: 'ERP phụ', state: 'needed' }] } })
    api.put.mockResolvedValue({ data: { version: 'g2' } })
    const vm = (await mountGrant()).vm as any
    vm.grant.logins = ['l1', 'l2']
    await vm.save()
    expect(api.put).not.toHaveBeenCalled()
    expect(vm.errors.logins).toContain('Mỗi website')
    vm.grant.logins = ['l1']
    await vm.save()
    expect(api.put).toHaveBeenCalledWith(url, expect.objectContaining({ logins: ['l1'] }))
  })
})

describe('Saved website sign-ins', () => {
  const base = '/tenants/t1/browser-tasks/settings'
  const login = { id: 'l1', name: 'ERP', site: 'https://erp.example.com', state: 'needed' }
  const mountCard = async (props = {}) => {
    const wrapper = shallowMount(BrowserLogins, { props: { tenantId: 't1', hasKey: true, ...props }, global: { renderStubDefaultSlot: true } })
    await flushPromises()
    return wrapper
  }

  it('signs in through a window opened by the click and waits for Steel to save it', async () => {
    vi.useFakeTimers()
    try {
      const view = { opener: {}, location: { replace: vi.fn() }, close: vi.fn() }
      const open = vi.fn(() => view)
      vi.stubGlobal('open', open)
      window.open = open as any
      api.get.mockResolvedValue({ data: { logins: [login] } })
      const wrapper = await mountCard()
      const vm = wrapper.vm as any

      let answer!: (value: unknown) => void
      api.post.mockImplementationOnce(() => new Promise(resolve => { answer = resolve }))
      api.get.mockResolvedValue({ data: { logins: [{ ...login, state: 'signing_in', mine: true }] } })
      const opening = vm.signIn(login)
      expect(open).toHaveBeenCalledTimes(1)
      answer({ data: { view_url: 'https://view.steel.example/1' } })
      await opening
      expect(api.post).toHaveBeenCalledWith(`${base}/logins/l1/session`)
      expect(view.location.replace).toHaveBeenCalledWith('https://view.steel.example/1')
      expect(view.opener).toBeNull()
      expect(wrapper.get('[data-testid="login-view"]').attributes('href')).toBe('https://view.steel.example/1')

      api.post.mockResolvedValue({ data: {} })
      api.get.mockResolvedValue({ data: { logins: [{ ...login, state: 'saving' }] } })
      await vm.finish(vm.logins[0])
      expect(vm.viewURLs).toEqual({})
      api.get.mockResolvedValue({ data: { logins: [{ ...login, state: 'ready' }] } })
      await vi.advanceTimersByTimeAsync(3000)
      expect(vm.logins[0].state).toBe('ready')
      const calls = api.get.mock.calls.length
      await vi.advanceTimersByTimeAsync(10000)
      expect(api.get).toHaveBeenCalledTimes(calls)
      wrapper.unmount()
    } finally {
      vi.useRealTimers()
    }
  })

  it('closes the empty window and shows the reason when Steel refuses', async () => {
    const view = { close: vi.fn() }
    window.open = vi.fn(() => view) as any
    api.get.mockResolvedValue({ data: { logins: [login] } })
    api.post.mockRejectedValue({ response: { status: 400, data: { error: 'steel_no_credit', message: 'Tài khoản Steel đã hết tiền.' } } })
    const wrapper = await mountCard()
    await (wrapper.vm as any).signIn(login)
    expect(view.close).toHaveBeenCalled()
    expect((wrapper.vm as any).error).toBe('Tài khoản Steel đã hết tiền.')
  })

  it('leaves an open window to the person who opened it', async () => {
    useAuthStore().tenantPerms = { role: 'admin', permissions: { ai_engines: 'rw' } }
    api.get.mockResolvedValue({ data: { logins: [{ ...login, state: 'signing_in', mine: false }] } })
    const wrapper = await mountCard()
    expect(wrapper.find('[data-testid="login-finish"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="login-cancel"]').exists()).toBe(true)
    expect(wrapper.text()).toContain('Người khác đang đăng nhập')
    api.get.mockResolvedValue({ data: { logins: [] } })
    const noKey = await mountCard({ hasKey: false })
    expect(noKey.text()).toContain('cần lưu API key Steel trước')
    expect(noKey.find('[data-testid="login-add"]').exists()).toBe(false)
  })

  it('offers no changes to a reader', async () => {
    api.get.mockResolvedValue({ data: { logins: [login] } })
    const wrapper = await mountCard({ readonly: true })
    expect(wrapper.text()).toContain('ERP')
    for (const id of ['login-add', 'login-open']) expect(wrapper.find(`[data-testid="${id}"]`).exists()).toBe(false)
  })
})
