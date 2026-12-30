<!-- The start of the guide: the chapters picked for this person, to follow in order or one at a time. -->
<template>
  <v-dialog :model-value="true" max-width="900" persistent scrollable :aria-label="t('guide_name')" @keydown.esc="emit('close')">
    <v-card class="cqa-dialog guide-home" data-testid="guide-home">
      <v-btn class="guide-home__close" icon="mdi-close" variant="text" size="small" :aria-label="t('guide_close')" data-testid="guide-home-close" @click="emit('close')" />
      <div class="guide-home__preview">
        <GuidePreview :pages="previewPages" :active="shown.page" :kind="shown.preview" />
      </div>
      <div class="guide-home__side">
        <header>
          <h2>{{ firstTime ? t('guide_hello', { name }) : t('guide_again') }}</h2>
          <p>{{ firstTime ? t('guide_hello_text', { count: steps }) : t('guide_again_text') }}</p>
        </header>

        <ul class="guide-home__list">
          <li v-for="(chapter, index) in main" :key="chapter.page" :style="{ '--i': index }">
            <button
              type="button"
              class="guide-home__chapter"
              :class="{ 'is-shown': chapter.page === shown.page }"
              :data-testid="`guide-chapter-${chapter.page}`"
              @mouseenter="shownPage = chapter.page"
              @focus="shownPage = chapter.page"
              @click="emit('start', chapter.page)"
            >
              <span class="guide-home__icon"><v-icon size="20" aria-hidden="true">{{ chapter.icon }}</v-icon></span>
              <span class="guide-home__names">
                <strong>{{ chapter.title }}</strong>
                <small><ProviderText :text="chapter.about" /></small>
              </span>
              <v-icon v-if="chapter.done" size="18" color="success" :aria-label="t('guide_seen')" role="img">mdi-check-circle</v-icon>
              <v-icon v-else size="18" class="guide-home__go" aria-hidden="true">mdi-chevron-right</v-icon>
            </button>
          </li>
        </ul>

        <section v-if="more.length" class="guide-home__more" :aria-label="t('guide_more')">
          <h3>{{ t('guide_more') }}</h3>
          <div>
            <button
              v-for="chapter in more"
              :key="chapter.page"
              type="button"
              :title="chapter.about"
              :data-testid="`guide-chapter-${chapter.page}`"
              @mouseenter="shownPage = chapter.page"
              @focus="shownPage = chapter.page"
              @click="emit('start', chapter.page)"
            >
              <v-icon size="16" aria-hidden="true">{{ chapter.icon }}</v-icon>{{ chapter.title }}
              <v-icon v-if="chapter.done" size="14" color="success" :aria-label="t('guide_seen')" role="img">mdi-check-circle</v-icon>
            </button>
          </div>
        </section>
      </div>
      <footer class="guide-home__foot">
        <v-btn v-if="firstTime" variant="text" class="text-none" data-testid="guide-later" @click="emit('close')">{{ t('guide_later') }}</v-btn>
        <v-btn ref="beginButton" color="primary" variant="flat" size="large" class="text-none" append-icon="mdi-arrow-right" data-testid="guide-begin" @click="emit('start')">
          {{ t(firstTime ? 'guide_begin' : 'guide_begin_again') }}
        </v-btn>
      </footer>
    </v-card>
  </v-dialog>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import ProviderText from '../ProviderText.vue'
import GuidePreview from './GuidePreview.vue'
import type { GuidePreviewKind } from './chapters'
import { focusQuietly } from './geometry'

export interface GuideHomeChapter {
  page: string
  title: string
  icon: string
  about: string
  preview: GuidePreviewKind
  done: boolean
}

const props = defineProps<{
  main: GuideHomeChapter[]
  more: GuideHomeChapter[]
  /** Length of the whole tour. */
  steps: number
  firstTime: boolean
  name: string
}>()
const emit = defineEmits<{
  /** Without a page: the whole tour. */
  start: [page?: string]
  close: []
}>()

const { t } = useI18n()
const all = computed(() => [...props.main, ...props.more])
const shownPage = ref('')
const shown = computed(() => all.value.find(chapter => chapter.page === shownPage.value) ?? all.value[0]!)
const beginButton = ref<{ $el: HTMLElement } | null>(null)
onMounted(() => focusQuietly(beginButton.value?.$el))
const previewPages = computed(() => all.value.map(({ page, icon }) => ({ key: page, icon })))
</script>

