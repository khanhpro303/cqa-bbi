// @vitest-environment happy-dom
import { afterEach, describe, expect, it, vi } from 'vitest'
import { defineComponent, h, ref } from 'vue'
import { mount } from '@vue/test-utils'
import ChatThread from '../components/messages/ChatThread.vue'
import ClassPanel from '../components/messages/ClassPanel.vue'
import QcPanel from '../components/messages/QcPanel.vue'
import QcSnapshotCard from '../components/messages/QcSnapshotCard.vue'
import { messageFiles, messageFileUrl } from '../components/messages/messageFiles'
import { clockTime, dayOf, exactTime, shortTimeAgo } from '../components/messages/messageTime'
import { buildQcTimeline } from '../utils/qc-evaluation'
import type { Message } from '../stores/conversations'

vi.mock('../api', () => ({ default: { get: vi.fn() } }))
vi.mock('vue-i18n', () => ({
  useI18n: () => ({ t: (key: string, values?: Record<string, unknown>) => values ? `${key} ${Object.values(values).join(' ')}` : key, locale: ref('vi') }),
}))

const Box = defineComponent({ setup: (_, { slots, attrs }) => () => h('div', attrs, slots.default?.()) })
const Button = defineComponent({ setup: (_, { slots, attrs }) => () => h('button', attrs, slots.default?.()) })
const Hidden = defineComponent({ setup: () => () => null })
const Dialog = defineComponent({ props: { modelValue: Boolean }, setup: (props, { slots }) => () => props.modelValue ? h('div', { class: 'dialog' }, slots.default?.()) : null })
const global = {
  mocks: { $t: (key: string) => key },
  stubs: { VIcon: Hidden, VChip: Box, VBtn: Button, VMenu: Hidden, VDialog: Dialog, VProgressCircular: Box, EvidenceTranscript: Box, AIProviderIcon: Hidden, AIModelIcon: Hidden },
}

let count = 0
function message(values: Partial<Message> = {}): Message {
  count += 1
  return {
    id: `m${count}`, sender_type: 'customer', sender_name: 'Khách Hàng', content: 'Xin chào',
    content_type: 'text', attachments: '[]', sent_at: '2026-11-27T08:00:00+07:00', ...values,
  }
}
function thread(messages: Message[], props: Partial<InstanceType<typeof ChatThread>['$props']> = {}) {
  return mount(ChatThread, { props: { messages, platform: 'messenger', loading: false, images: {}, workIds: new Set<string>(), ...props }, global })
}

afterEach(() => { vi.restoreAllMocks() })

