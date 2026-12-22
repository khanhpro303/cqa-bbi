<template>
  <v-dialog
    :model-value="modelValue"
    max-width="760"
    scrollable
    :fullscreen="smAndDown"
    @update:model-value="close"
  >
    <v-card>
      <v-card-title class="d-flex align-center ga-2">
        <span class="text-truncate">{{ $t('banner_title') }}<template v-if="tenantName"> · {{ tenantName }}</template></span>
        <v-spacer />
        <v-btn icon="mdi-close" size="small" variant="text" :aria-label="$t('banner_done')" @click="close" />
      </v-card-title>

      <v-card-text>
        <p class="text-body-2 text-medium-emphasis mt-0 mb-4">{{ $t('banner_intro') }}</p>
        <v-alert v-if="error" type="error" variant="tonal" density="compact" class="mb-4">{{ error }}</v-alert>

        <template v-if="items.length">
          <ul class="banner-list">
            <li v-for="(item, i) in slides" :key="item.key" class="banner-row">
              <div class="banner-row__frame">
                <BannerPhoto class="banner-row__img" :slide="item" size="card" :alt="$t('banner_photo', { n: i + 1 })" placeholder />
                <span v-if="i === 0" class="banner-row__cover">{{ $t('banner_cover') }}</span>
              </div>
              <div v-if="deletingId === item.id" class="banner-row__tools">
                <span class="text-body-2 flex-grow-1">{{ $t('banner_delete_confirm') }}</span>
                <v-btn size="small" variant="text" @click="deletingId = ''">{{ $t('cancel') }}</v-btn>
                <v-btn size="small" variant="flat" color="error" :loading="busy" @click="remove(item.id!)">{{ $t('delete') }}</v-btn>
              </div>
              <div v-else class="banner-row__tools">
                <v-icon size="18" class="text-medium-emphasis" aria-hidden="true">mdi-arrow-up-down</v-icon>
                <v-slider
                  :model-value="item.offset"
                  :min="0"
                  :max="100"
                  :step="1"
                  :aria-label="$t('banner_crop', { n: i + 1 })"
                  color="primary"
                  density="compact"
                  hide-details
                  @update:model-value="crop(i, $event)"
                />
                <v-btn icon="mdi-arrow-up" size="small" variant="text" :disabled="busy || i === 0" :aria-label="$t('banner_move_up', { n: i + 1 })" @click="move(i, i - 1)" />
                <v-btn icon="mdi-arrow-down" size="small" variant="text" :disabled="busy || i === items.length - 1" :aria-label="$t('banner_move_down', { n: i + 1 })" @click="move(i, i + 1)" />
                <v-btn icon="mdi-delete-outline" size="small" variant="text" color="error" :disabled="busy" :aria-label="$t('banner_delete', { n: i + 1 })" @click="deletingId = item.id!" />
              </div>
            </li>
          </ul>
        </template>
        <template v-else>
          <div class="banner-defaults" aria-hidden="true">
            <BannerPhoto v-for="item in slides" :key="item.key" class="banner-defaults__img" :slide="item" size="card" alt="" />
          </div>
          <p class="text-body-2 mt-3 mb-0">{{ $t('banner_using_default') }}</p>
        </template>

        <label
          v-if="items.length < MAX_BANNERS"
          class="banner-drop"
          :class="{ 'is-over': dragOver, 'is-busy': uploading }"
          @dragover.prevent="dragOver = true"
          @dragleave="dragOver = false"
          @drop.prevent="onDrop"
        >
          <input class="banner-drop__input" type="file" accept="image/*" multiple :disabled="busy" @change="onPick" />
          <v-progress-circular v-if="uploading" indeterminate size="26" width="3" color="primary" />
          <v-icon v-else size="30" color="primary" aria-hidden="true">mdi-image-plus-outline</v-icon>
          <span class="font-weight-medium">{{ $t(uploading ? 'banner_uploading' : 'banner_upload') }}</span>
          <span class="text-body-2 text-medium-emphasis">{{ $t('banner_upload_hint', { max: MAX_BANNERS }) }}</span>
        </label>
      </v-card-text>

      <v-card-actions>
        <v-spacer />
        <v-btn color="primary" variant="flat" @click="close">{{ $t('banner_done') }}</v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useDisplay } from 'vuetify'
import { useI18n } from 'vue-i18n'
import api from '../../api'
import BannerPhoto from './BannerPhoto.vue'
import { bannerSlides, type TenantBanner } from './banners'
import { prepareBannerUpload } from './bannerPhotos'

// Every change saves on its own: there is no draft to lose by closing.
const props = defineProps<{
  modelValue: boolean
  tenantId: string
  tenantName?: string
  images: TenantBanner[]
  /** Crop of the default photos, shown while the company has none of its own. */
  offsets?: string | null
}>()
const emit = defineEmits<{
  'update:modelValue': [value: boolean]
  'update:images': [value: TenantBanner[]]
}>()

const MAX_BANNERS = 8 // same limit as the API
const CROP_SAVE_MS = 500

const { t, te } = useI18n()
const { smAndDown } = useDisplay()

