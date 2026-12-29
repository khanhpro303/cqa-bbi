<template>
  <!-- Zalo OA always displays the official Zalo brand mark as its placeholder -->
  <v-avatar
    v-if="isZaloOa"
    :size="size"
    :rounded="numericSize < 28 ? true : 'lg'"
    v-bind="$attrs"
  >
    <v-img
      :src="ZALO_LOGO_URL"
      :alt="altText"
      cover
      eager
    />
  </v-avatar>

  <!-- Linked accounts render their avatar when valid, falling back to the channel icon -->
  <v-avatar
    v-else-if="canRenderChannelAvatar"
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
        <v-icon :color="channelTypeBareColor(type)" :size="placeholderIconSize">
          {{ channelTypeIcon(type) }}
        </v-icon>
      </template>
    </v-img>
  </v-avatar>

  <v-icon
    v-else-if="variant === 'bare'"
    :color="channelTypeBareColor(type)"
    :size="size"
    v-bind="$attrs"
  >
    {{ channelTypeIcon(type) }}
  </v-icon>

  <v-avatar
    v-else
    :color="channelTypeColor(type)"
    :size="size"
    v-bind="$attrs"
  >
    <v-icon color="white" :size="badgeIconSize">
      {{ channelTypeIcon(type) }}
    </v-icon>
  </v-avatar>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import {
  ZALO_LOGO_URL,
  avatarFailureKey,
  channelTypeBareColor,
  channelTypeColor,
  channelTypeIcon,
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
const resolvedAvatarUrl = computed(() => normalizeAvatarUrl(props.avatarUrl))
const failureKey = computed(() => avatarFailureKey(props.channelId, resolvedAvatarUrl.value))

const canRenderChannelAvatar = computed(() => {
  if (!resolvedAvatarUrl.value || !isSupportedAvatarUrl(resolvedAvatarUrl.value)) return false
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
const placeholderIconSize = computed(() => (props.variant === 'bare' ? props.size : badgeIconSize.value))
</script>