describe('a conversation in the look of its app', () => {
  it('stands the avatar where the app does: last of a burst in Messenger, first in Zalo', () => {
    const burst = [message(), message(), message()]
    const faces = (platform: 'messenger' | 'zalo') => {
      const wrapper = thread(burst, { platform })
      const shown = wrapper.findAll('.message-row').map(row => row.find('.profile-avatar').exists())
      wrapper.unmount()
      return shown
    }
    expect(faces('messenger')).toEqual([false, false, true])
    expect(faces('zalo')).toEqual([true, false, false])
  })

  it('leaves the place under the messages to the page, which knows how to answer', () => {
    const wrapper = mount(ChatThread, {
      props: { messages: [message()], platform: 'zalo', loading: false, images: {}, workIds: new Set<string>() },
      slots: { foot: '<form class="answer" />' }, global,
    })
    expect(wrapper.find('.messages-thread .answer').exists()).toBe(false)
    expect(wrapper.find('.answer').exists()).toBe(true)
    wrapper.unmount()
  })

  it('writes the day, and the hour again after a long pause', () => {
    const wrapper = thread([
      message(),
      message({ sent_at: '2026-11-27T08:20:00+07:00' }),
      message({ sent_at: '2026-11-27T09:45:00+07:00' }),
    ])
    const dividers = wrapper.findAll('.messages-thread-date').map(divider => divider.text())
    expect(dividers).toHaveLength(2)
    expect(dividers[0]).toContain('2026')
    expect(dividers[1]).toMatch(/^\d{2}:45$/)
    wrapper.unmount()
  })

  it('keeps every part of a reminder, an outside link and a picture', async () => {
    const picture = 'https://photo-stal-1.zdn.vn/jpg/a.jpg'
    const wrapper = thread([
      message({ id: 'reminder', content: JSON.stringify({ title: 'Nhắc hẹn giao hàng', action: 'msginfo.actionlist' }) }),
      message({ id: 'due', content_type: 'contact_card', content: JSON.stringify({ title: '⏰ Họp sale', description: 'Thứ Sáu, 1 tháng 1 lúc 16:20', action: 'show.profile', type: '8', params: '{"actions":[{"actionId":"action.open.reminder"}]}' }) }),
      message({ id: 'link', content: JSON.stringify({ action: 'recommened.link', title: 'Bảng giá', description: 'Mũ 2027', href: 'https://example.com/gia', params: { src: 'example.com' } }) }),
      message({ id: 'picture', content: JSON.stringify({ title: 'Mẫu mới', href: picture }) }),
    ], { platform: 'zalo' })
    const card = (id: string) => wrapper.get(`[data-message-id="${id}"]`)
    expect(card('reminder').text()).toContain('Nhắc hẹn giao hàng')
    expect(card('due').get('.message-card__title').text()).toBe('⏰ Họp sale')
    expect(card('due').get('.message-card__text').text()).toBe('Thứ Sáu, 1 tháng 1 lúc 16:20')
    for (const part of ['msg_external_link', 'Bảng giá', 'Mũ 2027', 'msg_link_source example.com']) expect(card('link').text()).toContain(part)
    expect(card('link').get('a').attributes('href')).toBe('https://example.com/gia')
    expect(card('picture').text()).toContain('Mẫu mới')
    expect(card('picture').get('a').attributes()).toMatchObject({ href: picture, target: '_blank' })

    await card('picture').get('button').trigger('click')
    expect(wrapper.get('.dialog img').attributes('src')).toBe(picture)
    await card('picture').get('img').trigger('error')
    expect(card('picture').find('img').exists()).toBe(false)
    expect(card('picture').find('a').exists()).toBe(true)
    wrapper.unmount()
  })

  it('shows pictures without a bubble, and the name of one that cannot be loaded', async () => {
    const files = [{ type: 'image', url: 'https://example.com/1.jpg' }, { type: 'photo', url: 'https://example.com/2.jpg', name: 'phieu.jpg' }]
    const wrapper = thread([message({ content: '', content_type: 'attachment', attachments: JSON.stringify(files) })], {
      images: { 'https://example.com/1.jpg': 'https://example.com/1.jpg', 'https://example.com/2.jpg': 'https://example.com/2.jpg' },
    })
    const row = wrapper.get('.message-row')
    expect(row.classes()).toContain('message-row--bare')
    expect(row.find('.is-album').exists()).toBe(true)
    await row.findAll('img')[1]!.trigger('error')
    expect(row.findAll('img')).toHaveLength(1)
    expect(row.text()).toContain('phieu.jpg')
    wrapper.unmount()
  })

  it('names a sticker or a file that came without anything to show', () => {
    const wrapper = thread([
      message({ content: '', content_type: 'sticker' }),
      message({ content: '', content_type: 'attachment', attachments: 'null' }),
    ])
    expect(wrapper.findAll('.message-note').map(note => note.text())).toEqual(['msg_sticker_note', 'msg_file_note'])
    wrapper.unmount()
  })

  it('offers the way back to the newest message only when it is a screen away', async () => {
    const wrapper = thread([message()])
    const scroller = wrapper.get<HTMLElement>('.messages-thread')
    let scrollTop = 900
    Object.defineProperties(scroller.element, {
      clientHeight: { value: 100 }, scrollHeight: { value: 1000 }, scrollTop: { get: () => scrollTop, set: (value: number) => { scrollTop = value } },
    })
    await scroller.trigger('scroll')
    expect(wrapper.find('.jump-to-latest').exists()).toBe(false)
    scrollTop = 200
    await scroller.trigger('scroll')
    const scrollTo = vi.spyOn(scroller.element, 'scrollTo').mockImplementation(() => {})
    await wrapper.get('.jump-to-latest').trigger('click')
    expect(scrollTo).toHaveBeenCalledWith(expect.objectContaining({ top: 1000 }))
    wrapper.unmount()
  })
})

