<template>
  <v-row dense>
    <v-col cols="12" sm="6">
      <v-autocomplete
        :model-value="address.province_code || null"
        :items="provinces"
        item-title="name"
        item-value="code"
        :label="t('dropship_province')"
        :loading="loadingProvinces"
        :rules="requiredRules"
        :error-messages="provinceError"
        auto-select-first
        @update:model-value="pickProvince"
      />
    </v-col>
    <v-col cols="12" sm="6">
      <v-autocomplete
        :model-value="address.ward_code || null"
        :items="wards"
        item-title="name"
        item-value="code"
        :label="t('dropship_ward')"
        :loading="loadingWards"
        :disabled="!address.province_code"
        :rules="requiredRules"
        :error-messages="wardError"
        auto-select-first
        @update:model-value="pickWard"
      />
    </v-col>
  </v-row>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../../api'
import { matchPlace, type ShippingLocation } from './shipping'

// Province and ward from a shipping source's own list (2-level addresses).
// The parent keeps the names for people and the codes for the source.
interface LocatedAddress {
  province: string
  province_code: string
  ward: string
  ward_code: string
}

const props = defineProps<{ baseUrl: string; provider: string; sandbox: boolean; address: LocatedAddress }>()
const emit = defineEmits<{ change: [value: Partial<LocatedAddress>] }>()
const { t } = useI18n()

const provinces = ref<ShippingLocation[]>([])
const wards = ref<ShippingLocation[]>([])
const loadingProvinces = ref(false)
const loadingWards = ref(false)
const provinceError = ref('')
const wardError = ref('')
const requiredRules = computed(() => [(value: unknown) => !!value || t('dropship_required')])

// A list belongs to one source, environment and parent; an answer that
// arrives after the form moved on is dropped.
function listKey(parent: string) {
  return [props.baseUrl, props.provider, props.sandbox, parent].join('|')
}
const provincesFor = ref('')
const wardsFor = ref('')

async function load(parent: string) {
  const key = listKey(parent)
  let request = locationRequests.get(key)
  if (!request) {
    request = api.get<{ locations: ShippingLocation[] }>(`${props.baseUrl}/locations/${encodeURIComponent(props.provider)}`, {
      params: { sandbox: props.sandbox, parent: parent || undefined },
    }).then(({ data }) => data.locations || [])
    locationRequests.set(key, request)
    request.catch(() => locationRequests.delete(key))
  }
  return request
}

async function loadProvinces() {
  const key = listKey('')
  loadingProvinces.value = true
  provinceError.value = ''
  try {
    const items = await load('')
    if (key !== listKey('')) return
    provinces.value = items
    provincesFor.value = key
  } catch {
    if (key !== listKey('')) return
    provinces.value = []
    provincesFor.value = ''
    provinceError.value = t('dropship_locations_failed')
  } finally {
    if (key === listKey('')) loadingProvinces.value = false
  }
}

async function loadWards(province: string) {
  wards.value = []
  wardsFor.value = ''
  wardError.value = ''
  if (!province) {
    loadingWards.value = false
    return
  }
  const key = listKey(province)
  loadingWards.value = true
  try {
    const items = await load(province)
    if (key === listKey(props.address.province_code)) {
      wards.value = items
      wardsFor.value = key
    }
  } catch {
    if (key === listKey(props.address.province_code)) wardError.value = t('dropship_locations_failed')
  } finally {
    if (key === listKey(props.address.province_code)) loadingWards.value = false
  }
}

function pickProvince(code: string | null) {
  const item = provinces.value.find(province => province.code === code)
  emit('change', { province: item?.name || '', province_code: item?.code || '', ward: '', ward_code: '' })
}

function pickWard(code: string | null) {
  const item = wards.value.find(ward => ward.code === code)
  emit('change', { ward: item?.name || '', ward_code: item?.code || '' })
}

// A name typed elsewhere (a draft the staff assistant prepared) is matched to
// the source's list once it loads; an ambiguous name is left to pick.
// Only a list of the current source is matched against.
watch([provinces, () => props.address.province, () => props.address.province_code], () => {
  if (props.address.province_code || !props.address.province || provincesFor.value !== listKey('')) return
  const item = matchPlace(provinces.value, props.address.province)
  if (item) emit('change', { province: item.name, province_code: item.code })
})
watch([wards, () => props.address.ward, () => props.address.ward_code], () => {
  if (props.address.ward_code || !props.address.ward || wardsFor.value !== listKey(props.address.province_code)) return
  const item = matchPlace(wards.value, props.address.ward)
  if (item) emit('change', { ward: item.name, ward_code: item.code })
})
watch(() => [props.baseUrl, props.provider, props.sandbox], () => { void loadProvinces() }, { immediate: true })
watch(() => [props.baseUrl, props.provider, props.sandbox, props.address.province_code], () => {
  void loadWards(props.address.province_code)
}, { immediate: true })
</script>

<script lang="ts">
// Lists change rarely: one request per list for the page's lifetime.
const locationRequests = new Map<string, Promise<ShippingLocation[]>>()
</script>
