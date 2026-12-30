<template>
  <!-- A linked account renders its photo. Zalo OA always displays the Zalo logo. -->
  <v-avatar
    v-if="canRenderChannelAvatar"
    :size="size"
    v-bind="$attrs"
  >
    <v-img
      :key="resolvedAvatarUrl"
      :src="resolvedAvatarUrl"
      :alt="altText"
      cover
      eager
      @error="markAvatarFailed"
    >
      <template #placeholder>
        <img v-if="logoUrl" class="channel-logo" :src="logoUrl" alt="" />
      </template>
    </v-img>
  </v-avatar>

  <!-- Without a photo, the logo of the app -->
  <v-avatar
    v-else-if="logoUrl"
    :size="size"
    :rounded="numericSize < 28 ? true : 'lg'"
    v-bind="$attrs"
  >
    <v-img
      :src="logoUrl"
      :alt="altText"
      cover
      eager
    />
  </v-avatar>

  <!-- A type we do not know, such as that of a deleted channel -->
  <v-icon
    v-else-if="variant === 'bare'"
    color="medium-emphasis"
    :size="size"
    v-bind="$attrs"
  >
    mdi-chat
  </v-icon>

  <v-avatar
    v-else
    color="green"
    :size="size"
    v-bind="$attrs"
  >
    <v-icon color="white" :size="badgeIconSize">
      mdi-chat
    </v-icon>
  </v-avatar>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import {
  avatarFailureKey,
  channelLogoUrl,
  isSupportedAvatarUrl,
  isZaloOaChannel,
  normalizeAvatarUrl,
  normalizeChannelType,
} from '../../utils/channel'

defineOptions({ inheritAttrs: false })

const props = withDefaults(defineProps<{
  channelType?: string
  channelId?: string
  avatarUrl?: string | null
  name?: string
  size?: string | number
  variant?: 'bare' | 'badge'
}>(), {
  channelType: '',
  channelId: '',
  avatarUrl: '',
  name: '',
  size: '32',
  variant: 'badge',
})

const failedAvatarKeys = ref<Record<string, boolean>>({})

const type = computed(() => normalizeChannelType(props.channelType))
const isZaloOa = computed(() => isZaloOaChannel(type.value))
const logoUrl = computed(() => channelLogoUrl(type.value))
const resolvedAvatarUrl = computed(() => normalizeAvatarUrl(props.avatarUrl))
const failureKey = computed(() => avatarFailureKey(props.channelId, resolvedAvatarUrl.value))

const canRenderChannelAvatar = computed(() => {
  if (isZaloOa.value || !resolvedAvatarUrl.value || !isSupportedAvatarUrl(resolvedAvatarUrl.value)) return false
  return !failedAvatarKeys.value[failureKey.value]
})

function markAvatarFailed() {
  if (!resolvedAvatarUrl.value) return
  failedAvatarKeys.value[failureKey.value] = true
}

const altText = computed(() => {
  if (props.name) return props.name
  if (isZaloOa.value) return 'Zalo OA'
  if (type.value === 'personal_zalo_import') return 'Zalo cá nhân'
  if (type.value === 'facebook') return 'Messenger'
  return ({ instagram: 'Instagram', shopee: 'Shopee' } as Record<string, string>)[type.value] ?? type.value
})

const numericSize = computed(() => {
  const parsed = Number(props.size)
  return Number.isFinite(parsed) && parsed > 0 ? parsed : 32
})

const badgeIconSize = computed(() => (numericSize.value < 28 ? Math.round(numericSize.value * 0.62) : Math.round(numericSize.value / 2)))
</script>

<style scoped>
.channel-logo { display: block; width: 100%; height: 100%; }
</style>
