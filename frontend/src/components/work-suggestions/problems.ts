import { useI18n } from 'vue-i18n'

/** Why the AI did not look, or did not read a group, in words; the codes are those of backend/worksuggest and casework.InternalGroup. */
export function useProblemText() {
  const { t, te } = useI18n()
  return (code: string) => te(`wsug_problem_${code}`) ? t(`wsug_problem_${code}`) : t('wsug_problem_not_ready')
}
