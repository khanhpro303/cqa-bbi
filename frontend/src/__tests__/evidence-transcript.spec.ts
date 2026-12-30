// @vitest-environment happy-dom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import IdentityAvatar from '../components/channels/IdentityAvatar.vue'
import EvidenceTranscript from '../components/EvidenceTranscript.vue'
import { evidencePreview, formatEvidenceTime, parseEvidenceTranscript } from '../utils/evidence-transcript'

const mocks = vi.hoisted(() => ({ get: vi.fn() }))
vi.mock('../api', () => ({ default: mocks }))

describe('parseEvidenceTranscript', () => {
  it('splits several transcript lines joined into one string', () => {
    const messages = parseEvidenceTranscript(
      '[2026-10-10T23:25:23+07:00] Theanh Vu (customer): giá [2026-10-11T08:09:17+07:00] Bulldog Helmets (agent): Mũ Bulldog Dogo thanh lí còn 999k ạ',
    )
    expect(messages).toEqual([
      { at: '2026-10-10T23:25:23+07:00', atMs: Date.parse('2026-10-10T23:25:23+07:00'), name: 'Theanh Vu', role: 'customer', text: 'giá' },
      { at: '2026-10-11T08:09:17+07:00', atMs: Date.parse('2026-10-11T08:09:17+07:00'), name: 'Bulldog Helmets', role: 'agent', text: 'Mũ Bulldog Dogo thanh lí còn 999k ạ' },
    ])
  })

  it('keeps names that contain punctuation and drops message_id tags', () => {
    const messages = parseEvidenceTranscript(
      '“[2026-11-26T11:29:45+07:00] [message_id=abc-1] Gara20 - Mũ Bảo Hiểm, Đồ Bảo Hộ (HN) (agent): dạ em gửi đơn nha\n[2026-11-28T13:37:29+07:00] Nguyễn Mạnh Cường (customer): Vậy gửi anh nhé”',
    )
    expect(messages?.map(m => [m.name, m.role, m.text])).toEqual([
      ['Gara20 - Mũ Bảo Hiểm, Đồ Bảo Hộ (HN)', 'agent', 'dạ em gửi đơn nha'],
      ['Nguyễn Mạnh Cường', 'customer', 'Vậy gửi anh nhé'],
    ])
  })

  it('uses name hints when the role is missing', () => {
    const messages = parseEvidenceTranscript('[2026-11-28T13:37:29+07:00] Cường: alo [2026-11-28T13:40:00+07:00] Shop ABC: dạ', { customerName: 'Cường', agentName: 'Shop ABC' })
    expect(messages?.map(m => m.role)).toEqual(['customer', 'agent'])
  })

  it('reads newline-separated lines without times', () => {
    const messages = parseEvidenceTranscript('Khách A (customer): còn hàng không\nShop (agent): dạ còn ạ\nanh lấy size nào')
    expect(messages?.map(m => [m.name, m.role, m.text])).toEqual([
      ['Khách A', 'customer', 'còn hàng không'],
      ['Shop', 'agent', 'dạ còn ạ\nanh lấy size nào'],
    ])
  })

  it('returns null for plain quotes so callers show the text unchanged', () => {
    expect(parseEvidenceTranscript('Nhân viên không trả lời câu hỏi giá')).toBeNull()
    expect(parseEvidenceTranscript('Khách nói: [2026-11-28T13:37:29+07:00] Cường (customer): alo')).toBeNull()
    expect(parseEvidenceTranscript('[2026-11-28T13:37:29+07:00] something happened')).toBeNull()
    expect(parseEvidenceTranscript('')).toBeNull()
    expect(parseEvidenceTranscript(undefined)).toBeNull()
  })
})

