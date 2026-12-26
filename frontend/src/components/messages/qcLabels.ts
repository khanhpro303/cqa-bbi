type Translate = (key: string, values?: Record<string, unknown>) => string

export function qcVerdictLabel(verdict: string, t: Translate): string {
  return t(verdict === 'PASS' ? 'filter_pass' : verdict === 'SKIP' ? 'msg_qc_skipped' : 'filter_fail')
}

/** The state class of `.cqa-pill` for a verdict. */
export function qcVerdictTone(verdict: string): 'success' | 'error' | 'quiet' {
  return verdict === 'PASS' ? 'success' : verdict === 'SKIP' ? 'quiet' : 'error'
}

export function qcDeltaLabel(delta: number, t: Translate): string {
  if (delta === 0) return t('msg_qc_same')
  return t('msg_qc_delta', { delta: `${delta > 0 ? '+' : ''}${delta}` })
}
