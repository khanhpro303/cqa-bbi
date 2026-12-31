<template>
  <v-dialog :model-value="!!handover" max-width="480" @update:model-value="open => { if (!open) emit('answer', null) }">
    <v-card class="cqa-dialog" data-testid="whitelist-handover">
      <v-card-title class="text-wrap">{{ $t('users_whitelist_handover_title', { name: handover?.zalo }) }}</v-card-title>
      <v-card-text>{{ $t('users_whitelist_handover_text', { name: handover?.zalo, count: handover?.taught, user: handover?.user }) }}</v-card-text>
      <v-card-actions class="flex-wrap ga-2">
        <v-btn variant="text" @click="emit('answer', null)">{{ $t('cancel') }}</v-btn>
        <v-spacer />
        <v-btn variant="tonal" @click="emit('answer', false)">{{ $t('users_whitelist_handover_new') }}</v-btn>
        <v-btn color="teal" variant="flat" @click="emit('answer', true)">{{ $t('users_whitelist_handover_same') }}</v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>

<script setup lang="ts">
import type { WhitelistHandover } from '../../composables/useWhitelistLink'

/** Who uses a Zalo now, when somebody taught the AI on it before (useWhitelistLink). */
defineProps<{ handover: WhitelistHandover | null }>()
const emit = defineEmits<{ (e: 'answer', same: boolean | null): void }>()
</script>
