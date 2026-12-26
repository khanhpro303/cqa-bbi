/** Those that stand on four legs. */
import {
  at, bump, cheeks, clamp, come, ease, eyes, face, flopEars, grin, group, hold, hopping, muzzle, nose, pointEars, quad, roundEars, shake, skull, smile,
  span, tail, TAU, turn, whiskers, type Mascot, type Rig,
} from '../rig'

const INK = '#2f2530'

/** Leaps in from the right in `n` jumps of height `h`. */
function leaps(r: Rig, p: number, n: number, h: number, until = 0.75) {
  const q = come(r, p, { until, turned: 0.9 })
  const air = p < until ? hopping(q, n) : 0
  r.hop(air * h)
  r.squash(p < until ? (1 - air) * 0.16 - air * 0.06 : bump(p, until, until + 0.16) * 0.16)
  return air
}

export const cat: Mascot = {
  build(r) {
    const { box } = r, coat = '#ffb02e'
    quad(r, { color: coat, belly: '#ffe0a3', paw: '#ffe0a3' })
    skull(r, coat, [0.47, 0.4, 0.38])
    pointEars(r, coat, '#ffd08a', 0.17, 0.3, 0.29, 0.25, 0.26)
    eyes(r, { yaw: 0.4, pitch: 0.04 })
    muzzle(r, '#ffd79a', 0.19, 0.12, 0.09, -0.4)
    grin(r, -0.5, 0.1, { out: 1.12 })
    nose(r, '#f9516f', 0.04, 0.03, -0.2, 1.1)
    whiskers(r, '#8a5a2b')
    for (const x of [-0.3, 0, 0.3]) face(r, box.pill('#e8872b', 0.02, x ? 0.07 : 0.11), x, 0.95, 0.99)
    for (const z of [-0.28, -0.1]) r.body.add(turn(at(box.ring('#e8872b', 0.262, 0.018, Math.PI), 0, 0.45, z), 0, 0, 0))
    tail(r, coat, { n: 5, from: 0.055, to: 0.05, pos: [0, 0.5, -0.42], tilt: -0.9, bend: 0.3, tip: '#e8872b' })
  },
  // Drops from above and lands softly.
  enter(r, p) {
    const fall = 1 - ease(p / 0.34) * clamp(p / 0.34)
    r.hop(Math.max(0, fall) * 2.7)
    r.lean(0.3 * fall)
    r.squash(bump(p, 0.32, 0.56) * 0.3)
    r.wag(shake(p, 1.5, 0.3) * 1.1, hold(p, 0, 0.1, 0.4, 0.7) * 1.2)
    r.look(shake(p, 1, 0.55) * 0.4)
  },
  // Licks a paw.
  idle(r, p) {
    const up = hold(p, 0, 0.18, 0.82, 1)
    r.arm(-1, 0.2 * up, 1.7 * up)
    r.look(-0.35 * up)
    r.nod((0.18 + Math.sin(p * 30) * 0.1) * up)
    r.shut(up)
    r.wag(shake(p, 1.5) * 0.9)
  },
  // Rubs its side on the edge, tail curled.
  happy(r, p) {
    const over = hold(p, 0, 0.3, 0.7, 1)
    r.move(0.36 * over)
    r.lean(0, -0.2 * over + shake(p, 3, 0.2, 0.8) * 0.1)
    r.tilt(-0.24 * over)
    r.shut(over)
    r.wag(shake(p, 2) * 1.3, 0.8 * over)
    r.hop(bump(p, 0.78, 1) * 0.12)
  },
}

export const cow: Mascot = {
  build(r) {
    const { box } = r
    quad(r, { color: '#fbf7f8', belly: '#ffe9ea', w: 0.31, h: 0.29, l: 0.44, paw: '#4a3f4d' })
    for (const [x, y, z, s] of [[-0.24, 0.55, 0.06, 0.13], [-0.2, 0.42, -0.3, 0.15], [0.23, 0.5, -0.12, 0.14], [0.1, 0.68, -0.2, 0.13]] as const) r.body.add(at(box.ball('#4a3f4d', s * 0.7, s, s), x, y, z))
    skull(r, '#fbf7f8', [0.38, 0.42, 0.36])
    face(r, box.ball('#4a3f4d', 0.2, 0.24, 0.05), 0.6, 0.42, 0.93)
    for (const s of [-1, 1]) {
      const ear = at(group(turn(at(box.ball(s < 0 ? '#4a3f4d' : '#fbf7f8', 0.17, 0.09, 0.05), s * 0.15, 0), 0, 0, 0), at(box.ball('#ffb3b8', 0.11, 0.05, 0.03), s * 0.15, 0, 0.035)), s * 0.33, 0.2, 0)
      ear.rotation.z = -s * 0.25
      r.head.add(ear, turn(at(box.rod('#d8cfd2', 0.05, 0.16, 0.02), s * 0.18, 0.44, 0), 0, 0, -s * 0.4))
      r.ears.push(ear)
    }
    eyes(r, { yaw: 0.42, pitch: 0.12 })
    r.part('jaw', group(face(r, box.ball('#ffb3b8', 0.27, 0.17, 0.17), 0, -0.5, 0.95), ...[-1, 1].map(s => face(r, box.ball('#e67f8c', 0.035, 0.045, 0.03), s * 0.24, -0.38, 1.36))), r.head)
    r.part('bell', at(group(turn(box.ring('#d8504c', 0.19, 0.03), Math.PI / 2), at(box.rod('#ffcf4d', 0.085, 0.12, 0.045, { rough: 0.32, metal: 0.25 }), 0, -0.1, 0.19), at(box.ball('#c98d1f', 0.03), 0, -0.17, 0.19)), 0, 0.72, 0.26))
    tail(r, '#fbf7f8', { n: 4, from: 0.028, to: 0.026, len: 0.11, pos: [0, 0.56, -0.48], tilt: -2.5, bend: -0.1, tip: '#4a3f4d' })
  },
  // Plods in, bell swinging.
  enter(r, p) {
    come(r, p, { until: 0.86 })
    r.walk(p * 9 * (1 - span(p, 0.75, 0.95)), 0.42 * (1 - span(p, 0.75, 0.95)))
    r.parts.bell!.rotation.z += Math.sin(p * 28) * 0.35 * (1 - p)
    r.nod(Math.sin(p * 28) * 0.07 * (1 - p))
  },
  // Chews, flicks its tail.
  idle(r, p) {
    const on = hold(p, 0, 0.12, 0.88, 1)
    const jaw = r.parts.jaw!
    jaw.position.x += Math.sin(p * 32) * 0.035 * on
    jaw.position.y += Math.cos(p * 32) * 0.018 * on - 0.01 * on
    r.wag(shake(p, 3) * 1.6)
    r.ears[0]!.rotation.z += shake(p, 4, 0.5, 0.75) * 0.4
  },
  // Kicks its hind legs up.
  happy(r, p) {
    for (const [a, b] of [[0.04, 0.46], [0.5, 0.92]] as const) {
      const kick = bump(p, a, b)
      r.lean(0.42 * kick)
      r.hop(0.24 * kick)
      r.legs[2]!.rotation.x += 1.1 * kick
      r.legs[3]!.rotation.x += 1.3 * kick
      r.nod(-0.3 * kick)
    }
    r.parts.bell!.rotation.z += shake(p, 6) * 0.6
    r.wag(shake(p, 4) * 1.4)
  },
  time: [2.4, 2.8, 1.7],
}

