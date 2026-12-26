import { useState } from 'react'
import { isAxiosError } from 'axios'

function projectError(e: unknown) {
  if (!isAxiosError(e)) return 'failed'
  const reason = e.response?.data?.message
  if (reason === 'operation needs review; reservation retained') return 'reviewError'
  if (reason === 'project or team still has dependent resources') return 'busy'
  if (reason === 'namespace initialization failed and changes were compensated') return 'compensated'
  switch (e.response?.status) {
    case 400: return 'invalid'
    case 404: return 'missingMember'
    case 409: return 'changed'
    case 422: return 'over'
    case 502: return 'clusterError'
    default: return 'failed'
  }
}

export function useProjectAction() {
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  async function run(task: () => Promise<void>) {
    if (busy) return
    setBusy(true)
    setError('')
    try {
      await task()
    } catch (e) {
      setError(projectError(e))
    } finally {
      setBusy(false)
    }
  }
  return { busy, error, setError, run }
}
