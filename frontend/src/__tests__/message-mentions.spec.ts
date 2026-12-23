// @vitest-environment happy-dom
import { describe, expect, it } from 'vitest'
import { mount } from '@vue/test-utils'
import MessageText from '../components/channels/MessageText.vue'
import { mentionLabel, splitMentions } from '../utils/mentions'

const chau = { tag: '@Bbi - Châu', name: 'Sales Admin 2', avatar_url: 'https://img.example/chau.jpg' }

describe('tagged people in a message', () => {
  it('cuts the text at each tag in reading order and skips a tag it does not have', () => {
    const parts = splitMentions('@Mia @Mia\nxong', [{ tag: '@Mia', name: 'A' }, { tag: '@Gone' }, { tag: '@Mia', name: 'B' }])
    expect(parts.map(part => part.mention?.name ?? part.text)).toEqual(['A', ' ', 'B', '\nxong'])
    expect(splitMentions('chào')).toEqual([{ text: 'chào' }])
  })

  it('puts the linked name first and does not repeat an equal one', () => {
    expect(mentionLabel(chau)).toBe('Sales Admin 2 (Bbi - Châu)')
    expect(mentionLabel({ tag: '@Mia', name: 'Mia' })).toBe('Mia')
    expect(mentionLabel({ tag: '@Mia' })).toBe('Mia')
  })

  it('shows a badge with the photo and keeps the other words as written', () => {
    const wrapper = mount(MessageText, { props: { text: 'S056  @Bbi - Châu\n<b>xem</b>', mentions: [chau] } })
    expect(wrapper.element.textContent).toBe('S056  Sales Admin 2 (Bbi - Châu)\n<b>xem</b>')
    expect(wrapper.get('.mention-badge img').attributes('src')).toBe(chau.avatar_url)
    expect(wrapper.get('.mention-badge').attributes('title')).toBe('@Bbi - Châu')
  })
})