describe('the parts beside the messages', () => {
  it('shows a quality check with its score, its change and what was found', async () => {
    const group = (id: string, score: number, day: string) => ({
      job_run_id: id, job_name: 'QC CSKH', job_type: 'qc_analysis', evaluated_at: `2026-11-${day}T08:00:00+07:00`,
      results: [
        { result_type: 'conversation_evaluation', severity: 'FAIL', evidence: 'Trả lời chậm', detail: { score, source_message_count: 12 } },
        { result_type: 'qc_violation', severity: 'NGHIEM_TRONG', rule_name: 'Chào khách', evidence: 'Khách: alo', detail: '{"explanation":"Không chào lại","suggestion":"Chào khách trước"}' },
      ],
    })
    const [latest] = buildQcTimeline([group('a', 60, '20'), group('b', 72, '21')])
    const wrapper = mount(QcSnapshotCard, {
      props: { snapshot: latest!, latest: true, channel: { id: '', type: 'zalo_oa', name: 'OA', avatarUrl: '' }, formatTime: (value: string) => value },
      global,
    })
    for (const part of ['QC CSKH', '72', 'msg_qc_delta +12', 'filter_fail', 'Trả lời chậm', '12 msg_messages_count']) expect(wrapper.text()).toContain(part)
    expect(wrapper.text()).not.toContain('Chào khách')
    await wrapper.get('button').trigger('click')
    expect(wrapper.text()).toContain('msg_qc_severe')
    for (const part of ['Chào khách', 'Không chào lại', 'Chào khách trước']) expect(wrapper.text()).toContain(part)
    // Folded from its end, it goes back to the button that opened it.
    await wrapper.findAll('button').at(-1)!.trigger('click')
    expect(wrapper.text()).not.toContain('Không chào lại')
    wrapper.unmount()
  })

  it('puts the quality checks on a line of time, by day, the older ones short', async () => {
    const at = (days: number, hour: number) => { const time = new Date(); time.setDate(time.getDate() - days); time.setHours(hour, 5, 0, 0); return time.toISOString() }
    const group = (id: string, evaluated_at: string, severity = 'FAIL', score = 60) => ({
      job_run_id: id, job_name: 'QC CSKH', job_type: 'qc_analysis', evaluated_at,
      results: [{ result_type: 'conversation_evaluation', severity, evidence: `Nhận xét ${id}`, detail: { score, source_message_count: 12 } }],
    })
    const timeline = buildQcTimeline([group('c', at(9, 9), 'SKIP', 0), group('a', at(0, 10)), group('d', at(1, 8), 'PASS'), group('b', at(0, 7))])
    const wrapper = mount(QcPanel, { props: { loading: false, timeline, channel: { id: '', type: 'zalo_oa', name: 'OA', avatarUrl: '' }, customer: '' }, global })
    expect(wrapper.findAll('section').map(day => day.findAll('li').length)).toEqual([2, 1, 1])
    expect(wrapper.findAll('h3 strong')).toHaveLength(2)
    expect(wrapper.findAll('time').map(time => time.text())).toEqual(['10:05', '07:05', '08:05', '09:05'])
    expect(wrapper.findAll('li').map(run => run.classes())).toEqual([['is-error'], ['is-error'], ['is-success'], ['is-quiet']])
    expect(wrapper.text().match(/msg_qc_latest/g)).toHaveLength(1)
    // Only the latest is there in full.
    expect(wrapper.findAll('.qc-card__facts')).toHaveLength(1)
    await wrapper.findAll('.qc-card')[1]!.get('button').trigger('click')
    expect(wrapper.findAll('.qc-card__facts')).toHaveLength(2)
    wrapper.unmount()
  })

  it('puts the classification on the same line, whatever order it came in', () => {
    const group = (id: string, day: string, tags: string[]) => ({
      job_run_id: id, job_name: 'Phân tích', job_type: 'classification', evaluated_at: `2026-11-${day}T08:05:00+07:00`,
      results: [...tags.map(rule_name => ({ result_type: 'classification_tag', rule_name })), { result_type: 'conversation_evaluation', detail: { summary: `Tóm tắt ${id}` } }],
    })
    const wrapper = mount(ClassPanel, { props: { loading: false, groups: [group('old', '20', []), group('new', '21', ['B', 'A'])] }, global })
    const [first, second] = wrapper.findAll('li')
    expect(first!.text()).toMatch(/A\s*B.*Tóm tắt new/s)
    expect(second!.text()).toContain('msg_class_none')
    wrapper.unmount()
  })

  it('names the day of a moment while it is near', () => {
    const now = new Date(2026, 11, 29, 1).getTime()
    expect(dayOf(new Date(2026, 11, 29, 0, 5).toISOString(), 'en', now).near).toBe('Today')
    expect(dayOf(new Date(2026, 11, 28, 23, 55).toISOString(), 'en', now).near).toBe('Yesterday')
    expect(dayOf(new Date(2026, 11, 27, 23).toISOString(), 'en', now)).toMatchObject({ near: '', date: expect.stringContaining('2026') })
    expect(dayOf('', 'en', now)).toEqual({ key: '', near: '', date: '—' })
    expect(clockTime('nope', 'en')).toBe('—')
  })

  it('tells the time in short, and in full', () => {
    const now = Date.parse('2026-12-25T12:00:00Z')
    const ago = (minutes: number) => shortTimeAgo(new Date(now - minutes * 60000).toISOString(), 'en', now)
    expect([ago(0), ago(5), ago(3 * 60), ago(26 * 60)]).toEqual(['Now', '5 min. ago', '3 hr. ago', 'Yesterday'])
    expect(ago(30 * 24 * 60)).toMatch(/^\d{2}\/\d{2}$/)
    expect(shortTimeAgo(null, 'en')).toBe('—')
    expect(exactTime('nope', 'en')).toBe('—')
    expect(exactTime('2026-11-27T08:00:00+07:00', 'en')).toContain('2026')
  })

  it('reads the files of a message, and survives what is not a list', () => {
    expect(messageFiles('[{"type":"image"},null]')).toEqual([{ type: 'image' }])
    for (const raw of [undefined, null, '', 'null', '{}', 'x']) expect(messageFiles(raw)).toEqual([])
    expect(messageFileUrl({ local_path: 't/c/a.jpg', url: 'https://example.com/a.jpg' })).toBe('/api/v1/files/t/c/a.jpg')
    expect(messageFileUrl({ url: 'https://example.com/a.jpg' })).toBe('https://example.com/a.jpg')
  })
})

