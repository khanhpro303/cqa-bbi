// @vitest-environment happy-dom
import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import WorkCalendarSettings from '../components/settings/WorkCalendarSettings.vue'

const api = vi.hoisted(() => ({ get: vi.fn(), put: vi.fn() }))
vi.mock('../api', () => ({ default: api }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))

const Checkbox = {
  props: ['modelValue', 'value', 'label', 'disabled'],
  emits: ['update:modelValue'],
  template: '<input type="checkbox" :aria-label="label" :checked="modelValue.includes(value)" :disabled="disabled" @change="toggle" />',
  methods: {
    toggle(this: any, event: Event) {
      const checked = (event.target as HTMLInputElement).checked
      this.$emit('update:modelValue', checked ? [...this.modelValue, this.value] : this.modelValue.filter((day: number) => day !== this.value))
    },
  },
}
const TextField = {
  props: ['modelValue', 'label', 'readonly', 'disabled'],
  emits: ['update:modelValue'],
  template: '<input :aria-label="label" :value="modelValue" :readonly="readonly" :disabled="disabled" @input="$emit(\'update:modelValue\', $event.target.value)" />',
}
const stubs = {
  VAlert: { template: '<div><slot /></div>' },
  VBtn: { props: ['disabled'], emits: ['click'], template: '<button :disabled="disabled" @click="$emit(\'click\')"><slot /></button>' },
  VCard: { template: '<div><slot /></div>' },
  VCheckbox: Checkbox,
  VIcon: true,
  VProgressLinear: true,
  VTextField: TextField,
}

function mountCalendar(canEdit = true) {
  return mount(WorkCalendarSettings, {
    props: { tenantId: 'tenant-1', canEdit },
    global: { stubs, mocks: { $t: (key: string) => key } },
  })
}

describe('work calendar settings', () => {
  beforeEach(() => {
    api.get.mockReset().mockResolvedValue({
      data: { weekly_days_off: [0, 3], holiday_sheet_url: 'https://docs.google.com/spreadsheets/d/e/2PACX-old/pub?output=csv' },
    })
    api.put.mockReset().mockImplementation(async (_url: string, body: unknown) => ({ data: body }))
  })

  it('loads working days and saves them with the published holiday link', async () => {
    const wrapper = mountCalendar()
    await flushPromises()

    expect(api.get).toHaveBeenCalledWith('/tenants/tenant-1/settings/work-calendar')
    expect(wrapper.findAll('input[type="checkbox"]')).toHaveLength(7)
    expect(wrapper.get<HTMLInputElement>('input[aria-label="weekday_monday"]').element.checked).toBe(true)
    expect(wrapper.get<HTMLInputElement>('input[aria-label="weekday_wednesday"]').element.checked).toBe(false)
    expect(wrapper.get<HTMLInputElement>('input[aria-label="weekday_sunday"]').element.checked).toBe(false)

    await wrapper.get('input[aria-label="weekday_saturday"]').setValue(false)
    const sheet = wrapper.get<HTMLInputElement>('input[aria-label="work_calendar_holiday_sheet_url"]')
    expect(sheet.element.value).toContain('2PACX-old')
    await sheet.setValue(' https://docs.google.com/spreadsheets/d/e/2PACX-new/pubhtml?gid=0 ')
    await wrapper.get('[data-testid="work-calendar-save"]').trigger('click')
    await flushPromises()

    expect(api.put).toHaveBeenCalledWith('/tenants/tenant-1/settings/work-calendar', {
      weekly_days_off: [0, 3, 6],
      holiday_sheet_url: 'https://docs.google.com/spreadsheets/d/e/2PACX-new/pubhtml?gid=0',
    })
    wrapper.unmount()
  })

  it('defaults to Monday through Saturday and keeps read-only access immutable', async () => {
    api.get.mockResolvedValueOnce({ data: { weekly_days_off: [0], holiday_sheet_url: '' } })
    const wrapper = mountCalendar(false)
    await flushPromises()

    const checked = wrapper.findAll<HTMLInputElement>('input[type="checkbox"]').filter(input => input.element.checked)
    expect(checked).toHaveLength(6)
    expect(wrapper.find('[data-testid="work-calendar-save"]').exists()).toBe(false)
    expect(wrapper.get('input[aria-label="work_calendar_holiday_sheet_url"]').attributes('readonly')).toBeDefined()
    expect(wrapper.text()).toContain('work_calendar_read_only')
    expect(api.put).not.toHaveBeenCalled()
    wrapper.unmount()
  })
})
