/**
 * Draws the open module's scene. The page has one stage, moved from title to
 * title, so changing pages does not set up the graphics card again.
 *
 * The canvas is see-through and the scene ends in fog of the page's own color:
 * there is no edge between the picture and the page.
 */
import {
  Box3, CircleGeometry, Color, DataTexture, DirectionalLight, Fog, HemisphereLight, InstancedMesh, LinearFilter, Mesh,
  MeshBasicMaterial, MeshStandardMaterial, NeutralToneMapping, Object3D, PCFShadowMap, PerspectiveCamera, PointLight,
  Raycaster, RGBAFormat, Scene, SphereGeometry, Sprite, SpriteMaterial, Vector2, Vector3, WebGLRenderer,
} from 'three'
import { clamp, damp, dice, ease, group, at, TAU, Toybox, type Actor } from './kit'
import { palettes, type SceneName } from './palettes'
import { scenes } from './scenes'

export interface Look {
  dark: boolean
  /** Color of the page around the scene. */
  page: string
  /** Hold still: the person asked their device for less motion. */
  still: boolean
  /** Look away and close the eyes: a password is being typed. */
  shy?: boolean
}

/** World units from the bottom to the top of the picture. */
const VIEW = 2.95
const FOV = 24
/** World units kept in view across a scene that stands alone. */
const ROOM = 6.4
const MOTES = 20
/** Beside a title nothing flies left of here: small dots behind Vietnamese words read as accents. */
const WORDS = -3.5

const UP = new Vector3(0, 1, 0)

/** A soft round spot: the halo of the sun, and the edge where the ground ends. */
function spot() {
  const size = 64, data = new Uint8Array(size * size * 4)
  for (let i = 0; i < size * size; i++) {
    const r = Math.hypot((i % size) - 31.5, Math.floor(i / size) - 31.5) / 31.5
    data.fill(Math.round(255 * ease(1 - r)), i * 4, i * 4 + 4)
  }
  const texture = new DataTexture(data, size, size, RGBAFormat)
  texture.magFilter = texture.minFilter = LinearFilter
  texture.needsUpdate = true
  return texture
}

/** One thing standing in the scene, and how it answers the pointer. */
interface Thing {
  holder: Object3D
  home: Vector3
  size: number
  turn: number
  /** Hills, floors, shelves and posts carry the others: they stay put. */
  fixed: boolean
  /** The little jump when the pointer arrives. */
  value: number
  speed: number
  /** 0 to 1 while the pointer is on it: a bit bigger, its side turned to the pointer. */
  held: number
  tilt: number
  /** The pointer pulls it a little, like a magnet; let go, it swings back. */
  pull: Vector2
  pace: Vector2
  /** When the pointer was last on it. */
  seen: number
}

interface Play {
  name: SceneName
  box: Toybox
  move: (t: number, dt: number) => void
  motes: InstancedMesh
  things: Thing[]
  ground: MeshStandardMaterial
}

export class Stage {
  private readonly renderer: WebGLRenderer
  private readonly scene = new Scene()
  private readonly camera = new PerspectiveCamera(FOV, 1, 0.1, 40)
  private readonly fog = new Fog('#ffffff', 8.5, 16)
  private readonly sky = new HemisphereLight()
  private readonly key = new DirectionalLight()
  private readonly back = new DirectionalLight()
  private readonly lamp = new PointLight('#ffb866', 0, 7, 1.6)
  private readonly softSpot = spot()
  private readonly halo = new Sprite(new SpriteMaterial({ alphaMap: this.softSpot, transparent: true, depthWrite: false, fog: false }))
  private readonly sun = new Mesh(new SphereGeometry(0.3, 32, 24), new MeshBasicMaterial({ color: '#ffd36b', fog: false }))
  private readonly moon = group()
  private readonly heaven = group(this.sun, this.moon)
  private readonly stars: InstancedMesh
  private readonly raycaster = new Raycaster()
  private readonly observer: ResizeObserver
  private readonly sight: IntersectionObserver

