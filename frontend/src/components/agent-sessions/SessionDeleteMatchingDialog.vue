<template>
  <v-dialog :model-value="modelValue" max-width="520" @update:model-value="(open: boolean) => $emit('update:modelValue', open)">
    <v-card data-testid="delete-matching-dialog">
      <v-card-title class="text-h6">{{ $t('as_delete_matching_title') }}</v-card-title>
      <v-card-text>
        <div class="text-body-2 mb-2">{{ $t('as_delete_matching_scope') }}</div>
        <div class="d-flex flex-wrap ga-1 mb-4" data-testid="delete-matching-scope">
          <v-chip v-for="label in scopeLabels" :key="label" size="small" variant="tonal">{{ label }}</v-chip>
          <v-chip v-if="!scopeLabels.length" size="small" variant="tonal">{{ $t('as_delete_matching_all') }}</v-chip>
        </div>
        <v-select
          v-model="age"
          :items="ageItems"
          :label="$t('as_delete_matching_age')"
          density="compact"
          variant="outlined"
          hide-details
          class="mb-4"
          data-testid="delete-matching-age"
        />
        <v-progress-linear v-if="counting" indeterminate color="primary" class="mb-3" />
        <v-alert v-else-if="countError" type="error" variant="tonal" density="compact" data-testid="delete-matching-error">{{ countError }}</v-alert>
        <v-alert v-else-if="count !== null" :type="count ? 'warning' : 'info'" variant="tonal" density="compact" data-testid="delete-matching-count">
          <div>{{ count ? $t('as_delete_matching_count', { n: count }) : $t('as_delete_matching_none') }}</div>
          <div v-if="more" class="text-caption mt-1">{{ $t('as_delete_matching_more', { n: count }) }}</div>
        </v-alert>
        <div class="text-caption text-medium-emphasis mt-3">{{ $t('as_delete_kept_note') }}</div>
      </v-card-text>
      <v-card-actions>
        <v-spacer />
        <v-btn variant="text" :disabled="deleting" @click="$emit('update:modelValue', false)">{{ $t('cancel') }}</v-btn>
        <v-btn color="error" variant="flat" :loading="deleting" :disabled="!count || counting" data-testid="delete-matching-confirm" @click="confirm">
          {{ $t('as_delete_n', { n: count || 0 }) }}
        </v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../../api'
import type { BulkDelete } from './types'

// Deletes the runs the list's filters select, older than a chosen age. It
// counts first (dry run) and deletes with the same cut-off it counted, so
// runs that arrive meanwhile stay. The server decides what may go.
const props = defineProps<{
  modelValue: boolean
  tenantId: string
  filters: Record<string, string | undefined>
  scopeLabels: string[]
}>()
const emit = defineEmits<{
  (event: 'update:modelValue', open: boolean): void
  (event: 'deleted', count: number, more: boolean): void
  (event: 'notify', text: string, color?: string): void
}>()
const { t } = useI18n()

const AGES = [0, 1, 7, 30, 90]
const DAY_MS = 24 * 60 * 60 * 1000
const age = ref(7)
const count = ref<number | null>(null)
const more = ref(false)
const counting = ref(false)
const deleting = ref(false)
const countError = ref('')
let before = ''
let version = 0

const ageItems = computed(() => AGES.map(days => ({
  title: days ? t('as_delete_matching_older', { n: days }) : t('as_delete_matching_any_age'),
  value: days,
})))

function request(dryRun: boolean) {
  return api.post<BulkDelete>(`/tenants/${props.tenantId}/agent-sessions/delete-matching`, null, {
    params: { ...props.filters, before, dry_run: dryRun ? 1 : undefined },
  })
}

async function countMatching() {
  const current = ++version
  before = new Date(Date.now() - age.value * DAY_MS).toISOString()
  counting.value = true
  countError.value = ''
  count.value = null
  try {
    const { data } = await request(true)
    if (current !== version) return
    count.value = data?.count || 0
    more.value = !!data?.more
  } catch {
    if (current === version) countError.value = t('as_delete_count_failed')
  } finally {
    if (current === version) counting.value = false
  }
}

async function confirm() {
  if (!count.value || deleting.value || counting.value) return
  deleting.value = true
  try {
    const { data } = await request(false)
    emit('deleted', data?.count || 0, !!data?.more)
    emit('update:modelValue', false)
  } catch {
    emit('notify', t('as_delete_failed'), 'error')
  } finally {
    deleting.value = false
  }
}

watch(() => props.modelValue, open => { if (open) void countMatching() }, { immediate: true })
watch(age, () => { if (props.modelValue) void countMatching() })

defineExpose({ age, count, more, countMatching, confirm })
</script>
