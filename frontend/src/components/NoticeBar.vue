<!--
  One line over the page that says what waits for the person, with the way to it on the same
  line. It shows on every page, so it stays low: on a phone the words may take a second line
  and the button says only the verb. A button gives both of its texts, `.cqa-notice-long` and
  `.cqa-notice-short`, and the full one as its label. The look is in styles/surfaces.css.
-->
<template>
  <div class="cqa-notice" :class="{ 'has-many': many }" role="alert">
    <div class="cqa-notice__row">
      <v-icon :key="count" class="cqa-notice__bell" size="20" aria-hidden="true">mdi-bell-ring</v-icon>
      <slot name="lead" />
      <span class="cqa-notice__words">{{ text }}</span>
      <div class="cqa-notice__ways"><slot /></div>
    </div>
  </div>
</template>

<script setup lang="ts">
defineProps<{
  text: string
  /** How many wait: the bell rings anew when it changes. */
  count: number
  /** Several ways: on a phone they get a line of their own and move sideways. */
  many?: boolean
}>()
</script>
