<!-- The first suggestions in the empty chat, where people begin. Nothing to do: one line for who can set it up, or nothing at all. -->
<template>
  <div v-if="store.may && store.first.length" class="welcome-suggestions" data-guide="chat-suggestions" data-testid="welcome-suggestions">
    <SuggestionCard v-for="s in store.first" :key="s.id" :s="s" @go="emit('go', $event)" />
    <button v-if="store.list.length > store.first.length" type="button" class="welcome-suggestions__all" data-testid="suggestions-all" @click="emit('all')">{{ t('wsug_see_all', { n: store.open.length }) }}</button>
  </div>
  <div v-else-if="store.may && store.reading && !store.isSetUp && !later" class="welcome-suggestions welcome-suggestions__setup" data-guide="chat-suggestions" data-testid="welcome-setup">
    <button type="button" @click="emit('all')"><v-icon size="18" color="primary" aria-hidden="true">mdi-calendar-star</v-icon><span><ProviderText :text="t('wsug_invite')" /></span></button>
    <button type="button" :aria-label="t('wsug_later')" :title="t('wsug_later')" @click="putOff"><v-icon size="17">mdi-close</v-icon></button>
  </div>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useWorkSuggestionsStore } from '../../stores/workSuggestions'
import { readLocalStorage, writeLocalStorage } from '../../utils/storage'
import ProviderText from '../ProviderText.vue'
import SuggestionCard from './SuggestionCard.vue'

const emit = defineEmits<{ go: [path: string]; all: [] }>()
const { t } = useI18n()
const store = useWorkSuggestionsStore()

const key = computed(() => `cqa_suggestions_later_${store.tenantId}`)
const putOffNow = ref('')
const later = computed(() => putOffNow.value === key.value || readLocalStorage(key.value) === '1')
function putOff() {
  putOffNow.value = key.value
  writeLocalStorage(key.value, '1')
}
</script>

<style scoped>
.welcome-suggestions { display: grid; gap: 8px; width: 100%; max-width: 460px; margin-top: 18px; }
button { padding: 0; border: 0; background: none; color: inherit; font: inherit; cursor: pointer; }
.welcome-suggestions__all { min-height: 36px; color: var(--chat-link, rgb(var(--v-theme-primary))); font-size: 0.875rem; font-weight: 600; }
.welcome-suggestions__setup { display: flex; align-items: center; gap: 4px; padding: 0 6px 0 14px; border: 1px dashed rgba(var(--v-theme-primary), 0.4); border-radius: 14px; }
.welcome-suggestions__setup button:first-child { display: flex; flex: 1; align-items: center; gap: 10px; min-height: 48px; padding-block: 8px; font-size: 0.875rem; text-align: start; }
.welcome-suggestions__setup button:last-child { display: grid; flex: none; place-items: center; width: 32px; height: 36px; color: var(--cqa-muted); }
button:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: 2px; border-radius: 8px; }
@media (pointer: coarse) { .welcome-suggestions__all { min-height: 44px; } .welcome-suggestions__setup button:last-child { width: 40px; height: 44px; } }
</style>
