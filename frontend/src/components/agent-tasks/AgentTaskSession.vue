<template>
  <div class="pa-3" data-testid="task-session">
    <v-btn variant="text" size="small" prepend-icon="mdi-arrow-left" class="mb-2" data-testid="task-session-back" @click="emit('back')">
      {{ $t('at_session_back') }}
    </v-btn>
    <div v-if="loading && !session" class="pa-6 text-center"><v-progress-circular indeterminate color="primary" /></div>
    <v-alert v-else-if="!session" type="info" variant="tonal" density="compact" data-testid="task-session-none">{{ $t(problem) }}</v-alert>
    <SessionDetail v-else :tenant-id="tenantId" :session="session" :events="events" :tr="tr" :locale="intlLocale" :loading="loading"
      @refresh="load" @back="emit('back')" @open-agent="emit('open-agent', $event)" />
  </div>
</template>

<script setup lang="ts">
// One run of a task, step by step, for the person the agent works for: the
// run the history names (sessionId) or, without one, the run at work now.
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../../api'
import { useTenantEventRefresh } from '../../composables/useTenantEvents'
import SessionDetail from '../agent-sessions/SessionDetail.vue'
import type { AgentSession, SessionEvent } from '../agent-sessions/types'
import type { Translator } from '../agent-sessions/sessionFormat'

const props = defineProps<{ tenantId: string, taskId: string, sessionId?: string }>()
const emit = defineEmits<{
  (event: 'back'): void
  (event: 'open-agent', id: string): void
}>()
const { t, te, locale } = useI18n()
const tr: Translator = { t: (key, params) => (params ? t(key, params) : t(key)), te: key => te(key) }
const intlLocale = computed(() => (locale.value === 'en' ? 'en-US' : 'vi-VN'))

const session = ref<AgentSession | null>(null)
const events = ref<SessionEvent[]>([])
const loading = ref(false)
const problem = ref('at_session_starting')
let stopped = false

async function load() {
  loading.value = true
  try {
    // The run first opened stays the one shown once it ends.
    const id = session.value?.id || props.sessionId
    const { data } = await api.get<{ session: AgentSession, events: SessionEvent[] }>(
      `/tenants/${props.tenantId}/agent-tasks/${encodeURIComponent(props.taskId)}/session`, { params: id ? { id } : {} })
    if (stopped) return
    session.value = data.session
    events.value = data.events || []
  } catch (err) {
    const status = (err as { response?: { status?: number } })?.response?.status
    problem.value = status !== 404 ? 'at_session_failed' : props.sessionId ? 'at_session_gone' : 'at_session_starting'
  } finally {
    loading.value = false
  }
}

useTenantEventRefresh(() => props.tenantId, 'agent_sessions_updated', async () => {
  if (!stopped) await load()
})
onMounted(load)
onUnmounted(() => { stopped = true })

defineExpose({ session, load })
</script>
