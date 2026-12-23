<!--
  A page split into sections: a grouped menu beside the content, or one select
  when the page is too narrow for both. The open section lives in the URL query,
  so each menu item is a real link. Used by Settings and AI Engines.
-->
<template>
  <div ref="root" class="section-page">
    <header class="section-header">
      <div class="min-w-0">
        <h1 class="text-h5 font-weight-bold">{{ title }}</h1>
        <p class="text-body-2 text-medium-emphasis">{{ description }}</p>
      </div>
      <slot name="actions" />
    </header>

    <div class="section-layout">
      <v-card tag="nav" class="section-nav" :aria-label="title" data-guide="section-menu">
        <v-list nav density="compact" prepend-gap="12" bg-color="transparent">
          <template v-for="group in visibleGroups" :key="group.title">
            <v-list-subheader>{{ group.title }}</v-list-subheader>
            <v-list-item
              v-for="item in group.items"
              :key="item.key"
              :to="linkTo(item.key)"
              replace
              :active="item.key === active"
              :aria-current="item.key === active ? 'page' : undefined"
              :prepend-icon="item.icon"
              :title="item.title"
              rounded="lg"
              color="primary"
              :data-testid="`section-nav-${item.key}`"
            />
          </template>
        </v-list>
      </v-card>
      <v-select
        class="section-select"
        :model-value="active"
        :items="selectItems"
        :label="t('page_section')"
        :prepend-inner-icon="activeIcon"
        bg-color="surface"
        hide-details
        data-testid="section-select"
        data-guide="section-menu"
        @update:model-value="key => router.replace(linkTo(key))"
      >
        <template #subheader="{ props: item }"><v-list-subheader :title="String(item.heading)" /></template>
      </v-select>

      <div class="section-content" data-guide="settings-section"><slot /></div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'

export interface SectionGroup {
  title: string
  items: { key: string; title: string; icon: string }[]
}

const props = defineProps<{
  title: string
  description: string
  groups: SectionGroup[]
  /** Key of the open section. */
  active?: string
  /** Query parameter that holds the open section. */
  param: string
}>()

const { t } = useI18n()
const route = useRoute()
const router = useRouter()
const root = ref<HTMLElement | null>(null)

// A group the user may not see any item of has no heading either.
const visibleGroups = computed(() => props.groups.filter(group => group.items.length))
// Typing a letter in v-select picks the first item whose own title matches, headings
// included. A heading has no title of its own, so only sections can be picked.
const selectItems = computed(() => visibleGroups.value.flatMap(group => [
  { type: 'subheader', title: '', heading: group.title },
  ...group.items.map(item => ({ title: item.title, value: item.key, props: { prependIcon: item.icon, prependGap: 12 } })),
]))
const activeIcon = computed(() => visibleGroups.value.flatMap(group => group.items).find(item => item.key === props.active)?.icon)

function linkTo(key: string) {
  return { query: { ...route.query, [props.param]: key }, hash: route.hash }
}

// The menu follows the scroll, so a section can be opened from far down the
// previous one. Start the new one at its top.
watch(() => props.active, () => {
  if (root.value && root.value.getBoundingClientRect().top < 0) root.value.scrollIntoView()
}, { flush: 'post' })
</script>

<style scoped>
.section-page {
  container: section-page / inline-size;
  max-width: 1440px;
  margin-inline: auto;
  scroll-margin-top: calc(var(--v-layout-top, 0px) + 16px);
}
.section-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 12px;
  margin-bottom: 16px;
}
.section-header h1 { margin: 0; }
.section-header p { margin: 4px 0 0; }
.section-layout { display: grid; gap: 16px; }
.section-content { min-width: 0; }

/* The menu and the cards beside it share one surface. */
.section-nav,
.section-content :deep(.v-card:not(.v-card .v-card)) {
  border: 1px solid var(--cqa-line);
  border-radius: var(--cqa-radius);
  box-shadow: var(--cqa-shadow-float) !important;
}

.section-nav { display: none; }
.section-nav :deep(.v-list) { padding: 8px 12px 12px; }
.section-nav :deep(.v-list-subheader) {
  padding-inline: 12px;
  font-weight: 600;
  color: var(--cqa-muted);
}
.section-nav :deep(.v-list-item + .v-list-subheader) { margin-top: 12px; }
.section-nav :deep(.v-list-item) { padding-inline: 12px; }
.section-nav :deep(.v-list-item-title) { font-size: 0.875rem; line-height: 1.25rem; }
.section-nav :deep(.v-list-item__prepend > .v-icon) { font-size: 20px; }

/* Measured on the page, not the window: the app sidebar can be open or folded. */
@container section-page (min-width: 700px) {
  .section-header { margin-bottom: 24px; }
  .section-layout { grid-template-columns: 240px minmax(0, 1fr); gap: 24px; align-items: start; }
  .section-select { display: none; }
  .section-nav {
    display: block;
    position: sticky;
    top: calc(var(--v-layout-top, 0px) + 24px);
    max-height: calc(100dvh - var(--v-layout-top, 0px) - 48px);
    overflow-y: auto;
  }
}
</style>
