// @vitest-environment happy-dom
import { describe, expect, it } from 'vitest'
import { baseCompile } from '@intlify/message-compiler'
import en from '../i18n/en'
import vi from '../i18n/vi'
import router from '../router'
import type { TenantPermissions } from '../stores/auth'
import { PERMISSION_PRESETS, completePermissions } from '../utils/memberPermissions'
import { CHAT_STEPS, GUIDE_ASSISTANT, GUIDE_CHAPTERS, GUIDE_END, GUIDE_START, MAIN_CHAPTERS, guideAccess, planGuide } from '../components/guide/chapters'

const sources = Object.values(import.meta.glob<string>('../{views,layouts,components}/**/*.vue', { query: '?raw', import: 'default', eager: true }))
const anchors = new Set(sources.flatMap(source => [...source.matchAll(/data-guide="([^"]+)"/g)].flatMap(([, names]) => names!.split(' '))))
const everyStep = [...CHAT_STEPS, GUIDE_START, ...GUIDE_CHAPTERS.flatMap(chapter => chapter.steps), GUIDE_ASSISTANT, GUIDE_END]
const everyPage = GUIDE_CHAPTERS.map(chapter => chapter.page)

describe('every guide chapter is complete', () => {
  it.each(everyStep.map(step => [step.key, step] as const))('%s has its texts and lights up something real', (key, step) => {
    for (const messages of [vi, en] as unknown as Record<string, string>[]) {
      for (const part of ['title', 'text']) expect(messages[`guide_${key}_${part}`], `guide_${key}_${part}`).toBeTruthy()
      expect(() => baseCompile(messages[`guide_${key}_text`]!, { onError: (error) => { throw error } })).not.toThrow()
    }
    for (const name of [step.target, step.fallback ?? 'page']) expect([...anchors], `data-guide="${name}"`).toContain(name)
  })

  it.each(everyPage)('%s is a page of the app with a description', (page) => {
    expect(router.resolve(`/company/${page}`).name).not.toBe('not-found')
    for (const messages of [vi, en] as unknown as Record<string, string>[]) expect(messages[`guide_about_${page.replaceAll('-', '_')}`]).toBeTruthy()
  })

  it('names each page once', () => expect(new Set(everyPage).size).toBe(everyPage.length))
})

const preset = (key: string) => PERMISSION_PRESETS.find(item => item.key === key)!.permissions
function planFor(role: string, permissions: Record<string, string> = {}, pages = everyPage) {
  const tenant = { role, permissions: completePermissions(permissions) } as TenantPermissions
  const { main, more } = planGuide(pages, guideAccess(tenant))
  return { main: main.map(chapter => chapter.page), more: more.map(chapter => chapter.page), steps: [...main, ...more].flatMap(chapter => chapter.steps.map(step => step.key)) }
}

describe('the guide follows the permissions of the person', () => {
  it('starts an owner with setting the company up', () => {
    expect(planFor('owner').main).toEqual(['channels', 'settings', 'ai-agents', 'knowledge', 'users'])
  })

  it.each([
    ['sales_cs_head', 'chat-memory'],
    ['cs_staff', 'chat-memory'],
    ['sales_staff', 'messages'],
  ])('starts %s with %s', (key, first) => expect(planFor('member', preset(key)).main[0]).toBe(first))

  it('never leaves the side menu of the person', () => {
    const pages = ['chat-memory', 'agent-memory', 'recommendations']
    const { main, more } = planFor('member', {}, pages)
    expect([...main, ...more]).toEqual(['chat-memory', 'agent-memory'])
  })

  it('does not tell people to do what they may only read', () => {
    const { steps } = planFor('member', preset('sales_staff'))
    for (const step of ['quality_resolve', 'dropship_create', 'channels_connect', 'users_create', 'work_assign', 'settings_ai']) expect(steps).not.toContain(step)
    expect(steps).toContain('quality_view')
  })

  it('shows booking to a warehouse head, and not to whoever only edits orders', () => {
    expect(planFor('member', preset('warehouse_head'), ['dropship']).steps).toEqual(['dropship_track', 'dropship_create'])
    expect(planFor('member', { orders: 'rw' }, ['dropship']).steps).not.toContain('dropship_create')
  })

  it('leaves out tabs the person cannot open', () => {
    expect(planFor('member', { orders: 'r' }, ['crm', 'chat-memory']).steps).toEqual(['work_mine', 'crm_orders'])
  })

  it('keeps the tour short and offers the rest on the side', () => {
    const { main, more } = planFor('owner')
    expect(main).toHaveLength(MAIN_CHAPTERS)
    expect([...main, ...more].sort()).toEqual([...everyPage].sort())
  })
})