export const dinosaur: Mascot = {
  build(r) {
    const { box } = r, skin = '#2fb67c', dark = '#1f8f68'
    quad(r, { color: skin, belly: '#8fe0b8', w: 0.31, h: 0.3, l: 0.42, leg: 0.24, legW: 0.11, limb: dark, neckY: 0.56, neckZ: 0.28 })
    // The neck is a chain, so it can sweep.
    let parent = r.neck
    for (let i = 0; i < 4; i++) {
      const joint = at(group(at(box.pill(skin, 0.15 - i * 0.012, 0.14), 0, 0.09)), 0, i ? 0.19 : 0, 0)
      joint.rotation.x = i ? -0.08 : 0.24
      parent.add(joint)
      r.parts[`neck${i}`] = joint
      parent = joint
    }
    parent.add(at(r.head, 0, 0.24, 0.06))
    skull(r, skin, [0.23, 0.19, 0.25])
    eyes(r, { yaw: 0.62, pitch: 0.24, w: 0.038, h: 0.06 })
    muzzle(r, '#46cf95', 0.17, 0.11, 0.12, -0.25)
    for (const s of [-1, 1]) face(r, box.ball(dark, 0.016), s * 0.22, 0.02, 1.42)
    smile(r, -0.42, 0.045, INK, 1.5)
    cheeks(r, '#ff9d94', 0.8, -0.2, 0.045)
    for (const [x, y, z, s] of [[-0.2, 0.72, -0.05, 0.06], [0.22, 0.66, 0, 0.05], [-0.12, 0.76, -0.25, 0.045], [0.16, 0.74, -0.22, 0.06]] as const) r.body.add(at(box.ball(dark, s, s * 0.7, s), x, y, z))
    tail(r, skin, { n: 5, from: 0.14, to: 0.04, len: 0.15, pos: [0, 0.42, -0.36], tilt: -1.85, bend: 0.2 })
    const leaf = (x: number, y: number, a: number) => turn(at(box.ball('#7cc36a', 0.1, 0.05, 0.02), x, y), 0, 0, a)
    r.prop('twig', turn(at(group(box.pill('#8a6a4a', 0.018, 0.5), leaf(-0.09, 0.05, 0.5), leaf(0.09, -0.04, -0.5), leaf(-0.08, -0.14, 0.4), leaf(0.02, -0.27, 1.5)), -0.42, 1.78, 0.5), 0, 0, -0.5))
  },
  // The long neck comes round the corner first.
  enter(r, p) {
    const peek = hold(p, 0, 0.2, 0.3, 0.55)
    come(r, clamp((p - 0.22) / 0.78), { from: 1.7, until: 0.8, grow: 0.75, turned: 1.1 })
    for (let i = 0; i < 4; i++) r.parts[`neck${i}`]!.rotation.x += peek * 0.34
    r.walk(p * 8, 0.35 * (1 - span(p, 0.7, 0.92)) * span(p, 0.2, 0.35))
    r.look(peek * 0.5)
  },
  // Nibbles a leaf from above.
  idle(r, p) {
    const up = hold(p, 0, 0.25, 0.78, 1)
    for (let i = 0; i < 4; i++) r.parts[`neck${i}`]!.rotation.x -= up * 0.05
    r.head.rotation.x -= 0.45 * up
    r.head.position.y += Math.abs(Math.sin(p * 26)) * 0.05 * hold(p, 0.25, 0.32, 0.7, 0.78)
    const twig = r.show('twig')
    twig.scale.multiplyScalar(Math.max(0.001, hold(p, 0.02, 0.2, 0.62, 0.8)))
    twig.rotation.z += Math.sin(p * 26) * 0.06
    r.shut(hold(p, 0.5, 0.56, 0.7, 0.76))
  },
  // Sweeps its neck about, the tail thumps.
  happy(r, p) {
    for (let i = 0; i < 4; i++) {
      r.parts[`neck${i}`]!.rotation.z += Math.sin(p * TAU * 2 - i * 0.5) * 0.24 * bump(p)
      r.parts[`neck${i}`]!.rotation.x += Math.cos(p * TAU * 2 - i * 0.5) * 0.1 * bump(p)
    }
    r.wag(0, Math.abs(shake(p, 3)) * 0.9)
    r.squash(Math.abs(shake(p, 3)) * 0.06)
    r.shut(hold(p, 0.2, 0.3, 0.7, 0.8))
  },
  time: [2.6, 3, 2.2],
}

