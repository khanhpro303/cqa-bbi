import { onMounted, ref, type Ref } from 'vue'
import api from '../../api'
import type { UserOption } from '../users/UserListItem.vue'
import type { Channel } from '../../stores/channels'
import {
  isInternalGroup,
  personalZaloHandoverGroupOptions,
  personalZaloHandoverStaffOptions,
  type PersonalZaloHandoverGroup,
  type PersonalZaloHandoverStaff,
} from './personalZaloGroupSettings'

export interface ZaloRecipientOption {
  title: string
  value: string
}

export function useZaloRecipientOptions(tenantId: Ref<string>, channelId?: Ref<string>) {
  const groupOptions = ref<ZaloRecipientOption[]>([])
  const defaultGroupOptions = ref<ZaloRecipientOption[]>([])
  const staffOptions = ref<UserOption[]>([])
  const staffRequestOptions = ref<UserOption[]>([])
  const staffRequestGroupOptions = ref<ZaloRecipientOption[]>([])
  const loading = ref(true)
  const loadFailed = ref(false)

  onMounted(async () => {
    const loadGroups = api.get<PersonalZaloHandoverGroup[]>(`/tenants/${tenantId.value}/crm/groups`)
      .then(({ data: groups }) => {
        const groupList = Array.isArray(groups) ? groups : []
        const internalGroups = groupList.filter(isInternalGroup)
        groupOptions.value = personalZaloHandoverGroupOptions(internalGroups, true)
        staffRequestGroupOptions.value = personalZaloHandoverGroupOptions(internalGroups, true)
        defaultGroupOptions.value = channelId
          ? internalGroups
            .filter((group) => group.id && group.zalo_group_id &&
              (!group.channel_id || group.channel_id === channelId.value))
            .map((group) => ({ title: String(group.name || ''), value: String(group.id) }))
          : groupOptions.value
      })
      .catch(() => {
        loadFailed.value = true
        groupOptions.value = []
        staffRequestGroupOptions.value = []
        defaultGroupOptions.value = []
      })

    const loadStaff = Promise.all([
      api.get<PersonalZaloHandoverStaff[]>(`/tenants/${tenantId.value}/zalo-whitelist`),
      api.get<Channel[]>(`/tenants/${tenantId.value}/channels`),
    ])
      .then(([{ data: staff }, { data: channels }]) => {
        const active = channels.filter((channel) => channel.is_active)
        const oaIDs = active.filter((channel) => channel.channel_type === 'zalo_oa').map((channel) => channel.id)
        const personalIDs = active.filter((channel) => channel.channel_type === 'personal_zalo_import').map((channel) => channel.id)
        const staffList = Array.isArray(staff) ? staff : []
        staffOptions.value = personalZaloHandoverStaffOptions(staffList, oaIDs, personalIDs)
        staffRequestOptions.value = personalZaloHandoverStaffOptions(staffList, oaIDs, personalIDs)
      })
      .catch(() => {
        loadFailed.value = true
        staffOptions.value = []
        staffRequestOptions.value = []
      })

    await Promise.allSettled([loadGroups, loadStaff])
    loading.value = false
  })

  return { groupOptions, defaultGroupOptions, staffOptions, staffRequestOptions, staffRequestGroupOptions, loading, loadFailed }
}
