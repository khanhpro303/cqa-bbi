<!--
  The one field to choose people of the workspace, one or `multiple`: each has
  their avatar in the menu and in the field. Everything else (v-model, label,
  hints, variant) goes to the v-autocomplete underneath.
-->
<template>
  <v-autocomplete ref="field" :items="items" item-title="title" item-value="value" :custom-filter="matches" :multiple="multiple" :model-value="modelValue"
    :chips="multiple" :closable-chips="multiple" :clear-on-select="multiple" @update:model-value="pick">
    <template v-if="chosen" #prepend-inner><v-icon v-if="chosen.icon" :icon="chosen.icon" size="20" class="mr-1" /><IdentityAvatar v-else :name="chosen.name" :src="chosen.avatar" size="24" class="mr-1" /></template>
    <template v-if="multiple" #chip="{ props: chip, item }">
      <v-chip v-bind="chip" size="small"><template #prepend><IdentityAvatar :name="item.name" :src="item.avatar" size="18" class="mr-1" /></template>{{ item.title || item }}</v-chip>
    </template>
    <template #item="{ props: row, item }"><UserListItem v-bind="row" :user="item" /></template>
  </v-autocomplete>
</template>

<script setup lang="ts">
import { computed, ref, useAttrs } from 'vue'
import { matchesFoldedSearch } from '../chat-memory/labels'
import IdentityAvatar from '../channels/IdentityAvatar.vue'
import UserListItem, { type UserOption } from './UserListItem.vue'

const props = defineProps<{ items: UserOption[]; modelValue?: string | string[] | null; multiple?: boolean }>()
// The same loose type as v-autocomplete: one id, several, or null when cleared.
const emit = defineEmits<{ 'update:modelValue': [value: any] }>()
const attrs = useAttrs()
// Deleting the text of an autocomplete empties it even without `clearable`: a
// field that must have someone keeps them until another person is picked.
function pick(value: string | string[] | null) {
  if (value === null && attrs.clearable !== '' && !attrs.clearable) return
  emit('update:modelValue', value)
}
const field = ref<{ focus(): void } | null>(null)
defineExpose({ focus: () => field.value?.focus() })

const chosen = computed(() => (props.multiple || !props.modelValue ? undefined : props.items.find(item => item.value === props.modelValue)))
function matches(_value: string, query: string, item?: { raw?: UserOption }): boolean {
  const user = item?.raw ?? (item as unknown as UserOption | undefined)
  return !!user && matchesFoldedSearch(query, [user.title, user.name, user.email, user.role, user.detail])
}
</script>
