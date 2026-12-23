<template>
  <v-dialog
    :model-value="modelValue"
    max-width="480"
    scrollable
    :fullscreen="xs"
    :persistent="saving || !!photo"
    @update:model-value="emit('update:modelValue', $event)"
  >
    <v-card data-testid="avatar-dialog">
      <v-card-title class="d-flex align-center">
        {{ $t('avatar_title') }}
        <v-spacer />
        <v-btn icon="mdi-close" size="small" variant="text" :disabled="saving" :aria-label="$t('cancel')" @click="emit('update:modelValue', false)" />
      </v-card-title>
      <v-tabs v-model="tab" class="flex-grow-0 flex-shrink-0" color="primary" grow :disabled="saving">
        <v-tab value="photo" prepend-icon="mdi-image-outline">{{ $t('avatar_tab_photo') }}</v-tab>
        <v-tab value="mascot" prepend-icon="mdi-paw">{{ $t('avatar_tab_mascot') }}</v-tab>
      </v-tabs>
      <v-divider />

      <v-card-text class="avatar-body">
        <v-alert v-if="error" type="error" variant="tonal" density="compact" class="mb-3">{{ error }}</v-alert>

        <template v-if="tab === 'photo'">
          <template v-if="photo">
            <AvatarCropper ref="cropper" :photo="photo" />
            <div class="d-flex align-center flex-wrap ga-2 mt-1">
              <span class="text-body-2 text-medium-emphasis flex-grow-1">{{ $t('avatar_crop_hint') }}</span>
              <v-btn size="small" variant="text" prepend-icon="mdi-image-refresh-outline" :disabled="saving" @click="input?.click()">{{ $t('avatar_other_photo') }}</v-btn>
            </div>
          </template>
          <button
            v-else
            type="button"
            class="avatar-drop"
            :class="{ 'is-over': dragOver }"
            :disabled="reading"
            @click="input?.click()"
            @dragover.prevent="dragOver = true"
            @dragleave="dragOver = false"
            @drop.prevent="onDrop"
          >
            <v-progress-circular v-if="reading" indeterminate size="30" width="3" color="primary" />
            <v-icon v-else size="34" color="primary" aria-hidden="true">mdi-image-plus-outline</v-icon>
            <span class="font-weight-medium">{{ $t('avatar_choose_photo') }}</span>
            <span class="text-body-2 text-medium-emphasis">{{ $t('avatar_choose_hint') }}</span>
          </button>
          <input ref="input" type="file" accept="image/*" hidden data-testid="avatar-file" @change="onPick">
        </template>

        <div v-else class="mascots">
          <button
            v-for="(item, i) in mascots"
            :key="item.name"
            type="button"
            class="mascot"
            :aria-label="$t('avatar_mascot_n', { n: i + 1 })"
            :aria-pressed="mascot === item.name"
            :data-testid="`mascot-${item.name}`"
            @click="mascot = item.name"
          >
            <img :src="item.url" alt="" width="256" height="256" loading="lazy" decoding="async" draggable="false">
          </button>
        </div>
      </v-card-text>

      <v-divider />
      <v-card-actions class="px-4">
        <v-btn v-if="hasOwn" variant="text" :disabled="saving" data-testid="avatar-remove" @click="save(null)">
          <template v-if="user?.zalo_avatar" #prepend><IdentityAvatar :src="user.zalo_avatar" :name="user.name" size="24" /></template>
          {{ $t(user?.zalo_avatar ? 'avatar_use_zalo' : 'avatar_remove') }}
        </v-btn>
        <v-spacer />
        <v-btn class="px-4" color="primary" variant="flat" :loading="saving" :disabled="!ready" data-testid="avatar-save" @click="submit">{{ $t('avatar_save') }}</v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>

<script setup lang="ts">
import { computed, ref, shallowRef, watch } from 'vue'
import { useDisplay } from 'vuetify'
import { useI18n } from 'vue-i18n'
import AvatarCropper from './AvatarCropper.vue'
import IdentityAvatar from '../channels/IdentityAvatar.vue'
import { useAuthStore } from '../../stores/auth'
import { mascots } from '../../utils/avatar'
import { photoToCanvas } from '../../utils/photo'

