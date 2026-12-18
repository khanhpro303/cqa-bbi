import { describe, expect, it } from 'vitest'
import {
  internalZaloGroupOptions,
  personalZaloGroupSettingsPatch,
  personalZaloHandoverGroupOptions,
  personalZaloHandoverStaffOptions,
  readComplaintGroupCustomers,
  readPersonalZaloGroupSettings,
} from '../components/channels/personalZaloGroupSettings'

describe('personal Zalo group settings', () => {
  it('defaults all personal group modes off and keeps configured modes, names and handover group', () => {
    expect(readPersonalZaloGroupSettings()).toEqual({
      personal_zalo_group_reply_enabled: false,
      campaign_alerts_enabled: false, campaign_alert_group_id: '', campaign_alert_outputs: [],
      personal_zalo_notification_groups: [],
      group_assistant_mode: false,
      group_staff_call_only: false,
      group_bot_names: '',
      handover_alert_group_id: '',
      personal_zalo_handover_group_id: '',
      personal_zalo_handover_staff_id: '',
      staff_request_zalo_recipient: null,
      ai_failure_alerts_enabled: true,
      ai_failure_handover_enabled: true,
      ai_failure_alert_outputs: [],
      ai_failure_zalo_recipient: null,
      chat_memory_profile_in_prompt: false,
      chat_memory_issue_alerts: true,
      chat_memory_issue_zalo_recipient: null,
      complaint_cases: false,
      complaint_resolved_days: 14,
      complaint_fallback_group_id: '',
      complaint_fallback_personal_zalo_group_id: '',
      complaint_streams: [],
      complaint_group_customers: {},
      internal_work_alerts: {
        enabled: false, notify_assignee: true, also_group: false, include_handover: false,
        default_group_id: '', default_personal_zalo_group_id: '', default_staff_id: '', streams: [],
      },
    })

    const settings = readPersonalZaloGroupSettings({
      personal_zalo_group_reply_enabled: true,
      group_assistant_mode: true,
      group_staff_call_only: true,
      group_bot_names: ' Bull;bot ',
      handover_alert_group_id: 'staff-group',
      personal_zalo_handover_staff_id: 'staff-person',
      staff_request_zalo_recipient: { kind: 'staff', id: 'staff-person' },
      ai_failure_alerts_enabled: false,
      ai_failure_alert_outputs: [{ type: 'telegram', bot_token: 't', chat_id: '1' }],
      ai_failure_zalo_recipient: { kind: 'group', id: 'ai-team' },
      chat_memory_profile_in_prompt: true,
      complaint_cases: true,
      complaint_resolved_days: 30,
      complaint_fallback_personal_zalo_group_id: 'fallback-personal',
      complaint_streams: [{ key: '', name: ' Bảo hành ', description: ' Hàng lỗi ', alert_group_id: 'warranty-group' }],
      complaint_group_customers: { ' conversation-1 ': ' KH001 ' },
      chat_memory_issue_alerts: false,
      chat_memory_issue_zalo_recipient: { kind: 'none' },
      internal_work_alerts: {
        enabled: true, default_group_id: 'legacy-default', default_personal_zalo_group_id: '900',
        streams: [{ name: ' Kho ', description: ' Soạn hàng ', group_id: 'legacy-kho', personal_zalo_group_id: '901', staff_id: 'staff-kho' }, { name: ' ' }],
      },
    })
    expect(personalZaloGroupSettingsPatch(settings)).toEqual({
      campaign_alerts_enabled: false, campaign_alert_group_id: '', campaign_alert_outputs: [],
      personal_zalo_notification_groups: [],
      personal_zalo_handover_group_id: '',
      personal_zalo_group_reply_enabled: true,
      group_assistant_mode: true,
      group_staff_call_only: true,
      group_bot_names: 'Bull;bot',
      handover_alert_group_id: 'staff-group',
      personal_zalo_handover_staff_id: '',
      staff_request_zalo_recipient: { kind: 'staff', id: 'staff-person' },
      ai_failure_alerts_enabled: false,
      ai_failure_handover_enabled: true,
      ai_failure_alert_outputs: [{ type: 'telegram', bot_token: 't', chat_id: '1' }],
      ai_failure_zalo_recipient: { kind: 'group', id: 'ai-team' },
      chat_memory_profile_in_prompt: true,
      complaint_cases: true,
      complaint_resolved_days: 30,
      complaint_fallback_group_id: '',
      complaint_fallback_personal_zalo_group_id: 'fallback-personal',
      complaint_streams: [{ key: 'bao_hanh', name: 'Bảo hành', description: 'Hàng lỗi', alert_group_id: 'warranty-group' }],
      complaint_group_customers: { 'conversation-1': 'KH001' },
      chat_memory_issue_alerts: false,
      chat_memory_issue_zalo_recipient: { kind: 'none' },
      internal_work_alerts: {
        enabled: true, notify_assignee: true, also_group: false, include_handover: false,
        default_group_id: '', default_personal_zalo_group_id: '900', default_staff_id: '',
        streams: [{ key: 'kho', name: 'Kho', description: 'Soạn hàng', group_id: '', personal_zalo_group_id: '901', staff_id: 'staff-kho' }],
      },
    })

    expect(readComplaintGroupCustomers({ ' group ': ' KH001 ', invalid: 123, ' ': 'KH002' })).toEqual({ group: 'KH001' })
  })

  it('preserves the staff-only preference while assistant mode is off', () => {
    const settings = readPersonalZaloGroupSettings({
      group_assistant_mode: false,
      group_staff_call_only: true,
    })

    expect(personalZaloGroupSettingsPatch(settings)).toMatchObject({
      group_assistant_mode: false,
      group_staff_call_only: true,
    })
  })

  it('offers only active internal groups linked to a Zalo OA', () => {
    const options = personalZaloHandoverGroupOptions([
      { id: 'staff', name: 'Điều phối', zalo_group_id: '100', channel: { channel_type: 'zalo_oa', is_active: true, name: 'BBI OA' } },
      { id: 'customer', name: 'Khách A', zalo_group_id: '101', customer_codes: ['A'], channel: { channel_type: 'zalo_oa', is_active: true } },
      { id: 'personal', name: 'Cá nhân', zalo_group_id: '102', channel: { channel_type: 'personal_zalo_import', is_active: true } },
      { id: 'inactive', name: 'OA tắt', zalo_group_id: '103', channel: { channel_type: 'zalo_oa', is_active: false } },
      { id: 'unlinked', name: 'Chưa liên kết', channel: { channel_type: 'zalo_oa', is_active: true } },
    ])

    expect(options).toEqual([{ title: 'Điều phối · BBI OA', value: 'staff' }])
  })

  it('shares internal CRM group filtering across OA and personal channel settings', () => {
    const groups = [
      { id: 'current', name: 'Kho OA', channel_id: 'oa1', zalo_group_id: '100' },
      { id: 'unbound', name: 'Điều phối', channel_id: '', zalo_group_id: '101' },
      { id: 'other', name: 'OA khác', channel_id: 'oa2', zalo_group_id: '102' },
      { id: 'owner', name: 'Có chủ nhóm', channel_id: 'oa1', zalo_group_id: '103', owner_count: 1 },
      { id: 'customer', name: 'Khách hàng', channel_id: 'oa1', zalo_group_id: '104', customer_code: 'KH01' },
      { id: 'personal-crm', name: 'Nhóm cá nhân', channel_id: 'personal', zalo_group_id: '105', channel: { channel_type: 'personal_zalo_import', is_active: true } },
      { id: 'active-oa', name: 'Nhóm OA', channel_id: 'oa1', zalo_group_id: '106', channel: { channel_type: 'zalo_oa', is_active: true } },
    ]

    expect(internalZaloGroupOptions(groups, 'zalo_oa', 'oa1').map(option => option.value)).toEqual([
      'current', 'unbound', 'personal-crm', 'active-oa',
    ])
    expect(internalZaloGroupOptions(groups, 'personal_zalo_import', 'personal')).toEqual([
      { title: 'Nhóm cá nhân', value: 'personal-crm' },
      { title: 'Nhóm OA', value: 'active-oa' },
    ])
  })

  it('offers active whitelist staff tied to an active OA', () => {
    expect(personalZaloHandoverStaffOptions([
      { id: 's1', name: 'An', zalo_user_id: '123', status: 'active', channel_id: 'oa1', channel: { channel_type: 'zalo_oa', is_active: true } },
      { id: 's2', name: 'Bình', zalo_user_id: '456', status: 'pending', channel_id: 'oa1', channel: { channel_type: 'zalo_oa', is_active: true } },
      { id: 's3', name: 'Chi', zalo_user_id: '789', status: 'active', channel_id: 'oa2', channel: { channel_type: 'zalo_oa', is_active: true } },
      { id: 'global', name: 'Dũng', zalo_user_id: '999', status: 'active', channel_id: '' },
    ], ['oa1'])).toEqual([
      { title: 'An · 123', value: 's1' },
      { title: 'Dũng · 999', value: 'global' },
    ])
  })

  it('offers staff tied to the current active personal Zalo channel', () => {
    expect(personalZaloHandoverStaffOptions([
      { id: 'oa', name: 'An', zalo_user_id: '123', status: 'active', channel_id: 'oa1', channel: { channel_type: 'zalo_oa', is_active: true, name: 'OA' } },
      { id: 'personal', name: 'Bình', zalo_user_id: '456', status: 'active', channel_id: 'personal1', channel: { channel_type: 'personal_zalo_import', is_active: true, name: 'Zalo Bình' } },
      { id: 'other', name: 'Chi', zalo_user_id: '789', status: 'active', channel_id: 'personal2', channel: { channel_type: 'personal_zalo_import', is_active: true, name: 'Zalo Chi' } },
    ], ['oa1'], ['personal1'])).toEqual([
      { title: 'An · 123 · OA', value: 'oa' },
      { title: 'Bình · 456 · Zalo Bình', value: 'personal' },
    ])
  })
})