export const dog: Mascot = {
  build(r) {
    const { box } = r, coat = '#e0a66c', dark = '#7a4e3a'
    quad(r, { color: coat, belly: '#ffe6c9', paw: '#ffe6c9' })
    skull(r, coat, [0.43, 0.41, 0.38])
    flopEars(r, dark, 0.15, 0.27, 0.37, 0.3, 2.72)
    eyes(r, { yaw: 0.4, pitch: 0.08 })
    muzzle(r, '#ffe6c9', 0.21, 0.16, 0.14, -0.34)
    nose(r, INK, 0.07, 0.05, -0.16, 1.24)
    r.part('tongue', face(r, group(at(box.ball('#f9516f', 0.06, 0.1, 0.025), 0, -0.07)), 0, -0.5, 1.22), r.head)
    smile(r, -0.42, 0.055, INK, 1.28)
    r.body.add(turn(at(box.ring('#d8504c', 0.18, 0.032), 0, 0.72, 0.25), Math.PI / 2 - 0.4), at(box.ball('#ffcf4d', 0.045, 0.045, 0.03, { rough: 0.3, metal: 0.3 }), 0, 0.62, 0.42))
    r.body.add(at(box.ball(dark, 0.16, 0.12, 0.2), 0.08, 0.6, -0.16))
    tail(r, coat, { n: 4, from: 0.05, to: 0.04, len: 0.09, pos: [0, 0.56, -0.42], tilt: -0.7, bend: -0.12 })
  },
  // Gallops in, runs too far and skids back.
  enter(r, p) {
    come(r, p, { until: 0.5, grow: 0.5 })
    const run = 1 - span(p, 0.42, 0.52), over = hold(p, 0.36, 0.52, 0.62, 0.92)
    r.move(-0.42 * over)
    r.lean(-0.22 * bump(p, 0.44, 0.72))
    r.hop(hopping(p, 9) * 0.16 * run)
    r.walk(p * 16, 0.95 * run)
    r.perk(-0.7 * run)
    r.wag(Math.sin(p * 50) * 1.1 * span(p, 0.5, 0.7) * (1 - span(p, 0.9, 1)))
  },
  // Tilts its head: what was that?
  idle(r, p) {
    const one = hold(p, 0.04, 0.16, 0.4, 0.5), two = hold(p, 0.5, 0.62, 0.84, 0.96)
    r.tilt(0.34 * one - 0.34 * two)
    r.ears[0]!.rotation.z -= 0.9 * one
    r.ears[1]!.rotation.z += 0.9 * two
    r.wag(shake(p, 5) * 0.8)
  },
  // Play bow: chest down, the rear wags.
  happy(r, p) {
    const bow = hold(p, 0.02, 0.18, 0.62, 0.74)
    r.lean(0.36 * bow)
    r.hop(0.1 * bow + bump(p, 0.72, 0.86) * 0.26 + bump(p, 0.86, 1) * 0.14)
    r.arms(0, 0.75 * bow)
    r.nod(-0.35 * bow)
    r.body.rotation.y += Math.sin(p * 42) * 0.12 * bow
    r.wag(Math.sin(p * 42) * 1.3 * bump(p))
    r.parts.tongue!.rotation.x += Math.sin(p * 42) * 0.2 * bow
  },
}

export const fox: Mascot = {
  build(r) {
    const { box } = r, coat = '#ff7f32', pale = '#ffe3c7'
    quad(r, { color: coat, belly: pale, w: 0.24, h: 0.23, l: 0.4, leg: 0.26, legW: 0.075, limb: '#5a3b3f', paw: '#4a3036' })
    skull(r, coat, [0.44, 0.38, 0.36])
    pointEars(r, coat, '#ffb98a', 0.16, 0.36, 0.27, 0.24, 0.2, '#4a3036')
    for (const s of [-1, 1]) face(r, box.ball(pale, 0.2, 0.15, 0.08), s * 0.62, -0.38, 0.9)
    eyes(r, { yaw: 0.42, pitch: 0.04 })
    muzzle(r, pale, 0.13, 0.1, 0.17, -0.3)
    nose(r, INK, 0.045, 0.034, -0.16, 1.32)
    smile(r, -0.4, 0.038, INK, 1.24)
    // A tail as big as the fox.
    tail(r, coat, { n: 5, from: 0.09, to: 0.12, len: 0.1, pos: [0, 0.46, -0.4], tilt: -1.3, bend: 0.22, tip: '#fff4e6' })
  },
  // Listens, then pounces nose first.
  enter(r, p) {
    const wait = hold(p, 0.02, 0.14, 0.26, 0.34), jump = clamp((p - 0.3) / 0.42), up = Math.sin(Math.PI * jump)
    const left = 1 - ease(jump)
    r.move(1.15 * left, -0.25 * left)
    r.size(0.7 + 0.3 * ease(jump))
    r.hop(up * 1.05)
    r.lean((jump > 0 && jump < 1 ? -0.7 + jump * 1.5 : 0) * Math.sin(Math.PI * jump) ** 0.5)
    r.squash(wait * 0.22 + bump(p, 0.7, 0.88) * 0.24)
    r.spin(-0.7 * (1 - span(p, 0.7, 0.95)))
    r.wag(shake(p, 2) * 0.6, up * 0.9)
    r.perk(-0.2 * wait)
  },
  // Wraps the tail round its feet.
  idle(r, p) {
    const curl = hold(p, 0, 0.3, 0.75, 1)
    for (const part of r.tail) part.rotation.z += 0.46 * curl
    r.squash(0.08 * curl)
    r.tilt(0.18 * curl)
    r.shut(hold(p, 0.4, 0.5, 0.68, 0.76))
  },
  // Spins with the tail trailing.
  happy(r, p) {
    const q = ease(p)
    r.spin(q * TAU)
    r.hop(bump(p) * 0.4)
    r.wag(bump(p) * 1.7, 0.3 * bump(p))
    r.arms(0.2 * bump(p), 0.5 * bump(p))
  },
}

