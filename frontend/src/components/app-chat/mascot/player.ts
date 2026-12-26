/**
 * Brings the chat's mascot to life. There is one player, moved between the
 * places a mascot can stand, so the graphics card is set up once and only one
 * mascot moves at a time. It draws nothing while it is out of sight, and rests
 * when nobody has touched the chat for a while.
 */
import {
  CircleGeometry, DataTexture, DirectionalLight, HemisphereLight, LinearFilter, Mesh, MeshBasicMaterial, NeutralToneMapping,
  PerspectiveCamera, Plane, RGBAFormat, Scene, Vector3, WebGLRenderer,
} from 'three'
import { glance, greet, pack, petted, sad, seconds, work } from './acts'
import { clamp, ease, Rig, type Act } from './rig'
import { mascotBody } from './zoo'

export type ActName = 'enter' | 'greet' | 'idle' | 'happy' | 'sad' | 'petted'
export interface Look { dark: boolean }

/** What the picture shows, in the mascot's own measure: it is about 1.7 high. */
const TALL = 2.62
const FOV = 22
/** Seconds without anything happening before it stands still. */
const REST_AFTER = 90
/** Seconds the graphics card is kept once no mascot is in sight. */
const KEEP = 60

function softSpot() {
  const size = 48, data = new Uint8Array(size * size * 4)
  for (let i = 0; i < size * size; i++) {
    const r = Math.hypot((i % size) - 23.5, Math.floor(i / size) - 23.5) / 23.5
    data.fill(Math.round(255 * ease(1 - r)), i * 4, i * 4 + 4)
  }
  const texture = new DataTexture(data, size, size, RGBAFormat)
  texture.magFilter = texture.minFilter = LinearFilter
  texture.needsUpdate = true
  return texture
}

/** The light, the ground and the camera. */
export class Studio {
  readonly renderer: WebGLRenderer
  readonly camera = new PerspectiveCamera(FOV, 1, 0.5, 20)
  readonly scene = new Scene()
  private readonly sky = new HemisphereLight()
  private readonly key = new DirectionalLight()
  private readonly back = new DirectionalLight()
  private readonly spot = softSpot()
  private readonly shadow = new Mesh(new CircleGeometry(0.62, 32), new MeshBasicMaterial({ color: '#1a1630', alphaMap: this.spot, transparent: true, depthWrite: false }))
  private rig: Rig | null = null
  private dark = false

  constructor() {
    this.renderer = new WebGLRenderer({ alpha: true, antialias: true, powerPreference: 'low-power', failIfMajorPerformanceCaveat: true })
    this.renderer.toneMapping = NeutralToneMapping
    // Nothing shows below the ground: that is how some of them come up out of it.
    this.renderer.clippingPlanes = [new Plane(new Vector3(0, 1, 0), 0)]
    this.renderer.domElement.style.cssText = 'display:block;width:100%;height:100%'
    this.key.position.set(-2.4, 4.2, 4.4)
    this.back.position.set(2.5, 3, -5)
    this.shadow.rotation.x = -Math.PI / 2
    const far = TALL / 2 / Math.tan((FOV / 2) * Math.PI / 180)
    this.camera.position.set(0, 1.12 + far * 0.1, far)
    this.camera.lookAt(0, 1.12, 0)
    this.scene.add(this.sky, this.key, this.back, this.shadow)
    this.light(false)
  }

  light(dark: boolean) {
    this.dark = dark
    this.sky.color.set(dark ? '#b9c6ff' : '#ffffff')
    this.sky.groundColor.set(dark ? '#5a5488' : '#cfcbe2')
    this.sky.intensity = dark ? 1.75 : 2.05
    this.key.color.set(dark ? '#e4e6ff' : '#fff3e2')
    this.key.intensity = dark ? 2.2 : 2.7
    this.back.color.set(dark ? '#9fb0ff' : '#ffe6cf')
    this.back.intensity = dark ? 1.1 : 0.7
    this.paintRim()
  }
  private paintRim() {
    if (!this.rig) return
    this.rig.box.rim.value.set(this.dark ? '#aebcff' : '#ffffff')
    this.rig.box.rimPower.value = this.dark ? 0.42 : 0.22
    this.rig.box.setNight(this.dark ? 1 : 0)
  }

  show(rig: Rig | null) {
    if (this.rig) { this.scene.remove(this.rig.box.root); this.rig.dispose() }
    this.rig = rig
    if (rig) this.scene.add(rig.box.root)
    this.paintRim()
  }

