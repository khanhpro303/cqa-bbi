/**
 * One scene per module. A scene puts its things and people in the toy box and
 * returns the function that moves them.
 *
 * About 5.6 units wide (x -2.8 to 2.8) and 2.4 high; the ground is y = 0 and a
 * chibi is 1.5 tall. Movement reads only `t`, so any moment can be drawn.
 */
import { Shape, type Group } from 'three'
import { at, clamp, dice, ease, group, loop, TAU, turn, wave, type Actor, type Toybox } from './kit'
import type { SceneName } from './palettes'

type Scene = (k: Toybox) => (t: number, dt: number) => void
const HALF = Math.PI / 2

/** Arms on a keyboard, a board or a table. */
function typing(who: Actor, t: number, reach = -1.15) {
  who.armL.rotation.x = reach + wave(t, 13) * 0.09
  who.armR.rotation.x = reach + wave(t, 13, 2) * 0.09
}
function waving(who: Actor, t: number) {
  const on = ease((wave(t, 0.9) + 0.35) * 2)
  who.armR.rotation.z = on * (2 + wave(t, 8) * 0.28)
}
function walking(who: Actor, t: number, pace = 7) {
  const s = wave(t, pace)
  who.legL.rotation.x = s * 0.6
  who.legR.rotation.x = -s * 0.6
  who.armL.rotation.x = -s * 0.5
  who.armR.rotation.x = s * 0.5
  who.root.position.y = Math.abs(wave(t, pace, HALF)) * 0.035
}
function nod(who: Actor, t: number, shift = 0) {
  who.head.rotation.z = wave(t, 1.1, shift) * 0.06
}
function sitting(who: Actor) {
  who.legL.rotation.x = who.legR.rotation.x = -1.35
}

/** The front door: a message is being written, and the team is there to answer. */
const login: Scene = k => {
  k.alone = true
  k.air = { kind: 'petal', color: '#ffbfae' }
  k.sky = [2.1, 2.3, -3]
  k.lamp = [0, 1.5, 1.8]
  k.put(k.hill('#f9cdbf', 2.1, 0.95), -1.5, -0.04, -3)
  k.put(k.hill('#fbe0b4', 1.9, 0.7), 1.9, -0.04, -3.2)
  const tail = turn(at(k.rod('#ffffff', 0.001, 0.5, 0.24, { glow: [0.14, 0.16] }), -0.72, -0.78), 0, 0, -0.4)
  tail.castShadow = false
  const talk = group(k.box('#ffffff', 2.5, 1.3, 0.34, 0.3, { glow: [0.14, 0.16] }), tail)
  const dots = ['#e5484d', '#f7b23b', '#3fb6a8'].map((color, i) => {
    const dot = at(k.ball(color, 0.17, 0.17, 0.12, { glow: [0.1, 0.6] }), (i - 1) * 0.58, 0, 0.18)
    talk.add(dot)
    return dot
  })
  k.put(talk, 0, 1.72, -0.7)
  const robot = k.put(k.robot('#ec5f57'), -1.5, 0, 0.25, 0.22, 1.05)
  const host = k.put(k.chibi({ hair: '#4a2f2a', style: 'bob', top: '#e5484d', bottom: '#46506e', headset: '#39415c' }), 1.45, 0, 0.2, -0.18)
  const cat = k.put(k.critter('#f2a65a', 'cat'), 0.02, 0, 0.75, 0, 0.92)
  k.put(k.lantern(), -2.5, 0, -0.35, 0, 0.95)
  k.put(k.crate('#e7b98a', 0.46), 2.5, 0, -0.1, -0.3)
  k.put(k.crate('#f7b267', 0.34, '#e5484d'), 2.46, 0.37, -0.1, 0.2)
  const letter = k.put(k.envelope(), -2.05, 2.2, -0.4, 0.3)
  const heart = k.put(k.heart('#ff7a8a', 0.15), 2.3, 1.72, -0.1)
  return t => {
    dots.forEach((dot, i) => { dot.position.y = Math.max(0, wave(t, 4.2, -i * 0.75)) * 0.17 })
    talk.position.y = wave(t, 1.1) * 0.04
    letter.position.y = wave(t, 1.3) * 0.08
    letter.rotation.z = wave(t, 0.9) * 0.14
    heart.scale.setScalar(1 + Math.max(0, wave(t, 5)) * 0.12)
    heart.position.y = wave(t, 1.6, 1) * 0.06
    waving(host, t)
    nod(host, t)
    robot.armL.rotation.z = -0.5 - Math.max(0, wave(t, 1.3)) * 1.3
    nod(robot, t, 1.4)
    nod(cat, t, 2.8)
  }
}

/** A small town: every company has its house. */
const tenants: Scene = k => {
  k.air = { kind: 'petal', color: '#ffb7a8' }
  k.sky = [2.75, 1.95, -3]
  k.lamp = [-1, 1.2, 1]
  k.put(k.hill('#f6c79c', 2.4, 1), 1.6, -0.04, -3.2)
  k.put(k.house('#ffd9a8', '#e8705f', 0.95, 1.25), -1.75, 0, -0.75, 0.16)
  k.put(k.house('#bfe3e0', '#4f9fa8', 0.85, 1.7), -0.65, 0, -1.05)
  k.put(k.house('#ffc4bd', '#c9566a', 1, 1.1), 0.5, 0, -0.8, -0.05)
  k.put(k.house('#e2d4ff', '#8069c9', 0.8, 1.45), 1.6, 0, -0.95, -0.18)
  k.put(k.tree('#8ccf7e', 1.15), 2.4, 0, -0.35)
  k.put(k.lantern(), -2.5, 0, 0.15, 0, 0.85)
  const owner = k.put(k.chibi({ hair: '#5b3a2e', top: '#3f5f9e', bottom: '#33405e', tie: '#e5484d' }), -0.35, 0, 0.5)
  const car = group(at(k.box('#f7685b', 0.7, 0.2, 0.36, 0.08), 0, 0.18), at(k.box('#fff3e0', 0.36, 0.2, 0.32, 0.08), -0.02, 0.34))
  for (const x of [-0.2, 0.2]) car.add(turn(at(k.rod('#3b3f52', 0.09, 0.4), x, 0.09), HALF))
  car.add(at(k.ball('#ffe9a8', 0.04, 0.04, 0.04, { glow: [0.3, 2] }), 0.35, 0.2, 0.09))
  k.put(car, 1.1, 0, 0.55)
  const cloud = k.put(k.cloud('#ffffff', 0.9), -1.1, 2.1, -1.8)
  return t => {
    waving(owner, t)
    nod(owner, t)
    const run = Math.sin(t * 0.55)
    car.position.x = run * 0.75
    car.rotation.y = Math.cos(t * 0.55) > 0 ? 0 : Math.PI
    car.position.y = Math.abs(wave(t, 11)) * 0.012
    cloud.position.x = wave(t, 0.22) * 0.5
  }
}

/** The day's numbers as blocks that grow, with a robot keeping watch. */
const dashboard: Scene = k => {
  k.air = { kind: 'spark', color: '#8fd3ff' }
  k.lamp = [0, 1.6, 1.4]
  k.put(k.hill('#bcd6fb', 2.6, 0.9), -0.6, -0.04, -3)
  k.put(k.box('#e7eefb', 3.1, 0.14, 0.9, 0.07), -0.35, 0.07, -0.55)
  const colors = ['#5b8def', '#7ad0e0', '#ffc75f', '#f58f7c', '#8b83f0']
  const bars = colors.map((color, i) => k.put(at(k.box(color, 0.36, 1, 0.36, 0.09, { glow: [0.04, 0.35] }), 0, 0.5), -1.55 + i * 0.52, 0.14, -0.55))
  const ring = group(k.ring('#dfe8fa', 0.42, 0.1), k.ring('#f58f7c', 0.42, 0.115, TAU * 0.62, { glow: [0.05, 0.4] }))
  k.put(ring, 1.75, 1.55, -0.7, -0.25)
  const star = k.put(k.star('#ffcf4d', 0.17), 1.75, 1.55, -0.6)
  const lead = k.put(k.chibi({ hair: '#33405e', style: 'bob', top: '#fff4e6', bottom: '#5b8def', eyewear: 'glasses' }), 1.05, 0, 0.5, -0.25)
  const robot = k.put(k.robot('#5b8def'), -1.95, 0, 0.55, 0.3, 0.92)
  k.put(k.plant('#6fbf8b', '#f58f7c'), 2.45, 0, 0.1, 0, 1.15)
  return t => {
    bars.forEach((bar, i) => {
      const h = 0.55 + i * 0.16 + wave(t, 0.9, i * 1.1) * 0.24
      bar.scale.y = h
      bar.position.y = h / 2
    })
    ring.rotation.z = t * 0.5
    star.rotation.y = t * 1.3
    lead.armL.rotation.z = -1.5 - wave(t, 1.6) * 0.18
    lead.armL.rotation.x = -0.5
    nod(lead, t)
    robot.root.position.y = 0.03 + wave(t, 2.2) * 0.03
    robot.armR.rotation.z = 0.5 + wave(t, 2.2) * 0.4
    robot.head.rotation.z = wave(t, 1.2) * 0.1
  }
}

/** Islands of chat, joined by cables that carry light. */
const channels: Scene = k => {
  k.air = { kind: 'bubble', color: '#9be4ea' }
  k.sky = [0.4, 2.05, -3]
  const islands = ([['#5aa9f8', -2.05, 0.95], ['#59cf8f', 0.2, 1.5], ['#b48cf2', 2.2, 1.05]] as const).map(([color, x, y], i) => {
    const island = group(k.ball('#9ed98f', 0.52, 0.1, 0.4), at(k.ball('#c99b75', 0.4, 0.26, 0.3), 0, -0.1), at(k.bubble(color, 0.56), 0, 0.42, 0.05), at(k.ball('#7cc47a', 0.11), -0.36, 0.1), at(k.ball('#8fd48b', 0.08), 0.38, 0.09))
    return { island: k.put(island, x, y, -0.75), i }
  })
  const socket = k.put(group(at(k.box('#eaf3fb', 0.62, 0.62, 0.3, 0.12), 0, 0.42), at(k.rod('#35b6c4', 0.3, 0.12), 0, 0.06), turn(at(k.rod('#35485f', 0.17, 0.04), 0, 0.44, 0.15), HALF)), 0.95, 0, 0.35)
  const light = at(k.ball('#7dffb2', 0.05, 0.05, 0.05, { glow: [0.8, 2] }), 0.2, 0.64, 0.16)
  socket.add(light)
  const plug = group(turn(k.rod('#ff8f6b', 0.12, 0.24), 0, 0, HALF), turn(at(k.rod('#cfd8e6', 0.022, 0.16), 0.18, 0.045), 0, 0, HALF), turn(at(k.rod('#cfd8e6', 0.022, 0.16), 0.18, -0.045), 0, 0, HALF))
  const tech = k.put(k.chibi({ hair: '#c0673d', style: 'pony', top: '#35b6c4', bottom: '#3d5a80', hat: 'cap', hatColor: '#ffb347', scarf: '#e5484d' }), -0.45, 0, 0.5, 0.35)
  tech.handR.add(plug)
  k.put(k.critter('#f8c063', 'cat'), -1.7, 0, 0.65, 0.3, 0.85)
  // Beads of light run between the islands.
  const beads = Array.from({ length: 10 }, (_, i) => ({ bead: k.put(k.ball(i % 2 ? '#7dd8ff' : '#ffd36b', 0.05, 0.05, 0.05, { glow: [0.7, 2] }), 0, 0, -0.75), i }))
  const stops = [[-1.6, 1.0], [0.2, 1.42], [1.8, 1.1]] as const
  return t => {
    for (const { island, i } of islands) {
      island.position.y = wave(t, 1.1, i * 2) * 0.07
      island.rotation.y = wave(t, 0.6, i) * 0.18
    }
    for (const { bead, i } of beads) {
      const p = loop(t, 7, i / 10) * 2, leg = p < 1 ? 0 : 1, f = p - leg
      const [x0, y0] = stops[leg]!, [x1, y1] = stops[leg + 1]!
      bead.position.set(x0 + (x1 - x0) * f, y0 + (y1 - y0) * f - Math.sin(f * Math.PI) * 0.3, 0)
    }
    const push = ease((wave(t, 1.5) + 0.4) * 1.3)
    tech.armR.rotation.set(-0.35, 0, 0.75 + push * 0.32)
    plug.rotation.z = -1.1 - push * 0.32
    light.scale.setScalar(0.05 * (0.6 + push * 0.9))
    nod(tech, t)
  }
}

