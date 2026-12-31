import { onScopeDispose, ref, watch } from 'vue'
import api from '../../api'
import type { AgentSession, SessionFaces } from './types'

/** Someone without a photo is asked about again after this long: the server keeps the answers. */
const ASK_AGAIN = 10 * 60 * 1000
/** After an ask that failed or ran out of time. The list refreshes every few seconds; this must not. */
const RETRY = 30 * 1000

/** The person on their channel: all their runs show the same photo. */
function personKey({ requester, channel }: AgentSession): string {
  return requester?.id && channel?.id && requester.kind !== 'user' ? `person|${channel.id}|${requester.id}` : ''
}

/** A group has a channel of its own, whatever the run came by. */
function groupKey({ group }: AgentSession): string {
  return group?.id ? `group|${group.id}` : ''
}

/**
 * The faces of the runs on screen: who asked, and the group. A CQA user's photo
 * comes with the run. The others are asked for after the runs are there, a page
 * of the list at a time, so the list never waits for them, and the open run asks
 * for itself when the list did not have its own. Without a photo, a person keeps
 * their initials and a group its tile.
 */
export function useSessionPhotos(tenantId: () => string, openRun: () => AgentSession | undefined) {
  const photos = ref<Record<string, string>>({})
  /** When each may be asked about again, by a page of the list and by the open run. */
  const onList = new Map<string, number>()
  const alone = new Map<string, number>()

  const missing = (session: AgentSession, again: Map<string, number>) => [personKey(session), groupKey(session)]
    .filter(key => key && !photos.value[key] && Date.now() >= (again.get(key) ?? 0))
  const postpone = (again: Map<string, number>, keys: string[], wait: number) => {
    for (const key of keys) again.set(key, Date.now() + wait)
  }

  const timers = new Set<ReturnType<typeof setTimeout>>()
  const stopTimers = () => {
    timers.forEach(clearTimeout)
    timers.clear()
  }
  /** Asks once more by itself: a list at rest and a run that ended do not refresh. */
  function later(ask: () => void) {
    const timer = setTimeout(() => {
      timers.delete(timer)
      ask()
    }, RETRY + 1000)
    timers.add(timer)
  }

  function keep(sessions: AgentSession[], facesOf: (session: AgentSession) => SessionFaces | undefined) {
    const found = sessions.flatMap(session => {
      const faces = facesOf(session)
      return [[personKey(session), faces?.requester], [groupKey(session), faces?.group]]
    }).filter((pair): pair is [string, string] => !!pair[0] && !!pair[1])
    if (found.length) photos.value = { ...photos.value, ...Object.fromEntries(found) }
  }

  /** The faces of a page of the list, asked for with the filters and cursor that gave the page. */
  async function askPage(sessions: AgentSession[], params: Record<string, unknown>, first = true) {
    const tenant = tenantId()
    const keys = [...new Set(sessions.flatMap(session => missing(session, onList)))]
    if (!keys.length) return
    postpone(onList, keys, ASK_AGAIN)
    const retry = () => {
      postpone(onList, keys, RETRY) // they keep their initials meanwhile
      if (first) later(() => { void askPage(sessions, params, false) })
    }
    try {
      const { data } = await api.get<{ photos?: Record<string, SessionFaces>, partial?: boolean }>(`/tenants/${tenant}/agent-sessions/photos`, { params })
      if (tenant !== tenantId()) return
      keep(sessions, session => data?.photos?.[session.id])
      if (data?.partial) retry()
    } catch {
      if (tenant === tenantId()) retry()
    }
  }

  async function askOne(session: AgentSession, first = true) {
    const tenant = tenantId()
    const keys = missing(session, alone)
    if (!keys.length) return
    postpone(alone, keys, ASK_AGAIN)
    const retry = () => {
      postpone(alone, keys, RETRY)
      if (first) later(() => { if (openRun()?.id === session.id) void askOne(session, false) })
    }
    try {
      const { data } = await api.get<{ avatar?: string, group_avatar?: string, partial?: boolean }>(
        `/tenants/${tenant}/agent-sessions/${encodeURIComponent(session.id)}/requester-photo`)
      if (tenant !== tenantId()) return
      keep([session], () => ({ requester: data?.avatar, group: data?.group_avatar }))
      if (data?.partial) retry()
    } catch {
      if (tenant === tenantId()) retry()
    }
  }

  onScopeDispose(stopTimers)
  watch(tenantId, () => {
    stopTimers()
    onList.clear()
    alone.clear()
    photos.value = {}
  })
  // Not at each refresh of the run: only when another one opens, or it names someone new.
  watch([tenantId, () => {
    const run = openRun()
    return run && [run.id, personKey(run), groupKey(run)].join('|')
  }], () => {
    const run = openRun()
    if (run) void askOne(run)
  }, { immediate: true })

  function facesOf(session: AgentSession): Required<SessionFaces> {
    return {
      requester: session.requester?.avatar || photos.value[personKey(session)] || '',
      group: photos.value[groupKey(session)] || '',
    }
  }

  return { facesOf, askPage }
}
