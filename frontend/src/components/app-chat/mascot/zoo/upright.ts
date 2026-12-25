/** Those that sit up or stand on two legs. */
import {
  at, bump, cheeks, clamp, come, ease, eyes, face, grin, group, hold, hopping, longEars, muzzle, nose, roundEars, shake, skull, smile, span, tail, TAU, turn,
  upright, whiskers, type Mascot, type Rig,
} from '../rig'

const INK = '#2f2530'

/** The face bears share: a pale muzzle, a dark nose and a small smile. */
function bearFace(r: Rig, pale: string, pitch = -0.32) {
  muzzle(r, pale, 0.18, 0.14, 0.12, pitch)
  nose(r, INK, 0.058, 0.042, pitch + 0.16, 1.24)
  smile(r, pitch - 0.13, 0.045, INK, 1.24)
}

export const bear: Mascot = {
  build(r) {
    upright(r, { color: '#8a5a44', belly: '#d9a57e', w: 0.42, h: 0.42, paw: '#6f4636', arm: 0.12 })
    skull(r, '#8a5a44', [0.5, 0.43, 0.4])
    roundEars(r, '#8a5a44', '#e0a98a', 0.16, 0.37, 0.28)
    eyes(r, { yaw: 0.38, pitch: 0.06 })
    bearFace(r, '#e8bf9c')
    r.bits('dust', 6, () => r.box.ball('#e8d8c4', 0.06, 0.05, 0.06, { opacity: 0.8 }))
  },
  // Waddles in heavily and sits down with a thud.
  enter(r, p) {
    come(r, p, { until: 0.62 })
    const go = 1 - span(p, 0.52, 0.62)
    r.walk(p * 8, 0.5 * go)
    r.body.rotation.z += Math.sin(p * 25) * 0.14 * go
    r.hop(bump(p, 0.6, 0.74) * 0.24)
    r.squash(bump(p, 0.72, 0.94) * 0.26)
    r.arms(bump(p, 0.62, 0.8) * 1.1)
    r.burst('dust', clamp((p - 0.73) / 0.27), { y: 0.06, z: 0.2, wide: 0.95, up: 0.2, fall: 0 })
  },
  // Rubs its back on the edge.
  idle(r, p) {
    const on = hold(p, 0, 0.18, 0.84, 1), rub = Math.sin(p * 30)
    r.move(0.3 * on)
    r.spin(-0.55 * on)
    r.squash(rub * 0.07 * on)
    r.body.position.y += rub * 0.03 * on
    r.tilt(0.16 * on)
    r.shut(on)
    r.arms(0.25 * on)
  },
  // Pats its belly.
  happy(r, p) {
    const on = hold(p, 0, 0.14, 0.86, 1), pat = Math.sin(p * 44)
    r.arm(-1, -0.75 * on, (0.75 + pat * 0.22) * on)
    r.arm(1, -0.75 * on, (0.75 - pat * 0.22) * on)
    r.squash(Math.abs(pat) * 0.05 * on)
    r.nod(-0.12 * on)
    r.tilt(shake(p, 2) * 0.12)
    r.shut(hold(p, 0.2, 0.3, 0.8, 0.9))
  },
}

