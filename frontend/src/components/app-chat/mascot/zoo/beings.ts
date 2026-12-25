/** People, machines and those that are neither. */
import { LatheGeometry, Vector2 } from 'three'
import {
  at, bump, cheeks, clamp, ease, eyes, face, grin, group, hold, hopping, person, shake, skull, span, TAU, turn, type Mascot, type Rig,
} from '../rig'

const INK = '#2f2530'

const PIXELS = ['..X.....X..', '...X...X...', '..XXXXXXX..', '.XX.XXX.XX.', 'XXXXXXXXXXX', 'X.XXXXXXX.X', 'X.X.....X.X', '...XX.XX...']
export const alien: Mascot = {
  build(r) {
    const { box } = r, coat = '#5b3f9e', cell = 0.142
    const middle = 0.14 + cell * 4
    at(r.neck, 0, middle)
    let n = 0
    PIXELS.forEach((row, y) => [...row].forEach((c, x) => {
      if (c !== 'X') return
      const pixel = box.box(coat, cell * 1.02, cell * 1.02, cell * 2, 0.03)
      const px = (x - 5) * cell, py = (3.5 - y) * cell
      const side = x === 0 ? r.armL : x === 10 ? r.armR : null
      if (side) { at(side, px, middle + -0.5 * cell); side.add(at(pixel, 0, py + 0.5 * cell)) }
      else if (y === 7) { const leg = at(group(pixel), px, middle + py); r.legs.push(leg); r.body.add(leg) }
      else r.part(`px${n++}`, at(pixel, px, py), r.head)
    }))
    r.skull = [0.45, 0.4, 0.15]
    for (const s of [-1, 1]) {
      const eye = box.eye('#1c1230', 0.055, 0.09)
      r.head.add(at(group(at(box.box('#cdbcff', cell, cell * 1.05, 0.05, 0.02), 0, 0, -0.05), at(group(eye), 0, 0, 0)), s * cell * 2, 0.5 * cell, cell * 0.95))
      r.eyes.push(eye)
    }
    r.prop('beam', at(box.rod('#c9ff7a', 0.9, 2.6, 0.28, { opacity: 0.32, glow: [0.9, 1.2] }), 0, 1.3))
  },
  // Beamed down, line by line.
  enter(r, p) {
    const steps = Math.floor(clamp(p / 0.62) * 9) / 9
    r.hop((1 - steps) * 1.9)
    const beam = r.show('beam')
    beam.scale.set(span(p, 0, 0.1) * (1 - span(p, 0.7, 0.86)), 1, span(p, 0, 0.1) * (1 - span(p, 0.7, 0.86)))
    beam.position.y -= r.root.position.y
    march(r, p, 1 - span(p, 0.6, 0.7))
    r.squash(bump(p, 0.62, 0.8) * 0.2)
    r.hop(bump(p, 0.78, 0.95) * 0.14)
  },
  // The old two-step.
  idle(r, p) {
    march(r, p, hold(p, 0, 0.02, 0.92, 0.98))
    r.move((Math.floor(p * 8) % 4 < 2 ? 1 : -1) * 0.05 * hold(p, 0.05, 0.06, 0.92, 0.95))
  },
  // Bursts into pixels and comes together again.
  happy(r, p) {
    const out = hold(p, 0.14, 0.4, 0.5, 0.84)
    r.squash(bump(p, 0, 0.16) * 0.24)
    r.hop(0.25 * out)
    let i = 0
    for (const [name, o] of Object.entries(r.parts)) {
      if (!name.startsWith('px')) continue
      const a = i * 2.4, far = 0.4 + ((i * 7) % 10) / 14
      o.position.x += Math.cos(a) * far * out
      o.position.y += (Math.sin(a) * far * 0.8 + 0.12) * out
      o.position.z += Math.sin(a * 1.7) * 0.4 * out
      o.rotation.set(out * a, out * a * 0.7, 0)
      i++
    }
    r.arms(1.3 * hold(p, 0.7, 0.86, 0.92, 1))
    r.hop(bump(p, 0.84, 0.98) * 0.12)
  },
  time: [2.4, 2.4, 2.4],
}
function march(r: Rig, p: number, on: number) {
  const beat = Math.floor(p * 8) % 2 ? 1 : -1
  r.legs.forEach((leg, i) => { leg.position.x += beat * (i < 2 ? -1 : 1) * 0.07 * on })
  r.arm(-1, (beat > 0 ? 0.85 : 0) * on)
  r.arm(1, (beat > 0 ? 0.85 : 0) * on)
  r.hop((beat > 0 ? 0.05 : 0) * on)
}

