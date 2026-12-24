/**
 * The toy box: soft clay-like shapes, chibi people, robots and animals that the
 * scenes in scenes.ts are built from. Everything is made of code, no model or
 * texture files.
 */
import {
  CapsuleGeometry, Color, CylinderGeometry, DoubleSide, ExtrudeGeometry, Group, LatheGeometry, Mesh,
  MeshStandardMaterial, Object3D, Path, Shape, SphereGeometry, TorusGeometry, Vector2, Vector4,
  type BufferGeometry, type ColorRepresentation,
} from 'three'
import { RoundedBoxGeometry } from 'three/examples/jsm/geometries/RoundedBoxGeometry.js'

export const TAU = Math.PI * 2
/** How many waves can run through a scene at once. */
export const WAVES = 4
export const clamp = (v: number, lo = 0, hi = 1) => Math.min(hi, Math.max(lo, v))
export const wave = (t: number, speed = 1, shift = 0) => Math.sin(t * speed + shift)
/** 0 to 1 and back, resting at both ends. */
export const ease = (v: number) => { const x = clamp(v); return x * x * (3 - 2 * x) }
/** A number that runs from 0 to 1 again and again. */
export const loop = (t: number, seconds: number, shift = 0) => (((t / seconds + shift) % 1) + 1) % 1
/** Moves toward a target at the same pace whatever the frame rate. */
export const damp = (from: number, to: number, speed: number, dt: number) => to + (from - to) * Math.exp(-speed * dt)

export function at<T extends Object3D>(object: T, x: number, y: number, z = 0): T {
  object.position.set(x, y, z)
  return object
}
export function turn<T extends Object3D>(object: T, x: number, y = 0, z = 0): T {
  object.rotation.set(x, y, z)
  return object
}
export function group(...children: Object3D[]) {
  const g = new Group()
  if (children.length) g.add(...children)
  return g
}

/** Random numbers that are the same on every visit. */
export function dice(seed: number) {
  let s = seed
  return (lo = 0, hi = 1) => {
    s = (s * 16807) % 2147483647
    return lo + (s / 2147483647) * (hi - lo)
  }
}

/** Someone in a scene. The scene moves arms, legs and head; tick() adds breathing, blinking and hops. */
export interface Actor {
  root: Group
  /** Turned toward the pointer by the stage. */
  neck: Group
  head: Group
  /** By side on screen: L is left when facing the viewer. x < 0 swings forward, z lifts sideways. */
  armL: Group
  armR: Group
  handL: Group
  handR: Group
  legL: Group
  legR: Group
  /** Height of the head, for finding who the pointer is over. */
  tall: number
  poke: () => void
  tick: (t: number, dt: number) => void
}

export interface ChibiLook {
  skin?: string
  hair: string
  style?: 'short' | 'bob' | 'bun' | 'tails' | 'pony' | 'spiky'
  top: string
  bottom?: string
  shoes?: string
  hat?: 'cap' | 'helmet' | 'beanie' | 'grad' | 'detective' | 'straw'
  hatColor?: string
  eyewear?: 'glasses' | 'goggles'
  headset?: string
  apron?: string
  scarf?: string
  tie?: string
  bag?: string
}

export type Ears = 'cat' | 'bear' | 'bunny' | 'owl' | 'bird'

export type Spot = [x: number, y: number, z: number]

interface Paint { glow?: [day: number, night: number]; rough?: number; metal?: number; opacity?: number }

export class Toybox {
  readonly root = new Group()
  readonly actors: Actor[] = []
  /** What drifts through the air of this scene, and in which color. */
  air: { kind: 'petal' | 'spark' | 'bubble' | 'paper'; color: string } = { kind: 'spark', color: '#ffd98a' }
  /** Where the sun stands by day and the moon by night. */
  sky: Spot = [2.3, 1.9, -3]
  /** A warm lamp that lights up at night. */
  lamp: Spot | null = null
  /** Shared by every material: the light on the edges, and the waves the pointer sends out. */
  readonly rim = { value: new Color('#ffffff') }
  readonly rimPower = { value: 0.3 }
  /** Per wave: where it began (camera space) and how far it has come. */
  readonly waves = { value: Array.from({ length: WAVES }, () => new Vector4(0, 0, 0, -1)) }
  readonly waveLight = { value: Array.from({ length: WAVES }, () => 0) }
  readonly waveColor = { value: new Color('#ffffff') }
  private readonly paints = new Map<string, MeshStandardMaterial>()
  private readonly lit: { material: MeshStandardMaterial; day: number; night: number }[] = []

