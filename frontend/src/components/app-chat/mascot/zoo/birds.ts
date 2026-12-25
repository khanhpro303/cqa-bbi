/** Birds, hatched or not quite. */
import { LatheGeometry, Vector2 } from 'three'
import {
  at, beak, bird, bump, cheeks, clamp, come, ease, eyes, face, group, hold, hopping, shake, skull, span, tail, TAU, turn, wideEyes, type Mascot, type Rig,
} from '../rig'

const YELLOW = '#ffd23f'

/** Small notes a bird sings. */
function feathers(r: Rig, color: string, n = 5) {
  r.bits('feathers', n, () => group(r.box.ball(color, 0.035, 0.085, 0.012), at(r.box.pill('#ffffff', 0.006, 0.1), 0, 0, 0.01)))
}

export const chick: Mascot = {
  build(r) {
    const { box } = r
    bird(r, { color: YELLOW, belly: '#ffe894', w: 0.38, h: 0.36, wing: '#ffc21f', wingLen: 0.16, headY: 0.7, stand: 0.12 })
    skull(r, YELLOW, [0.37, 0.34, 0.33])
    eyes(r, { yaw: 0.44, pitch: 0.1 })
    beak(r, '#ff9a2e', 0.075, 0.13, -0.1)
    cheeks(r, '#ffab6b', 0.74, -0.16)
    for (const a of [-0.5, 0, 0.5]) r.head.add(turn(at(box.pill('#ffc21f', 0.018, 0.09), a * 0.09, 0.37, 0), 0, 0, -a))
    r.bits('grains', 5, () => box.ball('#e9a83a', 0.028, 0.02, 0.02))
    feathers(r, YELLOW)
  },
  // Quick little steps, and a stumble.
  enter(r, p) {
    come(r, p, { until: 0.6, turned: 1.1 })
    const go = 1 - span(p, 0.52, 0.6), trip = hold(p, 0.6, 0.7, 0.78, 0.9)
    r.walk(p * 34, 0.7 * go)
    r.body.rotation.z += Math.sin(p * 100) * 0.09 * go
    r.lean(0.62 * trip)
    r.arms(1.5 * trip + bump(p, 0.78, 1) * 0.6)
    r.hop(bump(p, 0.8, 0.96) * 0.14)
    r.look(shake(p, 1, 0.8, 1) * 0.3)
  },
  // Pecks at grains.
  idle(r, p) {
    const on = hold(p, 0, 0.12, 0.8, 0.94), peck = Math.max(0, Math.sin(p * 32)) * on
    const grains = r.show('grains')
    grains.position.set(0, 0.03, 0.62)
    grains.children.forEach((g, i) => { g.position.set((i - 2) * 0.13, 0, (i % 2) * 0.1); g.visible = p < 0.24 + i * 0.12 && p > 0.03 })
    r.lean(0.34 * on + peck * 0.42)
    r.nod(peck * 0.45)
    r.arms(0.24 * on)
    r.look(shake(p, 1.5) * 0.3)
  },
  // Beats its stubby wings and almost flies.
  happy(r, p) {
    const on = hold(p, 0, 0.14, 0.8, 0.96)
    r.arms((1.15 + Math.sin(p * 110) * 0.75) * on)
    r.hop(0.42 * hold(p, 0.12, 0.42, 0.62, 0.8) + Math.sin(p * 40) * 0.025 * on)
    r.squash(bump(p, 0.78, 0.96) * 0.22 - 0.05 * on)
    r.legs.forEach((leg, i) => { leg.rotation.x += Math.sin(p * 60 + i * Math.PI) * 0.5 * on })
    r.nod(-0.2 * on)
    r.burst('feathers', clamp((p - 0.2) / 0.7), { y: 0.7, wide: 0.9, up: 0.2, fall: 0.5 })
  },
}

