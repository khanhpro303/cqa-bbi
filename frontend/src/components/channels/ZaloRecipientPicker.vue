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
  />
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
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
  staffOptions: RecipientOption[]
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

const items = computed(() => {
  const options = [
    { title: t('zalo_event_recipient_inherit'), value: 'inherit' },
    { title: t('zalo_event_recipient_none'), value: 'none' },
    ...props.groupOptions.map((option) => ({
      title: t('zalo_event_recipient_group', { name: option.title }),
      value: `group:${option.value}`,
    })),
    ...props.staffOptions.map((option) => ({
      title: t('zalo_event_recipient_staff', { name: option.title }),
      value: `staff:${option.value}`,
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
