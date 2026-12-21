<template>
  <ol
    class="shipment-track"
    :class="{
      'shipment-track--labels': labels,
      'shipment-track--stopped': stopped,
      'shipment-track--done': done,
      'shipment-track--moving': moving,
      'shipment-track--problem': problem,
    }"
    :aria-label="ariaLabel"
  >
    <li
      v-for="(phase, index) in track"
      :key="phase.key"
      class="shipment-track__step"
      :class="{ 'is-done': index <= reached, 'is-current': index === reached && !stopped }"
      :aria-current="index === reached && !stopped ? 'step' : undefined"
    >
      <span v-if="index === reached && moving" class="shipment-track__rider">
        <v-icon :size="labels ? 15 : 12">{{ currentIcon }}</v-icon>
      </span>
      <span v-else class="shipment-track__dot">
        <v-icon v-if="labels" size="14">{{ index <= reached ? 'mdi-check' : phase.icon }}</v-icon>
      </span>
      <span v-if="labels" class="shipment-track__label">{{ localized(phase, locale) }}</span>
    </li>
  </ol>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { localized, phaseInfo, reachedStep, trackPhases, type ShipmentEvent, type ShippingCatalog } from './shipping'

// The five-step tracker of a delivery app. While the parcel is on its way the
// current step carries the phase's vehicle and the travelled line shimmers;
// a return, cancellation or incident stops the track where it got to.
const props = defineProps<{
  catalog: ShippingCatalog
  phase?: string
  events?: ShipmentEvent[]
  labels?: boolean
  locale: string
}>()

const track = computed(() => trackPhases(props.catalog))
const reached = computed(() => {
  const step = reachedStep(props.catalog, props.phase, props.events)
  return track.value.findIndex(phase => phase.step === step)
})
const current = computed(() => phaseInfo(props.catalog, props.phase))
const stopped = computed(() => (current.value?.step ?? -1) < 0)
const done = computed(() => !!current.value?.terminal && (current.value?.step ?? -1) >= 0)
const moving = computed(() => !stopped.value && !done.value && reached.value >= 0)
const problem = computed(() => !!current.value?.problem)
const currentIcon = computed(() => current.value?.icon || 'mdi-truck-fast-outline')
const ariaLabel = computed(() => current.value ? localized(current.value, props.locale) : undefined)
</script>

<style scoped>
.shipment-track {
  --track-color: rgb(var(--v-theme-primary));
  display: flex;
  align-items: flex-start;
  gap: 0;
  margin: 0;
  padding: 0;
  list-style: none;
}

.shipment-track--stopped {
  --track-color: rgba(var(--v-theme-on-surface), 0.45);
}

.shipment-track--done {
  --track-color: rgb(var(--v-theme-success));
}

.shipment-track--problem {
  --track-color: rgb(var(--v-theme-warning));
}

.shipment-track__step {
  position: relative;
  display: flex;
  flex: 1 1 0;
  flex-direction: column;
  align-items: center;
  min-width: 0;
}

.shipment-track__step + .shipment-track__step::before {
  position: absolute;
  top: 4px;
  right: 50%;
  width: 100%;
  height: 3px;
  border-radius: 2px;
  background: rgba(var(--v-theme-on-surface), 0.12);
  content: '';
}

.shipment-track__step.is-done + .shipment-track__step.is-done::before {
  background: var(--track-color);
}

/* The travelled line shimmers toward the parcel while it moves. */
.shipment-track--moving .shipment-track__step.is-done + .shipment-track__step.is-done::before {
  background: linear-gradient(90deg, var(--track-color) 0 40%, rgba(255, 255, 255, 0.75) 50%, var(--track-color) 60% 100%) 0 0 / 250% 100%;
  animation: track-shimmer 2.2s linear infinite;
}

.shipment-track__dot {
  position: relative;
  z-index: 1;
  display: grid;
  place-items: center;
  width: 11px;
  height: 11px;
  border: 2px solid rgba(var(--v-theme-on-surface), 0.2);
  border-radius: 50%;
  background: rgb(var(--v-theme-surface));
  color: rgb(var(--v-theme-surface));
  transition: background 0.3s ease, border-color 0.3s ease;
}

.is-done .shipment-track__dot {
  border-color: var(--track-color);
  background: var(--track-color);
}

.is-current .shipment-track__dot {
  box-shadow: 0 0 0 4px rgba(var(--v-theme-primary), 0.18);
}

/* The parcel itself, riding the line at its current step. */
.shipment-track__rider {
  position: relative;
  z-index: 2;
  display: grid;
  place-items: center;
  width: 22px;
  height: 22px;
  margin-top: -6px;
  border: 2px solid rgb(var(--v-theme-surface));
  border-radius: 50%;
  background: var(--track-color);
  box-shadow: 0 3px 8px rgba(15, 23, 42, 0.25);
  color: #fff;
  animation: track-ride 1.6s ease-in-out infinite;
}

.shipment-track__rider::after {
  position: absolute;
  inset: -4px;
  border: 2px solid var(--track-color);
  border-radius: 50%;
  content: '';
  opacity: 0;
  animation: track-ring 2.2s ease-out infinite;
}

.shipment-track--labels .shipment-track__step + .shipment-track__step::before {
  top: 11px;
}

.shipment-track--labels .shipment-track__dot {
  width: 24px;
  height: 24px;
  color: rgba(var(--v-theme-on-surface), 0.5);
}

.shipment-track--labels .shipment-track__rider {
  width: 30px;
  height: 30px;
  margin-top: -3px;
}

.shipment-track--labels .is-done .shipment-track__dot {
  color: rgb(var(--v-theme-on-primary));
}

.shipment-track__label {
  margin-top: 6px;
  padding: 0 2px;
  color: rgba(var(--v-theme-on-surface), 0.6);
  font-size: 0.72rem;
  line-height: 1.2;
  text-align: center;
  overflow-wrap: anywhere;
}

.shipment-track--labels .shipment-track__rider + .shipment-track__label {
  margin-top: 3px;
}

.is-done .shipment-track__label {
  color: rgb(var(--v-theme-on-surface));
}

.is-current .shipment-track__label {
  font-weight: 700;
}

@keyframes track-shimmer {
  from { background-position: 100% 0; }
  to { background-position: -150% 0; }
}

@keyframes track-ride {
  0%, 100% { transform: translateY(0); }
  50% { transform: translateY(-2px); }
}

@keyframes track-ring {
  0% { opacity: 0.7; transform: scale(0.7); }
  100% { opacity: 0; transform: scale(1.5); }
}

@media (prefers-reduced-motion: reduce) {
  .shipment-track__rider,
  .shipment-track__rider::after,
  .shipment-track--moving .shipment-track__step.is-done + .shipment-track__step.is-done::before {
    animation: none;
  }
}
</style>