  paint(color: ColorRepresentation, { glow, rough = 0.62, metal = 0, opacity = 1 }: Paint = {}) {
    const key = [new Color(color).getHexString(), glow, rough, metal, opacity].join('|')
    let material = this.paints.get(key)
    if (material) return material
    material = new MeshStandardMaterial({ color, roughness: rough, metalness: metal, transparent: opacity < 1, opacity })
    if (glow) {
      material.emissive.set(color)
      material.emissiveIntensity = glow[0]
      this.lit.push({ material, day: glow[0], night: glow[1] })
    }
    // A soft light along the edges, as on a vinyl toy. It keeps figures apart from the page at night.
    material.onBeforeCompile = shader => {
      shader.uniforms.rimColor = this.rim
      shader.uniforms.rimPower = this.rimPower
      shader.uniforms.waves = this.waves
      shader.uniforms.waveLight = this.waveLight
      shader.uniforms.waveColor = this.waveColor
      shader.fragmentShader = shader.fragmentShader
        .replace('void main() {', `uniform vec3 rimColor;
uniform float rimPower;
uniform vec4 waves[ ${WAVES} ];
uniform float waveLight[ ${WAVES} ];
uniform vec3 waveColor;
void main() {`)
        .replace('#include <opaque_fragment>', `outgoingLight += rimColor * rimPower * pow( 1.0 - saturate( dot( normal, normalize( vViewPosition ) ) ), 3.0 );
for ( int i = 0; i < ${WAVES}; i ++ ) {
  float gap = ( distance( - vViewPosition, waves[ i ].xyz ) - waves[ i ].w ) * 3.6;
  outgoingLight += waveColor * waveLight[ i ] * exp( - gap * gap );
}
#include <opaque_fragment>`)
    }
    material.customProgramCacheKey = () => 'cqa-toy'
    this.paints.set(key, material)
    return material
  }

  setNight(night: number) {
    for (const { material, day, night: dark } of this.lit) material.emissiveIntensity = day + (dark - day) * night
  }

  /** Puts something in the scene; it grows out of this point when the scene opens. */
  put<T extends Object3D | Actor>(object: T, x: number, y = 0, z = 0, ry = 0, size = 1): T {
    const holder = at(group(object instanceof Object3D ? object : object.root), x, y, z)
    holder.rotation.y = ry
    holder.userData.size = size
    this.root.add(holder)
    return object
  }

  // ---------- Shapes ----------
  mesh(geometry: BufferGeometry, color: ColorRepresentation, paint?: Paint) {
    const mesh = new Mesh(geometry, this.paint(color, paint))
    mesh.castShadow = !paint?.opacity
    mesh.receiveShadow = true
    return mesh
  }
  box(color: ColorRepresentation, w: number, h: number, d: number, r = 0.06, paint?: Paint) {
    return this.mesh(new RoundedBoxGeometry(w, h, d, 3, Math.min(r, w / 2, h / 2, d / 2)), color, paint)
  }
  ball(color: ColorRepresentation, rx: number, ry = rx, rz = rx, paint?: Paint) {
    const size = Math.max(rx, ry, rz), detail = size < 0.08 ? 12 : size < 0.2 ? 18 : 28
    const mesh = this.mesh(new SphereGeometry(1, detail, Math.round(detail * 0.7)), color, paint)
    mesh.scale.set(rx, ry, rz)
    return mesh
  }
  rod(color: ColorRepresentation, r: number, h: number, top = r, paint?: Paint) {
    return this.mesh(new CylinderGeometry(top, r, h, 24), color, paint)
  }
  pill(color: ColorRepresentation, r: number, h: number, paint?: Paint) {
    return this.mesh(new CapsuleGeometry(r, h, 6, 16), color, paint)
  }
  ring(color: ColorRepresentation, radius: number, r: number, arc = TAU, paint?: Paint) {
    return this.mesh(new TorusGeometry(radius, r, 10, 40, arc), color, paint)
  }
  /** A flat outline given a soft thickness. */
  cookie(color: ColorRepresentation, shape: Shape, depth: number, paint?: Paint) {
    const bevel = Math.min(0.03, depth / 2)
    const geometry = new ExtrudeGeometry(shape, { depth, bevelSize: bevel, bevelThickness: bevel, bevelSegments: 3, curveSegments: 14 })
    geometry.translate(0, 0, -depth / 2)
    return this.mesh(geometry, color, paint)
  }