describe('formatting helpers', () => {
  it('formats times in Vietnam time and adds the year only when it differs', () => {
    const now = Date.parse('2026-11-29T07:00:00Z')
    expect(formatEvidenceTime({ at: '2026-10-11T01:09:17Z', atMs: Date.parse('2026-10-11T01:09:17Z') }, now)).toBe('11/10 08:09')
    expect(formatEvidenceTime({ at: '2025-12-31T17:30:00Z', atMs: Date.parse('2025-12-31T17:30:00Z') }, now)).toBe('01/01 00:30')
    expect(formatEvidenceTime({ at: '2025-12-31T10:00:00+07:00', atMs: Date.parse('2025-12-31T10:00:00+07:00') }, now)).toBe('31/12/25 10:00')
  })

  it('builds a one-line preview', () => {
    expect(evidencePreview('[2026-10-10T23:25:23+07:00] Vu (customer): giá [2026-10-11T08:09:17+07:00] Shop (agent): 999k')).toBe('Vu: giá · Shop: 999k')
    expect(evidencePreview('plain text')).toBe('plain text')
  })
})

describe('EvidenceTranscript', () => {
  const i18n = createI18n({ legacy: false, locale: 'vi', messages: { vi: {
    evidence_chat_title: 'Trích đoạn hội thoại', cm_transcript_image: 'Ảnh trong tin nhắn',
    cm_open_image: 'Mở ảnh trong tab mới', cm_image_loading: 'Đang tải ảnh…', cm_image_unavailable: 'Không tải được ảnh',
  } } })
  const stubs = { ChannelAvatar: { template: '<span class="channel-avatar" />' }, VIcon: true }
  const mountIt = (props: Record<string, unknown>) => mount(EvidenceTranscript, { props, global: { plugins: [i18n], stubs } })

  it('draws who wrote with their own photo, then the one of their name, then the only customer', () => {
    const photo = (name: string) => `https://img.example/${name}.jpg`
    const line = (name: string, role: string, avatarUrl = '') => ({ at: '', atMs: null, name, role, text: name, avatarUrl })
    const wrapper = mountIt({
      transcript: [line('Lan', 'customer', photo('own')), line('Minh', 'customer'), line('Ai đó', 'customer'), line('Nhân viên', 'agent')],
      photos: { Lan: photo('lan'), Minh: photo('minh') }, customerPhoto: photo('customer'),
    })
    expect(wrapper.findAllComponents(IdentityAvatar).map(face => face.props('src'))).toEqual([photo('own'), photo('minh'), photo('customer'), ''])
    wrapper.unmount()
  })
  beforeEach(() => { vi.useFakeTimers({ toFake: ['Date'] }); vi.setSystemTime(new Date('2026-11-29T07:00:00Z')) })
  afterEach(() => { vi.useRealTimers(); vi.unstubAllGlobals() })

  it('renders a bubble per message, agent on the outgoing side', () => {
    const wrapper = mountIt({
      evidence: '[2026-10-10T23:25:23+07:00] Theanh Vu (customer): giá [2026-10-10T23:25:50+07:00] Theanh Vu (customer): còn không [2026-10-11T08:09:17+07:00] Bulldog Helmets (agent): 999k ạ',
      channelType: 'facebook',
      tone: 'warning',
    })
    const bubbles = wrapper.findAll('.evidence-chat__bubble')
    expect(bubbles.map(b => b.text())).toEqual(['giá', 'còn không', '999k ạ'])
    const rows = wrapper.findAll('.evidence-chat__row')
    expect(rows.map(r => r.classes('is-outgoing'))).toEqual([false, false, true])
    // The two customer messages in the same minute form one group: one name, one avatar.
    expect(wrapper.findAll('.evidence-chat__name').map(n => n.text())).toEqual(['Theanh Vu', 'Bulldog Helmets'])
    expect(wrapper.findAll('.evidence-chat__time').map(n => n.text())).toEqual(['10/10 23:25', '11/10 08:09'])
    expect(wrapper.findAll('.channel-avatar')).toHaveLength(1)
    expect(wrapper.findAll('.profile-avatar').map(n => n.text())).toEqual(['TV'])
  })

  it('keeps one burst under one time divider and starts a new one after 10 minutes', () => {
    const wrapper = mountIt({
      evidence: '[2026-11-28T13:37:29+07:00] Cường (customer): Vậy gửi anh nhé [2026-11-28T13:40:03+07:00] Cường (customer): Loại lật được [2026-11-28T15:10:18+07:00] Gara20 (agent): hết hàng ạ',
      channelType: 'facebook',
    })
    expect(wrapper.findAll('.evidence-chat__time').map(n => n.text())).toEqual(['28/11 13:37', '28/11 15:10'])
    expect(wrapper.findAll('.evidence-chat__name').map(n => n.text())).toEqual(['Cường', 'Gara20'])
    expect(wrapper.findAll('.evidence-chat__bubble')[1].attributes('title')).toBe('28/11 13:40')
  })

  it('falls back to the original text', () => {
    const wrapper = mountIt({ evidence: 'Nhân viên không trả lời', tone: 'error' })
    expect(wrapper.find('.evidence-chat').exists()).toBe(false)
    expect(wrapper.find('blockquote').text()).toBe('Nhân viên không trả lời')
  })

  it('renders structured Zalo messages without parsing timestamps from their text', () => {
    const at = '2026-11-28T13:37:29+07:00'
    const text = 'Ngày gửi: [2026-12-01T08:30:00+07:00]\nKiểm tra giúp em nhé'
    const wrapper = mountIt({
      transcript: [
        { at, atMs: Date.parse(at), name: 'Cường', role: 'customer', text },
        { at, atMs: Date.parse(at), name: 'Lan', role: 'agent', text: 'Dạ em kiểm tra ạ' },
      ],
      channelType: 'personal_zalo_import',
      heading: 'Nội dung phiên',
    })
    expect(wrapper.get('.evidence-chat--zalo').attributes('aria-label')).toBe('Nội dung phiên')
    expect(wrapper.get('.is-incoming .evidence-chat__bubble').element.textContent).toBe(text)
    expect(wrapper.get('.is-outgoing .evidence-chat__bubble').text()).toBe('Dạ em kiểm tra ạ')
  })

  it('shows a recall notice and loads the archived image before the Zalo URL', async () => {
    vi.stubGlobal('IntersectionObserver', undefined)
    const local_path = 'tenant/conv/personal-zalo/photo.jpg'
    const url = 'https://photo-stal-1.zdn.vn/gr/jpg/photo.jpg'
    mocks.get.mockResolvedValueOnce({ data: new Blob([], { type: 'image/jpeg' }) })
    const message = { at: '', atMs: null, name: 'Lan', role: 'customer' }
    const wrapper = mountIt({
      channelType: 'personal_zalo_import',
      transcript: [
        { ...message, text: 'Tin nhắn đã được thu hồi', notice: true },
        { ...message, text: '', attachments: [{ type: 'image', local_path, url }] },
      ],
    })
    expect(wrapper.get('.evidence-chat__bubble--notice').text()).toBe('Tin nhắn đã được thu hồi')
    await flushPromises()
    expect(mocks.get).toHaveBeenCalledWith('/files/' + local_path, expect.objectContaining({ responseType: 'blob' }))
    expect(wrapper.get('.evidence-chat__bubble img').attributes('src')).toMatch(/^blob:/)
    await wrapper.get('.evidence-chat__bubble img').trigger('error')
    expect(wrapper.get('.evidence-chat__bubble img').attributes('src')).toBe(url)
    await wrapper.get('.evidence-chat__bubble img').trigger('error')
    expect(wrapper.text()).toContain('Không tải được ảnh')
    wrapper.unmount()
  })

  it('does not open a response with an unsafe image MIME type as a blob', async () => {
    vi.stubGlobal('IntersectionObserver', undefined)
    mocks.get.mockResolvedValueOnce({ data: new Blob(['<svg/>'], { type: 'image/svg+xml' }) })
    const wrapper = mountIt({
      transcript: [{
        at: '', atMs: null, name: 'Lan', role: 'customer', text: '',
        attachments: [{ type: 'image', local_path: 'tenant/conv/image.svg' }],
      }],
    })
    await flushPromises()
    expect(wrapper.find('a').exists()).toBe(false)
    expect(wrapper.text()).toContain('Không tải được ảnh')
    wrapper.unmount()
  })
})