export const astronaut: Mascot = {
  build(r) {
    const { box } = r
    person(r, box.chibi({ hair: '#7a4a3a', top: '#eef0f8', bottom: '#e2e5f2', shoes: '#c9cfe2', bag: '#c9cfe2' }))
    const glass = at(group(turn(at(box.ring('#eef0f8', 0.53, 0.06), 0, 0, 0.13), 0), box.ball('#cfe4ff', 0.56, 0.53, 0.53, { opacity: 0.2, rough: 0.08 })), 0, 0.36)
    for (const s of [-1, 1]) glass.add(turn(at(box.rod('#c9cfe2', 0.12, 0.1, 0.1), s * 0.56, 0, 0), 0, 0, Math.PI / 2))
    r.head.add(glass, at(box.pill('#c9cfe2', 0.012, 0.12), 0.56, 0.52), at(box.ball('#ff5f6d', 0.032), 0.56, 0.62))
    r.body.add(turn(at(box.ring('#c9cfe2', 0.17, 0.045), 0, 0.68, 0), Math.PI / 2), at(box.box('#ffffff', 0.2, 0.12, 0.05, 0.02), 0, 0.5, 0.18), at(box.ball('#ff5f6d', 0.024, 0.024, 0.014), -0.045, 0.5, 0.21), at(box.ball('#4c8dff', 0.024, 0.024, 0.014), 0.045, 0.5, 0.21))
    r.armL.add(at(box.box('#4c8dff', 0.12, 0.08, 0.12, 0.02), -0.07, -0.17, 0.02))
    r.bits('stars', 6, i => box.star(i % 2 ? '#ffd23f' : '#ffb938', 0.05))
  },
  // Drifts down and touches the ground softly.
  enter(r, p) {
    const q = ease(p / 0.7), left = 1 - q
    r.move(1.25 * left + Math.sin(p * 7) * 0.08 * left)
    r.hop(1.9 * left)
    r.root.rotation.z += -0.7 * left
    r.spin(-0.8 * left)
    r.arms(0.8 * (1 - span(p, 0.7, 0.9)), 0.3 * left)
    r.legs.forEach((leg, i) => { leg.rotation.x += Math.sin(p * 9 + i * 2) * 0.45 * (1 - span(p, 0.62, 0.74)) })
    r.hop(bump(p, 0.74, 0.98) * 0.16)
  },
  // Reads the panel on its wrist.
  idle(r, p) {
    const on = hold(p, 0, 0.16, 0.84, 1)
    r.arm(-1, -0.7 * on, 1.35 * on)
    r.arm(1, -0.75 * on, (1.2 + Math.sin(p * 40) * 0.1 * hold(p, 0.3, 0.34, 0.6, 0.64)) * on)
    r.nod(0.3 * on)
    r.look(-0.2 * on)
    r.nod(-0.16 * bump(p, 0.62, 0.8))
  },
  // A slow somersault without weight.
  happy(r, p) {
    const air = hold(p, 0, 0.24, 0.74, 1)
    r.hop(0.5 * air)
    r.tumble(-ease((p - 0.08) / 0.84) * TAU, 0, 0.72)
    r.arms(1.1 * air)
    r.legs.forEach((leg, i) => { leg.rotation.x += (i ? 0.4 : -0.3) * air })
    r.burst('stars', clamp((p - 0.15) / 0.75), { y: 1.0, z: 0.2, wide: 1.2, up: 0.3, fall: 0.2 })
  },
  time: [2.8, 2.4, 2.6],
}

