// @vitest-environment happy-dom
import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createVuetify } from 'vuetify'
import AuthLayout from '../layouts/AuthLayout.vue'
import { savedColorMode } from '../composables/useColorMode'
import { Toybox } from '../components/module-hero/kit'

const ready = vi.hoisted(() => ({ value: false }))
vi.mock('../components/module-hero/lazyScene', () => ({
  ModuleScene: { name: 'ModuleScene', props: ['name', 'shy'], template: '<i class="scene" />' },
  useSceneReady: () => ready.value,
}))

function mountLayout() {
  return mount(AuthLayout, {
    attachTo: document.body,
    slots: { default: '<input class="email" autocomplete="username"><input class="secret" autocomplete="current-password">' },
    global: {
      plugins: [createVuetify({ theme: { defaultTheme: savedColorMode() } })],
      mocks: { $t: (key: string) => key },
      stubs: { LanguageSwitcher: true, VCard: { template: '<section><slot /></section>' }, VBtn: { template: '<button><slot /></button>' } },
    },
  })
}

beforeEach(() => { localStorage.clear(); ready.value = false })

describe('AuthLayout', () => {
  it('shows the form without waiting for 3D and keeps the picture from screen readers', () => {
    const view = mountLayout()
    expect(view.find('main input.email').exists()).toBe(true)
    expect(view.get('.auth-stage').attributes('aria-hidden')).toBe('true')
    expect(view.find('.scene').exists()).toBe(false)
    view.unmount()
  })

  it('has the team look away only while a password field has the focus', async () => {
    ready.value = true
    const view = mountLayout()
    const scene = () => view.getComponent({ name: 'ModuleScene' }).props('shy')
    expect(scene()).toBe(false)
    await view.get('.email').trigger('focusin')
    expect(scene()).toBe(false)
    await view.get('.secret').trigger('focusin')
    expect(scene()).toBe(true)
    // The eye button shows the password as text: it is still a password.
    view.get<HTMLInputElement>('.secret').element.type = 'text'
    await view.get('.secret').trigger('focusin')
    expect(scene()).toBe(true)
    await view.get('.secret').trigger('focusout')
    expect(scene()).toBe(false)
    view.unmount()
  })

  it('remembers dark colors for the next visit', async () => {
    const view = mountLayout()
    const button = view.get('header button')
    expect(button.attributes('aria-label')).toBe('use_dark_colors')
    await button.trigger('click')
    await flushPromises()
    expect(button.attributes('aria-label')).toBe('use_light_colors')
    view.unmount()
    const again = mountLayout()
    expect(again.get('header button').attributes('aria-label')).toBe('use_light_colors')
    await again.get('header button').trigger('click')
    expect(savedColorMode()).toBe('light')
    again.unmount()
  })
})

it('keeps the eyes of a figure shut for as long as it is told', () => {
  const box = new Toybox()
  const cat = box.critter('#f2a65a', 'cat')
  const eyes = () => { const sizes: number[] = []; cat.head.traverse(part => { if (part.type === 'Group' && part.scale.y !== 1) sizes.push(part.scale.y) }); return sizes }
  cat.shut = 1
  cat.tick(0.5, 0.016)
  expect(eyes()).toHaveLength(2)
  expect(Math.max(...eyes())).toBeLessThan(0.2)
  cat.shut = 0
  cat.tick(0.5, 0.016)
  expect(eyes()).toHaveLength(0)
  box.dispose()
})