  private host: HTMLElement | null = null
  private play: Play | null = null
  private look: Look = { dark: false, page: '#f5f5f5', still: false }
  private night = 0
  private shy = 0
  private time = 0
  private age = 0
  private last = 0
  private frame = 0
  private onScreen = true
  /** The right edge of the picture, in the scene. */
  private right = 4
  /** Where things that fly begin, on the left. */
  private left = WORDS
  /** False while a scene is being prepared: drawing it then would freeze the page. */
  private ready = false
  private slow = 0
  /** How much was given up on a slow computer: 1 pixels, 2 shadows, 3 movement. */
  private saving = 0
  private pointer = { x: 0, y: 0, inside: false }
  /** The pointer moved since the last picture. */
  private moved = false
  /** What the pointer is on, and where from its middle. */
  private touched: Thing | null = null
  private readonly grip = new Vector2()
  private lastPick = -9
  /** When the pointer was last on each figure. */
  private seen = new Map<Actor, number>()
  private lastTouch = -9
  private stopListening = () => {}

  constructor() {
    this.renderer = new WebGLRenderer({ alpha: true, antialias: true, powerPreference: 'low-power', failIfMajorPerformanceCaveat: true })
    this.renderer.toneMapping = NeutralToneMapping
    this.renderer.shadowMap.enabled = true
    this.renderer.shadowMap.type = PCFShadowMap
    this.renderer.domElement.style.cssText = 'display:block;width:100%;height:100%'

    this.key.castShadow = true
    this.key.shadow.mapSize.set(1024, 1024)
    this.key.shadow.radius = 5
    this.key.shadow.bias = -0.0004
    this.key.shadow.normalBias = 0.03
    Object.assign(this.key.shadow.camera, { left: -4, right: 4, top: 3.6, bottom: -2.4, near: 1, far: 16 })
    this.back.position.set(2.5, 3, -5)

    const pale = new MeshBasicMaterial({ color: '#f3ecd4', fog: false }), crater = new MeshBasicMaterial({ color: '#dcd3b6', fog: false })
    this.moon.add(new Mesh(new SphereGeometry(0.26, 32, 24), pale))
    for (const [x, y, r] of [[-0.08, 0.07, 0.055], [0.08, -0.05, 0.075], [0.06, 0.12, 0.035]] as const) this.moon.add(at(new Mesh(new SphereGeometry(r, 14, 10), crater), x, y, 0.2))
    this.halo.scale.setScalar(2.4)
    this.heaven.add(this.halo)

    const roll = dice(41)
    this.stars = new InstancedMesh(new SphereGeometry(0.016, 6, 5), new MeshBasicMaterial({ color: '#fff3d0', fog: false }), 44)
    this.stars.userData.spots = Array.from({ length: 44 }, () => ({ x: roll(), y: roll(1.35, 3.5), size: roll(0.5, 1.5), pace: roll(0.8, 2.4), shift: roll(0, TAU) }))
    this.stars.frustumCulled = false
    this.scene.fog = this.fog
    this.scene.add(this.sky, this.key, this.back, this.lamp, this.heaven, this.stars)

    this.observer = new ResizeObserver(() => this.resize())
    this.sight = new IntersectionObserver(entries => {
      this.onScreen = entries[entries.length - 1]!.isIntersecting
      this.wake()
    })
    document.addEventListener('visibilitychange', () => this.wake())
    this.renderer.domElement.addEventListener('webglcontextrestored', () => this.wake())
  }

  /** Shows a scene in an element. `area` is where the pointer is followed. */
  async open(host: HTMLElement, area: HTMLElement, name: SceneName, look: Look) {
    this.close()
    this.host = host
    this.look = look
    this.night = look.dark ? 1 : 0
    this.set(name)
    this.age = look.still ? 9 : 0
    this.slow = 0
    // Each new page gets one step back: a busy moment is no reason to stay plain all day.
    this.saving = Math.max(0, this.saving - 1)
    this.key.castShadow = this.saving < 2
    this.listen(area)
    host.appendChild(this.renderer.domElement)
    this.observer.observe(host)
    this.sight.observe(area)
    this.onScreen = true
    this.resize()
    this.step(0)
    await this.renderer.compileAsync(this.scene, this.camera)
    if (this.host !== host) return false
    this.ready = true
    this.wake()
    return true
  }

  /** Leaves an element, unless another title has taken the stage since. */
  close(host = this.host) {
    if (!host || host !== this.host) return
    cancelAnimationFrame(this.frame)
    this.frame = 0
    this.ready = false
    this.stopListening()
    this.observer.disconnect()
    this.sight.disconnect()
    this.renderer.domElement.remove()
    this.host = null
    this.clear()
  }