/** A post office where letters fly. */
const messages: Scene = k => {
  k.air = { kind: 'paper', color: '#fff6dd' }
  k.lamp = [-0.8, 1.2, 1.2]
  k.put(k.hill('#cfe4fb', 2.3, 1), -1.5, -0.04, -3.2)
  const box = group(at(k.rod('#8a6a58', 0.07, 0.6), 0, 0.3), at(k.box('#e5484d', 0.72, 0.6, 0.56, 0.2), 0, 0.88), at(k.box('#7d2430', 0.44, 0.07, 0.04, 0.02), 0, 0.98, 0.275), at(k.box('#ffffff', 0.34, 0.16, 0.02, 0.02), 0, 0.77, 0.28))
  const flag = turn(at(group(at(k.pill('#ffd36b', 0.024, 0.3), 0, 0.16), at(k.box('#ffd36b', 0.2, 0.13, 0.04, 0.03), 0.07, 0.3)), 0.39, 0.9), 0, 0, -0.2)
  box.add(flag)
  k.put(box, 1.15, 0, 0.05, -0.2, 1.15)
  const post = k.put(k.chibi({ hair: '#4a3230', top: '#4a9ff5', bottom: '#2f4a78', hat: 'cap', hatColor: '#4a9ff5', bag: '#c98a55', scarf: '#ffcf4d' }), -0.15, 0, 0.5, 0.25)
  post.handR.add(turn(at(k.envelope('#fffaf0', '#e5484d', 0.36), 0.05, -0.05, 0.05), 0, 0, 0.5))
  const letters = (['#fffaf0', '#ffe0e4', '#dff0ff', '#fffaf0', '#fff1c9'] as const).map((color, i) => {
    const wings = [-1, 1].map(s => at(group(at(k.ball('#ffffff', 0.13, 0.02, 0.07), s * 0.13, 0)), s * 0.17, 0.04))
    const letter = group(k.envelope(color, i % 2 ? '#4a9ff5' : '#ef6b6b', 0.38), ...wings)
    return { letter: k.put(letter, 0.2, 1.55, -0.7), wings, i }
  })
  const bird = k.put(k.critter('#7cc4f7', 'bird'), 2.25, 0, 0.5, -0.35, 0.8)
  k.put(k.crate('#d9a877', 0.5), -1.45, 0, 0.1, 0.3)
  k.put(k.crate('#e8bd8c', 0.36), -1.4, 0.4, 0.1, -0.2)
  k.put(k.lantern(), -2.25, 0, -0.2, 0, 0.95)
  return t => {
    for (const { letter, wings, i } of letters) {
      const a = t * 0.42 + (i / 5) * TAU
      letter.position.set(Math.cos(a) * 1.9, Math.sin(a * 2) * 0.24 + wave(t, 2.6, i) * 0.04, Math.sin(a) * 0.55)
      letter.rotation.set(0.1, -Math.sin(a) * 0.5, Math.cos(a * 2) * 0.2)
      wings[0]!.rotation.z = -wave(t, 11, i) * 0.6
      wings[1]!.rotation.z = wave(t, 11, i) * 0.6
    }
    flag.rotation.z = -0.2 + Math.max(0, wave(t, 1.3)) * -1.1
    waving(post, t)
    nod(post, t)
    bird.armL.rotation.z = -Math.abs(wave(t, 5)) * 0.9
    bird.armR.rotation.z = Math.abs(wave(t, 5)) * 0.9
    bird.root.position.y = Math.abs(wave(t, 5)) * 0.05
  }
}

/** The help desk, and the stars it earns. */
const serviceQuality: Scene = k => {
  k.air = { kind: 'petal', color: '#ffc1cd' }
  k.sky = [2.7, 1.9, -3]
  k.lamp = [1.6, 1.4, 1]
  const awning = group()
  for (let i = 0; i < 7; i++) awning.add(turn(at(k.box(i % 2 ? '#ffffff' : '#f2788f', 0.36, 0.08, 0.62, 0.035), -1.08 + i * 0.36, 0), 0.32))
  k.put(awning, -0.1, 1.98, -0.45)
  for (const x of [-1.32, 1.12]) k.put(at(k.rod('#d99a6c', 0.045, 1.95), 0, 0.97), x, 0, -0.62)
  k.put(at(k.box('#ffe6d2', 2.5, 0.62, 0.42, 0.08), 0, 0.31), -0.1, 0, 0.32)
  k.put(k.box('#d98f6a', 2.66, 0.08, 0.56, 0.04), -0.1, 0.66, 0.32)
  const agent = k.put(k.chibi({ hair: '#6a3b36', style: 'bob', top: '#f2788f', headset: '#46506e' }), -0.35, 0.24, -0.25)
  k.put(k.laptop('#e5eaf3', '#ff9fb0'), 0.35, 0.7, 0.3, Math.PI - 0.4, 0.85)
  k.put(k.mug('#7cc4c0'), -1.02, 0.7, 0.36)
  const bell = k.put(group(at(k.ball('#ffcf4d', 0.12, 0.1, 0.12, { rough: 0.3 }), 0, 0.05), at(k.ball('#e5a92e', 0.03), 0, 0.16), at(k.rod('#8a5a3c', 0.14, 0.03), 0, 0)), 0.86, 0.72, 0.36)
  const guest = k.put(k.critter('#f8b26a', 'cat'), 1.75, 0, 0.75, -0.55, 0.98)
  const guest2 = k.put(k.critter('#fbf3ea', 'bunny', '#ffffff'), -2.05, 0, 0.65, 0.5, 0.92)
  const stars = Array.from({ length: 5 }, (_, i) => k.put(k.star('#ffc93d', 0.17, { glow: [0.25, 0.9] }), 1.5 + Math.cos(2.6 - i * 0.52) * 0.95, 1.35 + Math.sin(2.6 - i * 0.52) * 0.62, -0.5))
  return t => {
    typing(agent, t)
    nod(agent, t)
    stars.forEach((star, i) => {
      const on = ease((loop(t, 6) * 9 - i) * 1.2) * (1 - ease((loop(t, 6) - 0.92) * 14))
      star.scale.setScalar(0.62 + on * 0.5)
      star.rotation.y = on * TAU + wave(t, 1.4, i) * 0.25
      star.position.y = wave(t, 1.8, i * 0.7) * 0.05
    })
    bell.rotation.z = wave(t, 30) * 0.1 * Math.max(0, wave(t, 1.1) - 0.7) * 3
    guest.armR.rotation.z = Math.max(0, wave(t, 1.1)) * 1.7
    guest.root.position.y = Math.max(0, wave(t, 6)) * 0.04
    guest2.head.rotation.z = wave(t, 1.6) * 0.12
  }
}

/** A garden where what customers told us keeps blooming. */
const chatMemory: Scene = k => {
  k.air = { kind: 'petal', color: '#ffa9c6' }
  k.put(k.hill('#c9e8bb', 2.2, 0.9), 1.8, -0.04, -2.9)
  k.put(k.hill('#dcefc4', 2, 0.75), -1.9, -0.04, -2.6)
  const tree = k.put(group(at(k.rod('#a9795a', 0.13, 1.1, 0.08), 0, 0.55), at(k.ball('#f7a8c4', 0.62, 0.5, 0.5), 0, 1.4), at(k.ball('#fbbfd3', 0.4), -0.5, 1.15), at(k.ball('#f59abb', 0.42), 0.48, 1.2, 0.05), at(k.ball('#ffd0df', 0.32), 0.1, 1.78)), 1.45, 0, -0.6, 0, 1.08)
  // Photos hang from the branches.
  const photos = ([[-0.62, 0.98, '#8fc7f5'], [0.1, 0.86, '#ffd37a'], [0.66, 0.96, '#a8dba0']] as const).map(([x, y, color], i) => {
    const photo = at(group(at(k.rod('#ffffff', 0.006, 0.2), 0, -0.1), at(k.box('#ffffff', 0.25, 0.3, 0.03, 0.02, { glow: [0, 0.15] }), 0, -0.33), at(k.box(color, 0.19, 0.17, 0.034, 0.01), 0, -0.3), at(k.ball('#ffe3cc', 0.045, 0.045, 0.012), 0, -0.3, 0.02)), x, y, 0.42)
    tree.add(photo)
    return { photo, i }
  })
  const gardener = k.put(k.chibi({ hair: '#8a5638', style: 'tails', top: '#8ccf7e', bottom: '#5f7fb8', apron: '#fff4e0', hat: 'straw', hatColor: '#f3d592', scarf: '#ef7fa9' }), -0.4, 0, 0.45, -0.35)
  const can = group(k.rod('#5fb7c9', 0.12, 0.2, 0.1), turn(at(k.rod('#5fb7c9', 0.03, 0.24, 0.022), -0.18, 0.04), 0, 0, 1), turn(at(k.ring('#4a9fb0', 0.09, 0.018), 0.1, 0.03), 0, 0, 0))
  gardener.handL.add(at(can, -0.03, -0.08, 0.05))
  const drops = Array.from({ length: 7 }, (_, i) => ({ drop: k.put(k.ball('#8fdcff', 0.022, 0.034, 0.022, { glow: [0.2, 0.8] }), -1.12, 0.55, 0.7), i }))
  const flowers = [-2.3, -1.85, -1.4, -0.98].map((x, i) => {
    const bloom = at(k.heart(['#ef6f9a', '#ff9d6e', '#b48cf2', '#f2788f'][i]!, 0.15), 0, 0.52)
    const flower = group(at(k.rod('#6fb36a', 0.018, 0.4), 0, 0.2), turn(at(k.ball('#7cc47a', 0.1, 0.03, 0.05), 0.08, 0.16), 0, 0, 0.5), bloom)
    return { flower: k.put(flower, x, 0, 0.55 + (i % 2) * 0.3), bloom, i }
  })
  return t => {
    gardener.armL.rotation.set(-0.35, 0, -1.05 + wave(t, 1.8) * 0.08)
    can.rotation.z = 0.75 + wave(t, 1.8) * 0.1
    nod(gardener, t)
    for (const { drop, i } of drops) {
      const p = loop(t, 0.8, i / 7)
      drop.position.set(-p * 0.14 + (i % 3) * 0.04, -p * p * 0.5, (i % 2) * 0.05)
    }
    for (const { flower, bloom, i } of flowers) {
      flower.rotation.z = wave(t, 1.5, i) * 0.1
      bloom.scale.setScalar(1 + wave(t, 2.4, i * 1.3) * 0.13)
      bloom.rotation.y = wave(t, 0.9, i) * 0.5
    }
    for (const { photo, i } of photos) photo.rotation.z = wave(t, 1.3, i * 1.7) * 0.14
  }
}

