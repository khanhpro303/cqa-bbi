<template>
  <thead role="rowgroup">
    <tr role="row">
      <th v-for="(label, key) in columns" :key="key" scope="col" role="columnheader" :aria-sort="sort?.column === key ? sort.direction : undefined">
        <button type="button" @click="$emit('sort', String(key))">
          <span>{{ label }}</span>
          <span class="sort-arrow" aria-hidden="true">{{ sort?.column === key ? (sort.direction === 'ascending' ? '↑' : '↓') : '↕' }}</span>
        </button>
      </th>
    </tr>
  </thead>
</template>

<script setup lang="ts">
import type { TableSort } from '../utils/recommend-job'

defineProps<{ columns: Record<string, string>; sort: TableSort | null }>()
defineEmits<{ sort: [column: string] }>()
</script>

<style scoped>
th { padding: 0; text-align: left; }
button {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 4px;
  width: 100%;
  min-height: 44px;
  padding: 8px;
  color: inherit;
  font: inherit;
  text-align: left;
  overflow-wrap: anywhere;
  cursor: pointer;
}
button:hover, th[aria-sort] button { color: rgb(var(--v-theme-primary)); }
button:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: -2px; }
.sort-arrow { flex: none; opacity: .65; }
th[aria-sort] .sort-arrow { opacity: 1; }
</style>
