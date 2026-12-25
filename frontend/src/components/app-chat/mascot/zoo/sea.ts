/** Those that live in the water, or at its edge. */
import { Shape, type Object3D } from 'three'
import {
  at, bump, cheeks, clamp, ease, eyes, face, grin, group, hold, hopping, shake, skull, smile, span, TAU, turn, type Mascot, type Rig,
} from '../rig'

const INK = '#2f2530'

/** A pool on the ground. What is below it is out of sight. */
function pool(r: Rig, color = '#7fd0f5') {
  const { box } = r
  const water = group(at(box.rod(color, 0.98, 0.03, 0.98, { rough: 0.12, opacity: 0.86 }), 0, 0.015), ...[0.62, 0.86].map(s => turn(at(box.ring('#d8f4ff', s, 0.012), 0, 0.035), Math.PI / 2)))
  water.scale.z = 0.62
  r.part('pool', water, r.root)
  r.bits('drops', 9, () => box.ball('#a6e2ff', 0.035, 0.055, 0.035, { rough: 0.2 }))
}
const rings = (r: Rig, p: number, pace: number, much = 1) => {
  r.parts.pool!.children.slice(1).forEach((ring, i) => ring.scale.multiplyScalar(1 + Math.sin(p * pace * 9 + i * 2) * 0.06 * much * bump(p)))
}

/** Stands up out of the pool, belly to the viewer, its tail looking out behind it. */
function swimmer(r: Rig, { color, belly, w = 0.4, h = 0.66, fin = color, fluke = 'flat' as 'flat' | 'tall', pose = [0.66, 0.42] as [number, number] }:
  { color: string; belly: string; w?: number; h?: number; fin?: string; fluke?: 'flat' | 'tall'; pose?: [number, number] }) {
  const { box } = r
  pool(r)
  r.body.add(at(box.ball(color, w, h, w * 0.9), 0, 0.42), at(box.ball(belly, w * 0.78, h * 0.86, w * 0.5), 0, 0.38, w * 0.52))
  at(r.neck, 0, 0.72)
  at(r.head, 0, 0.2)
  for (const [s, hinge] of [[-1, r.armL], [1, r.armR]] as const) {
    at(hinge, s * w * 0.86, 0.56, 0.06)
    hinge.rotation.z = s * 0.75
    hinge.add(at(box.ball(fin, 0.075, 0.24, 0.12), 0, -0.2))
  }
  // The tail comes up out of the water on the right.
  const stalk = at(group(turn(at(box.pill(color, 0.085, 0.3), 0, 0.1), 0, 0, 0)), pose[0], 0, -0.3)
  const tip = at(group(), 0, 0.3)
  for (const s of [-1, 1]) tip.add(turn(at(box.ball(fin, 0.09, 0.2, 0.045), s * (fluke === 'flat' ? 0.13 : 0.05), fluke === 'flat' ? 0.08 : s * 0.13 + 0.06), 0, 0, fluke === 'flat' ? -s * 0.95 : -0.5 + s * -0.35))
  stalk.add(tip)
  stalk.rotation.z = -pose[1]
  r.root.add(stalk)
  r.tail.push(stalk, tip)
}
/** Under the water and up again. */
const dive = (r: Rig, deep: number) => { r.body.position.y -= 1.75 * deep }

