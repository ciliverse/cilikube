export type Ref = { name: string; uid: string; version: string }
export type Claim = Ref & { phase: string; storageClass: string; sample: boolean }
export type Location = Ref & { phase: string; readOnly: boolean }
export type Evidence = Ref & { claim: string; claimUid: string; identity: string; kind: string; hasData: boolean; phase: string }
export type Point = Ref & {
  phase: string; startedAt?: string; completedAt?: string; expiresAt?: string
  location: string; volumes: Evidence[]; canRestore: boolean
}
export type Run = {
  id: string; uid: string; claim: string; claimUid: string; backupUid?: string; targetUid?: string; action: string; state: string; phase: string; target?: string; download?: string
  backup: string; sampleAt: string; createdAt: string; verifiedAt?: string; checksumOK: boolean; readWriteOK: boolean
  appReady: boolean; simulated: boolean; rpoLimit: number; rtoLimit: number; rpoSeconds: number; rtoSeconds: number
}
export type RecoveryReport = {
  clusterId: string; namespace: string; velero?: string; collectedAt: string; full: boolean; canManage: boolean
  sources: Record<string, string>; claims: Claim[]; classes: string[]; drivers: string[]; snapshots: Evidence[]
  locations: Location[]; points: Point[]; runs: Run[]
}
type Receipt = { sampleAt: string; sha256: string; readWrite: boolean }
export type Draft = {
  action: 'backup' | 'restore'; source: Ref; location: Ref; target?: string; rpo?: number; rto?: number; sample?: Receipt
}
export type Preview = {
  ticket: string; expiresAt: string; dryRun: boolean; clusterId: string
  plan: { id: string; namespace: string; velero: string; claim: string; claimUid: string; driver: string; storageClass: Ref; snapshotClass?: Ref; request: Draft }
}

export function ref({ name, uid, version }: Ref): Ref {
  return { name, uid, version }
}

export function receipt(text: string): Receipt | undefined {
  try {
    const { sampleAt, sha256, readWrite } = JSON.parse(text)
    if (typeof sampleAt === 'string' && Number.isFinite(Date.parse(sampleAt)) && typeof sha256 === 'string' &&
      /^[a-f0-9]{64}$/i.test(sha256) && typeof readWrite === 'boolean') return { sampleAt, sha256, readWrite }
  } catch { /* Incomplete pasted input */ }
}

export function missingClaims(point: Point, claims: Claim[]) {
  const covered = new Set(point.volumes.filter(row => row.hasData && row.identity === 'matched').map(row => row.claimUid))
  return claims.filter(c => !covered.has(c.uid)).map(c => c.name)
}

function sameRef(x: Ref, y?: Ref) {
  return x.uid && x.uid === y?.uid && x.name === y.name && x.version === y.version
}

export function matchesRecovery(data: RecoveryReport, draft: Draft, preview: Preview, now: number) {
  const plan = preview?.plan
  const q = plan?.request
  return !!(data.canManage && preview?.dryRun && preview.ticket?.length === 36 && Date.parse(preview.expiresAt) > now &&
    preview.clusterId === data.clusterId && plan?.namespace === data.namespace && plan.velero === data.velero &&
    q?.action === draft.action && sameRef(draft.source, q.source) && sameRef(draft.location, q.location) &&
    q.target === draft.target && q.rpo === draft.rpo && q.rto === draft.rto &&
    q.sample?.sha256 === draft.sample?.sha256 && q.sample?.readWrite === draft.sample?.readWrite &&
    Date.parse(q.sample?.sampleAt ?? '1970-01-01') === Date.parse(draft.sample?.sampleAt ?? '1970-01-01'))
}

export type DrillEvidence = {
  schema: 'cilikube.volume-drill.v1'; clusterId: string; namespace: string; collectedAt: string
  name: string; uid: string; state: string; mode: 'unverified' | 'simulated' | 'reported'
  claim: string; claimUid: string; storageClass: string; velero: string
  backup: string; backupUid: string; backupCompletedAt?: string; uploadUid?: string; downloadUid?: string
  target: string; sampleAt: string; createdAt: string; reclaimPolicy?: string; rpoLimit: number; rtoLimit: number
  result?: {
    verifiedAt: string; appReady: boolean; readWriteOK: boolean; checksumOK: boolean
    rpoSeconds: number; rtoSeconds: number; rpoMet?: boolean; rtoMet?: boolean
  }
  inventory: {
    kind: string; name?: string; namespace?: string; uid?: string
    state: 'unrecorded' | 'absent' | 'unknown' | 'changed' | 'terminating' | 'present'
  }[]
  unchecked: string[]
}

export function matchesDrill(report: RecoveryReport, run: Run, record: DrillEvidence) {
  if (record?.schema !== 'cilikube.volume-drill.v1' || record.clusterId !== report.clusterId ||
    record.namespace !== report.namespace || record.velero !== report.velero || run.action !== 'restore' ||
    record.name !== run.id || record.uid !== run.uid || record.target !== run.target || record.claim !== run.claim ||
    record.claimUid !== run.claimUid || record.backup !== run.backup || record.backupUid !== run.backupUid ||
    record.createdAt !== run.createdAt || record.sampleAt !== run.sampleAt ||
    record.result?.verifiedAt !== run.verifiedAt || record.state !== run.state ||
    record.mode !== (run.verifiedAt ? run.simulated ? 'simulated' : 'reported' : 'unverified') ||
    !Array.isArray(record.inventory) || !Array.isArray(record.unchecked)) return false
  const ns = record.inventory.find(row => row.kind === 'Namespace')
  return ns?.name === run.target && ns?.uid === run.targetUid &&
    record.inventory.every(row => !row.namespace || row.namespace === run.target)
}
