<!-- What a person may see and change, feature by feature. It edits `permissions` in place. -->
<template>
  <div class="perm">
    <div v-if="role === 'member'" class="perm-presets" role="group" :aria-label="$t('up_preset')" :data-testid="presetTestid">
      <button v-for="preset in PERMISSION_PRESETS" :key="preset.key" type="button" :aria-pressed="current === preset.key" @click="apply(preset.key)">
        <v-icon size="20">{{ preset.icon }}</v-icon>
        <span>{{ preset.label }}<small>{{ $t('up_preset_count', { n: Object.values(preset.permissions).filter(Boolean).length }) }}</small></span>
        <v-icon v-if="current === preset.key" class="perm-check" size="16">mdi-check-circle</v-icon>
      </button>
    </div>
    <p v-if="role === 'admin'" class="perm-note"><v-icon size="18">mdi-information-outline</v-icon>{{ $t('users_admin_ai_grants') }}</p>
    <p class="perm-note"><v-icon size="18">mdi-message-star-outline</v-icon>{{ $t('up_chat_follows') }}</p>

    <div class="perm-areas" :class="{ 'is-single': areas.length < 2 }">
      <section v-for="area in areas" :key="area.key" class="cqa-panel perm-area">
        <h3>{{ $t(`up_area_${area.key}`) }}<span v-if="area.key === 'ai' && role === 'member'">{{ $t('up_owner_only') }}</span></h3>
        <div v-for="feature in area.features" :key="feature.key" class="perm-row" :data-testid="`permission-${feature.key}`">
          <img v-if="feature.logo" class="perm-icon is-logo" :class="{ 'is-on': levelOf(feature.key) }" :src="feature.logo" alt="" width="20" height="20">
          <v-icon v-else class="perm-icon" :class="{ 'is-on': levelOf(feature.key) }" size="20">{{ feature.icon }}</v-icon>
          <div class="perm-words"><strong>{{ feature.label }}</strong><span>{{ feature.hint }}</span></div>
          <div class="perm-level" role="radiogroup" :aria-label="feature.label" :style="{ '--at': levelOf(feature.key) }">
            <label v-for="(level, i) in LEVELS" :key="level" :class="{ 'is-on': levelOf(feature.key) === i }">
              <input type="radio" :name="`${id}-${feature.key}`" :value="level" :checked="levelOf(feature.key) === i" :aria-label="`${feature.label} — ${$t(LABELS[i]!)}`" @change="permissions[feature.key] = level">
              {{ $t(LABELS[i]!) }}
            </label>
          </div>
        </div>
      </section>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, useId } from 'vue'
import { PERMISSION_AREAS, PERMISSION_GROUPS, PERMISSION_PRESETS, matchingPreset, permissionFeatures, presetPermissions } from '../../utils/memberPermissions'

const props = defineProps<{ role?: string; owner: boolean; presetTestid?: string }>()
const permissions = defineModel<Record<string, string>>({ required: true })
const id = useId()

const LEVELS = ['', 'r', 'rw'] as const
const LABELS = ['up_none', 'view', 'edit'] as const
const levelOf = (key: string) => (permissions.value[key]?.includes('w') ? 2 : permissions.value[key]?.includes('r') ? 1 : 0)
const current = computed(() => matchingPreset(permissions.value))
const areas = computed(() => {
  const features = permissionFeatures(props.role, props.owner)
  return PERMISSION_AREAS.map(key => ({ key, features: features.filter(feature => feature.area === key) })).filter(area => area.features.length)
})
/** A preset fills in the work features; what only the owner grants stays as it is. */
function apply(key: string) {
  const preset = presetPermissions(key)
  if (preset) for (const group of PERMISSION_GROUPS) if (!group.protected) permissions.value[group.key] = preset[group.key] || ''
}
</script>