export const dolphin: Mascot = {
  build(r) {
    const { box } = r, coat = '#36b1f7'
    swimmer(r, { color: coat, belly: '#d9f3ff', w: 0.36, fin: '#1f93e0' })
    skull(r, coat, [0.38, 0.36, 0.36])
    r.head.add(at(box.ball('#d9f3ff', 0.31, 0.24, 0.31), 0, -0.14, 0.075))
    eyes(r, { yaw: 0.62, pitch: 0.06 })
    r.head.add(turn(at(box.ball(coat, 0.15, 0.085, 0.25), 0, -0.05, 0.42), 0.1))
    r.part('jaw', at(group(at(box.ball('#d9f3ff', 0.125, 0.06, 0.21), 0, -0.02, 0.14)), 0, -0.1, 0.26), r.head)
    cheeks(r, '#ff9fb8', 0.86, -0.14)
    r.body.add(turn(at(box.rod('#1f93e0', 0.13, 0.28, 0.01), 0, 0.7, -0.38), -0.9))
  },
  // Leaps out in an arc, dives and comes up.
  enter(r, p) {
    const q = clamp(p / 0.5), air = q < 1
    if (air) {
      r.body.position.x += 1.3 - 1.3 * q
      r.body.position.y += Math.sin(q * Math.PI) * 1.75 - 1.15
      r.body.rotation.z += -0.9 + q * 2.4
      r.arms(0.5)
    } else dive(r, 1 - span(p, 0.62, 0.84))
    r.tail[0]!.visible = !air && p > 0.7
    r.parts.pool!.scale.multiplyScalar(Math.max(0.001, span(p, 0, 0.14)))
    rings(r, p, 5, 2)
    r.burst('drops', clamp((p - 0.42) / 0.26), { y: 0.1, z: 0.2, wide: 1.2, up: 1.3, fall: 1.4 })
    r.nod(-0.2 * bump(p, 0.78, 1))
  },
  // Nods and chatters.
  idle(r, p) {
    const on = hold(p, 0, 0.1, 0.8, 0.96)
    r.nod(Math.sin(p * 30) * 0.24 * on)
    r.parts.jaw!.rotation.x += Math.max(0, Math.sin(p * 60)) * 0.4 * on
    r.arms(0.3 * on)
    rings(r, p, 3)
  },
  // Walks on its tail.
  happy(r, p) {
    const on = hold(p, 0, 0.2, 0.8, 1)
    r.body.position.y += (0.3 + Math.sin(p * 50) * 0.05) * on
    r.move(Math.sin(p * TAU) * 0.3 * on)
    r.body.rotation.z += Math.sin(p * 50) * 0.13 * on
    r.arms((0.9 + Math.sin(p * 50) * 0.4) * on)
    r.parts.jaw!.rotation.x += 0.32 * on
    r.tail[0]!.scale.multiplyScalar(Math.max(0.01, 1 - on))
    r.burst('drops', (p * 3) % 1 * (on > 0.5 ? 1 : 0), { y: 0.08, z: 0.3, wide: 1.0, up: 0.6, fall: 0.8 })
    rings(r, p, 6, 2)
  },
}

