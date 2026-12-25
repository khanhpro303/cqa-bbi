/**
 * The body of a 3D mascot, built from the same clay shapes as the scenes beside
 * the module titles (module-hero/kit.ts). A mascot stands on the ground (y = 0),
 * looks at the viewer (+z) and is about 1.7 high. Acts bend its joints; before
 * every picture the joints go back to rest, so an act leaves nothing behind.
 */
import { Euler, Group, Mesh, Object3D, SphereGeometry, Vector3 } from 'three'
import { at, clamp, ease, group, TAU, Toybox, turn, type Actor } from '../../module-hero/kit'

export { at, clamp, ease, group, TAU, turn }

/** An act at p, from 0 to 1. It starts and ends at rest. */
export type Act = (r: Rig, p: number) => void
/** An entrance ends at rest; before it the mascot is out of sight. */
export interface Mascot {
  build: (r: Rig) => void
  enter: Act
  idle: Act
  happy: Act
  /** Seconds of enter, idle and happy. */
  time?: [number, number, number]
}

// ---------- Curves ----------
/** 0 to 1 between two moments, smoothly. */
export const span = (p: number, from: number, to: number) => ease((p - from) / (to - from))
/** 0 to 1 and back between two moments. */
export const bump = (p: number, from = 0, to = 1) => Math.sin(Math.PI * clamp((p - from) / (to - from)))
/** Rises, stays, and falls again. */
export const hold = (p: number, a: number, b: number, c: number, d: number) => span(p, a, b) * (1 - span(p, c, d))
/** A swing that dies out at both ends. */
export const shake = (p: number, times: number, from = 0, to = 1) => {
  const q = clamp((p - from) / (to - from))
  return Math.sin(q * TAU * times) * Math.sin(Math.PI * q)
}

type Three = [number, number, number]
const INK = '#2f2530'

export class Rig {
  readonly box = new Toybox()
  /** Stands on the ground; acts move it about. */
  readonly root = group()
  /** Squashes and leans from the ground up. */
  readonly body = group()
  neck = group()
  head = group()
  /** Arms, wings, fins or front paws. L is on the left of the picture; all hang down. */
  armL = group()
  armR = group()
  /** Front ones first. */
  legs: Group[] = []
  /** From the body to the tip. */
  readonly tail: Group[] = []
  readonly ears: Group[] = []
  readonly eyes: Object3D[] = []
  /** What only this mascot has, by name. */
  readonly parts: Record<string, Object3D> = {}
  /** Out of sight until an act shows them. */
  readonly props: Record<string, Object3D> = {}
  /** Half the size of the skull, to put a face on it. */
  skull: Three = [0.5, 0.46, 0.44]
  /** Where the middle of the face is, seen from the head. */
  faceY = 0
  /** A ready-made person: it breathes and blinks by itself. */
  person: Actor | null = null
  /** It hangs in the air: breathing moves it up and down. */
  floats = false
  private readonly rest = new Map<Object3D, { p: Vector3; r: Euler; s: Vector3; visible: boolean }>()
  private shutting = 0
  readonly mascot: Mascot

  /** `pack` adds what every mascot carries. */
  constructor(mascot: Mascot, pack?: (r: Rig) => void) {
    this.mascot = mascot
    this.body.add(this.neck, this.armL, this.armR)
    this.neck.add(this.head)
    this.root.add(this.body)
    this.box.root.add(this.root)
    mascot.build(this)
    pack?.(this)
    for (const prop of Object.values(this.props)) prop.visible = false
    this.box.root.traverse(o => { this.rest.set(o, { p: o.position.clone(), r: o.rotation.clone(), s: o.scale.clone(), visible: o.visible }) })
  }

  /** Everything back to its place. */
  reset() {
    for (const [o, { p, r, s, visible }] of this.rest) {
      o.position.copy(p)
      o.rotation.copy(r)
      o.scale.copy(s)
      o.visible = visible
    }
    this.shutting = 0
  }

  /** One picture: breathing and a blink under the act. */
  pose(t: number, dt = 0, act?: Act, p = 0) {
    this.reset()
    const breath = Math.sin(t * 2.1)
    if (this.floats) this.root.position.y += breath * 0.035
    else { this.body.scale.y *= 1 + breath * 0.01; this.body.scale.x *= 1 - breath * 0.006 }
    act?.(this, clamp(p))
    // Shrunk to a line it is still a line: out of sight with it.
    for (const prop of Object.values(this.props)) if (Math.min(prop.scale.x, prop.scale.y, prop.scale.z) < 0.004) prop.visible = false
    const beat = t % 4.3
    const shut = Math.max(this.shutting, beat < 0.16 ? Math.sin((beat / 0.16) * Math.PI) : 0)
    for (const eye of this.eyes) eye.scale.y *= Math.max(0.1, 1 - shut * 0.9)
    if (this.person) { this.person.shut = shut; this.person.tick(t, dt) }
  }