/** A robot librarian that keeps memories in glowing jars. */
const agentMemory: Scene = k => {
  k.air = { kind: 'spark', color: '#c7b6ff' }
  k.lamp = [0.4, 1.3, 1]
  const glows = ['#ffd36b', '#7de3ff', '#ff9fc0', '#a6f0a8', '#c3a5ff']
  const jars: Group[] = []
  for (const [y, n] of [[0.08, 5], [0.72, 5], [1.36, 5]] as const) {
    k.put(k.box('#9a6f5a', 2.7, 0.08, 0.42, 0.03), -1, y, -0.75)
    for (let i = 0; i < n; i++) {
      const x = -2.05 + i * 0.52
      if ((i + Math.round(y * 10)) % 3 === 1) {
        for (let b = 0; b < 3; b++) k.put(at(k.box(['#8d7bf0', '#5cc8e8', '#f58fa8'][b]!, 0.1, 0.36 - b * 0.04, 0.26, 0.02), 0, 0.18), x - 0.12 + b * 0.12, y + 0.04, -0.75, 0)
        continue
      }
      const orb = k.ball(glows[(i + Math.round(y * 3)) % 5]!, 0.1, 0.1, 0.1, { glow: [0.55, 1.5] })
      k.put(group(at(k.ball('#eaf6ff', 0.17, 0.19, 0.17, { opacity: 0.32, rough: 0.1 }), 0, 0.19), at(k.rod('#b98a5e', 0.09, 0.07), 0, 0.39), at(orb, 0, 0.17)), x, y + 0.04, -0.72)
      jars.push(group())
      orb.userData.i = jars.length
      jars[jars.length - 1]!.userData.orb = orb
    }
  }
  for (const x of [-2.36, 0.36]) k.put(at(k.box('#855c49', 0.09, 1.95, 0.44, 0.03), 0, 0.97), x, 0, -0.75)
  const keeper = k.put(k.robot('#8d7bf0', '#f6f2ff', '#ffe08a'), 0.95, 0, 0.45, -0.4, 1.1)
  const found = k.ball('#ffd36b', 0.13, 0.13, 0.13, { glow: [0.7, 1.9] })
  k.put(found, 0.35, 1.05, 0.7)
  const owl = k.put(k.critter('#a07a62', 'owl', '#fbe9cf'), 2.1, 0.32, 0.3, -0.35, 0.82)
  k.put(k.book('#e5484d', 0.62, 0.12, 0.44), 2.1, 0, 0.3, 0.1)
  k.put(k.book('#5cc8e8', 0.56, 0.1, 0.4), 2.08, 0.12, 0.3, -0.15)
  k.put(k.book('#ffcf4d', 0.5, 0.1, 0.38), 2.12, 0.22, 0.3, 0.2)
  return t => {
    jars.forEach(({ userData }, i) => {
      const orb = userData.orb as Group
      orb.position.y = 0.17 + wave(t, 1.6, i * 1.4) * 0.03
      orb.scale.setScalar(0.1 * (1 + wave(t, 2.2, i) * 0.12))
    })
    keeper.root.position.y = 0.05 + wave(t, 1.9) * 0.04
    keeper.armL.rotation.set(-0.9, 0, -0.75 - wave(t, 1.3) * 0.15)
    keeper.armR.rotation.x = -0.4 + wave(t, 1.3) * 0.15
    found.position.set(Math.cos(t * 1.1) * 0.1, wave(t, 1.3) * 0.12, 0)
    owl.head.rotation.y = wave(t, 0.7) * 0.5
    owl.head.rotation.z = wave(t, 1.3) * 0.12
  }
}

/** The morning report, on an easel. */
const opsReports: Scene = k => {
  k.air = { kind: 'paper', color: '#ffffff' }
  k.lamp = [0.2, 1.7, 1.2]
  k.put(k.hill('#bfe5d5', 2.5, 0.85), 0.8, -0.04, -3)
  const board = group(at(k.box('#ffffff', 1.65, 1.15, 0.08, 0.06, { glow: [0, 0.14] }), 0, 1.22), at(k.box('#3fae8e', 1.65, 0.16, 0.09, 0.05), 0, 1.75))
  for (const s of [-1, 1]) board.add(turn(at(k.rod('#b9835c', 0.035, 1.9), s * 0.6, 0.9, -0.12), 0.1, 0, -s * 0.1))
  const columns = ['#7ad0b8', '#ffc75f', '#5b8def', '#f58f7c'].map((color, i) => {
    const column = at(k.box(color, 0.19, 0.5, 0.06, 0.03, { glow: [0.03, 0.3] }), -0.52 + i * 0.28, 1, 0.06)
    board.add(column)
    return column
  })
  const pie = at(group(turn(k.rod('#f2c14e', 0.2, 0.05), HALF), k.ring('#e5484d', 0.2, 0.035, 2.2)), 0.6, 1.25, 0.07)
  board.add(pie)
  k.put(board, -0.75, 0, -0.45, 0.14, 1.08)
  const speaker = k.put(k.chibi({ hair: '#2f2b33', top: '#3fae8e', bottom: '#4b4f63', tie: '#e5484d', eyewear: 'glasses' }), 0.72, 0, 0.45, -0.3)
  speaker.handL.add(turn(at(k.rod('#8a5a3c', 0.014, 0.62), 0, -0.24), 0, 0, 0))
  const printer = k.put(group(at(k.box('#eef1f6', 0.72, 0.36, 0.5, 0.09), 0, 0.42), at(k.box('#596480', 0.5, 0.05, 0.1, 0.02), 0, 0.46, 0.22), at(k.box('#c9a079', 0.86, 0.24, 0.6, 0.05), 0, 0.12), at(k.ball('#7dffb2', 0.022, 0.022, 0.022, { glow: [0.8, 2] }), 0.27, 0.54, 0.25)), 1.95, 0, 0.05, -0.3)
  const sheet = at(k.box('#ffffff', 0.4, 0.015, 0.4, 0.005), 0, 0.45, 0.2)
  printer.add(sheet)
  const bear = k.put(k.critter('#c89468', 'bear'), -2.2, 0, 0.6, 0.55, 0.95)
  return t => {
    columns.forEach((column, i) => {
      const h = 0.5 + i * 0.16 + wave(t, 1.1, i) * 0.16
      column.scale.y = h / 0.5 * 0.9
      column.position.y = 0.78 + (h * 0.9) / 2
    })
    pie.rotation.z = t * 0.6
    speaker.armL.rotation.set(-0.35, 0, -1.55 + wave(t, 1.1) * 0.22)
    nod(speaker, t)
    const p = loop(t, 3.4)
    sheet.position.z = 0.12 + ease(p * 1.6) * 0.34
    sheet.position.y = 0.45 - ease((p - 0.6) * 2.6) * 0.3
    sheet.rotation.x = ease((p - 0.6) * 2.6) * 0.5
    bear.armL.rotation.x = bear.armR.rotation.x = -1.2 + wave(t, 7) * 0.1
    bear.armL.rotation.z = 0.5 + Math.abs(wave(t, 7)) * -0.3
    bear.armR.rotation.z = -0.5 + Math.abs(wave(t, 7)) * 0.3
  }
}

/** Money in, money out: coins hop into the piggy bank. */
const journal: Scene = k => {
  k.air = { kind: 'spark', color: '#ffd36b' }
  k.lamp = [0.9, 1.6, 1.2]
  k.put(k.hill('#c9dcfa', 2.4, 0.9), -1, -0.04, -3)
  const pig = group(k.ball('#f9a8b8', 0.68, 0.56, 0.55), at(k.rod('#f58fa4', 0.2, 0.12), 0, 0, 0), at(k.box('#c9647a', 0.26, 0.04, 0.07, 0.02), 0, 0.545))
  const snout = pig.children[1]!
  at(snout, -0.62, -0.02, 0.22)
  turn(snout, 0, 0.35, HALF)
  for (const s of [-1, 1]) pig.add(at(k.ball('#c9647a', 0.025, 0.04, 0.03), -0.69, -0.02, 0.2 + s * 0.06), turn(at(k.rod('#f58fa4', 0.13, 0.2, 0.02), -0.3, 0.48, 0.1 + s * 0.24), s * 0.4, 0, 0.3))
  pig.add(at(k.ball('#3a2a2c', 0.045, 0.062, 0.04, { rough: 0.2 }), -0.46, 0.17, 0.42), at(k.ball('#ff8a9c', 0.07, 0.04, 0.03, { opacity: 0.7 }), -0.4, 0.03, 0.47), turn(at(k.ring('#f58fa4', 0.08, 0.025, 5), 0.68, 0.08), 0, HALF))
  for (const [x, z] of [[-0.32, 0.25], [0.32, 0.25], [-0.32, -0.25], [0.32, -0.25]] as const) pig.add(at(k.rod('#f58fa4', 0.12, 0.26), x, -0.5, z))
  const bank = k.put(at(pig, 0, 0.62), 0.95, 0, -0.1, 0.12, 1.05)
  const coins = Array.from({ length: 4 }, (_, i) => ({ coin: k.put(k.coin(0.14), 0.95, 1.2, -0.05), i }))
  for (const [x, n] of [[2.15, 5], [2.5, 3], [1.9, 2]] as const) for (let i = 0; i < n; i++) k.put(turn(k.coin(0.17), 0, 0, 0), x + (i % 2) * 0.02, 0.03 + i * 0.062, 0.35)
  const clerk = k.put(k.chibi({ hair: '#50342b', style: 'bun', top: '#4a86e8', bottom: '#f2b84b', eyewear: 'glasses' }), -0.85, 0, 0.4, 0.25)
  const ledger = at(group(turn(at(k.box('#2f6fd6', 0.3, 0.38, 0.03, 0.02), -0.14, 0), 0, 0.25), turn(at(k.box('#2f6fd6', 0.3, 0.38, 0.03, 0.02), 0.14, 0), 0, -0.25), at(k.box('#fffaf0', 0.5, 0.33, 0.03, 0.01), 0, 0, -0.02)), 0, 0.56, 0.42)
  clerk.root.add(turn(ledger, -0.7))
  k.put(k.plant('#7cc48b', '#4a86e8'), -2.1, 0, 0.1, 0, 1.3)
  return t => {
    for (const { coin, i } of coins) {
      const p = loop(t, 3.2, i / 4)
      coin.position.set((1 - p) * -0.95, 0.25 + Math.sin(p * Math.PI * 0.92 + 0.25) * 0.75 - p * 0.35, 0)
      coin.rotation.y = t * 5 + i
      coin.scale.setScalar(clamp(p * 6) * clamp((1 - p) * 9) + 0.001)
    }
    const gulp = Math.max(0, 1 - loop(t, 0.8) * 4)
    bank.scale.set(1 + gulp * 0.04, 1 - gulp * 0.05, 1 + gulp * 0.04)
    clerk.armL.rotation.set(-1.15, 0, 0.1)
    clerk.armR.rotation.set(-1.2 + wave(t, 9) * 0.06, 0, -0.2 + wave(t, 4.5) * 0.1)
    clerk.head.rotation.x = 0.1 + wave(t, 0.9) * 0.05
  }
}

/** The conveyor of AI jobs. */
const jobs: Scene = k => {
  k.air = { kind: 'spark', color: '#ffc58a' }
  k.lamp = [0.4, 1.6, 1.1]
  k.put(k.gear('#f7d3b0', 0.75, 11, 0.12), -1.9, 1.25, -1.5)
  const gear = k.put(k.gear('#f0b583', 0.55, 9, 0.14), -0.95, 1.75, -1.4)
  const gear2 = k.put(k.gear('#9fd0da', 0.62, 10, 0.14), 2.15, 1.45, -1.4)
  k.put(at(k.box('#5d6b85', 4.5, 0.18, 0.7, 0.09), 0, 0.5), 0.1, 0, -0.15)
  for (const x of [-1.8, -0.6, 0.6, 1.8]) k.put(at(k.rod('#47536b', 0.06, 0.45), 0, 0.22), x + 0.1, 0, -0.15)
  const rollers = Array.from({ length: 9 }, (_, i) => k.put(turn(k.rod('#8fa0bd', 0.055, 0.74), HALF), -1.9 + i * 0.5, 0.55, -0.15))
  const parcels = ['#ffb86b', '#7ad0e0', '#f58f7c', '#a6d98a'].map((color, i) => ({ parcel: k.put(k.crate(color, 0.42, '#ffffff'), 0, 0.6, -0.15), i }))
  const press = group(at(k.box('#f0954a', 0.6, 0.34, 0.6, 0.1), 0, 0), at(k.rod('#cfd8e6', 0.07, 0.6), 0, 0.42), at(k.ball('#7dffb2', 0.05, 0.05, 0.05, { glow: [0.6, 2] }), 0.2, 0.05, 0.3))
  k.put(press, 0.15, 1.55, -0.15)
  k.put(at(k.box('#e0dce4', 0.9, 0.2, 0.7, 0.08), 0, 0), 0.15, 2.3, -0.2)
  const robot = k.put(k.robot('#f0954a'), -1.15, 0, 0.65, 0.35, 1)
  const worker = k.put(k.chibi({ hair: '#3d2b26', top: '#5fb7c9', bottom: '#46618c', hat: 'helmet', hatColor: '#ffcf4d', apron: '#46618c' }), 1.35, 0, 0.6, -0.25)
  worker.handL.add(turn(at(k.box('#ffffff', 0.26, 0.34, 0.03, 0.02), 0, -0.08, 0.06), 0.3))
  return t => {
    gear.rotation.z = t * 0.5
    gear2.rotation.z = -t * 0.45
    for (const roller of rollers) roller.rotation.y = -t * 3
    for (const { parcel, i } of parcels) {
      const x = loop(t, 9, i / 4) * 4.4 - 2.1
      const squash = Math.max(0, 1 - Math.abs(x - 0.15) * 4)
      parcel.position.x = x
      parcel.scale.set(clamp((x + 2.1) * 4) * clamp((2.3 - x) * 4) + 0.001, (clamp((x + 2.1) * 4) * clamp((2.3 - x) * 4) + 0.001) * (1 - squash * 0.12), clamp((x + 2.1) * 4) * clamp((2.3 - x) * 4) + 0.001)
    }
    const beat = loop(t, 2.25)
    press.position.y = -ease(1 - Math.abs(beat - 0.5) * 5) * 0.4
    robot.armR.rotation.set(-1.3, 0, 0.1 + wave(t, 2.8) * 0.4)
    robot.armL.rotation.x = -1.2 + wave(t, 2.8) * 0.3
    robot.head.rotation.z = wave(t, 1.4) * 0.08
    worker.armL.rotation.x = -1.15
    worker.armR.rotation.set(-1.25 + wave(t, 7) * 0.08, 0, -0.35)
    nod(worker, t)
  }
}