export const ninja: Mascot = {
  build(r) {
    const { box } = r, cloth = '#39324f', dark = '#2a2440', metal = { rough: 0.25, metal: 0.5 }
    person(r, box.chibi({ hair: dark, top: cloth, bottom: dark, shoes: dark }))
    // The hood leaves only the eyes free.
    const hood = at(group(), 0, 0.36)
    hood.add(at(box.ball(cloth, 0.49, 0.47, 0.45), 0, 0.03, -0.075), at(box.ball(cloth, 0.4, 0.23, 0.3), 0, -0.24, 0.165), turn(at(box.box('#ffcf5c', 0.24, 0.09, 0.04, 0.02), 0, 0.29, 0.365), -0.62), turn(at(box.ball(cloth, 0.06, 0.17, 0.04), 0.42, 0.02, -0.34), 0, 0, 0.7), turn(at(box.ball(cloth, 0.05, 0.14, 0.04), 0.5, 0.16, -0.32), 0, 0, 1.1))
    r.head.add(hood)
    r.body.add(turn(at(box.ring('#ef5a5a', 0.2, 0.03), 0, 0.42, 0), Math.PI / 2))
    const sword = turn(at(group(box.pill(dark, 0.03, 0.7), at(box.box('#ffcf5c', 0.12, 0.03, 0.08, 0.01), 0, 0.28), at(box.pill('#ef5a5a', 0.026, 0.14), 0, 0.38)), 0.05, 0.56, -0.24), 0, 0, 0.72)
    r.body.add(sword)
    const blade = group(...[0, 1, 2, 3].map(i => turn(at(box.rod('#c8d2e6', 0.045, 0.15, 0.004, metal), Math.sin(i * TAU / 4) * -0.08, Math.cos(i * TAU / 4) * 0.08), 0, 0, i * TAU / 4)), box.ring('#8f9bb5', 0.035, 0.014))
    r.prop('shuriken', blade)
    r.bits('smoke', 8, () => box.ball('#e3deee', 0.24, 0.2, 0.18, { opacity: 0.88 }))
  },
  // A puff of smoke, and there it crouches.
  enter(r, p) {
    r.burst('smoke', clamp(p / 0.62), { y: 0.55, z: 0.35, wide: 0.75, up: 0.5, fall: 0 })
    r.body.scale.multiplyScalar(Math.max(0.001, span(p, 0.12, 0.2)))
    const low = 1 - span(p, 0.56, 0.78)
    r.squash(0.24 * low)
    r.lean(0.34 * low)
    r.arm(-1, 0.4 * low, 1.1 * low)
    r.arm(1, 1.2 * low, -0.3 * low)
    r.nod(-0.3 * low)
    r.look(shake(p, 1, 0.3, 0.62) * 0.7)
    r.hop(bump(p, 0.62, 0.8) * 0.12)
  },
  // Spins a throwing star on its finger.
  idle(r, p) {
    const on = hold(p, 0, 0.14, 0.86, 1), star = r.show('shuriken')
    r.arm(-1, 0.35 * on, 1.5 * on)
    star.position.set(-0.42, 0.84, 0.46)
    star.scale.multiplyScalar(Math.max(0.001, on * 1.15))
    star.rotation.set(-0.3, 0.2, -p * 60)
    r.look(-0.35 * on)
    r.tilt(0.1 * on)
    r.shut(hold(p, 0.4, 0.44, 0.48, 0.52))
  },
  // Three quick strikes and a bow.
  happy(r, p) {
    const one = bump(p, 0.02, 0.22), two = bump(p, 0.2, 0.4), kick = bump(p, 0.36, 0.62), bow = hold(p, 0.7, 0.8, 0.88, 1)
    r.arm(-1, 0.1 * one, 1.7 * one)
    r.arm(1, 0.1 * two, 1.7 * two)
    r.spin(-0.7 * one + 0.7 * two + ease((p - 0.36) / 0.28) * TAU)
    r.legs[1]!.rotation.z += 1.35 * kick
    r.body.rotation.z += 0.24 * kick
    r.hop(0.24 * kick)
    r.arms(0.8 * kick)
    r.lean(0.55 * bow)
    r.nod(0.2 * bow)
    r.arms(-0.4 * bow, 0.75 * bow)
  },
}