  // ---------- Moves: small words the acts are written with ----------
  arms(out: number, forward = 0) { this.arm(-1, out, forward); this.arm(1, out, forward) }
  /** One arm: up sideways, and swung forward. side -1 is the left of the picture. */
  arm(side: number, out: number, forward = 0) {
    const arm = side < 0 ? this.armL : this.armR
    arm.rotation.z += side * out
    arm.rotation.x -= forward
  }
  nod(a: number) { this.head.rotation.x += a }
  tilt(a: number) { this.head.rotation.z += a }
  look(a: number) { this.neck.rotation.y += a }
  hop(h: number) { this.root.position.y += h }
  move(x: number, z = 0) { this.root.position.x += x; this.root.position.z += z }
  spin(a: number) { this.root.rotation.y += a }
  lean(forward: number, side = 0) { this.body.rotation.x += forward; this.body.rotation.z += side }
  squash(a: number) {
    this.body.scale.y *= 1 - a
    this.body.scale.x *= 1 + a * 0.55
    this.body.scale.z *= 1 + a * 0.55
  }
  /** Turns over around a point `h` above the ground, not around the feet. */
  tumble(forward: number, side: number, h = 0.55) {
    this.body.rotation.x += forward
    this.body.rotation.z += side
    this.body.position.x += h * Math.sin(side)
    this.body.position.y += h * (1 - Math.cos(forward) * Math.cos(side))
    this.body.position.z -= h * Math.sin(forward) * Math.cos(side)
  }
  size(s: number) { this.root.scale.multiplyScalar(Math.max(0.001, s)) }
  shut(v: number) { this.shutting = Math.max(this.shutting, clamp(v)) }
  wag(side: number, up = 0) {
    for (const part of this.tail) { part.rotation.z += side / this.tail.length; part.rotation.x += up / this.tail.length }
  }
  perk(a: number) { for (const ear of this.ears) ear.rotation.x += a }
  /** Walks on the spot; `phase` counts steps. */
  walk(phase: number, stride = 0.6) {
    const s = Math.sin(phase * Math.PI)
    for (const [i, leg] of this.legs.entries()) leg.rotation.x += s * stride * (this.legs.length > 2 ? ((i % 2) === (i >> 1) ? 1 : -1) : i ? 1 : -1)
    this.root.position.y += Math.abs(s) * 0.05
    if (this.legs.length < 4) { this.armL.rotation.x += s * stride * 0.7; this.armR.rotation.x -= s * stride * 0.7 }
    this.body.rotation.z += s * 0.05
  }
  show(name: string) {
    const prop = this.props[name]!
    prop.visible = true
    return prop
  }
  /** Small things thrown out from a point: `p` runs from 0 to 1. */
  burst(name: string, p: number, { x = 0, y = 0.9, z = 0.3, wide = 0.9, up = 0.7, fall = 0.6 } = {}) {
    if (p <= 0 || p >= 1) return
    const all = this.show(name)
    all.position.set(x, y, z)
    for (const [i, bit] of all.children.entries()) {
      const a = (i / all.children.length) * TAU + 0.4, far = 0.55 + ((i * 37) % 10) / 20
      bit.position.set(Math.cos(a) * wide * far * ease(p * 1.4), Math.sin(a) * wide * 0.5 * far * p + up * p - fall * p * p, Math.sin(a * 2) * 0.12)
      bit.rotation.z = p * 3 * (i % 2 ? 1 : -1)
      bit.scale.setScalar(Math.max(0.001, Math.min(1, p * 6) * (1 - span(p, 0.6, 1))))
    }
  }

  // ---------- Building ----------
  /** Something acts can show. It belongs to the ground unless a parent is given. */
  prop(name: string, object: Object3D, parent: Object3D = this.root) {
    this.props[name] = object
    parent.add(object)
    return object
  }
  bits(name: string, count: number, make: (i: number) => Object3D) {
    return this.prop(name, group(...Array.from({ length: count }, (_, i) => group(make(i)))))
  }
  part(name: string, object: Object3D, parent: Object3D = this.body) {
    this.parts[name] = object
    parent.add(object)
    return object
  }

