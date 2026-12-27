import { defineStore } from 'pinia'
import { computed, ref } from 'vue'
import { useAuthStore } from './auth'
import { readLocalStorage, writeLocalStorage } from '../utils/storage'

/** Which bot is tried: a Sales agent, the documents of the chatbot, or a team of agents. */
export type TestMode = 'sales' | 'knowledge' | 'team'
/** The app the test chat looks like. It changes the look alone. */
export type TestSkin = 'zalo' | 'messenger'

const SKIN_KEY = 'cqa_test_chat_skin'

/**
 * The one place to try the bots, a panel on the right like the in-app chat. Any page
 * opens it; the layout shows it. What a person may try follows the API's own rules.
 */
export const useTestChatStore = defineStore('testChat', () => {
  const auth = useAuthStore()

  const modes = computed<TestMode[]>(() => [
    // The routes under /sales-console take either permission.
    ...(auth.canEdit('sales_agent_management') || auth.canEdit('sales_missions') ? ['sales' as const] : []),
    ...(auth.canView('knowledge') ? ['knowledge' as const] : []),
    ...(auth.canEdit('ai_agent_management') ? ['team' as const] : []),
  ])
  const isManager = computed(() => ['owner', 'admin'].includes(auth.tenantPerms.role))

  const isOpen = ref(false)
  /** On screen: an open file and the guide take its place for a while. */
  const visible = ref(false)
  /** The chat of the person in charge stands beside the panel, over the page. */
  const beside = ref(false)
  const wanted = ref<TestMode>('sales')
  const mode = computed<TestMode | undefined>(() => (modes.value.includes(wanted.value) ? wanted.value : modes.value[0]))
  /** The team a page asked to try; '' lets the person pick. */
  const teamId = ref('')
  /** Goes up each time a page opens the panel: the lists to choose from are read again. */
  const asked = ref(0)

  const skin = ref<TestSkin>(readLocalStorage(SKIN_KEY) === 'messenger' ? 'messenger' : 'zalo')

  function open(next?: TestMode, team = '') {
    if (!modes.value.length) return
    if (next) wanted.value = next
    if (team) teamId.value = team
    isOpen.value = true
    asked.value++
  }
  function close() {
    isOpen.value = false
  }
  function setSkin(next: TestSkin) {
    skin.value = next
    writeLocalStorage(SKIN_KEY, next)
  }

  return { modes, isManager, isOpen, visible, beside, mode, wanted, teamId, asked, skin, open, close, setSkin }
})