describe('videos and quoted files', () => {
  const href = 'https://file-stal-2.dlfl.vn/gr/abc/def'
  const zalo = JSON.stringify({ title: '810a.mp4', description: '', href, params: '{"fileExt":"mp4"}' })

  it('plays a video sent as a file instead of writing out what Zalo keeps about it', async () => {
    const wrapper = thread([message({ content: zalo, content_type: 'file', attachments: JSON.stringify([{ type: 'video', url: href, name: '810a.mp4' }]) })])
    expect(wrapper.find('.message-text').exists()).toBe(false)
    expect(wrapper.find('video').exists()).toBe(false)
    await wrapper.find('button.message-video__frame').trigger('click')
    expect(wrapper.find('video').attributes('src')).toBe(href)
    wrapper.unmount()
  })

  it('keeps a voice note and a file still being sent as they were, and a quoted sticker', () => {
    const wrapper = thread([
      message({ attachments: JSON.stringify([{ type: 'audio', url: 'https://a.example/audioclip.mp4' }]) }),
      message({ attachments: JSON.stringify([{ type: 'file', name: 'clip.mp4' }]) }),
      message({ quote: { id: 'a', sender_name: 'Tít', text: '[sticker]', file: { kind: 'image' } } }),
    ], { platform: 'zalo' })
    expect(wrapper.find('.message-video').exists()).toBe(false)
    expect(wrapper.find('.message-quote__words').text()).toBe('msg_sticker_note')
    wrapper.unmount()
  })

  it('shows the quoted picture small beside its kind, and marks a quoted video', () => {
    const picture = 'https://photo.zdn.vn/a.jpg'
    const wrapper = thread([
      message({ quote: { id: 'a', sender_name: 'Tít', text: '[image]', file: { kind: 'image', preview: picture } } }),
      message({ quote: { id: 'b', sender_name: 'Tít', text: '810a.mp4', file: { kind: 'video', name: '810a.mp4' } } }),
    ], { platform: 'zalo' })
    const [image, video] = wrapper.findAll('.message-quote')
    expect(image!.find('img').attributes('src')).toBe(picture)
    expect(image!.find('.message-quote__words').text()).toBe('msg_image_note')
    expect(video!.find('img').exists()).toBe(false)
    expect(video!.find('.message-quote__words').text()).toBe('msg_video_note')
    wrapper.unmount()
  })
})