export const robot: Mascot = {
  build(r) {
    const { box } = r, shell = '#f2f0fa', pink = '#ff3d6e', glow = '#35c6ff', grey = '#b9b6d3'
    r.body.add(at(box.box(shell, 0.52, 0.42, 0.4, 0.14), 0, 0.42), at(box.box('#3b3560', 0.3, 0.16, 0.04, 0.03, { rough: 0.25 }), 0, 0.45, 0.195))
    r.part('lamp', at(box.ball(glow, 0.035, 0.035, 0.02, { glow: [0.9, 1.6] }), -0.07, 0.45, 0.22))
    r.part('lamp2', at(box.ball('#ffd23f', 0.035, 0.035, 0.02, { glow: [0.7, 1.4] }), 0.07, 0.45, 0.22))
    at(r.neck, 0, 0.66)
    at(r.head, 0, 0.36)
    r.skull = [0.46, 0.38, 0.36]
    r.head.add(box.box(shell, 0.96, 0.76, 0.66, 0.2), at(box.box('#2b2745', 0.8, 0.34, 0.1, 0.14, { rough: 0.2 }), 0, 0.08, 0.31), at(box.box('#3b3560', 0.3, 0.08, 0.05, 0.035), 0, -0.21, 0.32), at(box.box('#ffc21f', 0.42, 0.13, 0.32, 0.06), 0, 0.42), at(box.pill(grey, 0.09, 0.05), 0, -0.38))
    for (const s of [-1, 1]) {
      const eye = group(box.pill(glow, 0.062, 0.1, { glow: [1, 1.7] }), at(box.ball('#ffffff', 0.02, 0.026, 0.01, { glow: [1, 1.4] }), -0.02, 0.05, 0.058))
      r.head.add(at(group(eye), s * 0.2, 0.08, 0.34))
      r.eyes.push(eye)
      const antenna = at(group(at(box.box(pink, 0.12, 0.3, 0.22, 0.05), s * 0.02, 0), at(box.pill(pink, 0.018, 0.34), s * 0.03, 0.32), at(box.ball(pink, 0.06, 0.06, 0.06, { glow: [0.2, 0.9] }), s * 0.03, 0.53)), s * 0.52, -0.04)
      r.ears.push(antenna)
      r.head.add(antenna)
      const hinge = s < 0 ? r.armL : r.armR
      at(hinge, s * 0.3, 0.56)
      hinge.rotation.z = s * 0.3
      hinge.add(box.ball(pink, 0.075), at(box.pill(grey, 0.05, 0.16), 0, -0.13), at(box.ball(shell, 0.095, 0.09, 0.095), 0, -0.29))
      const leg = at(group(at(box.pill(grey, 0.06, 0.08), 0, -0.05), at(box.box(pink, 0.2, 0.11, 0.26, 0.05), 0, -0.15, 0.03)), s * 0.14, 0.21)
      r.legs.push(leg)
      r.body.add(leg)
    }
    // Happy eyes, instead of the lit bars.
    r.prop('joy', group(...[-1, 1].map(s => at(box.ring(glow, 0.07, 0.022, Math.PI, { glow: [1, 1.7] }), s * 0.2, 0.05, 0.37))), r.head)
    r.bits('sparks', 6, i => box.star(i % 2 ? '#ffd23f' : glow, 0.045))
  },
  // Rolls in as a box, unfolds and starts up.
  enter(r, p) {
    const left = 1 - ease(p / 0.46), fold = 1 - span(p, 0.5, 0.72)
    r.move(1.85 * left)
    r.tumble(0, -left * TAU * 0.75, 0.42 - 0.02 * fold)
    r.neck.position.y -= 0.6 * fold
    r.legs.forEach(leg => { leg.position.y += 0.1 * fold; leg.scale.multiplyScalar(1 - 0.7 * fold) })
    r.body.position.y -= 0.02 * fold
    for (const arm of [r.armL, r.armR]) arm.scale.multiplyScalar(Math.max(0.01, 1 - fold))
    for (const ear of r.ears) ear.scale.y *= Math.max(0.2, 1 - 0.8 * fold)
    // Dark at first; a flicker, then the eyes are on.
    const on = p < 0.72 ? 0 : p < 0.78 ? 1 : p < 0.81 ? 0.2 : 1
    r.shut(1 - on)
    r.parts.lamp!.scale.multiplyScalar(on || 0.4)
    r.hop(bump(p, 0.8, 0.96) * 0.13)
    r.arms(bump(p, 0.78, 1) * 1.0)
  },
  // Checks the panel on its arm.
  idle(r, p) {
    const on = hold(p, 0, 0.16, 0.84, 1), tap = Math.max(0, Math.sin(p * 44)) * hold(p, 0.24, 0.3, 0.6, 0.66)
    r.arm(-1, -0.55 * on, 1.3 * on)
    r.arm(1, -0.8 * on, (1.15 + tap * 0.24) * on)
    r.look(-0.28 * on)
    r.nod(0.22 * on)
    r.parts.lamp!.scale.multiplyScalar(1 + tap * 0.6)
    r.ears[0]!.rotation.z += shake(p, 3) * 0.12
    r.tilt(-0.14 * bump(p, 0.64, 0.9))
  },
  // Arms up, eyes laughing.
  happy(r, p) {
    const on = hold(p, 0, 0.12, 0.86, 1), joy = p > 0.1 && p < 0.88
    if (joy) { r.show('joy'); for (const eye of r.eyes) eye.visible = false }
    r.arms((2.3 + Math.sin(p * 40) * 0.2) * on)
    r.hop(hopping(clamp((p - 0.08) / 0.78), 3) * 0.2)
    r.body.rotation.z += Math.sin(p * 20) * 0.08 * on
    r.tilt(Math.sin(p * 20) * -0.1 * on)
    r.burst('sparks', clamp((p - 0.15) / 0.7), { y: 1.2, z: 0.3, wide: 1.1, up: 0.5, fall: 0.6 })
  },
}

