<template>
  <section
    class="cm-thermal-card"
    :class="{ 'cm-thermal-card--empty': !hasContent }"
    :aria-labelledby="headingId"
  >
    <!-- Animated multi-point thermal aura layered beneath frosted glass -->
    <div class="cm-thermal-aura" aria-hidden="true">
      <span class="cm-thermal-orb cm-thermal-orb--warm" />
      <span class="cm-thermal-orb cm-thermal-orb--rose" />
      <span class="cm-thermal-orb cm-thermal-orb--cool" />
      <span class="cm-thermal-orb cm-thermal-orb--ice" />
      <span class="cm-thermal-glass" />
    </div>

    <div class="cm-thermal-content">
      <header class="cm-thermal-header">
        <div class="cm-thermal-title-group">
          <span class="cm-thermal-dot" aria-hidden="true" />
          <span :id="headingId" class="cm-thermal-title">{{ $t('cm_card') }}</span>
        </div>

        <button
          v-if="hasContent"
          type="button"
          class="cm-thermal-copy"
          :class="{ 'cm-thermal-copy--done': copied }"
          :aria-label="copied ? $t('cm_card_copied') : $t('cm_card_copy')"
          @click="copyCard"
        >
          <v-icon size="14" class="cm-thermal-copy-icon">
            {{ copied ? 'mdi-check' : 'mdi-content-copy' }}
          </v-icon>
          <span>{{ copied ? $t('cm_card_copied') : $t('cm_card_copy') }}</span>
        </button>
      </header>

      <div v-if="hasContent" v-ascii-reveal="normalizedCard" class="cm-thermal-body">{{ normalizedCard }}</div>
      <div v-else class="cm-thermal-body cm-thermal-body--empty">{{ $t('cm_card_empty') }}</div>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, useId, watch } from 'vue'
import { vAsciiReveal } from '../../utils/asciiReveal'

const props = defineProps<{
  card?: string | null
}>()

const headingId = useId()
const copied = ref(false)
let copyTimer: ReturnType<typeof setTimeout> | undefined

const normalizedCard = computed(() => (props.card || '').trim())
const hasContent = computed(() => normalizedCard.value.length > 0)

watch(normalizedCard, () => {
  copied.value = false
  clearTimeout(copyTimer)
})

async function writeToClipboard(text: string): Promise<boolean> {
  if (typeof navigator !== 'undefined' && navigator.clipboard?.writeText) {
    try {
      await navigator.clipboard.writeText(text)
      return true
    } catch {
      // Fall through to execCommand fallback if Clipboard API is restricted.
    }
  }
  if (typeof document === 'undefined') return false
  const textarea = document.createElement('textarea')
  textarea.value = text
  textarea.setAttribute('readonly', '')
  textarea.style.position = 'fixed'
  textarea.style.opacity = '0'
  textarea.style.pointerEvents = 'none'
  document.body.appendChild(textarea)
  textarea.select()
  let ok = false
  try {
    ok = document.execCommand('copy')
  } catch {
    ok = false
  } finally {
    document.body.removeChild(textarea)
  }
  return ok
}

async function copyCard() {
  if (!hasContent.value) return
  const ok = await writeToClipboard(normalizedCard.value)
  if (!ok) return
  copied.value = true
  clearTimeout(copyTimer)
  copyTimer = setTimeout(() => {
    copied.value = false
  }, 2000)
}

onBeforeUnmount(() => {
  clearTimeout(copyTimer)
})
</script>

<style>
@property --cm-thermal-angle {
  syntax: '<angle>';
  inherits: true;
  initial-value: 135deg;
}
</style>