export const hatchingChick: Mascot = {
  build(r) {
    const { box } = r, shell = '#f3eefc'
    // Half a shell with a jagged edge, once below and once above.
    const cup = (up: number) => {
      const teeth = 11, half = box.mesh(new LatheGeometry(Array.from({ length: 15 }, (_, i) => { const a = (i / 14) * Math.PI * 0.5; return new Vector2(Math.sin(a) * 0.52, -Math.cos(a) * 0.5) }), 33), shell)
      const edge = group(half)
      for (let i = 0; i < teeth; i++) {
        const a = (i / teeth) * TAU, tooth = box.rod(shell, 0.15, 0.2, 0.012)
        tooth.scale.z = 0.24
        edge.add(turn(at(tooth, Math.sin(a) * 0.5, 0.07, Math.cos(a) * 0.5), 0, a))
      }
      if (up < 0) edge.rotation.x = Math.PI
      return edge
    }
    r.body.add(at(box.ball(YELLOW, 0.42, 0.42, 0.4), 0, 0.56))
    at(r.neck, 0, 0.82)
    at(r.head, 0, 0.18)
    skull(r, YELLOW, [0.37, 0.34, 0.33])
    eyes(r, { yaw: 0.4, pitch: 0.08 })
    beak(r, '#ff8a2e', 0.075, 0.12, -0.12)
    cheeks(r, '#ffab6b', 0.72, -0.18)
    for (const a of [-0.4, 0.4]) r.head.add(turn(at(box.pill('#ffc21f', 0.02, 0.1), a * 0.12, 0.36, 0), 0, 0, -a))
    for (const [s, wing] of [[-1, r.armL], [1, r.armR]] as const) {
      at(wing, s * 0.4, 0.74, 0.08)
      wing.rotation.z = s * 1.25
      wing.add(at(box.ball('#ffc21f', 0.07, 0.19, 0.13), 0, -0.14))
    }
    r.part('shell', at(cup(1), 0, 0.5, 0))
    r.prop('lid', at(cup(-1), 0, 0.62, 0))
    r.prop('hat', at(cup(-1), 0, 0.2, 0), r.head)
    r.bits('chips', 7, i => turn(box.rod(shell, 0.05, 0.08, 0.004), i, i * 2))
  },
  // An egg rolls in, cracks, and up pops the chick.
  enter(r, p) {
    const left = 1 - ease(p / 0.42), open = span(p, 0.62, 0.72)
    r.move(1.8 * left)
    r.tumble(0, -left * TAU * 0.6 + shake(p, 5, 0.42, 0.64) * 0.16, 0.5)
    const lid = r.show('lid')
    // The lid belongs to the ground: carry it along with the egg until it opens.
    const a = r.body.rotation.z
    lid.position.set(r.body.position.x - Math.sin(a) * 0.5, r.body.position.y + Math.cos(a) * 0.5 + open * 1.0 - span(p, 0.72, 0.95) * 1.5, -0.35 * open)
    lid.rotation.z = a + open * 2.4
    lid.visible = p < 0.93
    const inside = 1 - span(p, 0.62, 0.74)
    r.neck.position.y -= 0.46 * inside
    r.head.scale.multiplyScalar(1 - 0.24 * inside)
    r.arms(-1.0 * inside)
    r.armL.scale.multiplyScalar(Math.max(0.01, 1 - inside))
    r.armR.scale.multiplyScalar(Math.max(0.01, 1 - inside))
    r.burst('chips', clamp((p - 0.63) / 0.3), { y: 0.62, z: 0.4, wide: 1.1, up: 0.8, fall: 1.4 })
    r.arms(bump(p, 0.72, 0.96) * 0.9)
    r.neck.position.y += bump(p, 0.7, 0.9) * 0.1
  },
  // Ducks into its shell and peeks out.
  idle(r, p) {
    const down = hold(p, 0.04, 0.16, 0.38, 0.48) + 0.55 * hold(p, 0.38, 0.48, 0.78, 0.9)
    r.neck.position.y -= 0.42 * down
    r.head.scale.multiplyScalar(1 - 0.14 * down)
    r.arms(-0.6 * down)
    r.look(shake(p, 1, 0.46, 0.84) * 0.8)
    r.body.rotation.z += shake(p, 3, 0.1, 0.4) * 0.05
  },
  // Throws the lid up and wears it.
  happy(r, p) {
    const q = span(p, 0.08, 0.3), down = span(p, 0.3, 0.52), off = span(p, 0.86, 1)
    const hat = r.show('hat')
    hat.position.y += q * (1 - down) * 1.0 + 0.02
    hat.rotation.z = (1 - down) * 3 + Math.sin(p * 22) * 0.1 * down
    hat.scale.multiplyScalar(Math.max(0.001, q * 0.86 * (1 - off)))
    r.arms(0.9 * hold(p, 0, 0.12, 0.8, 1) + Math.sin(p * 60) * 0.35 * hold(p, 0.5, 0.56, 0.82, 0.9))
    r.squash(bump(p, 0.48, 0.62) * 0.14)
    r.hop(bump(p, 0.6, 0.74) * 0.16 + bump(p, 0.74, 0.88) * 0.12)
    r.nod(-0.24 * q * (1 - down))
  },
  time: [3, 2.2, 2.2],
}

