<template>
  <!-- The switch of every bot of the company, the same one as on the AI Agents page. -->
  <v-card class="cqa-floating agent-switch" :class="{ 'is-on': active }">
    <div class="agent-switch__body">
      <span class="agent-switch__icon" aria-hidden="true"><v-icon size="22">mdi-robot</v-icon></span>
      <div class="agent-switch__words">
        <h2>{{ $t('chatbot_master_label') }}</h2>
        <p>{{ $t('chatbot_master_desc') }}</p>
      </div>
      <div class="agent-switch__control">
        <template v-if="loaded">
          <span class="cqa-pill" :class="active ? 'is-success is-live' : 'is-quiet'">
            {{ active ? $t('chatbot_status_on') : $t('chatbot_status_off') }}
          </span>
          <v-switch
            class="agent-switch__toggle"
            :model-value="active"
            color="success"
            hide-details
            density="compact"
            :loading="busy"
            :disabled="busy || !canToggle"
            :aria-label="$t('chatbot_master_label')"
            data-testid="dashboard-agent-switch"
            @update:model-value="value => emit('toggle', !!value)"
          />
        </template>
        <span
          v-else-if="!failed"
          class="dash-skel dash-skel--pill"
          style="width: 96px; height: 24px;"
          role="status"
          :aria-label="$t('loading')"
        />
        <v-btn
          v-if="failed"
          icon="mdi-refresh"
          size="small"
          variant="text"
          color="warning"
          :title="$t('error')"
          :aria-label="`${$t('error')}. ${$t('retry')}`"
          :loading="loading"
          @click="emit('retry')"
        />
      </div>
    </div>
  </v-card>
</template>

<script setup lang="ts">
import './dashboard-skeleton.css'

defineProps<{
  active: boolean
  /** The state is known; until then nothing claims to be on or off. */
  loaded: boolean
  loading: boolean
  failed: boolean
  busy: boolean
  canToggle: boolean
}>()
const emit = defineEmits<{ toggle: [value: boolean]; retry: [] }>()
</script>

<style scoped>
.agent-switch { container: agent-switch / inline-size; }
.agent-switch.is-on { background: color-mix(in srgb, rgb(var(--v-theme-primary)) 5%, rgb(var(--v-theme-surface))); }
/* Beside the banner: title, text, then the switch at the foot. */
.agent-switch__body {
  display: grid;
  grid-template-columns: auto minmax(0, 1fr);
  grid-template-rows: auto 1fr;
  gap: 14px 12px;
  height: 100%;
  padding: 18px 20px 12px;
}
.agent-switch__icon {
  display: grid;
  place-items: center;
  width: 40px;
  height: 40px;
  border-radius: 12px;
  background: rgba(var(--v-theme-on-surface), 0.07);
  color: var(--cqa-muted);
}
.is-on .agent-switch__icon { background: rgb(var(--v-theme-primary)); color: rgb(var(--v-theme-on-primary)); }
.agent-switch__words { align-self: center; min-width: 0; }
.agent-switch h2 { margin: 0; font-size: 1rem; font-weight: 700; line-height: 1.35; letter-spacing: normal; }
.agent-switch p { margin: 4px 0 0; color: var(--cqa-muted); font-size: 0.8125rem; line-height: 1.5; }
.agent-switch__control {
  grid-column: 1 / -1;
  align-self: end;
  display: flex;
  align-items: center;
  gap: 8px;
  min-height: 44px;
  border-top: 1px solid var(--cqa-line);
  padding-top: 8px;
}
.agent-switch__toggle { flex: none; margin-inline-start: auto; }
/* A row of its own: everything on one line. */
@container agent-switch (min-width: 560px) {
  .agent-switch__body { grid-template-columns: auto minmax(0, 1fr) auto; grid-template-rows: auto; align-items: center; gap: 16px; padding: 14px 20px; }
  .agent-switch__control { grid-column: auto; align-self: center; border-top: 0; padding-top: 0; }
}
</style>
