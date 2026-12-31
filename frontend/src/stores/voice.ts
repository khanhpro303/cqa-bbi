import { defineStore } from 'pinia'
import { computed, ref, shallowRef, watch } from 'vue'
import { VOICE_RATE, canRecord, microphoneProblem, recordingType, samplesOf, wavOf } from '../utils/recording'
import { chatErrorCode, type AppChatStore, type HeldPlace } from './appChat'

/** How many levels of the microphone are drawn. */
const LEVELS = 24
/** Shorter than this nobody said a word. */
const SHORTEST = 0.3
/** Speaking again would not help, or nothing was said: the recording is not kept for another try. */
const FINAL = ['voice_silent', 'voice_long', 'voice_off', 'voice_broken']

/**
 * Speaking in place of typing, for any box to write to the assistant in. There
 * is one microphone, so one recording at a time in the whole app. It is
 * written down on our own server, and the words go to where they were begun,
 * also when the person is looking at something else by then. They are never
 * sent: that is for the person to do.
 */
export const useVoiceStore = defineStore('voice', () => {
  const phase = ref<'idle' | 'asking' | 'recording' | 'writing'>('idle')
  /** The chat it is said to. */
  const chat = shallowRef<AppChatStore | null>(null)
  const seconds = ref(0)
  const longest = ref(0)
  const levels = ref<number[]>([])
  /** A code: why there are no words. */
  const problem = ref('')
  /** What was said is still here for another try. */
  const kept = ref(false)
  const busy = computed(() => phase.value !== 'idle')
  /** Where the words go: what was being written when the person began. */
  const place = shallowRef<HeldPlace | null>(null)
  /** That is what the person is looking at. */
  const here = computed(() => !!place.value && !!chat.value?.isHere(place.value))
  /** The last words went to where the person no longer was. */
  const elsewhere = ref(false)

  /** The boxes on screen, by their chat: they put words where the caret is. */
  const boxes = new Map<AppChatStore, (words: string) => void>()

  /** Rises when a recording begins or is dropped: what comes late for an older one is nobody's. */
  let attempt = 0
  let sound: ArrayBuffer | null = null
  let recorder: MediaRecorder | null = null
  let release: (() => void)[] = []
  let sending: AbortController | null = null

  function letGoOfMicrophone() {
    release.splice(0).forEach(undo => undo())
    recorder = null
    levels.value = []
  }
  function end(code = '') {
    letGoOfMicrophone()
    phase.value = 'idle'
    problem.value = code
    kept.value = !!code && !!sound && !FINAL.includes(code)
    if (!kept.value) sound = null
    if (code) return // why there are no words is said where they were to go
    if (place.value) chat.value?.letGo(place.value)
    place.value = null
  }

  async function start(to: AppChatStore, most: number) {
    if (busy.value) return
    drop()
    const mine = ++attempt
    chat.value = to
    place.value = to.holdPlace()
    if (!canRecord()) { end('voice_unsupported'); return }
    phase.value = 'asking'
    longest.value = most
    seconds.value = 0
    let stream: MediaStream
    try {
      stream = await navigator.mediaDevices.getUserMedia({ audio: { channelCount: 1, echoCancellation: true, noiseSuppression: true, autoGainControl: true } })
    } catch (error) {
      if (mine === attempt) end(microphoneProblem(error))
      return
    }
    const hangUp = () => { stream.getTracks().forEach(track => track.stop()) }
    if (mine !== attempt) { hangUp(); return }
    release.push(hangUp)
    try {
      const chunks: Blob[] = [], type = recordingType()
      const tape = recorder = new MediaRecorder(stream, { ...(type ? { mimeType: type } : {}), audioBitsPerSecond: 64000 })
      tape.ondataavailable = ({ data }) => { if (data.size) chunks.push(data) }
      tape.onstop = () => { if (mine === attempt) void writeDown(mine, new Blob(chunks, { type: tape.mimeType })) }
      tape.onerror = () => { finish() }
      tape.start()
    } catch {
      end('voice_unsupported')
      return
    }
    phase.value = 'recording'
    keepWatch(stream)
  }

  /** While it records: the time, the level, and what ends it without a press. */
  function keepWatch(stream: MediaStream) {
    const began = performance.now(), level = meter(stream)
    const clock = setInterval(() => {
      seconds.value = (performance.now() - began) / 1000
      levels.value = [...levels.value, level()].slice(-LEVELS)
      if (seconds.value >= longest.value) finish()
    }, 100)
    // A call comes in, the screen goes dark, another app is opened: a phone takes the microphone away.
    const away = () => { if (document.hidden) finish() }
    document.addEventListener('visibilitychange', away)
    let silenced = 0
    for (const track of stream.getAudioTracks()) {
      track.onended = finish
      track.onmute = () => { silenced = window.setTimeout(finish, 1200) }
      track.onunmute = () => { clearTimeout(silenced) }
    }
    release.push(() => { clearInterval(clock); clearTimeout(silenced); document.removeEventListener('visibilitychange', away) })
    // Nobody touches the screen while speaking.
    let done = false
    void navigator.wakeLock?.request('screen').then(lock => {
      if (done) void lock.release()
      else release.push(() => { void lock.release() })
    }).catch(() => { /* It records all the same. */ })
    release.push(() => { done = true })
  }

  /** Reads how loud it is, from 0 to 1; 0 where that cannot be told. */
  function meter(stream: MediaStream): () => number {
    try {
      const context = new AudioContext(), ear = context.createAnalyser()
      ear.fftSize = 512
      context.createMediaStreamSource(stream).connect(ear)
      void context.resume().catch(() => {})
      release.push(() => { void context.close().catch(() => {}) })
      const wave = new Uint8Array(ear.fftSize)
      return () => {
        ear.getByteTimeDomainData(wave)
        return Math.min(1, Math.sqrt(wave.reduce((sum, v) => sum + (v - 128) ** 2, 0) / wave.length) / 32)
      }
    } catch {
      return () => 0
    }
  }

  /** That was all: it is written down. */
  function finish() {
    if (phase.value !== 'recording' || !recorder) return
    phase.value = 'writing'
    if (recorder.state === 'inactive') return // it has stopped by itself, and says so
    recorder.stop()
  }

  async function writeDown(mine: number, recording: Blob) {
    phase.value = 'writing'
    letGoOfMicrophone()
    if (!recording.size) { end('voice_silent'); return }
    let samples: Float32Array
    try {
      samples = await samplesOf(recording)
    } catch {
      if (mine === attempt) end('voice_broken')
      return
    }
    if (mine !== attempt) return
    if (samples.length < SHORTEST * VOICE_RATE) { end('voice_silent'); return }
    // The clock of a page that sleeps stops late.
    sound = wavOf(samples.subarray(0, longest.value * VOICE_RATE))
    await send(mine)
  }

  async function send(mine: number) {
    const to = chat.value!, waiting = sending = new AbortController()
    try {
      const words = (await to.hear(sound!, waiting.signal)).trim()
      if (mine !== attempt) return
      if (!words) { end('voice_silent'); return }
      const box = boxes.get(to), seen = here.value
      if (box && seen) box(words)
      else to.fill(place.value!, words)
      end()
      elsewhere.value = !seen
    } catch (error) {
      if (mine === attempt) end(chatErrorCode(error))
    }
  }

  /** Once more, with what was said. */
  function retry() {
    if (busy.value || !kept.value) return
    problem.value = ''
    phase.value = 'writing'
    void send(attempt)
  }

  /** Forgets it, whatever it is doing. */
  function drop() {
    attempt++
    sending?.abort()
    sound = null
    elsewhere.value = false
    if (recorder && recorder.state !== 'inactive') recorder.stop()
    end()
  }

  /** A box comes on screen; the answer takes it away again, and what is being said to it is written down where it belongs. */
  function attach(to: AppChatStore, put: (words: string) => void): () => void {
    boxes.set(to, put)
    return () => {
      if (boxes.get(to) !== put) return
      boxes.delete(to)
      if (chat.value === to) leave()
    }
  }
  /** The person goes elsewhere: what was said so far is written down, and the microphone is let go. */
  function leave() {
    if (phase.value === 'recording') finish()
    else if (phase.value === 'asking') drop()
  }
  watch(here, now => { if (!now) leave() })

  // Another company, or another person: nothing of this is theirs.
  watch(() => [chat.value?.tenantId, chat.value?.userId, chat.value] as const, ([tenant, user, now], [oldTenant, oldUser, before]) => {
    if (now === before && (tenant !== oldTenant || user !== oldUser)) drop()
  }, { flush: 'sync' })

  return { phase, chat, here, elsewhere, seconds, longest, levels, problem, kept, busy, start, finish, retry, drop, attach }
})
