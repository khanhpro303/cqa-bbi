// @vitest-environment happy-dom
import { existsSync } from 'node:fs'
import { mount } from '@vue/test-utils'
import { describe, expect, it } from 'vitest'
import ProviderText from '../components/ProviderText.vue'
import { providerParts } from '../utils/providerLogo'

describe('a sentence that names outside systems', () => {
  it.each([
    'Bấm nút này để nối Fanpage, Zalo OA, Zalo cá nhân, Instagram hoặc Shopee.',
    'Zalo',
    'Mỗi trạng thái là một cột.',
    '',
  ])('reads the same as before: %s', (text) => {
    expect(providerParts(text).map(part => part.text).join('')).toBe(text)
    const line = mount({ components: { ProviderText }, data: () => ({ text }), template: '<p><ProviderText :text="text" /></p>' })
    expect(line.element.textContent).toBe(text)
  })

  it('puts one logo with the first mention of each, in the order of the text', () => {
    const logos = providerParts('Nối Fanpage, Zalo OA, Zalo cá nhân hoặc Shopee').flatMap(part => part.logo ? [[part.text, part.logo]] : [])
    expect(logos).toEqual([
      ['Fanpage', '/assets/brand/messenger-logo.svg'],
      ['Zalo', '/assets/brand/zalo-logo.svg'],
      ['Shopee', '/assets/brand/shopee-logo.svg'],
    ])
  })

  it('shows files the app has', () => {
    const logos = providerParts('SePay Google Drive Telegram Zalo Messenger Instagram Shopee Pancake Claude ChatGPT').flatMap(({ logo }) => logo ?? [])
    expect(logos).toHaveLength(10)
    for (const logo of logos) {
      expect(existsSync(`public${logo}`), logo).toBe(true)
    }
  })
})
