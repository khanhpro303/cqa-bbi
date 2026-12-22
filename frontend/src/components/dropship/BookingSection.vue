<template>
  <section class="booking-section" :class="{ 'booking-section--done': done }" :aria-labelledby="headingId" tabindex="-1">
    <header class="booking-section__head">
      <span class="booking-section__step" aria-hidden="true">
        <v-icon v-if="done" size="16">mdi-check-bold</v-icon>
        <template v-else>{{ step }}</template>
      </span>
      <div class="booking-section__title">
        <h2 :id="headingId" class="booking-section__name">
          <v-icon v-if="icon" size="18" class="booking-section__icon">{{ icon }}</v-icon>{{ title }}
        </h2>
        <p v-if="subtitle" class="booking-section__subtitle">{{ subtitle }}</p>
      </div>
      <div v-if="$slots.actions" class="booking-section__actions">
        <slot name="actions" />
      </div>
    </header>
    <div class="booking-section__body">
      <slot />
    </div>
  </section>
</template>

<script setup lang="ts">
import { useId } from 'vue'

// One step of the booking form, numbered like a delivery app's checkout:
// the number turns into a check once the step has what booking needs.
defineProps<{ step: number; title: string; subtitle?: string; icon?: string; done?: boolean }>()
const headingId = `booking-step-${useId()}`
</script>

<style scoped>
.booking-section {
  --step: rgba(var(--v-theme-on-surface), 0.55);
  /* Clears the mobile app bar when a summary link scrolls a step in. */
  scroll-margin-top: 64px;
  padding: 16px 18px 6px;
  border: 1px solid rgba(var(--v-theme-on-surface), 0.1);
  border-radius: 16px;
  background: rgb(var(--v-theme-surface));
  transition: border-color 0.2s ease, box-shadow 0.2s ease;
}

.booking-section:focus {
  outline: none;
}

.booking-section:focus-within {
  border-color: rgba(var(--v-theme-primary), 0.5);
  box-shadow: 0 10px 28px rgba(15, 23, 42, 0.08);
}

.booking-section--done {
  --step: rgb(var(--v-theme-success));
}

.booking-section__head {
  display: grid;
  grid-template-columns: auto minmax(0, 1fr) auto;
  align-items: center;
  gap: 12px;
  margin-bottom: 14px;
}

.booking-section__step {
  display: grid;
  place-items: center;
  width: 30px;
  height: 30px;
  border-radius: 10px;
  background: color-mix(in srgb, var(--step) 14%, transparent);
  color: var(--step);
  font-size: 0.9rem;
  font-weight: 800;
  font-variant-numeric: tabular-nums;
  transition: background-color 0.2s ease, color 0.2s ease;
}

.booking-section__title {
  min-width: 0;
}

.booking-section__name {
  display: flex;
  align-items: center;
  gap: 6px;
  margin: 0;
  font-size: 1rem;
  font-weight: 700;
  line-height: 1.3;
}

.booking-section__icon {
  color: rgba(var(--v-theme-on-surface), 0.55);
}

.booking-section__subtitle {
  margin: 2px 0 0;
  color: rgba(var(--v-theme-on-surface), 0.62);
  font-size: 0.8rem;
}

.booking-section__actions {
  display: flex;
  align-items: center;
  gap: 8px;
}

@media (max-width: 600px) {
  .booking-section {
    padding: 14px 14px 4px;
  }

  .booking-section__head {
    grid-template-columns: auto minmax(0, 1fr);
  }

  .booking-section__actions {
    grid-column: 1 / -1;
  }
}

@media (prefers-reduced-motion: reduce) {
  .booking-section,
  .booking-section__step {
    transition: none;
  }
}
</style>