<style scoped>
.guide-home {
  display: grid !important;
  grid-template: minmax(0, 1fr) auto / minmax(280px, 5fr) minmax(0, 7fr);
  max-height: min(680px, calc(100dvh - 48px)) !important;
}
.guide-home__close { position: absolute; top: 12px; right: 12px; z-index: 1; }
.guide-home__preview {
  grid-row: 1 / -1;
  background:
    radial-gradient(120% 90% at 0% 0%, rgba(var(--v-theme-primary), 0.16), transparent 62%),
    rgba(var(--v-theme-primary), 0.05);
  border-right: 1px solid var(--cqa-line);
}
.guide-home__side { min-width: 0; padding: 28px 24px 12px 28px; overflow-y: auto; }
.guide-home__side header { padding-right: 40px; }
.guide-home__side h2 { margin: 0; font-size: 1.5rem; font-weight: 650; line-height: 1.3; }
.guide-home__side p { margin: 6px 0 0; color: var(--cqa-muted); font-size: 0.9375rem; line-height: 1.5; }

.guide-home__list { display: grid; gap: 2px; margin: 18px -10px 0; padding: 0; list-style: none; }
.guide-home__list li { animation: guide-row-in 420ms cubic-bezier(0.22, 1, 0.36, 1) calc(120ms + var(--i) * 45ms) backwards; }
@keyframes guide-row-in { from { opacity: 0; transform: translateY(10px); } }
.guide-home button { font-family: inherit; }
.guide-home__chapter {
  display: flex;
  align-items: center;
  gap: 12px;
  width: 100%;
  min-height: 56px;
  padding: 8px 10px;
  border: 0;
  border-radius: 12px;
  background: none;
  color: inherit;
  text-align: start;
  cursor: pointer;
  transition: background-color 140ms ease-out;
}
.guide-home__chapter:hover, .guide-home__chapter.is-shown { background: rgba(var(--v-theme-on-surface), 0.045); }
.guide-home__icon {
  display: grid;
  flex: none;
  place-items: center;
  width: 38px;
  height: 38px;
  border-radius: 11px;
  background: rgba(var(--v-theme-on-surface), 0.06);
  color: var(--cqa-muted);
  transition: background-color 140ms ease-out, color 140ms ease-out;
}
.guide-home__chapter.is-shown .guide-home__icon { background: rgba(var(--v-theme-primary), 0.12); color: rgb(var(--v-theme-primary)); }
.guide-home__names { flex: 1; min-width: 0; }
.guide-home__names strong { display: block; font-size: 0.9375rem; font-weight: 600; line-height: 1.35; }
.guide-home__names small { display: block; margin-top: 1px; color: var(--cqa-muted); font-size: 0.8125rem; line-height: 1.4; }
.guide-home__go { opacity: 0; transition: opacity 140ms ease-out; }
.guide-home__chapter.is-shown .guide-home__go { opacity: 0.6; }

.guide-home__more { margin-top: 16px; }
.guide-home__more h3 { margin: 0 0 8px; color: var(--cqa-muted); font-size: 0.8125rem; font-weight: 600; }
.guide-home__more div { display: flex; flex-wrap: wrap; gap: 6px; }
.guide-home__more button {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  min-height: 32px;
  padding: 0 12px;
  border: 1px solid var(--cqa-line);
  border-radius: 16px;
  background: none;
  color: inherit;
  font-size: 0.8125rem;
  cursor: pointer;
  transition: border-color 140ms ease-out, background-color 140ms ease-out;
}
.guide-home__more button:hover { border-color: rgba(var(--v-theme-on-surface), 0.28); background: rgba(var(--v-theme-on-surface), 0.04); }
.guide-home :is(.guide-home__chapter, .guide-home__more button):focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: 1px; }

.guide-home__foot { display: flex; align-items: center; justify-content: flex-end; gap: 8px; padding: 12px 24px 20px; }

@media (max-width: 759.98px) {
  .guide-home { display: flex !important; flex-direction: column; }
  .guide-home__preview { display: none; }
  .guide-home__side { flex: 1 1 auto; padding: 24px 20px 12px; }
  .guide-home__side h2 { font-size: 1.3125rem; }
  .guide-home__more button { min-height: 38px; }
  .guide-home__foot { padding: 12px 16px 16px; border-top: 1px solid var(--cqa-line); }
  .guide-home__foot .v-btn[data-testid="guide-begin"] { flex: 1; }
}
@media (prefers-reduced-motion: reduce) {
  .guide-home__list li { animation: none; }
}
</style>
