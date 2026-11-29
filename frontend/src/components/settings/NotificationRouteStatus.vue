<template>
  <div class="mb-3">
    <div v-if="failed" class="d-flex align-center flex-wrap ga-2 text-body-2">
      Không tải được trạng thái đường gửi.
      <v-btn variant="text" size="small" @click="$emit('retry')">Thử lại</v-btn>
    </div>
    <div v-else-if="!loading" class="d-flex flex-wrap ga-2 mb-1">
      <v-chip v-for="item in statuses" :key="item.provider" size="small" variant="tonal">
        {{ item.provider }} · {{ item.status }}
      </v-chip>
    </div>
    <router-link class="text-caption" :to="`/${tenantId}/settings?tab=notifications`">Cài đặt → Thông báo</router-link>
  </div>
</template>

<script setup lang="ts">
defineProps<{ tenantId: string; statuses: { provider: string; status: string }[]; loading: boolean; failed: boolean }>()
defineEmits<{ retry: [] }>()
</script>