  dispose() { this.box.dispose() }
}

// ---------- Faces ----------
/** Puts something on the skull, by angle from the middle of the face. */
export function face<T extends Object3D>(r: Rig, o: T, yaw: number, pitch: number, out = 1): T {
  const [a, b, c] = r.skull
  at(o, Math.sin(yaw) * Math.cos(pitch) * a * out, r.faceY + Math.sin(pitch) * b * out, Math.cos(yaw) * Math.cos(pitch) * c * out)
  o.rotation.set(-pitch, yaw, 0, 'YXZ')
  r.head.add(o)
  return o
}
export function skull(r: Rig, color: string, size: Three) {
  r.skull = size
  r.head.add(r.box.ball(color, ...size))
}
const sides = [-1, 1]
export function eyes(r: Rig, { yaw = 0.36, pitch = 0.02, w = 0.05, h = 0.088, color = INK, out = 0.975 } = {}) {
  for (const s of sides) {
    const eye = r.box.eye(color, w, h)
    face(r, group(eye), s * yaw, pitch, out)
    r.eyes.push(eye)
  }
}
/** Round eyes with a colored ring, as an owl or a frog has. */
export function wideEyes(r: Rig, ring: string, { yaw = 0.42, pitch = 0.1, size = 0.17, out = 0.9, rim = '' } = {}) {
  for (const s of sides) {
    const pupil = r.box.eye(INK, size * 0.5, size * 0.56)
    const ball = group(at(r.box.ball(ring, size, size, size * 0.5), 0, 0, 0), at(group(pupil), 0, 0, size * 0.46))
    if (rim) ball.add(at(r.box.ball(rim, size * 1.22, size * 1.22, size * 0.42), 0, 0, -size * 0.12))
    face(r, ball, s * yaw, pitch, out)
    r.eyes.push(pupil)
  }
}
export function muzzle(r: Rig, color: string, w = 0.17, h = 0.12, d = 0.1, pitch = -0.36) {
  return face(r, r.box.ball(color, w, h, d), 0, pitch, 0.97)
}
export function nose(r: Rig, color = INK, w = 0.05, h = 0.036, pitch = -0.22, out = 1.17) {
  return face(r, r.box.ball(color, w, h, w * 0.7, { rough: 0.3 }), 0, pitch, out)
}
/** The two little arcs under a nose. */
export function smile(r: Rig, pitch = -0.46, size = 0.045, color = INK, out = 1.17) {
  const arcs = sides.map(s => at(turn(r.box.ring(color, size, size * 0.24, Math.PI), 0, 0, Math.PI), s * size, 0))
  return face(r, group(...arcs), 0, pitch, out)
}
/** A laughing mouth with a tongue. */
export function grin(r: Rig, pitch = -0.42, w = 0.12, { inside = '#7a1f3d', tongue = '#ff6f91', out = 1.0 } = {}) {
  const half = r.box.mesh(new SphereGeometry(1, 20, 12, 0, TAU, Math.PI / 2, Math.PI / 2), inside)
  half.scale.set(w, w * 1.05, w * 0.42)
  return face(r, group(half, at(r.box.ball(tongue, w * 0.6, w * 0.32, w * 0.3), 0, -w * 0.62, w * 0.16)), 0, pitch, out)
}
export function cheeks(r: Rig, color = '#ff9d94', yaw = 0.66, pitch = -0.3, size = 0.062) {
  for (const s of sides) face(r, r.box.ball(color, size, size * 0.6, 0.014, { opacity: 0.72 }), s * yaw, pitch, 0.99)
}
export function whiskers(r: Rig, color = '#6b5a66', pitch = -0.3) {
  for (const s of sides) for (const k of [-1, 0, 1]) face(r, turn(at(group(turn(at(r.box.pill(color, 0.008, 0.17), s * 0.1, k * 0.045), 0, 0, Math.PI / 2 + k * s * 0.16)), 0, 0), 0), s * 0.72, pitch, 1.0)
}

