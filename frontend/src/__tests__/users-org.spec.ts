// @vitest-environment happy-dom
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, shallowMount } from '@vue/test-utils'
import { nextTick, reactive } from 'vue'
import OrgCanvas from '../components/users/org/OrgCanvas.vue'
import StaffOrg from '../components/users/org/StaffOrg.vue'
import PermissionEditor from '../components/users/PermissionEditor.vue'
import { assignable, departmentForest, departmentId, departmentNames, joinPeople, layout, linkPath, personForest, reportForest, teamOf, walk, type OrgForest } from '../components/users/org/chart'
import { completePermissions, presetPermissions } from '../utils/memberPermissions'

const mocks = vi.hoisted(() => ({ get: vi.fn(), put: vi.fn() }))
vi.mock('../api', () => ({ default: mocks }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string, values?: object) => (values ? `${key} ${JSON.stringify(values)}` : key) }) }))

const user = (id: string, role = 'member') => ({ user_id: id, name: id.toUpperCase(), email: `${id}@bbi.vn`, role, permissions: '' })
const row = (id: string, manager = '', department = '', assignees: string[] = []) => ({ user_id: id, job_title: '', department, manager_user_id: manager, assignee_user_ids: assignees })
const users = [user('boss', 'owner'), user('lead'), user('mia'), user('chau'), user('kho'), user('new')]
const staff = [row('boss'), row('lead', 'boss', 'Sales', ['mia', 'kho', 'gone']), row('mia', 'lead', 'Sales'), row('chau', 'lead', 'CSKH'), row('kho', 'boss', 'Kho'), row('new')]
const people = joinPeople(users, staff)
const ids = (forest: OrgForest) => { const all: string[] = []; walk(forest.roots, node => { if (node.kind === 'person') all.push(node.id) }); return [...all, ...forest.loose] }

describe('the chart of people', () => {
  it('reads who may assign work to whom the way the server decides it', () => {
    const by = (id: string) => assignable(people.find(person => person.user_id === id)!, people)
    expect(by('lead')).toEqual({ everyone: false, reports: ['mia', 'chau'], extra: ['kho'] })
    expect(by('boss').everyone).toBe(true)
    expect(by('new')).toEqual({ everyone: false, reports: [], extra: [] })
    expect(teamOf('lead', people)).toEqual(new Set(['lead', 'mia', 'chau']))
  })

  it('puts everyone in exactly one place, in both views', () => {
    const names = departmentNames(people, ['Sales', 'Nhân sự'])
    expect(names).toEqual(['Sales', 'Nhân sự', 'CSKH', 'Kho'])
    expect(reportForest(people).loose).toEqual(['new'])
    const departments = departmentForest(people, names, 'BBI')
    expect(departments.loose).toEqual(['boss', 'new'])
    expect(departments.roots[0]!.children.map(node => node.id)).toEqual(names.map(departmentId))
    for (const forest of [reportForest(people), departments]) expect(ids(forest).sort()).toEqual(users.map(u => u.user_id).sort())
  })

  it('loses nobody when stored managers form a circle', () => {
    const circle = joinPeople([user('a'), user('b'), user('c')], [row('a', 'b'), row('b', 'a'), row('c')])
    expect(ids(reportForest(circle)).sort()).toEqual(['a', 'b', 'c'])
    expect(ids(personForest('a', circle, { manager: 'm', assignee: 'x' }))).toContain('a')
  })

  it('keeps a manager above who was also given work from below', () => {
    const both = joinPeople([user('a'), user('b')], [row('a', 'b', '', ['b']), row('b')])
    const { roots } = personForest('a', both, { manager: 'm', assignee: 'x' })
    expect(roots[0]!.id).toBe('b')
    expect(ids({ roots, loose: [] })).toEqual(['b', 'a'])
  })

  it('never lays a card over another', () => {
    const crowd = Array.from({ length: 60 }, (_, i) => user(`u${String(i).padStart(2, '0')}`))
    const rows = crowd.map((u, i) => row(u.user_id, i && i < 50 ? crowd[Math.floor((i - 1) / (i < 12 ? 3 : 7))]!.user_id : '', i % 5 ? `D${i % 9}` : ''))
    const all = joinPeople(crowd, rows)
    for (const forest of [reportForest(all), departmentForest(all, departmentNames(all, []), 'BBI')]) {
      for (const compact of [false, true]) {
        const plan = layout(forest, { width: 1000, compact })
        const spots = [...plan.spots.values()]
        expect(ids(forest).every(id => plan.spots.has(id))).toBe(true)
        spots.forEach((a, i) => {
          expect(a.x >= 0 && a.x + a.w <= plan.width + 0.5 && a.y >= 0 && a.y + a.h <= plan.height + 0.5).toBe(true)
          for (const b of spots.slice(i + 1)) expect(a.x + a.w <= b.x || b.x + b.w <= a.x || a.y + a.h <= b.y || b.y + b.h <= a.y).toBe(true)
        })
        for (const link of plan.links) expect(linkPath(link.shape, plan.spots.get(link.from)!, plan.spots.get(link.to)!)).not.toMatch(/NaN|undefined/)
      }
    }
  })
})

