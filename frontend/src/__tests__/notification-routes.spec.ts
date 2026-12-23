// @vitest-environment happy-dom
import { flushPromises, mount, shallowMount } from '@vue/test-utils'
import { defineComponent, reactive, toRef } from 'vue'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import StepOutput from '../components/JobWizard/StepOutput.vue'
import CampaignAlertOutputs, { type AlertOutput } from '../components/channels/CampaignAlertOutputs.vue'
import { routeOptions as buildRouteOptions, useNotificationRoutes, type NotificationRouteOption } from '../composables/useNotificationRoutes'

const api = vi.hoisted(() => ({ get: vi.fn(), post: vi.fn() }))
vi.mock('../api', () => ({ default: api }))
vi.mock('vue-router', () => ({ useRoute: () => ({ params: { tenantId: 'tenant-a' } }) }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))

const Harness = defineComponent({
  props: { tenantId: { type: String, required: true } },
  setup(props) {
    return useNotificationRoutes(toRef(props, 'tenantId'))
  },
  template: `
    <div>
      <span data-testid="available">{{ availableRoutes.map(route => route.id).join(',') }}</span>
      <span data-testid="unavailable">{{ unavailableRoutes.map(route => route.id).join(',') }}</span>
      <span data-testid="statuses">{{ providerStatuses.map(item => item.provider + ': ' + item.status).join(', ') }}</span>
      <span data-testid="error">{{ loadError }}</span>
      <button data-testid="retry" @click="loadRoutes">Retry</button>
    </div>
  `,
})

const routeOptions: NotificationRouteOption[] = [
  { id: 'route-resend', name: 'Email hệ thống', provider: 'resend', enabled: true, configured: true },
  { id: 'route-smtp-off', name: 'SMTP dự phòng', provider: 'smtp', enabled: false, configured: true },
  { id: 'route-telegram-missing', name: 'Telegram', provider: 'telegram', enabled: true, configured: false },
]

beforeEach(() => {
  api.get.mockReset()
  api.post.mockReset()
})

describe('notification route options', () => {
  it('labels previously selected disabled and unavailable routes without making them selectable', () => {
    const items = buildRouteOptions(routeOptions, 'old-route')
    expect(items.find(item => item.value === 'route-smtp-off')).toMatchObject({
      title: 'SMTP dự phòng · SMTP · Đang tắt', props: { disabled: true },
    })
    expect(items.find(item => item.value === 'old-route')).toMatchObject({
      title: 'Đường gửi đã lưu · Chưa tải được cấu hình', props: { disabled: true },
    })
  })

  it('exposes only routes that are enabled and fully configured', async () => {
    api.get.mockResolvedValueOnce({ data: { routes: routeOptions } })
    const wrapper = mount(Harness, { props: { tenantId: 'tenant-a' } })
    await flushPromises()

    expect(api.get).toHaveBeenCalledWith('/tenants/tenant-a/notification-routes/options')
    expect(wrapper.get('[data-testid="available"]').text()).toBe('route-resend')
    expect(wrapper.get('[data-testid="unavailable"]').text()).toBe('route-smtp-off,route-telegram-missing')
    expect(wrapper.get('[data-testid="statuses"]').text()).toBe('SMTP: Đang tắt, Resend: Đang bật, Telegram: Chưa cấu hình')
    expect(wrapper.get('[data-testid="error"]').text()).toBe('false')
  })

  it('can retry after the options request fails', async () => {
    api.get
      .mockRejectedValueOnce(new Error('offline'))
      .mockResolvedValueOnce({ data: { routes: routeOptions } })
    const wrapper = mount(Harness, { props: { tenantId: 'tenant-a' } })
    await flushPromises()
    expect(wrapper.get('[data-testid="error"]').text()).toBe('true')

    await wrapper.get('[data-testid="retry"]').trigger('click')
    await flushPromises()
    expect(wrapper.get('[data-testid="available"]').text()).toBe('route-resend')
  })
})

