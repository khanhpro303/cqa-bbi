// The people of a workspace as a tree: who reports to whom, or who is in which
// department. Pure functions: what the settings mean, and where each card goes.
import { AVATAR_TONES } from '../../../utils/avatar'

export interface StaffSettings {
  user_id: string
  job_title: string
  department: string
  manager_user_id: string
  assignee_user_ids: string[]
}
export interface OrgPerson extends StaffSettings {
  name: string
  email: string
  role: string
  avatar: string
}
export interface OrgNode {
  id: string
  kind: 'company' | 'department' | 'person' | 'add'
  children: OrgNode[]
  label?: string
  /** Not a report: someone this person was allowed to assign work to. */
  extra?: boolean
  /** Everything below is one indented list, however long. */
  list?: boolean
}
/** `loose` are the people who have no place in the tree yet. */
export interface OrgForest { roots: OrgNode[]; loose: string[] }

export const COMPANY = 'company'
export const departmentId = (name: string) => `department:${name}`

type Named = { user_id: string; name?: string; email?: string; role?: string; avatar?: string }
export function joinPeople(users: Named[], staff: StaffSettings[]): OrgPerson[] {
  const saved = new Map(staff.map(row => [row.user_id, row]))
  return users.map(user => {
    const row = saved.get(user.user_id)
    return {
      user_id: user.user_id, name: user.name || user.email || '', email: user.email || '', role: user.role || '', avatar: user.avatar || '',
      job_title: row?.job_title || '', department: row?.department || '', manager_user_id: row?.manager_user_id || '', assignee_user_ids: row?.assignee_user_ids || [],
    }
  })
}

/** Whom a person may assign work to. Mirrors managedAssignableUsers in backend/casework. */
export function assignable(person: OrgPerson, people: OrgPerson[]) {
  const reports = people.filter(other => other.manager_user_id === person.user_id).map(other => other.user_id)
  return {
    everyone: person.role === 'owner' || person.role === 'admin',
    reports,
    extra: person.assignee_user_ids.filter(id => !reports.includes(id) && people.some(other => other.user_id === id)),
  }
}

/** A person and everyone below: none of them can become this person's manager. */
export function teamOf(id: string, people: OrgPerson[]): Set<string> {
  const team = new Set([id])
  for (const member of team) for (const other of people) if (other.manager_user_id === member) team.add(other.user_id)
  return team
}

export function departmentNames(people: OrgPerson[], listed: string[]): string[] {
  const used = [...new Set(people.map(person => person.department).filter(Boolean))].sort((a, b) => a.localeCompare(b, 'vi'))
  return [...new Set([...listed, ...used])]
}
/** The color of a department: by its place in the list, so neighbors differ. */
export function departmentTone(name: string, names: string[]): string {
  const at = names.indexOf(name)
  return at < 0 ? '' : AVATAR_TONES[at % AVATAR_TONES.length]!
}

/** Trees of `people` by manager, looking only at managers who are among them. */
function trees(people: OrgPerson[]): OrgNode[] {
  const ids = new Set(people.map(person => person.user_id))
  const below = new Map<string, OrgPerson[]>()
  for (const person of people) {
    const manager = ids.has(person.manager_user_id) ? person.manager_user_id : ''
    below.set(manager, [...below.get(manager) || [], person])
  }
  const placed = new Set<string>()
  const grow = (manager: string): OrgNode[] => (below.get(manager) || [])
    .map(person => { placed.add(person.user_id); return { id: person.user_id, kind: 'person' as const, children: grow(person.user_id), name: person.name } })
    .sort((a, b) => Number(!a.children.length) - Number(!b.children.length) || a.name.localeCompare(b.name, 'vi'))
  const roots = grow('')
  // The server refuses circles of managers; if one is there, nobody in it disappears.
  return [...roots, ...people.filter(person => !placed.has(person.user_id)).map(person => ({ id: person.user_id, kind: 'person' as const, children: [] }))]
}

export function reportForest(people: OrgPerson[]): OrgForest {
  const all = trees(people)
  return { roots: all.filter(node => node.children.length), loose: all.filter(node => !node.children.length).map(node => node.id) }
}

export function departmentForest(people: OrgPerson[], names: string[], company: string): OrgForest {
  const children = names.map(name => ({
    id: departmentId(name), kind: 'department' as const, label: name, list: true,
    children: trees(people.filter(person => person.department === name)),
  }))
  return {
    roots: children.length ? [{ id: COMPANY, kind: 'company', label: company, children }] : [],
    loose: trees(people.filter(person => !person.department)).flatMap(function flat(node): string[] { return [node.id, ...node.children.flatMap(flat)] }),
  }
}