/** A detective on the trail of what happened. */
const activityLogs: Scene = k => {
  k.air = { kind: 'petal', color: '#d9b98a' }
  k.lamp = [-1.4, 1.3, 0.8]
  k.put(k.hill('#d7e3bb', 2.4, 0.95), -1.2, -0.04, -3)
  k.put(k.hill('#e6dcb8', 2, 0.8), 1.7, -0.04, -2.7)
  k.put(k.pine('#6fae78', 1.6), 2.4, 0, -0.9)
  k.put(k.pine('#84bd83', 1.25), 1.75, 0, -1.15)
  k.put(k.pine('#6fae78', 1.4), -2.45, 0, -1)
  k.put(k.lantern('#6b5a4c', 1.2), -1.55, 0, -0.25)
  const sign = group(at(k.rod('#9a6d50', 0.05, 1.1), 0, 0.55), turn(at(k.box('#e0a86c', 0.72, 0.22, 0.07, 0.04), 0.1, 0.98, 0.03), 0, 0, 0.06), turn(at(k.box('#cf9258', 0.62, 0.2, 0.07, 0.04), -0.08, 0.68, 0.03), 0, 0, -0.06))
  k.put(sign, 1.2, 0, -0.35, -0.1)
  const sleuth = k.put(k.chibi({ hair: '#7a4a32', top: '#b58a5e', bottom: '#6b4f3c', hat: 'detective', hatColor: '#c79a68', scarf: '#e5484d' }), 0.1, 0, 0.45, -0.3)
  const glass = group(at(k.rod('#8a5a3c', 0.026, 0.24), 0, 0), at(k.ring('#5a4436', 0.17, 0.028), 0, 0.28), at(turn(k.rod('#bfeaff', 0.16, 0.02, 0.16, { opacity: 0.45, rough: 0.1 }), HALF), 0, 0.28))
  sleuth.handL.add(turn(at(glass, 0, 0.02, 0.06), 0, 0, 2.4))
  const dog = k.put(k.critter('#e8b77c', 'bear'), -1.05, 0, 0.75, -0.4, 0.78)
  // Footprints appear one by one in front of them.
  const steps = Array.from({ length: 9 }, (_, i) => ({ step: k.put(turn(k.ball('#8a6a50', 0.085, 0.13, 0.012, { opacity: 0.6 }), -HALF, 0, 0.3), -0.75 - i * 0.26 + (i > 4 ? 3.9 : 0), 0.015, 1.02 + (i % 2) * 0.17), i }))
  return t => {
    walking(sleuth, t, 4.2)
    sleuth.root.position.x = wave(t, 0.45) * 0.3
    sleuth.armL.rotation.set(-1.1, 0, -0.5 + wave(t, 1.2) * 0.2)
    sleuth.head.rotation.x = 0.12
    nod(sleuth, t)
    dog.root.position.x = wave(t, 0.45, -0.4) * 0.3
    dog.root.position.y = Math.abs(wave(t, 5)) * 0.07
    dog.head.rotation.z = wave(t, 2.5) * 0.12
    for (const { step, i } of steps) {
      const p = loop(t, 5.4, -i / 9)
      const s = ease(p * 12) * (1 - ease((p - 0.72) * 4)) + 0.001
      step.scale.set(0.085 * s, 0.13 * s, 0.012)
    }
  }
}

/** Counting coins on a big calculator. */
const costLogs: Scene = k => {
  k.air = { kind: 'spark', color: '#ffe08a' }
  k.lamp = [0.4, 1.5, 1.3]
  k.put(k.hill('#f5e2ab', 2.5, 0.85), 0.6, -0.04, -3)
  const calc = group(at(k.box('#58b98a', 1.05, 1.5, 0.24, 0.14), 0, 0.78), at(k.box('#25443c', 0.8, 0.32, 0.05, 0.05), 0, 1.27, 0.12))
  const keys = Array.from({ length: 12 }, (_, i) => {
    const key = at(k.box(i === 11 ? '#f58f7c' : i % 4 === 3 ? '#ffcf4d' : '#f4fbf6', 0.17, 0.15, 0.09, 0.04), -0.31 + (i % 4) * 0.205, 0.9 - Math.floor(i / 4) * 0.24, 0.14)
    calc.add(key)
    return key
  })
  const digits = Array.from({ length: 5 }, (_, i) => {
    const digit = at(k.box('#a6ffd0', 0.08, 0.17, 0.03, 0.02, { glow: [0.8, 1.6] }), -0.24 + i * 0.13, 1.27, 0.15)
    calc.add(digit)
    return digit
  })
  k.put(calc, -0.75, 0, -0.35, 0.18, 1.12)
  const stacks = ([[0.95, 6], [1.4, 9], [1.85, 4]] as const).map(([x, n], s) => Array.from({ length: n }, (_, i) => ({ coin: k.put(turn(k.coin(0.19), 0, 0), x, 0.035 + i * 0.07, -0.3), i, s, n }))).flat()
  const banker = k.put(k.chibi({ hair: '#c98a3c', style: 'spiky', top: '#e9b23d', bottom: '#4e5d78', tie: '#58b98a' }), 0.5, 0, 0.6, -0.15)
  const coin = k.put(k.coin(0.17), 0.95, 1.05, 0.75)
  const bunny = k.put(k.critter('#fbefe2', 'bunny', '#ffffff'), 2.25, 0, 0.6, -0.4, 0.95)
  return t => {
    const pressed = Math.floor(t * 2.4)
    keys.forEach((key, i) => { key.position.z = (pressed * 7) % 12 === i ? 0.105 : 0.14 })
    digits.forEach((digit, i) => { digit.scale.y = 0.55 + 0.45 * Math.abs(wave(pressed, 1.7, i * 2.1)) })
    for (const { coin: c, i, s, n } of stacks) {
      const p = loop(t, 8, s * 0.12) * (n + 3) - i
      c.position.y = (1 - ease(p)) * 0.7
      c.scale.setScalar(ease(p * 2) * (1 - ease((loop(t, 8, s * 0.12) - 0.94) * 16)) + 0.001)
    }
    const toss = Math.abs(wave(t, 2.4))
    coin.position.y = toss * 0.5 - 0.2
    coin.rotation.x = t * 7
    banker.armR.rotation.set(-1.0, 0, 0.35 + toss * 0.3)
    nod(banker, t)
    bunny.root.position.y = Math.abs(wave(t, 3.2)) * 0.12
  }
}

/** Ringing the bell. */
const notifications: Scene = k => {
  k.air = { kind: 'spark', color: '#ffd36b' }
  k.lamp = [0.5, 1.4, 1.3]
  k.put(k.hill('#fbe0ae', 2.5, 0.9), 1, -0.04, -3)
  for (const s of [-1, 1]) k.put(at(k.box('#c98a5c', 0.14, 2.1, 0.2, 0.05), 0, 1.05), 0.75 + s * 0.85, 0, -0.45)
  k.put(k.box('#b5744a', 2.1, 0.16, 0.34, 0.07), 0.75, 2.12, -0.45)
  const profile = new Shape()
  profile.moveTo(-0.52, -0.42)
  profile.quadraticCurveTo(-0.34, -0.3, -0.34, 0.05)
  profile.quadraticCurveTo(-0.3, 0.42, 0, 0.42)
  profile.quadraticCurveTo(0.3, 0.42, 0.34, 0.05)
  profile.quadraticCurveTo(0.34, -0.3, 0.52, -0.42)
  profile.closePath()
  const bell = group(at(k.ball('#ffc93d', 0.4, 0.5, 0.4, { rough: 0.28, glow: [0.05, 0.25] }), 0, -0.52), at(k.rod('#ffc93d', 0.56, 0.34, 0.4, { rough: 0.28, glow: [0.05, 0.25] }), 0, -0.78), at(turn(k.ring('#f2a92e', 0.55, 0.05), HALF), 0, -0.95), at(k.ring('#b5744a', 0.09, 0.03), 0, 0))
  const clapper = at(group(at(k.ball('#d98a2b', 0.12), 0, -0.5)), 0, -0.55)
  bell.add(clapper)
  k.put(bell, 0.75, 2.0, -0.42)
  const rope = k.put(at(k.rod('#e5484d', 0.022, 1.15), 0, 0), 0.12, 1.42, 0.35)
  const ringer = k.put(k.chibi({ hair: '#e0a15a', style: 'tails', top: '#ef7d6b', bottom: '#7a5a8a', scarf: '#5b8def' }), -0.25, 0, 0.5, 0.25)
  const rings = Array.from({ length: 6 }, (_, i) => ({ arc: k.put(k.ring('#ffcf4d', 0.3, 0.028, 1.3, { glow: [0.5, 1.4], opacity: 0.8 }), 0.75, 1.3, -0.35), i }))
  const phone = k.put(group(at(k.box('#46506e', 0.44, 0.78, 0.08, 0.08), 0, 0.4), at(k.box('#9fd8ff', 0.37, 0.64, 0.02, 0.05, { glow: [0.3, 0.9] }), 0, 0.41, 0.04), at(k.box('#ffffff', 0.3, 0.12, 0.03, 0.04, { glow: [0.2, 0.6] }), 0, 0.58, 0.055), at(k.ball('#e5484d', 0.075, 0.075, 0.04, { glow: [0.2, 0.7] }), 0.21, 0.78, 0.04)), -1.75, 0, 0.35, 0.35, 1.05)
  const chick = k.put(k.critter('#ffd95c', 'bird'), 2.2, 0, 0.6, -0.4, 0.8)
  return t => {
    const swing = wave(t, 3)
    bell.rotation.z = swing * 0.3
    clapper.rotation.z = -wave(t, 3, -0.7) * 0.5
    rope.position.y = swing * 0.12
    ringer.armR.rotation.set(-0.35, 0, 2.55 + swing * 0.2)
    ringer.armL.rotation.set(-0.35, 0, 0)
    ringer.root.position.y = Math.max(0, swing) * 0.12
    for (const { arc, i } of rings) {
      const p = loop(t, 2.1, Math.floor(i / 2) / 3), right = i % 2
      arc.scale.setScalar(1.7 + p * 2.2)
      arc.rotation.z = right ? -0.65 : Math.PI - 0.65
      arc.position.set(0, 0, 0)
      const s = Math.sin(p * Math.PI)
      arc.scale.z = s + 0.001
      arc.visible = p > 0.03 && p < 0.93
    }
    phone.rotation.z = wave(t, 34) * 0.05 * (loop(t, 2.1) < 0.4 ? 1 : 0)
    chick.root.position.y = Math.abs(wave(t, 6)) * 0.08
    chick.armL.rotation.z = -Math.abs(wave(t, 6)) * 0.8
    chick.armR.rotation.z = Math.abs(wave(t, 6)) * 0.8
  }
}

