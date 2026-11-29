// @vitest-environment happy-dom
import { flushPromises, shallowMount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { ref } from 'vue'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import NotificationRoutesSettings from '../components/settings/NotificationRoutesSettings.vue'
import { useAuthStore } from '../stores/auth'

const api = vi.hoisted(() => ({ get: vi.fn(), post: vi.fn(), put: vi.fn(), patch: vi.fn() }))
vi.mock('../api', () => ({ default: api }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ locale: ref('vi') }) }))

const routes = [
  {
    id: 'smtp-1', name: 'SMTP vận hành', provider: 'smtp', enabled: true, configured: true, has_secret: true,
    from: 'CQA <ops@example.com>', to: 'manager@example.com', smtp_host: 'smtp.example.com', smtp_port: 587, smtp_user: 'ops@example.com',
  },
  {
    id: 'resend-1', name: 'Resend cảnh báo', provider: 'resend', enabled: false, configured: true, has_secret: true,
    from: 'CQA <alerts@notify.example.com>', to: 'admin@example.com',
  },
  {
    id: 'telegram-1', name: 'Telegram kỹ thuật', provider: 'telegram', enabled: false, configured: false, has_secret: false,
    chat_id: '-100123',
  },
]

function mountSettings(role = 'owner') {
  const pinia = createPinia()
  setActivePinia(pinia)
  useAuthStore().tenantPerms = { role, permissions: { settings: 'r' } }
  return shallowMount(NotificationRoutesSettings, {
    props: { tenantId: 'tenant-1' },
    global: {
      plugins: [pinia],
      renderStubDefaultSlot: true,
      stubs: Object.fromEntries([
        'VAlert', 'VAvatar', 'VBtn', 'VCard', 'VCardActions', 'VCardText', 'VCardTitle', 'VChip', 'VCol',
        'VDialog', 'VDivider', 'VIcon', 'VList', 'VListItem', 'VListItemSubtitle', 'VListItemTitle',
        'VProgressLinear', 'VRow', 'VSelect', 'VSnackbar', 'VSpacer', 'VSwitch', 'VTextField',
      ].map(name => [name, true])),
    },
  })
}