  /** Where the scene in this element catches things now, in the window. Null when it cannot. */
  goal(host: HTMLElement) {
    const goal = this.play?.box.goal
    if (!goal || host !== this.host || !this.ready || this.still) return null
    const box = host.getBoundingClientRect()
    if (!box.width || !box.height) return null
    const stretch = goal.spot.getWorldScale(this.aside).y
    const { x, y } = goal.spot.getWorldPosition(this.spare).project(this.camera)
    return {
      x: box.left + ((x + 1) / 2) * box.width,
      y: box.top + ((1 - y) / 2) * box.height,
      size: (goal.size * stretch * box.height * this.camera.zoom) / VIEW,
    }
  }

  /** Tells the scene that something is on its way, or has arrived. */
  receive(host: HTMLElement, step: 'reach' | 'land') {
    if (host !== this.host || !this.ready || this.still) return
    this.play?.box.goal?.[step]()
    this.lastTouch = this.time + 2
    this.wake()
  }

  setLook(look: Look) {
    this.look = look
    if (this.still) this.night = look.dark ? 1 : 0
    this.wake()
  }

  private get still() { return this.look.still || this.saving > 2 }

  private clear() {
    if (!this.play) return
    // What was too much for a large picture says little about the small ones after it.
    if (this.play.box.alone) this.saving = 0
    this.scene.remove(this.play.box.root, this.play.motes)
    this.play.box.dispose()
    this.play.motes.geometry.dispose()
    this.play.motes.dispose()
    this.play = null
  }

  private set(name: SceneName) {
    this.clear()
    const box = new Toybox()
    const move = scenes[name](box)
    const ground = new Mesh(new CircleGeometry(4.3, 48), new MeshStandardMaterial())
    ground.material = box.paint(palettes[name][0], { rough: 0.95, opacity: 0.99 })
    ground.material.alphaMap = this.softSpot
    ground.material.depthWrite = false
    ground.rotation.x = -Math.PI / 2
    ground.scale.y = 0.54
    ground.receiveShadow = true
    ground.renderOrder = -1
    const room = new Vector3()
    const things = box.root.children.map(holder => {
      new Box3().setFromObject(holder).getSize(room)
      let solid = false
      holder.traverse(part => { solid ||= part.castShadow })
      return { holder, home: holder.position.clone(), size: holder.userData.size as number, turn: holder.rotation.y, fixed: !solid || holder.userData.fixed === true || room.y < 0.04 || (room.x > 1.55 && room.y < 0.65) || (room.x < 0.15 && room.y > 0.4), value: 0, speed: 0, held: 0, tilt: 0, pull: new Vector2(), pace: new Vector2(), seen: -9 }
    })
    box.root.add(ground)

    const { kind, color } = box.air
    const shape = new SphereGeometry(1, 10, 8)
    if (kind === 'petal') shape.scale(0.05, 0.012, 0.034)
    if (kind === 'paper') shape.scale(0.05, 0.006, 0.05)
    if (kind === 'spark') shape.scale(0.018, 0.018, 0.018)
    if (kind === 'bubble') shape.scale(0.045, 0.045, 0.045)
    const motes = new InstancedMesh(shape, box.paint(color, { glow: kind === 'spark' ? [0.5, 1.8] : [0.15, 0.6], opacity: kind === 'bubble' ? 0.45 : 0.9 }), MOTES)
    const roll = dice(name.length * 131 + 7)
    motes.userData.bits = Array.from({ length: MOTES }, () => ({ x: roll(), y: roll(), z: roll(-1.2, 1.3), pace: roll(0.7, 1.3), shift: roll(0, TAU) }))
    motes.frustumCulled = false
    this.scene.add(box.root, motes)
    this.play = { name, box, move, motes, things, ground: ground.material }
    this.touched = null
    this.seen.clear()
    this.moved = false
    this.lastTouch = this.lastPick = -9
    // The sun keeps clear of the tall things that a few scenes have on the right.
    this.heaven.position.set(...box.sky)
  }

  private listen(area: HTMLElement) {
    const follow = (event: PointerEvent) => {
      const box = this.host?.getBoundingClientRect()
      if (!box?.width || !box.height) return
      this.pointer.x = ((event.clientX - box.left) / box.width) * 2 - 1
      this.pointer.y = 1 - ((event.clientY - box.top) / box.height) * 2
      this.pointer.inside = this.moved = true
      if (!this.still) this.wake()
    }
    const leave = () => { this.pointer.inside = false }
    area.addEventListener('pointerenter', follow, { passive: true })
    area.addEventListener('pointermove', follow, { passive: true })
    area.addEventListener('pointerleave', leave, { passive: true })
    this.stopListening = () => {
      area.removeEventListener('pointerenter', follow)
      area.removeEventListener('pointermove', follow)
      area.removeEventListener('pointerleave', leave)
      this.pointer.inside = false
    }
  }