export const frog: Mascot = {
  build(r) {
    const { box } = r, skin = '#34c08c', pale = '#ffd659'
    quad(r, { color: skin, belly: pale, w: 0.36, h: 0.25, l: 0.36, leg: 0.16, legW: 0.07, neckY: 0.42, neckZ: 0.12, turnBy: 0.25 })
    at(r.head, 0, 0.24, 0.12)
    skull(r, skin, [0.5, 0.34, 0.38])
    face(r, box.ball(pale, 0.42, 0.17, 0.2), 0, -0.42, 0.6)
    for (const s of [-1, 1]) {
      const pupil = box.eye(INK, 0.085, 0.095)
      r.head.add(at(group(box.ball(skin, 0.2, 0.2, 0.17), at(box.ball('#ffd23f', 0.155, 0.155, 0.1), 0, 0.01, 0.1), at(group(pupil), 0, 0.01, 0.185)), s * 0.27, 0.32, 0.08))
      r.eyes.push(pupil)
      // Folded thighs at the sides.
      r.body.add(turn(at(box.ball(skin, 0.13, 0.2, 0.24), s * 0.36, 0.24, -0.14), 0.4, 0, s * 0.2), at(box.ball('#2aa678', 0.12, 0.035, 0.17), s * 0.42, 0.04, 0.06))
      face(r, box.ball('#1f8f68', 0.014), s * 0.1, 0.06, 1.02)
    }
    face(r, group(turn(box.ring('#1f7a5a', 0.24, 0.013, Math.PI * 0.62), 0, 0, Math.PI * 1.19)), 0, 0.28, 1.0)
    cheeks(r, '#ff9d94', 0.86, -0.22, 0.06)
    const strip = group(at(turn(box.pill('#f9516f', 0.028, 0.5), Math.PI / 2), 0, 0, 0.27), at(box.ball('#f9516f', 0.05), 0, 0, 0.56))
    r.prop('tongue', at(strip, 0, -0.06, 0.38), r.head)
    r.prop('fly', group(box.ball('#4a3f4d', 0.04, 0.035, 0.05), at(box.ball('#dff3ff', 0.05, 0.012, 0.03, { opacity: 0.7 }), -0.04, 0.035), at(box.ball('#dff3ff', 0.05, 0.012, 0.03, { opacity: 0.7 }), 0.04, 0.035)), r.head)
  },
  // Two long leaps, lands in a squat.
  enter(r, p) { r.arms(0, leaps(r, p, 2, 1.0) * 0.9) },
  // The tongue catches a fly.
  idle(r, p) {
    const fly = r.show('fly'), shot = hold(p, 0.46, 0.5, 0.54, 0.6)
    const a = p * 21, caught = span(p, 0.52, 0.6)
    const near = 1 - caught
    fly.position.set((0.42 + Math.sin(a) * 0.1) * near, (0.28 + Math.cos(a * 1.4) * 0.08) * near - 0.06 * caught, 0.6 * near + 0.36)
    fly.scale.multiplyScalar(Math.max(0.001, span(p, 0.02, 0.14) * near))
    r.look(0.4 * hold(p, 0.1, 0.25, 0.6, 0.75))
    const tongue = r.show('tongue')
    tongue.scale.z *= Math.max(0.001, shot * 1.3)
    tongue.rotation.set(-0.45, 0.55, 0)
    r.shut(hold(p, 0.62, 0.68, 0.82, 0.9))
    r.squash(bump(p, 0.62, 0.8) * 0.1)
  },
  // Jumps high, legs splayed.
  happy(r, p) {
    const air = bump(p, 0.16, 0.76)
    r.squash(bump(p, 0, 0.2) * 0.28 + bump(p, 0.74, 0.96) * 0.26 - air * 0.1)
    r.hop(air * 0.85)
    r.arms(1.3 * air)
    r.legs[2]!.rotation.z -= 1.1 * air
    r.legs[3]!.rotation.z += 1.1 * air
    r.shut(air * 0.9)
  },
}

