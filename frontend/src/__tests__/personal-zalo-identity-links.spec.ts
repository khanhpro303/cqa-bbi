// @vitest-environment happy-dom
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { defineComponent, watch } from 'vue'
import { createI18n } from 'vue-i18n'
import PersonalZaloIdentityLinks from '../components/channels/PersonalZaloIdentityLinks.vue'
import en from '../i18n/en'

const api = vi.hoisted(() => ({ get: vi.fn(), post: vi.fn(), delete: vi.fn() }))
vi.mock('../api', () => ({ default: api }))
enableAutoUnmount(afterEach)

const endpoint = '/tenants/tenant/channels/personal/personal-zalo/identity-links'
const expiresAt = '2099-11-27T00:00:00Z'
const verify = 'verify example-one-use-code'
const select = {
  name: 'TestSelect',
  props: ['modelValue', 'label', 'items'],
  emits: ['update:modelValue', 'update:search'],
  template: '<select :aria-label="label" :value="modelValue" @change="$emit(\'update:modelValue\', $event.target.value)"><option v-for="item in items" :key="item.value" :value="item.value">{{ item.title }}</option></select>',
}
const dialog = defineComponent({
  props: { modelValue: Boolean },
  emits: ['afterLeave'],
  setup(props, { emit }) {
    watch(() => props.modelValue, (open) => { if (!open) emit('afterLeave') }, { flush: 'post' })
  },
  template: '<div v-if="modelValue" role="dialog"><slot /></div>',
})

function mountLinks(accountBound = true, channelAllowsPairing = true) {
  return mount(PersonalZaloIdentityLinks, {
    attachTo: document.body,
    props: { tenantId: 'tenant', channelId: 'personal', accountBound, channelAllowsPairing },
    global: {
      plugins: [createI18n({ legacy: false, locale: 'en', messages: { en } })],
      stubs: {
        VSelect: select,
        VAutocomplete: select,
        VBtn: { template: '<button><slot /></button>' },
        VTextField: { props: ['label', 'modelValue'], template: '<input :aria-label="label" :value="modelValue">' },
        VListItem: { props: ['title'], template: '<div>{{ title }}<slot name="append" /></div>' },
        VDialog: dialog,
        VCard: { props: ['title'], template: '<div>{{ title }}<slot /></div>' },
        VChipGroup: { name: 'TestChips', props: ['modelValue'], emits: ['update:modelValue'], template: '<div><slot /></div>' },
      },
    },
  })
}

beforeEach(() => {
  vi.resetAllMocks()
  api.get.mockImplementation(async (path: string) => ({ data: path.endsWith('/options') ? {
    pairing_enabled: true,
    staff: [{ id: 'staff', name: 'An', channel_name: 'BBI OA' }],
    customers: [{ id: 'customer', name: 'Bình', customer_code: 'C01' }],
  } : [] }))
})

afterEach(() => vi.unstubAllGlobals())