  size(w: number, h: number, ratio: number) {
    this.renderer.setPixelRatio(ratio)
    this.renderer.setSize(w, h, false)
    this.camera.aspect = w / h
    this.camera.updateProjectionMatrix()
  }

  draw() {
    const { rig, shadow } = this
    shadow.visible = !!rig && !rig.parts.pool
    if (rig) {
      const { x, y, z } = rig.root.position, high = clamp((y + (rig.floats ? 0.35 : 0)) / 1.6)
      shadow.position.set(x, 0.004, z)
      shadow.scale.setScalar(Math.max(0.001, rig.root.scale.x * rig.body.scale.x * (1 - high * 0.45)))
      ;(shadow.material as MeshBasicMaterial).opacity = (this.dark ? 0.5 : 0.24) * (1 - high * 0.65)
    }
    this.renderer.render(this.scene, this.camera)
  }

  dispose() {
    this.show(null)
    this.spot.dispose()
    this.shadow.geometry.dispose()
    ;(this.shadow.material as MeshBasicMaterial).dispose()
    this.renderer.dispose()
    this.renderer.forceContextLoss()
  }
}

export const makeRig = (name: string) => {
  const mascot = mascotBody(name)
  return mascot ? new Rig(mascot, pack) : null
}

/** An act of this mascot: its own, or one that all of them share. */
export function actOf(rig: Rig, name: ActName): { act: Act; seconds: number } {
  const { mascot } = rig, [enter, idle, happy] = mascot.time ?? [2.4, 2.4, 1.8]
  switch (name) {
    case 'enter': return { act: mascot.enter, seconds: enter }
    case 'idle': return { act: mascot.idle, seconds: idle }
    case 'happy': return { act: mascot.happy, seconds: happy }
    case 'greet': return { act: greet, seconds: seconds.greet }
    case 'sad': return { act: sad, seconds: seconds.sad }
    case 'petted': return { act: petted, seconds: seconds.petted }
  }
}

interface Host {
  element: HTMLElement
  name: string
  onShown: (shown: boolean) => void
  /** It has walked in. */
  onStanding: () => void
}

export class Player {
  private studio: Studio | null = null
  private host: Host | null = null
  private rig: Rig | null = null
  private name = ''
  private acts: { act: Act; seconds: number; at: number }[] = []
  private working = false
  /** 0 to 1 as it sits down to work. */
  private busy = 0
  private time = 0
  private last = 0
  private touched = 0
  private nextIdle = 0
  private frame = 0
  private ready = false
  private onScreen = true
  private slow = 0
  private saving = 0
  private leaving = 0
  private arriving = false
  private readonly sizes = new ResizeObserver(() => this.resize())
  private readonly sight = new IntersectionObserver(entries => { this.onScreen = entries[entries.length - 1]!.isIntersecting; this.wake() })

  constructor() {
    document.addEventListener('visibilitychange', () => this.wake())
  }

  /** Puts a mascot in an element. It starts with these acts, one after the other. False when this device cannot draw it. */
  async open(host: Host, look: Look, first: ActName[] = []): Promise<boolean> {
    this.leave()
    clearTimeout(this.leaving)
    // This device could not keep up before: the picture stands there from now on.
    if (this.saving > 1) { this.end(); host.onShown(false); return false }
    this.host = host
    try {
      const studio = this.studio ??= this.start()
      if (this.name !== host.name || !this.rig) {
        this.rig = makeRig(host.name)
        this.name = host.name
        studio.show(this.rig)
      }
      if (!this.rig) return false
      studio.light(look.dark)
      this.time = this.busy = this.slow = 0
      this.working = false
      this.acts = first.map(name => ({ ...actOf(this.rig!, name), at: 0 }))
      this.touched = 0
      this.arriving = true
      this.nextIdle = 5
      this.step(0)
      host.element.appendChild(studio.renderer.domElement)
      this.sizes.observe(host.element)
      this.sight.observe(host.element)
      this.onScreen = true
      this.resize()
      await studio.renderer.compileAsync(studio.scene, studio.camera)
      if (this.host !== host || this.studio !== studio) return false
      this.ready = true
      studio.draw()
      host.onShown(true)
      this.wake()
      return true
    } catch {
      if (this.host === host) this.close(host.element)
      return false
    }
  }

