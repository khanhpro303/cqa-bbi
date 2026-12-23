<template>
  <v-card
    class="banner-carousel mb-4 rounded-lg overflow-hidden"
    elevation="2"
    :style="{ height: `${bannerHeight}px` }"
  >
    <div class="h-100" @mouseenter="paused = true" @mouseleave="paused = false">
      <v-carousel
        v-if="slides.length"
        v-model="slide"
        :height="bannerHeight"
        :cycle="!paused && editingIndex === null"
        :interval="5000"
        :touch="editingIndex === null"
        progress="primary"
        hide-delimiter-background
        show-arrows="hover"
      >
        <v-carousel-item
          v-for="(banner, index) in slides"
          :key="banner.id"
          eager
        >
          <div
            class="banner-frame"
            :class="{ 'is-editing': editingIndex === index, 'can-edit': canEdit }"
            @dblclick="toggleEdit(index)"
            @pointerdown="onPointerDown($event, index)"
            @pointermove="onPointerMove"
            @pointerup="onPointerUp"
            @pointercancel="onPointerUp"
          >
            <BannerPhoto
              class="banner-img"
              :slide="banner"
              size="full"
              :offset="offsets[index]"
              placeholder
              :fetchpriority="index === 0 ? 'high' : 'auto'"
            />

            <div v-if="editingIndex === index" class="banner-edit-hint">
              <v-icon size="16" class="mr-1">mdi-cursor-move</v-icon>
              Kéo lên/xuống để chỉnh vị trí · Double-click để lưu
              <button class="banner-reset" type="button" @click.stop="resetOffset(index)">
                Giữa
              </button>
            </div>

            <div v-if="saving" class="banner-saving">
              <v-icon size="14" class="mr-1">mdi-loading mdi-spin</v-icon>Đang lưu…
            </div>
          </div>
        </v-carousel-item>
      </v-carousel>
      <BannerPlaceholder v-else-if="!loading">
        <span class="text-body-2">{{ $t('banner_none') }}</span>
        <v-btn v-if="canEdit" size="small" color="primary" variant="flat" @click="managing = true">{{ $t('banner_upload') }}</v-btn>
      </BannerPlaceholder>
      <v-btn
        v-if="canEdit && slides.length && editingIndex === null"
        class="banner-manage"
        icon="mdi-image-edit-outline"
        size="small"
        variant="flat"
        :aria-label="$t('banner_manage')"
        :title="$t('banner_manage')"
        @click="managing = true"
      />
    </div>
    <BannerManager
      v-if="managing"
      v-model="managing"
      :tenant-id="tenantId"
      :images="images || []"
      @update:images="emit('update:images', $event)"
    />
  </v-card>
</template>

<script setup lang="ts">
import { ref, computed, defineAsyncComponent, reactive, watch } from 'vue'
import { useDisplay } from 'vuetify'
import api from '../../api'
import BannerPhoto from './BannerPhoto.vue'
import BannerPlaceholder from './BannerPlaceholder.vue'
import {
  bannerSlides,
  clampBannerOffset as clamp,
  DEFAULT_BANNER_OFFSET as DEFAULT_OFFSET,
  type TenantBanner,
} from './banners'

const BannerManager = defineAsyncComponent(() => import('./BannerManager.vue'))

// Shared banner: the crop mask stays fixed (object-fit cover); only the vertical
// focal point (objectPosition Y, 0-100%) is adjustable. Admins double-click + drag
// to reposition, and the offsets are saved with the photos so every dashboard
// viewer sees the same crop.
const props = defineProps<{
  // The company's photos; without any, a placeholder shows.
  images?: TenantBanner[]
  // The photos are not known yet, so an empty list does not mean there are none.
  loading?: boolean
  // Only admins (settings:w) may change the photos.
  canEdit?: boolean
  tenantId: string
}>()

const emit = defineEmits<{
  'update:images': [value: TenantBanner[]]
}>()

const DRAG_SENSITIVITY = 0.4 // % of object-position per pixel dragged

const slides = computed(() => bannerSlides(props.tenantId, props.images))
const managing = ref(false)
const slide = ref(0)
const paused = ref(false)
const saving = ref(false)
const editingIndex = ref<number | null>(null)

// Per-banner vertical focal point (%). Index-aligned with `slides`.
const offsets = reactive<number[]>(slides.value.map(banner => banner.offset))

const { smAndDown } = useDisplay()
const bannerHeight = computed(() => (smAndDown.value ? 160 : 220))