export const hamster: Mascot = {
  build(r) {
    const { box } = r, coat = '#f6b98d'
    upright(r, { color: coat, belly: '#fff1df', w: 0.38, h: 0.33, arm: 0.075, armLen: 0.1, foot: 0.1, paw: '#ff9d9d', headY: 0.66 })
    skull(r, coat, [0.48, 0.4, 0.38])
    roundEars(r, coat, '#ff8f94', 0.19, 0.34, 0.24, 0.6)
    face(r, box.ball('#fff1df', 0.32, 0.18, 0.1), 0, -0.4, 0.86)
    eyes(r, { yaw: 0.4, pitch: 0.04, w: 0.054 })
    nose(r, '#f9516f', 0.04, 0.032, -0.2, 1.05)
    smile(r, -0.36, 0.036, INK, 1.04)
    whiskers(r, '#b58468')
    for (const s of [-1, 1]) r.part(s < 0 ? 'cheekL' : 'cheekR', face(r, box.ball('#ffd3b5', 0.13, 0.11, 0.08), s * 0.64, -0.38, 0.92), r.head)
    // The wheel it arrives in.
    const wheel = group(box.ring('#7fb7f0', 0.78, 0.035), turn(at(box.ring('#7fb7f0', 0.78, 0.035), 0, 0, -0.42), 0))
    for (let i = 0; i < 14; i++) { const a = (i / 14) * TAU; wheel.add(at(turn(box.pill('#bcdcfb', 0.018, 0.4), Math.PI / 2), Math.cos(a) * 0.78, Math.sin(a) * 0.78, -0.21)) }
    r.prop('wheel', at(wheel, 0, 0.8, 0.08))
    const seed = group(box.ball('#6b4a3a', 0.035, 0.065, 0.02), at(box.ball('#f3e3c6', 0.012, 0.045, 0.022), 0, 0))
    r.prop('seed', at(seed, 0, -0.2, 0.52), r.head)
    r.bits('seeds', 8, () => seed.clone())
  },
  // Runs in, in its wheel.
  enter(r, p) {
    const q = clamp(p / 0.62), left = (1 - q) ** 1.5
    r.move(1.8 * left)
    r.size(0.72 + 0.28 * span(p, 0.5, 0.8))
    const wheel = r.show('wheel')
    wheel.rotation.z = -left * 1.8 / 0.78
    wheel.scale.multiplyScalar(Math.max(0.001, 1 - span(p, 0.64, 0.8)))
    r.spin(-1.1 * (1 - span(p, 0.6, 0.78)))
    r.walk(p * 26, 0.9 * (1 - span(p, 0.56, 0.66)))
    r.hop(0.05 * (1 - span(p, 0.6, 0.7)) + bump(p, 0.7, 0.9) * 0.2)
  },
  // Stuffs its cheeks.
  idle(r, p) {
    const full = hold(p, 0.15, 0.6, 0.82, 0.96), eat = hold(p, 0, 0.08, 0.62, 0.7)
    r.parts.cheekL!.scale.multiplyScalar(1 + full * 0.75)
    r.parts.cheekR!.scale.multiplyScalar(1 + full * 0.75)
    r.arms(-0.55 * eat, 1.75 * eat)
    r.show('seed').scale.multiplyScalar(Math.max(0.001, eat * (0.6 + 0.4 * Math.abs(Math.cos(p * 16)))))
    r.head.position.y += Math.sin(p * 60) * 0.008 * eat
    r.shut(hold(p, 0.72, 0.78, 0.86, 0.9))
  },
  // Too much: the cheeks pop and seeds fly.
  happy(r, p) {
    const full = span(p, 0, 0.3) * (1 - span(p, 0.32, 0.38))
    r.parts.cheekL!.scale.multiplyScalar(1 + full * 1.1)
    r.parts.cheekR!.scale.multiplyScalar(1 + full * 1.1)
    r.head.rotation.z += Math.sin(p * 90) * 0.03 * full
    r.burst('seeds', clamp((p - 0.33) / 0.5), { y: 0.85, z: 0.5, wide: 1.1, up: 0.7, fall: 1.2 })
    r.squash(-0.08 * full + bump(p, 0.33, 0.5) * 0.18)
    r.arms(1.7 * hold(p, 0.36, 0.48, 0.74, 0.9))
    r.hop(bump(p, 0.44, 0.64) * 0.26 + bump(p, 0.66, 0.84) * 0.18)
  },
}

export const koala: Mascot = {
  build(r) {
    const { box } = r, coat = '#a3a3b3'
    upright(r, { color: coat, belly: '#e9e6f0', w: 0.36, h: 0.36, paw: '#7d7b90', headY: 0.76 })
    skull(r, coat, [0.48, 0.41, 0.38])
    roundEars(r, coat, '#e3cfe0', 0.23, 0.38, 0.18, 0.75)
    eyes(r, { yaw: 0.46, pitch: 0.08 })
    face(r, box.ball('#4a4358', 0.1, 0.15, 0.09, { rough: 0.35 }), 0, -0.16, 1.02)
    smile(r, -0.52, 0.042, INK, 1.0)
    cheeks(r, '#ff9fb0', 0.76, -0.3)
    const trunk = group(at(box.rod('#a9795a', 0.13, 2.6), 0, 1.3), at(box.ball('#7fb58a', 0.05, 0.015, 0.16), -0.2, 1.75, 0.02), turn(at(box.ball('#8fc79a', 0.05, 0.015, 0.16), -0.24, 1.95, 0), 0, 0.4, 0.5))
    r.prop('trunk', at(trunk, 0.44, 0, 0.16))
    r.prop('z', at(group(...[0, 1].map(i => at(box.pill('#8fa6ff', 0.013, 0.07), 0, i ? -0.045 : 0.045)), turn(box.pill('#8fa6ff', 0.013, 0.09), 0, 0, -0.75)), 0.42, 0.42, 0.2), r.head)
    for (const bar of r.props.z!.children.slice(0, 2)) bar.rotation.z = Math.PI / 2
  },
  // Slides down a trunk.
  enter(r, p) {
    const down = ease(p / 0.52), away = span(p, 0.62, 0.86)
    const trunk = r.show('trunk')
    trunk.scale.set(Math.max(0.001, 1 - away), 1, Math.max(0.001, 1 - away))
    r.body.position.y += 1.9 * (1 - down)
    const hug = 1 - span(p, 0.6, 0.76)
    embrace(r, hug)
    r.squash(bump(p, 0.5, 0.64) * 0.2)
  },
  // Nods off and catches itself.
  idle(r, p) {
    const sleep = span(p, 0.05, 0.6) * (1 - span(p, 0.66, 0.7)), start = bump(p, 0.66, 0.86)
    r.nod(0.42 * sleep - 0.16 * start)
    r.tilt(0.3 * sleep)
    r.lean(0, -0.1 * sleep)
    r.shut(sleep * 1.4)
    const z = r.show('z')
    z.scale.multiplyScalar(Math.max(0.001, bump(p, 0.22, 0.62) * 1.5))
    z.position.y += p * 0.4
    r.hop(start * 0.06)
    r.perk(-0.3 * start)
    r.arms(0.6 * start)
  },
  // Hugs a trunk, feet swinging.
  happy(r, p) {
    const on = hold(p, 0, 0.2, 0.82, 1)
    r.show('trunk').scale.set(Math.max(0.001, on), 1, Math.max(0.001, on))
    r.body.position.y += 0.5 * on
    embrace(r, on)
    r.legs.forEach((leg, i) => { leg.rotation.x += Math.sin(p * 30 + i * Math.PI) * 0.5 * on })
    r.tilt(shake(p, 2) * 0.14)
    r.shut(on)
  },
}

