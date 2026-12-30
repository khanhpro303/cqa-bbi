import type { WorkState, WorkThread } from '../../stores/conversations'

/** The tone of a state (.cqa-pill, .cqa-state). */
export const WORK_TONE: Record<WorkState, string> = {
  answering: 'is-info', working: 'is-info', waiting: 'is-warning', done: 'is-success', failed: 'is-error', idle: 'is-quiet',
}
/** An agent is busy with it now. */
export const atWork = (state: WorkState) => state === 'answering' || state === 'working'
/** The same in the words of AgentTile. */
export const tileStatus = (state: WorkState): string => ({ answering: 'running', working: 'running', waiting: 'waiting_human', done: 'succeeded', failed: 'failed', idle: '' })[state]

/** Of several threads at one message, the one to tell of first: what waits, then what runs, then the newest. */
export function foremost(threads: readonly WorkThread[]): WorkThread | undefined {
  const rank = ({ state }: WorkThread) => (state === 'waiting' ? 0 : atWork(state) ? 1 : 2)
  return [...threads].sort((a, b) => rank(a) - rank(b) || b.updated_at.localeCompare(a.updated_at))[0]
}
