// @vitest-environment happy-dom
import { describe, expect, it } from 'vitest'
import { createServer } from 'vite'
import { defineComponent, h } from 'vue'
import { mount } from '@vue/test-utils'

describe('Vuetify VBtnToggle / VBtnGroup defaults', () => {
  it('omits rounded-lg from buttons inside VBtnToggle while keeping rounded-lg on standalone VBtn and the toggle group', async () => {
    const server = await createServer({
      server: { middlewareMode: true },
      appType: 'custom',
      optimizeDeps: { noDiscovery: true },
    })
    try {
      const [{ default: vuetify }, { VBtn }, { VBtnGroup }, { VBtnToggle }] = await Promise.all([
        server.ssrLoadModule('/src/plugins/vuetify.ts'),
        server.ssrLoadModule('vuetify/components/VBtn'),
        server.ssrLoadModule('vuetify/components/VBtnGroup'),
        server.ssrLoadModule('vuetify/components/VBtnToggle'),
      ])

      const Harness = defineComponent({
        setup: () => () => h('div', [
          h(VBtn, { class: 'standalone-btn' }, () => 'Standalone'),
          h(VBtnToggle, { modelValue: 'a', mandatory: true, density: 'compact', variant: 'outlined', color: 'primary', divided: true }, () => [
            h(VBtn, { value: 'a', size: 'small' }, () => 'Cần nhắc'),
            h(VBtn, { value: 'b', size: 'small' }, () => 'Chu kỳ'),
            h(VBtn, { value: 'c', size: 'small' }, () => 'Khẩu vị'),
          ]),
          h(VBtnGroup, { variant: 'outlined' }, () => [
            h(VBtn, null, () => 'One'),
            h(VBtn, null, () => 'Two'),
          ]),
          h(VBtnToggle, { modelValue: 'x', mandatory: true, variant: 'text' }, () => [
            h(VBtn, { value: 'x', rounded: 'md' }, () => 'Explicit'),
          ]),
        ]),
      })

      const wrapper = mount(Harness, { global: { plugins: [vuetify] } })
      const standalone = wrapper.get('.standalone-btn')
      expect(standalone.classes()).toContain('rounded-lg')

      const groups = wrapper.findAll('.v-btn-group')
      const toggleGroup = groups[0]!
      expect(toggleGroup.classes()).toContain('rounded-lg')
      for (const btn of toggleGroup.findAll('.v-btn')) {
        expect(btn.classes()).not.toContain('rounded-lg')
        expect(btn.classes()).not.toContain('rounded-0')
      }

      const plainGroup = groups[1]!
      expect(plainGroup.classes()).toContain('rounded-lg')
      for (const btn of plainGroup.findAll('.v-btn')) {
        expect(btn.classes()).not.toContain('rounded-lg')
        expect(btn.classes()).not.toContain('rounded-0')
      }

      expect(groups[2]!.get('.v-btn').classes()).toContain('rounded-md')

      wrapper.unmount()
    } finally {
      await server.close()
    }
  })
})
