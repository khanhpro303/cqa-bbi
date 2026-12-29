<!--
  The lines of the side menu. On a phone a long menu folds into the kinds of work, one open at a
  time, so all of it fits the screen; it opens on the page the person is at. On a wide screen,
  and for people with few pages, it is one plain list.
-->
<template>
  <v-list density="comfortable" nav data-guide="menu">
    <template v-for="section in sections" :key="section.key">
      <button v-if="section.key" type="button" class="nav-section" :class="{ 'is-open': open === section.key }" :aria-expanded="open === section.key" :data-testid="`nav-section-${section.key}`" @click="open = open === section.key ? '' : section.key">
        <span>{{ t(`nav_section_${section.key}`) }}</span>
        <v-icon size="20" aria-hidden="true">mdi-chevron-down</v-icon>
      </button>
      <template v-if="!section.key || open === section.key">
        <v-list-item
          v-for="item in section.items"
          :key="item.route"
          :to="item.route"
          :exact="item.exact"
          :active="isActive(item)"
          :prepend-icon="item.icon"
          :title="t(item.label)"
          rounded="lg"
          color="primary"
          class="mb-1"
          @click="emit('pick')"
        >
          <v-tooltip v-if="rail" activator="parent" location="end" :text="t(item.label)" />
        </v-list-item>
      </template>
    </template>
  </v-list>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'

export interface NavItem { icon: string; label: string; route: string; exact: boolean; section: '' | 'customers' | 'ai' | 'records' | 'system' }

const props = defineProps<{ items: NavItem[]; path: string; phone: boolean; shown: boolean; rail?: boolean }>()
const emit = defineEmits<{ pick: [] }>()
const { t } = useI18n()

/** As many lines as a small phone shows between the company and the account. */
const PLAIN = 9
const open = ref('')

const isActive = (item: NavItem) => props.path === item.route || (!item.exact && props.path.startsWith(`${item.route}/`))

const sections = computed(() => {
  if (!props.phone || props.items.length <= PLAIN) return [{ key: '', items: props.items }]
  return (['', 'customers', 'ai', 'records', 'system'] as const)
    .map(key => ({ key, items: props.items.filter(item => item.section === key) }))
    .filter(section => section.items.length)
})

// Whatever was unfolded last time, the menu opens on the page the person is at.
watch(() => [props.shown, props.path], () => {
  if (props.shown) open.value = props.items.find(isActive)?.section || 'customers'
}, { immediate: true })
</script>

<style scoped>
.nav-section {
  display: flex;
  align-items: center;
  justify-content: space-between;
  inline-size: 100%;
  min-block-size: 44px;
  margin-block: 2px;
  padding-inline: 12px;
  border: 0;
  border-radius: 8px;
  background: none;
  color: var(--cqa-muted);
  font: inherit;
  font-size: 0.8125rem;
  font-weight: 600;
  text-align: start;
  cursor: pointer;
}
.nav-section.is-open { color: rgb(var(--v-theme-on-surface)); }
.nav-section:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: -2px; }
.nav-section .v-icon { transition: rotate 0.2s ease; }
.nav-section.is-open .v-icon { rotate: 180deg; }
@media (prefers-reduced-motion: reduce) { .nav-section .v-icon { transition: none; } }
</style>
