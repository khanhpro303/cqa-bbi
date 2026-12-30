<!-- A select of AI vendors, each with its logo beside the name. -->
<template>
  <v-select v-model="provider" :items="items">
    <template #selection="{ item }">
      <div class="d-flex align-center ga-2 text-truncate">
        <AIProviderIcon v-if="item.value" :provider="item.value" :size="18" variant="mark" />
        <span class="text-truncate">{{ item.title }}</span>
      </div>
    </template>
    <template #item="{ props: itemProps, item }">
      <v-list-item v-bind="itemProps" :title="undefined">
        <template v-if="item.value" #prepend>
          <AIProviderIcon :provider="item.value" :size="18" variant="mark" class="mr-3" />
        </template>
        <v-list-item-title>{{ item.title }}</v-list-item-title>
      </v-list-item>
    </template>
  </v-select>
</template>

<script setup lang="ts">
import AIProviderIcon from './AIProviderIcon.vue'

defineProps<{ items: { title: string, value: string }[] }>()
const provider = defineModel<string>()
</script>