/** One person: their managers above, whoever they may assign work to below. */
export function personForest(id: string, people: OrgPerson[], labels: { manager: string; assignee: string }): OrgForest {
  const byId = new Map(people.map(person => [person.user_id, person]))
  const person = byId.get(id)
  if (!person) return { roots: [], loose: [] }
  const { reports, extra } = assignable(person, people)
  const leaf = (child: string, more: Partial<OrgNode> = {}): OrgNode => ({ id: child, kind: 'person', children: [], ...more })
  const above: string[] = []
  const seen = new Set([id, ...reports])
  for (let manager = byId.get(person.manager_user_id); manager && !seen.has(manager.user_id); manager = byId.get(manager.manager_user_id)) {
    seen.add(manager.user_id)
    above.push(manager.user_id)
  }
  // One card per person: a manager who also takes work stays above.
  let top = leaf(id, { children: [
    ...reports.map(child => leaf(child)),
    ...extra.filter(child => !above.includes(child)).map(child => leaf(child, { extra: true })),
    { id: 'add:assignee', kind: 'add', label: labels.assignee, children: [], extra: true },
  ] })
  for (const manager of above) top = leaf(manager, { children: [top] })
  if (!person.manager_user_id) top = { id: 'add:manager', kind: 'add', label: labels.manager, children: [top], extra: true }
  return { roots: [top], loose: [] }
}

export function walk(nodes: OrgNode[], visit: (node: OrgNode, parent?: OrgNode) => void, parent?: OrgNode) {
  for (const node of nodes) { visit(node, parent); walk(node.children, visit, node) }
}

// ---------- Places ----------

export interface Point { x: number; y: number }
export interface Spot extends Point { w: number; h: number; from?: string }
/** `down` to the top of a card, `side` to the left of a card in a column. */
export interface OrgLink { from: string; to: string; shape: 'down' | 'side' | 'list'; extra: boolean }
export interface OrgLayout { spots: Map<string, Spot>; links: OrgLink[]; width: number; height: number; treeWidth: number; looseTop: number; looseLeft: number }

export const CARD_W = 216
export const CARD_H = 60
const HEAD_H = 46
const GAP_X = 24, GAP_Y = 52, GAP_LIST = 12, INDENT = 28
/** From here a line leaves a card downward, along the list below it. */
export const LIST_RAIL = 16
const COLUMN = 6
const LOOSE_HEAD = 44

interface Block { w: number; h: number; anchor: number; put(x: number, y: number): void }

export function layout(forest: OrgForest, options: { width: number; compact?: boolean; folded?: ReadonlySet<string> }): OrgLayout {
  const spots = new Map<string, Spot>()
  const links: OrgLink[] = []
  const height = (node: OrgNode) => (node.kind === 'person' ? CARD_H : HEAD_H)

  function block(node: OrgNode, list: boolean, from?: string): Block {
    const h = height(node)
    const children = options.folded?.has(node.id) ? [] : node.children
    const card = (x: number, y: number) => spots.set(node.id, { x, y, w: CARD_W, h, from })
    const link = (child: OrgNode, shape: OrgLink['shape']) => links.push({ from: node.id, to: child.id, shape, extra: !!child.extra || node.kind === 'add' })
    if (!children.length) return { w: CARD_W, h, anchor: CARD_W / 2, put: card }

    const leaves = children.filter(child => !child.children.length || options.folded?.has(child.id))
    const asList = list || !!node.list || (leaves.length === children.length && children.length <= COLUMN && node.kind !== 'company')
    if (asList) {
      const blocks = children.map(child => { link(child, 'list'); return block(child, true, node.id) })
      return {
        w: Math.max(CARD_W, INDENT + Math.max(...blocks.map(b => b.w))),
        h: h + blocks.reduce((sum, b) => sum + GAP_LIST + b.h, 0),
        anchor: CARD_W / 2,
        put(x, y) {
          card(x, y)
          let top = y + h
          for (const b of blocks) { b.put(x + INDENT, top + GAP_LIST); top += GAP_LIST + b.h }
        },
      }
    }

    const row: Block[] = children.filter(child => !leaves.includes(child)).map(child => { link(child, 'down'); return block(child, false, node.id) })
    // A few leaves stand side by side, more of them share columns.
    const size = leaves.length <= 2 ? 1 : Math.ceil(leaves.length / Math.ceil(leaves.length / COLUMN))
    for (let i = 0; i < leaves.length; i += size) {
      const column = leaves.slice(i, i + size)
      const blocks = column.map(child => { link(child, size === 1 ? 'down' : 'side'); return block(child, false, node.id) })
      const shift = size === 1 ? 0 : LIST_RAIL
      row.push({
        w: shift + CARD_W, h: blocks.reduce((sum, b) => sum + b.h + GAP_LIST, -GAP_LIST), anchor: size === 1 ? CARD_W / 2 : 0,
        put(x, y) { for (const b of blocks) { b.put(x + shift, y); y += b.h + GAP_LIST } },
      })
    }
    const lefts: number[] = []
    let total = 0
    for (const b of row) { lefts.push(total); total += b.w + GAP_X }
    total -= GAP_X
    const middle = (lefts[0]! + row[0]!.anchor + lefts[row.length - 1]! + row[row.length - 1]!.anchor) / 2
    const shift = Math.max(0, CARD_W / 2 - middle)
    return {
      w: Math.max(total + shift, middle + shift + CARD_W / 2),
      h: h + GAP_Y + Math.max(...row.map(b => b.h)),
      anchor: middle + shift,
      put(x, y) {
        card(x + middle + shift - CARD_W / 2, y)
        row.forEach((b, i) => b.put(x + shift + lefts[i]!, y + h + GAP_Y))
      },
    }
  }

  const blocks = forest.roots.map(root => block(root, !!options.compact))
  let treeWidth = 0, treeHeight = 0
  if (options.compact) {
    treeWidth = Math.max(0, ...blocks.map(b => b.w))
    for (const b of blocks) { b.put(0, treeHeight); treeHeight += b.h + GAP_Y / 2 }
    if (blocks.length) treeHeight -= GAP_Y / 2
  } else {
    treeWidth = blocks.reduce((sum, b) => sum + b.w + GAP_X * 2, blocks.length ? -GAP_X * 2 : 0)
    treeHeight = Math.max(0, ...blocks.map(b => b.h))
    let left = Math.max(0, (options.width - treeWidth) / 2)
    for (const b of blocks) { b.put(left, 0); left += b.w + GAP_X * 2 }
  }

  const width = Math.max(options.width, treeWidth)
  const looseTop = treeHeight + (treeHeight ? GAP_Y : 0)
  // The people without a place stay in the middle of a wide tree, where one looks first.
  const looseLeft = (width - options.width) / 2
  const columns = Math.max(1, Math.floor((options.width + GAP_LIST) / (CARD_W + GAP_LIST)))
  forest.loose.forEach((id, i) => spots.set(id, {
    x: looseLeft + (i % columns) * (CARD_W + GAP_LIST), y: looseTop + LOOSE_HEAD + Math.floor(i / columns) * (CARD_H + GAP_LIST), w: CARD_W, h: CARD_H,
  }))
  const rows = Math.ceil(forest.loose.length / columns)
  return { spots, links, width, treeWidth, looseTop, looseLeft, height: forest.loose.length ? looseTop + LOOSE_HEAD + rows * (CARD_H + GAP_LIST) - GAP_LIST : treeHeight }
}

