/** What every mascot can do: say hello, work, be sad, be petted. */
import { bump, clamp, hold, shake, span, type Act, type Rig } from './rig'

/** Waves the paw, wing or fin on its right, head to the side. */
export const greet: Act = (r, p) => {
  const up = hold(p, 0, 0.18, 0.78, 1), swing = Math.sin(p * 34) * 0.32 * up
  if (r.legs.length > 2) { r.arm(-1, 0.25 * up + swing * 0.5, 1.75 * up); r.lean(-0.1 * up) }
  else r.arm(-1, 2.1 * up + swing)
  r.tilt(0.16 * up)
  r.nod(-0.06 * up)
  r.hop(bump(p, 0.02, 0.24) * 0.16)
  r.wag(shake(p, 5) * 0.7)
  r.shut(hold(p, 0.42, 0.48, 0.66, 0.72))
}

/** Types on a small laptop. `on` runs from 0 to 1 as it starts and back as it stops. */
export function work(r: Rig, t: number, on: number) {
  if (on <= 0.001) return
  const laptop = r.show('laptop')
  laptop.scale.multiplyScalar(on)
  // Reads for a moment, then types on.
  const reads = clamp(Math.sin(t * 0.9) * 3 - 1.6), types = on * (1 - reads)
  const beat = Math.sin(t * 15)
  r.arm(-1, -0.12 * on, 0.95 * on + beat * 0.16 * types)
  r.arm(1, -0.12 * on, 0.95 * on - beat * 0.16 * types)
  r.nod((0.16 - reads * 0.1) * on + Math.sin(t * 7.5) * 0.025 * types)
  r.tilt(reads * 0.14 * on)
  r.look(Math.sin(t * 0.7) * 0.12 * on)
  r.hop(Math.abs(Math.sin(t * 7.5)) * 0.012 * types)
}

export const sad: Act = (r, p) => {
  const low = hold(p, 0, 0.25, 0.8, 1)
  r.nod(0.34 * low)
  r.tilt(0.1 * low)
  r.perk(0.5 * low)
  r.arms(-0.25 * low, 0.12 * low)
  r.squash(0.07 * low + shake(p, 2, 0.25, 0.8) * 0.02)
  r.wag(0, -0.5 * low)
  r.shut(0.62 * low)
  const tear = r.show('tear'), q = span(p, 0.32, 0.62)
  tear.position.y -= q * 0.34
  tear.scale.multiplyScalar(Math.max(0.001, bump(p, 0.28, 0.66)))
}

/** Leans into a hand that strokes it. */
export const petted: Act = (r, p) => {
  const on = hold(p, 0, 0.15, 0.8, 1)
  r.shut(on)
  r.tilt(shake(p, 2) * 0.22)
  r.look(shake(p, 2) * 0.2)
  r.squash(0.05 * on + shake(p, 4) * 0.02)
  r.wag(shake(p, 4) * 0.8)
  r.perk(-0.15 * on)
  r.burst('hearts', p, { y: 1.35, z: 0.45, wide: 0.75, up: 0.75, fall: 0.1 })
}

/** Looks about: when a mascot has nothing else to do. */
export const glance: Act = (r, p) => {
  r.look(shake(p, 1) * 0.5)
  r.tilt(shake(p, 1) * 0.08)
  r.nod(-bump(p, 0.3, 0.7) * 0.06)
}

export const seconds = { greet: 1.9, sad: 2.4, petted: 1.7 }

/** Things every mascot carries, out of sight. */
export function pack(r: Rig) {
  const laptop = r.box.laptop('#e7ebf3')
  laptop.rotation.y = Math.PI
  laptop.scale.setScalar(1.12)
  const star = r.box.star('#ffb938', 0.055)
  star.position.set(0, 0.2, -0.24)
  star.rotation.set(-0.25, Math.PI, 0)
  laptop.add(star)
  // In front of whoever sits there: what flies has it in the air.
  laptop.position.set(r.root.rotation.y * 0.3, r.floats ? 0.3 : 0.06, 0.62)
  r.prop('laptop', laptop, r.box.root)
  r.bits('hearts', 5, () => r.box.heart('#ff6b8b', 0.06))
  const tear = r.box.ball('#7ccbff', 0.034, 0.052, 0.034, { rough: 0.2 })
  tear.position.set(r.skull[0] * 0.5, r.faceY - 0.06, r.skull[2] * 0.95)
  r.prop('tear', tear, r.head)
}
