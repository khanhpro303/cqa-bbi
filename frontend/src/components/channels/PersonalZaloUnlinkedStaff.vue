<template>
  <section v-if="people.length || waiting.length" class="unlinked" :aria-labelledby="headingId" data-testid="unlinked-staff">
    <template v-if="people.length">
      <h3 :id="headingId" class="unlinked-heading">{{ $t('personal_zalo_unlinked_title', { count: people.length }) }}</h3>
      <p class="unlinked-hint">{{ $t('personal_zalo_unlinked_hint') }}</p>
      <ul class="unlinked-list">
        <li v-for="person in people" :key="person.key">
          <button type="button" class="unlinked-person" :disabled="disabled"
            :aria-label="$t('personal_zalo_unlinked_link', { name: person.name })" @click="$emit('pick', person.id)">
            <IdentityAvatar size="28" :name="person.name" :src="person.avatar" :customer="false" />
            <span>{{ person.name }}</span>
            <v-icon size="16" aria-hidden="true">mdi-link-variant-plus</v-icon>
          </button>
        </li>
      </ul>
    </template>
    <h3 v-else :id="headingId" class="unlinked-heading">{{ $t('personal_zalo_unlinked_only_waiting') }}</h3>
    <p v-if="waiting.length" class="unlinked-hint" data-testid="waiting-staff">
      {{ $t('personal_zalo_unlinked_waiting', { names: waiting.map((person) => person.name).join(', ') }) }}
    </p>
  </section>
</template>

<script setup lang="ts">
import { computed, useId } from 'vue'
import IdentityAvatar from './IdentityAvatar.vue'
import { unlinkedStaff, type StaffLink, type StaffOption } from './unlinkedStaff'

const props = defineProps<{ staff: StaffOption[]; links: StaffLink[]; disabled?: boolean }>()
defineEmits<{ pick: [id: string] }>()

const headingId = useId()
const split = computed(() => unlinkedStaff(props.staff, props.links))
const people = computed(() => split.value.unlinked)
const waiting = computed(() => split.value.waiting)
</script>

<style scoped>
.unlinked { margin-top: 16px; }
.unlinked-heading { margin: 0; font-size: .9375rem; font-weight: 620; line-height: 1.4; }
.unlinked-hint { margin: 4px 0 0; color: var(--cqa-muted); font-size: .8125rem; line-height: 1.5; overflow-wrap: anywhere; }
.unlinked-list { display: flex; flex-wrap: wrap; gap: 8px; margin: 10px 0 0; padding: 0; list-style: none; }
.unlinked-list li { min-width: 0; max-width: 100%; }
.unlinked-list + .unlinked-hint { margin-top: 10px; }
.unlinked-person {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  max-width: 100%;
  min-height: 40px;
  padding: 5px 12px 5px 6px;
  border: 1px solid var(--cqa-line);
  border-radius: 24px;
  background: rgb(var(--v-theme-surface));
  color: inherit;
  font: inherit;
  font-size: .875rem;
  cursor: pointer;
}
.unlinked-person span:not(.profile-avatar) { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.unlinked-person .v-icon { flex: none; color: rgb(var(--v-theme-primary)); }
.unlinked-person:hover:not(:disabled) { border-color: rgb(var(--v-theme-primary)); }
.unlinked-person:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: 2px; }
.unlinked-person:disabled { cursor: default; opacity: .6; }
@media (pointer: coarse) { .unlinked-person { min-height: 44px; } }
</style>