/** Holds on to the trunk beside it and looks back at the viewer. */
function embrace(r: Rig, on: number) {
  r.body.rotation.y += 1.15 * on
  r.look(-0.95 * on)
  r.arms(-0.15 * on, 1.5 * on)
  for (const leg of r.legs) leg.rotation.x -= 0.95 * on
}

export const monkey: Mascot = {
  build(r) {
    const { box } = r, coat = '#7d5145', skin = '#ff9d8a'
    upright(r, { color: coat, belly: '#ffc2a8', w: 0.32, h: 0.36, arm: 0.075, armLen: 0.3, paw: skin, foot: 0.11, headY: 0.76 })
    skull(r, coat, [0.44, 0.41, 0.38])
    roundEars(r, coat, skin, 0.17, 0.46, -0.06, 1.4)
    for (const s of [-1, 1]) face(r, box.ball(skin, 0.18, 0.17, 0.08), s * 0.34, 0.14, 0.88)
    face(r, box.ball(skin, 0.28, 0.2, 0.13), 0, -0.4, 0.88)
    eyes(r, { yaw: 0.36, pitch: 0.12, out: 1.03 })
    for (const s of [-1, 1]) face(r, box.ball('#c4554f', 0.016), s * 0.07, -0.16, 1.14)
    grin(r, -0.36, 0.14, { out: 1.14 })
    tail(r, coat, { n: 6, from: 0.034, to: 0.034, len: 0.1, pos: [0, 0.24, -0.26], tilt: -1.3, bend: 0.5 })
    const banana = group(turn(box.ring('#ffd23f', 0.16, 0.05, 1.7), 0, 0, 0.7))
    r.prop('banana', at(banana, 0, -0.34, 0.06), r.armL)
    r.prop('peel', at(group(...[0, 1, 2].map(i => turn(at(box.ball('#ffe27a', 0.035, 0.11, 0.015), 0, 0), 0, i * 2.1, 0.9))), 0, -0.28, 0.1), r.armL)
    r.prop('vine', at(box.rod('#5fa86a', 0.022, 2.6), -0.26, 2.3, 0.05))
  },
  // Swings in by one arm.
  enter(r, p) {
    const q = clamp(p / 0.56), a = (1 - ease(q)) * 1.25 - bump(p, 0.36, 0.6) * 0.3
    const hang = 1 - span(p, 0.56, 0.62)
    // A pendulum around a point far above.
    r.move(Math.sin(a) * 1.75 * hang)
    r.hop((1 - Math.cos(a)) * 1.75 * hang + 0.42 * hang)
    r.root.rotation.z += a * 0.7 * hang
    r.arm(-1, 2.55 * hang)
    r.arm(1, 0.6 * hang)
    r.show('vine').visible = hang > 0.02
    for (const leg of r.legs) leg.rotation.x += Math.sin(p * 18) * 0.4 * hang
    r.squash(bump(p, 0.64, 0.84) * 0.22)
  },
  // Peels a banana and has a bite.
  idle(r, p) {
    const on = hold(p, 0, 0.16, 0.86, 1), bite = hold(p, 0.42, 0.5, 0.7, 0.8)
    r.arm(-1, -0.2 * on, (1.35 + 0.5 * bite) * on)
    r.arm(1, -0.4 * on, (1.2 + Math.sin(p * 34) * 0.25) * on * (1 - span(p, 0.36, 0.44)))
    r.show('banana').scale.multiplyScalar(Math.max(0.001, on * (1 - 0.35 * span(p, 0.5, 0.7))))
    r.show('peel').scale.multiplyScalar(Math.max(0.001, on * span(p, 0.2, 0.36)))
    r.look(-0.3 * on)
    r.head.position.y += Math.sin(p * 60) * 0.01 * bite
    r.shut(hold(p, 0.56, 0.62, 0.76, 0.82))
    r.wag(shake(p, 2) * 0.8)
  },
  // Stands on its hands.
  happy(r, p) {
    const up = hold(p, 0.02, 0.3, 0.68, 0.94)
    r.tumble(0, Math.PI * up, 0.78)
    r.arms(2.3 * up)
    r.legs.forEach((leg, i) => { leg.rotation.z += (i ? 1 : -1) * (0.45 + Math.sin(p * 26) * 0.25) * up })
    r.neck.rotation.z += -0.3 * up
    r.hop(bump(p, 0, 0.2) * 0.16 + bump(p, 0.82, 1) * 0.16)
    r.wag(shake(p, 3) * 1.2)
  },
}