<style scoped>
.cm-thermal-card {
  --cm-thermal-angle: 135deg;
  --cm-card-base: #fbfbfd;
  --cm-underwash: linear-gradient(
    125deg,
    rgba(255, 128, 86, 0.11) 0%,
    rgba(238, 92, 152, 0.07) 48%,
    rgba(75, 137, 255, 0.11) 100%
  );
  --cm-glass-bg: rgba(255, 255, 255, 0.38);
  --cm-card-ink: #1d1d1f;
  --cm-card-muted: rgba(29, 29, 31, 0.56);
  --cm-card-label: rgba(29, 29, 31, 0.72);
  --cm-card-specular: inset 0 1px 0 rgba(255, 255, 255, 0.92), inset 0 0 0 1px rgba(255, 255, 255, 0.40);
  --cm-card-shadow:
    0 1px 2px rgba(15, 23, 42, 0.04),
    0 10px 28px -14px rgba(255, 110, 72, 0.24),
    0 12px 30px -14px rgba(75, 137, 255, 0.20);
  --cm-card-shadow-hover:
    0 2px 4px rgba(15, 23, 42, 0.05),
    0 14px 36px -14px rgba(255, 110, 72, 0.30),
    0 14px 36px -14px rgba(75, 137, 255, 0.26);
  --cm-rim-opacity: 0.85;
  --cm-pill-bg: rgba(255, 255, 255, 0.72);
  --cm-pill-bg-hover: rgba(255, 255, 255, 0.94);
  --cm-pill-border: rgba(29, 29, 31, 0.10);
  --cm-pill-ink: rgba(29, 29, 31, 0.78);
  --cm-pill-done-ink: #0f766e;
  --cm-pill-done-bg: rgba(20, 184, 166, 0.13);
  --cm-pill-done-border: rgba(15, 118, 110, 0.24);

  position: relative;
  border-radius: 16px;
  background: var(--cm-card-base);
  color: var(--cm-card-ink);
  box-shadow: var(--cm-card-shadow);
  isolation: isolate;
  transition: box-shadow 0.45s cubic-bezier(0.22, 1, 0.36, 1);
  animation: cm-thermal-rim 24s linear infinite;
}

