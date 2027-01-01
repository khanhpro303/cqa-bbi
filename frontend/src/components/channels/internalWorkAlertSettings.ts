import { streamKey } from './zaloGroupSettings'

// "Báo việc nội bộ mới" (backend engine/internal_work_alerts.go). Stored in
// channel metadata under internal_work_alerts, independent of the complaint
// and handover settings; a stream may still use the same group.
export interface InternalWorkStream {
  key: string
  name: string
  description: string
  group_id: string
  personal_zalo_group_id: string
  staff_id: string
}

export interface InternalWorkAlertSettings {
  enabled: boolean
  /** AI gives work a due time when nobody states one; works without alerts too. */
  auto_deadline: boolean
  notify_assignee: boolean
  also_group: boolean
  include_handover: boolean
  default_group_id: string
  default_personal_zalo_group_id: string
  default_staff_id: string
  streams: InternalWorkStream[]
}

export const MAX_INTERNAL_WORK_STREAMS = 12

const text = (value: unknown) => (typeof value === 'string' ? value : '')

export function readInternalWorkAlertSettings(raw: unknown): InternalWorkAlertSettings {
  const value = raw && typeof raw === 'object' && !Array.isArray(raw) ? raw as Record<string, unknown> : {}
  return {
    enabled: value.enabled === true,
    auto_deadline: value.auto_deadline === true,
    notify_assignee: value.notify_assignee !== false,
    also_group: value.also_group === true,
    include_handover: value.include_handover === true,
    default_group_id: text(value.default_group_id),
    default_personal_zalo_group_id: text(value.default_personal_zalo_group_id),
    default_staff_id: text(value.default_staff_id),
    streams: Array.isArray(value.streams)
      ? value.streams
        .filter((s) => s && typeof s === 'object')
        .map((s: Record<string, unknown>) => ({
          key: text(s.key),
          name: text(s.name),
          description: text(s.description),
          group_id: text(s.group_id),
          personal_zalo_group_id: text(s.personal_zalo_group_id),
          staff_id: text(s.staff_id),
        }))
      : [],
  }
}

// normalizeInternalWorkAlertSettings drops unnamed streams and gives new
// streams a key; a saved stream keeps its key.
export function normalizeInternalWorkAlertSettings(settings: InternalWorkAlertSettings): InternalWorkAlertSettings {
  const named = settings.streams.filter((s) => s.name.trim())
  const taken = new Set(named.map((s) => s.key).filter(Boolean))
  const defaultPersonalGroupID = settings.default_personal_zalo_group_id || ''
  return {
    enabled: settings.enabled,
    auto_deadline: settings.auto_deadline,
    notify_assignee: settings.notify_assignee,
    also_group: settings.also_group,
    include_handover: settings.include_handover,
    default_group_id: defaultPersonalGroupID ? '' : settings.default_group_id || '',
    default_personal_zalo_group_id: defaultPersonalGroupID,
    default_staff_id: settings.default_staff_id || '',
    streams: named.map((s) => {
      const key = s.key || streamKey(s.name, taken)
      const personalGroupID = s.personal_zalo_group_id || ''
      taken.add(key)
      return {
        key,
        name: s.name.trim(),
        description: s.description.trim(),
        group_id: personalGroupID ? '' : s.group_id || '',
        personal_zalo_group_id: personalGroupID,
        staff_id: s.staff_id || '',
      }
    }),
  }
}