export const bee: Mascot = {
  build(r) {
    const { box } = r, yellow = '#ffcc33', dark = '#3b3344'
    r.floats = true
    r.root.rotation.y = -0.5
    r.neck.rotation.y = 0.36
    // Hangs in the air: the body behind, striped, with a sting.
    const back = turn(at(group(), 0, 0.78, -0.08), 0.32)
    back.add(box.ball(yellow, 0.36, 0.34, 0.44))
    for (const [z, k] of [[-0.02, 1], [-0.24, 0.85]] as const) back.add(at(box.ball(dark, 0.362 * k + 0.012, 0.342 * k + 0.012, 0.085), 0, 0, z))
    back.add(turn(at(box.rod(dark, 0.05, 0.16, 0.004), 0, 0, -0.5), -Math.PI / 2))
    r.body.add(back)
    at(r.neck, 0, 0.98, 0.26)
    at(r.head, 0, 0.1, 0.06)
    skull(r, yellow, [0.4, 0.36, 0.34])
    eyes(r, { yaw: 0.42, pitch: 0.02 })
    grin(r, -0.44, 0.08)
    cheeks(r, '#ff9d6b')
    for (const s of [-1, 1]) {
      const feeler = at(group(turn(at(box.pill(dark, 0.016, 0.16), 0, 0.09), 0.2), at(box.ball(dark, 0.042), 0, 0.19, 0.03)), s * 0.15, 0.31, 0.08)
      feeler.rotation.z = -s * 0.35
      r.ears.push(feeler)
      r.head.add(feeler)
      const wing = at(group(at(box.ball('#bfe6ff', 0.17, 0.34, 0.025, { opacity: 0.72, rough: 0.15 }), 0, 0.3), at(box.ball('#e6f6ff', 0.09, 0.2, 0.03, { opacity: 0.6, rough: 0.15 }), 0, 0.26)), s * 0.12, 1.06, -0.12)
      wing.rotation.z = -s * 0.75
      r.part(s < 0 ? 'wingL' : 'wingR', wing)
      const hinge = s < 0 ? r.armL : r.armR
      at(hinge, s * 0.2, 0.72, 0.28)
      hinge.rotation.z = s * 0.3
      hinge.add(at(box.pill(dark, 0.034, 0.14), 0, -0.09))
      for (const z of [0.02, -0.2]) { const leg = at(group(at(box.pill(dark, 0.03, 0.11), 0, -0.07)), s * 0.16, 0.5, z); r.legs.push(leg); r.body.add(leg) }
    }
    r.bits('pollen', 7, () => box.ball('#ffd96a', 0.03))
  },
  // Zigzags in and hovers.
  enter(r, p) {
    const q = clamp(p / 0.74), left = 1 - ease(q)
    beat(r, p * 130, 1 - span(p, 0.92, 1))
    r.move(1.75 * left)
    r.size(0.5 + 0.5 * q)
    r.hop(Math.sin(q * 15) * 0.42 * left + 0.24 * left)
    r.body.rotation.z += Math.cos(q * 15) * 0.3 * left
    r.legs.forEach((leg, i) => { leg.rotation.x += Math.sin(p * 30 + i) * 0.3 * left })
    r.spin(shake(p, 1, 0.7, 1) * 0.3)
  },
  // Wipes its feelers.
  idle(r, p) {
    const on = hold(p, 0, 0.14, 0.82, 0.96), rub = Math.sin(p * 30)
    beat(r, p * 90, 0.5 * bump(p))
    r.arm(-1, -0.1 * on, (2.35 + rub * 0.25) * on)
    r.arm(1, -0.1 * on, (2.35 - rub * 0.25) * on)
    r.ears[0]!.rotation.x += (0.35 + rub * 0.3) * on
    r.ears[1]!.rotation.x += (0.35 - rub * 0.3) * on
    r.nod(0.14 * on)
    r.shut(hold(p, 0.3, 0.36, 0.7, 0.76))
  },
  // The waggle dance that tells where the flowers are.
  happy(r, p) {
    const on = hold(p, 0, 0.12, 0.86, 1), a = p * TAU * 2
    beat(r, p * 130, 1 - span(p, 0.92, 1))
    r.move(Math.sin(a) * 0.36 * on)
    r.hop((Math.sin(a * 2) * 0.16 + 0.1) * on)
    r.body.rotation.z += Math.sin(p * 90) * 0.12 * on
    r.spin(Math.sin(a) * 0.5 * on)
    r.burst('pollen', (p * 2) % 1, { y: 0.7, z: 0, wide: 0.9, up: 0.1, fall: 0.6 })
  },
}
function beat(r: Rig, phase: number, much = 1) {
  r.parts.wingL!.rotation.z += Math.sin(phase) * 0.42 * much
  r.parts.wingR!.rotation.z -= Math.sin(phase) * 0.42 * much
}