/* Luminous 1px thermal gradient hairline border */
.cm-thermal-card::before {
  content: '';
  position: absolute;
  inset: 0;
  border-radius: inherit;
  padding: 1px;
  background: conic-gradient(
    from var(--cm-thermal-angle, 135deg),
    rgba(255, 118, 82, 0.54),
    rgba(238, 92, 152, 0.42),
    rgba(124, 107, 245, 0.44),
    rgba(64, 188, 236, 0.46),
    rgba(255, 174, 96, 0.50),
    rgba(255, 118, 82, 0.54)
  );
  -webkit-mask: linear-gradient(#fff 0 0) content-box, linear-gradient(#fff 0 0);
  -webkit-mask-composite: xor;
  mask: linear-gradient(#fff 0 0) content-box, linear-gradient(#fff 0 0);
  mask-composite: exclude;
  opacity: var(--cm-rim-opacity);
  pointer-events: none;
  z-index: 3;
  transition: opacity 0.35s ease;
}

@media (hover: hover) {
  .cm-thermal-card:hover {
    box-shadow: var(--cm-card-shadow-hover);
  }
  .cm-thermal-card:hover::before {
    opacity: 1;
  }
}

.cm-thermal-card--empty {
  --cm-rim-opacity: 0.48;
  --cm-card-shadow: 0 1px 3px rgba(15, 23, 42, 0.04);
}

.cm-thermal-card--empty .cm-thermal-orb {
  opacity: 0.42;
}

.cm-thermal-aura {
  position: absolute;
  inset: 0;
  border-radius: inherit;
  overflow: hidden;
  background: var(--cm-underwash);
  pointer-events: none;
  z-index: 0;
}

.cm-thermal-orb {
  position: absolute;
  border-radius: 50%;
  filter: blur(18px);
  will-change: transform, opacity;
  transform: translate3d(0, 0, 0);
}

.cm-thermal-orb--warm {
  top: -55%;
  left: -18%;
  width: 68%;
  height: 170%;
  background: radial-gradient(
    circle at center,
    rgba(255, 108, 72, 0.38) 0%,
    rgba(255, 154, 88, 0.24) 34%,
    rgba(255, 190, 134, 0.09) 58%,
    transparent 76%
  );
  animation: cm-orb-warm 19s ease-in-out infinite alternate;
}

.cm-thermal-orb--rose {
  bottom: -65%;
  left: 16%;
  width: 62%;
  height: 155%;
  background: radial-gradient(
    circle at center,
    rgba(238, 86, 152, 0.28) 0%,
    rgba(244, 114, 182, 0.15) 38%,
    transparent 74%
  );
  animation: cm-orb-rose 23s ease-in-out infinite alternate;
}

.cm-thermal-orb--cool {
  top: -50%;
  right: -16%;
  width: 66%;
  height: 170%;
  background: radial-gradient(
    circle at center,
    rgba(75, 137, 255, 0.33) 0%,
    rgba(124, 107, 245, 0.22) 36%,
    rgba(167, 139, 250, 0.08) 60%,
    transparent 76%
  );
  animation: cm-orb-cool 21s ease-in-out infinite alternate;
}

.cm-thermal-orb--ice {
  bottom: -55%;
  right: 10%;
  width: 56%;
  height: 150%;
  background: radial-gradient(
    circle at center,
    rgba(56, 196, 232, 0.26) 0%,
    rgba(96, 165, 250, 0.13) 38%,
    transparent 72%
  );
  animation: cm-orb-ice 17s ease-in-out infinite alternate;
}

.cm-thermal-glass {
  position: absolute;
  inset: 0;
  border-radius: inherit;
  background: var(--cm-glass-bg);
  -webkit-backdrop-filter: blur(22px) saturate(140%);
  backdrop-filter: blur(22px) saturate(140%);
  box-shadow: var(--cm-card-specular);
}

.cm-thermal-content {
  position: relative;
  z-index: 2;
  padding: 15px 18px 17px;
}

.cm-thermal-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  margin-bottom: 10px;
}

.cm-thermal-title-group {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
}

.cm-thermal-dot {
  position: relative;
  width: 8px;
  height: 8px;
  border-radius: 50%;
  flex-shrink: 0;
  background: linear-gradient(135deg, #ff7048, #e85698 52%, #4b89ff);
  box-shadow: 0 0 8px rgba(255, 112, 72, 0.45);
}

.cm-thermal-dot::after {
  content: '';
  position: absolute;
  inset: -3px;
  border-radius: 50%;
  background: linear-gradient(135deg, rgba(255, 112, 72, 0.45), rgba(75, 137, 255, 0.45));
  opacity: 0.35;
  animation: cm-dot-breathe 4.2s ease-in-out infinite;
}

.cm-thermal-title {
  font-size: 0.8125rem;
  font-weight: 600;
  letter-spacing: 0.01em;
  color: var(--cm-card-label);
  line-height: 1.3;
}

.cm-thermal-copy {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  padding: 4px 10px;
  border-radius: 999px;
  border: 1px solid var(--cm-pill-border);
  background: var(--cm-pill-bg);
  color: var(--cm-pill-ink);
  font-size: 0.75rem;
  font-weight: 500;
  line-height: 1.25;
  cursor: pointer;
  flex-shrink: 0;
  transition:
    background-color 0.2s ease,
    border-color 0.2s ease,
    color 0.2s ease,
    transform 0.15s ease;
}

.cm-thermal-copy:hover {
  background: var(--cm-pill-bg-hover);
}

.cm-thermal-copy:active {
  transform: scale(0.97);
}

.cm-thermal-copy:focus-visible {
  outline: 2px solid rgb(var(--v-theme-primary));
  outline-offset: 2px;
}

.cm-thermal-copy--done {
  color: var(--cm-pill-done-ink);
  background: var(--cm-pill-done-bg);
  border-color: var(--cm-pill-done-border);
}

.cm-thermal-copy-icon {
  flex-shrink: 0;
}

.cm-thermal-body {
  font-size: 0.9125rem;
  line-height: 1.65;
  letter-spacing: -0.004em;
  color: var(--cm-card-ink);
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  text-wrap: pretty;
  user-select: text;
}

.cm-thermal-body::selection {
  background: rgba(75, 137, 255, 0.18);
}

.cm-thermal-body--empty {
  font-style: italic;
  color: var(--cm-card-muted);
}

/* Dark theme adaptation */
.v-theme--dark .cm-thermal-card {
  --cm-card-base: #15171f;
  --cm-underwash: linear-gradient(
    125deg,
    rgba(255, 108, 72, 0.09) 0%,
    rgba(232, 74, 144, 0.06) 48%,
    rgba(75, 137, 255, 0.10) 100%
  );
  --cm-glass-bg: rgba(18, 20, 28, 0.44);
  --cm-card-ink: #f5f5f7;
  --cm-card-muted: rgba(245, 245, 247, 0.54);
  --cm-card-label: rgba(245, 245, 247, 0.74);
  --cm-card-specular: inset 0 1px 0 rgba(255, 255, 255, 0.14), inset 0 0 0 1px rgba(255, 255, 255, 0.04);
  --cm-card-shadow:
    0 2px 6px rgba(0, 0, 0, 0.35),
    0 14px 32px -14px rgba(255, 108, 72, 0.22),
    0 14px 34px -14px rgba(75, 137, 255, 0.22);
  --cm-card-shadow-hover:
    0 4px 10px rgba(0, 0, 0, 0.42),
    0 16px 38px -12px rgba(255, 108, 72, 0.28),
    0 16px 38px -12px rgba(75, 137, 255, 0.28);
  --cm-pill-bg: rgba(255, 255, 255, 0.08);
  --cm-pill-bg-hover: rgba(255, 255, 255, 0.15);
  --cm-pill-border: rgba(255, 255, 255, 0.12);
  --cm-pill-ink: rgba(245, 245, 247, 0.80);
  --cm-pill-done-ink: #5eead4;
  --cm-pill-done-bg: rgba(45, 212, 191, 0.14);
  --cm-pill-done-border: rgba(94, 234, 212, 0.28);
}

.v-theme--dark .cm-thermal-orb--warm {
  background: radial-gradient(
    circle at center,
    rgba(255, 108, 72, 0.30) 0%,
    rgba(255, 152, 86, 0.18) 36%,
    transparent 74%
  );
}

.v-theme--dark .cm-thermal-orb--rose {
  background: radial-gradient(
    circle at center,
    rgba(232, 74, 144, 0.22) 0%,
    rgba(244, 114, 182, 0.10) 40%,
    transparent 74%
  );
}

.v-theme--dark .cm-thermal-orb--cool {
  background: radial-gradient(
    circle at center,
    rgba(75, 137, 255, 0.28) 0%,
    rgba(124, 107, 245, 0.18) 38%,
    transparent 74%
  );
}

.v-theme--dark .cm-thermal-orb--ice {
  background: radial-gradient(
    circle at center,
    rgba(56, 196, 232, 0.20) 0%,
    rgba(96, 165, 250, 0.10) 40%,
    transparent 72%
  );
}

@keyframes cm-thermal-rim {
  0% { --cm-thermal-angle: 135deg; }
  100% { --cm-thermal-angle: 495deg; }
}

@keyframes cm-orb-warm {
  0% {
    transform: translate3d(0%, 0%, 0) scale(1);
    opacity: 0.88;
  }
  50% {
    transform: translate3d(16%, 10%, 0) scale(1.08);
    opacity: 1;
  }
  100% {
    transform: translate3d(26%, -6%, 0) scale(0.96);
    opacity: 0.85;
  }
}

@keyframes cm-orb-rose {
  0% {
    transform: translate3d(0%, 0%, 0) scale(1);
    opacity: 0.75;
  }
  50% {
    transform: translate3d(14%, -12%, 0) scale(1.10);
    opacity: 0.95;
  }
  100% {
    transform: translate3d(-10%, -6%, 0) scale(0.98);
    opacity: 0.80;
  }
}

@keyframes cm-orb-cool {
  0% {
    transform: translate3d(0%, 0%, 0) scale(1);
    opacity: 0.85;
  }
  50% {
    transform: translate3d(-18%, 12%, 0) scale(1.07);
    opacity: 1;
  }
  100% {
    transform: translate3d(-24%, -8%, 0) scale(0.97);
    opacity: 0.86;
  }
}

@keyframes cm-orb-ice {
  0% {
    transform: translate3d(0%, 0%, 0) scale(0.96);
    opacity: 0.78;
  }
  50% {
    transform: translate3d(-14%, -10%, 0) scale(1.08);
    opacity: 0.96;
  }
  100% {
    transform: translate3d(8%, -14%, 0) scale(1.02);
    opacity: 0.82;
  }
}

@keyframes cm-dot-breathe {
  0%, 100% {
    transform: scale(0.95);
    opacity: 0.25;
  }
  50% {
    transform: scale(1.45);
    opacity: 0.58;
  }
}

@media (max-width: 600px) {
  .cm-thermal-card {
    border-radius: 14px;
  }
  .cm-thermal-content {
    padding: 13px 15px 15px;
  }
  .cm-thermal-body {
    font-size: 0.875rem;
    line-height: 1.62;
  }
}

@media (prefers-reduced-motion: reduce) {
  .cm-thermal-card,
  .cm-thermal-orb,
  .cm-thermal-dot::after {
    animation: none !important;
  }
  .cm-thermal-card,
  .cm-thermal-card::before,
  .cm-thermal-copy {
    transition: none !important;
  }
}
</style>
