<template>
  <div class="cqa-mobile-filters" :class="{ 'cqa-mobile-filters--open': open }">
    <!-- Phones only (CSS): one button that opens the filter block, with how many are on -->
    <v-btn
      class="cqa-mobile-filters__toggle text-none"
      variant="tonal"
      block
      :prepend-icon="open ? 'mdi-filter-variant-minus' : 'mdi-filter-variant'"
      :append-icon="open ? 'mdi-chevron-up' : 'mdi-chevron-down'"
      :aria-expanded="open"
      data-testid="mobile-filters-toggle"
      @click="open = !open"
    >
      {{ label || t('filter') }}<template v-if="activeCount > 0"> · {{ activeCount }}</template>
    </v-btn>
    <div class="cqa-mobile-filters__body">
      <slot />
    </div>
  </div>
</template>

<script setup lang="ts">
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'

withDefaults(defineProps<{ activeCount?: number; label?: string }>(), { activeCount: 0, label: '' })
const { t } = useI18n()
const open = ref(false)
</script>

<style scoped>
.cqa-mobile-filters__toggle { display: none; margin-bottom: 12px; }
@media (max-width: 599.98px) {
  .cqa-mobile-filters__toggle { display: flex; }
  .cqa-mobile-filters:not(.cqa-mobile-filters--open) .cqa-mobile-filters__body { display: none; }
}
</style>
