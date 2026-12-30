<!--
  The setup of the company, ticked off as it gets done, for whoever may do it. How
  each person learns the app is the guide (components/guide), not this.
-->
<template>
  <v-sheet v-if="visible" color="indigo-lighten-5" rounded class="d-flex align-center pa-2 mb-4 ga-2">
    <v-icon color="primary" class="flex-shrink-0">mdi-rocket-launch</v-icon>
    <div class="onboarding-steps d-flex align-center ga-1">
      <span class="text-body-2 font-weight-medium" style="white-space: nowrap;">{{ t('setup_name') }}</span>
      <v-chip
        v-for="step in steps"
        :key="step.key"
        size="small"
        :color="step.done ? 'success' : 'default'"
        :variant="step.done ? 'flat' : 'outlined'"
        :prepend-icon="step.done ? 'mdi-check-circle' : 'mdi-circle-outline'"
        @click="goToStep(step)"
      >
        {{ t(`setup_${step.key}`) }}
      </v-chip>
      <v-chip
        v-if="allDone"
        color="success"
        size="small"
        variant="flat"
        prepend-icon="mdi-party-popper"
      >
        {{ t('setup_done') }}
      </v-chip>
    </div>
    <v-btn icon="mdi-close" variant="text" size="x-small" class="flex-shrink-0" :aria-label="t('setup_hide')" :title="t('setup_hide')" @click="dismiss" />
  </v-sheet>
</template>

<script setup lang="ts">
import { ref, computed, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import api from '../api'
import { useAuthStore } from '../stores/auth'
import { readJsonStorage, writeJsonStorage } from '../utils/storage'

const route = useRoute()
const router = useRouter()
const auth = useAuthStore()
const { t } = useI18n()
const tenantId = computed(() => route.params.tenantId as string)

interface OnboardingStep {
  key: string
  done: boolean
}

interface CachedOnboarding {
  dismissed: boolean
  steps: OnboardingStep[]
}

const onboardingCacheKey = (id: string) => `cqa_onboarding_status:${id}`

/** Where each step is done. A step stays out for whoever cannot do it there. */
const PLACES: Record<string, { link: string; can: () => boolean }> = {
  channel: { link: 'channels', can: () => auth.canEdit('channels') },
  sync: { link: 'channels', can: () => auth.canEdit('channels') },
  // Only an owner can save the AI keys (Settings.vue).
  ai: { link: 'settings?tab=ai', can: () => auth.tenantPerms.role === 'owner' },
  job: { link: 'jobs/create', can: () => auth.canEdit('jobs') },
  run: { link: 'jobs', can: () => auth.canEdit('jobs') },
}

const saved = ref<OnboardingStep[]>([])
const steps = computed(() => saved.value.filter(step => PLACES[step.key]?.can()))
const dismissed = ref(false)
const loaded = ref(false)
let activeRequestId = 0

const visible = computed(() => {
  if (!loaded.value || dismissed.value) return false
  // Somebody with nothing left to do here does not wait for the others.
  return allDone.value ? steps.value.length > 0 : steps.value.some(step => !step.done)
})

// Of the company, also the steps this person does not see.
const allDone = computed(() => saved.value.every(step => step.done))

function hydrateFromCache(id: string) {
  const cached = readJsonStorage<CachedOnboarding>(onboardingCacheKey(id))
  if (cached && Array.isArray(cached.steps)) {
    saved.value = cached.steps
    dismissed.value = Boolean(cached.dismissed)
    loaded.value = true
    return
  }
  saved.value = []
  dismissed.value = false
  loaded.value = false
}

async function loadOnboarding() {
  const id = tenantId.value
  if (!id) return
  const requestId = ++activeRequestId
  try {
    const { data } = await api.get(`/tenants/${id}/onboarding-status`)
    if (requestId !== activeRequestId || tenantId.value !== id) return
    const nextSteps = Array.isArray(data.steps) ? data.steps : []
    const nextDismissed = Boolean(data.dismissed)
    saved.value = nextSteps
    dismissed.value = nextDismissed
    loaded.value = true
    writeJsonStorage(onboardingCacheKey(id), {
      dismissed: nextDismissed,
      steps: nextSteps,
    })
  } catch {
    if (requestId === activeRequestId && !loaded.value) {
      loaded.value = false
    }
  }
}

watch(
  () => [tenantId.value, route.path] as const,
  ([id], prev) => {
    if (!id) {
      saved.value = []
      dismissed.value = false
      loaded.value = false
      return
    }
    if (!prev || prev[0] !== id) {
      hydrateFromCache(id)
    }
    loadOnboarding()
  },
  { immediate: true },
)

function goToStep(step: OnboardingStep) {
  if (!step.done) {
    router.push(`/${tenantId.value}/${PLACES[step.key]!.link}`)
  }
}

async function dismiss() {
  const id = tenantId.value
  dismissed.value = true
  if (id) {
    writeJsonStorage(onboardingCacheKey(id), {
      dismissed: true,
      steps: saved.value,
    })
  }
  try {
    await api.put(`/tenants/${id}/settings`, {
      key: 'onboarding_dismissed',
      value: 'true',
    })
  } catch { /* ignore */ }
}
</script>

<style scoped>
.onboarding-steps {
  overflow-x: auto;
  flex-wrap: nowrap;
  -webkit-overflow-scrolling: touch;
  scrollbar-width: none;
  min-width: 0;
}
.onboarding-steps::-webkit-scrollbar {
  display: none;
}
</style>