  // ---------- Things ----------
  star(color: string, r: number, paint: Paint = { glow: [0.15, 0.7] }) {
    const shape = new Shape()
    for (let i = 0; i < 10; i++) {
      const a = (i / 10) * TAU + Math.PI / 2, len = i % 2 ? r * 0.55 : r
      if (i) shape.lineTo(Math.cos(a) * len, Math.sin(a) * len)
      else shape.moveTo(Math.cos(a) * len, Math.sin(a) * len)
    }
    shape.closePath()
    return this.cookie(color, shape, r * 0.35, paint)
  }
  heart(color: string, s: number, paint: Paint = { glow: [0.1, 0.5] }) {
    const shape = new Shape()
    shape.moveTo(0, -s)
    shape.bezierCurveTo(-s * 1.5, 0, -s * 0.9, s * 1.1, 0, s * 0.35)
    shape.bezierCurveTo(s * 0.9, s * 1.1, s * 1.5, 0, 0, -s)
    return this.cookie(color, shape, s * 0.5, paint)
  }
  gear(color: string, r: number, teeth = 9, depth = 0.16) {
    const shape = new Shape()
    for (let i = 0; i < teeth; i++) {
      for (const [k, len] of [[0, 0.8], [0.22, 0.82], [0.32, 1], [0.68, 1], [0.78, 0.82]] as const) {
        const a = ((i + k) / teeth) * TAU
        if (i || k) shape.lineTo(Math.cos(a) * r * len, Math.sin(a) * r * len)
        else shape.moveTo(r * len, 0)
      }
    }
    shape.closePath()
    shape.holes.push(new Path().absarc(0, 0, r * 0.32, 0, TAU, true))
    return this.cookie(color, shape, depth)
  }
  tree(leaf: string, h = 1.3, trunk = '#a9795a') {
    const g = group(at(this.rod(trunk, 0.07, h * 0.5, 0.05), 0, h * 0.25))
    g.add(at(this.ball(leaf, 0.34, 0.32, 0.32), 0, h * 0.62), at(this.ball(leaf, 0.24), 0.2, h * 0.5, 0.06), at(this.ball(leaf, 0.25), -0.2, h * 0.52), at(this.ball(leaf, 0.24), 0.02, h * 0.85))
    return g
  }
  pine(leaf: string, h = 1.4) {
    const g = group(at(this.rod('#9a6d50', 0.06, 0.3), 0, 0.15))
    for (let i = 0; i < 3; i++) g.add(at(this.rod(leaf, 0.36 - i * 0.09, h * 0.42, 0.03), 0, 0.42 + i * h * 0.23))
    return g
  }
  plant(leaf: string, pot = '#e8835f') {
    const g = group(at(this.rod(pot, 0.12, 0.2, 0.16), 0, 0.1))
    for (let i = 0; i < 6; i++) {
      const stem = group(at(this.ball(leaf, 0.055, 0.17, 0.03), 0, 0.17))
      stem.rotation.set(0.45 + (i % 2) * 0.25, (i / 6) * TAU, 0, 'YXZ')
      g.add(at(stem, 0, 0.19))
    }
    return g
  }
  cloud(color = '#ffffff', s = 1) {
    const g = group(this.ball(color, 0.3, 0.2, 0.2), at(this.ball(color, 0.2, 0.15, 0.17), 0.28, -0.03), at(this.ball(color, 0.21, 0.16, 0.17), -0.27, -0.03), at(this.ball(color, 0.19, 0.17, 0.17), 0.08, 0.12))
    g.scale.setScalar(s)
    return g
  }
  crate(color: string, s = 0.4, tape = '#fff3dc') {
    return at(group(this.box(color, s, s * 0.8, s, 0.04), this.box(tape, s * 0.2, s * 0.81, s * 1.01, 0.01)), 0, s * 0.4)
  }
  book(color: string, w = 0.5, h = 0.1, d = 0.36) {
    return at(group(this.box(color, w, h, d, 0.03), at(this.box('#fff7e8', w * 0.94, h * 0.62, d * 0.96, 0.01), 0.03, 0, 0.02)), 0, h / 2)
  }
  coin(r = 0.16) {
    const face = this.rod('#ffcf4d', r, r * 0.35, r, { rough: 0.32, metal: 0.25, glow: [0.08, 0.22] })
    return turn(group(face, this.rod('#f2ab2e', r * 0.68, r * 0.4, r * 0.68, { rough: 0.4, metal: 0.2 })), Math.PI / 2)
  }
  envelope(color = '#fffaf0', seal = '#ef6b6b', w = 0.42) {
    const h = w * 0.66
    const flap = new Shape()
    flap.moveTo(-w * 0.46, h * 0.44)
    flap.lineTo(w * 0.46, h * 0.44)
    flap.lineTo(0, -h * 0.08)
    flap.closePath()
    return group(this.box(color, w, h, 0.06, 0.03), at(this.cookie('#f0e2c8', flap, 0.012), 0, 0, 0.035), at(this.ball(seal, w * 0.085, w * 0.085, 0.03), 0, 0, 0.055))
  }
  bubble(color: string, w = 0.62, dot = '#ffffff') {
    const g = group(this.box(color, w, w * 0.62, 0.16, 0.14, { glow: [0.05, 0.3] }), turn(at(this.rod(color, 0.001, w * 0.26, w * 0.13, { glow: [0.05, 0.3] }), -w * 0.24, -w * 0.36), 0, 0, -0.45))
    for (let i = -1; i < 2; i++) g.add(at(this.ball(dot, w * 0.07), i * w * 0.23, 0, 0.09))
    return g
  }
  laptop(color = '#dfe5ee', screen = '#7fd4ff') {
    const lid = turn(at(group(at(this.box(color, 0.5, 0.33, 0.03, 0.02), 0, 0.165), at(this.box(screen, 0.44, 0.27, 0.01, 0.01, { glow: [0.35, 1] }), 0, 0.165, 0.016)), 0, 0.02, -0.15), -0.25)
    return group(at(this.box(color, 0.5, 0.035, 0.32, 0.015), 0, 0.018), lid)
  }
  lantern(post = '#5d6680', h = 1.25) {
    return group(
      at(this.rod(post, 0.035, h, 0.028), 0, h / 2), at(this.rod(post, 0.12, 0.06, 0.08), 0, 0.03),
      at(this.ball('#ffe3a3', 0.13, 0.15, 0.13, { glow: [0.25, 1.7] }), 0, h + 0.1), at(this.rod(post, 0.15, 0.07, 0.04), 0, h + 0.25),
    )
  }
  house(wall: string, roof: string, w = 0.9, h = 0.95, window = '#ffe09a') {
    const g = group(at(this.box(wall, w, h, 0.7, 0.05), 0, h / 2), at(this.box(roof, w + 0.12, 0.14, 0.84, 0.06), 0, h + 0.05))
    const lights: Paint = { glow: [0.12, 1.25] }
    for (const x of [-w * 0.26, w * 0.26]) {
      for (let y = h - 0.24; y > 0.5; y -= 0.34) g.add(at(this.box(window, w * 0.24, 0.2, 0.04, 0.03, lights), x, y, 0.35))
    }
    g.add(at(this.box(roof, w * 0.28, 0.36, 0.05, 0.04), -w * 0.2, 0.18, 0.35), at(this.box(window, w * 0.36, 0.22, 0.04, 0.03, lights), w * 0.2, 0.24, 0.35))
    return g
  }
  card(color: string, face = '#ffd9b8') {
    return group(this.box('#ffffff', 0.5, 0.34, 0.04, 0.05, { glow: [0, 0.12] }), at(this.box(color, 0.5, 0.08, 0.045, 0.03), 0, 0.13), at(this.ball(face, 0.06, 0.06, 0.02), -0.14, -0.02, 0.025), at(this.ball(color, 0.08, 0.04, 0.02), -0.14, -0.11, 0.022),
      at(this.box(color, 0.2, 0.035, 0.02, 0.01), 0.08, 0, 0.02), at(this.box('#cfd6e2', 0.16, 0.03, 0.02, 0.01), 0.06, -0.07, 0.02))
  }
  mug(color: string) {
    return group(at(this.rod(color, 0.07, 0.14, 0.08), 0, 0.07), at(this.ring(color, 0.045, 0.014), 0.09, 0.075), at(this.rod('#7a4d36', 0.066, 0.01), 0, 0.137))
  }
  hill(color: string, w: number, h: number) {
    const hill = this.mesh(new SphereGeometry(1, 40, 12, 0, TAU, 0, Math.PI / 2), color)
    hill.scale.set(w, h, w * 0.5)
    hill.castShadow = false
    return hill
  }