const props = defineProps<{ modelValue: boolean }>()
const emit = defineEmits<{ 'update:modelValue': [value: boolean] }>()

// Sharp at the deepest zoom, and light enough to drag smoothly on a phone.
const WORKING_SIDE = 2048

const { t, te } = useI18n()
const { xs } = useDisplay()
const authStore = useAuthStore()
const user = computed(() => authStore.user)
const hasOwn = computed(() => !!user.value?.avatar && user.value.avatar !== user.value.zalo_avatar)
const currentMascot = computed(() => mascots.find(item => `mascot:${item.name}` === user.value?.avatar)?.name || '')

const tab = ref<'photo' | 'mascot'>('photo')
const input = ref<HTMLInputElement>()
const cropper = ref<InstanceType<typeof AvatarCropper>>()
const photo = shallowRef<HTMLCanvasElement | null>(null)
const mascot = ref('')
const reading = ref(false)
const dragOver = ref(false)
const saving = ref(false)
const error = ref('')
const ready = computed(() => (tab.value === 'photo' ? !!photo.value : !!mascot.value && mascot.value !== currentMascot.value))

watch(() => props.modelValue, open => {
  if (!open) return
  photo.value = null
  error.value = ''
  mascot.value = currentMascot.value
  tab.value = currentMascot.value ? 'mascot' : 'photo'
}, { immediate: true })

async function read(file?: File) {
  if (!file || reading.value) return
  reading.value = true
  error.value = ''
  try {
    photo.value = await photoToCanvas(file, WORKING_SIDE)
  } catch {
    error.value = t('avatar_err_invalid_image')
  } finally {
    reading.value = false
  }
}

function onPick(event: Event) {
  const picker = event.target as HTMLInputElement
  void read(picker.files?.[0])
  picker.value = '' // picking the same file again must fire change
}

function onDrop(event: DragEvent) {
  dragOver.value = false
  void read(event.dataTransfer?.files[0])
}

async function save(next: Blob | string | null) {
  saving.value = true
  error.value = ''
  try {
    await authStore.updateAvatar(next)
    emit('update:modelValue', false)
  } catch (e: any) {
    const key = `avatar_err_${e?.response?.data?.error}`
    error.value = t(te(key) ? key : 'avatar_err_generic')
  } finally {
    saving.value = false
  }
}

async function submit() {
  if (tab.value === 'mascot') return save(mascot.value)
  try {
    await save(await cropper.value!.result())
  } catch {
    error.value = t('avatar_err_generic')
  }
}
</script>

<style scoped>
/* Both tabs share one height, so the dialog does not jump between them. */
.avatar-body { min-height: 412px; }

.avatar-drop {
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 6px;
  width: 100%;
  min-height: 300px;
  padding: 24px 16px;
  border: 2px dashed rgba(var(--v-theme-on-surface), 0.24);
  border-radius: 12px;
  background: none;
  color: inherit;
  text-align: center;
  cursor: pointer;
  transition: border-color 150ms ease, background-color 150ms ease;
}
.avatar-drop:hover,
.avatar-drop.is-over,
.avatar-drop:focus-visible {
  border-color: rgb(var(--v-theme-primary));
  background: rgba(var(--v-theme-primary), 0.05);
  outline: none;
}

.mascots { display: grid; grid-template-columns: repeat(auto-fill, minmax(60px, 1fr)); gap: 12px; }
.mascot {
  position: relative;
  padding: 0;
  border: 0;
  border-radius: 50%;
  background: none;
  cursor: pointer;
  transition: transform 150ms ease;
}
.mascot img { display: block; width: 100%; height: auto; border-radius: 50%; }
.mascot:hover { transform: scale(1.06); }
.mascot:focus-visible { outline: 2px solid rgb(var(--v-theme-on-surface)); outline-offset: 3px; }
.mascot[aria-pressed='true'] { box-shadow: 0 0 0 3px rgb(var(--v-theme-surface)), 0 0 0 6px rgb(var(--v-theme-primary)); }
@media (prefers-reduced-motion: reduce) { .mascot { transition: none; } }
</style>