export const hedgehog: Mascot = {
  build(r) {
    const { box } = r, skin = '#efc094', spine = '#7d5a55', tip = '#5f4344'
    quad(r, { color: skin, belly: '#ffe6c9', w: 0.3, h: 0.24, l: 0.36, leg: 0.12, legW: 0.06, neckY: 0.36, neckZ: 0.26, turnBy: 0.75 })
    at(r.head, 0, 0.08, 0.08)
    skull(r, skin, [0.27, 0.25, 0.27])
    face(r, turn(box.rod(skin, 0.13, 0.24, 0.05), 0), 0, -0.12, 1.1).rotateX(Math.PI / 2)
    nose(r, INK, 0.05, 0.045, -0.1, 1.55)
    eyes(r, { yaw: 0.52, pitch: 0.16, w: 0.036, h: 0.056 })
    smile(r, -0.5, 0.03, INK, 1.2)
    cheeks(r, '#ff9d94', 0.86, -0.16, 0.042)
    roundEars(r, skin, '#e39a86', 0.085, 0.2, 0.17, 0.4)
    const coat = group(at(box.ball(spine, 0.38, 0.35, 0.42), 0, 0, 0))
    // Spines in rows over the back, each on its own hinge.
    for (let row = 0; row < 6; row++) for (let i = 0; i < 9; i++) {
      const a = (i / 8 - 0.5) * Math.PI * 1.12, b = -0.75 + row * 0.42
      const quill = group(at(box.rod((row + i) % 2 ? spine : tip, 0.075, 0.2, 0.008), 0, 0.08))
      at(quill, Math.sin(a) * Math.cos(b) * 0.36, Math.cos(a) * Math.cos(b) * 0.33, -Math.sin(b) * 0.4)
      quill.up.set(0, 1, 0)
      quill.rotation.set(-b * 0.9 - 0.45, 0, -a, 'ZXY')
      coat.add(quill)
    }
    r.part('coat', at(coat, 0, 0.42, -0.1))
    r.prop('leaf', turn(at(group(box.ball('#7cc36a', 0.12, 0.02, 0.2), at(turn(box.pill('#4f9a4a', 0.012, 0.3), Math.PI / 2), 0, 0.012)), 0.05, 0.82, -0.1), -0.2, 0.5, 0.2), r.body)
    // Rolled up: only spines to be seen.
    const ball = group(box.ball(spine, 0.36))
    for (let i = 0; i < 60; i++) {
      const y = 1 - (i + 0.5) / 30, a = i * 2.4
      const quill = group(at(box.rod(i % 2 ? spine : tip, 0.075, 0.2, 0.008), 0, 0.42))
      quill.rotation.set(Math.acos(y), a, 0, 'YXZ')
      ball.add(quill)
    }
    r.prop('ball', at(ball, 0, 0.44))
    r.box.root.scale.setScalar(1.22)
  },
  // Rolls in as a ball and unrolls.
  enter(r, p) {
    const q = clamp(p / 0.6), left = (1 - q) ** 1.6
    r.move(1.7 * left)
    const ball = r.show('ball'), open = span(p, 0.62, 0.74)
    ball.rotation.z = -left * 5
    ball.position.y += hopping(q, 3) * 0.24 * (1 - q)
    ball.scale.multiplyScalar(Math.max(0.001, 1 - open))
    r.body.scale.multiplyScalar(p < 0.62 ? 0.001 : 0.55 + 0.45 * span(p, 0.62, 0.78))
    r.hop(bump(p, 0.66, 0.86) * 0.22)
    r.look(shake(p, 1, 0.72) * 0.5)
  },
  // A ripple runs over its spines.
  idle(r, p) {
    r.parts.coat!.children.forEach((quill, i) => {
      if (i) quill.scale.y *= 1 + bump(p, 0.1 + (i - 1) * 0.011, 0.36 + (i - 1) * 0.011) * 0.5
    })
    r.shut(hold(p, 0.15, 0.25, 0.7, 0.8))
    r.squash(shake(p, 2) * 0.03)
    r.head.position.z += shake(p, 5, 0.6, 1) * 0.02
  },
  // Curls up and opens again with a leaf on its back.
  happy(r, p) {
    const shutUp = hold(p, 0.02, 0.16, 0.44, 0.56)
    const ball = r.show('ball')
    ball.scale.multiplyScalar(Math.max(0.001, shutUp))
    ball.rotation.z = -ease(p / 0.5) * TAU
    r.body.scale.multiplyScalar(shutUp > 0.96 ? 0.001 : 1 - shutUp * 0.45)
    r.show('leaf').scale.multiplyScalar(Math.max(0.001, hold(p, 0.42, 0.56, 0.9, 1)))
    r.hop(bump(p, 0.52, 0.72) * 0.3)
    r.nod(-0.25 * hold(p, 0.6, 0.7, 0.86, 0.96))
  },
  time: [2, 2.4, 2.2],
}

export const lion: Mascot = {
  build(r) {
    const { box } = r, coat = '#ffb43a', mane = '#6f4a3c'
    quad(r, { color: coat, belly: '#ffe0a3', w: 0.29, h: 0.27, l: 0.42, legW: 0.095, paw: '#ffcf7d' })
    skull(r, coat, [0.4, 0.38, 0.36])
    const ruff = group()
    for (let ring = 0; ring < 2; ring++) for (let i = 0; i < 13; i++) {
      const a = (i / 13) * TAU + ring * 0.24, tuft = group(at(box.ball(ring ? '#8a5c46' : mane, 0.13, 0.19, 0.1), 0, 0.42 - ring * 0.04))
      tuft.rotation.z = a
      tuft.position.z = -0.1 + ring * 0.12
      ruff.add(tuft)
    }
    r.part('mane', ruff, r.head)
    roundEars(r, coat, '#c97a35', 0.11, 0.29, 0.33, 0.5)
    for (const ear of r.ears) ear.position.z = 0.12
    eyes(r, { yaw: 0.4, pitch: 0.1 })
    muzzle(r, '#fff0d6', 0.18, 0.14, 0.12, -0.38)
    nose(r, '#5a3136', 0.06, 0.042, -0.18, 1.2)
    smile(r, -0.44, 0.048, INK, 1.22)
    r.prop('mouth', grin(r, -0.5, 0.13, { out: 1.16 }), r.head)
    tail(r, coat, { n: 5, from: 0.034, to: 0.03, len: 0.12, pos: [0, 0.54, -0.46], tilt: -1.6, bend: 0.3 })
    r.tail[4]!.add(at(box.ball(mane, 0.075, 0.1, 0.075), 0, 0.15))
    r.bits('roar', 3, i => box.ring('#ffd27a', 0.12 + i * 0.05, 0.014))
  },
  // Strides in slowly and shakes its mane.
  enter(r, p) {
    come(r, p, { until: 0.68, grow: 0.55 })
    const go = 1 - span(p, 0.6, 0.72)
    r.walk(p * 7, 0.45 * go)
    const toss = shake(p, 3, 0.7, 1)
    r.head.rotation.z += toss * 0.34
    r.parts.mane!.rotation.z -= toss * 0.22
    r.wag(shake(p, 2) * 0.7)
  },
  // A wide yawn.
  idle(r, p) {
    const open = hold(p, 0.12, 0.34, 0.6, 0.78)
    r.show('mouth').scale.multiplyScalar(Math.max(0.001, open * 1.15))
    r.nod(-0.32 * open)
    r.shut(open)
    r.squash(-0.05 * open + bump(p, 0.78, 1) * 0.05)
    r.wag(shake(p, 1.5) * 0.9)
  },
  // Roars, the mane flares.
  happy(r, p) {
    const back = hold(p, 0, 0.16, 0.2, 0.32), roar = hold(p, 0.24, 0.32, 0.72, 0.86)
    r.nod(0.22 * back - 0.16 * roar)
    r.lean(-0.1 * roar)
    r.show('mouth').scale.multiplyScalar(Math.max(0.001, roar * 1.35))
    r.parts.mane!.scale.multiplyScalar(1 + roar * 0.24 + Math.sin(p * 90) * 0.02 * roar)
    r.shut(roar * 0.7)
    const waves = r.show('roar')
    waves.position.set(-0.25, 1.05, 0.95)
    waves.children.forEach((w, i) => {
      const q = clamp((p - 0.3 - i * 0.1) / 0.4)
      w.scale.multiplyScalar(Math.max(0.001, bump(q) * (0.6 + q * 2.2)))
      w.position.z = q * 0.25
    })
    r.hop(bump(p, 0.84, 1) * 0.12)
  },
  time: [2.2, 2.6, 2],
}

