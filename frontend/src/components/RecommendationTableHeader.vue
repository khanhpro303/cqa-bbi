<template>
  <thead role="rowgroup">
    <tr role="row">
      <th v-for="(label, key) in columns" :key="key" scope="col" role="columnheader" :aria-sort="sort?.column === key ? sort.direction : undefined">
        <button type="button" class="sort-button" :class="{ 'sort-button-number': numericColumns?.includes(String(key)) }" @click="$emit('sort', String(key))">
          <span>{{ label }}</span>
          <v-icon class="sort-arrow" size="14" aria-hidden="true">{{ sort?.column === key ? (sort.direction === 'ascending' ? 'mdi-chevron-up' : 'mdi-chevron-down') : 'mdi-unfold-more-horizontal' }}</v-icon>
        </button>
      </th>
    </tr>
  </thead>
</template>

<script setup lang="ts">
import type { TableSort } from '../utils/recommend-job'

defineProps<{ columns: Record<string, string>; sort: TableSort | null; numericColumns?: string[] }>()
defineEmits<{ sort: [column: string] }>()
</script>

<style scoped>
th { padding: 0; text-align: left; }
.sort-button {
  appearance: none;
  display: flex;
  align-items: center;
  justify-content: flex-start;
  gap: 4px;
  width: 100%;
  height: 100%;
  min-height: 40px;
  padding: 7px 8px;
  border: 0;
  border-radius: 0;
  background: transparent;
  color: inherit;
  font: inherit;
  line-height: 1.3;
  text-align: left;
  overflow-wrap: anywhere;
  cursor: pointer;
}
.sort-button-number { justify-content: flex-end; text-align: right; }
.sort-button:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: -2px; }
.sort-arrow { flex: none; opacity: .6; }
.sort-button:hover .sort-arrow, .sort-button:focus-visible .sort-arrow { opacity: .85; }
th[aria-sort] .sort-arrow { color: rgb(var(--v-theme-primary)); opacity: 1; }
@container (max-width: 740px) {
  .sort-button-number { justify-content: flex-start; text-align: left; }
}
</style>