/** Two sides joined by a bridge of puzzle pieces. */
const mcp: Scene = k => {
  k.air = { kind: 'spark', color: '#a5f0df' }
  k.lamp = [0, 1.5, 1.3]
  for (const [x, color, top] of [[-2.05, '#4fb8a8', '#a8e6c8'], [2.05, '#8b83f0', '#d3ccff']] as const) {
    k.stand(group(at(k.box(color, 1.3, 0.62, 1.05, 0.2), 0, 0.31), at(k.box(top, 1.34, 0.14, 1.09, 0.07), 0, 0.62)), x, 0, -0.1)
  }
  const piece = (color: string) => {
    const s = 0.27, shape = new Shape()
    shape.moveTo(-s, -s)
    shape.lineTo(s, -s)
    shape.lineTo(s, -0.08)
    shape.absarc(s + 0.06, 0, 0.1, -2.2, 2.2, false)
    shape.lineTo(s, s)
    shape.lineTo(-s, s)
    shape.lineTo(-s, 0.08)
    shape.absarc(-s + 0.05, 0, 0.1, 2.2, -2.2, true)
    shape.closePath()
    return turn(k.cookie(color, shape, 0.12, { glow: [0.04, 0.35] }), -HALF)
  }
  const pieces = ['#ffc75f', '#f58f7c', '#7ad0e0', '#a6d98a', '#f59abb'].map((color, i) => ({ part: k.put(piece(color), -1.12 + i * 0.56, 0.62, -0.05), i }))
  const robot = k.put(k.robot('#4fb8a8'), 0, 0.7, 0, 0, 0.92)
  const parcel = k.ball('#ffe08a', 0.12, 0.12, 0.12, { glow: [0.8, 2] })
  robot.root.add(at(parcel, 0, 0.62, 0.42))
  const friend = k.put(k.chibi({ hair: '#5b4bb0', style: 'bob', top: '#8b83f0', bottom: '#46518a', headset: '#ffffff' }), 2.1, 0.69, 0.1, -0.45, 0.88)
  const tower = k.put(group(at(k.rod('#e8f7f3', 0.05, 0.9), 0, 0.45), at(k.ball('#ff8f6b', 0.09, 0.09, 0.09, { glow: [0.5, 2] }), 0, 0.96)), -2.35, 0.69, -0.25)
  const rings = [0, 1, 2].map(i => ({ ring: k.put(k.ring('#ff8f6b', 0.2, 0.018, TAU, { glow: [0.5, 1.4], opacity: 0.7 }), -2.35, 1.65, -0.25), i }))
  return t => {
    const cross = Math.sin(t * 0.5), going = Math.cos(t * 0.5) > 0 ? 1 : -1
    const x = cross * 1.35
    robot.root.position.x = x
    robot.root.rotation.y = going * 0.85
    walking(robot, t, 6)
    robot.root.position.x = x
    robot.armL.rotation.set(-1.25, 0, 0.15)
    robot.armR.rotation.set(-1.25, 0, -0.15)
    for (const { part, i } of pieces) {
      const under = Math.max(0, 1 - Math.abs(-1.12 + i * 0.56 - x) * 1.8)
      part.position.y = wave(t, 1.5, i * 0.9) * 0.025 * (1 - under) - under * 0.03
    }
    friend.armR.rotation.z = 2.1 + wave(t, 6) * 0.3
    nod(friend, t)
    tower.rotation.z = wave(t, 1.2) * 0.02
    for (const { ring, i } of rings) {
      const p = loop(t, 2.4, i / 3)
      ring.scale.setScalar(0.5 + p * 1.6)
      ring.scale.z = Math.sin(p * Math.PI) + 0.001
      ring.visible = p < 0.9
    }
  }
}

/** The engine room: a glowing core and the scientist who tends it. */
const aiEngines: Scene = k => {
  k.air = { kind: 'bubble', color: '#a9b8ff' }
  k.lamp = [0.2, 1.3, 1.2]
  k.stand(group(at(k.rod('#5a5f86', 0.72, 0.2, 0.62), 0, 0.1), at(k.rod('#7a80ad', 0.5, 0.16, 0.42), 0, 0.27)), 0.35, 0, -0.45)
  const core = k.put(group(k.ball('#8f7dff', 0.36, 0.36, 0.36, { glow: [0.55, 1.35] })), 0.35, 1.28, -0.45)
  // Two halves of a soft brain around the core.
  const roll = dice(9)
  for (let i = 0; i < 16; i++) {
    const a = roll(0, TAU), b = roll(-1.1, 1.3)
    core.add(at(k.ball(i % 2 ? '#a99bff' : '#7be0ea', roll(0.12, 0.18), undefined, undefined, { glow: [0.35, 0.95] }), Math.cos(a) * Math.cos(b) * 0.33, Math.sin(b) * 0.3, Math.sin(a) * Math.cos(b) * 0.33))
  }
  const orbits = [k.ring('#4fd0d8', 0.72, 0.026, TAU, { glow: [0.5, 1.5] }), k.ring('#ffb86b', 0.84, 0.022, TAU, { glow: [0.4, 1.3] })].map(ring => k.put(group(ring), 0.35, 1.28, -0.45))
  orbits[0]!.add(at(k.ball('#ffffff', 0.065, 0.065, 0.065, { glow: [0.8, 2] }), 0.72, 0))
  orbits[1]!.add(at(k.ball('#ffd36b', 0.06, 0.06, 0.06, { glow: [0.8, 2] }), 0, 0.84))
  const tubes = [[-1.75, '#ff9fb8'], [-2.3, '#7be0ea']].map(([x, color], i) => {
    const liquid = at(k.rod(color as string, 0.17, 0.7, 0.17, { glow: [0.4, 1.2] }), 0, 0.55)
    k.put(group(at(k.rod('#5a5f86', 0.24, 0.16), 0, 0.08), liquid, at(k.rod('#eaf6ff', 0.21, 1.1, 0.21, { opacity: 0.3, rough: 0.08 }), 0, 0.72), at(k.ball('#5a5f86', 0.22, 0.12, 0.22), 0, 1.28)), x as number, 0, -0.45)
    return { liquid, i }
  })
  const doctor = k.put(k.chibi({ hair: '#e9eef8', style: 'spiky', top: '#ffffff', bottom: '#5d6aa0', eyewear: 'goggles', tie: '#7a6cf0' }), -0.8, 0, 0.55, 0.3)
  const flask = group(k.ball('#7dffb2', 0.1, 0.09, 0.1, { glow: [0.5, 1.5] }), at(k.rod('#eaf6ff', 0.035, 0.12, 0.035, { opacity: 0.5 }), 0, 0.12))
  doctor.handR.add(at(flask, 0.03, -0.04, 0.06))
  const helper = k.put(k.robot('#7a6cf0', '#f2f0ff', '#7dffb2'), 1.75, 0, 0.5, -0.45, 0.95)
  return t => {
    core.rotation.y = t * 0.5
    core.position.y = wave(t, 1.4) * 0.05
    core.scale.setScalar(1 + wave(t, 2.8) * 0.035)
    orbits[0]!.rotation.set(1.15, 0, t * 1.2)
    orbits[1]!.rotation.set(1.9 + wave(t, 0.4) * 0.2, 0.5, -t * 0.9)
    for (const { liquid, i } of tubes) {
      const h = 0.75 + wave(t, 0.9, i * 2) * 0.3
      liquid.scale.y = h
      liquid.position.y = 0.2 + h * 0.35
    }
    doctor.armR.rotation.set(-0.9, 0, 0.8 + wave(t, 5) * 0.18)
    doctor.armL.rotation.z = -0.3
    nod(doctor, t)
    helper.root.position.y = 0.04 + wave(t, 2.1) * 0.04
    helper.armL.rotation.z = -1.4 - wave(t, 2.1) * 0.3
    helper.head.rotation.z = wave(t, 1.3) * 0.1
  }
}

/** A conductor and a band of agents. */
const aiAgents: Scene = k => {
  k.air = { kind: 'spark', color: '#c9b6ff' }
  k.lamp = [0, 1.7, 1.4]
  k.put(at(k.rod('#dfe2fb', 2.5, 0.16, 2.4), 0, 0.02), 0.15, 0, -0.35).scale.z = 0.42
  const curtain = (x: number) => { for (let i = 0; i < 4; i++) k.put(at(k.pill(i % 2 ? '#7f9bf5' : '#6a86ec', 0.14, 1.75), 0, 1), x + i * 0.2, 0, -1.15) }
  curtain(-2.6)
  curtain(2.15)
  const band = ([['#5a86f2', -1.7, 0.92], ['#59cf8f', -0.72, 1], ['#ffb547', 1.1, 1], ['#f5829b', 2.02, 0.92]] as const).map(([color, x, s], i) => ({ bot: k.put(k.robot(color), x, 0.1, -0.35 + (i % 3 ? 0 : 0.2), -x * 0.12, s), i }))
  band[0]!.bot.root.add(turn(at(k.box('#e8705f', 0.36, 0.26, 0.1, 0.05), 0, 0.42, 0.34), 0, 0, 0.3), turn(at(k.box('#8a5a3c', 0.42, 0.06, 0.05, 0.02), -0.28, 0.5, 0.36), 0, 0, 0.3))
  const drum = at(group(k.rod('#f5829b', 0.24, 0.26), at(k.rod('#fffaf0', 0.23, 0.02), 0, 0.14)), 0, 0.3, 0.45)
  band[3]!.bot.root.add(drum)
  const conductor = k.put(k.chibi({ hair: '#2f2b3a', style: 'pony', top: '#b07cf0', bottom: '#3d3a5c', tie: '#ffffff', scarf: '#ffcf4d' }), 0.18, 0, 0.75, 0)
  conductor.handR.add(turn(at(k.rod('#ffffff', 0.011, 0.36), 0, -0.16), 0.2))
  const notes = Array.from({ length: 5 }, (_, i) => {
    const note = group(k.ball(['#5a86f2', '#f5829b', '#ffb547', '#59cf8f', '#b07cf0'][i]!, 0.06, 0.045, 0.045, { glow: [0.3, 1.1] }), at(k.rod('#6b6f96', 0.01, 0.22), 0.05, 0.11), turn(at(k.box('#6b6f96', 0.09, 0.03, 0.02, 0.008), 0.09, 0.2), 0, 0, -0.5))
    return { note: k.put(note, -1.6 + i * 0.85, 1.5, 0), i }
  })
  return t => {
    const beat = t * 4.2
    for (const { bot, i } of band) {
      bot.root.position.y = Math.abs(Math.sin(beat / 2 + (i % 2) * 0.4)) * 0.08
      bot.root.rotation.z = Math.sin(beat / 2 + i) * 0.05
      bot.head.rotation.z = Math.sin(beat / 2 + i) * 0.12
      bot.armL.rotation.x = -0.9 + Math.sin(beat + i) * 0.35
      bot.armR.rotation.x = -0.9 - Math.sin(beat + i) * 0.35
    }
    conductor.armL.rotation.set(-0.7, 0, -1.2 - Math.sin(beat / 2) * 0.5)
    conductor.armR.rotation.set(-0.7, 0, 1.2 + Math.sin(beat / 2) * 0.5)
    conductor.head.rotation.z = Math.sin(beat / 4) * 0.1
    for (const { note, i } of notes) {
      const p = loop(t, 4, i / 5)
      note.position.set(wave(t, 1.5, i * 2) * 0.12, p * 0.75, 0)
      note.scale.setScalar(Math.sin(p * Math.PI) * 1.15 + 0.001)
      note.rotation.z = wave(t, 2, i) * 0.3
    }
  }
}

