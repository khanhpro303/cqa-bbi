// Layout rules of the internal work Kanban board. They mirror
// boardListCards in backend/casework/managed_board.go: each list belongs to
// one work status. A card shows in the list it is pinned to while that list's
// status equals the card's, otherwise in the first list of its status. Inside
// a list it sorts by its rank there, else by its own position (creation
// time), then by id.

export type WorkStatus = 'open' | 'in_progress' | 'resolved' | 'cancelled'

export interface BoardList {
  id: string
  name: string
  status: WorkStatus
  color: string
  position: number
}

/** A card's saved order in one list, as the server sends it. */
export interface BoardRank {
  case_id: string
  list_id: string
  position: number
  pinned: boolean
}

/** One card's ranks: the list it is pinned to, and its rank in each list. */
export interface CardRanks {
  pin?: string
  ranks: Record<string, number>
}

export type BoardRanks = Record<string, CardRanks>

export interface BoardCardLike {
  id: string
  status: string
  position?: number
  created_at?: string
}

export const statusLabels: Record<WorkStatus, string> = {
  open: 'Cần làm',
  in_progress: 'Đang làm',
  resolved: 'Đã xong',
  cancelled: 'Đã hủy',
}

export const statusOptions = (Object.keys(statusLabels) as WorkStatus[]).map(value => ({ value, title: statusLabels[value] }))

export const boardColors = [
  { value: 'slate', title: 'Xám', hex: '#64748B' },
  { value: 'blue', title: 'Xanh dương', hex: '#2563EB' },
  { value: 'teal', title: 'Xanh ngọc', hex: '#0D9488' },
  { value: 'green', title: 'Xanh lá', hex: '#16A34A' },
  { value: 'lime', title: 'Xanh nõn chuối', hex: '#65A30D' },
  { value: 'amber', title: 'Vàng', hex: '#D97706' },
  { value: 'orange', title: 'Cam', hex: '#EA580C' },
  { value: 'red', title: 'Đỏ', hex: '#DC2626' },
  { value: 'pink', title: 'Hồng', hex: '#DB2777' },
  { value: 'purple', title: 'Tím', hex: '#7C3AED' },
] as const

export function boardColorHex(color: string) {
  return boardColors.find(option => option.value === color)?.hex ?? boardColors[0].hex
}

// Used until the server returns its lists, and by servers without them.
export const defaultBoardLists: BoardList[] = [
  { id: 'default-open', name: 'Cần làm', status: 'open', color: 'slate', position: 0 },
  { id: 'default-in_progress', name: 'Đang làm', status: 'in_progress', color: 'amber', position: 1 },
  { id: 'default-resolved', name: 'Đã xong', status: 'resolved', color: 'green', position: 2 },
]

export function isWorkStatus(value: unknown): value is WorkStatus {
  return typeof value === 'string' && value in statusLabels
}

export function normalizeBoardLists(raw: unknown): BoardList[] {
  if (!Array.isArray(raw)) return []
  return raw.flatMap(entry => {
    if (!entry || typeof entry !== 'object') return []
    const list = entry as Record<string, unknown>
    if (typeof list.id !== 'string' || typeof list.name !== 'string' || !isWorkStatus(list.status)) return []
    return [{ id: list.id, name: list.name, status: list.status, color: typeof list.color === 'string' ? list.color : 'slate', position: Number(list.position) || 0 }]
  })
}

function cardRanksOf(rows: unknown, caseId?: string): BoardRanks {
  const all: BoardRanks = {}
  if (!Array.isArray(rows)) return all
  for (const raw of rows) {
    const row = raw as Partial<BoardRank> | null
    if (!row || typeof row.case_id !== 'string' || typeof row.list_id !== 'string'
      || typeof row.position !== 'number' || !Number.isFinite(row.position)) continue
    if (caseId !== undefined && row.case_id !== caseId) continue
    const card = all[row.case_id] ??= { ranks: {} }
    card.ranks[row.list_id] = row.position
    if (row.pinned === true) card.pin = row.list_id
  }
  return all
}

export function normalizeRanks(raw: unknown): BoardRanks {
  return cardRanksOf(raw)
}

/** Replaces one card's ranks with the rows the server saved for it. */
export function setCardRanks(all: BoardRanks, caseId: string, rows: unknown): BoardRanks {
  const next = { ...all }
  const card = cardRanksOf(rows, caseId)[caseId]
  if (card) next[caseId] = card
  else delete next[caseId]
  return next
}

/** Pins a card to a list at a rank, as a drop does before the server answers. */
export function pinCard(all: BoardRanks, caseId: string, listId: string, position: number): BoardRanks {
  const card = all[caseId]
  return { ...all, [caseId]: { pin: listId, ranks: { ...card?.ranks, [listId]: position } } }
}

/** The work's own order key: its managed position, else its creation time. */
export function defaultCardKey(card: BoardCardLike) {
  if (card.position && card.position > 0) return card.position
  const created = card.created_at ? Date.parse(card.created_at) : NaN
  return Number.isFinite(created) ? created : 0
}

export interface BoardArrangement<T extends BoardCardLike> {
  cards: Record<string, T[]>
  listOf: Record<string, string>
  keyOf: Record<string, number>
}

export function arrangeBoard<T extends BoardCardLike>(items: T[], lists: BoardList[], ranks: BoardRanks): BoardArrangement<T> {
  const byId = new Map(lists.map(list => [list.id, list]))
  const firstOf = new Map<string, string>()
  const cards: Record<string, T[]> = {}
  for (const list of lists) {
    cards[list.id] = []
    if (!firstOf.has(list.status)) firstOf.set(list.status, list.id)
  }
  const listOf: Record<string, string> = {}
  const keyOf: Record<string, number> = {}
  for (const item of items) {
    const card = ranks[item.id]
    const pinned = card?.pin ? byId.get(card.pin) : undefined
    const listId = pinned && pinned.status === item.status ? pinned.id : firstOf.get(item.status)
    // Cancelled work stays off the board unless the board has a list for it.
    if (!listId) continue
    listOf[item.id] = listId
    keyOf[item.id] = card?.ranks[listId] ?? defaultCardKey(item)
    cards[listId]!.push(item)
  }
  for (const list of lists) {
    cards[list.id]!.sort((a, b) => keyOf[a.id]! - keyOf[b.id]! || (a.id < b.id ? -1 : a.id > b.id ? 1 : 0))
  }
  return { cards, listOf, keyOf }
}

/** Where a dropped card shows until the server answers with its saved rank. */
export function positionBetween(prev?: number, next?: number, now = Date.now()) {
  if (prev !== undefined && next !== undefined) return prev + (next - prev) / 2
  if (prev !== undefined) return prev + 1024
  if (next !== undefined) return next - 1024
  return now
}