export const owl: Mascot = {
  build(r) {
    const { box } = r, coat = '#7a5545', dark = '#5d3f35'
    bird(r, { color: coat, belly: '#ffcfa8', w: 0.38, h: 0.44, wing: dark, wingLen: 0.3, headY: 0.84, feet: '#ff8a3c' })
    for (const [y, xs] of [[0.62, [-0.12, 0.12]], [0.48, [-0.2, 0, 0.2]], [0.34, [-0.12, 0.12]]] as const) for (const x of xs) r.body.add(at(box.ball('#e39c74', 0.035, 0.022, 0.012), x, y, 0.365 - Math.abs(x) * 0.14))
    skull(r, coat, [0.46, 0.37, 0.36])
    wideEyes(r, '#ffd21f', { yaw: 0.46, pitch: 0.06, size: 0.17, rim: dark })
    beak(r, '#ff9a2e', 0.055, 0.12, -0.3)
    for (const s of [-1, 1]) {
      const tuft = turn(at(group(box.rod(dark, 0.1, 0.24, 0.012)), s * 0.32, 0.34, 0.02), 0, 0, -s * 0.72)
      r.ears.push(tuft)
      r.head.add(tuft)
    }
    r.prop('branch', turn(at(box.rod('#a9795a', 0.05, 1.7), 0, 0.03, 0.04), 0, 0, Math.PI / 2))
    feathers(r, '#c79a7e')
  },
  // Glides in without a sound.
  enter(r, p) {
    const q = clamp(p / 0.66), left = 1 - ease(q)
    r.move(1.6 * left, -0.6 * left)
    r.size(0.5 + 0.5 * q)
    r.hop(1.25 * left ** 1.4 + Math.sin(q * Math.PI) * 0.1)
    const open = 1 - span(p, 0.6, 0.78)
    r.arms((1.35 + Math.sin(p * 9) * 0.1) * open)
    r.spin(-0.7 * left)
    r.lean(0.5 * left)
    r.body.rotation.z += -0.3 * left
    r.squash(bump(p, 0.66, 0.84) * 0.14)
    r.shut(hold(p, 0.82, 0.86, 0.9, 0.95))
  },
  // Turns its head much too far round.
  idle(r, p) {
    const right = hold(p, 0.02, 0.24, 0.44, 0.56), far = hold(p, 0.5, 0.7, 0.86, 1)
    r.look(1.5 * right - 2.6 * far)
    r.tilt(0.34 * hold(p, 0.26, 0.34, 0.4, 0.48))
    r.shut(hold(p, 0.3, 0.34, 0.36, 0.4))
  },
  // Puffs up and spreads its wings.
  happy(r, p) {
    const on = hold(p, 0, 0.18, 0.8, 1)
    r.body.scale.multiplyScalar(1 + 0.12 * on)
    r.arms((1.6 + Math.sin(p * 40) * 0.2) * on)
    r.body.rotation.z += shake(p, 3) * 0.12
    r.hop(hopping(clamp((p - 0.2) / 0.6), 2) * 0.12)
    r.shut(hold(p, 0.34, 0.42, 0.66, 0.74))
    r.burst('feathers', clamp((p - 0.16) / 0.74), { y: 1.0, wide: 1.0, up: 0.2, fall: 0.5 })
  },
}

