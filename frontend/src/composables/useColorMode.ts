import { computed } from 'vue'
import { useTheme } from 'vuetify'

const KEY = 'cqa_theme'

/** The colors this browser was left in. Light until someone picks dark. */
export const savedColorMode = () => localStorage.getItem(KEY) === 'dark' ? 'dark' : 'light'

/** Light or dark, remembered on this device: signing out or reloading keeps it. */
export function useColorMode() {
  const theme = useTheme()
  const isDark = computed(() => theme.global.current.value.dark)
  function toggleColorMode() {
    const mode = isDark.value ? 'light' : 'dark'
    theme.global.name.value = mode
    localStorage.setItem(KEY, mode)
  }
  return { isDark, toggleColorMode }
}
