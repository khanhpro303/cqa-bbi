<template>
  <article
    ref="root"
    class="tenant-card"
    :class="[`tenant-card--${size}`, { 'is-active': active }]"
    :style="{ '--tenant-glow': cover && `url(${cover.tiny})`, '--tenant-order': order }"
    @pointerenter="onPointerEnter"
    @pointermove="onPointerMove"
    @pointerleave="onPointerLeave"
    @focusin="focused = true"
    @focusout="onFocusOut"
  >
    <div class="tenant-card__frame">
      <div class="tenant-card__media" aria-hidden="true">
        <BannerPhoto
          v-for="(item, i) in visibleSlides"
          :key="item.id"
          class="tenant-card__img"
          :class="{ 'is-shown': i === slide }"
          :slide="item"
          size="card"
          :placeholder="i === 0"
          @load="loaded.add(item.id)"
        />
        <BannerPlaceholder v-if="!cover" class="tenant-card__placeholder" />
      </div>
      <div class="tenant-card__light" aria-hidden="true" />
      <div class="tenant-card__scrim" aria-hidden="true" />

      <div class="tenant-card__body">
        <div class="tenant-card__text">
          <h2 class="tenant-card__name">
            <RouterLink :to="`/${tenant.id}`" class="tenant-card__link">{{ tenant.name }}</RouterLink>
          </h2>
          <div class="tenant-card__slug">{{ tenant.slug }}</div>
          <ul class="tenant-card__stats">
            <li><v-icon size="16" aria-hidden="true">mdi-forum-outline</v-icon>{{ $t('channels_count', { count: tenant.channels_count || 0 }) }}</li>
            <li><v-icon size="16" aria-hidden="true">mdi-briefcase-outline</v-icon>{{ $t('jobs_count', { count: tenant.jobs_count || 0 }) }}</li>
          </ul>
        </div>
        <span class="tenant-card__go" aria-hidden="true">
          <span v-if="size === 'hero'" class="tenant-card__go-label">{{ $t('tenant_open') }}</span>
          <v-icon size="20">mdi-arrow-right</v-icon>
        </span>
      </div>

      <v-menu v-if="canDelete || tenant.can_edit_banners" location="bottom end">
        <template #activator="{ props: menu }">
          <v-btn
            v-bind="menu"
            class="tenant-card__menu"
            icon="mdi-dots-horizontal"
            size="small"
            variant="flat"
            :aria-label="$t('tenant_more', { name: tenant.name })"
          />
        </template>
        <v-list density="compact">
          <v-list-item v-if="tenant.can_edit_banners" prepend-icon="mdi-image-edit-outline" :title="$t('banner_manage')" @click="emit('edit-banners')" />
          <v-list-item v-if="canDelete" prepend-icon="mdi-delete-outline" base-color="error" :title="$t('tenant_delete')" @click="emit('delete')" />
        </v-list>
      </v-menu>
    </div>
  </article>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, reactive, ref, watch } from 'vue'
import { RouterLink } from 'vue-router'
import type { Tenant } from '../../stores/tenants'
import BannerPhoto from '../dashboard/BannerPhoto.vue'
import BannerPlaceholder from '../dashboard/BannerPlaceholder.vue'
import { bannerSlides } from '../dashboard/banners'

const props = withDefaults(defineProps<{
  tenant: Tenant
  /** Position in the list: staggers the entrance. */
  order?: number
  /** Fewer companies on the page means bigger cards. */
  size?: 'hero' | 'large' | 'regular'
  canDelete?: boolean
}>(), { order: 0, size: 'regular' })

const emit = defineEmits<{ delete: []; 'edit-banners': [] }>()

const FIRST_SLIDE_MS = 1100
const SLIDE_MS = 3000

// The dashboard's banners, cropped as this tenant saved them.
const slides = computed(() => bannerSlides(props.tenant.id, props.tenant.banners))
const cover = computed(() => slides.value[0])

const hovered = ref(false)
const focused = ref(false)
const active = computed(() => hovered.value || focused.value)

const slide = ref(0)
const loaded = reactive(new Set<string>())
// The other photos are only fetched once someone shows interest in the card.
const armed = ref(false)
const visibleSlides = computed(() => (armed.value ? slides.value : slides.value.slice(0, 1)))

let timer: ReturnType<typeof setTimeout> | undefined

function reducedMotion() {
  return window.matchMedia?.('(prefers-reduced-motion: reduce)').matches ?? false
}