  private readonly aim = new Vector3()
  /** Where the pointer is in the scene, on an upright plane through its middle. */
  private pointed() {
    this.raycaster.setFromCamera(new Vector2(this.pointer.x, this.pointer.y), this.camera)
    const { origin, direction } = this.raycaster.ray
    return this.aim.copy(origin).addScaledVector(direction, (0.35 - origin.z) / direction.z)
  }

  /** Finds the thing under the pointer. Only that one answers: it gives a little jump, a person hops. */
  private touch({ box, things }: Play) {
    this.lastPick = this.time
    this.raycaster.setFromCamera(new Vector2(this.pointer.x, this.pointer.y), this.camera)
    const hit = this.raycaster.intersectObjects(things.map(thing => thing.holder))[0]
    let part: Object3D | null = hit?.object ?? null
    let person: Actor | null = null
    while (part && part.parent !== box.root) {
      person ??= box.actors.find(actor => actor.root === part) ?? null
      part = part.parent
    }
    const found = things.find(thing => thing.holder === part && !thing.fixed) ?? null
    // Something that comes by under a resting pointer is left alone; what has gone is let go.
    if (!this.moved && found !== this.touched) { this.touched = null; return }
    this.touched = found
    if (person) {
      // A hop takes the figure off the pointer for a moment: landing is not a second visit.
      if (this.time - (this.seen.get(person) ?? -9) > 1) person.poke()
      this.seen.set(person, this.time)
    }
    if (!hit || !found) return
    if (!person && this.time - found.seen > 0.5) found.speed += 1.6
    found.seen = this.lastTouch = this.time
    const middle = found.holder.children[0]!.getWorldPosition(this.spare)
    this.grip.set(clamp((hit.point.x - middle.x) * 2.4, -1, 1), person ? 0 : clamp((hit.point.y - middle.y) * 1.2))
  }

  private resize() {
    const { host } = this
    if (!host) return
    const w = host.clientWidth, h = host.clientHeight
    if (!w || !h) return
    this.renderer.setPixelRatio(Math.min(window.devicePixelRatio || 1, 2) * (this.saving ? 0.6 : 1))
    this.renderer.setSize(w, h, false)
    const alone = this.play?.box.alone
    // On a phone the scene steps back, to leave room for the title.
    this.camera.zoom = alone ? Math.min(0.86, (w * VIEW) / (h * ROOM)) : clamp(w / 470, 0.62, 1)
    const unit = (h / VIEW) * this.camera.zoom
    // The scene stands on the right; the words have the left.
    const middle = alone ? w / 2 : w - Math.min(3.35 * unit, w * 0.32)
    this.camera.aspect = w / h
    this.camera.setViewOffset(w, h, w / 2 - middle, 0, w, h)
    this.camera.updateProjectionMatrix()
    this.right = (w - middle) / unit
    this.left = alone ? -this.right : WORDS
    // A new size empties the canvas: fill it again before the browser paints.
    if (this.still) this.draw()
    else if (this.ready) this.renderer.render(this.scene, this.camera)
  }

  private wake() {
    if (!this.host || !this.ready || this.frame) return
    if (this.still) { this.draw(); return }
    if (!this.onScreen || document.hidden) return
    this.last = 0
    this.frame = requestAnimationFrame(this.run)
  }

  private skip = false
  private readonly run = (now: number) => {
    this.frame = 0
    if (!this.host || !this.onScreen || document.hidden) return
    if (this.still) { this.draw(); return }
    this.frame = requestAnimationFrame(this.run)
    const gap = this.last ? now - this.last : 16
    // Full pace while someone plays with it; half of it on a 60 Hz screen when left alone.
    const busy = this.pointer.inside || this.age < 6 || this.night !== (this.look.dark ? 1 : 0) || this.time - this.lastTouch < 1.5
    this.skip = !busy && !this.skip && gap < 20
    if (this.skip) return
    this.last = now
    this.pace(gap)
    this.step(Math.min(gap / 1000, 0.05))
    this.renderer.render(this.scene, this.camera)
  }