/** Straight lines with round corners. */
function rounded(points: Point[]): string {
  const [first, ...rest] = points
  let path = `M${first!.x} ${first!.y}`
  rest.forEach((point, i) => {
    const before = points[i]!, after = rest[i + 1]
    if (!after) { path += `L${point.x} ${point.y}`; return }
    const into = Math.hypot(point.x - before.x, point.y - before.y), out = Math.hypot(after.x - point.x, after.y - point.y)
    const r = Math.min(10, into / 2, out / 2)
    if (r < 0.5) { path += `L${point.x} ${point.y}`; return }
    const a = { x: point.x - (point.x - before.x) / into * r, y: point.y - (point.y - before.y) / into * r }
    const b = { x: point.x + (after.x - point.x) / out * r, y: point.y + (after.y - point.y) / out * r }
    path += `L${a.x} ${a.y}Q${point.x} ${point.y} ${b.x} ${b.y}`
  })
  return path
}

export function linkPath(shape: OrgLink['shape'], from: Spot, to: Spot): string {
  const bottom = { x: from.x + from.w / 2, y: from.y + from.h }
  if (shape === 'list') {
    const x = from.x + LIST_RAIL, y = to.y + to.h / 2
    return rounded([{ x, y: bottom.y }, { x, y }, { x: to.x, y }])
  }
  const bus = bottom.y + GAP_Y / 2
  if (shape === 'down') return rounded([bottom, { x: bottom.x, y: bus }, { x: to.x + to.w / 2, y: bus }, { x: to.x + to.w / 2, y: to.y }])
  const rail = to.x - LIST_RAIL, y = to.y + to.h / 2
  return rounded([bottom, { x: bottom.x, y: bus }, { x: rail, y: bus }, { x: rail, y }, { x: to.x, y }])
}

/** A loose curve between any two cards, leaving from the nearer sides. */
export function arcPath(from: Spot, to: Spot): string {
  const right = to.x + to.w / 2 >= from.x + from.w / 2
  const a = { x: right ? from.x + from.w : from.x, y: from.y + from.h / 2 }
  const apart = right ? to.x > a.x + 20 : to.x + to.w < a.x - 20
  const b = { x: apart === right ? to.x : to.x + to.w, y: to.y + to.h / 2 }
  const bend = Math.max(40, Math.abs(b.x - a.x) / 2)
  return `M${a.x} ${a.y}C${a.x + (right ? bend : -bend)} ${a.y} ${b.x + (apart === right ? -bend : bend)} ${b.y} ${b.x} ${b.y}`
}