describe('personal Zalo identity link management', () => {
  it('matches photos by role and profile ID and falls back to initials when missing or broken', async () => {
    api.get.mockImplementation(async (path: string) => ({ data: path.endsWith('/options') ? {
      pairing_enabled: true,
      staff: [{ id: '1', name: 'An Bình', avatar: 'https://example.test/staff.jpg' }],
      customers: [{ id: '1', name: 'An Bình', avatar: 'https://example.test/customer.jpg' },
        { id: '2', name: 'Đỗ Thị Hà' }],
    } : [
      { id: 'a', kind: 'customer', target_id: '1', expires_at: expiresAt },
      { id: 'b', kind: 'staff', target_id: '1', expires_at: expiresAt, sender_id: '42', verified_at: '2026-10-01' },
      { id: 'c', kind: 'customer', target_id: '2', expires_at: expiresAt },
    ] }))
    const wrapper = mountLinks()
    await flushPromises()
    const rows = wrapper.findAll('li')
    expect(rows[0].get('img').attributes('src')).toBe('https://example.test/customer.jpg')
    expect(rows[1].get('img').attributes('src')).toBe('https://example.test/staff.jpg')
    expect(rows[1].get('img').attributes('referrerpolicy')).toBe('no-referrer')
    expect(rows[1].text()).toContain('Zalo ID 42')
    expect(rows[2].text()).toContain('ĐH')
    await rows[0].get('img').trigger('error')
    expect(rows[0].find('img').exists()).toBe(false)
    expect(rows[0].text()).toContain('AB')
    expect(rows[1].find('img').exists()).toBe(true)
    expect(api.get).toHaveBeenCalledTimes(2)
  })

  it('lists the staff the bot does not know yet, by CQA account, and opens the link form for one', async () => {
    api.get.mockImplementation(async (path: string) => {
      if (path.endsWith('/options')) return { data: { pairing_enabled: true, staff: [
        // Two records of one account are one person, linked through either.
        { id: 'mia-a', name: 'Mia', user_id: 'mia' }, { id: 'mia-b', name: 'Mia Sale', user_id: 'mia' },
        // The same name is not the same person.
        { id: 'lan-1', name: 'Lan', user_id: 'lan-1' }, { id: 'lan-2', name: 'Lan', user_id: 'lan-2' },
        { id: 'own', name: 'Vy', user_id: 'vy', known: true },
        { id: 'code', name: 'Bình' }, { id: 'late', name: 'Tú' },
      ] } }
      if (path !== endpoint) return { data: [] }
      return { data: [
        { id: 'a', kind: 'staff', target_id: 'mia-b', expires_at: expiresAt, sender_id: '1', verified_at: '2026-10-01' },
        { id: 'b', kind: 'staff', target_id: 'lan-1', expires_at: expiresAt, sender_id: '2', verified_at: '2026-10-01' },
        { id: 'c', kind: 'staff', target_id: 'code', expires_at: expiresAt },
        { id: 'd', kind: 'staff', target_id: 'late', expires_at: '2020-01-01T00:00:00Z' },
        // A customer link with the same record ID says nothing about staff.
        { id: 'e', kind: 'customer', target_id: 'lan-2', expires_at: expiresAt, sender_id: '3', verified_at: '2026-10-01' },
      ] }
    })
    const wrapper = mountLinks()
    await flushPromises()
    const missing = wrapper.get('[data-testid="unlinked-staff"]')
    expect(missing.get('h3').text()).toBe('Not linked on this bot yet (2)')
    expect(missing.findAll('button').map((button) => button.attributes('aria-label'))).toEqual(['Link Lan', 'Link Tú'])
    expect(missing.get('[data-testid="waiting-staff"]').text()).toContain('Bình')

    await missing.get('button').trigger('click')
    await flushPromises()
    const staff = wrapper.get<HTMLSelectElement>(`select[aria-label="${en.personal_zalo_identity_staff}"]`)
    expect(staff.element.value).toBe('lan-2')
    expect(document.activeElement).toBe(wrapper.get('form').element)

    // On a staff member's own Zalo no bot runs, so nobody is missing.
    await wrapper.setProps({ staffZalo: true })
    expect(wrapper.find('[data-testid="unlinked-staff"]').exists()).toBe(false)
  })

  it('does not call everyone unlinked when the links cannot be read', async () => {
    api.get.mockImplementation(async (path: string) => {
      if (path.endsWith('/options')) return { data: { pairing_enabled: true, staff: [{ id: 'staff', name: 'An' }] } }
      throw new Error('down')
    })
    const wrapper = mountLinks()
    await flushPromises()
    expect(wrapper.text()).toContain(en.personal_zalo_identity_load_error)
    expect(wrapper.find('[data-testid="unlinked-staff"]').exists()).toBe(false)

    // Opening the form clears the message, not what is unknown.
    await wrapper.findAll('button').find((button) => button.text() === en.personal_zalo_identity_quick_link)!.trigger('click')
    expect(wrapper.text()).not.toContain(en.personal_zalo_identity_load_error)
    expect(wrapper.find('[data-testid="unlinked-staff"]').exists()).toBe(false)
  })

  it('forgets the chat picked for one person when another is picked from the list', async () => {
    api.get.mockImplementation(async (path: string) => {
      if (path.endsWith('/options')) return { data: { pairing_enabled: false, staff: [{ id: 'an', name: 'An' }, { id: 'vy', name: 'Vy' }] } }
      if (path.endsWith('/direct-conversations')) return { data: [{ id: 'chat-an', name: 'An', sender_id: '1024' }] }
      return { data: [] }
    })
    const wrapper = mountLinks(true, false)
    await flushPromises()
    const chat = wrapper.get<HTMLSelectElement>(`select[aria-label="${en.personal_zalo_identity_direct_chat}"]`)
    await vi.waitFor(() => expect(chat.text()).toContain('An · 1024'))
    await chat.setValue('c:chat-an')
    const pick = (name: string) => wrapper.get(`button[aria-label="Link ${name}"]`).trigger('click')
    await pick('Vy')
    await flushPromises()
    expect(wrapper.get<HTMLSelectElement>(`select[aria-label="${en.personal_zalo_identity_staff}"]`).element.value).toBe('vy')
    expect(chat.element.value).toBe('')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(api.post).not.toHaveBeenCalled()
    expect(wrapper.get('form').attributes('aria-label')).toBe(en.personal_zalo_identity_quick_link)
  })

  it('says that a code is awaited when everybody else is linked', async () => {
    api.get.mockImplementation(async (path: string) => ({ data: path.endsWith('/options')
      ? { pairing_enabled: true, staff: [{ id: 'code', name: 'Bình' }] }
      : [{ id: 'c', kind: 'staff', target_id: 'code', expires_at: expiresAt }] }))
    const wrapper = mountLinks()
    await flushPromises()
    const panel = wrapper.get('[data-testid="unlinked-staff"]')
    expect(panel.get('h3').text()).toBe('Waiting for staff to send their code')
    expect(panel.text()).toContain('Bình')
  })

  it('links an existing 1:1 chat to OA staff with pairing off and no verification command', async () => {
    api.get.mockImplementation(async (path: string) => {
      if (path.endsWith('/options')) {
        return { data: { pairing_enabled: false, staff: [{ id: 'staff', name: 'Lâm Khải', channel_name: 'BBI' }] } }
      }
      if (path.endsWith('/direct-conversations')) {
        return { data: [{ id: 'direct-chat', name: 'Lâm Khải', sender_id: '1024' }] }
      }
      return { data: [{ id: 'pending-link', kind: 'staff', target_id: 'staff', expires_at: expiresAt }] }
    })
    api.post.mockResolvedValue({ data: {
      id: 'pending-link', kind: 'staff', target_id: 'staff', expires_at: expiresAt,
      verified_at: '2026-11-27T00:00:00Z', sender_id: '1024',
    } })
    const wrapper = mountLinks(true, false)
    await flushPromises()
    // Codes cannot work with pairing off (Internbot): the link form opens by itself.
    expect(wrapper.findAll('button').some((button) => button.text() === en.personal_zalo_identity_use_code)).toBe(false)
    const directChat = wrapper.get(`select[aria-label="${en.personal_zalo_identity_direct_chat}"]`)
    const staff = wrapper.get(`select[aria-label="${en.personal_zalo_identity_staff}"]`)
    await vi.waitFor(() => expect(directChat.text()).toContain('Lâm Khải · 1024'))
    expect(staff.text()).toContain('Lâm Khải · BBI')
    await directChat.setValue('c:direct-chat')
    await staff.setValue('staff')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(api.post).toHaveBeenCalledWith(`${endpoint}/approve-staff`, { conversation_id: 'direct-chat', target_id: 'staff' })
    expect(wrapper.text()).toContain('Lâm Khải is now linked to this channel.')
    expect(wrapper.text()).toContain(en.personal_zalo_identity_verified)
    expect(wrapper.text()).not.toContain(en.personal_zalo_identity_pending)
    expect(wrapper.find('[data-testid="unlinked-staff"]').exists()).toBe(false)
    expect(wrapper.find(`input[aria-label="${en.personal_zalo_identity_command}"]`).exists()).toBe(false)
  })

  it('links a staff member seen only in a customer group', async () => {
    api.get.mockImplementation(async (path: string) => {
      if (path.endsWith('/options')) return { data: { staff: [{ id: 'staff', name: 'Sales Admin 1', channel_name: 'BBI' }] } }
      if (path.endsWith('/direct-conversations')) return { data: [{ id: 'chat', name: 'An', sender_id: '1024' }] }
      if (path.endsWith('/group-senders')) {
        return { data: [
          { sender_id: '1024', name: 'An', group_name: 'S062' },
          { sender_id: '2048', name: 'Bbi Hậu', group_name: 'S062 - LS22' },
        ] }
      }
      return { data: [] }
    })
    api.post.mockResolvedValue({ data: {
      id: 'link', kind: 'staff', target_id: 'staff', expires_at: expiresAt, verified_at: '2026-11-30T00:00:00Z', sender_id: '2048',
    } })
    const wrapper = mountLinks(true, false)
    await flushPromises()
    const [sender, staff] = wrapper.findAllComponents({ name: 'TestSelect' })
    await vi.waitFor(() => expect(sender.text()).toContain('Bbi Hậu · in group S062 - LS22 · 2048'))
    expect(sender.findAll('option')).toHaveLength(2)
    await sender.setValue('g:2048')
    await staff.setValue('staff')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(api.post).toHaveBeenCalledWith(`${endpoint}/approve-staff`, { group_sender_id: '2048', target_id: 'staff' })
    expect(wrapper.text()).toContain('Sales Admin 1 is now linked to this channel.')
  })

  it('requires a new selection when the admin edits a selected chat or staff search', async () => {
    api.get.mockImplementation(async (path: string) => {
      if (path.endsWith('/options')) return { data: { staff: [{ id: 'staff', name: 'An' }] } }
      if (path.endsWith('/direct-conversations')) return { data: [{ id: 'chat', name: 'An', sender_id: '1024' }] }
      return { data: [] }
    })
    const wrapper = mountLinks()
    await flushPromises()
    const [chat, staff] = wrapper.findAllComponents({ name: 'TestSelect' })
    const approve = () => wrapper.get('form').trigger('submit')
    await vi.waitFor(() => expect(chat.text()).toContain('An · 1024'))
    await chat.setValue('c:chat')
    await staff.setValue('staff')
    chat.vm.$emit('update:search', 'different chat')
    await approve()
    expect(api.post).not.toHaveBeenCalled()
    expect(chat.text()).not.toContain('An · 1024')
    await vi.waitFor(() => expect(api.get).toHaveBeenCalledWith(`${endpoint}/direct-conversations`,
      expect.objectContaining({ params: { q: 'different chat' } })))
    await chat.setValue('c:chat')
    chat.vm.$emit('update:search', 'An · 1024')
    staff.vm.$emit('update:search', 'different staff')
    await approve()
    expect(api.post).not.toHaveBeenCalled()
  })

  it('waits for the channel to bind its Zalo account', async () => {
    const wrapper = mountLinks(false)
    await flushPromises()
    expect(wrapper.text()).toContain(en.personal_zalo_identity_connect_first)
    expect(wrapper.find('form').exists()).toBe(false)
    expect(api.get).not.toHaveBeenCalled()
  })

  it('issues a code for a selected approved customer and only exposes it in the result', async () => {
    api.get.mockResolvedValueOnce({ data: [{
      id: 'expired-link', kind: 'customer', target_id: 'customer', expires_at: '2020-01-01T00:00:00Z',
    }] })
    api.post.mockResolvedValue({ data: {
      id: 'link-1', kind: 'customer', target_id: 'customer', expires_at: expiresAt, verification_command: verify,
    } })
    const copy = vi.fn().mockResolvedValue(undefined)
    vi.stubGlobal('navigator', { clipboard: { writeText: copy } })
    const wrapper = mountLinks()
    await flushPromises()
    expect(api.get).toHaveBeenCalledWith(endpoint)
    expect(api.get).toHaveBeenCalledWith(`${endpoint}/options`)
    expect(wrapper.get(`select[aria-label="${en.personal_zalo_identity_person}"]`).text()).toContain('An · BBI OA')
    await wrapper.get(`select[aria-label="${en.personal_zalo_identity_kind}"]`).setValue('customer')
    const target = wrapper.get(`select[aria-label="${en.personal_zalo_identity_person}"]`)
    expect(target.text()).toBe('Bình · C01')
    await target.setValue('customer')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(api.post).toHaveBeenCalledWith(endpoint, { kind: 'customer', target_id: 'customer' })
    expect(wrapper.text()).not.toContain(en.personal_zalo_identity_expired)
    const commandField = `input[aria-label="${en.personal_zalo_identity_command}"]`
    expect((wrapper.get(commandField).element as HTMLInputElement).value).toBe(verify)
    await wrapper.findAll('button').find((button) => button.text() === en.personal_zalo_identity_copy)!.trigger('click')
    await flushPromises()
    expect(copy).toHaveBeenCalledWith(verify)
    await wrapper.get(`button[aria-label="${en.personal_zalo_identity_hide}"]`).trigger('click')
    expect(wrapper.find(commandField).exists()).toBe(false)
    expect(wrapper.text()).toContain(en.personal_zalo_identity_pending)
  })

  it.each([[false, true], [true, false]])('offers linking instead of codes when channel ready = %s and backend ready = %s', async (channelReady, enabled) => {
    api.get.mockImplementation(async (path: string) => ({ data: path.endsWith('/options') ? {
      pairing_enabled: enabled, staff: [{ id: 'staff', name: 'An' }], customers: [],
    } : [] }))
    const wrapper = mountLinks(true, channelReady)
    await flushPromises()
    expect(wrapper.find(`select[aria-label="${en.personal_zalo_identity_person}"]`).exists()).toBe(false)
    expect(wrapper.text()).toContain(en.personal_zalo_identity_quick_help)
    await wrapper.get('form').trigger('submit')
    expect(api.post).not.toHaveBeenCalled()
  })

  it('allows revoking a staff link while pairing is disabled and restores focus', async () => {
    api.get.mockImplementation(async (path: string) => ({ data: path.endsWith('/options') ? {
      pairing_enabled: false, staff: [{ id: 'staff', name: 'An' }], customers: [],
    } : [{ id: 'link-2', kind: 'staff', target_id: 'staff', sender_id: '1024', verified_at: '2026-11-27T00:00:00Z', expires_at: expiresAt }] }))
    api.delete.mockResolvedValue({ data: {} })
    const wrapper = mountLinks()
    await flushPromises()
    expect(wrapper.text()).toContain(en.personal_zalo_identity_verified)
    const revokeButton = wrapper.get('button[aria-label="Revoke the link for An"]')
    await revokeButton.trigger('click')
    expect(wrapper.get('[role="dialog"]').attributes('aria-label')).toBe('Revoke the link for An')
    await wrapper.get('[role="dialog"]').findAll('button').find((button) => button.text() === en.cancel)!.trigger('click')
    expect(document.activeElement).toBe(revokeButton.element)
    await revokeButton.trigger('click')
    await wrapper.get('[role="dialog"]').findAll('button').find((button) => button.text() === en.revoke)!.trigger('click')
    await flushPromises()
    expect(api.delete).toHaveBeenCalledWith(`${endpoint}/link-2`)
    expect(wrapper.text()).not.toContain(en.personal_zalo_identity_verified)
    expect(document.activeElement).toBe(wrapper.get('h2').element)
  })

  it('keeps active links revocable when identity options cannot load', async () => {
    api.get.mockImplementation(async (path: string) => {
      if (path.endsWith('/options')) throw new Error('options unavailable')
      return { data: [{
        id: 'link-3', kind: 'staff', target_id: 'staff', sender_id: '2048',
        verified_at: '2026-11-27T00:00:00Z', expires_at: expiresAt,
      }] }
    })
    api.delete.mockResolvedValue({ data: {} })

    const wrapper = mountLinks()
    await flushPromises()

    expect(wrapper.text()).toContain(en.personal_zalo_identity_load_error)
    expect(wrapper.text()).toContain(en.personal_zalo_identity_prerequisites)
    expect(wrapper.text()).toContain(en.personal_zalo_identity_verified)
    expect((wrapper.get(`select[aria-label="${en.personal_zalo_identity_person}"]`).element as HTMLSelectElement).disabled).toBe(true)

    await wrapper.get('button[aria-label="Revoke the link for staff"]').trigger('click')
    await wrapper.get('[role="dialog"]').findAll('button').find((button) => button.text() === en.revoke)!.trigger('click')
    await flushPromises()

    expect(api.delete).toHaveBeenCalledWith(`${endpoint}/link-3`)
    expect(wrapper.text()).not.toContain(en.personal_zalo_identity_verified)
  })

  describe('people the Zalo account sees without any message', () => {
    type Reply = unknown | (() => Promise<unknown>)
    // Replies by the last part of the path. Anything else is an empty list.
    function serve(replies: Record<string, Reply>) {
      api.get.mockImplementation(async (path: string) => {
        const reply = replies[path.split('/').at(-1)!]
        return { data: typeof reply === 'function' ? await reply() : reply ?? [] }
      })
    }
    const options = {
      staff: [{ id: 'staff', name: 'An' }], customers: [{ id: 'customer', name: 'Bình', customer_code: 'C01' }],
    }
    const selects = (wrapper: ReturnType<typeof mountLinks>) => wrapper.findAllComponents({ name: 'TestSelect' })
    const chips = (wrapper: ReturnType<typeof mountLinks>) => wrapper.findAllComponents({ name: 'TestChips' })
    const contactCalls = () => api.get.mock.calls.filter(([path]) => path === `${endpoint}/contacts`).map(([, config]) => config.params)

    it('lists whoever has written first and links a friend request to a customer', async () => {
      let answer = (_: unknown) => {}
      serve({
        options,
        'direct-conversations': [{ id: 'chat', name: 'An', sender_id: '1024' }],
        contacts: () => new Promise((resolve) => { answer = resolve }),
      })
      api.post.mockResolvedValue({ data: {
        id: 'link', kind: 'customer', target_id: 'customer', expires_at: expiresAt, verified_at: '2026-12-01', sender_id: '4096',
      } })
      const wrapper = mountLinks(true, false)
      await flushPromises()
      // A slow Zalo account must not hold back the people CQA already knows.
      await vi.waitFor(() => expect(selects(wrapper)[0].text()).toBe('An · 1024'))
      answer({ total: 45, sources: { friend: 'ready' }, contacts: [
        { id: '1024', name: 'An', sources: ['friend'] },
        { id: '2048', name: 'Chi', sources: ['request_sent', 'friend'] },
        { id: '4096', name: 'Bình', sources: ['request_received'] },
      ] })
      await flushPromises()
      expect(selects(wrapper)[0].findAll('option').map((option) => option.text())).toEqual([
        'An · 1024', `Chi · ${en.personal_zalo_identity_source_friend} · 2048`,
        `Bình · ${en.personal_zalo_identity_source_request_received} · 4096`,
      ])
      expect(wrapper.text()).toContain('45 Zalo contacts match, showing 3.')

      await chips(wrapper)[0].vm.$emit('update:modelValue', 'customer')
      await flushPromises()
      const [person, target] = selects(wrapper)
      await person.setValue('p:2048')
      expect(wrapper.text()).not.toContain(en.personal_zalo_identity_stranger)
      await person.setValue('p:4096')
      expect(wrapper.text()).toContain(en.personal_zalo_identity_stranger)
      expect(target.text()).toBe('Bình · C01')
      await target.setValue('customer')
      await wrapper.get('form').trigger('submit')
      await flushPromises()
      expect(api.post).toHaveBeenCalledExactlyOnceWith(`${endpoint}/approve-customer`, { contact_id: '4096', target_id: 'customer' })
      expect(wrapper.text()).toContain('Bình is now linked to this channel.')
    })

    it('narrows the search to friend requests, friends or one group', async () => {
      serve({
        options,
        groups: { status: 'ready', items: [{ id: '77', name: 'Kho BBI' }] },
        contacts: { total: 1, sources: { group_member: 'partial' }, contacts: [{ id: '4096', name: 'Hà', sources: ['group_member'] }] },
      })
      api.post.mockResolvedValue({ data: { id: 'link', kind: 'staff', target_id: 'staff', expires_at: expiresAt } })
      const wrapper = mountLinks(true, false)
      await vi.waitFor(() => expect(contactCalls()).toEqual([{ q: '' }]))
      const messagedCalls = () => api.get.mock.calls.filter(([path]) => /direct-conversations|group-senders/.test(path)).length
      const before = messagedCalls()
      for (const [index, scope] of ['requests', 'friends'].entries()) {
        chips(wrapper)[1].vm.$emit('update:modelValue', scope)
        await vi.waitFor(() => expect(contactCalls()).toHaveLength(index + 2))
        expect(contactCalls().at(-1)).toEqual({ q: '', scope })
      }

      chips(wrapper)[1].vm.$emit('update:modelValue', 'group')
      await vi.waitFor(() => expect(selects(wrapper)[0].props('items')).toEqual([{ id: '77', name: 'Kho BBI' }]))
      // No group chosen yet, so there is nobody to ask for.
      expect(contactCalls()).toHaveLength(3)
      selects(wrapper)[0].vm.$emit('update:modelValue', { id: '77', name: 'Kho BBI' })
      await vi.waitFor(() => expect(selects(wrapper)[1].text()).toBe('Hà · in group Kho BBI · 4096'))
      expect(contactCalls().at(-1)).toEqual({ q: '', group_id: '77' })
      expect(messagedCalls()).toBe(before)
      expect(wrapper.text()).toContain(en.personal_zalo_identity_group_partial)
      await selects(wrapper)[1].setValue('p:4096')
      await selects(wrapper)[2].setValue('staff')
      await wrapper.get('form').trigger('submit')
      expect(api.post).toHaveBeenCalledWith(`${endpoint}/approve-staff`, {
        contact_id: '4096', contact_group_id: '77', target_id: 'staff',
      })
    })

    it('keeps the old search working when Zalo contacts cannot be read, and re-reads only on refresh', async () => {
      const down = async () => { throw new Error('gateway down') }
      serve({ options, contacts: down, 'direct-conversations': [{ id: 'chat', name: 'An', sender_id: '1024' }] })
      const wrapper = mountLinks(true, false)
      await vi.waitFor(() => expect(wrapper.text()).toContain(en.personal_zalo_identity_contacts_error))
      expect(wrapper.text()).not.toContain(en.personal_zalo_identity_chat_load_error)
      expect(selects(wrapper)[0].text()).toBe('An · 1024')

      serve({ options, contacts: { total: 0, sources: { friend: 'ready' }, contacts: [] } })
      await wrapper.findAll('button').find((button) => button.text() === en.refresh)!.trigger('click')
      await vi.waitFor(() => expect(contactCalls().at(-1)).toEqual({ q: '', refresh: true }))
      await flushPromises()
      expect(wrapper.text()).not.toContain(en.personal_zalo_identity_contacts_error)
      selects(wrapper)[0].vm.$emit('update:search', 'Hà')
      await vi.waitFor(() => expect(contactCalls().at(-1)).toEqual({ q: 'Hà' }))
    })

    it('says when the group list cannot be read', async () => {
      serve({ options, contacts: { contacts: [] }, groups: { status: 'waiting', items: [] } })
      const wrapper = mountLinks(true, false)
      await flushPromises()
      chips(wrapper)[1].vm.$emit('update:modelValue', 'group')
      await vi.waitFor(() => expect(wrapper.text()).toContain(en.personal_zalo_identity_contacts_error))
    })

    it.each(['personal_zalo_identity_sender_is_staff', 'personal_zalo_account_not_connected',
      'personal_zalo_contacts_unavailable'] as const)('explains %s', async (code) => {
      serve({ options, contacts: { total: 1, sources: {}, contacts: [{ id: '4096', name: 'Hà', sources: ['friend'] }] } })
      api.post.mockRejectedValue(Object.assign(new Error(code), { isAxiosError: true, response: { data: { error: code } } }))
      const wrapper = mountLinks(true, false)
      await vi.waitFor(() => expect(selects(wrapper)[0].text()).toContain('Hà'))
      await selects(wrapper)[0].setValue('p:4096')
      await selects(wrapper)[1].setValue('staff')
      await wrapper.get('form').trigger('submit')
      await flushPromises()
      expect(wrapper.text()).toContain(en[code])
    })
  })
})
