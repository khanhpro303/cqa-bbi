/** What the speech recognition hears: one channel, 16,000 samples a second. */
export const VOICE_RATE = 16000

/** This browser can record; without https, or inside some apps, it cannot. */
export const canRecord = () =>
  typeof navigator !== 'undefined' && !!navigator.mediaDevices?.getUserMedia && typeof MediaRecorder !== 'undefined' && typeof OfflineAudioContext !== 'undefined'

/** The first way to pack sound that this browser knows; its own choice when it knows none of them. */
export const recordingType = () => ['audio/webm;codecs=opus', 'audio/mp4', 'audio/ogg;codecs=opus'].find(type => MediaRecorder.isTypeSupported?.(type))

/** Why the microphone was not given, as a code (apc_err_…). */
export function microphoneProblem(error: unknown): string {
  const name = (error as { name?: string } | undefined)?.name
  if (name === 'NotAllowedError' || name === 'SecurityError') return 'voice_denied'
  if (name === 'NotFoundError' || name === 'OverconstrainedError') return 'voice_no_mic'
  if (name === 'NotReadableError' || name === 'AbortError') return 'voice_in_use'
  return 'voice_unsupported'
}

/** Unpacks what the browser recorded: the browser knows its own format, so the server needs no decoder for each. */
export async function samplesOf(recording: Blob): Promise<Float32Array> {
  // Decoding brings the sound to the rate of the context.
  const sound = await new OfflineAudioContext(1, 1, VOICE_RATE).decodeAudioData(await recording.arrayBuffer())
  const one = new Float32Array(sound.length)
  for (let c = 0; c < sound.numberOfChannels; c++) {
    const channel = sound.getChannelData(c)
    for (let i = 0; i < one.length; i++) one[i]! += channel[i]! / sound.numberOfChannels
  }
  return one
}

/** A WAV file of the samples, 16 bits each. */
export function wavOf(samples: Float32Array): ArrayBuffer {
  const file = new ArrayBuffer(44 + samples.length * 2)
  const view = new DataView(file)
  const word = (at: number, text: string) => { for (let i = 0; i < text.length; i++) view.setUint8(at + i, text.charCodeAt(i)) }
  word(0, 'RIFF'); view.setUint32(4, file.byteLength - 8, true); word(8, 'WAVE')
  word(12, 'fmt '); view.setUint32(16, 16, true)
  view.setUint16(20, 1, true); view.setUint16(22, 1, true) // PCM, one channel
  view.setUint32(24, VOICE_RATE, true); view.setUint32(28, VOICE_RATE * 2, true)
  view.setUint16(32, 2, true); view.setUint16(34, 16, true)
  word(36, 'data'); view.setUint32(40, samples.length * 2, true)
  for (let i = 0; i < samples.length; i++) {
    const s = Math.max(-1, Math.min(1, samples[i]!))
    view.setInt16(44 + i * 2, s < 0 ? s * 0x8000 : s * 0x7FFF, true)
  }
  return file
}
