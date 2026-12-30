/**
 * The part of the AI spend a person is looking at, and how it is cut.
 * The home page keeps it in the card; the cost page keeps it in its address,
 * so the back button, a bookmark and a shared link all work.
 */
import type { LocationQuery, LocationQueryRaw } from 'vue-router'
import type { Days } from '../../utils/datePresets'

/** The ways to split the spend, as the server names and orders them. */
export const SPLITS = ['area', 'task', 'employee', 'agent', 'channel', 'model'] as const
export type Split = typeof SPLITS[number]

export interface CostSum { total_cost: number; previous_cost: number; input_tokens: number; output_tokens: number; call_count: number }
/** `hint` picks the icon: the area of a task, the type of a channel, the provider of a model. */
export interface CostPart extends CostSum { key: string; label: string; hint?: string; /** The photo of a person. */ avatar?: string }
export interface CostPoint { date: string; end_date: string; values: number[]; others: number }
export interface CostReport extends Days {
  group_by: Split
  /** How many parts each split has here. */
  splits: Partial<Record<Split, number>>
  filters: { by: Split; key: string; label: string; hint?: string; avatar?: string }[]
  total: CostSum
  rows: CostPart[]
  others: CostSum & { count: number }
  points: CostPoint[]
  exchange_rate: number
}

export interface CostSlice {
  /** '' lets the server pick the first split that tells something apart. */
  by: Split | ''
  /** The parts that were opened, in that order. */
  path: { by: Split; key: string }[]
  /** One column of the chart, picked. */
  days: Days | null
}

export const WHOLE: CostSlice = { by: '', path: [], days: null }

const DAY = /^\d{4}-\d{2}-\d{2}$/
const isSplit = (value: string): value is Split => (SPLITS as readonly string[]).includes(value)
const text = (value: LocationQuery[string]) => (Array.isArray(value) ? value[0] : value) ?? ''
/** A day of an address, '' when it is not one. */
export const dayIn = (value: LocationQuery[string]) => DAY.test(text(value)) && !Number.isNaN(Date.parse(text(value))) ? text(value) : ''

export function sliceOf(query: LocationQuery): CostSlice {
  const by = text(query.by)
  const day = dayIn(query.day)
  return {
    by: isSplit(by) ? by : '',
    // An empty key is a part too: what no channel or no agent caused.
    path: Object.keys(query).filter(isSplit).map(split => ({ by: split, key: text(query[split]) })),
    days: day ? { from: day, to: dayIn(query.day_to) || day } : null,
  }
}

/** Says every name of the slice, so that spreading it over an address also clears what was closed. */
export function sliceQuery(slice: CostSlice): LocationQueryRaw {
  const { from, to } = slice.days ?? {}
  const path = sliceFilters(slice)
  return {
    ...path, // first, as the order of the address is the order of the path
    ...Object.fromEntries(SPLITS.filter(split => !(split in path)).map(split => [split, undefined])),
    by: slice.by || undefined, day: from, day_to: to === from ? undefined : to,
  }
}

/** The opened parts, as the server filters by them. */
export const sliceFilters = (slice: CostSlice) => Object.fromEntries(slice.path.map(step => [step.by, step.key]))

/** The picked days, unless the range has moved away from them. */
export const daysWithin = ({ days }: CostSlice, range: Partial<Days>) =>
  days && days.from >= (range.from ?? '') && days.to <= (range.to ?? '9999') ? days : null

/** The slice with one part opened; the server picks how to cut it next. */
export const opened = (slice: CostSlice, by: Split, key: string): CostSlice =>
  ({ ...slice, by: '', path: [...slice.path, { by, key }] })

/** The slice without one of its parts: back to the list the part was picked from. */
export const closed = (slice: CostSlice, by: Split): CostSlice =>
  ({ ...slice, by, path: slice.path.filter(step => step.by !== by) })

/**
 * A color belongs to a part, not to its place in the list: a part that stays
 * keeps its slot when the days change, a new one takes a free slot.
 */
export function keepSlots(before: ReadonlyMap<string, number>, keys: string[]): Map<string, number> {
  const kept = new Map(keys.flatMap(key => before.has(key) ? [[key, before.get(key)!]] : []))
  const free = keys.map((_, slot) => slot).filter(slot => ![...kept.values()].includes(slot))
  return new Map(keys.map(key => [key, kept.get(key) ?? free.shift()!]))
}

/** What a sum in USD, as the logs keep it, is in VND. */
export const vnd = (usd: number, rate: number) => `${Math.round(usd * rate).toLocaleString('vi-VN')}đ`