  /** A computer that cannot reach 24 pictures a second gets fewer pixels, then no shadows, then a still picture. */
  private pace(gap: number) {
    if (this.age < 1.5) return
    this.slow = damp(this.slow, gap > 42 ? 1 : 0, 0.8, Math.min(gap, 250) / 1000)
    if (this.slow < 0.8) return
    this.slow = 0
    this.saving++
    this.key.castShadow = this.saving < 2
    this.resize()
  }

  /** One finished picture, for a still scene. */
  private draw() {
    if (!this.ready || !this.play) return
    this.age = 9
    // Movement may have stopped halfway: end the hop and the change of light.
    this.night = this.look.dark ? 1 : 0
    this.shy = this.look.shy ? 1 : 0
    this.touched = null
    this.play.box.goal?.rest()
    for (const thing of this.play.things) {
      thing.value = thing.speed = thing.held = thing.tilt = 0
      thing.pull.set(0, 0)
      thing.pace.set(0, 0)
    }
    for (const actor of this.play.box.actors) {
      actor.neck.rotation.set(0, 0, 0)
      actor.tick(this.time, 1)
    }
    this.step(0)
    this.renderer.render(this.scene, this.camera)
  }

  private readonly dummy = new Object3D()
  private readonly spare = new Vector3()
  private readonly aside = new Vector3()

  private step(dt: number) {
    const { play, camera } = this
    if (!play) return
    const { box } = play
    this.time += dt
    this.age += dt
    const t = this.time
    const target = this.look.dark ? 1 : 0
    this.night = Math.abs(this.night - target) < 0.004 ? target : damp(this.night, target, 3.2, dt)
    this.shy = damp(this.shy, this.look.shy ? 1 : 0, 9, dt)
    this.light(this.night)
    box.setNight(this.night)

    // Camera: a light sway after the pointer, for depth.
    const near = this.pointer.inside && !this.still
    const px = near ? this.pointer.x : 0, py = near ? this.pointer.y : 0
    const distance = VIEW / 2 / Math.tan((FOV * Math.PI) / 360)
    camera.position.x = damp(camera.position.x, px * 0.42, 3, dt)
    camera.position.y = damp(camera.position.y || 2.35, 2.35 + py * 0.16, 3, dt)
    camera.position.z = distance
    camera.lookAt(0, 0.98, 0)
    camera.updateMatrixWorld()

    play.move(t, dt)
    if (!this.still && (this.moved || (this.touched && t - this.lastPick > 0.2))) this.touch(play)
    this.moved = false
    if (!near) this.touched = null
    this.answer(play, dt)
    const aim = near ? this.pointed() : null
    for (const actor of box.actors) {
      actor.shut = this.shy
      actor.tick(t, dt)
      const head = actor.root.getWorldPosition(this.spare)
      const facing = actor.root.rotation.y + (actor.root.parent?.rotation.y ?? 0)
      const yaw = this.look.shy ? -0.5 : aim ? clamp(Math.atan2(aim.x - head.x, 2.2) - facing, -0.8, 0.8) : 0
      const pitch = this.look.shy ? 0.16 : aim ? clamp(-Math.atan2(aim.y - head.y - actor.tall * 0.7, 2.4), -0.35, 0.3) : 0
      actor.neck.rotation.y = damp(actor.neck.rotation.y, yaw, 6, dt)
      actor.neck.rotation.x = damp(actor.neck.rotation.x, pitch, 6, dt)
    }
    this.drift(play, t)
    this.twinkle(t)
  }

  /** Moves each thing: growing in when the scene opens, and answering the pointer. */
  private answer({ things }: Play, dt: number) {
    for (const [i, thing] of things.entries()) {
      const on = thing === this.touched, { holder, home, pull, pace } = thing
      thing.held = damp(thing.held, on ? 1 : 0, on ? 10 : 6, dt)
      thing.tilt = damp(thing.tilt, on ? this.grip.x : 0, 7, dt)
      thing.speed += (-170 * thing.value - 11 * thing.speed) * dt
      thing.value += thing.speed * dt
      // Held it follows softly, let go it swings a few times.
      const slow = on ? 16 : 7
      pace.x += (((on ? this.grip.x * 0.15 : 0) - pull.x) * 130 - slow * pace.x) * dt
      pace.y += (((on ? this.grip.y * 0.09 : 0) - pull.y) * 130 - slow * pace.y) * dt
      pull.addScaledVector(pace, dt)
      // Opening: everything grows out of the ground, one after another.
      const grow = clamp((this.age - 0.1 - i * 0.07) / 0.6)
      const back = 1 + 2.4 * (grow - 1) ** 3 + 1.4 * (grow - 1) ** 2
      const s = Math.max(0.001, thing.size * back), big = s * (1 + thing.held * 0.11)
      holder.scale.set(big * (1 - thing.value * 0.5), big * (1 + thing.value), big * (1 - thing.value * 0.5))
      holder.rotation.y = thing.turn + thing.tilt * 0.3
      // It grows and turns around its own middle, also where the scene has moved it away from its place.
      const middle = holder.children[0]!.position
      const rest = this.spare.copy(middle).multiplyScalar(s).applyAxisAngle(UP, thing.turn)
      const now = this.aside.copy(middle).multiply(holder.scale).applyAxisAngle(UP, holder.rotation.y)
      holder.position.set(home.x + rest.x - now.x + pull.x, home.y + Math.max(0, pull.y), home.z + rest.z - now.z)
    }
  }