/** A quiet corner, with a helper that brings the coffee. */
const myAssistants: Scene = k => {
  k.air = { kind: 'spark', color: '#ffd9a0' }
  k.sky = [0.35, 1.72, -2.2]
  k.lamp = [-1.6, 1.4, 0.7]
  // The window frames the sun and the moon.
  for (const [x, y, w, h] of [[0, 0.66, 1.62, 0.1], [0, -0.66, 1.62, 0.1], [-0.78, 0, 0.1, 1.35], [0.78, 0, 0.1, 1.35], [0, 0, 0.05, 1.3]] as const) k.put(k.box('#f3d9bd', w, h, 0.1, 0.04), 0.3 + x, 1.55 + y, -1.2)
  for (const s of [-1, 1]) for (let i = 0; i < 2; i++) k.put(k.pill(i ? '#f7b896' : '#f2a37c', 0.11, 1.35), 0.3 + s * (1 + i * 0.17), 1.5, -1.12)
  k.put(at(k.rod('#a9b7f7', 2.1, 0.04), 0, 0.02), 0, 0, 0.1).scale.z = 0.5
  k.put(k.ball('#f09a6b', 0.62, 0.42, 0.5), -0.5, 0.3, -0.1)
  const me = k.put(k.chibi({ hair: '#5a3a33', style: 'bun', top: '#fff0dc', bottom: '#8a9cf5', shoes: '#f58f7c' }), -0.5, 0.18, 0.22, 0.15)
  sitting(me)
  me.root.add(turn(at(k.laptop('#dfe5ee', '#8ad2ff'), 0, 0.36, 0.45), 0, Math.PI))
  const helper = k.put(k.robot('#8a9cf5', '#ffffff', '#7df3ff'), 1.25, 0, 0.45, -0.4)
  const tray = at(group(k.rod('#d99a6c', 0.24, 0.03), at(k.mug('#f58f7c'), 0.03, 0.015)), 0, 0.52, 0.42)
  helper.root.add(tray)
  const steam = [0, 1, 2].map(i => {
    const puff = k.ball('#ffffff', 0.035, 0.035, 0.035, { opacity: 0.6 })
    tray.add(puff)
    return { puff, i }
  })
  const lamp = group(at(k.rod('#8a6a58', 0.16, 0.04), 0, 0.02), at(k.rod('#8a6a58', 0.022, 1.3), 0, 0.65), at(k.rod('#ffdf9e', 0.27, 0.3, 0.16, { glow: [0.15, 1.5] }), 0, 1.4))
  k.put(lamp, -1.75, 0, -0.35)
  k.put(k.plant('#6fbf8b', '#e8835f'), 2.35, 0, -0.15, 0, 1.7)
  // The cat sleeps on the rug.
  const cat = group(k.ball('#f8b26a', 0.3, 0.17, 0.22), at(k.ball('#f8b26a', 0.16, 0.14, 0.14), -0.24, 0.03, 0.1), turn(at(k.ring('#f0a052', 0.2, 0.04, 2.6), 0.08, -0.08, 0.1), -HALF))
  for (const s of [-1, 1]) cat.add(at(k.rod('#f0a052', 0.05, 0.1, 0.008), -0.24 + s * 0.08, 0.17, 0.1), turn(at(k.ring('#7a4a32', 0.026, 0.006, Math.PI), -0.24 + s * 0.06, 0.03, 0.235), 0, 0, Math.PI))
  k.put(cat, -1.8, 0.17, 0.7)
  return t => {
    typing(me, t, -1.05)
    me.head.rotation.x = 0.1
    nod(me, t)
    helper.root.position.set(wave(t, 0.8) * 0.12, 0.05 + wave(t, 2) * 0.035, 0)
    helper.armL.rotation.set(-1.3, 0, 0.1)
    helper.armR.rotation.set(-1.3, 0, -0.1)
    helper.head.rotation.z = wave(t, 1.3) * 0.1
    for (const { puff, i } of steam) {
      const p = loop(t, 2.4, i / 3)
      puff.position.set(0.03 + wave(t, 2, i * 2) * 0.03, 0.2 + p * 0.34, 0)
      puff.scale.setScalar(0.045 * Math.sin(p * Math.PI) + 0.001)
    }
    cat.scale.set(1, 1 + wave(t, 1.6) * 0.06, 1)
  }
}

/** To the top, and the flag goes up. */
const salesMissions: Scene = k => {
  k.air = { kind: 'petal', color: '#ffffff' }
  k.sky = [-0.9, 1.95, -3]
  k.lamp = [1.2, 1.9, 1.2]
  k.put(k.hill('#c6def3', 1.7, 1.7), -1.5, -0.04, -3.2)
  k.put(k.hill('#d7e7f5', 1.5, 1.2), 2.3, -0.04, -3)
  // Steps up the mountain, each one a target.
  const heights = [0.2, 0.4, 0.64, 0.9]
  heights.forEach((h, i) => k.stand(group(at(k.box(['#a8d98f', '#93cc85', '#7fbf80', '#6fb27c'][i]!, 0.86, h, 0.95, 0.12), 0, h / 2), at(k.box('#fff6e4', 0.5, 0.03, 0.4, 0.015), 0, h + 0.005)), -1.55 + i * 0.82, 0, -0.15))
  const flag = group(at(k.rod('#f3f0ea', 0.028, 1.15), 0, 0.57), at(k.ball('#ffcf4d', 0.05), 0, 1.17))
  const cloth = Array.from({ length: 6 }, (_, i) => {
    const strip = at(k.box('#e5484d', 0.1, 0.34, 0.03, 0.012, { glow: [0.05, 0.3] }), 0.07 + i * 0.09, 0.95)
    flag.add(strip)
    return strip
  })
  k.put(flag, 1.2, 0.9, -0.25)
  const climber = k.put(k.chibi({ hair: '#3a2b28', style: 'spiky', top: '#e8605a', bottom: '#3f5f86', bag: '#ffb347', scarf: '#ffcf4d' }), 0, 0, 0.05, 0.35, 0.88)
  const coach = k.put(k.critter('#ffffff', 'bear', '#eef5ff'), 2.3, 0, 0.5, -0.4, 1.05)
  const target = k.put(group(turn(k.rod('#ffffff', 0.36, 0.08), HALF), turn(at(k.rod('#e8605a', 0.28, 0.09), 0, 0, 0.005), HALF), turn(at(k.rod('#ffffff', 0.18, 0.1), 0, 0, 0.01), HALF), turn(at(k.rod('#e8605a', 0.09, 0.11), 0, 0, 0.015), HALF)), -2.25, 0.95, 0)
  k.put(at(k.rod('#b9835c', 0.03, 0.7), 0, 0.35), -2.25, 0, -0.05)
  return t => {
    cloth.forEach((strip, i) => {
      strip.position.z = wave(t, 5, -i * 0.8) * 0.018 * i
      strip.position.y = 0.95 + wave(t, 5, -i * 0.8) * 0.007 * i
      strip.rotation.y = Math.cos(t * 5 - i * 0.8) * 0.28
    })
    // Hop from step to step, cheer at the top, start again.
    const p = loop(t, 9) * 6, step = Math.min(3, Math.floor(p)), f = step < 3 ? ease((p - step - 0.35) * 1.6) : 0
    const from = heights[step]!, to = heights[Math.min(3, step + 1)]!
    const hop = Math.sin(f * Math.PI)
    climber.root.position.set(-1.55 / 0.88 + ((step + f) * 0.82) / 0.88, (from + (to - from) * f + hop * 0.2) / 0.88, 0)
    const cheer = p > 3.3 ? 1 : 0
    climber.armL.rotation.set(0, 0, cheer * (-2.3 - wave(t, 9) * 0.25) - hop)
    climber.armR.rotation.set(0, 0, cheer * (2.3 + wave(t, 9) * 0.25) + hop)
    climber.legL.rotation.x = -hop * 0.7
    climber.legR.rotation.x = hop * 0.5
    nod(climber, t)
    const out = ease((p - 5.7) * 4) + (1 - ease(p * 4))
    climber.root.scale.setScalar(Math.max(0.001, 1 - out))
    coach.armL.rotation.z = -1.6 - Math.abs(wave(t, 5)) * 0.8
    coach.armR.rotation.z = 1.6 + Math.abs(wave(t, 5)) * 0.8
    coach.root.position.y = Math.abs(wave(t, 5)) * 0.06
    target.rotation.y = wave(t, 1.2) * 0.35
  }
}

/** A bright idea over the shop shelf. */
const recommendations: Scene = k => {
  k.air = { kind: 'spark', color: '#ffe08a' }
  k.sky = [-1.3, 2.0, -3]
  k.lamp = [1.25, 1.75, 0.9]
  for (const y of [0.1, 0.78, 1.42]) k.put(k.box('#d9a273', 2, 0.08, 0.5, 0.03), -1.25, y, -0.7)
  for (const x of [-2.26, -0.24]) k.put(at(k.box('#c98f62', 0.09, 1.75, 0.5, 0.03), 0, 0.87), x, 0, -0.7)
  const goods = ['#ee7f9b', '#7ad0e0', '#ffc75f', '#a6d98a', '#b48cf2', '#f58f7c', '#5b8def', '#59cf8f'].map((color, i) => {
    const kind = i % 3, low = i < 4
    const item = kind === 0 ? k.crate(color, 0.4, '#ffffff') : kind === 1 ? group(at(k.rod(color, 0.14, 0.36), 0, 0.18), at(k.rod('#ffffff', 0.08, 0.1), 0, 0.41)) : group(at(k.ball(color, 0.2), 0, 0.2))
    return { item: k.put(item, -1.95 + (i % 4) * 0.47, low ? 0.14 : 0.82, -0.62), i }
  })
  const bulb = group(k.ball('#ffd95c', 0.4, 0.42, 0.4, { glow: [0.4, 1.35], rough: 0.25 }), at(k.rod('#cfd8e6', 0.17, 0.2, 0.22), 0, -0.44), at(k.ring('#9fb0c9', 0.17, 0.025), 0, 0), at(k.ball('#8a97b0', 0.1, 0.07, 0.1), 0, -0.56))
  turn(at(bulb.children[2]!, 0, -0.47), HALF)
  k.put(bulb, 1.25, 1.75, -0.35)
  const rays = Array.from({ length: 8 }, (_, i) => {
    const a = (i / 8) * TAU + 0.39
    const ray = turn(at(k.pill('#ffcf4d', 0.026, 0.12, { glow: [0.5, 1.6] }), Math.cos(a) * 0.6, Math.sin(a) * 0.6), 0, 0, a - HALF)
    bulb.add(ray)
    return { ray, a }
  })
  const seller = k.put(k.chibi({ hair: '#a8552f', style: 'tails', top: '#f4b740', bottom: '#7a5a4a', apron: '#fff4e0', scarf: '#ee7f9b' }), 0.55, 0, 0.5, -0.15)
  const gift = at(group(k.box('#ee7f9b', 0.36, 0.28, 0.3, 0.04), k.box('#ffffff', 0.07, 0.29, 0.31, 0.01), at(k.ball('#ffffff', 0.07, 0.04, 0.04), -0.06, 0.17), at(k.ball('#ffffff', 0.07, 0.04, 0.04), 0.06, 0.17)), 0, 0.58, 0.42)
  seller.root.add(gift)
  const fan = k.put(k.critter('#b7c4d9', 'cat', '#ffffff'), 2.05, 0, 0.6, -0.55, 1.02)
  return t => {
    const pick = Math.floor(t * 0.7) % 8
    for (const { item, i } of goods) {
      const on = pick === i ? Math.sin(((t * 0.7) % 1) * Math.PI) : 0
      item.position.y = on * 0.12
      item.rotation.y = on * 1.2
    }
    bulb.position.y = wave(t, 1.5) * 0.05
    bulb.rotation.z = wave(t, 1.1) * 0.07
    for (const { ray, a } of rays) {
      const r = 0.58 + (wave(t, 3) + 1) * 0.045
      ray.position.set(Math.cos(a) * r, Math.sin(a) * r, 0)
    }
    seller.armL.rotation.set(-1.25, 0, 0.1)
    seller.armR.rotation.set(-1.25, 0, -0.1)
    gift.position.y = 0.58 + wave(t, 2.1) * 0.02
    nod(seller, t)
    fan.armL.rotation.set(-1.5 + wave(t, 4) * 0.2, 0, 0)
    fan.armR.rotation.set(-1.5 - wave(t, 4) * 0.2, 0, 0)
    fan.root.position.y = Math.max(0, wave(t, 4)) * 0.06
  }
}