it('preserves legacy credentials until the user selects a central route', async () => {
  api.get.mockImplementation(async (url: string) => {
    if (url.endsWith('/notification-routes/options')) return { data: { routes: routeOptions } }
    return { data: [] }
  })
  api.post.mockResolvedValue({})
  const form = {
    outputs: JSON.stringify([{ type: 'email', smtp_host: 'smtp.example.com', smtp_port: 587, smtp_pass: 'secret', from: 'old@example.com', to: 'team@example.com' }]),
    outputs_validated: false,
  }
  const wrapper = shallowMount(StepOutput, {
    props: { form },
    global: {
      mocks: { $t: (key: string) => key },
      renderStubDefaultSlot: true,
      stubs: {
        RouterLink: { template: '<a><slot /></a>' },
        VBtn: { props: ['disabled'], template: '<button :disabled="disabled"><slot /></button>' },
        VSelect: {
          props: ['modelValue', 'items', 'label', 'disabled'],
          template: '<button :data-label="label" :disabled="disabled" @click="$emit(\'update:modelValue\', items?.find(item => item.value !== \'__legacy__\')?.value)">{{ label }}</button>',
        },
      },
    },
  })
  await flushPromises()

  let saved = JSON.parse(form.outputs)[0]
  expect(saved.smtp_pass).toBe('secret')
  expect(saved.route_id).toBeUndefined()

  await wrapper.get('[data-label="Đường gửi"]').trigger('click')
  await flushPromises()
  saved = JSON.parse(form.outputs)[0]
  expect(saved).toMatchObject({ type: 'email', route_id: 'route-resend', template: 'default' })
  expect(saved.smtp_host).toBeUndefined()
  expect(saved.smtp_pass).toBeUndefined()
  expect(saved.to).toBeUndefined()
  expect(form.outputs_validated).toBe(true)
  expect(api.post).not.toHaveBeenCalled()

  const testButton = wrapper.findAll('button').find(button => button.text().includes('Test gửi'))!
  await testButton.trigger('click')
  await flushPromises()
  expect(api.post).toHaveBeenCalledWith('/tenants/tenant-a/test-output', { type: 'email', route_id: 'route-resend' })
  expect(form.outputs_validated).toBe(true)
})

it('shows the whole test-send error in a toast', async () => {
  const reason = 'Kênh "Bibiai": nhóm có 2 tài khoản chưa xác minh là nhân viên (Anh Tư, Chị Năm)'
  api.get.mockResolvedValue({ data: { routes: [] } })
  api.post.mockRejectedValueOnce({ response: { data: { error: reason } } })
  const form = reactive({ outputs: JSON.stringify([{ type: 'zalo', channel_id: 'pz', group_id: '123' }]), outputs_validated: false })
  const wrapper = shallowMount(StepOutput, {
    props: { form },
    global: {
      mocks: { $t: (key: string) => key },
      renderStubDefaultSlot: true,
      stubs: {
        RouterLink: { template: '<a><slot /></a>' },
        VBtn: { props: ['disabled'], template: '<button :disabled="disabled"><slot /></button>' },
        VSnackbar: { props: ['modelValue', 'color'], template: '<div v-if="modelValue" data-testid="toast" :data-color="color"><slot /></div>' },
      },
    },
  })
  await flushPromises()
  const send = async () => {
    await wrapper.findAll('button').find(button => button.text().includes('Test gửi'))!.trigger('click')
    await flushPromises()
  }

  await send()
  const toast = wrapper.get('[data-testid="toast"]')
  expect(toast.text()).toBe(reason)
  expect(toast.attributes('data-color')).toBe('error')
  expect(form.outputs_validated).toBe(false)

  api.post.mockResolvedValueOnce({ data: {} })
  await send()
  expect(wrapper.get('[data-testid="toast"]').attributes('data-color')).toBe('success')
  expect(form.outputs_validated).toBe(true)
})

it('replaces a campaign legacy output with a route-only output explicitly', async () => {
  api.get.mockResolvedValue({ data: { routes: routeOptions } })
  let outputs: AlertOutput[] = [{ type: 'telegram', bot_token: 'old-token', chat_id: '-1001' }]
  const wrapper = shallowMount(CampaignAlertOutputs, {
    props: {
      tenantId: 'tenant-a',
      modelValue: outputs,
      'onUpdate:modelValue': (value: typeof outputs) => { outputs = value },
    },
    global: {
      mocks: { $t: (key: string) => key },
      renderStubDefaultSlot: true,
      stubs: {
        RouterLink: { template: '<a><slot /></a>' },
        VSelect: {
          props: ['modelValue', 'items', 'label'],
          template: '<button :data-label="label" @click="$emit(\'update:modelValue\', items?.find(item => item.value !== \'__legacy__\')?.value)">{{ label }}</button>',
        },
      },
    },
  })
  await flushPromises()

  expect(outputs[0]).toMatchObject({ bot_token: 'old-token', chat_id: '-1001' })
  await wrapper.get('[data-label="Đường gửi"]').trigger('click')
  await flushPromises()

  expect(outputs[0]).toEqual({ type: 'email', route_id: 'route-resend' })
})