export const shark: Mascot = {
  build(r) {
    const { box } = r, coat = '#8f99a8'
    swimmer(r, { color: coat, belly: '#eef2f7', w: 0.4, fin: '#727d8e', fluke: 'tall' })
    skull(r, coat, [0.42, 0.37, 0.4])
    r.head.add(at(box.ball('#eef2f7', 0.35, 0.26, 0.345), 0, -0.13, 0.085))
    eyes(r, { yaw: 0.52, pitch: 0.12 })
    r.head.add(turn(at(box.ball(coat, 0.2, 0.13, 0.26), 0, 0.04, 0.34), 0.06))
    const mouth = group(box.ball('#7a1f3d', 0.17, 0.09, 0.05), ...[-2, -1, 0, 1, 2].flatMap(i => [turn(at(box.rod('#ffffff', 0.026, 0.06, 0.002), i * 0.055, 0.045 - Math.abs(i) * 0.012, 0.045), Math.PI), at(box.rod('#ffffff', 0.024, 0.05, 0.002), i * 0.05, -0.045 + Math.abs(i) * 0.012, 0.045)]))
    r.part('mouth', face(r, mouth, 0, -0.5, 1.1), r.head)
    for (const s of [-1, 1]) for (const i of [0, 1, 2]) r.body.add(turn(at(box.pill('#5d6777', 0.01, 0.1), s * (0.37 - i * 0.012), 0.72 - i * 0.075, 0.12 + i * 0.03), 0, 0, s * 0.3))
    r.prop('fin', at(turn(box.cookie('#727d8e', finShape(), 0.06), 0, 0), 0, 0, 0.1))
  },
  // First only a fin going round, then the head comes up.
  enter(r, p) {
    const fin = r.show('fin'), q = clamp(p / 0.58), a = q * TAU * 1.15 - 0.5
    fin.position.set(Math.cos(a) * 0.66, -0.5 * (1 - span(p, 0, 0.12)) - 0.6 * span(p, 0.5, 0.6), Math.sin(a) * 0.34)
    fin.rotation.y = -a - Math.PI / 2
    fin.visible = p < 0.6
    dive(r, 1 - span(p, 0.58, 0.8))
    r.tail[0]!.scale.multiplyScalar(Math.max(0.01, span(p, 0.7, 0.86)))
    r.parts.pool!.scale.multiplyScalar(Math.max(0.001, span(p, 0, 0.12)))
    r.burst('drops', clamp((p - 0.6) / 0.34), { y: 0.1, z: 0.3, wide: 1.1, up: 1.1, fall: 1.2 })
    r.parts.mouth!.scale.y *= 1 + bump(p, 0.78, 1) * 0.8
    rings(r, p, 6, 2)
  },
  // A toothy grin.
  idle(r, p) {
    const on = hold(p, 0, 0.18, 0.82, 1)
    r.parts.mouth!.scale.multiplyScalar(1 + 0.42 * on)
    r.tilt(0.2 * on)
    r.look(shake(p, 1) * 0.4)
    r.shut(hold(p, 0.36, 0.42, 0.6, 0.66) * 0.8)
    r.wag(shake(p, 3) * 0.6)
    rings(r, p, 3)
  },
  // A barrel roll and a splash.
  happy(r, p) {
    const air = bump(p, 0.1, 0.7)
    r.body.position.y += air * 0.62
    r.body.rotation.y += ease((p - 0.1) / 0.6) * TAU * 2
    r.arms(0.8 * air)
    r.parts.mouth!.scale.y *= 1 + 0.6 * hold(p, 0.1, 0.2, 0.8, 1)
    r.burst('drops', clamp((p - 0.62) / 0.36), { y: 0.08, z: 0.3, wide: 1.4, up: 1.5, fall: 1.5 })
    r.squash(bump(p, 0.68, 0.88) * 0.16)
    rings(r, p, 6, 2)
  },
  time: [2.8, 2.2, 1.9],
}