export const mouse: Mascot = {
  build(r) {
    const { box } = r, coat = '#c9c3dc'
    upright(r, { color: coat, belly: '#f4f0fb', w: 0.29, h: 0.3, arm: 0.06, armLen: 0.12, foot: 0.09, paw: '#ff9fb0', headY: 0.6 })
    skull(r, coat, [0.4, 0.36, 0.38])
    roundEars(r, coat, '#ff8fa0', 0.24, 0.32, 0.18, 0.65)
    face(r, turn(box.ball('#e3def0', 0.15, 0.13, 0.18), 0), 0, -0.26, 0.92)
    eyes(r, { yaw: 0.46, pitch: 0.06 })
    nose(r, '#f9516f', 0.045, 0.036, -0.22, 1.36)
    smile(r, -0.42, 0.034, INK, 1.22)
    whiskers(r, '#8f88a8')
    tail(r, '#ff9fb0', { n: 6, from: 0.024, to: 0.014, len: 0.12, pos: [0, 0.14, -0.24], tilt: -1.9, bend: 0.32 })
    const wedge = group(box.box('#ffd23f', 0.34, 0.2, 0.24, 0.04), at(box.ball('#f2b01e', 0.045, 0.045, 0.02), -0.07, 0.02, 0.115), at(box.ball('#f2b01e', 0.03, 0.03, 0.02), 0.08, -0.03, 0.115), at(box.ball('#f2b01e', 0.026, 0.026, 0.02), 0.06, 0.05, 0.115))
    r.prop('cheese', at(wedge, 0, 0.86, 0.34))
  },
  // Peeks, dashes, stops, dashes again.
  enter(r, p) {
    const far = 1.75 - 0.42 * span(p, 0, 0.12) - 0.7 * span(p, 0.28, 0.42) - 0.63 * span(p, 0.58, 0.74)
    const dash = bump(p, 0.26, 0.44) + bump(p, 0.56, 0.76)
    r.move(Math.max(0, far))
    r.size(0.7 + 0.3 * span(p, 0.2, 0.74))
    r.spin(-1.2 * (1 - span(p, 0.74, 0.88)))
    r.walk(p * 60, 0.8 * Math.min(1, dash))
    r.lean(0.3 * Math.min(1, dash))
    r.look(shake(p, 2, 0.04, 0.28) * 0.9 + shake(p, 2, 0.42, 0.58) * 0.9)
    r.perk(-0.3 * Math.min(1, dash))
    r.wag(shake(p, 6) * 0.7)
  },
  // Washes its whiskers.
  idle(r, p) {
    const on = hold(p, 0, 0.12, 0.86, 1), rub = Math.sin(p * 46)
    r.arm(-1, -0.6 * on, (2.05 + rub * 0.22) * on)
    r.arm(1, -0.6 * on, (2.05 - rub * 0.22) * on)
    r.nod((0.14 + Math.abs(rub) * 0.06) * on)
    r.tilt(shake(p, 2) * 0.2)
    r.shut(on)
    r.wag(shake(p, 1.5) * 0.8)
  },
  // Lifts up a piece of cheese.
  happy(r, p) {
    const on = hold(p, 0.04, 0.22, 0.84, 1)
    const cheese = r.show('cheese')
    cheese.scale.multiplyScalar(Math.max(0.001, on * 1.1))
    cheese.position.y += 0.52 * span(p, 0.12, 0.34) * (1 - span(p, 0.82, 1)) + hopping(p, 4) * 0.05 * on
    cheese.rotation.z = Math.sin(p * 20) * 0.1
    r.arms(1.95 * on, 0.5 * on)
    r.hop(hopping(clamp((p - 0.3) / 0.52), 3) * 0.16)
    r.nod(-0.2 * on)
    r.wag(shake(p, 4) * 0.9)
  },
  time: [2.4, 2.4, 2],
}