// ---------- Ears: each hangs on its base, so it can flop ----------
function ear(r: Rig, x: number, y: number, z: number, lean: number, ...shapes: Object3D[]) {
  for (const s of sides) {
    const hinge = at(group(...(s < 0 ? shapes : shapes.map(o => o.clone()))), s * x, y, z)
    hinge.rotation.z = -s * lean
    r.head.add(hinge)
    r.ears.push(hinge)
  }
}
export function roundEars(r: Rig, color: string, inner: string, size = 0.17, x = 0.36, y = 0.36, lean = 0.5) {
  ear(r, x, y, -0.02, lean, at(r.box.ball(color, size, size, size * 0.5), 0, size * 0.55), at(r.box.ball(inner, size * 0.62, size * 0.62, size * 0.3), 0, size * 0.55, size * 0.3))
}
export function pointEars(r: Rig, color: string, inner: string, w = 0.17, h = 0.34, x = 0.29, y = 0.3, lean = 0.28, tip = '') {
  const shapes: Object3D[] = [at(r.box.rod(color, w, h, 0.02), 0, h * 0.5), at(r.box.rod(inner, w * 0.6, h * 0.66, 0.012), 0, h * 0.42, w * 0.46)]
  if (tip) shapes.push(at(r.box.rod(tip, w * 0.44, h * 0.42, 0.022), 0, h * 0.82))
  for (const s of shapes) s.scale.z = 0.6
  ear(r, x, y, 0, lean, ...shapes)
}
/** Ears that hang at the side of the head. */
export function flopEars(r: Rig, color: string, w = 0.13, h = 0.24, x = 0.4, y = 0.24, lean = 2.6) {
  ear(r, x, y, 0.04, lean, at(r.box.ball(color, w, h, w * 0.5), 0, h * 0.72))
}
export function longEars(r: Rig, color: string, inner: string) {
  ear(r, 0.17, 0.36, -0.02, 0.16, at(r.box.ball(color, 0.1, 0.32, 0.07), 0, 0.27), at(r.box.ball(inner, 0.055, 0.24, 0.03), 0, 0.27, 0.05))
}

// ---------- Bodies ----------
/** A tail of short pieces, each hanging on the one before. */
export function tail(r: Rig, color: string, { n = 4, from = 0.05, to = 0.05, len = 0.13, pos = [0, 0.35, -0.3] as Three, bend = 0.25, tilt = -2.0, tip = '' } = {}) {
  let parent: Object3D = r.body
  for (let i = 0; i < n; i++) {
    const w = from + ((to - from) * i) / Math.max(1, n - 1)
    const joint = group(at(r.box.pill(tip && i === n - 1 ? tip : color, w, len), 0, len * 0.5))
    if (i) { at(joint, 0, len); joint.rotation.x = bend } else { at(joint, ...pos); joint.rotation.x = tilt }
    parent.add(joint)
    r.tail.push(joint)
    parent = joint
  }
  return parent
}

/** Sits or stands on two legs, a round belly in front. */
export function upright(r: Rig, { color, belly, w = 0.36, h = 0.4, limb = color, paw = limb, arm = 0.1, armLen = 0.2, foot = 0.13, headY = 0.86, legs = limb }:
  { color: string; belly: string; w?: number; h?: number; limb?: string; paw?: string; arm?: number; armLen?: number; foot?: number; headY?: number; legs?: string }) {
  const { box } = r, mid = 0.1 + h
  r.body.add(at(box.ball(color, w, h, w * 0.9), 0, mid), at(box.ball(belly, w * 0.7, h * 0.74, w * 0.42), 0, mid - 0.03, w * 0.56))
  at(r.neck, 0, headY)
  at(r.head, 0, 0.3)
  for (const [s, hinge] of [[-1, r.armL], [1, r.armR]] as const) {
    at(hinge, s * w * 0.8, mid + h * 0.42)
    hinge.rotation.z = s * 0.5
    hinge.add(at(box.pill(limb, arm, armLen), 0, -armLen * 0.6), at(box.ball(paw, arm * 1.08), 0, -armLen * 1.12))
    const leg = at(group(at(box.pill(legs, foot * 0.92, 0.06), 0, -0.05), at(box.ball(paw, foot, foot * 0.62, foot * 1.35), 0, -0.1, 0.07)), s * w * 0.55, 0.18, 0.04)
    r.legs.push(leg)
    r.body.add(leg)
  }
}