export const parrot: Mascot = {
  build(r) {
    const { box } = r, red = '#f0345c'
    r.root.rotation.y = -0.5
    r.neck.rotation.y = 0.36
    bird(r, { color: red, belly: '#ff6a7c', w: 0.3, h: 0.42, wing: '#ffc72e', wingLen: 0.26, headY: 0.8, feet: '#ff9a2e' })
    for (const wing of [r.armL, r.armR]) wing.add(at(box.ball('#2f8df5', 0.06, 0.16, 0.13), 0, -0.42), at(box.ball(red, 0.076, 0.1, 0.17), 0, -0.03))
    skull(r, red, [0.36, 0.35, 0.34])
    for (const s of [-1, 1]) face(r, box.ball('#ffffff', 0.13, 0.14, 0.05), s * 0.62, 0.02, 0.92)
    eyes(r, { yaw: 0.6, pitch: 0.06, w: 0.044, h: 0.064, out: 1.06 })
    const hook = group(box.ball('#ffc72e', 0.1, 0.12, 0.13), turn(at(box.rod('#ffb01f', 0.07, 0.15, 0.008), 0, -0.12, 0.07), Math.PI - 0.25))
    face(r, hook, 0, -0.1, 1.0)
    for (const [i, c] of ['#ffc72e', '#ff8a3c', '#f0345c'].entries()) {
      const plume = turn(at(group(at(box.ball(c, 0.035, 0.12, 0.02), 0, 0.1)), 0, 0.3, -0.02 - i * 0.07), -0.5 - i * 0.35)
      r.ears.push(plume)
      r.head.add(plume)
    }
    tail(r, '#2f8df5', { n: 4, from: 0.075, to: 0.05, len: 0.13, pos: [0, 0.3, -0.2], tilt: -2.3, bend: 0.06, tip: '#ffc72e' })
    r.bits('notes', 4, i => { const c = ['#8b7bf0', '#2f8df5', '#f0345c', '#ffb01f'][i]!; return group(box.ball(c, 0.045, 0.036, 0.03), at(box.pill(c, 0.011, 0.12), 0.036, 0.08), turn(at(box.pill(c, 0.013, 0.05), 0.066, 0.135), 0, 0, 1)) })
  },
  // Flaps in and lands sideways.
  enter(r, p) {
    const q = clamp(p / 0.6), left = 1 - ease(q), air = 1 - span(p, 0.52, 0.62)
    r.move(1.7 * left)
    r.size(0.6 + 0.4 * q)
    r.hop((0.75 * left + 0.3) * air + Math.sin(p * 60) * 0.05 * air)
    r.arms((1.2 + Math.sin(p * 60) * 0.8) * air)
    r.spin(-1.35 * (1 - span(p, 0.72, 0.92)))
    r.legs.forEach((leg, i) => { leg.rotation.x += Math.sin(p * 40 + i * 3) * 0.4 * air })
    r.squash(bump(p, 0.6, 0.76) * 0.2)
    r.body.rotation.z += shake(p, 2, 0.62, 0.95) * 0.22
    r.perk(-0.6 * bump(p, 0.7, 1))
  },
  // Preens a wing.
  idle(r, p) {
    const on = hold(p, 0, 0.18, 0.82, 1), nibble = Math.sin(p * 50) * 0.06 * on
    r.look(0.95 * on)
    r.nod(0.5 * on + nibble)
    r.tilt(-0.28 * on)
    r.arm(1, 0.85 * on, 0.35 * on)
    r.shut(hold(p, 0.3, 0.36, 0.7, 0.76))
  },
  // Crest up, and a head-bobbing dance.
  happy(r, p) {
    const on = hold(p, 0, 0.12, 0.86, 1), beat = Math.sin(p * 30)
    r.perk((0.55 + Math.abs(beat) * 0.2) * on)
    r.head.position.y += Math.abs(beat) * 0.09 * on
    r.nod(beat * 0.24 * on)
    r.move(Math.sin(p * 15) * 0.12 * on)
    r.body.rotation.z += Math.sin(p * 15) * 0.14 * on
    r.legs.forEach((leg, i) => { leg.position.y += Math.max(0, i ? beat : -beat) * 0.07 * on })
    r.arms(0.5 * Math.abs(beat) * on)
    r.burst('notes', clamp((p - 0.1) / 0.8), { x: 0.2, y: 1.1, z: 0.35, wide: 0.9, up: 0.7, fall: 0.1 })
  },
}