describe('moving people on the chart', () => {
  const open = async (mode: 'reports' | 'departments', departments: string[] = []) => {
    mocks.get.mockResolvedValue({ data: { staff, departments } })
    const wrapper = shallowMount(StaffOrg, { props: { tenantId: 't1', users, mode, canGrant: () => true }, global: { mocks: { $t: (key: string) => key }, renderStubDefaultSlot: true } })
    await flushPromises()
    const canvas = wrapper.getComponent(OrgCanvas)
    return { wrapper, canvas, meaning: canvas.props('meaning') as (id: string, on: string) => string }
  }
  beforeEach(() => { mocks.get.mockReset(); mocks.put.mockReset().mockResolvedValue({ data: {} }) })

  it('offers no place that would do nothing or make a circle', async () => {
    const { meaning } = await open('reports')
    expect(meaning('mia', 'kho')).toContain('uo_drop_manager')
    expect(meaning('mia', 'lead')).toBe('')
    expect(meaning('lead', 'mia')).toBe('')
    expect(meaning('lead', 'lead')).toBe('')
    expect(meaning('new', '')).toBe('')
    expect(meaning('mia', '')).toContain('uo_drop_no_manager')
  })

  it('takes a department only from the list of the company when there is one', async () => {
    const { meaning } = await open('departments', ['Sales', 'CSKH'])
    expect(meaning('chau', departmentId('Sales'))).toContain('Sales')
    expect(meaning('chau', 'mia')).toContain('Sales')
    expect(meaning('chau', departmentId('Kho'))).toBe('')
    expect(meaning('mia', departmentId('Sales'))).toBe('')
  })

  it('saves only when asked, on top of what is stored by then', async () => {
    const { wrapper, canvas } = await open('reports')
    canvas.vm.$emit('drop', 'mia', 'kho')
    await nextTick()
    expect(mocks.put).not.toHaveBeenCalled()
    expect(canvas.props('draft')).toBe('mia')
    expect(canvas.props('movable')).toBe(false)

    const meanwhile = { ...row('mia', 'lead', 'CSKH', ['chau']), job_title: 'Trưởng ca' }
    mocks.get.mockResolvedValue({ data: { staff: staff.map(saved => (saved.user_id === 'mia' ? meanwhile : saved)), departments: [] } })
    await wrapper.get('[data-testid="staff-org-save"]').trigger('click')
    await flushPromises()
    expect(mocks.put).toHaveBeenCalledExactlyOnceWith('/tenants/t1/managed-internal-work/staff/mia', { job_title: 'Trưởng ca', department: 'CSKH', manager_user_id: 'kho', assignee_user_ids: ['chau'] })
    expect(wrapper.emitted('saved')).toHaveLength(1)
  })

  it('keeps the saved move when reading everything again fails', async () => {
    const { wrapper, canvas } = await open('reports')
    canvas.vm.$emit('drop', 'mia', 'kho')
    await nextTick()
    mocks.get.mockResolvedValueOnce({ data: { staff } }).mockRejectedValueOnce(new Error('500'))
    await wrapper.get('[data-testid="staff-org-save"]').trigger('click')
    await flushPromises()
    expect((canvas.props('people') as typeof people).find(person => person.user_id === 'mia')!.manager_user_id).toBe('kho')
  })

  it('lets go of a move when the person has left the workspace', async () => {
    const { wrapper, canvas } = await open('reports')
    canvas.vm.$emit('drop', 'mia', 'kho')
    await nextTick()
    await wrapper.setProps({ users: users.filter(u => u.user_id !== 'mia') })
    expect(canvas.props('movable')).toBe(true)
  })

  it('undoes a move, and keeps it when saving fails', async () => {
    const { wrapper, canvas } = await open('reports')
    canvas.vm.$emit('drop', 'mia', 'kho')
    await nextTick()
    mocks.put.mockRejectedValueOnce(new Error('400'))
    await wrapper.get('[data-testid="staff-org-save"]').trigger('click')
    await flushPromises()
    expect(wrapper.find('[data-testid="staff-org-error"]').exists()).toBe(true)
    expect(canvas.props('draft')).toBe('mia')
    await wrapper.get('[data-testid="staff-org-undo"]').trigger('click')
    expect(canvas.props('draft')).toBeFalsy()
    expect(canvas.props('forest')).toEqual(reportForest(people))
  })
})

describe('permission editor', () => {
  const open = (role: string, owner: boolean, permissions: Record<string, string>) => {
    const model = reactive({ ...permissions })
    return { model, wrapper: mount(PermissionEditor, { props: { role, owner, modelValue: model }, global: { mocks: { $t: (key: string) => key }, stubs: { VIcon: true } } }) }
  }

  it('gives, lowers and takes away a feature', async () => {
    const { model, wrapper } = open('member', false, { messages: 'r' })
    const [none, view, edit] = wrapper.get('[data-testid="permission-messages"]').findAll('input')
    expect((view!.element as HTMLInputElement).checked).toBe(true)
    await edit!.setValue(true)
    expect(model.messages).toBe('rw')
    await view!.setValue(true)
    expect(model.messages).toBe('r')
    await none!.setValue(true)
    expect(model.messages).toBe('')
  })

  it('fills in a preset without touching what only the owner grants', async () => {
    const { model, wrapper } = open('member', true, completePermissions({ personal_assistants: 'rw', settings: 'r' }))
    await wrapper.findAll('.perm-presets button')[1]!.trigger('click')
    expect(model).toMatchObject({ ...presetPermissions('cs_staff'), personal_assistants: 'rw' })
    expect(wrapper.findAll('.perm-presets button')[1]!.attributes('aria-pressed')).toBe('true')
  })

  it('shows each editor only what they may grant', () => {
    expect(open('member', false, {}).wrapper.find('[data-testid="permission-ai_engines"]').exists()).toBe(false)
    const admin = open('admin', true, {}).wrapper
    expect(admin.findAll('.perm-row')).toHaveLength(5)
    expect(admin.find('.perm-presets').exists()).toBe(false)
  })
})