describe('tenant notification route settings', () => {
  beforeEach(() => {
    vi.stubGlobal('localStorage', {
      getItem: vi.fn(() => null),
      setItem: vi.fn(),
      removeItem: vi.fn(),
      clear: vi.fn(),
    })
    api.get.mockReset().mockResolvedValue({ data: { routes: structuredClone(routes) } })
    api.post.mockReset().mockResolvedValue({ data: { status: 'ok' } })
    api.put.mockReset()
    api.patch.mockReset()
  })

  it('summarizes enabled, disabled, and incomplete providers without exposing secrets', async () => {
    const wrapper = mountSettings()
    await flushPromises()
    const vm = wrapper.vm as any

    expect(api.get).toHaveBeenCalledWith('/tenants/tenant-1/settings/notification-routes')
    expect(vm.routes).toHaveLength(3)
    expect(vm.providerStatus('smtp')).toMatchObject({ label: 'Đang bật', color: 'success' })
    expect(vm.providerStatus('resend')).toMatchObject({ label: 'Đã cấu hình, đang tắt', color: 'warning' })
    expect(vm.providerStatus('telegram')).toMatchObject({ label: 'Chưa cấu hình', color: 'grey' })
    expect(vm.routes.every((route: Record<string, unknown>) => !Object.hasOwn(route, 'secret'))).toBe(true)
    wrapper.unmount()
  })

  it('keeps the encrypted secret when an existing route is edited without a new one', async () => {
    api.put.mockResolvedValueOnce({ data: { ...routes[1], name: 'Resend hệ thống', enabled: true } })
    const wrapper = mountSettings()
    await flushPromises()
    const vm = wrapper.vm as any

    vm.openEdit(vm.routes[1])
    vm.draft.name = 'Resend hệ thống'
    vm.draft.enabled = true
    await vm.saveRoute()

    expect(api.put).toHaveBeenCalledWith('/tenants/tenant-1/settings/notification-routes/resend-1', {
      name: 'Resend hệ thống', provider: 'resend', enabled: true,
      from: 'CQA <alerts@notify.example.com>', to: 'admin@example.com',
      smtp_host: '', smtp_port: 587, smtp_user: '', chat_id: '', secret: '',
    })
    expect(vm.routes[1].enabled).toBe(true)
    wrapper.unmount()
  })

  it('requires a secret for a new route and limits managed SMTP ports', async () => {
    const wrapper = mountSettings()
    await flushPromises()
    const vm = wrapper.vm as any

    vm.openCreate('smtp')
    Object.assign(vm.draft, {
      name: 'SMTP khác', smtp_host: 'smtp.example.com', smtp_port: 25,
      from: 'ops@example.com', to: 'admin@example.com', smtp_user: 'ops@example.com', secret: 'password',
    })
    await vm.saveRoute()
    expect(api.post).not.toHaveBeenCalled()
    expect(vm.formError).toBe('Vui lòng điền đủ các trường cấu hình.')

    vm.draft.smtp_port = 465
    vm.draft.secret = ''
    await vm.saveRoute()
    expect(api.post).not.toHaveBeenCalled()
    expect(vm.formError).toBe('Cần nhập thông tin bí mật trước khi lưu.')
    wrapper.unmount()
  })

  it('toggles only enabled and asks for a password if authenticated SMTP moves', async () => {
    const wrapper = mountSettings()
    await flushPromises()
    const vm = wrapper.vm as any
    api.patch.mockResolvedValueOnce({ data: { ...routes[0], enabled: false } })
    await vm.toggleRoute(vm.routes[0], false)
    expect(api.patch).toHaveBeenCalledWith('/tenants/tenant-1/settings/notification-routes/smtp-1', { enabled: false })
    expect(vm.routes[0].enabled).toBe(false)

    vm.openEdit(vm.routes[0])
    vm.draft.smtp_host = 'smtp-new.example.com'
    await vm.saveRoute()
    expect(api.put).not.toHaveBeenCalled()
    expect(vm.formError).toContain('Nhập lại mật khẩu')
    wrapper.unmount()
  })

  it('tests only a saved configured route through its dedicated endpoint', async () => {
    const wrapper = mountSettings()
    await flushPromises()
    const vm = wrapper.vm as any

    await vm.testRoute(vm.routes[0])
    expect(api.post).toHaveBeenCalledWith('/tenants/tenant-1/settings/notification-routes/smtp-1/test')
    expect(wrapper.text()).toContain('Hệ thống gửi đã tiếp nhận thông báo test.')

    api.post.mockClear()
    await vm.testRoute(vm.routes[2])
    expect(api.post).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it('keeps member access read-only even when settings read permission is present', async () => {
    const wrapper = mountSettings('member')
    await flushPromises()
    const vm = wrapper.vm as any
    expect(vm.canManage).toBe(false)
    vm.openCreate('resend')
    expect(vm.dialogOpen).toBe(false)
    await vm.toggleRoute(vm.routes[0], false)
    await vm.testRoute(vm.routes[0])
    expect(api.put).not.toHaveBeenCalled()
    expect(api.patch).not.toHaveBeenCalled()
    expect(api.post).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it('renders provider brand icons and keeps route info separated from the single-line action controls', async () => {
    const wrapper = mountSettings()
    await flushPromises()

    const providerIcons = wrapper.findAll('notification-provider-icon-stub').map(el => el.attributes('provider'))
    expect(providerIcons).toContain('smtp')
    expect(providerIcons).toContain('resend')
    expect(providerIcons).toContain('telegram')

    const resendRow = wrapper.get('[data-testid="notification-route-resend-1"]')
    expect(resendRow.find('.notification-route-main').exists()).toBe(true)
    expect(resendRow.find('.notification-route-info .notification-route-status-chip').exists()).toBe(true)
    expect(resendRow.find('.notification-route-actions .notification-route-switch').exists()).toBe(true)
    expect(resendRow.findAll('.notification-route-actions .notification-route-btn')).toHaveLength(2)
    wrapper.unmount()
  })
})
