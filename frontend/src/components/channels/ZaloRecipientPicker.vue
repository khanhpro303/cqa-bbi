<template>
  <v-select
    :model-value="selected"
    :items="items"
    :loading="loading"
    :label="t(labelKey)"
    :hint="hint"
    persistent-hint
    density="compact"
    :data-testid="testId"
    @update:model-value="select"
  >
    <template v-if="chosenStaff" #prepend-inner>
      <IdentityAvatar :name="chosenStaff.name" :src="chosenStaff.avatar" size="24" class="mr-1" />
    </template>
    <template #item="{ props: row, item }">
      <UserListItem v-if="item.staff" v-bind="row" :user="item.staff" />
      <v-list-item v-else v-bind="row" />
    </template>
  </v-select>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import IdentityAvatar from './IdentityAvatar.vue'
import UserListItem, { type UserOption } from '../users/UserListItem.vue'
import {
  zaloRecipientFromValue,
  zaloRecipientValue,
  type ZaloRecipient,
} from './zaloRecipient'

interface RecipientOption {
  title: string
  value: string
}

const props = defineProps<{
  groupOptions: RecipientOption[]
  staffOptions: UserOption[]
  loading?: boolean
  loadFailed?: boolean
  labelKey: string
  testId?: string
  hintKey?: string
}>()
const model = defineModel<ZaloRecipient>({ required: true })
const { t } = useI18n()

const selected = computed(() => zaloRecipientValue(model.value))
const hint = computed(() => {
  if (props.loadFailed) return t('zalo_event_recipient_load_failed')
  return props.hintKey ? t(props.hintKey) : undefined
})

const chosenStaff = computed(() => props.staffOptions.find((option) => `staff:${option.value}` === selected.value))

interface RecipientItem extends RecipientOption {
  staff?: UserOption
  props?: { disabled: boolean }
}

const items = computed<RecipientItem[]>(() => {
  const options: RecipientItem[] = [
    { title: t('zalo_event_recipient_inherit'), value: 'inherit' },
    { title: t('zalo_event_recipient_none'), value: 'none' },
    ...props.groupOptions.map((option) => ({
      title: t('zalo_event_recipient_group', { name: option.title }),
      value: `group:${option.value}`,
    })),
    ...props.staffOptions.map((option) => ({
      title: t('zalo_event_recipient_staff', { name: option.title }),
      value: `staff:${option.value}`,
      staff: option,
    })),
  ]
  if (options.some((option) => option.value === selected.value)) return options

  const missingLabel = props.loading
    ? 'loading'
    : props.loadFailed ? 'zalo_event_recipient_unverified' : 'zalo_event_recipient_unavailable'
  return [...options, { title: t(missingLabel), value: selected.value, props: { disabled: true } }]
})

function select(value: string | null) {
  model.value = zaloRecipientFromValue(value)
}
</script>
