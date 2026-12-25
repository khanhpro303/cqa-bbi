/** Every mascot of utils/avatar.ts, by its name. */
import type { Mascot } from '../rig'
import * as beings from './beings'
import * as birds from './birds'
import * as quads from './quads'
import * as sea from './sea'
import * as upright from './upright'

const all: Record<string, Mascot> = { ...quads, ...upright, ...birds, ...sea, ...beings }
const camel = (name: string) => name.replace(/-(\w)/g, (_, c: string) => c.toUpperCase())

/** Undefined for a name without a 3D body. */
export const mascotBody = (name: string): Mascot | undefined => all[camel(name)]
