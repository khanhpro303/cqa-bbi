<script setup lang="ts" generic="T extends string">
/**
 * The head of a floating card: a few counts side by side that filter what is
 * below. Without a chosen value they only tell, and nothing can be pressed.
 */
export interface StatusTile<V extends string = string> {
  value: V
  label: string
  icon: string
  /** Left out while the number is still unknown. */
  count?: number | string
  tone?: 'primary' | 'success' | 'warning' | 'error' | 'info'
}

defineProps<{
  label: string
  items: readonly StatusTile<T>[]
  /** Prefix of the `data-testid` of each tile. */
  testid?: string
}>()
const chosen = defineModel<T>()

const shown = (count?: number | string) => typeof count === 'number' ? count.toLocaleString('vi') : count ?? '–'
</script>

<template>
  <div class="status-tiles">
    <div class="strip" :class="{ 'is-three': items.length === 3 }" :style="{ '--tiles': items.length }" role="group" :aria-label="label">
      <component :is="chosen === undefined ? 'div' : 'button'" v-for="item in items" :key="item.value" class="status"
        :type="chosen === undefined ? undefined : 'button'" :style="item.tone && { '--tone': `var(--v-theme-${item.tone})` }"
        :class="{ 'is-plain': !item.tone }" :aria-pressed="chosen === undefined ? undefined : chosen === item.value"
        :data-testid="testid && `${testid}-${item.value}`" @click="chosen !== undefined && (chosen = item.value)">
        <span class="status-icon" aria-hidden="true"><v-icon size="20">{{ item.icon }}</v-icon></span>
        <span class="status-text">
          <!-- A new number rolls in, so a refresh or another filter is noticed. -->
          <span class="status-count"><span :key="shown(item.count)">{{ shown(item.count) }}</span></span>
          <span class="status-name">{{ item.label }}</span>
        </span>
      </component>
    </div>
  </div>
</template>

<style scoped>
.status-tiles { container: status-tiles / inline-size; border-bottom: 1px solid var(--cqa-line); }
/* The gaps are the lines, so tiles are divided however many rows they take. */
.strip { display: grid; gap: 1px; grid-template-columns: repeat(var(--tiles), minmax(0, 1fr)); background: var(--cqa-line); }
.status {
  --tone: var(--v-theme-on-surface);
  position: relative; display: flex; align-items: center; gap: 12px; min-width: 0; padding: 13px 20px;
  border: 0; background: rgb(var(--v-theme-surface)); color: inherit; font: inherit; text-align: start;
}
button.status { cursor: pointer; }
button.status::after {
  content: ''; position: absolute; inset: auto 0 0; height: 3px; border-radius: 3px 3px 0 0;
  background: rgb(var(--v-theme-primary)); transform: scaleX(0); transition: transform .25s cubic-bezier(.2, .8, .2, 1);
}
button.status[aria-pressed='true']::after { transform: none; }
button.status:hover, button.status[aria-pressed='true'] { background-image: linear-gradient(var(--cqa-tint), var(--cqa-tint)); }
button.status:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: -2px; }
.status-icon {
  display: grid; place-items: center; flex: none; width: 38px; height: 38px; border-radius: 11px;
  color: color-mix(in srgb, rgb(var(--tone)) 78%, rgb(var(--v-theme-on-surface))); background: rgba(var(--tone), .12);
  transition: transform .25s cubic-bezier(.2, .8, .2, 1);
}
button.status:hover .status-icon { transform: scale(1.06); }
.is-plain .status-icon { color: var(--cqa-muted); background: rgba(var(--v-theme-on-surface), .06); }
.status-text { min-width: 0; }
.status-count { display: block; overflow: hidden; font-size: 1.25rem; font-weight: 700; line-height: 1.2; font-variant-numeric: tabular-nums; }
.status-count > span { display: inline-block; animation: roll-in .35s cubic-bezier(.2, .8, .2, 1); }
.status-name { display: block; font-size: .8125rem; line-height: 1.4; color: var(--cqa-muted); }
@keyframes roll-in { from { transform: translateY(70%); opacity: 0; } }

@container status-tiles (max-width: 860px) { .status { gap: 10px; padding-inline: 14px; } }
@container status-tiles (max-width: 600px) {
  .strip { grid-template-columns: repeat(2, minmax(0, 1fr)); }
  .strip.is-three { grid-template-columns: repeat(3, minmax(0, 1fr)); }
  .strip:not(.is-three) .status:last-child:nth-child(odd) { grid-column: 1 / -1; }
  .is-three .status-icon { display: none; }
  .status { padding: 12px 14px; }
  .status-icon { width: 34px; height: 34px; }
  .status-count { font-size: 1.125rem; }
  .status-name { font-size: .75rem; }
}
@media (prefers-reduced-motion: reduce) {
  .status::after, .status-icon, .status-count > span { transition: none !important; animation: none !important; }
}
</style>