export const otter: Mascot = {
  build(r) {
    const { box } = r, coat = '#8a5f4a'
    upright(r, { color: coat, belly: '#dcb08c', w: 0.3, h: 0.44, arm: 0.075, armLen: 0.16, foot: 0.11, paw: '#6f4a3c', headY: 0.92 })
    skull(r, coat, [0.4, 0.34, 0.35])
    roundEars(r, coat, '#c9967a', 0.085, 0.31, 0.2, 0.7)
    face(r, box.ball('#ecc9a8', 0.24, 0.17, 0.12), 0, -0.34, 0.9)
    eyes(r, { yaw: 0.44, pitch: 0.1 })
    nose(r, INK, 0.065, 0.045, -0.14, 1.12)
    smile(r, -0.34, 0.045, INK, 1.12)
    whiskers(r, '#fff1df', -0.32)
    tail(r, coat, { n: 4, from: 0.11, to: 0.045, len: 0.13, pos: [0, 0.2, -0.2], tilt: -1.8, bend: 0.12 })
    const water = group(at(box.rod('#8fd8f5', 1.1, 0.02, 1.1, { rough: 0.15, opacity: 0.85 }), 0, 0.01), ...[0.62, 0.9].map(s => turn(at(box.ring('#d8f4ff', s, 0.012), 0, 0.03), Math.PI / 2)))
    water.scale.z = 0.5
    r.prop('water', water)
    const shell = group(box.ball('#ffc9b0', 0.13, 0.07, 0.11), ...[-1, 0, 1].map(i => turn(at(box.pill('#f29d86', 0.008, 0.12), i * 0.045, 0.045, 0.03), 1.2, 0, i * 0.4)))
    r.prop('shell', at(shell, 0, 0.62, 0.36))
    r.prop('stone', box.ball('#9aa3b5', 0.075, 0.06, 0.07))
  },
  // Floats in on its back and gets up.
  enter(r, p) {
    const q = ease(p / 0.55), lie = 1 - span(p, 0.56, 0.74)
    r.move(1.7 * (1 - q))
    r.spin(-0.6 * lie)
    r.tumble(-1.25 * lie, 0, 0.2)
    r.hop(Math.sin(p * 22) * 0.03 * lie)
    r.arms(-0.2 * lie, 0.9 * lie)
    // The ripples stay as they are while it turns.
    r.show('water').rotation.y -= r.root.rotation.y
    r.show('water').scale.multiplyScalar(Math.max(0.001, 1 - span(p, 0.72, 0.92)))
    r.hop(bump(p, 0.62, 0.82) * 0.16)
    r.legs.forEach((leg, i) => { leg.rotation.x += Math.sin(p * 40 + i * 3) * 0.3 * lie })
  },
  // Cracks a shell on its belly.
  idle(r, p) {
    const on = hold(p, 0, 0.16, 0.86, 1), hit = Math.abs(Math.sin(p * 20)) * on
    const shell = r.show('shell'), stone = r.show('stone')
    shell.scale.multiplyScalar(Math.max(0.001, on))
    stone.scale.multiplyScalar(Math.max(0.001, on))
    stone.position.set(-0.02, 0.76 + hit * 0.3, 0.46)
    r.arm(-1, -0.5 * on, (1.1 + hit * 0.85) * on)
    r.arm(1, -0.55 * on, 1.0 * on)
    r.nod(0.26 * on)
    r.squash((1 - hit) * 0.03 * on)
  },
  // Juggles a pebble.
  happy(r, p) {
    const on = hold(p, 0, 0.12, 0.88, 1), q = p * 3
    const stone = r.show('stone'), side = Math.cos(q * Math.PI)
    stone.scale.multiplyScalar(Math.max(0.001, on * 1.1))
    stone.position.set(side * -0.42, 0.9 + Math.abs(Math.sin(q * Math.PI)) * 1.05, 0.36)
    r.arm(-1, 0.1 * on, (1.3 + Math.max(0, side) * 0.3) * on)
    r.arm(1, 0.1 * on, (1.3 + Math.max(0, -side) * 0.3) * on)
    r.nod(-0.22 * on)
    r.look(-side * 0.25 * on)
    r.body.rotation.z += side * 0.06 * on
    r.wag(shake(p, 3) * 0.7)
  },
}

export const panda: Mascot = {
  build(r) {
    const { box } = r, dark = '#4a4163'
    upright(r, { color: '#f7f4fb', belly: '#ffffff', w: 0.41, h: 0.4, limb: dark, arm: 0.12, legs: dark })
    r.body.add(at(box.ball(dark, 0.36, 0.13, 0.33), 0, 0.74, 0))
    skull(r, '#f7f4fb', [0.5, 0.42, 0.4])
    roundEars(r, dark, '#6a5f8a', 0.15, 0.36, 0.28)
    for (const s of [-1, 1]) face(r, group(turn(box.ball(dark, 0.105, 0.14, 0.04), 0, 0, s * 0.5)), s * 0.42, 0.02, 0.96)
    eyes(r, { yaw: 0.39, pitch: 0.05, color: '#1e1828', out: 1.05 })
    muzzle(r, '#ffffff', 0.14, 0.1, 0.09, -0.34)
    nose(r, INK, 0.05, 0.036, -0.2, 1.17)
    smile(r, -0.42, 0.042, INK, 1.17)
    const stalk = group(...[0, 1, 2].map(i => at(box.pill('#7cc36a', 0.032, 0.14), 0, i * 0.19 - 0.19)), turn(at(box.ball('#5fa84f', 0.03, 0.1, 0.012), 0.08, 0.2), 0, 0, -0.9))
    r.prop('bamboo', turn(at(stalk, 0, -0.3, 0.1), 0.2, 0, 1.2), r.armL)
  },
  // Rolls head over heels and ends up sitting.
  enter(r, p) {
    const q = clamp(p / 0.66), left = 1 - ease(q)
    r.move(1.75 * left)
    r.size(0.6 + 0.4 * span(p, 0, 0.6))
    const tuck = 1 - span(p, 0.54, 0.7)
    r.tumble(0, -left * TAU * 1.5, 0.52 + 0.12 * tuck)
    r.neck.position.y -= 0.34 * tuck
    r.arms(-0.2 * tuck, 0.8 * tuck)
    for (const leg of r.legs) leg.rotation.x -= 0.7 * tuck
    r.squash(bump(p, 0.66, 0.86) * 0.18)
    r.tilt(shake(p, 2, 0.7, 1) * 0.3)
  },
  // Munches bamboo.
  idle(r, p) {
    const on = hold(p, 0, 0.14, 0.86, 1)
    r.arm(-1, -0.45 * on, 1.75 * on)
    r.arm(1, -0.45 * on, 1.1 * on)
    r.show('bamboo').scale.multiplyScalar(Math.max(0.001, on))
    r.nod((0.08 + Math.sin(p * 44) * 0.045) * on)
    r.shut(hold(p, 0.3, 0.38, 0.7, 0.78))
  },
  // Rolls on its back, feet up.
  happy(r, p) {
    const back = hold(p, 0, 0.24, 0.74, 1)
    r.tumble(-1.35 * back, 0, 0.3)
    r.neck.rotation.x += 0.9 * back
    r.body.rotation.z += shake(p, 4, 0.2, 0.8) * 0.28
    r.legs.forEach((leg, i) => { leg.rotation.x -= (0.5 + Math.sin(p * 34 + i * Math.PI) * 0.35) * back })
    r.arms(0.6 * back + shake(p, 5) * 0.3, 0.7 * back)
    r.shut(back)
  },
}

