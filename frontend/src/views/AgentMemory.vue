<template>
  <div>
    <h1 class="text-h5 font-weight-bold mb-2">{{ $t('nav_agent_memory') }}</h1>
    <div class="text-grey-darken-1 mb-4">{{ $t('amem_page_desc') }}</div>

    <v-tabs v-model="tab" class="mb-4" color="primary" show-arrows>
      <v-tab value="memories" data-testid="tab-memories">{{ $t('amem_tab_memories') }}</v-tab>
      <v-tab v-if="canGuard" value="guard" data-testid="tab-guard">{{ $t('amem_tab_guard') }}</v-tab>
    </v-tabs>

    <v-card class="pa-3 pa-md-4">
      <AgentMemoryList v-if="tab === 'memories'" :key="`m-${tenantId}`" :tenant-id="tenantId" />
      <AgentGuardDecisions v-else-if="canGuard" :key="`g-${tenantId}`" :tenant-id="tenantId" />
    </v-card>
  </div>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { useAuthStore } from '../stores/auth'
import AgentMemoryList from '../components/agent-memory/AgentMemoryList.vue'
import AgentGuardDecisions from '../components/agent-memory/AgentGuardDecisions.vue'

const route = useRoute()
const authStore = useAuthStore()
const tenantId = computed(() => route.params.tenantId as string)
// Held jobs are about customers: the CRM read permission, as on the server.
const canGuard = computed(() => authStore.canView('crm'))
const tab = ref<'memories' | 'guard'>(route.query.tab === 'guard' ? 'guard' : 'memories')
watch(() => route.query.tab, (wanted) => { if (wanted === 'memories' || wanted === 'guard') tab.value = wanted })
</script>
