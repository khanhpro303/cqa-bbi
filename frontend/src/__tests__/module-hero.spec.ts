// @vitest-environment happy-dom
import { mount } from '@vue/test-utils'
import { Mesh, Object3D } from 'three'
import { afterEach, describe, expect, it, vi } from 'vitest'
import ModuleHero from '../components/module-hero/ModuleHero.vue'
import { Toybox } from '../components/module-hero/kit'
import { palettes, type SceneName } from '../components/module-hero/palettes'
import { scenes } from '../components/module-hero/scenes'

const names = Object.keys(palettes) as SceneName[]

afterEach(() => { vi.useRealTimers() })

describe('ModuleHero', () => {
  it('shows the title, description and actions without waiting for 3D', () => {
    const wrapper = mount(ModuleHero, {
      props: { scene: 'crm', title: 'CRM Khách hàng', description: 'Mô tả' },
      slots: { beside: '<b>12</b>', actions: '<button>Thêm</button>' },
    })
    expect(wrapper.findAll('h1').map(h => h.text())).toEqual(['CRM Khách hàng'])
    expect(wrapper.get('.module-hero__text').text()).toBe('Mô tả')
    expect(wrapper.get('.module-hero__title b').text()).toBe('12')
    expect(wrapper.get('.module-hero__actions button').text()).toBe('Thêm')
    // The picture says nothing a screen reader needs.
    expect(wrapper.get('.module-hero__stage').attributes('aria-hidden')).toBe('true')
  })

  it('does not load the 3D part where the browser cannot draw it', async () => {
    vi.useFakeTimers()
    const wrapper = mount(ModuleHero, { props: { scene: 'crm', title: 'CRM' } })
    await vi.advanceTimersByTimeAsync(2000)
    expect(wrapper.find('.module-hero__stage').element.children).toHaveLength(0)
    expect(wrapper.find('.module-hero__text').exists()).toBe(false)
  })
})

describe.each(names)('scene %s', name => {
  it('has someone in it and keeps every part in a drawable place', () => {
    const box = new Toybox()
    const move = scenes[name](box)
    expect(box.actors.length).toBeGreaterThan(0)
    for (const t of [0, 0.4, 3.3, 47.9, 5000]) {
      move(t, 0.016)
      for (const actor of box.actors) actor.tick(t, 0.016)
      box.setNight(t % 1)
      const broken: string[] = []
      box.root.traverse((part: Object3D) => {
        part.updateMatrix()
        if (!part.matrix.elements.every(Number.isFinite)) broken.push(part.type)
      })
      expect(broken).toEqual([])
    }
    const geometries = new Set<unknown>()
    box.root.traverse(part => { if (part instanceof Mesh) { part.geometry.addEventListener('dispose', () => geometries.delete(part.geometry)); geometries.add(part.geometry) } })
    box.dispose()
    expect(geometries.size).toBe(0)
  })
})