const items = ref<TenantBanner[]>([...props.images])
const slides = computed(() => bannerSlides(props.tenantId, items.value, props.offsets))
const busy = ref(false)
const uploading = ref(false)
const dragOver = ref(false)
const deletingId = ref('')
const error = ref('')
let cropTimer: ReturnType<typeof setTimeout> | undefined

// A slider still moving is newer than whatever was just saved.
watch(() => props.images, (images) => {
  if (!cropTimer) items.value = [...images]
})

function message(e: any, name = '') {
  const key = `banner_err_${e?.response?.data?.error}`
  return t(te(key) ? key : 'banner_err_generic', { name, max: MAX_BANNERS })
}

async function request(send: () => Promise<{ data: { banners: TenantBanner[] } }>, name = '') {
  try {
    emit('update:images', (await send()).data.banners)
    return true
  } catch (e: any) {
    error.value = message(e, name)
    const current = e?.response?.data?.banners as TenantBanner[] | undefined
    items.value = [...(current ?? props.images)]
    if (current) emit('update:images', current)
    return false
  }
}

const base = () => `/tenants/${encodeURIComponent(props.tenantId)}/banners`

function saveList() {
  clearTimeout(cropTimer)
  cropTimer = undefined
  return request(() => api.put(base(), { banners: items.value.map(({ id, offset }) => ({ id, offset })) }))
}

function crop(index: number, offset: number) {
  items.value = items.value.map((item, i) => (i === index ? { ...item, offset } : item))
  clearTimeout(cropTimer)
  cropTimer = setTimeout(saveList, CROP_SAVE_MS)
}

async function change(task: () => Promise<unknown>) {
  if (busy.value) return
  busy.value = true
  error.value = ''
  try {
    if (cropTimer) await saveList()
    await task()
  } finally {
    busy.value = false
  }
}

const move = (from: number, to: number) => change(() => {
  const next = [...items.value]
  next.splice(to, 0, ...next.splice(from, 1))
  items.value = next
  return saveList()
})

const remove = (id: string) => change(async () => {
  await request(() => api.delete(`${base()}/${encodeURIComponent(id)}`))
  deletingId.value = ''
})

const upload = (files: File[]) => change(async () => {
  uploading.value = true
  try {
    for (const file of files) {
      let photo: Blob
      try {
        photo = await prepareBannerUpload(file)
      } catch {
        error.value = t('banner_err_invalid_image', { name: file.name })
        continue
      }
      const form = new FormData()
      form.append('image', photo, 'banner.jpg')
      if (!await request(() => api.post(base(), form, { headers: { 'Content-Type': 'multipart/form-data' } }), file.name)) break
    }
  } finally {
    uploading.value = false
  }
})

function onPick(event: Event) {
  const input = event.target as HTMLInputElement
  const files = [...(input.files ?? [])]
  input.value = '' // picking the same file again must fire change
  if (files.length) upload(files)
}

function onDrop(event: DragEvent) {
  dragOver.value = false
  const files = [...(event.dataTransfer?.files ?? [])].filter(file => file.type.startsWith('image/'))
  if (files.length) upload(files)
}

async function close() {
  // Saves first: once closed, the page behind would no longer hear the result.
  if (cropTimer && !await saveList()) return
  emit('update:modelValue', false)
}
onBeforeUnmount(() => clearTimeout(cropTimer))
</script>

<style scoped>
.banner-list { display: grid; gap: 16px; margin: 0; padding: 0; list-style: none; }
.banner-row { min-width: 0; }
.banner-row__frame {
  position: relative;
  aspect-ratio: 5 / 1;
  overflow: hidden;
  border-radius: 12px;
  background: rgba(var(--v-theme-on-surface), 0.06);
}
.banner-row__img {
  display: block;
  width: 100%;
  height: 100%;
  object-fit: cover;
  background-size: cover;
  background-position: center;
}
.banner-row__cover {
  position: absolute;
  top: 8px;
  left: 8px;
  padding: 2px 10px;
  border-radius: 999px;
  background: rgba(0, 0, 0, 0.6);
  color: #fff;
  font-size: 0.75rem;
  font-weight: 500;
}
.banner-row__tools { display: flex; align-items: center; gap: 4px; min-height: 44px; padding-top: 4px; }

.banner-defaults { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); gap: 8px; }
.banner-defaults__img { width: 100%; aspect-ratio: 16 / 9; object-fit: cover; border-radius: 10px; opacity: 0.75; }

.banner-drop {
  position: relative;
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 4px;
  margin-top: 20px;
  padding: 22px 16px;
  border: 2px dashed rgba(var(--v-theme-on-surface), 0.24);
  border-radius: 12px;
  text-align: center;
  cursor: pointer;
  transition: border-color 150ms ease, background-color 150ms ease;
}
.banner-drop:hover,
.banner-drop.is-over,
.banner-drop:focus-within {
  border-color: rgb(var(--v-theme-primary));
  background: rgba(var(--v-theme-primary), 0.05);
}
.banner-drop.is-busy { cursor: progress; }
/* Kept in the tab order: the label is its visible face. */
.banner-drop__input { position: absolute; width: 1px; height: 1px; opacity: 0; }

@media (max-width: 599px) {
  .banner-row__frame { aspect-ratio: 3 / 1; }
}
</style>