export const pig: Mascot = {
  build(r) {
    const { box } = r, skin = '#ff86a9', dark = '#f05a8b'
    quad(r, { color: skin, belly: '#ffb1c6', w: 0.33, h: 0.29, l: 0.38, leg: 0.18, legW: 0.085, paw: dark, neckY: 0.6 })
    skull(r, skin, [0.42, 0.39, 0.36])
    flopEars(r, '#ff9dba', 0.13, 0.17, 0.27, 0.32, 2.05)
    eyes(r, { yaw: 0.46, pitch: 0.12 })
    const snout = group(turn(box.rod(dark, 0.15, 0.13, 0.14), Math.PI / 2), ...[-1, 1].map(s => at(box.ball('#b8336a', 0.026, 0.04, 0.02), s * 0.055, 0, 0.066)))
    r.part('snout', face(r, snout, 0, -0.14, 1.1), r.head)
    smile(r, -0.6, 0.045, '#a52c5d', 1.0)
    cheeks(r, '#ff5f8f', 0.74, -0.28)
    const curl = group(...[0, 1, 2].map(i => at(turn(box.ring(dark, 0.055, 0.02, TAU * 0.8), 0, 0.5, i), 0, 0, -0.035 * i)))
    r.part('curl', at(curl, 0, 0.5, -0.43))
    r.bits('mud', 7, () => box.ball('#8a6248', 0.055))
  },
  // Trots in and skids, mud flying.
  enter(r, p) {
    come(r, p, { until: 0.62, grow: 0.5 })
    const run = 1 - span(p, 0.44, 0.52), skid = hold(p, 0.46, 0.54, 0.62, 0.76)
    r.walk(p * 17, 0.7 * run)
    r.lean(-0.28 * skid)
    r.arms(0, 0.6 * skid)
    r.burst('mud', clamp((p - 0.48) / 0.4), { x: -0.35, y: 0.05, wide: 0.7, up: 0.9, fall: 0.8 })
    r.hop(bump(p, 0.8, 0.96) * 0.12)
  },
  // Roots about with its snout.
  idle(r, p) {
    const down = hold(p, 0, 0.2, 0.78, 1)
    r.neck.rotation.y -= 0.3 * down
    r.nod(0.62 * down)
    r.head.position.y -= 0.12 * down
    r.parts.snout!.position.y += Math.sin(p * 40) * 0.028 * down
    r.head.position.x += Math.sin(p * 13) * 0.05 * down
    r.parts.curl!.rotation.z += shake(p, 3) * 0.7
  },
  // Shakes itself; the tail springs.
  happy(r, p) {
    r.body.rotation.z += shake(p, 7, 0, 0.62) * 0.16
    r.head.rotation.z -= shake(p, 7, 0.04, 0.66) * 0.3
    r.ears.forEach((ear, i) => { ear.rotation.z += shake(p, 7, 0, 0.66) * (i ? 0.7 : -0.7) })
    r.parts.curl!.scale.z *= 1 + Math.abs(shake(p, 4)) * 2.4
    r.hop(bump(p, 0.62, 0.82) * 0.32)
    r.squash(bump(p, 0.8, 0.98) * 0.14)
    r.shut(hold(p, 0.04, 0.1, 0.55, 0.62))
  },
}