function schedule(delay: number) {
  timer = setTimeout(() => {
    const next = (slide.value + 1) % slides.value.length
    if (loaded.has(slides.value[next]!.id)) slide.value = next // never fade to a photo still downloading
    schedule(SLIDE_MS)
  }, delay)
}

watch(active, (on) => {
  clearTimeout(timer)
  if (on && slides.value.length > 1 && !reducedMotion()) {
    armed.value = true
    schedule(FIRST_SLIDE_MS)
  } else {
    slide.value = 0
  }
})
watch(slides, () => { slide.value = 0 })
onBeforeUnmount(() => clearTimeout(timer))

const root = ref<HTMLElement | null>(null)

// A tap also fires pointerenter; only a real pointer counts as hovering.
function onPointerEnter(event: PointerEvent) {
  if (event.pointerType !== 'touch') hovered.value = true
}

function onPointerMove(event: PointerEvent) {
  const el = root.value
  if (!el || event.pointerType === 'touch') return
  const box = el.getBoundingClientRect()
  const x = (event.clientX - box.left) / box.width
  const y = (event.clientY - box.top) / box.height
  el.style.setProperty('--mx', `${(x * 100).toFixed(1)}%`)
  el.style.setProperty('--my', `${(y * 100).toFixed(1)}%`)
  // The photo drifts a little against the pointer, for depth.
  el.style.setProperty('--dx', `${((0.5 - x) * 18).toFixed(1)}px`)
  el.style.setProperty('--dy', `${((0.5 - y) * 12).toFixed(1)}px`)
}

function onPointerLeave() {
  hovered.value = false
  root.value?.style.removeProperty('--dx')
  root.value?.style.removeProperty('--dy')
}

function onFocusOut(event: FocusEvent) {
  if (!root.value?.contains(event.relatedTarget as Node | null)) focused.value = false
}
</script>

<style scoped>
.tenant-card {
  --ease: cubic-bezier(0.22, 1, 0.36, 1);
  position: relative;
  min-width: 0;
  height: 300px;
  animation: tenant-rise 700ms var(--ease) backwards;
  animation-delay: calc(min(var(--tenant-order), 8) * 70ms);
}
.tenant-card--large { height: clamp(320px, calc(100dvh - 220px), 520px); }
.tenant-card--hero { height: clamp(380px, calc(100dvh - 180px), 760px); }

/* The photo's own colours spill out from under the card on hover. The blur is
   painted once on a 48px image; only its opacity animates. */
.tenant-card::before {
  content: '';
  position: absolute;
  inset: 24px 12px -14px;
  border-radius: 32px;
  background: var(--tenant-glow, rgb(var(--v-theme-primary))) center / cover;
  filter: blur(26px) saturate(1.5);
  opacity: 0;
  transition: opacity 600ms ease;
}
.tenant-card.is-active::before { opacity: 0.6; }

.tenant-card__frame {
  position: relative;
  height: 100%;
  overflow: hidden;
  isolation: isolate;
  border-radius: 20px;
  background: #1b1414;
  color: #fff;
  box-shadow: 0 1px 2px rgba(0, 0, 0, 0.12), 0 8px 24px -12px rgba(0, 0, 0, 0.35);
  transition: transform 500ms var(--ease);
}
.tenant-card.is-active .tenant-card__frame { transform: translateY(-4px); }
.tenant-card--hero.is-active .tenant-card__frame { transform: none; }
.tenant-card__frame:has(.tenant-card__link:focus-visible) {
  outline: 3px solid rgb(var(--v-theme-primary));
  outline-offset: 3px;
}

.tenant-card__media {
  position: absolute;
  inset: -14px;
  transform: translate3d(var(--dx, 0), var(--dy, 0), 0);
  transition: transform 500ms var(--ease);
}
.tenant-card__img {
  position: absolute;
  inset: 0;
  width: 100%;
  height: 100%;
  object-fit: cover;
  background-size: cover;
  background-position: center;
  opacity: 0;
  transform: scale(1.001);
  transition: opacity 900ms ease, transform 6s var(--ease);
}
.tenant-card__img.is-shown { opacity: 1; }
/* The cover stays underneath, so a crossfade never shows the bare frame. */
.tenant-card__img:first-child { opacity: 1; }
.tenant-card.is-active .tenant-card__img.is-shown { transform: scale(1.07); }