export const polarBear: Mascot = {
  build(r) {
    const { box } = r, coat = '#f4f7fc'
    upright(r, { color: coat, belly: '#ffffff', w: 0.43, h: 0.42, arm: 0.125, paw: '#dfe8f5' })
    skull(r, coat, [0.48, 0.41, 0.4])
    roundEars(r, coat, '#c9d6ea', 0.12, 0.34, 0.3)
    eyes(r, { yaw: 0.36, pitch: 0.08 })
    bearFace(r, '#ffffff', -0.34)
    cheeks(r, '#ffb3bd', 0.7, -0.26)
    r.body.add(turn(at(box.ring('#4a90e2', 0.27, 0.06), 0, 0.82), Math.PI / 2), turn(at(box.pill('#4a90e2', 0.055, 0.2), 0.16, 0.66, 0.34), -0.25, 0, 0.15))
    const hole = group(at(box.rod('#ffffff', 0.86, 0.05, 0.8), 0, 0.02), at(box.rod('#3f8fd0', 0.58, 0.06, 0.58, { rough: 0.15 }), 0, 0.022))
    hole.scale.z = 0.62
    r.prop('hole', hole)
    r.bits('drops', 9, () => box.ball('#9fdcff', 0.035, 0.05, 0.035, { rough: 0.2 }))
  },
  // Climbs out of a hole in the ice.
  enter(r, p) {
    const hole = r.show('hole')
    hole.scale.multiplyScalar(Math.max(0.001, span(p, 0, 0.12) * (1 - span(p, 0.78, 0.96))))
    const up = 0.45 * span(p, 0.12, 0.3) + 0.55 * span(p, 0.42, 0.66)
    r.body.position.y -= 1.75 * (1 - up)
    const cling = hold(p, 0.2, 0.32, 0.5, 0.68)
    r.arms(1.0 * cling, 0.5 * cling)
    r.look(shake(p, 1, 0.24, 0.46) * 0.7)
    r.burst('drops', clamp((p - 0.12) / 0.34), { y: 0.1, z: 0.3, wide: 0.9, up: 1.0, fall: 1.1 })
    r.hop(bump(p, 0.62, 0.8) * 0.16)
    r.squash(bump(p, 0.78, 0.94) * 0.12)
  },
  // Shakes the water off.
  idle(r, p) {
    const s = shake(p, 8, 0.12, 0.7)
    r.body.rotation.y += s * 0.4
    r.head.rotation.z += shake(p, 8, 0.08, 0.64) * 0.3
    r.arms(0.5 * bump(p, 0.1, 0.72))
    r.burst('drops', clamp((p - 0.16) / 0.5), { y: 0.95, z: 0.2, wide: 1.15, up: 0.35, fall: 0.9 })
    r.shut(hold(p, 0.08, 0.14, 0.66, 0.74))
  },
  // Slaps the ground for joy.
  happy(r, p) {
    const on = hold(p, 0, 0.14, 0.86, 1), slap = Math.abs(Math.sin(p * 20))
    r.lean(0.3 * on)
    r.arms(0.15 * on, (0.5 + slap * 1.3) * on)
    r.nod(-0.24 * on)
    r.squash((1 - slap) * 0.07 * on)
    r.hop(slap * 0.05 * on)
    r.shut(hold(p, 0.3, 0.4, 0.7, 0.8))
  },
  time: [2.6, 2, 1.8],
}

export const rabbit: Mascot = {
  build(r) {
    const { box } = r, coat = '#f5f1f7'
    upright(r, { color: coat, belly: '#ffffff', w: 0.33, h: 0.35, arm: 0.08, armLen: 0.14, foot: 0.13, headY: 0.7 })
    skull(r, coat, [0.44, 0.39, 0.37])
    longEars(r, coat, '#ffb1b9')
    eyes(r, { yaw: 0.42, pitch: 0.06 })
    muzzle(r, '#ffffff', 0.15, 0.1, 0.09, -0.36)
    r.part('nose', nose(r, '#f9516f', 0.042, 0.034, -0.22, 1.16), r.head)
    smile(r, -0.42, 0.038, INK, 1.16)
    whiskers(r, '#a99bb0')
    cheeks(r, '#ffb1c0', 0.74, -0.24)
    r.body.add(at(box.ball('#ffffff', 0.13), 0, 0.28, -0.3))
  },
  // Three long hops.
  enter(r, p) {
    const until = 0.8, q = come(r, p, { until, turned: 0.8 }), air = p < until ? hopping(q, 3) : 0
    r.hop(air * 0.42)
    r.squash(p < until ? (1 - air) * 0.2 - 0.06 * air : bump(p, until, 0.97) * 0.14)
    for (const ear of r.ears) ear.rotation.x += (air - 0.5) * -0.7 * (1 - span(p, 0.8, 0.95))
    for (const leg of r.legs) leg.rotation.x += 0.8 * air
    r.arms(0.3 * air, 0.4 * air)
  },
  // The nose twitches, one ear flops.
  idle(r, p) {
    r.parts.nose!.position.y += Math.sin(p * 80) * 0.012 * bump(p, 0, 0.45)
    r.parts.nose!.scale.x *= 1 + Math.sin(p * 80) * 0.14 * bump(p, 0, 0.45)
    const flop = hold(p, 0.4, 0.52, 0.76, 0.86)
    r.ears[1]!.rotation.z -= 1.25 * flop
    r.ears[1]!.rotation.x += 0.5 * flop
    r.tilt(-0.16 * flop)
    r.look(shake(p, 1, 0.3, 0.9) * 0.3)
  },
  // A binky: jumps and twists in the air.
  happy(r, p) {
    const air = bump(p, 0.12, 0.78)
    r.squash(bump(p, 0, 0.16) * 0.24 + bump(p, 0.76, 0.96) * 0.22)
    r.hop(air * 0.5)
    r.spin(ease((p - 0.16) / 0.58) * TAU)
    r.body.rotation.z += shake(p, 1, 0.12, 0.78) * 0.5
    r.legs.forEach((leg, i) => { leg.rotation.z += (i ? 0.6 : -0.6) * air })
    r.arms(1.2 * air)
    for (const ear of r.ears) ear.rotation.x += shake(p, 2) * 0.6
  },
}

