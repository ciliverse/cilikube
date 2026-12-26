import type { Preview } from '../api/changes.ts'

export const batchLimit = 20
export const batchKinds = { deployments: 'Deployment', statefulsets: 'StatefulSet', daemonsets: 'DaemonSet' } as const
export type BatchResource = keyof typeof batchKinds
export type BatchTarget = { namespace: string; name: string; uid: string; resourceVersion: string }
export type Workload = {
  apiVersion: string
  kind: string
  metadata: BatchTarget & {
    labels?: Record<string,string>
    deletionTimestamp?: string
    managedFields?: unknown
  }
  spec: {
    replicas?: number
    paused?: boolean
    updateStrategy?: { type?: string }
    template: { metadata?: { annotations?: Record<string,string> } }
  }
}
export type BatchOperation = { type: 'label'; key: string; value: string } | { type: 'restart'; at: string } | { type: 'scale'; replicas: number }
export const restartKey = 'cilikube.io/restartedAt'

export function targetOf(item: Workload): BatchTarget | undefined {
  const { namespace, name, uid, resourceVersion, deletionTimestamp } = item.metadata || {}
  if (!namespace || !name || !uid || !resourceVersion || deletionTimestamp) return
  return { namespace, name, uid, resourceVersion }
}

export function validLabel(key: string, value: string) {
  const parts = key.split('/')
  const leaf = parts.pop() || ''
  const prefix = parts[0]
  const segment = /^[a-zA-Z0-9]([-a-zA-Z0-9_.]{0,61}[a-zA-Z0-9])?$/
  return key !== 'argocd.argoproj.io/instance' && segment.test(leaf) && (!value || segment.test(value)) &&
    (parts.length === 0 || (parts.length === 1 && prefix.length <= 253 &&
      prefix.split('.').every(part => /^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$/.test(part))))
}

export function expectedField(op: BatchOperation) {
  return op.type === 'label' ? 'metadata.labels.' + op.key : op.type === 'restart' ?
    'spec.template.metadata.annotations.' + restartKey : 'spec.replicas'
}

export function matchesOperation(obj: Workload, op: BatchOperation) {
  if (op.type === 'scale') return obj.spec.replicas === op.replicas
  if (op.type === 'label') return obj.metadata.labels?.[op.key] === op.value
  return obj.spec.template.metadata?.annotations?.[restartKey] === op.at
}

export function draftWorkload(resource: BatchResource, target: BatchTarget, live: Workload, op: BatchOperation) {
  const meta = targetOf(live)
  if (!meta || meta.uid !== target.uid || meta.resourceVersion !== target.resourceVersion ||
      meta.name !== target.name || meta.namespace !== target.namespace ||
      live.apiVersion !== 'apps/v1' || live.kind !== batchKinds[resource]) return { state: 'stale' } as const
  if (op.type === 'restart' && (live.spec.paused || live.spec.updateStrategy?.type === 'OnDelete')) return { state: 'manual' } as const
  if (op.type === 'scale' && (resource === 'daemonsets' || !Number.isInteger(op.replicas) || op.replicas < 0 || op.replicas > 2147483647)) return { state: 'invalid' } as const
  if (op.type === 'label' && !validLabel(op.key, op.value)) return { state: 'invalid' } as const
  if (matchesOperation(live, op)) return { state: 'unchanged' } as const
  const draft = structuredClone(live)
  delete draft.metadata.managedFields
  if (op.type === 'scale') draft.spec.replicas = op.replicas
  else if (op.type === 'label') draft.metadata.labels = { ...draft.metadata.labels, [op.key]: op.value }
  else {
    const template = draft.spec.template
    template.metadata ??= {}
    template.metadata.annotations = { ...template.metadata.annotations, [restartKey]: op.at }
  }
  return { state: 'draft', draft } as const
}

// Keep batch updates restricted to one field. Additional defaults, admission
// changes and approval requests must be reviewed on the individual resource.
export function acceptedPreview(preview: Preview, op: BatchOperation, resource: BatchResource) {
  if (preview.dryRun !== true || preview.truncated !== false || preview.approvalRequired) return false
  // The API server bumps the DaemonSet template generation when the Pod
  // template changes. Only allow it if the client left that annotation alone.
  const changes = preview.changes.filter(c => !(resource === 'daemonsets' && op.type === 'restart' &&
    c.field === 'metadata.annotations.deprecated.daemonset.template.generation' && c.values[0] === c.values[1]))
  if (changes.length !== 1) return false
  const change = changes[0]
  return change.field === expectedField(op) && change.values.length === 3 &&
    change.values[0] !== change.values[1] && change.values[1] === change.values[2]
}

export async function runBatch<T>(items: T[], active: () => boolean, run: (item: T) => Promise<void>, skip: (item: T) => void) {
  if (!items.length || items.length > batchLimit) throw new RangeError('Invalid batch size')
  let next = 0
  async function worker() {
    while (next < items.length) {
      const item = items[next++]
      if (active()) await run(item)
      else skip(item)
    }
  }
  await Promise.all(Array.from({ length: Math.min(3,items.length) }, worker))
}
