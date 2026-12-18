import { expect, it } from 'vitest'
import { readPersonalZaloGroupSettings, personalZaloGroupSettingsPatch } from '../components/channels/personalZaloGroupSettings'

it('keeps personal job confirmations independent from campaign alerts', () => {
  const settings = readPersonalZaloGroupSettings({
    campaign_alerts_enabled: true, campaign_alert_group_id: '321',
    campaign_alert_outputs: [{ type: 'telegram', route_id: 'route' }],
    personal_zalo_notification_groups: ['123'],
  })
  expect(personalZaloGroupSettingsPatch(settings)).toMatchObject({
    campaign_alert_group_id: '321', campaign_alert_outputs: [{ type: 'telegram', route_id: 'route' }],
    personal_zalo_notification_groups: ['123'],
  })
  settings.campaign_alerts_enabled = false
  expect(personalZaloGroupSettingsPatch(settings)).toMatchObject({
    campaign_alert_group_id: '', campaign_alert_outputs: [], personal_zalo_notification_groups: ['123'],
  })
})