  // ---------- Living things ----------
  private actor(tall: number, limbs: { shoulder: [number, number]; hip: [number, number]; spread: number }, dress: (parts: Omit<Actor, 'poke' | 'tick' | 'tall' | 'root'> & { body: Group }) => Group[]): Actor {
    const root = group(), body = group(), neck = group(), head = group()
    const lifts: Group[] = []
    const limb = (x: number, y: number, rest: number) => {
      const outer = at(group(), x, y), lift = group(), rested = group()
      rested.rotation.z = rest
      lift.add(rested)
      outer.add(lift)
      body.add(outer)
      return { outer, lift, inner: rested }
    }
    const [sx, sy] = limbs.shoulder, [hx, hy] = limbs.hip
    const aL = limb(-sx, sy, -limbs.spread), aR = limb(sx, sy, limbs.spread)
    lifts.push(aL.lift, aR.lift)
    const lL = limb(-hx, hy, 0), lR = limb(hx, hy, 0)
    const handL = group(), handR = group()
    aL.inner.add(handL)
    aR.inner.add(handR)
    neck.add(head)
    body.add(neck)
    root.add(body)
    // Limb meshes go in the rested groups, so scenes can turn the outer ones freely.
    const eyes = dress({ neck, head, body, armL: aL.inner, armR: aR.inner, handL, handR, legL: lL.inner, legR: lR.inner })

    const beat = dice(Math.round(tall * 1000) + this.actors.length * 77 + 5)
    const phase = beat(0, TAU)
    let nextBlink = beat(1, 4), hop = 1
    const actor: Actor = {
      root, neck, head, armL: aL.outer, armR: aR.outer, handL, handR, legL: lL.outer, legR: lR.outer, tall,
      poke: () => { if (hop >= 1) hop = 0 },
      tick(t, dt) {
        hop = Math.min(1, hop + dt / 0.75)
        const air = hop < 1 ? Math.sin(Math.PI * clamp((hop - 0.14) / 0.68)) : 0
        const press = hop < 1 ? Math.max(0, 1 - Math.abs(hop - 0.07) / 0.09) + Math.max(0, 1 - Math.abs(hop - 0.88) / 0.1) : 0
        const breath = wave(t, 2.1, phase) * 0.012
        body.position.y = air * 0.34 * tall * 0.66
        body.scale.set(1 - breath * 0.6 + press * 0.09 - air * 0.03, 1 + breath - press * 0.14 + air * 0.05, 1 - breath * 0.6 + press * 0.09 - air * 0.03)
        lifts[0]!.rotation.z = -air * 1.9
        lifts[1]!.rotation.z = air * 1.9
        if (t > nextBlink + 0.16) nextBlink = t + beat(1.8, 5.2)
        const shut = Math.max(t > nextBlink ? Math.sin(((t - nextBlink) / 0.16) * Math.PI) : 0, air * 0.8)
        for (const eye of eyes) eye.scale.y = Math.max(0.12, 1 - shut * 0.9)
      },
    }
    this.actors.push(actor)
    return actor
  }