/* White on brand red, with the icon clear of the name below. */
.tenant-card__media .tenant-card__placeholder {
  --ink: 255, 255, 255;
  place-items: start center;
  padding-top: 72px;
  background-color: color-mix(in srgb, rgb(var(--v-theme-primary)) 72%, #000);
}

.tenant-card__scrim {
  position: absolute;
  inset: 0;
  background:
    linear-gradient(to top, rgba(16, 8, 8, 0.9) 0%, rgba(16, 8, 8, 0.66) 26%, rgba(16, 8, 8, 0.12) 58%, transparent 74%);
}
/* Small cards: the text reaches higher up the photo. */
.tenant-card--regular .tenant-card__scrim {
  background: linear-gradient(to top, rgba(16, 8, 8, 0.92) 0%, rgba(16, 8, 8, 0.74) 40%, rgba(16, 8, 8, 0.3) 66%, transparent 88%);
}
.tenant-card__light {
  position: absolute;
  inset: 0;
  background: radial-gradient(420px circle at var(--mx, 50%) var(--my, 50%), rgba(255, 255, 255, 0.2), transparent 70%);
  opacity: 0;
  transition: opacity 400ms ease;
}
.tenant-card.is-active .tenant-card__light { opacity: 1; }

.tenant-card__body {
  position: absolute;
  inset: 0;
  display: flex;
  align-items: flex-end;
  gap: 16px;
  padding: 22px;
}
.tenant-card--hero .tenant-card__body { padding: clamp(22px, 3vw, 40px); }
.tenant-card__text { flex: 1; min-width: 0; }
.tenant-card__name {
  margin: 0;
  font-size: 1.5rem;
  font-weight: 700;
  line-height: 1.2;
  letter-spacing: -0.01em;
  display: -webkit-box;
  -webkit-box-orient: vertical;
  -webkit-line-clamp: 2;
  overflow: hidden;
  overflow-wrap: anywhere;
}
.tenant-card--large .tenant-card__name { font-size: clamp(1.6rem, 2.4vw, 2.1rem); }
.tenant-card--hero .tenant-card__name { font-size: clamp(2rem, 4.4vw, 3.5rem); line-height: 1.1; letter-spacing: -0.02em; }
.tenant-card__link { color: inherit; text-decoration: none; outline: none; }
/* The whole card is the link's hit area. */
.tenant-card__link::after { content: ''; position: absolute; inset: 0; z-index: 1; }
.tenant-card__slug { margin-top: 4px; font-size: 0.875rem; color: rgba(255, 255, 255, 0.78); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }

.tenant-card__stats { display: flex; flex-wrap: wrap; gap: 8px; margin: 14px 0 0; padding: 0; list-style: none; }
.tenant-card__stats li {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 5px 12px;
  border-radius: 999px;
  background: rgba(255, 255, 255, 0.16);
  font-size: 0.8125rem;
  font-weight: 500;
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
}

.tenant-card__go {
  flex: none;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  height: 44px;
  min-width: 44px;
  padding: 0 12px;
  border-radius: 999px;
  background: #fff;
  color: #1b1414;
  font-size: 0.9375rem;
  font-weight: 600;
  white-space: nowrap;
  transition: background-color 300ms ease, color 300ms ease;
}
.tenant-card.is-active .tenant-card__go { background: rgb(var(--v-theme-primary)); color: #fff; }
.tenant-card__go-label { margin: 0 8px 0 6px; }
.tenant-card__go :deep(.v-icon) { transition: transform 400ms var(--ease); }
.tenant-card.is-active .tenant-card__go :deep(.v-icon) { transform: translateX(3px); }

.tenant-card__menu {
  position: absolute;
  top: 14px;
  right: 14px;
  z-index: 2;
  border-radius: 50%;
  background: rgba(16, 8, 8, 0.5) !important;
  color: #fff !important;
}

@media (max-width: 599px) {
  .tenant-card { height: 260px; }
  .tenant-card--large { height: 280px; }
  .tenant-card--hero { height: clamp(360px, calc(100dvh - 240px), 520px); }
  .tenant-card__body { padding: 18px; }
  .tenant-card__go-label { display: none; }
}

@keyframes tenant-rise {
  from { opacity: 0; transform: translateY(24px) scale(0.98); }
}

@media (prefers-reduced-motion: reduce) {
  .tenant-card { animation: none; }
  .tenant-card *,
  .tenant-card::before { transition: none !important; }
  .tenant-card.is-active .tenant-card__go :deep(.v-icon),
  .tenant-card__media,
  .tenant-card.is-active .tenant-card__frame,
  .tenant-card.is-active .tenant-card__img.is-shown { transform: none; }
}
</style>
