<!-- The vendors that rent out browsers, part of the shared browser settings.
     Keys and the choice wait for the Save button of the page around this. -->
<template>
  <div data-testid="browser-vendors">
    <p class="vendor-text">{{ t(optional ? 'bw_vendors_desc_optional' : 'bw_vendors_desc') }}</p>

    <section v-for="vendor in vendors" :key="vendor.key" class="cqa-panel vendor" :aria-label="vendor.name" :data-testid="`vendor-${vendor.key}`">
      <div class="vendor-head">
        <img :src="vendor.logo" alt="" width="24" height="24">
        <strong>{{ vendor.name }}</strong>
        <span class="cqa-pill" :class="vendor.hasKey ? 'is-success' : 'is-quiet'">{{ t(vendor.hasKey ? 'bw_key_ready' : 'bw_key_none') }}</span>
      </div>
      <p class="vendor-text">{{ t(`bw_${vendor.key}_desc`) }}</p>
      <template v-if="canSetKey">
        <div class="vendor-fields" :class="{ 'has-two': vendor.key === 'kitesurf' }">
          <v-text-field
            v-if="vendor.key === 'steel'"
            v-model="steelKey"
            :label="t(vendor.hasKey ? 'bw_steel_key_new' : 'bw_steel_key')"
            :placeholder="vendor.hasKey ? '••••••••' : ''"
            :persistent-placeholder="vendor.hasKey"
            type="password"
            autocomplete="new-password"
            density="compact"
            :hint="vendor.hasKey ? t(steelKey.trim() ? 'bw_steel_replace' : 'bw_key_keep') : undefined"
            persistent-hint
            hide-details="auto"
            :error-messages="errors.key"
            data-field
            data-testid="steel-key"
            @update:model-value="emit('fixed', 'key')"
            @keydown.enter.prevent="emit('submit')"
          />
          <template v-else>
            <v-text-field
              v-model="accountId"
              :label="t('bw_kitesurf_account')"
              :placeholder="vendor.hasKey ? '••••••••' : ''"
              :persistent-placeholder="vendor.hasKey"
              autocomplete="off"
              spellcheck="false"
              density="compact"
              :hint="vendor.hasKey ? t(accountId.trim() || apiToken.trim() ? 'bw_kitesurf_replace' : 'bw_key_keep') : undefined"
              persistent-hint
              hide-details="auto"
              :error-messages="errors.kitesurf_account"
              data-field
              data-testid="kitesurf-account"
              @update:model-value="emit('fixed', 'kitesurf_account')"
              @keydown.enter.prevent="emit('submit')"
            />
            <v-text-field
              v-model="apiToken"
              :label="t('bw_kitesurf_token')"
              :placeholder="vendor.hasKey ? '••••••••' : ''"
              :persistent-placeholder="vendor.hasKey"
              type="password"
              autocomplete="new-password"
              density="compact"
              hide-details="auto"
              :error-messages="errors.kitesurf_token"
              data-field
              data-testid="kitesurf-key"
              @update:model-value="emit('fixed', 'kitesurf_token')"
              @keydown.enter.prevent="emit('submit')"
            />
          </template>
          <v-btn v-if="vendor.hasKey" variant="text" color="error" :aria-label="t('bw_key_clear', { vendor: vendor.name })" :data-testid="`${vendor.key}-clear`" @click="emit('remove', vendor.key)">{{ t('bw_remove') }}</v-btn>
        </div>
        <a :href="vendor.keyURL" target="_blank" rel="noopener noreferrer" class="vendor-link">{{ t(`bw_${vendor.key}_get_key`) }}</a>
      </template>
    </section>
    <p v-if="!canSetKey" class="text-body-2" data-testid="vendor-owner-only">{{ t('bw_key_owner') }}</p>

    <template v-if="choice">
      <h4 class="text-body-1 font-weight-medium mt-4">{{ t('bw_vendor_choice') }}</h4>
      <v-radio-group v-model="preferred" :aria-label="t('bw_vendor_choice')" :disabled="readonly" color="primary" density="compact" hide-details data-testid="vendor-choice">
        <v-radio v-for="vendor in vendors" :key="vendor.key" :value="vendor.key">
          <template #label><img :src="vendor.logo" alt="" width="18" height="18" class="me-2">{{ vendor.name }}</template>
        </v-radio>
      </v-radio-group>
      <p class="vendor-text mt-1 mb-0">{{ t('bw_vendor_choice_hint') }}</p>
    </template>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { BROWSER_VENDORS, type BrowserTenantSettings, type BrowserVendor } from './browserTypes'

const props = defineProps<{
  steel: BrowserTenantSettings['steel']
  kitesurf: BrowserTenantSettings['kitesurf']
  /** The server can open browsers without a vendor too. */
  optional: boolean
  /** There are keys for both vendors, saved or about to be. */
  choice: boolean
  canSetKey: boolean
  readonly?: boolean
  errors: Record<string, string>
}>()
const emit = defineEmits<{ fixed: [name: string]; remove: [vendor: BrowserVendor]; submit: [] }>()
const steelKey = defineModel<string>('steelKey', { required: true })
const accountId = defineModel<string>('accountId', { required: true })
const apiToken = defineModel<string>('apiToken', { required: true })
const preferred = defineModel<BrowserVendor | ''>('preferred', { required: true })
const { t } = useI18n()

const vendors = computed(() => (['steel', 'kitesurf'] as const).flatMap(key => {
  const state = props[key]
  return state ? [{ key, hasKey: state.has_key, ...BROWSER_VENDORS[key] }] : []
}))
</script>

<style scoped>
.vendor-text { margin: 0 0 12px; color: var(--cqa-muted); font-size: 0.875rem; line-height: 1.5; }
.vendor { padding: 12px; margin-bottom: 12px; }
.vendor .vendor-text { margin-bottom: 10px; }
.vendor .vendor-text:last-child { margin-bottom: 0; }
.vendor-head { display: flex; align-items: center; flex-wrap: wrap; gap: 8px; margin-bottom: 4px; }
.vendor-head img { flex: none; object-fit: contain; }
.vendor-head .cqa-pill { margin-left: auto; }
.vendor-fields { display: grid; grid-template-columns: minmax(0, 520px) auto; align-items: start; justify-content: start; gap: 8px; }
.vendor-fields.has-two { grid-template-columns: repeat(2, minmax(0, 1fr)) auto; justify-content: stretch; }
.vendor-link { display: inline-block; margin-top: 8px; font-size: 0.875rem; }
/* The card around this names the container. */
@container browser-settings (max-width: 560px) {
  .vendor-fields, .vendor-fields.has-two { grid-template-columns: minmax(0, 1fr); }
  .vendor-fields > .v-btn { justify-self: start; }
  .vendor-link { padding: 6px 0; margin-top: 2px; }
}
</style>