  /** Leaves an element, unless another one has the mascot by now. */
  close(element: HTMLElement) {
    if (this.host?.element !== element) return
    this.leave()
    this.leaving = window.setTimeout(() => this.end(), KEEP * 1000)
  }

  play(element: HTMLElement, name: ActName) {
    if (this.host?.element !== element || !this.rig) return
    // The act under way comes to its end first; what waited behind it no longer matters.
    this.acts = [...this.acts.slice(0, 1), { ...actOf(this.rig, name), at: 0 }]
    this.stir()
  }
  work(element: HTMLElement, on: boolean) {
    if (this.host?.element !== element || this.working === on) return
    this.working = on
    this.stir()
  }
  setLook(look: Look) {
    this.studio?.light(look.dark)
    if (this.ready && !this.frame) this.studio?.draw()
  }
  /** Something happened: it is awake again. */
  stir() {
    this.touched = this.time
    this.wake()
  }

  private start() {
    const studio = new Studio()
    studio.renderer.domElement.addEventListener('webglcontextlost', event => {
      event.preventDefault()
      const { host } = this
      if (this.studio !== studio) return
      // The browser took the graphics card away: back to the picture until the next time.
      this.leave()
      this.end()
      host?.onShown(false)
    })
    return studio
  }
  private leave() {
    cancelAnimationFrame(this.frame)
    this.frame = 0
    this.ready = false
    this.sizes.disconnect()
    this.sight.disconnect()
    this.studio?.renderer.domElement.remove()
    this.host = null
  }
  private end() {
    clearTimeout(this.leaving)
    const { studio } = this
    this.studio = this.rig = null
    this.name = ''
    studio?.dispose()
  }

  private resize() {
    const element = this.host?.element, { studio } = this
    if (!element || !studio || !element.clientWidth || !element.clientHeight) return
    studio.size(element.clientWidth, element.clientHeight, Math.min(window.devicePixelRatio || 1, this.saving ? 1 : 2))
    if (this.ready) studio.draw()
  }

  private wake() {
    if (!this.ready || this.frame || !this.onScreen || document.hidden || this.saving > 1) return
    this.last = 0
    this.frame = requestAnimationFrame(this.run)
  }

  private readonly run = (now: number) => {
    this.frame = 0
    if (!this.ready || !this.onScreen || document.hidden) return
    const gap = this.last ? now - this.last : 33
    // Thirty pictures a second are plenty for something this small.
    if (this.last && gap < 30) { this.frame = requestAnimationFrame(this.run); return }
    this.last = now
    this.pace(gap)
    const resting = this.step(Math.min(gap / 1000, 0.06))
    this.studio!.draw()
    if (!resting && this.saving < 2) this.frame = requestAnimationFrame(this.run)
  }

  /** A device that cannot keep up gets fewer pixels, then a mascot that stands still. */
  private pace(gap: number) {
    if (this.time < 0.8) return
    this.slow = clamp(this.slow + (gap > 70 ? 0.05 : -0.02))
    if (this.slow < 1) return
    this.slow = 0
    this.saving++
    if (this.saving > 1) { this.acts = []; this.busy = 0; this.working = false }
    this.resize()
  }

  /** Moves on by dt. True when there is nothing left to move. */
  private step(dt: number) {
    const rig = this.rig!
    this.time += dt
    this.busy = clamp(this.busy + (this.working && !this.acts.length ? dt : -dt) / 0.35)
    let now = this.acts[0]
    if (now && now.at >= now.seconds) { this.acts.shift(); now = this.acts[0]; this.nextIdle = this.time + 9 + (this.time % 1) * 8 }
    if (!now && !this.working && this.time > this.nextIdle && this.time - this.touched < REST_AFTER) {
      now = this.time % 3 < 2 ? { ...actOf(rig, 'idle'), at: 0 } : { act: glance, seconds: 2.2, at: 0 }
      this.acts = [now]
    }
    if (now) now.at += dt
    if (this.ready && this.arriving && !(now?.act === rig.mascot.enter && now.at < now.seconds * 0.75)) {
      this.arriving = false
      this.host?.onStanding()
    }
    rig.pose(this.time, dt, r => {
      if (this.busy > 0) work(r, this.time, ease(this.busy))
      if (now) now.act(r, clamp(now.at / now.seconds))
    })
    return !now && !this.working && this.busy === 0 && this.time - this.touched > REST_AFTER
  }
}

let player: Player | undefined
export const usePlayer = () => (player ??= new Player())
