// @vitest-environment happy-dom
import { flushPromises, mount } from '@vue/test-utils'
import { defineComponent, h } from 'vue'
import { expect, it, vi } from 'vitest'
import ActivityLogs from '../views/ActivityLogs.vue'

const api = vi.hoisted(() => ({ get: vi.fn() }))
vi.mock('../api', () => ({ default: api }))
vi.mock('vue-router', () => ({ useRoute: () => ({ params: { tenantId: 'tenant-1' } }) }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key === 'nav_knowledge' ? 'Tài liệu chatbot' : key, te: () => false, locale: { value: 'vi' } }) }))
vi.mock('../stores/users', () => ({ useUserStore: () => ({ users: [], fetchUsers: async () => {} }) }))
vi.mock('../stores/auth', () => ({ useAuthStore: () => ({ tenantPerms: { role: 'owner' } }) }))

const FilterSelect = defineComponent({
  props: { items: Array<{ title: string; value: string }>, modelValue: String },
  emits: ['update:modelValue'],
  setup: (props, { emit }) => () => h('select', {
    value: props.modelValue,
    onChange: (event: Event) => emit('update:modelValue', (event.target as HTMLSelectElement).value),
  }, props.items?.map(item => h('option', { value: item.value }, item.title))),
})

it('filters and renders chatbot vector outage and recovery events', async () => {
  const common = { user_email: 'system', created_at: '2026-12-11T11:00:00Z' }
  api.get
    .mockResolvedValueOnce({ data: { data: [], total: 0 } })
    .mockResolvedValueOnce({ data: { total: 2, data: [
      { ...common, id: 'a1', action: 'knowledge.vector_search.error', detail: 'Đang tra tài liệu bằng từ khóa MySQL.', error_message: 'Tra cứu vector thất bại sau khi thử lại' },
      { ...common, id: 'a2', action: 'knowledge.vector_search.recovered', detail: 'Đã kết nối lại để tra cứu tài liệu bằng vector.' },
    ] } })
  const wrapper = mount(ActivityLogs, {
    global: {
      mocks: { $t: (key: string) => key },
      stubs: {
        VSelect: FilterSelect, DeleteLogsDialog: true, VCard: { template: '<div><slot /></div>' },
        VBtn: true, VIcon: true, VSnackbar: true, VProgressLinear: true,
      },
    },
  })
  try {
    await flushPromises()
    expect(wrapper.get('option[value="knowledge."]').text()).toBe('Tài liệu chatbot')
    await wrapper.get('select').setValue('knowledge.')
    await flushPromises()
    expect(api.get).toHaveBeenLastCalledWith('/tenants/tenant-1/activity-logs', {
      params: { page: 1, per_page: 20, action: 'knowledge.' },
    })
    expect(wrapper.text()).toContain('Tra cứu vector thất bại sau khi thử lại')
    expect(wrapper.text()).toContain('Đã kết nối lại để tra cứu tài liệu bằng vector.')
  } finally {
    wrapper.unmount()
  }
})