export const tiger: Mascot = {
  build(r) {
    const { box } = r, coat = '#ff8f2e', dark = '#4b3a4f'
    quad(r, { color: coat, belly: '#fff0dd', w: 0.28, h: 0.26, l: 0.45, legW: 0.095, paw: '#fff0dd' })
    skull(r, coat, [0.45, 0.4, 0.37])
    roundEars(r, coat, dark, 0.13, 0.32, 0.28, 0.5)
    for (const s of [-1, 1]) {
      face(r, box.ball('#fff0dd', 0.13, 0.11, 0.06), s * 0.6, -0.36, 0.93)
      for (const [pitch, len] of [[0.14, 0.1], [-0.1, 0.08]] as const) face(r, group(turn(box.pill(dark, 0.02, len), 0, 0, Math.PI / 2 - s * 0.3)), s * 1.02, pitch, 0.99)
    }
    for (const x of [-0.2, 0, 0.2]) face(r, group(turn(box.pill(dark, 0.021, x ? 0.06 : 0.12), 0, 0, x * 1.2)), x, 0.82, 1.0)
    eyes(r, { yaw: 0.4, pitch: 0.06 })
    muzzle(r, '#ffffff', 0.18, 0.13, 0.12, -0.4)
    nose(r, '#e5617a', 0.05, 0.036, -0.2, 1.18)
    smile(r, -0.46, 0.045, INK, 1.22)
    whiskers(r, '#fff7ee', -0.36)
    for (const z of [-0.36, -0.2, -0.04, 0.12]) r.body.add(at(box.ring(dark, 0.268 - Math.abs(z + 0.06) * 0.12, 0.02, Math.PI), 0, 0.46, z))
    tail(r, coat, { n: 6, from: 0.045, to: 0.042, len: 0.1, pos: [0, 0.54, -0.48], tilt: -1.5, bend: 0.28, tip: dark })
  },
  // Stalks in low, then springs.
  enter(r, p) {
    const creep = clamp(p / 0.5), spring = clamp((p - 0.52) / 0.26)
    const left = 1.7 - creep * 0.75 - ease(spring) * 0.95
    r.move(left, -0.3 * (left / 1.7))
    r.size(0.55 + 0.15 * creep + 0.3 * ease(spring))
    r.spin(-0.85 * (1 - span(p, 0.72, 0.94)))
    r.walk(p * 14, 0.4 * (1 - span(p, 0.46, 0.52)))
    r.squash(hold(p, 0, 0.05, 0.48, 0.56) * 0.24 + bump(p, 0.76, 0.94) * 0.2)
    r.hop(Math.sin(Math.PI * spring) * 0.8)
    r.arms(0, Math.sin(Math.PI * spring) * 1.3)
    r.body.rotation.y += bump(p, 0.42, 0.54) * Math.sin(p * 110) * 0.08
    r.wag(shake(p, 3) * 0.8)
  },
  // One long stretch, chest to the ground.
  idle(r, p) {
    const long = hold(p, 0, 0.3, 0.7, 1)
    r.lean(0.34 * long)
    r.hop(0.06 * long)
    r.arms(0, 0.95 * long)
    r.body.scale.z *= 1 + 0.16 * long
    r.nod(-0.42 * long)
    r.shut(long)
    r.wag(shake(p, 1) * 0.6, 0.9 * long)
  },
  // Rolls over and bats its paws.
  happy(r, p) {
    const over = hold(p, 0, 0.26, 0.72, 1)
    r.tumble(0, 2.7 * over, 0.42)
    r.neck.rotation.z -= 1.9 * over
    const bat = Math.sin(p * 40) * over
    r.arms(0, 0.8 * over)
    r.legs[0]!.rotation.x += bat * 0.6
    r.legs[1]!.rotation.x -= bat * 0.6
    r.legs[2]!.rotation.x += 0.5 * over - bat * 0.3
    r.legs[3]!.rotation.x += 0.5 * over + bat * 0.3
    r.wag(bat * 0.7)
  },
  time: [2.4, 2.8, 2.4],
}

export const unicorn: Mascot = {
  build(r) {
    const { box } = r, coat = '#d3b8ff', mane = ['#ff9be0', '#d98bff', '#9d8bff']
    quad(r, { color: coat, belly: '#efe3ff', w: 0.26, h: 0.25, l: 0.38, leg: 0.32, legW: 0.072, paw: '#8f7bff', neckY: 0.86, neckZ: 0.28 })
    r.body.add(turn(at(box.pill(coat, 0.15, 0.24), 0, 0.82, 0.2), 0.35))
    skull(r, coat, [0.33, 0.34, 0.33])
    face(r, box.ball('#efe3ff', 0.2, 0.18, 0.2), 0, -0.5, 0.85)
    for (const s of [-1, 1]) face(r, box.ball('#a583d9', 0.022, 0.03, 0.02), s * 0.22, -0.42, 1.42)
    pointEars(r, coat, '#ffc4ee', 0.08, 0.2, 0.2, 0.27, 0.2)
    const horn = group(at(box.rod('#59b7f2', 0.06, 0.34, 0.008, { rough: 0.3, glow: [0.1, 0.5] }), 0, 0.17), ...[0.08, 0.16, 0.23].map(y => turn(at(box.ring('#bfe6ff', 0.055 - y * 0.15, 0.009), 0, y), Math.PI / 2)))
    r.part('horn', turn(at(horn, 0, 0.3, 0.16), 0.35), r.head)
    eyes(r, { yaw: 0.52, pitch: 0.08, color: '#4b3a6b' })
    smile(r, -0.72, 0.036, '#6d4fa3', 1.32)
    cheeks(r, '#ff8fcf', 0.8, -0.2, 0.05)
    // Mane: locks down the neck and a fringe.
    for (let i = 0; i < 7; i++) {
      const lock = at(group(at(box.ball(mane[i % 3]!, 0.09, 0.19, 0.09), 0.05, -0.1)), 0.16 - i * 0.012, 0.34 - i * 0.11, -0.16 - i * 0.015)
      lock.rotation.z = 0.35
      r.part(`lock${i}`, lock, r.head)
    }
    for (const [x, c] of [[-0.1, 0], [0.02, 1], [0.13, 2]] as const) face(r, box.ball(mane[c]!, 0.09, 0.12, 0.05), x * 2.4, 0.92, 1.02)
    for (let i = 0; i < 3; i++) tail(r, mane[i]!, { n: 4, from: 0.07, to: 0.045, len: 0.11, pos: [(i - 1) * 0.06, 0.62, -0.4], tilt: -1.9 - i * 0.12, bend: -0.12 })
    r.bits('sparks', 7, i => box.star(['#ffe07a', '#ff9be0', '#9ddcff'][i % 3]!, 0.06))
  },
  // Canters in and rears up.
  enter(r, p) {
    come(r, p, { until: 0.56, grow: 0.5 })
    const run = 1 - span(p, 0.48, 0.58)
    r.hop(hopping(p, 7) * 0.16 * run)
    r.walk(p * 13, 0.75 * run)
    const rear = hold(p, 0.58, 0.7, 0.8, 0.94)
    r.lean(-0.62 * rear)
    r.hop(0.02 * rear)
    r.arm(-1, 0, (1.2 + Math.sin(p * 60) * 0.3) * rear)
    r.arm(1, 0, (1.2 - Math.sin(p * 60) * 0.3) * rear)
    r.wag(shake(p, 3) * 0.7)
  },
  // Paws the ground and tosses its mane.
  idle(r, p) {
    const paw = hold(p, 0, 0.1, 0.5, 0.6)
    r.arm(-1, 0, (0.5 + Math.sin(p * 44) * 0.45) * paw)
    r.nod(0.2 * paw - 0.4 * bump(p, 0.58, 0.9))
    for (let i = 0; i < 7; i++) r.parts[`lock${i}`]!.rotation.z += shake(p, 2, 0.55 + i * 0.02, 1) * 0.7
    r.wag(shake(p, 2) * 0.8)
  },
  // Prances in a circle, sparks from the horn.
  happy(r, p) {
    const q = ease(p)
    r.spin(-q * TAU)
    r.move(Math.sin(q * TAU) * 0.18, (Math.cos(q * TAU) - 1) * 0.12)
    r.hop(hopping(p, 4) * 0.18)
    r.walk(p * 8, 0.6 * bump(p))
    r.burst('sparks', p, { x: -0.15, y: 1.75, z: 0.2, wide: 0.8, up: 0.35, fall: 0.6 })
    r.wag(bump(p) * 0.9)
  },
  time: [2.2, 2.6, 2.2],
}