/** Stands on four legs, half turned to the viewer; the head looks out of the picture. */
export function quad(r: Rig, { color, belly = color, w = 0.27, h = 0.26, l = 0.4, leg = 0.24, legW = 0.09, limb = color, paw = limb, neckY = 0.72, neckZ = 0.3, turnBy = 0.62 }:
  { color: string; belly?: string; w?: number; h?: number; l?: number; leg?: number; legW?: number; limb?: string; paw?: string; neckY?: number; neckZ?: number; turnBy?: number }) {
  const { box } = r, y = leg + h * 0.8
  // A thick neck, so the head does not float in front of the body.
  r.body.add(turn(at(box.pill(color, w * 0.56, Math.max(0.02, neckY - y)), 0, (neckY + y) / 2 + 0.03, neckZ * 0.72), 0.42))
  r.body.add(at(box.ball(color, w, h, l), 0, y, -0.06), at(box.ball(belly, w * 0.78, h * 0.7, l * 0.8), 0, y - h * 0.36, -0.03))
  r.root.rotation.y = -turnBy
  r.neck.rotation.y = turnBy * 0.8
  at(r.neck, 0, neckY, neckZ)
  at(r.head, 0, 0.26, 0.08)
  for (const z of [0.6, -0.72]) for (const s of [-1, 1]) {
    const hinge = at(group(at(box.pill(limb, legW, leg * 0.62), 0, -leg * 0.42), at(box.ball(paw, legW * 1.12, legW * 0.7, legW * 1.35), 0, -leg * 0.9, legW * 0.3)), s * w * 0.62, leg, z * l * 0.9 - 0.04)
    r.legs.push(hinge)
    r.body.add(hinge)
  }
  // The front paws double as hands.
  r.armL = r.legs[0]!
  r.armR = r.legs[1]!
}

/** A bird: an egg with a head on top, wings at the sides and two bright feet. */
export function bird(r: Rig, { color, belly, w = 0.36, h = 0.44, wing = color, feet = '#ff9a2e', headY = 0.84, wingLen = 0.26, stand = 0.1 }:
  { color: string; belly: string; w?: number; h?: number; wing?: string; feet?: string; headY?: number; wingLen?: number; stand?: number }) {
  const { box } = r, mid = stand + h * 0.96
  r.body.add(at(box.ball(color, w, h, w * 0.92), 0, mid), at(box.ball(belly, w * 0.76, h * 0.8, w * 0.42), 0, mid - 0.04, w * 0.56))
  at(r.neck, 0, headY)
  at(r.head, 0, 0.2)
  for (const [s, hinge] of [[-1, r.armL], [1, r.armR]] as const) {
    at(hinge, s * w * 0.88, mid + h * 0.36)
    hinge.rotation.z = s * 0.22
    hinge.add(at(box.ball(wing, 0.07, wingLen, 0.17), 0, -wingLen * 0.82))
    const foot = at(group(at(box.rod(feet, 0.028, stand + 0.06), 0, -0.02)), s * w * 0.4, stand, 0.02)
    for (const toe of [-0.5, 0, 0.5]) foot.add(turn(at(box.pill(feet, 0.026, 0.09), Math.sin(toe) * 0.07, -stand + 0.03, 0.05 + Math.cos(toe) * 0.05), Math.PI / 2, 0, -toe))
    r.legs.push(foot)
    r.body.add(foot)
  }
}
export function beak(r: Rig, color = '#ff9a2e', w = 0.08, len = 0.15, pitch = -0.12) {
  return face(r, group(turn(at(r.box.rod(color, w, len, 0.012), 0, 0, len * 0.35), Math.PI / 2)), 0, pitch, 0.98)
}

/** A person from the toy box, in the hands of the acts. */
export function person(r: Rig, actor: Actor) {
  r.person = actor
  r.skull = [0.45, 0.41, 0.42]
  r.faceY = 0.36
  r.body.add(actor.root)
  Object.assign(r, { neck: actor.neck, head: actor.head, armL: actor.armL, armR: actor.armR, legs: [actor.legL, actor.legR] })
}

// ---------- Moves many share ----------
/** Comes in from the right, small and turned to where it goes, then faces the viewer. */
export function come(r: Rig, p: number, { from = 1.75, until = 0.72, grow = 0.4, turned = 1.25, depth = -0.5 } = {}) {
  const q = clamp(p / until), left = 1 - (1 - (1 - q) ** 2)
  r.move(from * left, depth * left)
  r.size(grow + (1 - grow) * span(p, 0, until * 0.8))
  r.spin(-turned * (1 - span(p, until * 0.72, Math.min(1, until * 1.18))))
  return q
}
export const hopping = (p: number, times: number) => Math.abs(Math.sin(p * Math.PI * times))

export type { Object3D as Thing }
export { Group, Mesh, Vector3 }