  private eye(color: string, w: number, h: number) {
    return group(this.ball(color, w, h, w * 0.6, { rough: 0.2 }), at(this.ball('#ffffff', w * 0.34, h * 0.28, w * 0.2, { glow: [0.6, 0.8] }), -w * 0.28, h * 0.36, w * 0.5), at(this.ball('#ffffff', w * 0.17, h * 0.13, w * 0.12, { glow: [0.6, 0.8] }), w * 0.3, -h * 0.35, w * 0.52))
  }

  chibi(look: ChibiLook): Actor {
    const skin = look.skin ?? '#ffdcc2', bottom = look.bottom ?? '#4a5876', shoes = look.shoes ?? '#fff4e6'
    const A = 0.45, B = 0.41, C = 0.42
    /** A point on the face, by angle from its middle. */
    const face = (o: Object3D, yaw: number, pitch: number, out = 1) => {
      at(o, Math.sin(yaw) * Math.cos(pitch) * A * out, Math.sin(pitch) * B * out, Math.cos(yaw) * Math.cos(pitch) * C * out)
      o.rotation.set(-pitch, yaw, 0, 'YXZ')
      return o
    }
    return this.actor(1.5, { shoulder: [0.155, 0.62], hip: [0.095, 0.3], spread: 0.42 }, ({ neck, head, body, armL, armR, handL, handR, legL, legR }) => {
      at(neck, 0, 0.7)
      const skull = at(group(), 0, 0.36)
      head.add(skull)
      skull.add(this.ball(skin, A, B, C))
      for (const s of [-1, 1]) skull.add(at(this.ball(skin, 0.06, 0.08, 0.05), s * A * 0.98, -0.04, -0.01))
      const eyes = [-1, 1].map(s => {
        const eye = this.eye('#3a2a2c', 0.054, 0.082)
        const socket = group(eye)
        skull.add(face(socket, s * 0.36, -0.1, 0.985))
        const cheek = this.ball('#ff9d94', 0.062, 0.036, 0.014, { opacity: 0.75 })
        skull.add(face(cheek, s * 0.62, -0.37, 0.985))
        const brow = this.pill(look.hair, 0.011, 0.06)
        const browed = group(turn(brow, 0, 0, Math.PI / 2 + s * 0.14))
        skull.add(face(browed, s * 0.36, 0.17, 1.0))
        return eye
      })
      skull.add(face(group(turn(this.ring('#b0524a', 0.036, 0.0095, Math.PI), 0, 0, Math.PI)), 0, -0.34, 0.99))

      // Hair: a cap leaning back, with a fringe along its front edge.
      const cap = this.mesh(new SphereGeometry(1, 32, 18, 0, TAU, 0, Math.PI * 0.57), look.hair)
      cap.material = this.paint(look.hair)
      cap.material.side = DoubleSide
      cap.scale.set(A * 1.08, B * 1.12, C * 1.09)
      cap.rotation.x = -0.46
      skull.add(cap)
      for (const [yaw, pitch, w, h] of [[-0.78, 0.26, 0.1, 0.13], [-0.4, 0.42, 0.13, 0.1], [0.02, 0.47, 0.14, 0.095], [0.42, 0.42, 0.13, 0.1], [0.8, 0.26, 0.1, 0.13]] as const) {
        skull.add(face(this.ball(look.hair, w, h, 0.05), yaw, pitch, 1.02))
      }
      const style = look.style ?? 'short'
      if (style === 'bob') skull.add(at(this.ball(look.hair, 0.47, 0.34, 0.34), 0, -0.16, -0.14))
      if (style === 'bun') skull.add(at(this.ball(look.hair, 0.17), 0, 0.5, -0.12))
      if (style === 'tails') for (const s of [-1, 1]) skull.add(turn(at(this.ball(look.hair, 0.12, 0.23, 0.12), s * 0.53, -0.08, -0.08), 0, 0, s * 0.35), at(this.ball(look.scarf ?? '#ef6b6b', 0.06), s * 0.46, 0.12, -0.08))
      if (style === 'pony') skull.add(turn(at(this.ball(look.hair, 0.13, 0.27, 0.13), 0.24, -0.02, -0.46), 0.5, 0, 0.35), at(this.ball(look.scarf ?? '#ef6b6b', 0.07), 0.12, 0.2, -0.4))
      if (style === 'spiky') for (const [x, z, a] of [[-0.18, 0.05, 0.5], [0, 0.1, 0.1], [0.18, 0.02, -0.45], [0.05, -0.14, -0.1]] as const) skull.add(turn(at(this.rod(look.hair, 0.11, 0.24, 0.01), x, 0.47, z), 0.1, 0, a))

      const hat = look.hatColor ?? '#e5484d'
      if (look.hat === 'cap') skull.add(at(this.mesh(new SphereGeometry(0.475, 28, 14, 0, TAU, 0, Math.PI * 0.42), hat), 0, 0.08, -0.03), turn(at(this.ball(hat, 0.28, 0.03, 0.22), 0, 0.23, 0.42), 0.16), at(this.ball('#ffffff', 0.04), 0, 0.55, -0.03))
      if (look.hat === 'helmet') skull.add(at(this.mesh(new SphereGeometry(0.49, 28, 14, 0, TAU, 0, Math.PI * 0.45), hat), 0, 0.08, -0.02), at(this.rod(hat, 0.56, 0.035, 0.54), 0, 0.14, 0), at(this.box('#ffffff', 0.12, 0.05, 0.66, 0.02), 0, 0.55, -0.02))
      if (look.hat === 'beanie') skull.add(at(this.mesh(new SphereGeometry(0.485, 28, 14, 0, TAU, 0, Math.PI * 0.45), hat), 0, 0.08, -0.04), turn(at(this.ring('#fff4e6', 0.45, 0.055), 0, 0.16, -0.03), Math.PI / 2), at(this.ball('#fff4e6', 0.1), 0, 0.6, -0.04))
      if (look.hat === 'grad') skull.add(at(this.rod(hat, 0.32, 0.16, 0.34), 0, 0.42, -0.04), turn(at(this.box(hat, 0.72, 0.04, 0.72, 0.02), 0, 0.51, -0.04), 0, 0.5), at(this.pill('#ffcf4d', 0.018, 0.2), 0.4, 0.4, 0.1), at(this.ball('#ffcf4d', 0.04), 0.4, 0.28, 0.1))
      if (look.hat === 'detective' || look.hat === 'straw') skull.add(at(this.rod(hat, 0.36, 0.26, 0.29), 0, 0.44, -0.05), at(this.rod(hat, 0.6, 0.035, 0.57), 0, 0.31, -0.03), at(this.rod(look.hat === 'straw' ? '#e5484d' : '#5a4436', 0.372, 0.07, 0.355), 0, 0.36, -0.05))
      if (look.eyewear) for (const s of [-1, 1]) skull.add(face(group(this.ring(look.eyewear === 'goggles' ? '#ffb347' : '#4b3b44', 0.098, look.eyewear === 'goggles' ? 0.024 : 0.012)), s * 0.36, look.eyewear === 'goggles' ? 0.5 : -0.1, look.eyewear === 'goggles' ? 1.14 : 1.05))
      if (look.headset) {
        skull.add(at(this.ring(look.headset, 0.5, 0.028, Math.PI), 0, 0.02, 0))
        for (const s of [-1, 1]) skull.add(turn(at(this.rod(look.headset, 0.12, 0.09, 0.1), s * 0.5, -0.03, 0), 0, 0, Math.PI / 2))
        skull.add(turn(at(this.pill(look.headset, 0.014, 0.24), -0.42, -0.18, 0.24), 0.9, 0, -0.5), at(this.ball('#ffffff', 0.036), -0.3, -0.24, 0.36))
      }

      // Body: a soft bell.
      const bell = [[0, 0], [0.19, 0], [0.225, 0.04], [0.22, 0.13], [0.185, 0.28], [0.13, 0.39], [0.06, 0.43], [0, 0.44]].map(([x, y]) => new Vector2(x, y))
      body.add(at(this.mesh(new LatheGeometry(bell, 28), look.top), 0, 0.27), at(this.ball(bottom, 0.2, 0.1, 0.19), 0, 0.29))
      if (look.apron) body.add(at(this.ball(look.apron, 0.17, 0.2, 0.1), 0, 0.43, 0.14))
      if (look.scarf) body.add(turn(at(this.ring(look.scarf, 0.15, 0.052), 0, 0.68, 0.01), Math.PI / 2), turn(at(this.pill(look.scarf, 0.045, 0.14), 0.09, 0.56, 0.18), -0.2, 0, 0.12))
      if (look.tie) body.add(at(this.ball('#ffffff', 0.1, 0.1, 0.05), 0, 0.6, 0.12), at(this.ball(look.tie, 0.032, 0.11, 0.025), 0, 0.53, 0.19))
      if (look.bag) body.add(at(this.box(look.bag, 0.34, 0.36, 0.18, 0.08), 0, 0.5, -0.24))
      for (const [arm, hand] of [[armL, handL], [armR, handR]] as const) {
        arm.add(at(this.pill(look.top, 0.062, 0.17), 0, -0.11), at(this.ball(skin, 0.068), 0, -0.26))
        at(hand, 0, -0.29)
      }
      for (const leg of [legL, legR]) leg.add(at(this.pill(bottom, 0.075, 0.12), 0, -0.12), at(this.ball(shoes, 0.092, 0.065, 0.125), 0, -0.235, 0.03))
      return eyes
    })
  }

