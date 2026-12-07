<template>
  <v-autocomplete
    :model-value="selected"
    v-model:search="search"
    :items="items"
    item-title="title"
    item-value="value"
    return-object
    no-filter
    :label="label"
    :hint="hint"
    :persistent-hint="!!hint"
    :error-messages="errorMessages"
    :loading="loading"
    :no-data-text="noDataText"
    :prepend-inner-icon="icon"
    variant="outlined"
    density="compact"
    :data-testid="testid"
    @update:menu="onMenu"
    @update:model-value="onPick"
  />
</template>

<script setup lang="ts">
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useMissionPicker, type PickItem } from './useMissionPicker'

// MissionPicker is the customer, product or product-line box of the sales
// mission forms (missions page and sales test console), so both behave the
// same. The box keeps the item that was picked (return-object): what it
// shows never depends on the list loaded at that moment, so a reloaded list
// or two ERP rows sharing a code cannot turn "S084 - Thuần" into "S084".
const props = withDefaults(defineProps<{
  kind: 'customer' | 'product' | 'line'
  tenantId: string
  modelValue: string
  label: string
  hint?: string
  errorMessages?: string[]
  // seed labels a saved value (editing a mission) before any search.
  seed?: PickItem | null
  icon?: string
  testid?: string
}>(), { hint: '', errorMessages: () => [], seed: null, icon: undefined, testid: undefined })
const emit = defineEmits<{
  'update:modelValue': [v: string]
  pick: [item: PickItem | null]
}>()
const { t } = useI18n()

const { search, items, loading, noDataText, onMenu, seed: seedList, find } = useMissionPicker(
  props.kind, () => `/tenants/${props.tenantId}`, t, () => props.modelValue,
)
const selected = ref<PickItem | null>(null)

// The value can change from outside: a new form, a saved mission, a reset.
watch(() => [props.modelValue, props.seed] as const, ([value, seed]) => {
  if (!value) {
    selected.value = null
    return
  }
  if (selected.value?.value === value) return
  const known = seed?.value === value ? seed : find(value)
  selected.value = known || { title: value, value }
  if (seed?.value === value) seedList(seed)
}, { immediate: true })

function onPick(item: PickItem | string | null) {
  // A typed text that matches no choice is not a pick.
  const picked = item && typeof item === 'object' ? item : null
  selected.value = picked
  emit('update:modelValue', picked?.value || '')
  emit('pick', picked)
}
</script>