export const dragon: Mascot = {
  build(r) {
    const { box } = r, coat = '#2fae8c', gold = '#ffc94d', mane = '#d8327a', belly = '#ffe49a'
    r.floats = true
    // A long body wound once round itself, thinner towards the end.
    const n = 17
    for (let i = 0; i < n; i++) {
      const q = i / (n - 1), a = 0.35 - q * 5.6, w = 0.25 * (1 - q * 0.72)
      const joint = at(group(box.ball(coat, w, w * 0.94, w)), Math.sin(a) * 0.4 * (1 - Math.exp(-q * 7)), 0.98 - q * 0.74, -0.06 + Math.cos(a) * 0.2 * (1 - Math.exp(-q * 7)))
      joint.add(at(box.ball(belly, w * 0.72, w * 0.7, w * 0.5), 0, -w * 0.16, w * 0.62))
      if (i % 2 === 0 && i < n - 2) joint.add(at(box.rod(mane, w * 0.34, w * 0.8, 0.008), 0, w * 0.9, -w * 0.5))
      if (i === n - 1) joint.add(turn(at(box.ball(mane, 0.07, 0.2, 0.05), 0.14, 0.05), 0, 0, -1.0), turn(at(box.ball('#ff5f9a', 0.05, 0.15, 0.04), 0.1, 0.13), 0, 0, -0.5))
      r.part(`coil${i}`, joint)
    }
    at(r.neck, 0, 1.06, 0.04)
    at(r.head, 0, 0.22, 0.06)
    skull(r, coat, [0.38, 0.33, 0.33])
    r.head.add(at(box.box(coat, 0.42, 0.24, 0.34, 0.1), 0, -0.1, 0.34), at(box.ball(gold, 0.36, 0.05, 0.05), 0, 0.12, 0.26))
    r.part('jaw', at(group(at(box.box(belly, 0.34, 0.09, 0.28, 0.04), 0, -0.02, 0.14), ...[-0.12, 0.12].map(x => at(box.rod('#ffffff', 0.024, 0.06, 0.002), x, 0.04, 0.24))), 0, -0.24, 0.2), r.head)
    for (const s of [-1, 1]) {
      const eye = box.eye(INK, 0.046, 0.075)
      r.head.add(at(group(at(box.ball('#ffffff', 0.09, 0.1, 0.05), 0, 0, -0.03), group(eye)), s * 0.19, 0.12, 0.33), at(box.ball('#1f8a6d', 0.034, 0.028, 0.03), s * 0.1, -0.03, 0.51))
      r.eyes.push(eye)
      const horn = turn(at(group(turn(at(box.pill(gold, 0.034, 0.16), 0, 0.1), 0), turn(at(box.pill(gold, 0.024, 0.09), s * 0.05, 0.2), 0, 0, -s * 0.8)), s * 0.2, 0.26, -0.02), -0.3, 0, -s * 0.35)
      r.ears.push(horn)
      const feeler = turn(at(group(box.ring(gold, 0.13, 0.014, 2.4)), s * 0.24, -0.06, 0.5), 0, s < 0 ? Math.PI : 0, 0.2)
      r.part(s < 0 ? 'feelerL' : 'feelerR', feeler, r.head)
      r.head.add(horn, turn(at(box.ball(mane, 0.1, 0.2, 0.08), s * 0.35, 0.02, -0.12), 0, 0, s * 0.7), turn(at(box.ball('#ff5f9a', 0.08, 0.16, 0.07), s * 0.33, -0.18, -0.1), 0, 0, s * 1.1))
      const hinge = s < 0 ? r.armL : r.armR
      at(hinge, s * 0.22, 0.86, 0.12)
      hinge.rotation.z = s * 0.5
      hinge.add(at(box.pill(coat, 0.055, 0.13), 0, -0.1), at(box.ball(gold, 0.07, 0.06, 0.08), 0, -0.21, 0.02))
    }
    r.prop('cloud', at(box.cloud('#ffffff', 0.8), 0, 0.16, 0.1))
    r.prop('puff', box.ring('#e6eaf5', 0.13, 0.045, TAU, { opacity: 0.85 }))
    r.prop('pearl', box.ball('#fff3c9', 0.09, 0.09, 0.09, { glow: [0.5, 1.2], rough: 0.15 }))
  },
  // Winds itself out of a cloud.
  enter(r, p) {
    const cloud = r.show('cloud'), out = span(p, 0.2, 0.74)
    cloud.position.x += 1.2 * (1 - span(p, 0, 0.3))
    cloud.position.y += Math.sin(p * 8) * 0.03
    cloud.scale.multiplyScalar(Math.max(0.001, span(p, 0, 0.16) * 1.5 * (1 - span(p, 0.74, 0.96))))
    r.body.scale.multiplyScalar(Math.max(0.001, out))
    r.spin((1 - out) * -TAU)
    r.hop(bump(p, 0.3, 0.8) * 0.35)
    wind(r, p * 9, 1 - span(p, 0.8, 1))
    r.parts.jaw!.rotation.x += 0.4 * bump(p, 0.74, 0.98)
    r.arms(bump(p, 0.7, 1) * 0.8)
  },
  // Puffs out a ring of smoke.
  idle(r, p) {
    const q = clamp((p - 0.24) / 0.66), puff = r.show('puff')
    puff.visible = q > 0 && q < 1
    puff.position.set(0, 1.2 + q * 0.3, 0.75 + q * 0.3)
    puff.scale.multiplyScalar(Math.max(0.001, 0.4 + q * 1.5) * (1 - span(q, 0.7, 1)))
    r.nod(-0.18 * bump(p, 0, 0.26) + 0.12 * bump(p, 0.2, 0.44))
    r.parts.jaw!.rotation.x += 0.35 * bump(p, 0.18, 0.44)
    r.head.scale.multiplyScalar(1 + 0.05 * bump(p, 0.04, 0.26))
    wind(r, p * 5, 0.5 * bump(p))
    r.shut(hold(p, 0.56, 0.62, 0.8, 0.86))
  },
  // Chases a pearl.
  happy(r, p) {
    const on = hold(p, 0, 0.12, 0.86, 1), a = p * TAU * 1.5 + 0.4, pearl = r.show('pearl')
    pearl.position.set(Math.sin(a) * 0.74, 1.45 + Math.sin(a * 2) * 0.26, 0.62)
    pearl.scale.multiplyScalar(Math.max(0.001, on * 1.1))
    r.look(Math.sin(a) * 0.6 * on)
    r.nod(-0.24 * on - Math.sin(a * 2) * 0.16 * on)
    r.move(Math.sin(a - 0.5) * 0.24 * on)
    r.arm(-1, 0.9 * on * Math.max(0, -Math.sin(a)), 1.5 * on)
    r.arm(1, 0.9 * on * Math.max(0, Math.sin(a)), 1.5 * on)
    r.parts.jaw!.rotation.x += 0.35 * on
    wind(r, p * 14, on)
  },
  time: [2.8, 2.4, 2.2],
}
/** A wave through the long body. */
function wind(r: Rig, phase: number, on: number) {
  for (let i = 0; i < 17; i++) r.parts[`coil${i}`]!.position.x += Math.sin(phase - i * 0.5) * 0.07 * on * (i / 17)
  for (const s of ['feelerL', 'feelerR']) r.parts[s]!.rotation.z += Math.sin(phase) * 0.2 * on
}

