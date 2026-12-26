/** Waiting / terminated reasons worth explaining next to a pod phase. */

const NOISE = new Set(['ContainerCreating', 'PodInitializing', 'Completed'])

type ContainerStatus = {
  state?: {
    waiting?: { reason?: string; message?: string }
    terminated?: { reason?: string; message?: string }
  }
}

export type PodStatusTone = 'ok' | 'warn' | 'danger' | 'neutral'

const DANGER_REASONS = new Set([
  'CrashLoopBackOff',
  'OOMKilled',
  'Error',
  'RunContainerError',
  'StartError',
  'ContainerCannotRun',
  'CreateContainerError',
  'CreateContainerConfigError',
  'ErrImagePull',
  'ImagePullBackOff',
  'InvalidImageName',
])

type PodLike = {
  metadata?: { deletionTimestamp?: string }
  status?: {
    phase?: string
    initContainerStatuses?: ContainerStatus[]
    containerStatuses?: ContainerStatus[]
  }
} | null | undefined

export function podStatusView(pod: PodLike): {
  label: string
  tone: PodStatusTone
  reason: string
  message: string
} {
  const phase = pod?.status?.phase || 'Unknown'
  const { reason, message } = podProblem(pod)
  if (pod?.metadata?.deletionTimestamp) {
    return { label: 'Terminating', tone: 'warn', reason, message }
  }
  if (reason) {
    const tone: PodStatusTone = phase === 'Failed' || DANGER_REASONS.has(reason) ? 'danger' : 'warn'
    return { label: reason, tone, reason, message }
  }
  const tone: PodStatusTone =
    phase === 'Running' || phase === 'Succeeded'
      ? 'ok'
      : phase === 'Pending'
        ? 'warn'
        : phase === 'Failed'
          ? 'danger'
          : 'neutral'
  return { label: phase, tone, reason: '', message: '' }
}

export function podProblem(pod: {
  status?: { initContainerStatuses?: ContainerStatus[]; containerStatuses?: ContainerStatus[] }
} | null | undefined): { reason: string; message: string } {
  const lists = [pod?.status?.initContainerStatuses, pod?.status?.containerStatuses]
  for (const list of lists) {
    for (const container of list || []) {
      const waiting = container?.state?.waiting
      if (waiting?.reason && !NOISE.has(waiting.reason)) {
        return { reason: waiting.reason, message: waiting.message || '' }
      }
      const terminated = container?.state?.terminated
      if (terminated?.reason && !NOISE.has(terminated.reason)) {
        return { reason: terminated.reason, message: terminated.message || '' }
      }
    }
  }
  return { reason: '', message: '' }
}