/** Reading under an owl's eye, by a book as big as a sofa. */
const knowledge: Scene = k => {
  k.air = { kind: 'paper', color: '#fff3d6' }
  k.lamp = [0.9, 1.4, 1.1]
  k.put(k.hill('#cfe5c9', 2.4, 1), 1.6, -0.04, -3)
  k.put(k.tree('#7fbf7f', 1.9), -2.25, 0, -0.8, 0, 1.1)
  const book = group(at(k.box('#3f7f5a', 2.1, 0.08, 1.1, 0.04), 0, 0.04))
  for (const s of [-1, 1]) book.add(turn(at(k.box('#fffaf0', 0.98, 0.14, 1, 0.05), s * 0.5, 0.15), 0, 0, s * 0.09))
  for (const s of [-1, 1]) for (let i = 0; i < 4; i++) book.add(turn(at(k.box('#c9b894', 0.62 - (i % 2) * 0.14, 0.012, 0.04, 0.004), s * 0.5, 0.232, -0.28 + i * 0.17), 0, 0, s * 0.09))
  k.put(turn(book, 0.42), 0.35, 0.18, -0.35, 0, 1.12)
  const pages = [0, 1].map(i => {
    const page = at(group(at(k.box('#ffffff', 0.92, 0.018, 0.94, 0.008), 0.47, 0)), 0, 0.24)
    book.add(page)
    return { page, i }
  })
  const reader = k.put(k.chibi({ hair: '#6b4630', style: 'bob', top: '#e0a458', bottom: '#5c7a5f', eyewear: 'glasses', hat: 'grad', hatColor: '#3d4a66' }), -1.05, 0, 0.55, 0.3)
  const own = at(group(turn(at(k.box('#e5484d', 0.22, 0.3, 0.03, 0.02), -0.11, 0), 0, 0.35), turn(at(k.box('#e5484d', 0.22, 0.3, 0.03, 0.02), 0.11, 0), 0, -0.35)), 0, 0.55, 0.4)
  reader.root.add(turn(own, -0.6))
  let y = 0
  for (const [color, w, r] of [['#5b8def', 0.82, 0.1], ['#f2b84b', 0.74, -0.14], ['#e96d72', 0.78, 0.06], ['#5c9e72', 0.66, -0.08]] as const) {
    k.put(k.book(color, w, 0.17, 0.5), 1.95, y, 0.1, r)
    y += 0.17
  }
  const owl = k.put(k.critter('#9a7a5e', 'owl', '#fdeed6'), 1.95, y, 0.12, -0.35, 1)
  // A sheet thrown up from the page stops over the book, lies down in it and is one of its pages.
  const over = at(group(), 0, 0.98, 0.1)
  book.add(over)
  const sheets = Array.from({ length: 5 }, (_, i) => {
    const sheet = group(k.box('#ffffff', 0.44, 0.56, 0.02, 0.008, { glow: [0.12, 0.35] }), at(k.box('#4f9d74', 0.2, 0.05, 0.012, 0.004), -0.06, 0.18, 0.01))
    for (let line = 0; line < 3; line++) sheet.add(at(k.box('#c9b894', 0.32 - (line % 2) * 0.08, 0.026, 0.012, 0.004), 0, 0.06 - line * 0.1, 0.01))
    sheet.visible = false
    book.add(sheet)
    return { sheet, side: i % 2 ? -1 : 1, caught: -9 }
  })
  const bits = Array.from({ length: 12 }, (_, i) => {
    const bit = i % 2 ? k.star('#ffcf4d', 0.08) : k.heart('#ff8f8a', 0.06)
    bit.visible = false
    book.add(bit)
    return { bit, a: (i / 12) * TAU, i }
  })
  let now = 0, reaching = -9, caught = -9, burst = -9, next = 0
  k.goal = {
    spot: over,
    size: 0.56,
    reach: () => { reaching = now },
    land: () => {
      caught = now
      reaching = -9
      sheets[next++ % sheets.length]!.caught = now
      if (now - burst > 0.6) burst = now
      owl.poke()
    },
    rest: () => {
      reaching = caught = burst = -9
      for (const one of sheets) one.caught = -9
    },
  }
  const letters = Array.from({ length: 6 }, (_, i) => ({ glyph: k.put(i % 2 ? k.star('#ffcf4d', 0.09) : k.box(['#7ad0e0', '#f58f7c', '#a6d98a'][i / 2]!, 0.13, 0.13, 0.13, 0.03, { glow: [0.15, 0.7] }), 0.35 + (i - 2.5) * 0.24, 0.75, -0.4), i }))
  return t => {
    now = t
    for (const { page, i } of pages) page.rotation.z = 0.12 + ease(loop(t, 5, i / 2) * 2.2) * (Math.PI - 0.24)
    for (const { glyph, i } of letters) {
      const p = loop(t, 5, i / 6)
      glyph.position.set(wave(t, 1.2, i) * 0.12, p * 1.35, 0)
      glyph.rotation.set(t + i, t * 0.8, 0)
      glyph.scale.setScalar(Math.sin(p * Math.PI) + 0.001)
    }
    reader.armL.rotation.set(-1.15, 0, 0.12)
    reader.armR.rotation.set(-1.15 + Math.max(0, wave(t, 1.25)) * 0.12, 0, -0.12)
    reader.head.rotation.x = 0.14
    reader.head.rotation.y = wave(t, 1.25) * 0.09
    owl.head.rotation.y = wave(t, 0.6) * 0.7
    owl.armL.rotation.z = -Math.max(0, wave(t, 0.6, 1) - 0.7) * 3
    owl.armR.rotation.z = Math.max(0, wave(t, 0.6, 1) - 0.7) * 3

    for (const { sheet, side, caught: from } of sheets) {
      const since = t - from, down = ease((since - 0.3) / 0.7)
      sheet.visible = since >= 0 && since < 1.5
      if (!sheet.visible) continue
      // Over the page first, then into it.
      sheet.position.set(side * 0.5 * down, over.position.y + (0.26 - over.position.y) * down - ease((since - 1.05) / 0.4) * 0.12, over.position.z * (1 - down))
      sheet.rotation.set(-HALF * down, 0, side * 0.09 * down)
    }
    for (const { bit, a, i } of bits) {
      const p = (t - burst) / 1.1
      bit.visible = p > 0 && p < 1
      if (!bit.visible) continue
      const far = (0.45 + (i % 3) * 0.2) * (1 - (1 - p) ** 3)
      bit.position.set(Math.cos(a) * far * 1.5, over.position.y + Math.sin(a) * far - p * p * 0.3, 0.3)
      bit.rotation.z = a + p * 3
      bit.scale.setScalar(Math.sin(p * Math.PI) + 0.001)
    }
    // The reader looks up while it comes, and the owl claps once it is there.
    const since = t - caught, up = Math.max(t - reaching < 3 ? ease((t - reaching) / 0.25) : 0, 1 - ease((since - 0.5) / 0.5))
    reader.head.rotation.x -= 0.4 * up
    const clap = since < 1.4 ? Math.sin(clamp(since / 1.4) * Math.PI) * (1.1 + wave(t, 16) * 0.7) : 0
    owl.armL.rotation.z -= clap
    owl.armR.rotation.z += clap
  }
}

/** Customers in the park, everyone with a card and a heart. */
const crm: Scene = k => {
  k.air = { kind: 'petal', color: '#ffb0ac' }
  k.put(k.hill('#cfe9d3', 2.5, 0.95), -1, -0.04, -3)
  k.put(k.hill('#e2f0cf', 1.9, 0.75), 2, -0.04, -2.7)
  k.put(k.tree('#7fc4a0', 1.55), -2.35, 0, -0.75, 0, 1.1)
  k.put(k.tree('#a4d69a', 1.2), 2.55, 0, -0.8, 0, 1.05)
  const people = [
    k.put(k.chibi({ hair: '#4b2f2a', style: 'pony', top: '#e96d72', bottom: '#4a5876', scarf: '#ffcf4d' }), -1.25, 0, 0.3, 0.2),
    k.put(k.chibi({ skin: '#f6c9a4', hair: '#2f2a2e', top: '#7fc4a0', bottom: '#6b5a4c', eyewear: 'glasses' }), 0.05, 0, 0.6),
    k.put(k.chibi({ hair: '#d99a4e', style: 'bun', top: '#8a9cf5', bottom: '#f3e4d0' }), 1.35, 0, 0.3, -0.2),
  ]
  const cards = ['#e96d72', '#7fc4a0', '#8a9cf5'].map((color, i) => ({ card: k.put(k.card(color), -1.25 + i * 1.3, 1.95, i === 1 ? -0.25 : -0.4), i }))
  const hearts = Array.from({ length: 6 }, (_, i) => ({ heart: k.put(k.heart(i % 2 ? '#ff8f8a' : '#e5484d', 0.1, { glow: [0.25, 0.9] }), -1.6 + i * 0.68, 1.1, -0.35), i }))
  const dog = k.put(k.critter('#f3d2a2', 'bear'), 2.2, 0, 0.75, -0.4, 0.75)
  return t => {
    waving(people[0]!, t)
    waving(people[2]!, t + 1.8)
    people[1]!.armL.rotation.set(-1.1, 0, -0.2 + wave(t, 1.6) * 0.12)
    people[1]!.armR.rotation.set(-1.1, 0, 0.2 - wave(t, 1.6) * 0.12)
    people.forEach((p, i) => nod(p, t, i * 1.6))
    for (const { card, i } of cards) {
      card.position.y = wave(t, 1.5, i * 1.3) * 0.06
      card.rotation.y = wave(t, 0.9, i * 1.8) * 0.45
    }
    for (const { heart, i } of hearts) {
      const p = loop(t, 4.6, (i * 0.37) % 1)
      heart.position.set(wave(t, 1.6, i) * 0.1, p * 1.15, 0)
      heart.scale.setScalar(Math.sin(p * Math.PI) + 0.001)
      heart.rotation.y = wave(t, 1.8, i) * 0.5
    }
    dog.root.position.y = Math.abs(wave(t, 5.5)) * 0.09
    dog.head.rotation.z = wave(t, 2.75) * 0.14
  }
}