export const whale: Mascot = {
  build(r) {
    const { box } = r, coat = '#4db4f5'
    swimmer(r, { color: coat, belly: '#e2f5ff', w: 0.5, h: 0.56, fin: '#2f97e0', pose: [0.82, 0.35] })
    r.neck.position.y = 0.58
    skull(r, coat, [0.55, 0.42, 0.46])
    r.head.add(at(box.ball('#e2f5ff', 0.49, 0.34, 0.42), 0, -0.12, 0.075))
    for (const x of [-0.24, -0.12, 0, 0.12, 0.24]) r.body.add(at(box.pill('#b9e2fa', 0.01, 0.3), x, 0.34, 0.47 - Math.abs(x) * 0.22))
    eyes(r, { yaw: 0.72, pitch: -0.02 })
    smile(r, -0.2, 0.06, INK, 1.08)
    cheeks(r, '#ff9fb8', 0.92, -0.26)
    const jet = group(at(box.pill('#bfe9ff', 0.035, 0.22, { rough: 0.2 }), 0, 0.12), ...[-1, 1].map(s => turn(at(box.ball('#bfe9ff', 0.05, 0.15, 0.045, { rough: 0.2 }), s * 0.12, 0.33), 0, 0, s * 0.95)))
    r.prop('jet', at(jet, 0, 0.4, 0), r.head)
  },
  // The water swells, then it slowly rises.
  enter(r, p) {
    r.parts.pool!.scale.multiplyScalar(Math.max(0.001, span(p, 0, 0.16) * (1 + bump(p, 0.2, 0.6) * 0.16)))
    dive(r, 1 - span(p, 0.2, 0.74))
    r.nod(-0.36 * (1 - span(p, 0.6, 0.84)))
    r.tail[0]!.scale.multiplyScalar(Math.max(0.01, span(p, 0.62, 0.8)))
    r.show('jet').scale.set(1, Math.max(0.001, bump(p, 0.68, 0.98) * 1.2), 1)
    r.burst('drops', clamp((p - 0.36) / 0.4), { y: 0.1, z: 0.4, wide: 1.2, up: 0.6, fall: 0.8 })
    rings(r, p, 4, 2)
  },
  // Little puffs from its spout.
  idle(r, p) {
    const puff = bump(p, 0.12, 0.34) + bump(p, 0.44, 0.66)
    r.show('jet').scale.set(0.6 + puff * 0.2, Math.max(0.001, puff * 0.62), 0.6 + puff * 0.2)
    r.nod(-0.12 * puff + 0.06 * bump(p))
    r.squash(-0.04 * puff + 0.02 * bump(p))
    r.shut(hold(p, 0.66, 0.74, 0.88, 0.96))
    r.wag(shake(p, 1.5) * 0.4)
    rings(r, p, 2)
  },
  // A full fountain and a slap of the tail.
  happy(r, p) {
    const on = hold(p, 0.05, 0.24, 0.74, 0.92)
    r.show('jet').scale.set(1.1 * Math.min(1, on + 0.2), Math.max(0.001, on * (1.35 + Math.sin(p * 60) * 0.12)), 1.1)
    r.arms(0.8 * on + Math.sin(p * 30) * 0.2 * on)
    r.tail[0]!.rotation.z += -0.9 * hopping(clamp((p - 0.2) / 0.6), 3)
    r.burst('drops', clamp((p - 0.28) / 0.6), { x: 0.5, y: 0.1, z: 0.1, wide: 0.9, up: 1.0, fall: 1.0 })
    r.nod(-0.18 * on)
    r.shut(hold(p, 0.3, 0.4, 0.68, 0.76))
    rings(r, p, 6, 2)
  },
  time: [2.8, 2.4, 2.1],
}