  robot(color: string, trim = '#ffffff', glow = '#6ff0ff'): Actor {
    return this.actor(1.25, { shoulder: [0.27, 0.54], hip: [0.11, 0.24], spread: 0.3 }, ({ neck, head, body, armL, armR, handL, handR, legL, legR }) => {
      at(neck, 0, 0.64)
      head.add(at(this.box(trim, 0.78, 0.56, 0.54, 0.22), 0, 0.3), at(this.box('#262f45', 0.62, 0.38, 0.1, 0.05, { rough: 0.25 }), 0, 0.29, 0.245))
      const eyes = [-1, 1].map(s => {
        const eye = at(group(this.pill(glow, 0.04, 0.05, { glow: [1, 1.6] })), s * 0.14, 0.31, 0.3)
        head.add(eye, at(this.ball('#ff8fa3', 0.04, 0.02, 0.01, { glow: [0.4, 0.8] }), s * 0.23, 0.2, 0.295), turn(at(this.rod(color, 0.1, 0.09, 0.08), s * 0.41, 0.29, 0), 0, 0, -s * Math.PI / 2))
        return eye
      })
      head.add(turn(at(this.ring(glow, 0.04, 0.01, Math.PI, { glow: [1, 1.6] }), 0, 0.22, 0.298), 0, 0, Math.PI), at(this.rod(color, 0.018, 0.16), 0, 0.64), at(this.ball(glow, 0.06, 0.06, 0.06, { glow: [0.7, 2] }), 0, 0.74))
      body.add(at(this.box(color, 0.46, 0.42, 0.38, 0.16), 0, 0.42), at(this.ball(glow, 0.06, 0.06, 0.03, { glow: [0.6, 1.5] }), 0, 0.45, 0.185))
      for (const [arm, hand] of [[armL, handL], [armR, handR]] as const) {
        arm.add(at(this.pill(trim, 0.05, 0.16), 0, -0.1), at(this.ball(color, 0.08), 0, -0.25))
        at(hand, 0, -0.3)
      }
      for (const leg of [legL, legR]) leg.add(at(this.pill(trim, 0.06, 0.08), 0, -0.08), at(this.ball(color, 0.11, 0.07, 0.14), 0, -0.18, 0.03))
      return eyes
    })
  }

