import { describe, expect, it } from 'vitest'
import {
  isRecalledMessage,
  parseImageMessagePayload,
  parseReminderPayload,
  parseStructuredMessageText,
  parseThirdPartyLinkMessagePayload,
  reminderWords,
} from '../utils/message-render'

describe('parseReminderPayload', () => {
  it('parses reminder payload and extracts title', () => {
    const content = JSON.stringify({
      title: 'Lâm Khải tạo nhắc hẹn mới Mai quay ego kiếm cơm - 14/04/2026 13:00.',
      action: 'msginfo.actionlist',
      params: JSON.stringify({
        iconUrl: 'https://res-zalo.zadn.vn/upload/media/2018/4/19/chat_tip_icon_alarm_1524131586554.png',
        actions: [{ actionType: 'action.open.calendar.event' }],
      }),
    })

    expect(parseReminderPayload(content)).toEqual({
      title: 'Lâm Khải tạo nhắc hẹn mới Mai quay ego kiếm cơm - 14/04/2026 13:00.',
    })
  })

  it('returns null for non-reminder json with title', () => {
    const content = JSON.stringify({
      title: 'Thông báo hệ thống',
      action: 'msginfo.actionlist',
      params: JSON.stringify({
        actions: [{ actionType: 'action.open.profile' }],
      }),
    })

    expect(parseReminderPayload(content)).toBeNull()
  })

  it('returns null for non-json text content', () => {
    expect(parseReminderPayload('xin chao')).toBeNull()
  })

  it('supports reminder title when params is invalid json', () => {
    const content = JSON.stringify({
      title: 'A tạo nhắc hẹn mới B - 14/04/2026 13:00.',
      action: 'msginfo.actionlist',
      params: '{broken',
    })

    expect(parseReminderPayload(content)).toEqual({
      title: 'A tạo nhắc hẹn mới B - 14/04/2026 13:00.',
    })
  })

  // Zalo's card when a reminder falls due: what it is about is the title, the time stands below.
  it('keeps what a reminder card is about, its time and its picture', () => {
    const content = JSON.stringify({
      title: '⏰ Mai quay ego kiếm cơm',
      description: 'Thứ Ba, 14 tháng 4 lúc 13:00',
      href: 'https://res-zalo.zadn.vn/upload/media/2018/8/3/reminder_02_1533262270131_116972.png',
      thumb: 'https://res-zalo.zadn.vn/upload/media/2018/8/3/reminder_02_1533262270131_116972.png',
      action: 'show.profile',
      params: '{"actions":[{"actionId":"action.open.reminder","data":"{\\"act\\":\\"remind_topic\\"}"}]}',
      type: '8',
    })

    expect(parseReminderPayload(content)).toEqual({
      title: '⏰ Mai quay ego kiếm cơm',
      description: 'Thứ Ba, 14 tháng 4 lúc 13:00',
      imageUrl: 'https://res-zalo.zadn.vn/upload/media/2018/8/3/reminder_02_1533262270131_116972.png',
    })
    expect(reminderWords(parseReminderPayload(content)!)).toBe('⏰ Mai quay ego kiếm cơm · Thứ Ba, 14 tháng 4 lúc 13:00')
    expect(parseStructuredMessageText(content)).toBe('⏰ Mai quay ego kiếm cơm\nThứ Ba, 14 tháng 4 lúc 13:00')
  })

  it('knows a reminder by what its button opens, whatever else the card says', () => {
    const card = { title: '🎂 Sinh nhật', action: 'show.profile', type: '8', params: '{"actions":[{"actionId":"action.send.sticker"}]}' }
    expect(parseReminderPayload(JSON.stringify(card))).toBeNull()
    const own = { title: '⏰ Gọi khách', description: 'Thứ Năm, 5 tháng 11 lúc 17:53', thumb: 'javascript:alert(1)', params: { actions: [{ actionId: 'action.open.reminder' }] } }
    expect(parseReminderPayload(JSON.stringify(own))).toEqual({ title: '⏰ Gọi khách', description: 'Thứ Năm, 5 tháng 11 lúc 17:53' })
    expect(parseReminderPayload(JSON.stringify({ ...own, title: '', description: 'Thứ Năm' }))).toEqual({ description: 'Thứ Năm' })
  })

  it('writes out the line about a new reminder that came without a title', () => {
    const line = (parts: unknown[]) => JSON.stringify({
      title: '', description: '', action: '',
      params: JSON.stringify({ customMsg: {
        msg: { en: '%1$s created a new time reminder %2$s – %3$s', vi: '%1$s tạo nhắc hẹn mới %2$s – %3$s' },
        highLightsV2: parts, actions: [{ actionType: 'action.open.calendar.event' }],
      } }),
    })
    expect(parseReminderPayload(line([{ dpn: 'Lan', uid: 1001 }, { dpn: 'Họp $& sale', type: 0 }, { dpn: '04/01/2027 08:30', ts: 1799026200000, type: 1 }])))
      .toEqual({ title: 'Lan tạo nhắc hẹn mới Họp $& sale – 04/01/2027 08:30' })
    // The time alone, when it was not written out.
    expect(parseReminderPayload(line([{ dpn: 'Lan' }, { dpn: 'Họp sale' }, { dpn: '', ts: 1799026200000 }]))!.title).toBe('Lan tạo nhắc hẹn mới Họp sale – 08:30 04/01/2027')
    expect(parseReminderPayload(line([{ dpn: 'Lan' }, { dpn: 'Họp sale' }]))).toEqual({ title: 'Lan tạo nhắc hẹn mới Họp sale –' })
  })

  it('draws no picture with a line, and says the time once', () => {
    const thumb = 'https://res-zalo.zadn.vn/upload/media/a.png'
    const pinned = JSON.stringify({ title: '', thumb, params: { customMsg: { msg: { vi: '%1$s đã ghim tin nhắn.' }, highLightsV2: [{ dpn: 'Lan' }] } } })
    expect(parseImageMessagePayload(pinned)).toBeNull()
    expect(parseStructuredMessageText(pinned)).toBe('Lan đã ghim tin nhắn.')
    const removed = { title: 'Lan xóa nhắc hẹn Họp sale.', description: 'Họp sale', thumb, action: 'msginfo.actionlist', params: '{}' }
    expect(parseReminderPayload(JSON.stringify(removed))).toEqual({ title: 'Lan xóa nhắc hẹn Họp sale.' })
    const far = { action: 'msginfo.actionlist', params: { msg: { vi: 'Nhắc hẹn %1$s' }, highLightsV2: [{ ts: 1e300 }] } }
    expect(parseReminderPayload(JSON.stringify(far))).toEqual({ title: 'Nhắc hẹn' })
  })

  it('never stumbles over what somebody typed or made up', () => {
    // Anybody can write this in a chat, and a throw here would close the whole conversation.
    const odd = '{"params":{"msg":{"vi":"%1$s"},"highLightsV2":[{"ts":{"valueOf":1,"toString":1}}]}}'
    expect(parseReminderPayload(odd)).toBeNull()
    expect(parseStructuredMessageText(odd)).toBeNull()
    const deep = `{"params":{"actions":[${'['.repeat(6000)}${']'.repeat(6000)}]}}`
    expect(parseReminderPayload(deep)).toBeNull()
    const link = { action: 'recommened.link', title: 'remind_topic', href: 'https://a.vn', params: '{"mediaTitle":"remind_topic"}' }
    expect(parseReminderPayload(JSON.stringify(link))).toBeNull()
  })
})

