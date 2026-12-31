// @vitest-environment happy-dom
import { AxiosError } from 'axios'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import ChatAbilities from '../components/app-chat/ChatAbilities.vue'
import ChatComposer from '../components/app-chat/ChatComposer.vue'
import type { ChatMessage } from '../components/app-chat/types'
import i18n from '../i18n'
import words from '../i18n/vi'
import { useAppChatStore } from '../stores/appChat'
import { useVoiceStore } from '../stores/voice'
import { microphoneProblem, samplesOf, wavOf } from '../utils/recording'

const mocks = vi.hoisted(() => ({ api: { get: vi.fn(), post: vi.fn(), patch: vi.fn(), delete: vi.fn() }, stream: vi.fn() }))
vi.mock('../api', () => ({ default: mocks.api }))
vi.mock('../utils/eventStream', () => ({ readEventStream: mocks.stream }))
enableAutoUnmount(afterEach)

const said = words as unknown as Record<string, string>
const find = (id: string) => `[data-testid=${id}]`
const at = '2026-12-31T01:00:00Z'
const message = (id: string, role: ChatMessage['role'], over: Partial<ChatMessage> = {}): ChatMessage => ({ id, chat_id: 'k1', role, status: 'done', text: id, created_at: at, ...over })
const refused = (status: number, error: string) => new AxiosError('no', undefined, undefined, undefined, { status, data: { error } } as never)

/** The microphone of the tests: a track that is given and taken away, and a second of sound. */
const track = { stop: vi.fn(), onended: null as null | (() => void), onmute: null as null | (() => void), onunmute: null as null | (() => void) }
const microphone = vi.fn()
let sound: Float32Array[]
class Recorder {
  static isTypeSupported = (type: string) => type === 'audio/mp4'
  state = 'inactive'
  mimeType: string
  ondataavailable: null | ((e: { data: Blob }) => void) = null
  onstop: null | (() => void) = null
  onerror: null | (() => void) = null
  constructor(_stream: unknown, options: { mimeType?: string }) { this.mimeType = options.mimeType ?? '' }
  start() { this.state = 'recording' }
  stop() {
    this.state = 'inactive'
    queueMicrotask(() => { this.ondataavailable?.({ data: new Blob(['sound']) }); this.onstop?.() })
  }
}

let voiceAnswers: (() => Promise<{ data: { text: string } }>)[]
beforeEach(() => {
  setActivePinia(createPinia())
  localStorage.clear()
  i18n.global.locale.value = 'vi'
  sound = [new Float32Array(16000).fill(0.5)]
  track.stop.mockReset()
  microphone.mockReset().mockResolvedValue({ getTracks: () => [track], getAudioTracks: () => [track] })
  vi.stubGlobal('MediaRecorder', Recorder)
  vi.stubGlobal('OfflineAudioContext', class { decodeAudioData = () => Promise.resolve({ length: sound[0]!.length, numberOfChannels: sound.length, getChannelData: (c: number) => sound[c]! }) })
  Object.defineProperty(navigator, 'mediaDevices', { value: { getUserMedia: microphone }, configurable: true })
  voiceAnswers = []
  mocks.stream.mockReset().mockImplementation(() => new Promise(() => {}))
  mocks.api.get.mockReset().mockImplementation((path: string) => Promise.resolve({ data:
    path.endsWith('/news') ? { chats: [], waiting: 0 }
      : /\/chats\/k\d$/.test(path) ? { chat: { id: path.slice(-2), title: 'Chat', created_at: at, updated_at: at }, messages: [message('q1', 'user', { text: 'Câu cũ' }), message('r1', 'assistant')], actions: [] }
        : { ready: true, problem: '', max_text: 4000, voice: 120, tools: [] } }))
  mocks.api.post.mockReset().mockImplementation((path: string, body: { text: string }) => path.endsWith('/voice')
    ? (voiceAnswers.shift() ?? (() => Promise.resolve({ data: { text: 'Đơn hôm nay bao nhiêu?' } })))()
    : Promise.resolve({ data: { chat: { id: 'k1', title: 'Chat', created_at: at, updated_at: at }, question: message('q2', 'user', { text: body.text }), answer: message('r2', 'assistant', { status: 'running', text: '' }) } }))
})
afterEach(() => { vi.useRealTimers(); vi.unstubAllGlobals() })

