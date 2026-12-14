<template>
  <details v-if="codes.length > 1 || possiblyTruncated" class="event-codes">
    <summary :aria-label="summaryLabel">
      <span class="first-code">{{ codes[0] }}</span>
      <span class="count-badge" aria-hidden="true">{{ possiblyTruncated ? '…' : `+${codes.length - 1}` }}</span>
    </summary>
    <ul v-if="codes.length > 1" class="more-codes" role="list" :aria-label="label">
      <li v-for="code in codes.slice(1)" :key="code">{{ code }}</li>
    </ul>
    <p v-if="possiblyTruncated" class="saved-codes-note">Lịch sử cũ có thể thiếu mã.</p>
  </details>
  <span v-else class="first-code">{{ codes[0] }}</span>
</template>

<script setup lang="ts">
import { computed } from 'vue'

const props = defineProps<{ codes: string[]; label: string; possiblyTruncated?: boolean }>()
const summaryLabel = computed(() => props.possiblyTruncated
  ? `${props.codes[0]}, xem ${props.label} đã lưu`
  : `${props.codes[0]}, xem thêm ${props.codes.length - 1} ${props.label}`)
</script>

<style scoped>
.event-codes {
  min-width: 0;
  max-width: 100%;
}

.event-codes summary {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 4px;
  width: fit-content;
  max-width: 100%;
  min-height: 24px;
  cursor: pointer;
  list-style: none;
  border-radius: 4px;
}

.event-codes summary::-webkit-details-marker {
  display: none;
}

.event-codes summary:focus-visible {
  outline: 2px solid rgb(var(--v-theme-primary));
  outline-offset: 2px;
}

.first-code, .more-codes li {
  min-width: 0;
  overflow-wrap: anywhere;
}

.count-badge {
  padding: 1px 6px;
  border-radius: 10px;
  background: rgba(var(--v-theme-primary), 0.12);
  color: rgb(var(--v-theme-primary));
  font-size: 0.7rem;
  font-weight: 600;
  white-space: nowrap;
}

.more-codes {
  display: flex;
  flex-wrap: wrap;
  gap: 3px 5px;
  margin: 2px 0 1px;
  padding: 0;
  list-style: none;
  font-size: 0.75rem;
  font-weight: 500;
}

.more-codes li {
  padding: 1px 5px;
  border-radius: 4px;
  background: rgba(var(--v-theme-on-surface), 0.07);
}

.saved-codes-note {
  margin-top: 3px;
  font-size: 0.7rem;
  font-weight: 400;
}
</style>
