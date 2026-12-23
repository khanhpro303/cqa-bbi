import { computed, ref, watch } from 'vue'

// What a settings card says after a connection is tested or saved.
// active: the saved connection works; unsaved: these details work, but nothing
// is saved yet; replace: they work, but an older saved connection is in use.
export interface ConnectionNotice {
  status: 'active' | 'unsaved' | 'replace' | 'saved' | 'test_failed' | 'save_failed'
  detail?: string
}

// Compares a connection form with what is saved, so a test result always says
// whether the tested details are the ones in use. Any edit drops the notice.
export function useConnectionNotice(draft: () => unknown[]) {
  const fingerprint = computed(() => JSON.stringify(draft().map(value => String(value ?? '').trim())))
  const savedFingerprint = ref(fingerprint.value)
  const configured = ref(false)
  const notice = ref<ConnectionNotice | null>(null)
  const dirty = computed(() => fingerprint.value !== savedFingerprint.value)

  watch(fingerprint, () => { notice.value = null }, { flush: 'sync' })

  // Pass the fingerprint taken when a save started if the form stays editable.
  function markSaved(hasConnection: boolean, snapshot = fingerprint.value) {
    savedFingerprint.value = snapshot
    configured.value = hasConnection
    notice.value = null
  }

  // A result is shown only while the form still holds the submitted details.
  function start() {
    const submitted = fingerprint.value
    notice.value = null
    const show = (status: ConnectionNotice['status'], detail?: string) => {
      if (fingerprint.value === submitted) notice.value = { status, detail }
    }
    return {
      submitted,
      passed: (detail?: string) => show(!configured.value ? 'unsaved' : dirty.value ? 'replace' : 'active', detail),
      saved: (detail?: string) => show('saved', detail),
      testFailed: (detail?: string) => show('test_failed', detail),
      saveFailed: (detail?: string) => show('save_failed', detail),
    }
  }

  return { notice, dirty, fingerprint, markSaved, start }
}
