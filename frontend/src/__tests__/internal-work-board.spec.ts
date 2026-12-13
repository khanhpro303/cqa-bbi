import { describe, expect, it } from 'vitest'
import { arrangeBoard, defaultCardKey, normalizeBoardLists, normalizePlacements, positionBetween, type BoardList } from '../components/chat-memory/internal-work-board'

const lists: BoardList[] = [
  { id: 'todo', name: 'Cần làm', status: 'open', color: 'slate', position: 0 },
  { id: 'today', name: 'Hôm nay', status: 'open', color: 'blue', position: 1 },
  { id: 'doing', name: 'Đang làm', status: 'in_progress', color: 'amber', position: 2 },
]

describe('internal work board layout', () => {
  it('orders by saved position, then the work position or creation time, then id, like the server', () => {
    const cards = [
      { id: 'b', status: 'open', position: 100 },
      { id: 'a', status: 'open', position: 100 },
      { id: 'legacy', status: 'open', position: 0, created_at: '1970-01-01T00:00:00.050Z' },
      { id: 'placed', status: 'open', position: 1 },
      { id: 'stale', status: 'in_progress', position: 7 },
      { id: 'resolved', status: 'resolved', position: 1 },
    ]
    const result = arrangeBoard(cards, lists, {
      placed: { list_id: 'today', position: 3 },
      stale: { list_id: 'today', position: 1 },
      a: { list_id: 'missing', position: 0 },
    })
    expect(result.cards.todo!.map(card => card.id)).toEqual(['legacy', 'a', 'b'])
    expect(result.cards.today!.map(card => card.id)).toEqual(['placed'])
    expect(result.cards.doing!.map(card => card.id)).toEqual(['stale'])
    expect(result.listOf.resolved).toBeUndefined()
    expect(result.keyOf.stale).toBe(7)
    expect(defaultCardKey({ id: 'x', status: 'open' })).toBe(0)
  })

  it('places a card between, after, before or alone', () => {
    expect(positionBetween(1, 2)).toBe(1.5)
    expect(positionBetween(10)).toBe(1034)
    expect(positionBetween(undefined, 10)).toBe(-1014)
    expect(positionBetween(undefined, undefined, 42)).toBe(42)
  })

  it('drops malformed lists and placements from the server', () => {
    expect(normalizeBoardLists([{ id: 'x', name: 'X', status: 'open' }, { id: 'y', name: 'Y', status: 'later' }, null])).toEqual([
      { id: 'x', name: 'X', status: 'open', color: 'slate', position: 0 },
    ])
    expect(normalizePlacements({ a: { list_id: 'x', position: 2 }, b: { list_id: 'x', position: 'top' }, c: null })).toEqual({ a: { list_id: 'x', position: 2 } })
  })
})
