import { validLabel, validResourceName } from './kubeName.ts'

export type ObjectVersion = { name: string; uid: string; version: string }
export type SnapshotClass = ObjectVersion & { deletionPolicy: 'Retain' | 'Delete' }
export type ClaimDiagnosis = ObjectVersion & {
  namespace: string; clusterId: string; collectedAt: string; sources: Record<string, string>
  phase: string; class: string; bindingMode?: string; requested: string; capacity: string
  expansion: string; expandable?: boolean; volume?: ObjectVersion; driver?: string; reclaim?: string
  consumers: { name: string; uid: string; node?: string; phase: string; ready: boolean; readOnly: boolean }[]
  attachments: { node: string; attached: boolean; error: boolean }[]
  checks: string[]; snapshotState: string; canCreate: boolean; classes: SnapshotClass[]
  snapshots: { name: string; class: string; state: string; uidMatched: boolean; createdAt?: string }[]
}

type SnapshotRequest = { name: string; claim: ObjectVersion; volume: ObjectVersion; class: ObjectVersion }
export type SnapshotPreview = {
  clusterId: string; namespace: string; ticket: string; expiresAt: string; dryRun: true
  plan: SnapshotRequest & { driver: string; deletionPolicy: string }
}

export type SnapshotOutcome = 'submitted' | 'denied' | 'stalePreview' | 'blocked' | 'unknown'

export function snapshotFailure(status?: number): SnapshotOutcome {
  if (status === 403) return 'denied'
  if (status === 409) return 'stalePreview'
  if (status === 400 || status === 404 || status === 422) return 'blocked'
  // A transport or server failure after admission can still leave an object.
  return 'unknown'
}

export function diagnosisLink(clusterId: string, namespace: string, name: string, uid?: string) {
  if (!clusterId || !validLabel(namespace) || !validResourceName(name) || !uid) return ''
  return '/persistentvolumeclaims/' + namespace + '/' + name + '/diagnosis?' +
    new URLSearchParams({ targetCluster: clusterId, evidenceUid: uid })
}

function version({ name, uid, version }: ObjectVersion) {
  return { name, uid, version }
}

export function snapshotRequest(data: ClaimDiagnosis, name: string, className: string): SnapshotRequest | undefined {
  const sc = data.classes.find(c => c.name === className)
  if (!data.canCreate || !data.driver || !data.volume || data.snapshotState !== 'ready' || !sc ||
    !validResourceName(name) || data.snapshots.some(s => s.name === name)) return
  return { name, claim: version(data), volume: version(data.volume), class: version(sc) }
}

function sameVersion(a: ObjectVersion, b?: ObjectVersion) {
  return !!b && a.name === b.name && a.uid === b.uid && a.version === b.version
}

export function validPreview(data: ClaimDiagnosis, name: string, className: string, preview: SnapshotPreview, now: number) {
  const req = snapshotRequest(data, name, className)
  const sc = data.classes.find(c => c.name === className)
  return !!req && preview?.dryRun === true && preview.clusterId === data.clusterId && preview.namespace === data.namespace &&
    preview.plan?.name === req.name && sameVersion(req.claim, preview.plan.claim) && sameVersion(req.volume, preview.plan.volume) &&
    sameVersion(req.class, preview.plan.class) && data.driver === preview.plan.driver && sc?.deletionPolicy === preview.plan.deletionPolicy &&
    /^[a-f0-9]{8}-(?:[a-f0-9]{4}-){3}[a-f0-9]{12}$/.test(preview.ticket) && Date.parse(preview.expiresAt) > now
}