export const raccoon: Mascot = {
  build(r) {
    const { box } = r, coat = '#a8a5b5', dark = '#4d4660', pale = '#efecf5'
    upright(r, { color: coat, belly: pale, w: 0.35, h: 0.36, paw: dark, headY: 0.76 })
    skull(r, coat, [0.46, 0.38, 0.37])
    const { ears } = r
    for (const s of [-1, 1]) {
      const ear = at(group(at(box.ball(dark, 0.12, 0.17, 0.06), 0, 0.1), at(box.ball(pale, 0.07, 0.11, 0.03), 0, 0.09, 0.05)), s * 0.31, 0.26, 0)
      ear.rotation.z = -s * 0.45
      r.head.add(ear)
      ears.push(ear)
      face(r, group(turn(box.ball(dark, 0.17, 0.1, 0.04), 0, 0, -s * 0.42)), s * 0.46, -0.02, 0.96)
      face(r, group(turn(box.ball(pale, 0.15, 0.035, 0.03), 0, 0, -s * 0.36)), s * 0.42, 0.3, 0.99)
      face(r, box.ball(pale, 0.15, 0.09, 0.05), s * 0.6, -0.42, 0.93)
    }
    eyes(r, { yaw: 0.42, pitch: 0.02, color: '#1e1828', out: 1.05 })
    muzzle(r, pale, 0.13, 0.1, 0.13, -0.32)
    nose(r, INK, 0.05, 0.038, -0.18, 1.28)
    smile(r, -0.42, 0.036, INK, 1.2)
    tail(r, coat, { n: 6, from: 0.09, to: 0.08, len: 0.075, pos: [0, 0.2, -0.28], tilt: -1.7, bend: 0.3 })
    r.tail.forEach((joint, i) => { if (i % 2) joint.add(at(box.pill(dark, 0.095, 0.05), 0, 0.03)) })
    const apple = group(box.ball('#f0524f', 0.12, 0.11, 0.12, { rough: 0.35 }), at(box.pill('#6b4a3a', 0.01, 0.05), 0, 0.13), turn(at(box.ball('#7cc36a', 0.05, 0.02, 0.025), 0.05, 0.14), 0, 0, 0.4))
    r.prop('apple', at(apple, 0, 0.5, 0.52))
    r.prop('coin', box.coin(0.1))
    r.bits('drops', 6, () => box.ball('#9fdcff', 0.025, 0.036, 0.025, { rough: 0.2 }))
  },
  // Tiptoes in and looks both ways.
  enter(r, p) {
    come(r, p, { until: 0.7, grow: 0.5, turned: 1.0 })
    const go = 1 - span(p, 0.62, 0.72)
    r.walk(p * 9, 0.75 * go)
    r.hop(hopping(p * 1.3, 9) * 0.1 * go)
    r.arms(0.15 * go, 0.85 * go)
    r.lean(0.16 * go)
    r.look(Math.sin(p * 18) * 0.7 * bump(p, 0.1, 0.62) + shake(p, 1, 0.68, 1) * 0.6)
    r.wag(shake(p, 3) * 0.6)
  },
  // Washes an apple.
  idle(r, p) {
    const on = hold(p, 0, 0.14, 0.86, 1), rub = Math.sin(p * 34)
    const apple = r.show('apple')
    apple.scale.multiplyScalar(Math.max(0.001, on))
    apple.rotation.y = p * 14
    r.arm(-1, -0.45 * on, (1.05 + rub * 0.16) * on)
    r.arm(1, -0.45 * on, (1.05 - rub * 0.16) * on)
    r.nod(0.24 * on)
    r.burst('drops', (p * 2) % 1, { y: 0.4, z: 0.55, wide: 0.42, up: 0.16, fall: 0.5 })
    r.wag(shake(p, 2) * 0.7)
  },
  // Flips a shiny coin.
  happy(r, p) {
    const on = hold(p, 0, 0.12, 0.86, 1), fly = bump(p, 0.2, 0.68)
    const coin = r.show('coin')
    coin.scale.multiplyScalar(Math.max(0.001, on * 1.1))
    coin.position.set(-0.42, 0.82 + fly * 1.05, 0.42)
    coin.rotation.set(Math.PI / 2 + p * 26, 0, 0)
    r.arm(-1, 0.1 * on, (1.25 + bump(p, 0.12, 0.28) * 0.7) * on)
    r.nod(-0.34 * fly)
    r.look(-0.35 * on)
    r.hop(bump(p, 0.7, 0.88) * 0.2)
    r.shut(hold(p, 0.74, 0.8, 0.9, 0.96))
    r.wag(shake(p, 3) * 0.9)
  },
}