describe('parseStructuredMessageText', () => {
  it('extracts title from rtf payload', () => {
    const content = JSON.stringify({
      title: 'Alo ca nha\nLink: https://example.com/group',
      action: 'rtf',
      params: '{"styles":[],"ver":0}',
      type: '',
    })

    expect(parseStructuredMessageText(content)).toBe('Alo ca nha\nLink: https://example.com/group')
  })

  it('returns null for non-rtf payload', () => {
    const content = JSON.stringify({
      title: 'Thong bao',
      action: 'show.profile',
      type: '8',
    })

    expect(parseStructuredMessageText(content)).toBeNull()
  })

  it('reads any line of Zalo about the chat, with or without a title', () => {
    expect(parseStructuredMessageText(JSON.stringify({ title: 'Lan đã ghim tin nhắn Bảng giá.', action: 'msginfo.actionlist', params: '{}' }))).toBe('Lan đã ghim tin nhắn Bảng giá.')
    expect(parseStructuredMessageText(JSON.stringify({ title: '', action: 'msginfo.actionlist', params: { msg: { vi: '%1$s đã ghim tin nhắn.' }, highLightsV2: [{ dpn: 'Lan' }] } }))).toBe('Lan đã ghim tin nhắn.')
    expect(parseStructuredMessageText('{"params":"{\\"msg\\":\\"chữ\\"}"}')).toBeNull()
  })

  it('extracts readable text from third-party link payload', () => {
    const content = JSON.stringify({
      title: 'Tham gia đặt đơn nhóm từ Crane Tea - Bến Vân Đồn nào cả nhà!',
      description: 'https://r.grab.com/o/AFVnUrQj',
      href: 'https://r.grab.com/o/AFVnUrQj',
      action: 'recommened.link',
      params: JSON.stringify({
        mediaTitle: 'https://r.grab.com/o/AFVnUrQj',
        src: 'r.grab.com',
      }),
    })

    expect(parseStructuredMessageText(content)).toBe(
      'Tham gia đặt đơn nhóm từ Crane Tea - Bến Vân Đồn nào cả nhà!\nhttps://r.grab.com/o/AFVnUrQj',
    )
  })
})