/** On the road with the parcels. */
const dropship: Scene = k => {
  k.air = { kind: 'petal', color: '#ffffff' }
  k.lamp = [1.9, 0.8, 1.1]
  k.put(k.hill('#c8e2f5', 2.4, 1.1), -1.4, -0.04, -3.3)
  k.put(k.hill('#d5ebcf', 2.1, 0.8), 1.4, -0.04, -2.8)
  k.put(group(k.box('#77809a', 4.5, 0.05, 1, 0.02), at(k.rod('#77809a', 0.5, 0.05), -2.25, 0), at(k.rod('#77809a', 0.5, 0.05), 2.25, 0)), 0, 0, 0.35)
  const lines = Array.from({ length: 6 }, (_, i) => ({ line: k.put(k.box('#fff6df', 0.42, 0.02, 0.06, 0.01), 0, 0.03, 0.62), i }))
  const trees = Array.from({ length: 5 }, (_, i) => ({ tree: k.put(i % 2 ? k.pine('#79b98a', 1.35) : k.tree('#94cf8c', 1.25), 0, 0, -0.75 - (i % 3) * 0.2), i }))
  const truck = group(at(k.box('#ffffff', 1.55, 1.02, 0.86, 0.1), -0.42, 0.88), at(k.box('#f29b52', 1.56, 0.16, 0.87, 0.05), -0.42, 0.66), at(k.box('#4fa3e0', 0.82, 0.62, 0.84, 0.14), 0.8, 0.58), at(k.box('#4fa3e0', 0.56, 0.62, 0.8, 0.14), 0.68, 1.02), at(k.box('#35506e', 2.4, 0.12, 0.7, 0.04), 0.02, 0.31))
  truck.add(at(k.box('#d8f1ff', 0.34, 0.36, 0.83, 0.05, { rough: 0.15, glow: [0.1, 0.35] }), 0.72, 1.06), at(k.ball('#fff0b8', 0.08, 0.08, 0.05, { glow: [0.4, 2] }), 1.19, 0.5, 0.28), at(k.ball('#fff0b8', 0.08, 0.08, 0.05, { glow: [0.4, 2] }), 1.19, 0.5, -0.28))
  truck.add(at(k.heart('#e5484d', 0.17), -0.42, 1.02, 0.44))
  const wheels = [-0.85, 0.72].map(x => {
    const wheel = turn(at(group(k.rod('#33384a', 0.24, 0.94), k.rod('#dfe5ee', 0.12, 0.96), at(k.box('#aab4c8', 0.2, 0.98, 0.04, 0.01), 0, 0)), x, 0.24), HALF)
    truck.add(wheel)
    return wheel
  })
  k.put(truck, 0.45, 0.03, 0.2, -0.14, 0.86)
  const driver = k.chibi({ hair: '#4a3230', top: '#f29b52', hat: 'cap', hatColor: '#e5484d', scarf: '#ffcf4d' })
  driver.root.scale.setScalar(0.72)
  truck.add(at(driver.root, -0.42, 1.39, 0))
  sitting(driver)
  const parcels = [['#e8bd8c', -1.05], ['#7ad0e0', 0.12]].map(([color, x], i) => {
    const parcel = k.crate(color as string, 0.34)
    const seat = at(group(parcel), x as number, 1.4, 0)
    truck.add(seat)
    return { seat, i }
  })
  // A parcel thrown up from the page lands in the driver's lap, then goes on the pile.
  const lap = at(group(), -0.42, 1.62, 0.36)
  truck.add(lap)
  const piles = [-1.05, 0.12].map((x, i) => {
    const holder = at(group(k.crate('#e8bd8c', 0.34)), x, 1.67, 0)
    holder.visible = false
    truck.add(holder)
    return { holder, x, y: 1.67, i }
  })
  const bits = Array.from({ length: 10 }, (_, i) => {
    const bit = i % 2 ? k.star('#ffcf4d', 0.07) : k.heart('#ff8f8a', 0.06)
    bit.visible = false
    truck.add(bit)
    return { bit, a: (i / 10) * TAU, i }
  })
  let now = 0, reaching = -9, caught = -9, turnOf = 0, cheered = true
  k.goal = {
    spot: lap,
    size: 0.28,
    reach: () => { reaching = now },
    land: () => {
      caught = now
      reaching = -9
      cheered = false
      turnOf = (turnOf + 1) % piles.length
      piles[turnOf]!.holder.visible = true
    },
    rest: () => {
      reaching = -9
      cheered = true
      // Just before the end: the next step puts the parcel on the pile.
      if (now - caught < 1.9) caught = now - 1.89
    },
  }
  const puffs = Array.from({ length: 5 }, (_, i) => ({ puff: k.put(k.ball('#eef1f6', 0.12, 0.12, 0.12, { opacity: 0.7 }), -1.2, 0.25, 0.3), i }))
  const cloud = k.put(k.cloud('#ffffff', 0.85), -1.9, 2.05, -1.6)
  const speed = 1.5
  return t => {
    now = t
    for (const { line, i } of lines) {
      const x = 2.4 - loop(t, 4.8 / speed, i / 6) * 4.8
      line.position.x = x
      line.scale.x = clamp((2.4 - Math.abs(x)) * 3) + 0.001
    }
    for (const { tree, i } of trees) {
      const x = 3.1 - loop(t, 6.2 / (speed * 0.6), i / 5) * 6.2
      tree.position.x = x
      tree.scale.setScalar(ease((3.1 - Math.abs(x)) * 1.6) + 0.001)
    }
    truck.position.y = Math.abs(wave(t, 9)) * 0.022
    truck.rotation.z = wave(t, 4.5) * 0.012
    for (const wheel of wheels) wheel.rotation.y = -t * speed * 4
    for (const { seat, i } of parcels) seat.position.y = 1.4 + Math.max(0, wave(t, 9, i * 1.4)) * 0.05
    waving(driver, t)
    driver.armL.rotation.z = -0.4
    nod(driver, t)

    const since = t - caught, given = ease((since - 1.3) / 0.55)
    if (since < 1.9) {
      const dip = since > 0 ? Math.sin(since * 12) * Math.exp(-since * 4.5) * 0.15 : 0
      truck.position.y -= dip
      const { holder, x, y } = piles[turnOf]!
      holder.position.set(lap.position.x + (x - lap.position.x) * given, lap.position.y - 0.14 + (y - lap.position.y + 0.14) * given + Math.sin(given * Math.PI) * 0.4, lap.position.z * (1 - given))
      holder.scale.set(1 + dip, 1 - dip * 1.6, 1 + dip)
      if (since > 1.3 && !cheered) {
        cheered = true
        driver.poke()
      }
    }
    for (const { bit, a, i } of bits) {
      const p = since / 0.95
      bit.visible = p > 0 && p < 1
      if (!bit.visible) continue
      const far = (0.35 + (i % 3) * 0.14) * (1 - (1 - p) ** 3)
      bit.position.set(lap.position.x + Math.cos(a) * far * 1.5, lap.position.y + Math.sin(a) * far - p * p * 0.3, 0.55)
      bit.rotation.z = a + p * 3
      bit.scale.setScalar(Math.sin(p * Math.PI) + 0.001)
    }
    // Arms out while it comes and while it is held.
    const hold = Math.max(ease((t - reaching) / 0.25) * (t - reaching < 3 ? 1 : 0), since < 1.3 ? 1 : 0)
    for (const [arm, side] of [[driver.armL, 1], [driver.armR, -1]] as const) {
      arm.rotation.x = -1.35 * hold
      arm.rotation.z += (side * 0.32 - arm.rotation.z) * hold
    }
    for (const { puff, i } of puffs) {
      const p = loop(t, 1.6, i / 5)
      puff.position.set(-p * 1.1, p * 0.28, 0)
      puff.scale.setScalar(0.12 * (0.5 + p) * Math.sin(p * Math.PI) + 0.001)
    }
    cloud.position.x = 1.2 - loop(t, 22) * 2.4
  }
}

/** The team at the gate, and the key that opens it. */
const users: Scene = k => {
  k.air = { kind: 'petal', color: '#ffd0b0' }
  k.sky = [2.75, 1.95, -3]
  k.lamp = [-0.35, 1.8, 0.6]
  k.put(k.hill('#cddafb', 2.4, 0.9), 1.2, -0.04, -3)
  const arch = group(at(k.box('#8fa8f5', 0.34, 1.65, 0.4, 0.1), -0.78, 0.82), at(k.box('#8fa8f5', 0.34, 1.65, 0.4, 0.1), 0.78, 0.82), at(k.ring('#7a96f0', 0.78, 0.2, Math.PI), 0, 1.5))
  k.put(arch, -0.35, 0, -0.85, 0, 0.9)
  const doors = [-1, 1].map(s => {
    const door = at(group(at(k.box('#f0a07a', 0.6, 1.5, 0.08, 0.04), -s * 0.3, 0.76), at(k.ball('#ffcf4d', 0.05), -s * 0.52, 0.72, 0.07)), s * 0.61, 0)
    arch.add(door)
    return { door, s }
  })
  k.put(k.ball('#fff0c4', 0.55, 0.75, 0.05, { glow: [0.6, 1.4] }), -0.35, 0.85, -1.05)
  const key = group(k.ring('#ffcf4d', 0.17, 0.05, TAU, { glow: [0.15, 0.7] }), turn(at(k.pill('#ffcf4d', 0.045, 0.42, { glow: [0.15, 0.7] }), 0.42, 0), 0, 0, HALF), at(k.box('#ffcf4d', 0.07, 0.16, 0.08, 0.02, { glow: [0.15, 0.7] }), 0.55, -0.09), at(k.box('#ffcf4d', 0.07, 0.12, 0.08, 0.02, { glow: [0.15, 0.7] }), 0.42, -0.08))
  k.put(key, 1.55, 1.95, -0.3)
  const badge = (color: string) => at(group(k.box('#ffffff', 0.13, 0.16, 0.02, 0.02), at(k.ball(color, 0.035, 0.035, 0.012), 0, 0.02, 0.012)), 0, 0.46, 0.215)
  const team = [
    k.put(k.chibi({ hair: '#3b2a2a', top: '#6a8cf0', bottom: '#3f4a6b', tie: '#e5484d' }), -1.6, 0, 0.4, 0.25),
    k.put(k.chibi({ skin: '#f3c39c', hair: '#7a3f2b', style: 'bob', top: '#f0a07a', bottom: '#5b6a92' }), 0.7, 0, 0.5, -0.1),
    k.put(k.chibi({ hair: '#e0b060', style: 'tails', top: '#7fc4a0', bottom: '#6b5a7a', scarf: '#6a8cf0' }), 1.9, 0, 0.35, -0.3, 0.9),
  ]
  team.forEach((p, i) => p.root.add(badge(['#6a8cf0', '#f0a07a', '#7fc4a0'][i]!)))
  return t => {
    const open = ease((wave(t, 0.7) + 0.35) * 1.6)
    for (const { door, s } of doors) door.rotation.y = s * (0.15 + open * 1.25)
    key.rotation.set(0, wave(t, 1.1) * 0.6, wave(t, 0.9) * 0.2)
    key.position.y = wave(t, 1.6) * 0.07
    waving(team[0]!, t)
    team[1]!.armL.rotation.z = -0.9 - open * 0.8
    waving(team[2]!, t + 2.2)
    team.forEach((p, i) => nod(p, t, i * 1.7))
  }
}

/** The workshop: big gears and someone with a wrench. */
const settings: Scene = k => {
  k.air = { kind: 'spark', color: '#ffb99a' }
  k.sky = [2.75, 2.0, -3]
  k.lamp = [-0.2, 1.5, 1.2]
  const gears = ([['#9fb0c6', -1.55, 1.1, 0.88, 12, 1], ['#e8785a', -0.2, 1.62, 0.58, 8, -1.5], ['#ffcf4d', 0.82, 1.05, 0.62, 9, 1.33]] as const).map(([color, x, y, r, n, pace]) => ({ gear: k.put(k.gear(color, r, n, 0.2), x, y, -0.65), pace }))
  const mechanic = k.put(k.chibi({ hair: '#5b3a2e', style: 'spiky', top: '#e8785a', bottom: '#4b5f80', apron: '#4b5f80', eyewear: 'goggles', scarf: '#ffcf4d' }), -0.1, 0, 0.45, 0.1)
  const wrench = group(k.pill('#c9d3e2', 0.032, 0.3, { rough: 0.3, metal: 0.4 }), turn(at(k.ring('#c9d3e2', 0.08, 0.034, 4.4, { rough: 0.3, metal: 0.4 }), 0, 0.25), 0, 0, -0.62 + HALF * 1.6))
  mechanic.handR.add(turn(at(wrench, 0.02, -0.12, 0.05), 0, 0, Math.PI))
  // Three switches that slide by themselves.
  const board = group(at(k.box('#f3f6fb', 1.1, 0.95, 0.12, 0.1), 0, 0.72), at(k.rod('#7d8fa6', 0.06, 0.3), -0.35, 0.15), at(k.rod('#7d8fa6', 0.06, 0.3), 0.35, 0.15))
  const knobs = ['#e8785a', '#5fb7c9', '#7fc48a'].map((color, i) => {
    const knob = at(k.ball(color, 0.09, 0.09, 0.07, { glow: [0.1, 0.7] }), 0, 0.98 - i * 0.26, 0.09)
    board.add(at(k.box('#cfd8e6', 0.74, 0.07, 0.04, 0.03), 0, 0.98 - i * 0.26, 0.06), knob)
    return { knob, i }
  })
  k.put(board, 1.9, 0, 0.05, -0.32)
  k.put(group(at(k.box('#e5484d', 0.62, 0.28, 0.34, 0.06), 0, 0.14), at(k.box('#b83a3f', 0.64, 0.06, 0.36, 0.03), 0, 0.29), at(k.ring('#46506e', 0.12, 0.022, Math.PI), 0, 0.31)), 0.85, 0, 0.75, -0.2)
  const cat = k.put(k.critter('#8f9bb0', 'cat', '#ffffff'), -1.75, 0, 0.6, 0.35, 0.95)
  return t => {
    for (const { gear, pace } of gears) gear.rotation.z = t * 0.42 * pace
    mechanic.armR.rotation.set(-0.5, 0, 2.0 + wave(t, 3.2) * 0.32)
    mechanic.armL.rotation.set(-0.3, 0, -0.35)
    nod(mechanic, t)
    for (const { knob, i } of knobs) knob.position.x = Math.tanh(wave(t, 0.8, i * 2) * 3) * 0.29
    cat.armR.rotation.z = Math.max(0, wave(t, 1.4)) * 1.8
    cat.head.rotation.z = wave(t, 1.4) * 0.12
  }
}

export const scenes: Record<SceneName, Scene> = {
  login, tenants, dashboard, channels, messages, 'service-quality': serviceQuality, 'chat-memory': chatMemory,
  'agent-memory': agentMemory, 'ops-reports': opsReports, journal, jobs, 'activity-logs': activityLogs,
  'cost-logs': costLogs, notifications, mcp, 'ai-engines': aiEngines, 'ai-agents': aiAgents,
  'my-assistants': myAssistants, 'sales-missions': salesMissions, recommendations, knowledge, crm, dropship,
  users, settings,
}
