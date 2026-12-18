import type { AlertOutput } from './CampaignAlertOutputs.vue'
import {
  readAlertOutputs,
  readCampaignAlerts,
  campaignAlertPatch,
  type CampaignAlerts,
  readComplaintResolvedDays,
  readComplaintStreams,
  normalizeStreams,
  type ComplaintStream,
} from './zaloGroupSettings'
import {
  normalizeInternalWorkAlertSettings,
  readInternalWorkAlertSettings,
  type InternalWorkAlertSettings,
} from './internalWorkAlertSettings'
import { readZaloRecipient, type ZaloRecipient } from './zaloRecipient'

export interface PersonalZaloGroupSettings extends CampaignAlerts {
  personal_zalo_notification_groups: string[]
  personal_zalo_group_reply_enabled: boolean
  group_assistant_mode: boolean
  group_staff_call_only: boolean
  group_bot_names: string
  handover_alert_group_id: string
  personal_zalo_handover_group_id: string
  personal_zalo_handover_staff_id: string
  staff_request_zalo_recipient: ZaloRecipient
  ai_failure_alerts_enabled: boolean
  ai_failure_handover_enabled: boolean
  ai_failure_alert_outputs: AlertOutput[]
  ai_failure_zalo_recipient: ZaloRecipient
  chat_memory_profile_in_prompt: boolean
  chat_memory_issue_alerts: boolean
  chat_memory_issue_zalo_recipient: ZaloRecipient
  complaint_cases: boolean
  complaint_resolved_days: number
  complaint_fallback_group_id: string
  complaint_fallback_personal_zalo_group_id: string
  complaint_streams: ComplaintStream[]
  complaint_group_customers: Record<string, string>
  internal_work_alerts: InternalWorkAlertSettings
}

export interface PersonalZaloAlertGroupDirectory {
  groups: Array<{ id: string; name: string }>
  status: 'loading' | 'ready' | 'unavailable'
}

export const personalZaloGroupChoicePrefix = 'personal:'

export function personalZaloGroupChoices(groups: PersonalZaloAlertGroupDirectory['groups'], title: (name: string) => string) {
  return groups.map(({ id, name }) => ({ title: title(name), value: personalZaloGroupChoicePrefix + id }))
}

export interface PersonalZaloHandoverStaff {
  id?: unknown
  channel_id?: unknown
  zalo_user_id?: unknown
  name?: unknown
  status?: unknown
  channel?: {
    channel_type?: unknown
    name?: unknown
    is_active?: unknown
  } | null
}

export interface PersonalZaloHandoverGroup {
  id?: unknown
  channel_id?: unknown
  owner_count?: number
  name?: unknown
  zalo_group_id?: unknown
  customer_code?: unknown
  customer_codes?: unknown
  customers?: unknown
  channel?: {
    channel_type?: unknown
    is_active?: unknown
    name?: unknown
  } | null
}

export function readComplaintGroupCustomers(value: unknown): Record<string, string> {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return {}
  return Object.fromEntries(Object.entries(value).flatMap(([conversationID, customerCode]) => {
    const normalizedID = conversationID.trim()
    const normalizedCode = typeof customerCode === 'string' ? customerCode.trim() : ''
    return normalizedID && normalizedCode ? [[normalizedID, normalizedCode]] : []
  }))
}

function complaintGroupCustomersPatch(value: Record<string, string>): Record<string, string> {
  return Object.fromEntries(Object.entries(value).flatMap(([conversationID, customerCode]) => {
    const normalizedID = conversationID.trim()
    return normalizedID && typeof customerCode === 'string' ? [[normalizedID, customerCode.trim()]] : []
  }))
}

export function readPersonalZaloGroupSettings(metadata: Record<string, unknown> = {}): PersonalZaloGroupSettings {
  return {
    ...readCampaignAlerts(metadata),
    personal_zalo_notification_groups: Array.isArray(metadata.personal_zalo_notification_groups)
      ? metadata.personal_zalo_notification_groups.filter((id): id is string => typeof id === 'string') : [],
    personal_zalo_group_reply_enabled: metadata.personal_zalo_group_reply_enabled === true,
    group_assistant_mode: metadata.group_assistant_mode === true,
    group_staff_call_only: metadata.group_staff_call_only === true,
    group_bot_names: typeof metadata.group_bot_names === 'string' ? metadata.group_bot_names : '',
    handover_alert_group_id: typeof metadata.handover_alert_group_id === 'string' ? metadata.handover_alert_group_id : '',
    personal_zalo_handover_group_id: typeof metadata.personal_zalo_handover_group_id === 'string'
      ? metadata.personal_zalo_handover_group_id : '',
    personal_zalo_handover_staff_id: typeof metadata.personal_zalo_handover_staff_id === 'string'
      ? metadata.personal_zalo_handover_staff_id
      : '',
    staff_request_zalo_recipient: readZaloRecipient(metadata.staff_request_zalo_recipient),
    ai_failure_alerts_enabled: metadata.ai_failure_alerts_enabled !== false,
    ai_failure_handover_enabled: metadata.ai_failure_handover_enabled !== false,
    ai_failure_alert_outputs: readAlertOutputs(metadata.ai_failure_alert_outputs),
    ai_failure_zalo_recipient: readZaloRecipient(metadata.ai_failure_zalo_recipient),
    chat_memory_profile_in_prompt: metadata.chat_memory_profile_in_prompt === true,
    chat_memory_issue_alerts: metadata.chat_memory_issue_alerts !== false,
    chat_memory_issue_zalo_recipient: readZaloRecipient(metadata.chat_memory_issue_zalo_recipient),
    complaint_cases: metadata.complaint_cases === true,
    complaint_resolved_days: readComplaintResolvedDays(metadata.complaint_resolved_days),
    complaint_fallback_group_id: typeof metadata.complaint_fallback_group_id === 'string'
      ? metadata.complaint_fallback_group_id : '',
    complaint_fallback_personal_zalo_group_id: typeof metadata.complaint_fallback_personal_zalo_group_id === 'string'
      ? metadata.complaint_fallback_personal_zalo_group_id : '',
    complaint_streams: readComplaintStreams(metadata.complaint_streams),
    complaint_group_customers: readComplaintGroupCustomers(metadata.complaint_group_customers),
    internal_work_alerts: readInternalWorkAlertSettings(metadata.internal_work_alerts),
  }
}