export const penguin: Mascot = {
  build(r) {
    const { box } = r, coat = '#4b3f8f'
    bird(r, { color: coat, belly: '#ffffff', w: 0.38, h: 0.46, wing: coat, wingLen: 0.27, headY: 0.88, stand: 0.06, feet: '#ff8a2e' })
    for (const foot of r.legs) foot.add(at(box.ball('#ff8a2e', 0.13, 0.04, 0.16), 0, -0.02, 0.1))
    skull(r, coat, [0.39, 0.35, 0.34])
    for (const s of [-1, 1]) face(r, box.ball('#ffffff', 0.18, 0.2, 0.07), s * 0.34, -0.06, 0.88)
    eyes(r, { yaw: 0.36, pitch: 0.06, w: 0.044, h: 0.07, out: 1.05 })
    beak(r, '#ff8a2e', 0.075, 0.16, -0.2)
    cheeks(r, '#ffb3bd', 0.74, -0.24, 0.05)
    r.bits('snow', 8, () => box.ball('#e8f4ff', 0.035, 0.035, 0.035))
  },
  // Slides in on its belly and pops upright.
  enter(r, p) {
    const q = ease(p / 0.6), flat = 1 - span(p, 0.6, 0.74)
    r.move(1.8 * (1 - q))
    r.spin(-1.4 * (1 - span(p, 0.6, 0.8)))
    r.tumble(1.35 * flat, 0, 0.32)
    r.neck.rotation.x -= 1.0 * flat
    r.arms(0.9 * flat, -0.4 * flat)
    r.burst('snow', (p * 3) % 1 * (p < 0.6 ? 1 : 0), { x: 0.4, y: 0.06, z: 0.2, wide: 0.7, up: 0.35, fall: 0.6 })
    r.hop(bump(p, 0.62, 0.8) * 0.22)
    r.squash(bump(p, 0.78, 0.94) * 0.18)
    r.arms(bump(p, 0.7, 0.96) * 0.8)
  },
  // Shuffles, then tucks its beak away.
  idle(r, p) {
    const step = hold(p, 0, 0.06, 0.4, 0.46), nap = hold(p, 0.48, 0.62, 0.86, 1), s = Math.sin(p * 44)
    r.body.rotation.z += s * 0.13 * step
    r.legs.forEach((leg, i) => { leg.position.y += Math.max(0, i ? s : -s) * 0.06 * step })
    r.arms(0.35 * step)
    r.nod(0.52 * nap)
    r.look(0.5 * nap)
    r.shut(nap)
    r.squash(0.05 * nap)
  },
  // Beak up, flippers flapping.
  happy(r, p) {
    const on = hold(p, 0, 0.14, 0.84, 1)
    r.nod(-0.55 * on)
    r.arms((1.0 + Math.sin(p * 70) * 0.6) * on)
    r.hop(hopping(clamp((p - 0.1) / 0.75), 4) * 0.14)
    r.spin(shake(p, 1.5) * 0.5)
    r.shut(hold(p, 0.24, 0.32, 0.7, 0.78))
  },
}