async function box(open = '') {
  const chat = useAppChatStore(), voice = useVoiceStore()
  chat.enter('t1', 'u1', true)
  chat.open()
  await flushPromises()
  if (open) await chat.openChat(open)
  const wrapper = mount(ChatComposer, { attachTo: document.body, global: { plugins: [i18n], stubs: { VIcon: true, VSpacer: true, VProgressCircular: true } } })
  await flushPromises()
  const press = async (id: string) => { await wrapper.get(find(id)).trigger('click'); await flushPromises() }
  const field = () => wrapper.get(find('chat-input')).element as HTMLTextAreaElement
  return { chat, voice, wrapper, press, field }
}
const posted = (end: string) => mocks.api.post.mock.calls.filter(([path]) => (path as string).endsWith(end))
/** An answer that comes when the test says so. */
function later() {
  let answer = (_text: string) => {}
  voiceAnswers.push(() => new Promise(resolve => { answer = text => { resolve({ data: { text } }) } }))
  return (text: string) => { answer(text); return flushPromises() }
}

describe('speaking to the chat', () => {
  it('puts what was said into the box, for the person to read and send', async () => {
    const { chat, wrapper, press, field } = await box()
    await press('chat-voice')
    expect(wrapper.find(find('chat-voice-bar')).exists()).toBe(true)
    expect(wrapper.get(find('chat-voice-time')).text()).toBe('0:00')
    expect(wrapper.find(find('chat-send')).exists()).toBe(false)
    expect(wrapper.get('[role=status]').text()).toBe(said.apc_voice_recording)
    await press('chat-voice-done')
    expect(track.stop).toHaveBeenCalled()
    const [path, wav, options] = posted('/voice')[0]!
    expect(path).toBe('/tenants/t1/app-chat/voice')
    expect(options.headers).toEqual({ 'Content-Type': 'audio/wav' })
    expect((wav as ArrayBuffer).byteLength).toBe(44 + 32000)
    expect(field().value).toBe('Đơn hôm nay bao nhiêu?')
    expect(posted('/messages')).toHaveLength(0)
    expect(wrapper.get(find('chat-note')).text()).toBe(said.apc_voice_note)
    expect(document.activeElement).toBe(field())
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(posted('/messages')[0]![1].text).toBe('Đơn hôm nay bao nhiêu?')
    expect(wrapper.get(find('chat-note')).text()).toBe(said.apc_note)
    expect(chat.draft).toBe('')
  })

  it('puts them where the caret is, in place of what is selected, apart from the words around', async () => {
    const { wrapper, press, field } = await box()
    await wrapper.get(find('chat-input')).setValue('Cho mình biết XXX nhé')
    field().setSelectionRange(14, 17)
    voiceAnswers.push(() => Promise.resolve({ data: { text: 'tồn kho' } }))
    await press('chat-voice')
    await press('chat-voice-done')
    expect(field().value).toBe('Cho mình biết tồn kho nhé')
    expect(field().selectionStart).toBe(21)
    field().setSelectionRange(25, 25)
    voiceAnswers.push(() => Promise.resolve({ data: { text: 'cảm ơn' } }))
    await press('chat-voice')
    await press('chat-voice-done')
    expect(field().value).toBe('Cho mình biết tồn kho nhé cảm ơn')
  })

  it('sends nothing while someone speaks, by Enter either', async () => {
    const { wrapper, press } = await box()
    await wrapper.get(find('chat-input')).setValue('Chưa xong')
    await press('chat-voice')
    await wrapper.get(find('chat-input')).trigger('keydown', { key: 'Enter' })
    await flushPromises()
    expect(posted('/messages')).toHaveLength(0)
  })

  it('is given up with Escape or a press, and the microphone is let go', async () => {
    const { voice, wrapper, press, field } = await box()
    const above = vi.fn()
    document.body.addEventListener('keydown', above)
    await press('chat-voice')
    await wrapper.get(find('chat-voice-done')).trigger('keydown', { key: 'Escape' })
    document.body.removeEventListener('keydown', above)
    await flushPromises()
    expect([voice.phase, above.mock.calls.length, track.stop.mock.calls.length > 0]).toEqual(['idle', 0, true])
    const answer = later()
    await press('chat-voice')
    await press('chat-voice-done')
    await press('chat-voice-cancel')
    await answer('muộn rồi')
    expect([field().value, voice.phase, voice.problem]).toEqual(['', 'idle', ''])
  })

  it('says why there is no microphone', async () => {
    const { wrapper, press } = await box()
    for (const [name, code] of [['NotAllowedError', 'voice_denied'], ['NotFoundError', 'voice_no_mic'], ['NotReadableError', 'voice_in_use'], ['TypeError', 'voice_unsupported']] as const) {
      expect(microphoneProblem({ name })).toBe(code)
      microphone.mockRejectedValueOnce(Object.assign(new Error('x'), { name }))
      await press('chat-voice')
      expect(wrapper.get(find('chat-voice-problem')).text()).toContain(said[`apc_err_${code}`])
      expect(wrapper.find(find('chat-voice-retry')).exists()).toBe(false)
    }
    await press('chat-voice-drop')
    expect(wrapper.find(find('chat-voice-problem')).exists()).toBe(false)
    vi.stubGlobal('MediaRecorder', undefined)
    await press('chat-voice')
    expect(wrapper.get(find('chat-voice-problem')).text()).toContain(said.apc_err_voice_unsupported)
  })

  it('keeps what was said for another try while the server is busy, not when nobody spoke', async () => {
    const { wrapper, press, field } = await box()
    voiceAnswers.push(() => Promise.reject(refused(503, 'voice_busy')))
    await press('chat-voice')
    await press('chat-voice-done')
    expect(wrapper.get(find('chat-voice-problem')).text()).toContain(said.apc_err_voice_busy)
    await press('chat-voice-retry')
    expect(microphone).toHaveBeenCalledTimes(1)
    expect(posted('/voice')[1]![1]).toBe(posted('/voice')[0]![1])
    expect(field().value).toBe('Đơn hôm nay bao nhiêu?')
    voiceAnswers.push(() => Promise.reject(refused(422, 'voice_silent')))
    await press('chat-voice')
    await press('chat-voice-done')
    expect(wrapper.get(find('chat-voice-problem')).text()).toContain(said.apc_err_voice_silent)
    expect(wrapper.find(find('chat-voice-retry')).exists()).toBe(false)
    await wrapper.get('form').trigger('submit') // typed instead
    await flushPromises()
    expect([posted('/messages').length, wrapper.find(find('chat-voice-problem')).exists()]).toEqual([1, false])
    // A tap, too short for a word, does not trouble the server.
    sound = [new Float32Array(1600)]
    await press('chat-voice')
    await press('chat-voice-done')
    expect([posted('/voice').length, wrapper.get(find('chat-voice-problem')).text().includes(said.apc_err_voice_silent!)]).toEqual([3, true])
  })

  it('ends by itself at the limit, counting down before', async () => {
    const { voice, wrapper, field } = await box()
    vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval', 'performance'] })
    await wrapper.get(find('chat-voice')).trigger('click')
    await vi.waitFor(() => { expect(voice.phase).toBe('recording') })
    vi.advanceTimersByTime(65000)
    await wrapper.vm.$nextTick()
    expect(wrapper.get(find('chat-voice-time')).text()).toBe('1:05')
    vi.advanceTimersByTime(45000)
    await wrapper.vm.$nextTick()
    expect(wrapper.get(find('chat-voice-time')).text()).toBe('Còn 10 giây')
    vi.advanceTimersByTime(10100)
    vi.useRealTimers()
    await flushPromises()
    expect([voice.phase, field().value]).toEqual(['idle', 'Đơn hôm nay bao nhiêu?'])
  })

  it('writes down what was said so far when the phone takes the microphone away', async () => {
    const { press, field } = await box()
    await press('chat-voice')
    track.onended!()
    await flushPromises()
    expect(field().value).toBe('Đơn hôm nay bao nhiêu?')
  })

  it('leaves the words in the chat they were said to, whatever is on screen by then', async () => {
    const { chat, voice, wrapper, press, field } = await box('k1')
    const answer = later()
    await press('chat-voice')
    await press('chat-voice-done')
    await chat.openChat('k2')
    chat.draft = 'Nháp của chat hai'
    await flushPromises()
    await answer('Câu cho chat một')
    expect([voice.phase, field().value]).toEqual(['idle', 'Nháp của chat hai'])
    expect(wrapper.get(find('chat-note')).text()).toBe(said.apc_voice_elsewhere)
    expect(wrapper.get('[role=status]').text()).toBe(said.apc_voice_elsewhere)
    await chat.openChat('k1')
    await flushPromises()
    expect(field().value).toBe('Câu cho chat một')
    expect(wrapper.get(find('chat-note')).text()).toBe(said.apc_voice_note)
  })

  it('stops listening when another chat comes on screen, and says why there are no words where they were to go', async () => {
    const { chat, voice, wrapper, press, field } = await box('k1')
    await press('chat-voice')
    voiceAnswers.push(() => Promise.reject(refused(503, 'voice_busy')))
    await chat.openChat('k2')
    await flushPromises()
    expect([voice.phase, track.stop.mock.calls.length > 0]).toEqual(['idle', true])
    expect(wrapper.find(find('chat-voice-bar')).exists()).toBe(false)
    expect(wrapper.find(find('chat-voice-problem')).exists()).toBe(false)
    await chat.openChat('k1')
    await flushPromises()
    await press('chat-voice-retry')
    expect(field().value).toBe('Đơn hôm nay bao nhiêu?')
    // Gone before the person allowed the microphone: it is not wanted any more.
    let allow = (_stream: unknown) => {}
    microphone.mockReturnValueOnce(new Promise(resolve => { allow = resolve }))
    await press('chat-voice')
    await chat.openChat('k2')
    await flushPromises()
    track.stop.mockReset()
    allow({ getTracks: () => [track], getAudioTracks: () => [track] })
    await flushPromises()
    expect([voice.phase, track.stop.mock.calls.length]).toEqual(['idle', 1])
  })

  it('does not take the focus from another box, where Enter would send words nobody read', async () => {
    const { wrapper, press, field } = await box()
    const reply = document.body.appendChild(document.createElement('textarea'))
    const answer = later()
    await press('chat-voice')
    expect(document.activeElement).toBe(wrapper.get(find('chat-voice-done')).element)
    await press('chat-voice-done')
    expect(document.activeElement).toBe(wrapper.get(find('chat-voice-cancel')).element)
    reply.focus()
    await answer('hủy đơn này đi')
    expect(field().value).toBe('hủy đơn này đi')
    expect(document.activeElement).toBe(reply)
    expect(wrapper.get('[role=status]').text()).toBe(said.apc_voice_ready)
    // Pressed while writing there: the person speaks here now.
    await press('chat-voice')
    expect(document.activeElement).toBe(wrapper.get(find('chat-voice-done')).element)
    await press('chat-voice-done')
    expect(document.activeElement).toBe(field())
    reply.remove()
  })

  it('still says that words were spoken after the box was closed, until they are sent or gone', async () => {
    const { chat, voice, wrapper, press } = await box()
    await press('chat-voice')
    wrapper.unmount()
    await flushPromises()
    const again = mount(ChatComposer, { attachTo: document.body, global: { plugins: [i18n], stubs: { VIcon: true, VSpacer: true, VProgressCircular: true } } })
    expect(again.get(find('chat-note')).text()).toBe(said.apc_voice_note)
    await again.get(find('chat-input')).setValue('')
    expect([again.get(find('chat-note')).text(), chat.writing.heard, voice.phase]).toEqual([said.apc_note, false, 'idle'])
  })

  it('asks to speak again when the browser cannot open what it recorded', async () => {
    const { wrapper, press } = await box()
    vi.stubGlobal('OfflineAudioContext', class { decodeAudioData = () => Promise.reject(new Error('x')) })
    await press('chat-voice')
    await press('chat-voice-done')
    expect(wrapper.get(find('chat-voice-problem')).text()).toContain(said.apc_err_voice_broken)
    expect(wrapper.find(find('chat-voice-retry')).exists()).toBe(false)
  })

  it('writes on when the box goes away, and forgets it all when somebody else signs in', async () => {
    const { chat, voice, wrapper, press } = await box('k1')
    await press('chat-voice')
    wrapper.unmount()
    await flushPromises()
    expect(chat.draft).toBe('Đơn hôm nay bao nhiêu?')
    const answer = later()
    await voice.start(chat, 120)
    voice.finish()
    await flushPromises()
    chat.enter('t1', 'u2', true)
    await answer('Của người trước')
    expect([voice.phase, chat.draft, voice.kept]).toEqual(['idle', '', false])
  })

  it('has one microphone for the whole app', async () => {
    const { voice, chat, press } = await box()
    await press('chat-voice')
    await voice.start(chat, 120)
    expect(microphone).toHaveBeenCalledTimes(1)
  })

  it('shows neither the button nor a word about it where the server cannot write speech down', async () => {
    const { chat, wrapper } = await box()
    const can = mount(ChatAbilities, { global: { plugins: [i18n], stubs: { VIcon: true, VSkeletonLoader: true } } })
    expect(can.get(find('chat-abilities-voice')).text()).toContain(said.apc_can_voice)
    chat.abilities = { ...chat.abilities!, voice: 0 }
    await flushPromises()
    expect(wrapper.find(find('chat-voice')).exists()).toBe(false)
    expect(can.find(find('chat-abilities-voice')).exists()).toBe(false)
  })
})

describe('the sound that is sent', () => {
  it('is a WAV file of 16 bits, one channel, 16,000 samples a second', () => {
    const view = new DataView(wavOf(new Float32Array([0, 1, -1, 2])))
    const word = (from: number) => String.fromCharCode(...new Uint8Array(view.buffer, from, 4))
    expect([word(0), word(8), word(12), word(36)]).toEqual(['RIFF', 'WAVE', 'fmt ', 'data'])
    expect([view.getUint32(4, true), view.getUint16(20, true), view.getUint16(22, true), view.getUint32(24, true), view.getUint16(34, true), view.getUint32(40, true)]).toEqual([44, 1, 1, 16000, 16, 8])
    expect([44, 46, 48, 50].map(i => view.getInt16(i, true))).toEqual([0, 32767, -32768, 32767])
  })
  it('is the middle of both channels', async () => {
    sound = [new Float32Array([1, 0]), new Float32Array([0, 0.5])]
    expect([...await samplesOf(new Blob(['x']))]).toEqual([0.5, 0.25])
  })
})