export const crab: Mascot = {
  build(r) {
    const { box } = r, coat = '#f5275c', light = '#ff5a80'
    r.body.add(at(box.ball(coat, 0.52, 0.36, 0.4), 0, 0.52))
    at(r.neck, 0, 0.52)
    at(r.head, 0, 0.02)
    r.skull = [0.52, 0.36, 0.4]
    for (const s of [-1, 1]) {
      const stalk = group(at(box.pill(light, 0.035, 0.18), 0, 0.1), at(box.ball('#ffffff', 0.09), 0, 0.25))
      const eye = box.eye(INK, 0.05, 0.066)
      stalk.add(at(group(eye), 0, 0.25, 0.07))
      r.eyes.push(eye)
      at(stalk, s * 0.17, 0.3, 0.12)
      stalk.rotation.z = -s * 0.12
      r.ears.push(stalk)
      r.head.add(stalk)
    }
    grin(r, -0.12, 0.11, { out: 1.0 })
    cheeks(r, '#ff9fb8', 0.62, -0.06, 0.055)
    for (const [s, hinge] of [[-1, r.armL], [1, r.armR]] as const) {
      at(hinge, s * 0.44, 0.62, 0.12)
      hinge.rotation.z = s * 1.9
      hinge.add(at(box.pill(coat, 0.06, 0.16), 0, -0.12))
      // The claw: two fingers that can snap.
      const claw = at(group(at(box.ball(coat, 0.13, 0.12, 0.09), 0, -0.05)), 0, -0.28)
      const a = at(group(at(box.ball(light, 0.055, 0.14, 0.06), 0, -0.1)), -0.06, -0.12), b = at(group(at(box.ball(light, 0.045, 0.12, 0.055), 0, -0.09)), 0.07, -0.12)
      a.rotation.z = -0.2
      b.rotation.z = 0.35
      claw.add(a, b)
      claw.scale.setScalar(1.5)
      hinge.add(claw)
      r.parts[s < 0 ? 'clawL' : 'clawR'] = b
      for (const i of [0, 1, 2]) {
        const leg = at(group(turn(at(box.pill(coat, 0.035, 0.14), s * 0.09, 0.03), 0, 0, s * 1.15), turn(at(box.pill(light, 0.028, 0.16), s * 0.22, -0.09), 0, 0, s * 0.3)), s * (0.4 - i * 0.05), 0.33, 0.18 - i * 0.2)
        leg.rotation.y = s * (i - 1) * 0.4
        r.legs.push(leg)
        r.body.add(leg)
      }
    }
    r.bits('bubbles', 5, () => box.ball('#c8f0ff', 0.055, 0.055, 0.055, { opacity: 0.6, rough: 0.1 }))
  },
  // Comes in sideways, of course.
  enter(r, p) {
    const q = clamp(p / 0.7), left = (1 - ease(q))
    r.move(1.85 * left)
    r.size(0.6 + 0.4 * q)
    scuttle(r, p * 46, 1 - span(p, 0.62, 0.74))
    r.arms(0.25 * Math.sin(p * 20) * (1 - q))
    snap(r, bump(p, 0.74, 0.84) + bump(p, 0.86, 0.96))
    r.arms(0.4 * bump(p, 0.7, 1))
  },
  // Blows bubbles.
  idle(r, p) {
    r.burst('bubbles', clamp((p - 0.1) / 0.8), { y: 0.55, z: 0.55, wide: 0.6, up: 1.1, fall: 0 })
    r.squash(shake(p, 3) * 0.04)
    r.ears[0]!.rotation.z += shake(p, 2) * 0.3
    r.ears[1]!.rotation.z += shake(p, 2.5) * 0.3
  },
  // Snaps its claws and dances from side to side.
  happy(r, p) {
    const on = hold(p, 0, 0.12, 0.86, 1)
    r.move(Math.sin(p * 13) * 0.3 * on)
    scuttle(r, p * 40, on)
    r.arms(0.45 * on)
    snap(r, Math.max(0, Math.sin(p * 40)) * on)
    r.body.rotation.z += Math.sin(p * 13) * 0.12 * on
    r.hop(hopping(p, 6) * 0.05)
  },
}
function scuttle(r: Rig, phase: number, on: number) {
  r.legs.forEach((leg, i) => { leg.rotation.z += Math.sin(phase + (i % 3) * 2.1 + (i > 2 ? 1 : 0)) * 0.3 * on; leg.position.y += Math.max(0, Math.cos(phase + (i % 3) * 2.1)) * 0.03 * on })
  r.hop(Math.abs(Math.sin(phase)) * 0.02 * on)
}
function snap(r: Rig, on: number) {
  r.parts.clawL!.rotation.z += 0.6 * on
  r.parts.clawR!.rotation.z += 0.6 * on
}