<style scoped>
.perm { letter-spacing: normal; }
.perm-presets { display: grid; grid-template-columns: repeat(4, 1fr); gap: 10px; margin-bottom: 16px; }
.perm-presets button {
  position: relative;
  display: flex;
  align-items: center;
  gap: 10px;
  min-width: 0;
  padding: 10px 12px;
  border: 1px solid var(--cqa-line);
  border-radius: var(--cqa-radius-inner);
  background: rgb(var(--v-theme-surface));
  color: inherit;
  font: 600 .875rem/1.35 var(--cqa-font);
  text-align: start;
  cursor: pointer;
  transition: border-color .15s ease, background-color .15s ease;
}
.perm-presets button > .v-icon:first-child { color: var(--cqa-muted); }
.perm-presets button:hover { border-color: rgba(var(--v-theme-on-surface), .28); }
.perm-presets button[aria-pressed='true'] { border-color: rgb(var(--v-theme-primary)); background: rgba(var(--v-theme-primary), .05); }
.perm-presets button[aria-pressed='true'] > .v-icon { color: rgb(var(--v-theme-primary)); }
.perm-presets button:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: 2px; }
.perm-presets span { flex: 1; min-width: 0; }
.perm-presets small { display: block; color: var(--cqa-muted); font-size: .75rem; font-weight: 400; }
.perm-note { display: flex; gap: 8px; margin: 0 0 14px; color: var(--cqa-muted); }
.perm-areas { columns: 2; column-gap: 14px; }
.perm-areas.is-single { columns: 1; }
.perm-area { break-inside: avoid; margin-bottom: 14px; }
.perm-area h3 { display: flex; align-items: baseline; justify-content: space-between; gap: 8px; margin: 0; padding: 9px 14px; background: var(--cqa-tint); font-size: .8125rem; font-weight: 650; }
.perm-area h3 span { color: var(--cqa-muted); font-size: .75rem; font-weight: 400; }
.perm-row { display: flex; align-items: center; gap: 10px; padding: 9px 10px 9px 14px; border-top: 1px solid var(--cqa-line); }
.perm-icon { flex: none; color: rgba(var(--v-theme-on-surface), .34); transition: color .2s ease; }
.perm-icon.is-on { color: rgb(var(--v-theme-primary)); }
.perm-icon.is-logo { border-radius: 5px; opacity: .45; transition: opacity .2s ease; }
.perm-icon.is-logo.is-on { opacity: 1; }
.perm-words { flex: 1; min-width: 0; }
.perm-words strong { display: block; font-size: .875rem; font-weight: 600; line-height: 1.35; }
.perm-words span { display: block; color: var(--cqa-muted); font-size: .75rem; line-height: 1.4; }
/* Three steps on one track; the thumb slides to the chosen one. */
.perm-level { position: relative; display: grid; grid-template-columns: repeat(3, 1fr); flex: none; width: 156px; padding: 3px; border-radius: 10px; background: rgba(var(--v-theme-on-surface), .07); }
.perm-level::before {
  content: '';
  position: absolute;
  inset: 3px auto 3px 3px;
  width: calc((100% - 6px) / 3);
  border-radius: 8px;
  background: rgb(var(--v-theme-surface));
  box-shadow: 0 1px 3px rgba(15, 23, 42, .18);
  translate: calc(var(--at) * 100%) 0;
  transition: translate .22s cubic-bezier(.3, .8, .3, 1);
}
.v-theme--dark .perm-level::before { background: rgba(var(--v-theme-on-surface), .18); }
.perm-level label { position: relative; display: grid; place-items: center; height: 28px; border-radius: 8px; color: var(--cqa-muted); font-size: .8125rem; font-weight: 550; cursor: pointer; }
.perm-level label.is-on { color: rgb(var(--v-theme-on-surface)); }
.perm-level label.is-on:not(:first-child) { color: color-mix(in srgb, rgb(var(--v-theme-primary)) 80%, rgb(var(--v-theme-on-surface))); }
.perm-level input { position: absolute; inset: 0; margin: 0; opacity: 0; cursor: pointer; }
.perm-level label:focus-within:has(:focus-visible) { outline: 2px solid rgb(var(--v-theme-primary)); }
@media (max-width: 839.98px) {
  .perm-areas { columns: 1; }
  .perm-presets { grid-template-columns: repeat(2, 1fr); }
}
@media (max-width: 599.98px) {
  .perm-presets { grid-template-columns: 1fr; gap: 8px; }
  .perm-level { width: 138px; }
}
@media (prefers-reduced-motion: reduce) { .perm-level::before, .perm-icon { transition: none; } }
</style>