export const wolf: Mascot = {
  build(r) {
    const { box } = r, coat = '#9b9aab', pale = '#e6e4ee', dark = '#5e5a70'
    quad(r, { color: coat, belly: pale, w: 0.26, h: 0.25, l: 0.44, leg: 0.28, legW: 0.08, paw: pale })
    skull(r, coat, [0.43, 0.38, 0.36])
    pointEars(r, coat, dark, 0.16, 0.34, 0.27, 0.24, 0.16)
    for (const s of [-1, 1]) {
      face(r, box.ball(pale, 0.19, 0.17, 0.08), s * 0.62, -0.34, 0.9)
      // Tufts of fur at the cheeks.
      r.head.add(turn(at(box.rod(coat, 0.11, 0.26, 0.01), s * 0.42, -0.12, -0.02), 0, 0, -s * 2.0))
      face(r, group(turn(box.pill(dark, 0.013, 0.08), 0, 0, Math.PI / 2 - s * 0.35)), s * 0.4, 0.34, 1.0)
    }
    eyes(r, { yaw: 0.4, pitch: 0.06 })
    muzzle(r, pale, 0.14, 0.11, 0.2, -0.32)
    nose(r, INK, 0.055, 0.042, -0.18, 1.42)
    smile(r, -0.44, 0.04, INK, 1.32)
    r.body.add(at(box.ball(pale, 0.2, 0.2, 0.16), 0, 0.6, 0.26))
    tail(r, coat, { n: 4, from: 0.08, to: 0.085, len: 0.12, pos: [0, 0.5, -0.46], tilt: -2.2, bend: 0.1, tip: dark })
    const note = group(box.ball('#8f8bff', 0.05, 0.04, 0.03), at(box.pill('#8f8bff', 0.011, 0.14), 0.042, 0.08), at(turn(box.ball('#8f8bff', 0.045, 0.016, 0.014), 0, 0, -0.5), 0.075, 0.14))
    r.bits('notes', 3, () => note.clone())
  },
  // Trots in low, stops, lifts its head.
  enter(r, p) {
    come(r, p, { until: 0.66, grow: 0.5 })
    const go = 1 - span(p, 0.56, 0.68)
    r.walk(p * 13, 0.55 * go)
    r.nod(0.34 * go - 0.2 * bump(p, 0.68, 1))
    r.head.position.y -= 0.1 * go
    r.perk(-0.25 * bump(p, 0.66, 0.9))
    r.wag(shake(p, 2, 0.6, 1) * 0.6)
  },
  // Sniffs the ground.
  idle(r, p) {
    const down = hold(p, 0, 0.2, 0.7, 0.92)
    r.nod(0.6 * down)
    r.neck.rotation.y += (-0.35 + Math.sin(p * 10) * 0.25) * down
    r.head.position.y -= (0.18 + Math.abs(Math.sin(p * 34)) * 0.03) * down
    r.lean(0.1 * down)
    r.wag(shake(p, 2) * 0.5)
  },
  // Head up, a short howl.
  happy(r, p) {
    const up = hold(p, 0.04, 0.26, 0.74, 0.96)
    r.nod(-0.85 * up)
    r.neck.position.y += 0.06 * up
    r.lean(-0.12 * up)
    r.squash(-0.04 * up)
    r.shut(up)
    const notes = r.show('notes')
    notes.position.set(-0.1, 1.55, 0.4)
    notes.children.forEach((n, i) => {
      const q = clamp((p - 0.24 - i * 0.13) / 0.42)
      n.position.set(-0.15 - q * 0.5 + Math.sin(q * 7 + i) * 0.06, q * 0.62, 0)
      n.scale.multiplyScalar(Math.max(0.001, bump(q) * 1.2))
    })
    r.wag(shake(p, 3) * 0.8)
  },
  time: [2.2, 2.8, 2.4],
}
