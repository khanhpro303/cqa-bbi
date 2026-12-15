import { onMounted, ref, type Ref } from 'vue'
import api from '../../api'
import type { Channel } from '../../stores/channels'
import {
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
  const staffOptions = ref<ZaloRecipientOption[]>([])
  const loading = ref(true)
  const loadFailed = ref(false)

  onMounted(async () => {
    const loadGroups = api.get<PersonalZaloHandoverGroup[]>(`/tenants/${tenantId.value}/crm/groups`)
      .then(({ data: groups }) => {
        const groupList = Array.isArray(groups) ? groups : []
        groupOptions.value = personalZaloHandoverGroupOptions(groupList.filter((group) => !group.owner_count))
        defaultGroupOptions.value = channelId
          ? groupList
            .filter((group) => group.id && group.zalo_group_id &&
              (!group.channel_id || group.channel_id === channelId.value))
            .map((group) => ({ title: String(group.name || ''), value: String(group.id) }))
          : personalZaloHandoverGroupOptions(groupList)
      })
      .catch(() => {
        loadFailed.value = true
        groupOptions.value = []
        defaultGroupOptions.value = []
      })

    const loadStaff = Promise.all([
      api.get<PersonalZaloHandoverStaff[]>(`/tenants/${tenantId.value}/zalo-whitelist`),
      api.get<Channel[]>(`/tenants/${tenantId.value}/channels`),
    ])
      .then(([{ data: staff }, { data: channels }]) => {
        const activeOAChannelIDs = channels
          .filter((channel) => channel.channel_type === 'zalo_oa' && channel.is_active)
          .map((channel) => channel.id)
        staffOptions.value = personalZaloHandoverStaffOptions(Array.isArray(staff) ? staff : [], activeOAChannelIDs)
      })
      .catch(() => {
        loadFailed.value = true
        staffOptions.value = []
      })

    await Promise.allSettled([loadGroups, loadStaff])
    loading.value = false
  })

  return { groupOptions, defaultGroupOptions, staffOptions, loading, loadFailed }
}