describe('parseImageMessagePayload', () => {
  it('parses image payload and extracts title + image url', () => {
    const content = JSON.stringify({
      title: 'ủa sao đợt này có a Bảo z',
      description: '',
      href: 'https://photo-stal-33.zdn.vn/gr/jpg/ff48736b3d8bf3d5aa9a/4394592309092551016.jpg',
      thumb: 'https://photo-stal-33.zdn.vn/gr/jpg/ff48736b3d8bf3d5aa9a/4394592309092551016.jpg',
      action: '',
      params: '{"width":722,"convertible":"jxl","hd":"https://photo-stal-33.zdn.vn/gr/jpg/ff48736b3d8bf3d5aa9a/4394592309092551016.jpg","height":399}',
      type: '',
    })

    expect(parseImageMessagePayload(content)).toEqual({
      title: 'ủa sao đợt này có a Bảo z',
      imageUrl: 'https://photo-stal-33.zdn.vn/gr/jpg/ff48736b3d8bf3d5aa9a/4394592309092551016.jpg',
    })
  })

  it('returns null for non-image payload', () => {
    const content = JSON.stringify({
      title: 'Thong bao',
      action: 'rtf',
      href: '',
      thumb: '',
      type: '',
    })

    expect(parseImageMessagePayload(content)).toBeNull()
  })

  it('does not treat third-party link payload as image payload', () => {
    const content = JSON.stringify({
      title: 'Join order',
      action: 'recommened.link',
      href: 'https://r.grab.com/o/AFVnUrQj',
      thumb: 'https://photo-link-talk.zadn.vn/photolinkv2/720/zlv2704413789a1776050478aHR0cHM6Ly9hLmNvbS9iLnBuZw==',
      type: '',
    })

    expect(parseImageMessagePayload(content)).toBeNull()
  })
})

describe('parseThirdPartyLinkMessagePayload', () => {
  it('parses third-party link payload for rendering card', () => {
    const content = JSON.stringify({
      title: 'Tham gia đặt đơn nhóm từ Crane Tea - Bến Vân Đồn nào cả nhà! Thoải mái chọn món yêu thích và sẵn sàng nhập tiệc ăn uống thôi!',
      description: 'https://r.grab.com/o/AFVnUrQj',
      href: 'https://r.grab.com/o/AFVnUrQj',
      thumb: 'https://photo-link-talk.zadn.vn/photolinkv2/720/zlv2704413789a1776050478aHR0cHM6Ly9yZXMtemFsby56YWRuLnZuL3VwbG9hZC9tZWRpYS8yMDE5LzEwLzE1L2ZlZWRfdGh1bWJfbGlua19fMV9fMTU3MTEzMzEyMjc3OF85Mzc4MC5wbmc=',
      action: 'recommened.link',
      params: JSON.stringify({
        mediaTitle: 'https://r.grab.com/o/AFVnUrQj',
        src: 'r.grab.com',
        stream_icon: '',
      }),
    })

    expect(parseThirdPartyLinkMessagePayload(content)).toEqual({
      title: 'Tham gia đặt đơn nhóm từ Crane Tea - Bến Vân Đồn nào cả nhà! Thoải mái chọn món yêu thích và sẵn sàng nhập tiệc ăn uống thôi!',
      imageUrl: 'https://photo-link-talk.zadn.vn/photolinkv2/720/zlv2704413789a1776050478aHR0cHM6Ly9yZXMtemFsby56YWRuLnZuL3VwbG9hZC9tZWRpYS8yMDE5LzEwLzE1L2ZlZWRfdGh1bWJfbGlua19fMV9fMTU3MTEzMzEyMjc3OF85Mzc4MC5wbmc=',
      href: 'https://r.grab.com/o/AFVnUrQj',
      source: 'r.grab.com',
    })
  })
})

describe('isRecalledMessage', () => {
  it('knows the ids Zalo leaves of a message taken back, and nothing else', () => {
    expect(isRecalledMessage('{"globalMsgId":7512345,"cliMsgId":1790000000000,"deleteMsg":1}')).toBe(true)
    expect(isRecalledMessage('{"title":"Báo giá","href":"https://a.vn"}')).toBe(false)
    expect(isRecalledMessage('globalMsgId là gì?')).toBe(false)
    expect(isRecalledMessage('')).toBe(false)
  })
})