export function personalZaloGroupSettingsPatch(settings: PersonalZaloGroupSettings): Record<string, unknown> {
  return {
    ...campaignAlertPatch(settings),
    personal_zalo_notification_groups: [...settings.personal_zalo_notification_groups],
    personal_zalo_group_reply_enabled: settings.personal_zalo_group_reply_enabled,
    group_assistant_mode: settings.group_assistant_mode,
    group_staff_call_only: settings.group_staff_call_only,
    group_bot_names: settings.group_bot_names.trim(),
    handover_alert_group_id: settings.handover_alert_group_id || '',
    personal_zalo_handover_group_id: settings.personal_zalo_handover_group_id || '',
    personal_zalo_handover_staff_id: settings.handover_alert_group_id || settings.personal_zalo_handover_group_id
      ? ''
      : settings.personal_zalo_handover_staff_id || '',
    staff_request_zalo_recipient: settings.staff_request_zalo_recipient,
    ai_failure_alerts_enabled: settings.ai_failure_alerts_enabled,
    ai_failure_handover_enabled: settings.ai_failure_handover_enabled,
    ai_failure_alert_outputs: settings.ai_failure_alert_outputs,
    ai_failure_zalo_recipient: settings.ai_failure_zalo_recipient,
    chat_memory_profile_in_prompt: settings.chat_memory_profile_in_prompt,
    chat_memory_issue_alerts: settings.chat_memory_issue_alerts,
    chat_memory_issue_zalo_recipient: settings.chat_memory_issue_zalo_recipient,
    complaint_cases: settings.complaint_cases,
    complaint_resolved_days: readComplaintResolvedDays(Number(settings.complaint_resolved_days)),
    complaint_fallback_group_id: settings.complaint_fallback_group_id || '',
    complaint_fallback_personal_zalo_group_id: settings.complaint_fallback_personal_zalo_group_id || '',
    complaint_streams: normalizeStreams(settings.complaint_streams),
    complaint_group_customers: complaintGroupCustomersPatch(settings.complaint_group_customers),
    internal_work_alerts: normalizeInternalWorkAlertSettings(settings.internal_work_alerts),
  }
}

export function personalZaloHandoverStaffOptions(
  staff: PersonalZaloHandoverStaff[],
  activeOAChannelIDs: string[],
  activePersonalChannelIDs: string[] = [],
) {
  const activeOAIDs = new Set(activeOAChannelIDs)
  const activePersonalIDs = new Set(activePersonalChannelIDs)
  const showChannel = activePersonalIDs.size > 0
  return staff
    .filter((member) => {
      if (member.status !== 'active' || !member.id || !member.zalo_user_id) return false
      const channelID = typeof member.channel_id === 'string' ? member.channel_id : ''
      if (!channelID) return activeOAIDs.size === 1
      if (member.channel?.is_active === false) return false
      return (member.channel?.channel_type === 'zalo_oa' && activeOAIDs.has(channelID)) ||
        (member.channel?.channel_type === 'personal_zalo_import' && activePersonalIDs.has(channelID))
    })
    .map((member) => ({
      title: [member.name || member.zalo_user_id, member.zalo_user_id, showChannel && member.channel?.name]
        .filter(Boolean).map(String).join(' · '),
      value: String(member.id),
    }))
}

export function personalZaloHandoverGroupOptions(groups: PersonalZaloHandoverGroup[], allowPersonal = false) {
  return groups
    .filter((group) => {
      const hasCustomerLinks = Boolean(group.customer_code) ||
        (Array.isArray(group.customer_codes) && group.customer_codes.length > 0) ||
        (Array.isArray(group.customers) && group.customers.length > 0)
      return Boolean(group.id) && Boolean(group.zalo_group_id) && !hasCustomerLinks &&
        (group.channel?.channel_type === 'zalo_oa' || (allowPersonal && group.channel?.channel_type === 'personal_zalo_import')) &&
        group.channel.is_active !== false
    })
    .map((group) => ({
      title: typeof group.channel?.name === 'string' && group.channel.name
        ? `${String(group.name || '')} · ${group.channel.name}`
        : String(group.name || ''),
      value: String(group.id),
    }))
}

export function internalZaloGroupOptions(
  groups: PersonalZaloHandoverGroup[],
  channelType: 'zalo_oa' | 'personal_zalo_import',
  channelID: string,
) {
  const internal = groups.filter((group) => !group.owner_count)
  if (channelType === 'personal_zalo_import') return personalZaloHandoverGroupOptions(internal)
  return internal
    .filter((group) => {
      const hasCustomerLinks = Boolean(group.customer_code) ||
        (Array.isArray(group.customer_codes) && group.customer_codes.length > 0) ||
        (Array.isArray(group.customers) && group.customers.length > 0)
      return Boolean(group.id) && Boolean(group.zalo_group_id) && !hasCustomerLinks &&
        (!group.channel_id || group.channel_id === channelID)
    })
    .map((group) => ({ title: String(group.name || ''), value: String(group.id) }))
}
