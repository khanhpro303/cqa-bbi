<template>
  <ol
    class="shipment-track"
    :class="{ 'shipment-track--labels': labels, 'shipment-track--stopped': stopped, 'shipment-track--done': done }"
    :aria-label="ariaLabel"
  >
    <li
      v-for="(phase, index) in track"
      :key="phase.key"
      class="shipment-track__step"
      :class="{ 'is-done': index <= reached, 'is-current': index === reached && !stopped }"
      :aria-current="index === reached && !stopped ? 'step' : undefined"
    >
      <span class="shipment-track__dot">
        <v-icon v-if="labels" size="14">{{ index <= reached ? 'mdi-check' : phase.icon }}</v-icon>
      </span>
      <span v-if="labels" class="shipment-track__label">{{ localized(phase, locale) }}</span>
    </li>
  </ol>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { localized, phaseInfo, reachedStep, trackPhases, type ShipmentEvent, type ShippingCatalog } from './shipping'

// The five-step tracker of a delivery app. A return, cancellation or incident
// stops the track where the timeline reached it.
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
const stopped = computed(() => (phaseInfo(props.catalog, props.phase)?.step ?? -1) < 0)
const done = computed(() => {
  const info = phaseInfo(props.catalog, props.phase)
  return !!info?.terminal && info.step >= 0
})
const ariaLabel = computed(() => {
  const current = phaseInfo(props.catalog, props.phase)
  return current ? localized(current, props.locale) : undefined
})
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
}

.is-done .shipment-track__dot {
  border-color: var(--track-color);
  background: var(--track-color);
}

.is-current .shipment-track__dot {
  box-shadow: 0 0 0 4px rgba(var(--v-theme-primary), 0.18);
}

.shipment-track--labels .shipment-track__step + .shipment-track__step::before {
  top: 11px;
}

.shipment-track--labels .shipment-track__dot {
  width: 24px;
  height: 24px;
  color: rgba(var(--v-theme-on-surface), 0.5);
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

.is-done .shipment-track__label {
  color: rgb(var(--v-theme-on-surface));
}

.is-current .shipment-track__label {
  font-weight: 700;
}
</style>
