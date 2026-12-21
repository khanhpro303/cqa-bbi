<template>
  <div
    class="parcel-cube"
    :class="[`parcel-cube--${tone}`, { 'parcel-cube--still': still }]"
    :style="{ '--size': `${size}px` }"
    aria-hidden="true"
  >
    <div class="parcel-cube__tilt">
      <div class="parcel-cube__body">
      <span class="parcel-cube__face parcel-cube__face--front">
        <span class="parcel-cube__label"><v-icon :size="Math.round(size * 0.36)">{{ icon }}</v-icon></span>
      </span>
      <span class="parcel-cube__face parcel-cube__face--back" />
      <span class="parcel-cube__face parcel-cube__face--right" />
      <span class="parcel-cube__face parcel-cube__face--left" />
      <span class="parcel-cube__face parcel-cube__face--top" />
      <span class="parcel-cube__face parcel-cube__face--bottom" />
      </div>
    </div>
    <span class="parcel-cube__shadow" />
  </div>
</template>

<script setup lang="ts">
// A cardboard parcel in CSS 3D: it turns slowly while the shipment moves and
// carries the phase's icon on its label. Still (no motion) in a captured card
// and for people who ask for reduced motion.
withDefaults(defineProps<{ icon?: string; tone?: string; size?: number; still?: boolean }>(), {
  icon: 'mdi-package-variant',
  tone: 'info',
  size: 56,
  still: false,
})
</script>

<style scoped>
.parcel-cube {
  --half: calc(var(--size) / 2);
  --label: rgb(var(--v-theme-info));
  position: relative;
  flex: 0 0 auto;
  width: calc(var(--size) * 1.5);
  height: calc(var(--size) * 1.5);
  perspective: calc(var(--size) * 9);
}

.parcel-cube--primary { --label: rgb(var(--v-theme-primary)); }
.parcel-cube--success { --label: rgb(var(--v-theme-success)); }
.parcel-cube--warning { --label: rgb(var(--v-theme-warning)); }
.parcel-cube--error { --label: rgb(var(--v-theme-error)); }
.parcel-cube--grey { --label: #667085; }

.parcel-cube__tilt {
  position: absolute;
  top: calc(var(--size) * 0.2);
  left: calc(var(--size) * 0.25);
  width: var(--size);
  height: var(--size);
  transform: rotateX(-24deg);
  transform-style: preserve-3d;
  animation: parcel-float 2.4s ease-in-out infinite;
}

.parcel-cube__body {
  position: absolute;
  inset: 0;
  transform: rotateY(-36deg);
  transform-style: preserve-3d;
  animation: parcel-spin 9s ease-in-out infinite;
}

.parcel-cube__face {
  position: absolute;
  inset: 0;
  display: grid;
  place-items: center;
  border: 1px solid rgba(120, 72, 28, 0.35);
  background: linear-gradient(145deg, #e9bf86, #c98d4e);
  backface-visibility: hidden;
}

/* Packing tape across the top and down the front and back. */
.parcel-cube__face--top,
.parcel-cube__face--front,
.parcel-cube__face--back {
  background:
    linear-gradient(90deg, transparent 42%, rgba(255, 245, 225, 0.55) 42% 58%, transparent 58%),
    linear-gradient(145deg, #e9bf86, #c98d4e);
}

.parcel-cube__face--front { transform: translateZ(var(--half)); }
.parcel-cube__face--back { transform: rotateY(180deg) translateZ(var(--half)); filter: brightness(0.82); }
.parcel-cube__face--right { transform: rotateY(90deg) translateZ(var(--half)); filter: brightness(0.86); }
.parcel-cube__face--left { transform: rotateY(-90deg) translateZ(var(--half)); filter: brightness(0.9); }
.parcel-cube__face--top { transform: rotateX(90deg) translateZ(var(--half)); filter: brightness(1.08); }
.parcel-cube__face--bottom { transform: rotateX(-90deg) translateZ(var(--half)); filter: brightness(0.7); }

.parcel-cube__label {
  display: grid;
  place-items: center;
  width: 58%;
  height: 58%;
  border: 2px solid #fff;
  border-radius: 22%;
  background: var(--label);
  box-shadow: 0 2px 6px rgba(0, 0, 0, 0.2);
  color: #fff;
}

.parcel-cube__shadow {
  position: absolute;
  bottom: calc(var(--size) * 0.06);
  left: 50%;
  width: calc(var(--size) * 1.05);
  height: calc(var(--size) * 0.18);
  border-radius: 50%;
  background: radial-gradient(closest-side, rgba(15, 23, 42, 0.35), transparent);
  transform: translateX(-50%);
  animation: parcel-shadow 2.4s ease-in-out infinite;
}

.parcel-cube--still .parcel-cube__tilt,
.parcel-cube--still .parcel-cube__body,
.parcel-cube--still .parcel-cube__shadow {
  animation: none;
}

@keyframes parcel-spin {
  0%, 100% { transform: rotateY(-36deg); }
  50% { transform: rotateY(18deg); }
}

@keyframes parcel-float {
  0%, 100% { translate: 0 0; }
  50% { translate: 0 calc(var(--size) * -0.08); }
}

@keyframes parcel-shadow {
  0%, 100% { opacity: 1; transform: translateX(-50%) scaleX(1); }
  50% { opacity: 0.65; transform: translateX(-50%) scaleX(0.82); }
}

@media (prefers-reduced-motion: reduce) {
  .parcel-cube__tilt,
  .parcel-cube__body,
  .parcel-cube__shadow {
    animation: none;
  }
}
</style>
