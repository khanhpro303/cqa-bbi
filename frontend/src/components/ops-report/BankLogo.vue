<template>
  <img v-if="bank.logo" class="bank-logo" :src="bank.logo" :alt="bank.name" :title="bank.name" />
  <span v-else class="d-inline-flex align-center ga-1"><v-icon size="18">mdi-bank</v-icon>{{ bank.name || 'Ngân hàng' }}</span>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { resolveSePayBank } from '../../utils/sepay-bank'

const props = defineProps<{ gateway: string }>()
const bank = computed(() => resolveSePayBank(props.gateway))
</script>

<style scoped>
.bank-logo { display: block; width: 92px; height: 32px; object-fit: contain; background: white; border-radius: 6px; padding: 3px; }
</style>
