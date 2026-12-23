<template>
  <div class="banner-placeholder">
    <svg class="banner-placeholder__scene" viewBox="0 0 1200 240" preserveAspectRatio="xMidYMax slice" aria-hidden="true">
      <circle cx="790" cy="66" r="24" />
      <path d="M0 240V196L190 104 330 176 540 58 800 210 960 132 1200 220V240Z" />
      <path d="M0 240V222L250 168 420 214 660 138 900 226 1040 188 1200 236V240Z" />
    </svg>
    <div class="banner-placeholder__content">
      <v-icon class="banner-placeholder__icon" size="32" aria-hidden="true">mdi-image-outline</v-icon>
      <slot />
    </div>
  </div>
</template>

<style scoped>
/* Stands in for the photos of a company that has none. Drawn in tints of one
   colour, so the parent can recolour it for its own background. */
.banner-placeholder {
  --ink: var(--v-theme-primary);
  position: relative;
  display: grid;
  place-items: center;
  width: 100%;
  height: 100%;
  overflow: hidden;
  background: linear-gradient(120deg, rgba(var(--ink), 0.06), rgba(var(--ink), 0.18));
}
.banner-placeholder__scene {
  position: absolute;
  inset: 0;
  width: 100%;
  height: 100%;
  fill: rgba(var(--ink), 0.12);
}
.banner-placeholder__content {
  position: relative;
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 8px;
  padding: 16px;
  text-align: center;
}
.banner-placeholder__icon { color: rgb(var(--ink)); }
</style>