export const octopus: Mascot = {
  build(r) {
    const { box } = r, coat = '#ff9a5c', deep = '#ff5f7a'
    at(r.neck, 0, 0.5)
    at(r.head, 0, 0.42)
    skull(r, coat, [0.5, 0.52, 0.46])
    r.body.add(at(box.ball(deep, 0.4, 0.2, 0.36), 0, 0.42))
    eyes(r, { yaw: 0.52, pitch: -0.36, w: 0.066, h: 0.1 })
    smile(r, -0.62, 0.042, INK, 1.02)
    cheeks(r, '#ff6f7d', 0.86, -0.52)
    // Patches that light up one after the other.
    for (const [i, [yaw, pitch]] of ([[-0.5, 0.5], [0.3, 0.74], [0.66, 0.36], [-0.05, 0.3]] as const).entries()) r.part(`spot${i}`, face(r, box.ball(['#8b7bf0', '#4cc3ff', '#ffd23f', '#5fd39a'][i]!, 0.085, 0.075, 0.02), yaw, pitch, 0.985), r.head)
    for (let i = 0; i < 4; i++) r.parts[`spot${i}`]!.scale.multiplyScalar(0.001)
    // Eight arms round the body; the two in front of the sides are its hands.
    for (let i = 0; i < 8; i++) {
      const a = (i / 8) * TAU + TAU / 16, hand = i === 1 || i === 6
      const root = at(group(), Math.sin(a) * 0.3, 0.4, Math.cos(a) * 0.27)
      root.rotation.set(0, a, 0)
      let parent: Object3D = root
      for (const [k, w] of [0.095, 0.08, 0.065, 0.05].entries()) {
        const joint = group(at(box.pill(k > 1 ? '#ff7f92' : deep, w, 0.1), 0, -0.06))
        if (k) at(joint, 0, -0.13)
        joint.rotation.x = k ? (k === 1 ? -0.5 : 0.62 + k * 0.2) * -1 : -0.72
        parent.add(joint)
        parent = joint
      }
      if (hand) {
        const hinge = i === 1 ? r.armR : r.armL
        at(hinge, Math.sin(a) * 0.34, 0.46, Math.cos(a) * 0.3)
        root.position.set(0, 0, 0)
        hinge.add(root)
      } else { r.legs.push(root); r.body.add(root) }
    }
  },
  // Pulls itself up over the edge.
  enter(r, p) {
    const up = 0.35 * span(p, 0.1, 0.3) + 0.65 * span(p, 0.4, 0.68)
    r.body.position.y -= 1.6 * (1 - up)
    const reach = 1 - span(p, 0.62, 0.82)
    r.arms(1.9 * reach + Math.sin(p * 20) * 0.1 * reach)
    r.look(shake(p, 1, 0.2, 0.5) * 0.8)
    r.squash(bump(p, 0.66, 0.86) * 0.22)
    r.legs.forEach((leg, i) => { leg.rotation.y += Math.sin(p * 24 + i) * 0.25 * (1 - span(p, 0.8, 1)) })
  },
  // Its patches change color.
  idle(r, p) {
    for (let i = 0; i < 4; i++) r.parts[`spot${i}`]!.scale.multiplyScalar(1 + 999 * hold(p, 0.08 + i * 0.12, 0.22 + i * 0.12, 0.6 + i * 0.08, 0.72 + i * 0.08))
    r.squash(shake(p, 2) * 0.05)
    r.legs.forEach((leg, i) => { leg.rotation.y += shake(p, 2) * 0.2 * (i % 2 ? 1 : -1) })
    r.tilt(shake(p, 1) * 0.1)
  },
  // All arms up, and round it goes.
  happy(r, p) {
    const on = hold(p, 0, 0.2, 0.78, 1)
    r.spin(ease((p - 0.1) / 0.76) * TAU * 2)
    r.hop(0.36 * on)
    r.arms(1.6 * on)
    r.legs.forEach((leg, i) => { leg.rotation.order = 'YXZ'; leg.rotation.x -= (0.75 + Math.sin(p * 24 + i) * 0.15) * on })
    r.squash(bump(p, 0.86, 1) * 0.14)
  },
}
/** A fin as it cuts through the water. */
function finShape() {
  const s = new Shape()
  s.moveTo(-0.2, 0)
  s.quadraticCurveTo(-0.08, 0.34, 0.2, 0.42)
  s.quadraticCurveTo(0.1, 0.2, 0.2, 0)
  s.closePath()
  return s
}
