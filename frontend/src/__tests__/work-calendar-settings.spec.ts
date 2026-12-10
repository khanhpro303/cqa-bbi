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
const Textarea = {
  props: ['modelValue', 'label', 'readonly', 'disabled'],
  emits: ['update:modelValue'],
  template: '<textarea :aria-label="label" :value="modelValue" :readonly="readonly" :disabled="disabled" @input="$emit(\'update:modelValue\', $event.target.value)" />',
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
  VTextarea: Textarea,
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
      data: {
        weekly_days_off: [0, 3],
        holiday_dates: ['2027-04-30'],
        holiday_sheet_url: 'https://docs.google.com/spreadsheets/d/e/2PACX-old/pub?output=csv',
        dt: '15:30', ws: '08:00', we: '17:00', lt_bbi: 12.5,
      },
    })
    api.put.mockReset().mockImplementation(async (_url: string, body: unknown) => ({ data: body }))
  })

  it('loads and saves the published link, specific holidays and weekly schedule', async () => {
    const wrapper = mountCalendar()
    await flushPromises()

    expect(api.get).toHaveBeenCalledWith('/tenants/tenant-1/settings/work-calendar')
    expect(wrapper.findAll('input[type="checkbox"]')).toHaveLength(7)
    expect(wrapper.get<HTMLInputElement>('input[aria-label="weekday_monday"]').element.checked).toBe(true)
    expect(wrapper.get<HTMLInputElement>('input[aria-label="weekday_wednesday"]').element.checked).toBe(false)
    expect(wrapper.get<HTMLInputElement>('input[aria-label="weekday_sunday"]').element.checked).toBe(false)

    const sheet = wrapper.get<HTMLInputElement>('input[aria-label="work_calendar_holiday_sheet_url"]')
    expect(sheet.element.value).toContain('2PACX-old')
    await sheet.setValue(' https://docs.google.com/spreadsheets/d/e/2PACX-new/pubhtml?gid=0 ')
    await wrapper.get('input[aria-label="weekday_saturday"]').setValue(false)
    await wrapper.get('textarea[aria-label="work_calendar_specific_holidays"]').setValue('30/04/2027\n01/05/2027')
    expect(wrapper.get<HTMLInputElement>('[data-testid="work-calendar-dt"]').element.value).toBe('15:30')
    expect(wrapper.get<HTMLInputElement>('[data-testid="work-calendar-lt-bbi"]').element.value).toBe('12.5')
    await wrapper.get('[data-testid="work-calendar-dt"]').setValue('16:00')
    await wrapper.get('[data-testid="work-calendar-ws"]').setValue('07:30')
    await wrapper.get('[data-testid="work-calendar-we"]').setValue('17:30')
    await wrapper.get('[data-testid="work-calendar-lt-bbi"]').setValue('16.5')
    await wrapper.get('[data-testid="work-calendar-save"]').trigger('click')
    await flushPromises()

    expect(api.put).toHaveBeenCalledWith('/tenants/tenant-1/settings/work-calendar', {
      weekly_days_off: [0, 3, 6],
      holiday_dates: ['30/04/2027', '01/05/2027'],
      holiday_sheet_url: 'https://docs.google.com/spreadsheets/d/e/2PACX-new/pubhtml?gid=0',
      dt: '16:00',
      ws: '07:30',
      we: '17:30',
      lt_bbi: 16.5,
    })
    wrapper.unmount()
  })

  it('defaults to Monday through Saturday and keeps read-only access immutable', async () => {
    api.get.mockResolvedValueOnce({ data: { weekly_days_off: [0], holiday_dates: [] } })
    const wrapper = mountCalendar(false)
    await flushPromises()

    const checked = wrapper.findAll<HTMLInputElement>('input[type="checkbox"]').filter(input => input.element.checked)
    expect(checked).toHaveLength(6)
    expect(wrapper.find('[data-testid="work-calendar-save"]').exists()).toBe(false)
    expect(wrapper.get('textarea').attributes('readonly')).toBeDefined()
    expect(wrapper.get('input[aria-label="work_calendar_holiday_sheet_url"]').attributes('readonly')).toBeDefined()
    expect(wrapper.text()).toContain('work_calendar_read_only')
    expect(api.put).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it('blocks saving until loading succeeds and shows server validation text', async () => {
    api.get.mockRejectedValueOnce(new Error('offline'))
    const wrapper = mountCalendar()
    await flushPromises()

    expect(wrapper.find('[data-testid="work-calendar-save"]').exists()).toBe(false)
    await (wrapper.vm as any).save()
    expect(api.put).not.toHaveBeenCalled()
    expect(wrapper.find('[data-testid="work-calendar-retry"]').exists()).toBe(true)

    api.get.mockResolvedValueOnce({ data: { weekly_days_off: [0], holiday_dates: [] } })
    await wrapper.get('[data-testid="work-calendar-retry"]').trigger('click')
    await flushPromises()
    api.put.mockRejectedValueOnce({ response: { data: { error: 'Ngày nghỉ không hợp lệ: 31/02/2027' } } })
    await wrapper.get('[data-testid="work-calendar-save"]').trigger('click')
    await flushPromises()

    expect(wrapper.text()).toContain('Ngày nghỉ không hợp lệ: 31/02/2027')
    wrapper.unmount()
  })
})