  critter(color: string, ears: Ears, belly = '#fff4e2'): Actor {
    return this.actor(0.95, { shoulder: [0.17, 0.4], hip: [0.1, 0.12], spread: 0.5 }, ({ neck, head, body, armL, armR, legL, legR }) => {
      at(neck, 0, 0.42)
      const wing = ears === 'owl' || ears === 'bird'
      head.add(at(this.ball(color, 0.33, 0.29, 0.29), 0, 0.22))
      const eyes = [-1, 1].map(s => {
        if (ears === 'owl') head.add(turn(at(this.ball(belly, 0.13, 0.13, 0.05), s * 0.12, 0.24, 0.245), 0, s * 0.35))
        const eye = this.eye('#33272c', 0.042, 0.058)
        head.add(turn(at(group(eye), s * 0.135, 0.24, ears === 'owl' ? 0.285 : 0.262), 0, s * 0.4))
        if (ears === 'cat') head.add(turn(at(this.rod(color, 0.1, 0.2, 0.012), s * 0.2, 0.5, 0), 0, 0, -s * 0.28), turn(at(this.rod('#ffb3ab', 0.055, 0.12, 0.008), s * 0.195, 0.48, 0.045), 0, 0, -s * 0.28))
        if (ears === 'bear') head.add(at(this.ball(color, 0.1, 0.1, 0.06), s * 0.23, 0.45, 0), at(this.ball(belly, 0.055, 0.055, 0.03), s * 0.23, 0.45, 0.045))
        if (ears === 'bunny') head.add(turn(at(this.ball(color, 0.075, 0.24, 0.05), s * 0.13, 0.64, -0.02), 0, 0, -s * 0.18), turn(at(this.ball('#ffb9b2', 0.04, 0.17, 0.02), s * 0.13, 0.64, 0.025), 0, 0, -s * 0.18))
        if (ears === 'owl') head.add(turn(at(this.rod(color, 0.07, 0.16, 0.01), s * 0.2, 0.48, 0.02), 0, 0, -s * 0.5))
        head.add(at(this.ball('#ff9d94', 0.042, 0.024, 0.012, { opacity: 0.7 }), s * 0.22, 0.15, 0.225))
        return eye
      })
      if (wing) head.add(turn(at(this.rod('#ffa53d', 0.055, 0.1, 0.008), 0, 0.17, 0.32), Math.PI / 2 + 0.2))
      else head.add(at(this.ball(belly, 0.095, 0.065, 0.05), 0, 0.14, 0.255), at(this.ball('#5a3b3b', 0.028, 0.02, 0.018), 0, 0.17, 0.3))
      if (ears === 'bird') head.add(turn(at(this.ball(color, 0.03, 0.1, 0.03), 0, 0.54, -0.02), -0.4))
      body.add(at(this.ball(color, 0.22, 0.25, 0.2), 0, 0.27), at(this.ball(belly, 0.15, 0.18, 0.08), 0, 0.26, 0.14))
      if (ears === 'cat') body.add(turn(at(this.pill(color, 0.04, 0.3), 0.22, 0.32, -0.2), -0.4, 0, -0.7))
      for (const arm of [armL, armR]) arm.add(at(this.ball(color, wing ? 0.05 : 0.055, wing ? 0.15 : 0.1, wing ? 0.1 : 0.055), 0, -0.08))
      for (const leg of [legL, legR]) leg.add(at(this.ball(wing ? '#ffa53d' : color, 0.075, 0.05, 0.1), 0, -0.07, 0.05))
      return eyes
    })
  }

  dispose() {
    this.root.traverse(o => { if (o instanceof Mesh) o.geometry.dispose() })
    for (const material of this.paints.values()) material.dispose()
  }
}