// Re-sync if the parent loads the dashboard payload after mount.
watch(slides, (next) => {
  if (editingIndex.value !== null) return // don't clobber an in-progress edit
  offsets.splice(0, offsets.length, ...next.map(banner => banner.offset))
  if (slide.value >= next.length) slide.value = 0
})

async function persistOffsets() {
  if (!props.canEdit) return
  saving.value = true
  try {
    const { data } = await api.put<{ banners: TenantBanner[] }>(`/tenants/${props.tenantId}/banners`, {
      banners: slides.value.map((banner, i) => ({ id: banner.id, offset: offsets[i] })),
    })
    emit('update:images', data.banners)
  } catch (e: any) {
    alert('Không lưu được vị trí banner: ' + (e?.response?.data?.error || e?.message || 'lỗi'))
  } finally {
    saving.value = false
  }
}

function toggleEdit(index: number) {
  if (!props.canEdit) return
  if (editingIndex.value === index) {
    // Exiting edit mode → persist the shared position.
    editingIndex.value = null
    persistOffsets()
  } else {
    editingIndex.value = index
  }
}

function resetOffset(index: number) {
  offsets[index] = DEFAULT_OFFSET
}

// Drag state
const dragStartY = ref(0)
const dragStartOffset = ref(DEFAULT_OFFSET)
const dragging = ref(false)

function onPointerDown(event: PointerEvent, index: number) {
  if (editingIndex.value !== index) return
  dragging.value = true
  dragStartY.value = event.clientY
  dragStartOffset.value = offsets[index]
  ;(event.target as HTMLElement).setPointerCapture?.(event.pointerId)
  event.preventDefault()
}

function onPointerMove(event: PointerEvent) {
  if (!dragging.value || editingIndex.value === null) return
  // Drag down = reveal upper part of image (object-position decreases).
  const delta = event.clientY - dragStartY.value
  offsets[editingIndex.value] = clamp(dragStartOffset.value - delta * DRAG_SENSITIVITY)
}

function onPointerUp() {
  dragging.value = false
}
</script>

<style scoped>
.banner-carousel {
  /* Keep the banner readable as a band, never a full-bleed hero. */
  max-height: 220px;
}

.banner-frame {
  position: relative;
  width: 100%;
  height: 100%;
  overflow: hidden;
  background: rgba(var(--v-theme-on-surface), 0.04);
}

.banner-frame.can-edit {
  cursor: default;
}

.banner-frame.is-editing {
  cursor: ns-resize;
}

.banner-frame.is-editing::after {
  /* Subtle frame to signal active edit mode */
  content: '';
  position: absolute;
  inset: 0;
  box-shadow: inset 0 0 0 2px rgba(var(--v-theme-primary), 0.9);
  pointer-events: none;
}

.banner-manage {
  position: absolute;
  top: 10px;
  right: 10px;
  z-index: 2;
  background: rgba(0, 0, 0, 0.5) !important;
  color: #fff !important;
}

@media (hover: hover) {
  .banner-manage { opacity: 0; transition: opacity 150ms ease; }
  .banner-carousel:hover .banner-manage,
  .banner-manage:focus-visible { opacity: 1; }
}

.banner-img {
  display: block;
  width: 100%;
  height: 100%;
  object-fit: cover; /* fixed crop mask */
  background-size: cover;
  background-position: center;
  user-select: none;
  -webkit-user-drag: none;
}

.banner-edit-hint {
  position: absolute;
  left: 50%;
  bottom: 12px;
  transform: translateX(-50%);
  display: flex;
  align-items: center;
  gap: 4px;
  padding: 4px 12px;
  border-radius: 999px;
  background: rgba(0, 0, 0, 0.6);
  color: #fff;
  font-size: 12px;
  white-space: nowrap;
  pointer-events: auto;
}

@media (max-width: 600px) {
  .banner-edit-hint {
    white-space: normal;
    text-align: center;
    max-width: 90%;
    font-size: 11px;
    padding: 3px 8px;
    bottom: 8px;
  }
}

.banner-reset {
  margin-left: 8px;
  padding: 1px 8px;
  border-radius: 999px;
  background: rgba(255, 255, 255, 0.2);
  color: #fff;
  font-size: 11px;
  cursor: pointer;
}

.banner-reset:hover {
  background: rgba(255, 255, 255, 0.35);
}

.banner-saving {
  position: absolute;
  top: 8px;
  right: 10px;
  display: flex;
  align-items: center;
  padding: 2px 10px;
  border-radius: 999px;
  background: rgba(0, 0, 0, 0.55);
  color: #fff;
  font-size: 11px;
}
</style>
