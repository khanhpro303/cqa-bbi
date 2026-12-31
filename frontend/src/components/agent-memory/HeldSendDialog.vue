<template>
  <v-dialog :model-value="modelValue" max-width="460" @update:model-value="open => emit('update:modelValue', open)">
    <v-card class="cqa-dialog">
      <v-card-title class="text-wrap"><v-icon color="warning" aria-hidden="true">mdi-hand-back-left-outline</v-icon>{{ $t('amem_held_title') }}</v-card-title>
      <v-card-text>
        <div>{{ $t('amem_held_text', { what }) }}</div>
        <div class="text-medium-emphasis mt-2">{{ $t('amem_held_where') }}</div>
      </v-card-text>
      <v-card-actions>
        <v-spacer />
        <v-btn variant="text" @click="emit('update:modelValue', false)">{{ $t('cancel') }}</v-btn>
        <v-btn color="warning" variant="flat" data-testid="held-send" @click="send">{{ $t('amem_held_send') }}</v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>

<script setup lang="ts">
/** Asks before a person sends what the AI held because of what it was taught, in every feature that sends by itself. */
defineProps<{
  modelValue: boolean
  /** The messages it holds, as the start of a sentence. */
  what: string
}>()
const emit = defineEmits<{ (e: 'update:modelValue', open: boolean): void; (e: 'send'): void }>()

function send() {
  emit('send') // first: closing forgets what was asked about
  emit('update:modelValue', false)
}
</script>
