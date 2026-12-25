<!--
  The pages before signing in: a card with the form beside (on a phone, below) a
  scene that melts into the page, as at the top of every module.
-->
<template>
  <div class="auth-page bg-background" :style="{ '--hero-a': palettes.login[0], '--hero-b': palettes.login[1] }">
    <div class="auth-stage" aria-hidden="true">
      <ModuleScene v-if="ready" name="login" :shy="shy" />
    </div>

    <header class="auth-bar">
      <img :src="logoUrl" alt="" width="36" height="36" />
      <span class="auth-bar__name">{{ $t('app_name') }}</span>
      <LanguageSwitcher />
      <v-btn
        :icon="isDark ? 'mdi-weather-sunny' : 'mdi-weather-night'"
        :aria-label="$t(isDark ? 'use_light_colors' : 'use_dark_colors')"
        variant="text"
        size="small"
        @click="toggleColorMode"
      />
    </header>

    <p class="auth-line">{{ $t('auth_line') }}</p>

    <main class="auth-main" @focusin="shy = isPassword($event.target)" @focusout="shy = false">
      <v-card class="cqa-floating auth-card"><slot /></v-card>
    </main>
  </div>
</template>

<script setup lang="ts">
import { ref } from 'vue'
import LanguageSwitcher from '../components/LanguageSwitcher.vue'
import { ModuleScene, useSceneReady } from '../components/module-hero/lazyScene'
import { palettes } from '../components/module-hero/palettes'
import { useColorMode } from '../composables/useColorMode'

const logoUrl = '/assets/brand/icons/icon-192.png?v=2'

const { isDark, toggleColorMode } = useColorMode()
const ready = useSceneReady()

// Everyone in the scene looks away while a password is typed.
const shy = ref(false)
const isPassword = (field: EventTarget | null) => field instanceof HTMLInputElement && field.autocomplete.endsWith('password')
</script>

<style scoped>
.auth-page {
  --edge: 16px;
  /* What is left above the card on a phone, so the whole form fits one screen. */
  --stage: clamp(150px, 100svh - 516px, 360px);
  position: relative;
  display: flex;
  flex: 1;
  flex-direction: column;
  min-height: 100svh;
  padding: max(12px, env(safe-area-inset-top)) max(var(--edge), env(safe-area-inset-right)) max(24px, env(safe-area-inset-bottom)) max(var(--edge), env(safe-area-inset-left));
  overflow: hidden;
  color: rgba(var(--v-theme-on-surface), 0.9) !important;
}

/* ---------- Scene ---------- */
.auth-stage {
  position: absolute;
  inset: 44px 0 auto;
  height: calc(var(--stage) + 24px);
  pointer-events: none;
  /* It ends in the page on every side, not at the edge of a picture. */
  mask-image: linear-gradient(transparent, #000 12%, #000 84%, transparent), linear-gradient(90deg, transparent, #000 9%, #000 91%, transparent);
  mask-composite: intersect;
}
/* The light of the scene, there before the scene is. */
.auth-stage::before {
  content: '';
  position: absolute;
  inset: 0;
  background:
    radial-gradient(ellipse 52% 46% at 42% 62%, color-mix(in srgb, var(--hero-a) 20%, transparent), transparent),
    radial-gradient(ellipse 40% 40% at 68% 44%, color-mix(in srgb, var(--hero-b) 18%, transparent), transparent);
}

/* ---------- Brand and settings ---------- */
.auth-bar { position: relative; display: flex; align-items: center; gap: 4px; min-height: 40px; }
.auth-bar img { flex: none; border-radius: 10px; }
.auth-bar__name { flex: 1; min-width: 0; margin-left: 6px; font-weight: 700; letter-spacing: -0.01em; }

/* ---------- Words: only where there is room beside the form ---------- */
.auth-line { display: none; }

/* ---------- Form ---------- */
.auth-main { position: relative; width: 100%; max-width: 440px; margin: var(--stage) auto 0; }
.auth-card { margin: 0; padding: 24px 20px; }
.auth-card :deep(h1) { margin: 0 0 20px; font-size: 1.375rem; font-weight: 700; line-height: 1.22; letter-spacing: -0.02em; }
.auth-card :deep(.v-field) { border-radius: var(--cqa-radius-inner); }
.auth-card :deep(.v-btn--block) { height: 48px; border-radius: var(--cqa-radius-inner); letter-spacing: normal; }

@media (min-width: 600px) {
  .auth-page { --edge: 32px; padding-top: 24px; }
  .auth-card { padding: 32px; }
  .auth-card :deep(h1) { margin-bottom: 24px; font-size: 1.5rem; }
}

/* The form beside the scene: a computer, or a phone on its side. */
@media (min-width: 960px), (min-width: 640px) and (max-height: 520px) {
  .auth-page { --form: min(440px, 46vw); }
  .auth-stage { inset: 0 calc(var(--form) + var(--edge)) 0 0; height: auto; }
  /* About the middle, held by its top: the fields stay put when the card grows. */
  .auth-main { width: var(--form); margin: max(0px, 50svh - 296px) 0 0 auto; padding-block: 16px; }
}
@media (min-width: 960px) {
  /* On a very wide screen the two stay together in the middle. */
  .auth-page { --edge: max(clamp(32px, 5vw, 96px), (100vw - 1560px) / 2); }
  .auth-stage { top: 20%; left: max(0px, var(--edge) - 96px); }
}
@media (min-width: 960px) and (min-height: 640px) {
  .auth-line {
    position: absolute;
    top: clamp(96px, 15vh, 160px);
    left: var(--edge);
    display: block;
    width: calc(100% - var(--form) - var(--edge) * 2 - 32px);
    max-width: 15em;
    margin: 0;
    font-size: clamp(1.875rem, 3.1vw, 2.875rem);
    font-weight: 700;
    line-height: 1.18;
    letter-spacing: -0.03em;
    text-wrap: balance;
  }
}
@media (prefers-reduced-motion: no-preference) {
  .auth-line, .auth-card { animation: auth-in 0.55s cubic-bezier(0.2, 0.8, 0.2, 1) backwards; }
  .auth-card { animation-delay: 0.06s; }
}
@keyframes auth-in { from { opacity: 0; transform: translateY(8px); } }
</style>
