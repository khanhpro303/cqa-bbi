<!-- Who may be answered from a document: two choices, each with what it means. -->
<template>
  <ChoiceCards v-model="audience" :label="$t('kb_col_audience')" :disabled="disabled"
    :options="options.map(option => ({ ...option, title: $t(`kb_audience_${option.value}`), hint: $t(`kb_audience_${option.value}_hint`) }))" />
</template>

<script setup lang="ts">
import ChoiceCards from './ChoiceCards.vue'

defineProps<{ disabled?: boolean }>()
const audience = defineModel<'public' | 'internal'>({ required: true })

const options = [
  { value: 'public', icon: 'mdi-account-group-outline' },
  { value: 'internal', icon: 'mdi-shield-account-outline' },
] as const
</script>