  private drift({ motes, box }: Play, t: number) {
    const { dummy } = this
    const { kind } = box.air
    const fall = kind === 'petal' || kind === 'paper'
    const bits = motes.userData.bits as { x: number; y: number; z: number; pace: number; shift: number }[]
    for (const [i, bit] of bits.entries()) {
      const run = (t * bit.pace * 0.045 + bit.y) % 1
      const x = this.left + (this.right + 0.4 - this.left) * bit.x + Math.sin(t * 0.5 * bit.pace + bit.shift) * 0.22
      const y = fall ? 2.7 - run * 2.75 : run * 2.7
      dummy.position.set(x, y, bit.z)
      dummy.rotation.set(t * bit.pace + bit.shift, t * 0.7 * bit.pace, bit.shift)
      dummy.scale.setScalar(Math.max(0.001, Math.sin(run * Math.PI) ** 0.6) * clamp(this.age / 1.5) * ease((x - this.left) / 0.8))
      dummy.updateMatrix()
      motes.setMatrixAt(i, dummy.matrix)
    }
    motes.instanceMatrix.needsUpdate = true
  }

  private twinkle(t: number) {
    const { dummy, stars } = this
    stars.visible = this.night > 0.02
    if (!stars.visible) return
    const spots = stars.userData.spots as { x: number; y: number; size: number; pace: number; shift: number }[]
    dummy.rotation.set(0, 0, 0)
    for (const [i, s] of spots.entries()) {
      dummy.position.set((this.left + (this.right - this.left) * s.x) * 1.35, s.y, -3.4)
      dummy.scale.setScalar(Math.max(0.001, s.size * this.night * (0.65 + 0.35 * Math.sin(t * s.pace + s.shift))))
      dummy.updateMatrix()
      stars.setMatrixAt(i, dummy.matrix)
    }
    stars.instanceMatrix.needsUpdate = true
  }

  private readonly a = new Color()
  private readonly b = new Color()
  private mix(day: string, night: string, n: number) { return this.a.set(day).lerp(this.b.set(night), n) }

  private light(n: number) {
    const { play } = this
    if (!play) return
    const { box, ground, name } = play
    const [first, second] = palettes[name]
    this.sky.color.copy(this.mix('#ffffff', '#8fa2ff', n))
    this.sky.groundColor.copy(this.mix('#ffe8d6', '#2a2550', n))
    this.sky.intensity = 2.05 - n * 1.0
    this.key.color.copy(this.mix('#fff1dc', '#a9bcff', n))
    this.key.intensity = 2.7 - n * 0.9
    this.key.position.set(-3 + n * 5, 6 - n * 2, 4.6 + n * 1.6)
    this.back.color.set(second)
    this.back.intensity = 0.7 + n * 1.5
    this.lamp.position.set(...box.lamp)
    this.lamp.intensity = n * 5
    box.rim.value.copy(this.mix('#ffffff', '#9fb0ff', n))
    box.rimPower.value = 0.22 + n * 0.12
    this.fog.color.set(this.look.page)
    ground.color.copy(this.mix('#ffffff', '#4b4a66', n)).lerp(this.b.set(first), 0.34)
    this.sun.scale.setScalar(Math.max(0.001, 1 - n))
    this.sun.position.y = -n * 0.7
    this.moon.scale.setScalar(Math.max(0.001, n))
    this.moon.position.y = (1 - n) * -0.7
    this.halo.material.color.copy(this.mix('#ffdf9a', '#7f8fe0', n))
    this.halo.material.opacity = 0.55 - n * 0.2
  }
}
