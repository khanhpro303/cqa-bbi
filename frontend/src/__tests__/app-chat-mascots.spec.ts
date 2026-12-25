import { describe, expect, it } from 'vitest'
import { Mesh, Object3D, Vector3 } from 'three'
import { mascots } from '../utils/avatar'
import { work } from '../components/app-chat/mascot/acts'
import { actOf, makeRig, type ActName } from '../components/app-chat/mascot/player'
import type { Rig } from '../components/app-chat/mascot/rig'

const acts: ActName[] = ['enter', 'idle', 'happy', 'greet', 'sad', 'petted']

/** Where every part in sight is, to compare two moments. */
function places(rig: Rig) {
  const all = new Map<Object3D, number[]>()
  rig.box.root.updateMatrixWorld(true)
  rig.box.root.traverse(o => { if (o instanceof Mesh && seen(o)) all.set(o, [...o.matrixWorld.elements]) })
  return all
}
const seen = (o: Object3D | null): boolean => !o || (o.visible && seen(o.parent))
const finite = (all: Map<Object3D, number[]>) => [...all.values()].every(m => m.every(Number.isFinite))
/** The largest step between two moments. What is only there in one of them must be too small to see. */
function step(now: Map<Object3D, number[]>, rest: Map<Object3D, number[]>) {
  let most = 0
  for (const [o, m] of now) {
    const was = rest.get(o)
    most = Math.max(most, ...(was ? m.map((v, i) => Math.abs(v - was[i]!)) : m.slice(0, 11).map(v => Math.abs(v))))
  }
  for (const o of rest.keys()) if (!now.has(o)) most = Infinity
  return most
}

describe('3D mascots of the in-app chat', () => {
  it('has a picture for each of the forty', () => { expect(mascots.length).toBe(40) })

  it('gives every mascot moves of its own', () => {
    const rigs = mascots.map(({ name }) => makeRig(name)!)
    for (const act of ['enter', 'idle', 'happy'] as const) expect(new Set(rigs.map(rig => rig.mascot[act])).size).toBe(mascots.length)
    rigs.forEach(rig => rig.dispose())
  })

  describe.each(mascots.map(({ name }) => name))('%s', name => {
    it('moves in one piece, stays in the picture and comes back to rest', () => {
      const rig = makeRig(name)!
      expect(rig, 'a mascot without a 3D body').toBeTruthy()
      rig.pose(1)
      const rest = places(rig)
      expect(finite(rest)).toBe(true)
      for (const act of acts) {
        const { act: play, seconds } = actOf(rig, act)
        expect(seconds).toBeGreaterThan(1)
        expect(seconds).toBeLessThan(3.6)
        for (let p = 0; p <= 1.0001; p += 0.05) {
          rig.pose(1, 0, play, p)
          expect(finite(places(rig)), `${act} at ${p.toFixed(2)}`).toBe(true)
        }
        rig.pose(1, 0, play, 1)
        expect(step(places(rig), rest), `${act} ends at rest`).toBeLessThan(0.06)
        if (act === 'enter') continue
        rig.pose(1, 0, play, 0)
        expect(step(places(rig), rest), `${act} starts at rest`).toBeLessThan(0.06)
        // The middle of its body stays where the camera looks.
        for (let p = 0; p <= 1; p += 0.1) {
          rig.pose(1, 0, play, p)
          rig.box.root.updateMatrixWorld(true)
          const { x, y } = rig.body.getWorldPosition(new Vector3())
          expect(Math.abs(x)).toBeLessThan(1.1)
          expect(y).toBeLessThan(2)
        }
      }
      rig.pose(1, 0, r => work(r, 2, 1))
      expect(finite(places(rig))).toBe(true)

      let left = 0
      rig.box.root.traverse(o => { if (o instanceof Mesh) { left++; o.geometry.addEventListener('dispose', () => { left-- }) } })
      rig.dispose()
      expect(left).toBeLessThanOrEqual(0)
    })
  })
})
