import { describe, expect, it } from 'vitest'
import {
  arrangeBoard, defaultCardKey, normalizeBoardLists, normalizeRanks, pinCard, positionBetween, setCardRanks, type BoardList,
} from '../components/chat-memory/internal-work-board'

const lists: BoardList[] = [
  { id: 'todo', name: 'Cần làm', status: 'open', color: 'slate', position: 0 },
  { id: 'today', name: 'Hôm nay', status: 'open', color: 'blue', position: 1 },
  { id: 'doing', name: 'Đang làm', status: 'in_progress', color: 'amber', position: 2 },
]

describe('internal work board layout', () => {
  it('shows a card in its pinned list, sorted by its rank there, like the server', () => {
    const cards = [
      { id: 'b', status: 'open', position: 100 },
      { id: 'a', status: 'open', position: 100 },
      { id: 'legacy', status: 'open', position: 0, created_at: '1970-01-01T00:00:00.050Z' },
      { id: 'placed', status: 'open', position: 1 },
      { id: 'stale', status: 'in_progress', position: 7 },
      { id: 'ranked', status: 'in_progress', position: 9 },
      { id: 'resolved', status: 'resolved', position: 1 },
    ]
    const result = arrangeBoard(cards, lists, normalizeRanks([
      { case_id: 'placed', list_id: 'today', position: 3, pinned: true },
      // A pin to a list of another status no longer counts: the card shows in
      // the first list of its status, ranked there if it has a rank.
      { case_id: 'stale', list_id: 'today', position: 1, pinned: true },
      { case_id: 'ranked', list_id: 'today', position: 1, pinned: true },
      { case_id: 'ranked', list_id: 'doing', position: 2, pinned: false },
      { case_id: 'a', list_id: 'missing', position: 0, pinned: true },
      // An unpinned rank orders a card that falls back to that list.
      { case_id: 'b', list_id: 'todo', position: 60, pinned: false },
    ]))
    expect(result.cards.todo!.map(card => card.id)).toEqual(['legacy', 'b', 'a'])
    expect(result.cards.today!.map(card => card.id)).toEqual(['placed'])
    expect(result.cards.doing!.map(card => card.id)).toEqual(['ranked', 'stale'])
    expect(result.listOf.resolved).toBeUndefined()
    expect(result.keyOf.stale).toBe(7)
    expect(defaultCardKey({ id: 'x', status: 'open' })).toBe(0)
  })

  it('pins a dropped card and takes the ranks the server saved', () => {
    let ranks = normalizeRanks([{ case_id: 'a', list_id: 'todo', position: 5, pinned: true }])
    ranks = pinCard(ranks, 'a', 'today', 9)
    expect(ranks.a).toEqual({ pin: 'today', ranks: { todo: 5, today: 9 } })
    ranks = setCardRanks(ranks, 'a', [
      { case_id: 'a', list_id: 'today', position: 1536, pinned: true },
      { case_id: 'other', list_id: 'today', position: 1, pinned: true },
    ])
    expect(ranks).toEqual({ a: { pin: 'today', ranks: { today: 1536 } } })
    expect(setCardRanks(ranks, 'a', [])).toEqual({})
  })

  it('places a card between, after, before or alone', () => {
    expect(positionBetween(1, 2)).toBe(1.5)
    expect(positionBetween(10)).toBe(1034)
    expect(positionBetween(undefined, 10)).toBe(-1014)
    expect(positionBetween(undefined, undefined, 42)).toBe(42)
  })

  it('drops malformed lists and ranks from the server', () => {
    expect(normalizeBoardLists([{ id: 'x', name: 'X', status: 'open' }, { id: 'y', name: 'Y', status: 'later' }, null])).toEqual([
      { id: 'x', name: 'X', status: 'open', color: 'slate', position: 0 },
    ])
    expect(normalizeRanks([
      { case_id: 'a', list_id: 'x', position: 2, pinned: true },
      { case_id: 'b', list_id: 'x', position: 'top', pinned: true },
      null,
    ])).toEqual({ a: { pin: 'x', ranks: { x: 2 } } })
    expect(normalizeRanks({ a: { list_id: 'x', position: 2 } })).toEqual({})
  })
})