export const trex: Mascot = {
  build(r) {
    const { box } = r, skin = '#3cc277', dark = '#249a5a'
    // Half turned, so its tail can be seen.
    r.root.rotation.y = -0.6
    r.neck.rotation.y = 0.4
    upright(r, { color: skin, belly: '#b9efcd', w: 0.33, h: 0.4, arm: 0.045, armLen: 0.08, foot: 0.15, legs: dark, headY: 0.84 })
    for (const arm of [r.armL, r.armR]) arm.position.z = 0.24
    skull(r, skin, [0.37, 0.33, 0.36])
    face(r, box.box(skin, 0.52, 0.26, 0.4, 0.12), 0, -0.2, 0.82)
    r.part('jaw', at(group(at(box.box('#7fdca4', 0.42, 0.1, 0.36, 0.05), 0, -0.04, 0.16), ...[-0.13, 0, 0.13].map(x => at(box.rod('#ffffff', 0.022, 0.045, 0.002), x, 0.02, 0.31))), 0, -0.165, 0.12), r.head)
    for (const s of [-1, 1]) {
      const eye = box.eye(INK, 0.046, 0.075)
      r.head.add(at(turn(group(eye), 0, s * 0.3), s * 0.22, 0.1, 0.34))
      r.eyes.push(eye)
      r.head.add(at(box.ball(dark, 0.018), s * 0.08, -0.02, 0.54), turn(at(box.ball(dark, 0.075, 0.03, 0.05), s * 0.22, 0.22, 0.3), 0, 0, -s * 0.2))
    }
    for (let i = 0; i < 5; i++) r.body.add(turn(at(box.rod(dark, 0.055, 0.12, 0.006), 0, 0.92 - i * 0.16, -0.24 - Math.sin(i * 0.8) * 0.06), -1.2 - i * 0.12))
    tail(r, skin, { n: 5, from: 0.17, to: 0.05, len: 0.14, pos: [0, 0.34, -0.2], tilt: -1.8, bend: 0.12 })
    r.bits('dust', 6, () => box.ball('#e8d8c4', 0.055, 0.045, 0.055, { opacity: 0.8 }))
    r.bits('roar', 3, i => box.ring('#8fe8b2', 0.12 + i * 0.05, 0.013))
  },
  // Stomps in: the ground shakes.
  enter(r, p) {
    come(r, p, { until: 0.78, grow: 0.5, turned: 1.0 })
    const go = 1 - span(p, 0.7, 0.8), step = Math.abs(Math.sin(p * 16))
    r.walk(p * 16 / Math.PI, 0.8 * go)
    r.hop((step ** 2) * 0.12 * go)
    r.squash((1 - step) * 0.1 * go)
    r.nod(Math.sin(p * 32) * 0.1 * go)
    r.move(0, Math.sin(p * 120) * 0.012 * (1 - step) * go)
    r.burst('dust', (p * 5) % 1 * (go > 0.5 ? 1 : 0), { y: 0.04, z: 0.1, wide: 0.75, up: 0.12, fall: 0 })
    r.wag(shake(p, 4) * 0.5)
  },
  // Its arms are too short to scratch its nose.
  idle(r, p) {
    const on = hold(p, 0, 0.14, 0.7, 0.82)
    r.arms(-0.1 * on, (2.3 + Math.sin(p * 60) * 0.35) * on)
    r.nod(0.34 * on)
    r.lean(0.08 * on)
    r.tilt(shake(p, 3, 0.1, 0.7) * 0.12)
    r.nod(0.2 * bump(p, 0.78, 1))
    r.shut(hold(p, 0.8, 0.86, 0.93, 0.98))
  },
  // Roars, tiny arms fluttering.
  happy(r, p) {
    const open = hold(p, 0.12, 0.24, 0.76, 0.9)
    r.parts.jaw!.rotation.x += 0.62 * open
    r.nod(-0.3 * open)
    r.arms((0.7 + Math.sin(p * 80) * 0.5) * open, 1.0 * open)
    r.shut(open * 0.8)
    r.hop(hopping(p, 3) * 0.12)
    const waves = r.show('roar')
    waves.position.set(0, 1.12, 0.95)
    waves.children.forEach((w, i) => { const q = clamp((p - 0.2 - i * 0.12) / 0.42); w.scale.multiplyScalar(Math.max(0.001, bump(q) * (0.6 + q * 2))); w.position.z = q * 0.2 })
    r.wag(shake(p, 4) * 0.8)
  },
  time: [2.4, 2.2, 1.9],
}