export const ghost: Mascot = {
  build(r) {
    const { box } = r, sheet = '#f3effc'
    r.floats = true
    const cape = box.mesh(new LatheGeometry([[0, 1.42], [0.16, 1.4], [0.31, 1.3], [0.41, 1.12], [0.44, 0.9], [0.45, 0.6], [0.5, 0.34], [0.54, 0.22]].map(([x, y]) => new Vector2(x, y)).reverse(), 48), sheet)
    // The hem waves.
    const place = cape.geometry.attributes.position!
    for (let i = 0; i < place.count; i++) {
      const y = place.getY(i)
      if (y < 0.5) { const a = Math.atan2(place.getX(i), place.getZ(i)), low = (0.5 - y) / 0.28; place.setY(i, y + Math.cos(a * 7) * 0.075 * low) }
    }
    cape.geometry.computeVertexNormals()
    // Closed from below, so nobody looks inside.
    r.body.add(cape, at(box.ball(sheet, 0.5, 0.12, 0.5), 0, 0.32))
    at(r.neck, 0, 0.98)
    at(r.head, 0, 0.04)
    r.skull = [0.43, 0.42, 0.43]
    const open = box.eye(INK, 0.06, 0.1)
    face(r, group(open), 0.36, 0.1, 1.0)
    r.eyes.push(open)
    // It winks with the other one.
    face(r, group(turn(at(box.pill(INK, 0.017, 0.1), 0, 0.03), 0, 0, 1.15), turn(at(box.pill(INK, 0.017, 0.1), 0, -0.03), 0, 0, -1.15)), -0.36, 0.08, 1.01)
    r.part('mouth', grin(r, -0.3, 0.14, { tongue: '#ff3d6e' }), r.head)
    r.part('tongue', face(r, group(at(box.ball('#ff3d6e', 0.075, 0.12, 0.03), 0, -0.12, 0.035)), 0, -0.36, 1.02), r.head)
    cheeks(r, '#ffb3d0', 0.74, -0.12)
    for (const [s, hinge] of [[-1, r.armL], [1, r.armR]] as const) {
      at(hinge, s * 0.4, 0.86, 0.06)
      hinge.rotation.z = s * 1.0
      hinge.add(at(box.ball(sheet, 0.085, 0.17, 0.085), 0, -0.13))
    }
  },
  // Fades in through the edge.
  enter(r, p) {
    const q = ease(p / 0.7), left = 1 - q
    r.move(1.5 * left)
    r.size(0.55 + 0.45 * q)
    r.hop(Math.sin(p * 11) * 0.12 * (1 - span(p, 0.8, 1)) + 0.3 * left)
    r.body.rotation.z += -0.34 * left + Math.sin(p * 11) * 0.06 * (1 - p)
    r.body.scale.x *= 1 - 0.25 * left
    r.arms(0.5 * bump(p, 0.5, 1), 0.7 * left)
  },
  // Sticks out its tongue.
  idle(r, p) {
    const on = hold(p, 0.08, 0.2, 0.74, 0.88)
    r.parts.tongue!.scale.y *= 1 + (0.75 + Math.sin(p * 40) * 0.15) * on
    r.tilt(0.2 * on)
    r.body.rotation.z += 0.08 * on
    r.arms(0.5 * on)
    r.shut(hold(p, 0.3, 0.36, 0.66, 0.72))
  },
  // Stretches out: boo! And loops the loop.
  happy(r, p) {
    const boo = hold(p, 0, 0.14, 0.24, 0.4), loop = ease((p - 0.36) / 0.52)
    r.body.scale.multiplyScalar(1 + 0.22 * boo)
    r.arms(1.2 * boo + 0.5 * bump(p, 0.36, 0.9))
    r.parts.mouth!.scale.multiplyScalar(1 + 0.6 * boo)
    r.tumble(0, loop * TAU, 0.82)
    r.move(Math.sin(loop * TAU) * 0.26)
    r.hop(bump(p, 0.36, 0.9) * 0.32)
  },
}
