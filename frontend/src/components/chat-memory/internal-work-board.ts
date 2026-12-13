// Layout rules of the internal work Kanban board. They mirror
// backend/casework/managed_board.go: each list belongs to one work status; a
// saved placement counts only while the list's status equals the card's,
// otherwise the card shows in the first list of its status.

export type WorkStatus = 'open' | 'in_progress' | 'resolved' | 'cancelled'

export interface BoardList {
  id: string
  name: string
  status: WorkStatus
  color: string
  position: number
}

export interface BoardPlacement {
  list_id: string
  position: number
}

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

export function normalizePlacements(raw: unknown): Record<string, BoardPlacement> {
  const placements: Record<string, BoardPlacement> = {}
  if (!raw || typeof raw !== 'object') return placements
  for (const [id, value] of Object.entries(raw as Record<string, unknown>)) {
    const placement = value as Partial<BoardPlacement> | null
    if (placement && typeof placement.list_id === 'string' && typeof placement.position === 'number' && Number.isFinite(placement.position)) {
      placements[id] = { list_id: placement.list_id, position: placement.position }
    }
  }
  return placements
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

export function arrangeBoard<T extends BoardCardLike>(items: T[], lists: BoardList[], placements: Record<string, BoardPlacement>): BoardArrangement<T> {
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
    let listId = firstOf.get(item.status)
    let key = defaultCardKey(item)
    const placement = placements[item.id]
    const placed = placement && byId.get(placement.list_id)
    if (placed && placed.status === item.status) {
      listId = placed.id
      key = placement.position
    }
    // Cancelled work stays off the board unless the board has a list for it.
    if (!listId) continue
    listOf[item.id] = listId
    keyOf[item.id] = key
    cards[listId]!.push(item)
  }
  for (const list of lists) {
    cards[list.id]!.sort((a, b) => keyOf[a.id]! - keyOf[b.id]! || (a.id < b.id ? -1 : a.id > b.id ? 1 : 0))
  }
  return { cards, listOf, keyOf }
}

/** Where a dropped card lands between two neighbours; the server decides the final value. */
export function positionBetween(prev?: number, next?: number, now = Date.now()) {
  if (prev !== undefined && next !== undefined) return prev + (next - prev) / 2
  if (prev !== undefined) return prev + 1024
  if (next !== undefined) return next - 1024
  return now
}
