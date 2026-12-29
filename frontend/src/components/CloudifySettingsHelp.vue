<template>
  <v-dialog
    location-strategy="connected"
    location="bottom start"
    origin="top start"
    :offset="6"
    :scrim="false"
    width="420"
    max-width="calc(100vw - 32px)"
    :aria-labelledby="titleId"
  >
    <template #activator="{ props: activator }">
      <v-btn
        v-bind="activator"
        icon="mdi-information-outline"
        variant="text"
        size="x-small"
        :aria-label="`Thông tin về ${title}`"
      />
    </template>
    <template #default="{ isActive }">
      <v-card class="pa-3" elevation="8">
        <div class="d-flex align-center justify-space-between ga-2 mb-1">
          <h4 :id="titleId" class="text-subtitle-2">{{ title }}</h4>
          <v-btn icon="mdi-close" variant="text" size="x-small" aria-label="Đóng thông tin" @click="isActive.value = false" />
        </div>
        <div class="settings-help-copy"><slot /></div>
      </v-card>
    </template>
  </v-dialog>
</template>

<script setup lang="ts">
import { useId } from 'vue'

defineProps<{ title: string }>()
const titleId = useId()
</script>

<style scoped>
h4 { margin: 0; }
.settings-help-copy :deep(p) { margin-top: 0; }
.settings-help-copy {
  font-size: 0.875rem;
  line-height: 1.45;
}
</style>
