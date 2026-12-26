import { isAxiosError } from 'axios'
import type { TFunction } from 'i18next'
import { api, type ApiEnvelope, apiDelete, apiGet, apiPost, apiPut, getToken } from '@/lib/api'

export type PreflightStatus = 'pass' | 'warn' | 'fail' | 'unknown' | 'skipped'

export type PreflightReport = {
  role?: string
  version?: string
  items: { key: string; status: PreflightStatus; value?: string; expected?: string; message?: string }[]
}

export type ProvisionHost = {
  id: string
  name: string
  address: string
  port: number
  user: string
  auth_kind: 'password' | 'key'
  os: string
  os_version: string
  arch: string
  kernel: string
  hostname: string
  cpus: number
  memory_mb: number
  ssh_connected: boolean | null
  check_report?: PreflightReport
  check_status: '' | 'ok' | 'warn' | 'fail'
  check_message: string
  host_key_fingerprint: string
  checked_at: string | null
}

export type PlanStatus =
  | 'draft'
  | 'checked'
  | 'running'
  | 'succeeded'
  | 'failed'
  | 'canceled'
  | 'dry_run'
  | 'uninstalled'
export type StepStatus = 'pending' | 'running' | 'succeeded' | 'failed' | 'canceled'

export type RunMode = 'fresh' | 'resume' | 'check'

export type PlanProgress = {
  total: number
  done: number
  failed: number
  running: number
  phase: string
  step_key: string
  step_host: string
  step_error: string
}

export type ProvisionPlan = {
  offline_bundle_id?: string
  id: string
  name: string
  cluster_name: string
  kubernetes_version: string
  topology: 'single' | 'ha'
  endpoint_mode: 'node' | 'vip' | 'external'
  control_plane_endpoint: string
  api_port: number
  cni: string
  runtime: string
  pod_cidr: string
  service_cidr: string
  cni_image_repository: string
  image_repository: string
  dns_domain: string
  extra_sans: string
  vip_interface: string
  allow_schedule: boolean
  kube_vip_image: string
  /** Passwords come back masked as user:***@host; sending the masked value back keeps the stored one. */
  http_proxy: string
  https_proxy: string
  no_proxy: string
  package_mirror: string
  apt_mirror: string
  /** Selected add-ons; on a succeeded plan these are the installed ones. The backend may send null. */
  addons: string[] | null
  control_plane_host_ids: string[]
  worker_host_ids: string[]
  dual_role_host_ids?: string[]
  status: PlanStatus
  /** Set while an upgrade has not finished; installs, checks, and scales are refused meanwhile. */
  target_version: string
  /** The unfinished upgrade has not changed any node yet. */
  upgrade_untouched: boolean
  attempt: number
  cluster_id: string
  log?: string
  progress: PlanProgress
  started_at: string | null
  finished_at: string | null
  created_at?: string
  updated_at?: string
}

export type ProvisionStep = {
  seq: number
  key: string
  phase: string
  host_id: string
  host_name: string
  status: StepStatus
  message: string
  output: string
  check_report?: PreflightReport
  started_at: string | null
  finished_at: string | null
}

export type ProvisionPlanDetail = ProvisionPlan & { steps: ProvisionStep[] }

/** A previous API binary returns Gin's plain-text 404 before it registers the bundle routes. */
export function offlineApiReconnecting(error: unknown): boolean {
  if (!isAxiosError(error)) return false
  const response = error.response
  return !response || response.status >= 500 || (response.status === 404 && typeof response.data === 'string')
}

export type OfflineBundle = {
  id: string
  os: string
  os_version: string
  arch: string
  version: string
  cni: string
  cni_repository: string
  image_repository: string
  vip_image?: string
  addons: string[] | null
  images: string[]
  size: number
}
export const bundleStages = ['reference', 'packages', 'images', 'export', 'checksum', 'transfer', 'save'] as const

export type BundleBuildProgress = {
  stage: (typeof bundleStages)[number]
  host: string
  done: number
  total: number
  item?: string
  repairing?: boolean
  received_bytes?: number
  reused_bytes?: number
  bytes_per_second?: number
  transfer_seconds?: number
}

export type OfflineState = {
  bundle_id: string
  built_id: string
  build_status: string
  build_progress?: BundleBuildProgress
  build_message: string
  bundles: OfflineBundle[]
}
export type ProvisionSchedule = {
  kind: 'backup' | 'certificates'
  enabled: boolean
  cron: string
  renew_before_days: number
  next_run: string | null
  last_run: string | null
  last_status: string
  message: string
}
export type ProvisionBackup = {
  scheduled?: boolean
  id: string
  plan_id: string
  name: string
  host_id: string
  host_name: string
  remote_path: string
  size_bytes: number
  sha256: string
  /** Cluster version when the snapshot was taken; empty for backups made before it was recorded. */
  kubernetes_version: string
  status: 'succeeded' | 'failed' | string
  message: string
  created_at: string
}

export type DeleteBackupResult = { deleted: boolean; file_removed: boolean; warning: string }

export type BackupDownload = { filename: string; size: number; sha256: string; verified: boolean }

/** One minor with its patches, newest first. Verified minors were installed and upgraded end to end. */
export type KubernetesRelease = { minor: string; latest: string; patches: string[]; verified: boolean }

/** Releases the package repository carries; live is false when the built-in list is shown instead. */
export type KubernetesVersions = {
  releases: KubernetesRelease[]
  default: string
  source: string
  live: boolean
  error?: string
  fetched_at: string
}

export type VersionsQuery = { mirror?: string; proxy?: string; no_proxy?: string; plan_id?: string; form_source?: boolean; refresh?: boolean }
export type PackageMirror = { id: string; url: string }
export type MirrorCheckInput = { mirror_id: string; version: string; host_id: string; proxy: string; no_proxy: string; plan_id?: string }
export type MirrorResult = {
  status: 'available' | 'missing' | 'unavailable' | 'unknown' | 'host_error' | 'timeout' | 'error' | 'simulated' | 'rate_limited'
  elapsed_ms?: number
  format?: 'DEB' | 'RPM'
  detail?: string
}

export const DEFAULT_ADDONS = ['metrics-server', 'local-path', 'ingress-nginx'] as const

export const PHASE_ORDER = [
  'remove',
  'preflight',
  'prepare',
  'init',
  'network',
  'join',
  'backup',
  'upgrade',
  'restore',
  'verify',
  'addons',
  'import',
  'scale',
  'uninstall',
] as const

/** @deprecated prefer grouping by actual step phases */
export const PHASES = PHASE_ORDER

const base = '/api/v1/provision'

export const provisionApi = {
  defaults: () => apiGet<Record<string, unknown> & { package_mirrors?: PackageMirror[]; version_presets?: KubernetesRelease[] }>(`${base}/defaults`),
  versions: (query: VersionsQuery = {}) => apiPost<KubernetesVersions>(`${base}/versions`, query, 50_000),
  checkPackageMirror: (input: MirrorCheckInput, signal: AbortSignal) =>
    apiPost<MirrorResult>(`${base}/package-mirrors/check`, input, 35_000, signal),
  hosts: () => apiGet<ProvisionHost[]>(`${base}/hosts`),
  createHost: (body: Record<string, unknown>) => apiPost<ProvisionHost>(`${base}/hosts`, body),
  updateHost: (id: string, body: Record<string, unknown>) => apiPut<ProvisionHost>(`${base}/hosts/${id}`, body),
  checkHost: (id: string) => apiPost<ProvisionHost>(`${base}/hosts/${id}/check`, {}, 75_000),
  forgetHostKey: (id: string) => apiPost(`${base}/hosts/${id}/forget-key`, {}),
  deleteHost: (id: string) => apiDelete(`${base}/hosts/${id}`),
  plans: () => apiGet<ProvisionPlan[]>(`${base}/plans`),
  plan: (id: string) => apiGet<ProvisionPlanDetail>(`${base}/plans/${id}`),
  createPlan: (body: Record<string, unknown>) => apiPost<ProvisionPlan>(`${base}/plans`, body),
  updatePlan: (id: string, body: Record<string, unknown>) => apiPut<ProvisionPlan>(`${base}/plans/${id}`, body),
  deletePlan: (id: string) => apiDelete(`${base}/plans/${id}`),
  run: (id: string, mode: RunMode, cniRepository?: string) =>
    apiPost(`${base}/plans/${id}/run`, { mode, cni_image_repository: cniRepository }),
  cancel: (id: string) => apiPost(`${base}/plans/${id}/cancel`, {}),
  scale: (id: string, body: { add_worker_ids: string[]; remove_worker_ids: string[] }) =>
    apiPost(`${base}/plans/${id}/scale`, body),
  uninstall: (id: string, deleteCluster = true) =>
    apiPost(`${base}/plans/${id}/uninstall`, { delete_cluster: deleteCluster }),
  upgrade: (id: string, version: string) => apiPost(`${base}/plans/${id}/upgrade`, { version }),
  abandonUpgrade: (id: string) => apiPost(`${base}/plans/${id}/upgrade/abandon`, {}),
  installAddons: (id: string, addons: string[]) => apiPost(`${base}/plans/${id}/addons`, { addons }),
  bundles: () => apiGet<OfflineBundle[]>(`${base}/bundles`),
  offline: (id: string) => apiGet<OfflineState>(`${base}/plans/${id}/offline`),
  buildBundle: (id: string, host_id: string) => apiPost(`${base}/plans/${id}/offline/build`, { host_id }),
  bindBundle: (id: string, bundle_id: string) => apiPut(`${base}/plans/${id}/offline`, { bundle_id }),
  uploadBundle: async (file: File, progress: (percent: number) => void) => {
    const response = await api.post<ApiEnvelope<OfflineBundle>>(`${base}/bundles`, file, {
      headers: { 'Content-Type': 'application/x-tar' }, timeout: 0,
      onUploadProgress: (e) => progress(Math.round(100 * e.loaded / file.size)),
    })
    return response.data.data
  },
  downloadBundle: async (id: string) => {
    const name = `cilikube-${id.slice(0, 12)}.tar`
    const picker = (window as Window & { showSaveFilePicker?: (options: {suggestedName: string}) => Promise<{createWritable: () => Promise<WritableStream<Uint8Array>>}> }).showSaveFilePicker
    const handle = picker ? await picker.call(window, { suggestedName: name }) : null
    const res = await fetch(`${import.meta.env.VITE_BASE_API || ''}${base}/bundles/${id}`, { headers: { Authorization: 'Bearer ' + getToken() } })
    if (!res.ok || !res.body) throw new Error(`HTTP ${res.status}`)
    if (handle) { await res.body.pipeTo(await handle.createWritable()); return }
    const url = URL.createObjectURL(await res.blob())
    const link = document.createElement('a')
    link.href = url
    link.download = name
    link.click()
    window.setTimeout(() => URL.revokeObjectURL(url), 60_000)
  },
  schedules: (id: string) => apiGet<ProvisionSchedule[]>(`${base}/plans/${id}/schedules`),
  setSchedule: (id: string, kind: ProvisionSchedule['kind'], input: Pick<ProvisionSchedule, 'enabled' | 'cron' | 'renew_before_days'>) =>
    apiPut<ProvisionSchedule>(`${base}/plans/${id}/schedules/${kind}`, input),
  backups: (id: string) => apiGet<ProvisionBackup[]>(`${base}/plans/${id}/backups`),
  createBackup: (id: string) => apiPost(`${base}/plans/${id}/backups`, {}),
  deleteBackup: (id: string, backupId: string) =>
    apiDelete<DeleteBackupResult>(`${base}/plans/${id}/backups/${backupId}`),
  restoreBackup: (id: string, backupId: string) => apiPost(`${base}/plans/${id}/backups/${backupId}/restore`, {}),
  downloadBackup,
}

function dispositionFilename(header: string | null) {
  if (!header) return ''
  const star = /filename\*=(?:UTF-8'')?([^;]+)/i.exec(header)
  if (star) {
    try {
      return decodeURIComponent(star[1].trim().replace(/^"|"$/g, ''))
    } catch {
      // fall through to the plain filename
    }
  }
  const plain = /filename="?([^";]+)"?/i.exec(header)
  return plain ? plain[1].trim() : ''
}

async function sha256Hex(buf: ArrayBuffer) {
  const digest = await crypto.subtle.digest('SHA-256', buf)
  return Array.from(new Uint8Array(digest), (b) => b.toString(16).padStart(2, '0')).join('')
}

/**
 * Downloads a snapshot and saves it through the browser. The SHA-256 from X-Content-SHA256 is
 * checked when crypto.subtle exists, which browsers only provide on HTTPS or localhost;
 * `verified` is false when it could not be checked. A mismatch throws and nothing is saved.
 */
async function downloadBackup(planId: string, backup: Pick<ProvisionBackup, 'id' | 'name'>): Promise<BackupDownload> {
  const headers: Record<string, string> = {}
  const token = getToken()
  if (token) headers.Authorization = `Bearer ${token}`
  const res = await fetch(
    `${import.meta.env.VITE_BASE_API || ''}${base}/plans/${planId}/backups/${backup.id}/download`,
    { headers },
  )
  if (!res.ok) {
    let message = `HTTP ${res.status}`
    try {
      const body = (await res.json()) as { message?: string; details?: string }
      message = [body.message, body.details].filter(Boolean).join(': ') || message
    } catch {
      // not a JSON error body
    }
    throw new Error(message)
  }
  const blob = await res.blob()
  const expected = (res.headers.get('X-Content-SHA256') || '').trim().toLowerCase()
  const length = res.headers.get('Content-Encoding') ? 0 : Number(res.headers.get('Content-Length') || 0)
  if (length && blob.size !== length) {
    throw new Error(`download truncated: got ${blob.size} of ${length} bytes`)
  }
  let verified = false
  if (expected && typeof crypto !== 'undefined' && crypto.subtle) {
    const actual = await sha256Hex(await blob.arrayBuffer())
    if (actual !== expected) {
      throw new Error(`sha256 mismatch: expected ${expected}, got ${actual}`)
    }
    verified = true
  }
  const filename = dispositionFilename(res.headers.get('Content-Disposition')) || `${backup.name}.db`
  const url = URL.createObjectURL(blob)
  const link = document.createElement('a')
  link.href = url
  link.download = filename
  document.body.appendChild(link)
  link.click()
  link.remove()
  window.setTimeout(() => URL.revokeObjectURL(url), 1000)
  return { filename, size: blob.size, sha256: expected, verified }
}

export function supportedAddons(defaults?: Record<string, unknown>): string[] {
  const list = defaults?.supported_addons
  if (Array.isArray(list) && list.length && list.every((item) => typeof item === 'string')) return list as string[]
  return [...DEFAULT_ADDONS]
}

export function planTone(status: PlanStatus | StepStatus) {
  switch (status) {
    case 'succeeded':
    case 'checked':
      return 'ok' as const
    case 'failed':
      return 'danger' as const
    case 'running':
      return 'accent' as const
    case 'canceled':
    case 'uninstalled':
      return 'warn' as const
    default:
      return 'neutral' as const
  }
}

export function stepKind(key: string) {
  const i = key.indexOf(':')
  return i >= 0 ? key.slice(0, i) : key
}

export function percent(p: PlanProgress) {
  return p.total ? Math.round((p.done / p.total) * 100) : 0
}

export function formatDuration(ms: number) {
  if (!Number.isFinite(ms) || ms < 0) return '-'
  const s = Math.floor(ms / 1000)
  const h = Math.floor(s / 3600)
  const m = Math.floor((s % 3600) / 60)
  const sec = s % 60
  if (h) return `${h}h${String(m).padStart(2, '0')}m`
  if (m) return `${m}m${String(sec).padStart(2, '0')}s`
  return `${sec}s`
}

export function formatBytes(n: number) {
  if (!Number.isFinite(n) || n <= 0) return '-'
  const units = ['B', 'KB', 'MB', 'GB', 'TB']
  let v = n
  let i = 0
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024
    i++
  }
  return `${i === 0 ? v : v.toFixed(1)} ${units[i]}`
}

export function elapsed(start: string | null, end: string | null, now: number) {
  if (!start) return '-'
  const from = new Date(start).getTime()
  const to = end ? new Date(end).getTime() : now
  return formatDuration(to - from)
}

function parseVersion(v: string) {
  const m = /^v?1\.(\d+)\.(\d+)$/.exec(v.trim())
  return m ? { minor: Number(m[1]), patch: Number(m[2]) } : null
}

export type UpgradeCandidate = { version: string; kind: 'patch' | 'minor'; verified: boolean }

/**
 * Upgrade targets kubeadm accepts from the repository's releases: the latest patch of the
 * current minor if newer, then the patches of the next minor, newest first.
 */
export function upgradeCandidates(current: string, releases: KubernetesRelease[]): UpgradeCandidate[] {
  const cur = parseVersion(current)
  if (!cur) return []
  const out: UpgradeCandidate[] = []
  const same = releases.find((r) => parseVersion(r.latest)?.minor === cur.minor)
  const sameLatest = same && parseVersion(same.latest)
  if (same && sameLatest && sameLatest.patch > cur.patch) {
    out.push({ version: same.latest, kind: 'patch', verified: same.verified })
  }
  const next = releases.find((r) => parseVersion(r.latest)?.minor === cur.minor + 1)
  if (next) for (const v of next.patches) out.push({ version: v, kind: 'minor', verified: next.verified })
  return out
}

export function dualRoleHostIds(plan: ProvisionPlan) {
  return plan.dual_role_host_ids ?? (plan.allow_schedule ? plan.control_plane_host_ids : [])
}

export function workerRoleHostIds(plan: ProvisionPlan) {
  return [...dualRoleHostIds(plan), ...plan.worker_host_ids]
}

/** Topology and API endpoint in words, e.g. 单控制面 · 直连控制面 :6443. */
export function planShape(
  t: TFunction,
  plan: { topology: string; endpoint_mode: string; control_plane_endpoint: string; api_port: number | string },
) {
  const topology = t(`provision.topologyShort.${plan.topology}`, { defaultValue: plan.topology })
  const endpoint = t(`provision.endpointShort.${plan.endpoint_mode}`, { defaultValue: plan.endpoint_mode })
  const port = plan.api_port || 6443
  return `${topology} · ${endpoint} ${plan.control_plane_endpoint || ''}:${port}`
}

/** The next minor's .0, a placeholder for a version the list does not show yet. */
export function nextMinorGuess(current: string) {
  const cur = parseVersion(current)
  return cur ? `1.${cur.minor + 1}.0` : ''
}

/**
 * The repository that was read live does not carry this version. False when the list is the
 * built-in fallback or the version is not a full x.y.z, since nothing can be said then.
 */
export function versionMissing(version: string, versions?: KubernetesVersions) {
  if (!versions?.live || !parseVersion(version)) return false
  const bare = version.trim().replace(/^v/, '')
  return !versions.releases.some((r) => r.patches.includes(bare))
}

export function planAddons(plan: ProvisionPlan) {
  return plan.addons || []
}

export function hasPendingUpgrade(plan: ProvisionPlan) {
  return Boolean(plan.target_version)
}

/** A stopped upgrade resumes by calling upgrade again with target_version. */
export function canResumeUpgrade(plan: ProvisionPlan) {
  return hasPendingUpgrade(plan) && (plan.status === 'failed' || plan.status === 'canceled')
}

export function canEditPlan(plan: ProvisionPlan) {
  return plan.attempt === 0 && ['draft', 'checked', 'failed', 'canceled'].includes(plan.status)
}

export function canCheck(plan: ProvisionPlan) {
  return !hasPendingUpgrade(plan) && canEditPlan(plan)
}

/** Install or resume the install. Blocked while an upgrade has not finished. */
export function canInstall(plan: ProvisionPlan) {
  return (
    !plan.cluster_id &&
    !hasPendingUpgrade(plan) &&
    ['draft', 'checked', 'failed', 'canceled', 'dry_run', 'uninstalled'].includes(plan.status)
  )
}

/** Which run the primary install button starts: a first install, or a resume after a failed install. */
export function installAction(plan: ProvisionPlan): 'fresh' | 'resume' | null {
  if (!canInstall(plan)) return null
  if (plan.status === 'draft' || plan.status === 'checked' || plan.status === 'dry_run' || plan.status === 'uninstalled' || plan.attempt === 0)
    return 'fresh'
  return 'resume'
}

/** A stopped upgrade that changed no node yet can take another version or be abandoned. */
export function canRestartUpgrade(plan: ProvisionPlan) {
  return canResumeUpgrade(plan) && plan.upgrade_untouched
}

export function canUpgrade(plan: ProvisionPlan) {
  if (plan.offline_bundle_id) return false
  return (plan.status === 'succeeded' && !hasPendingUpgrade(plan)) || canRestartUpgrade(plan)
}

export function canBackup(plan: ProvisionPlan) {
  return (
    plan.status === 'succeeded' ||
    (Boolean(plan.cluster_id) && (plan.status === 'failed' || plan.status === 'canceled'))
  )
}

export function canRestore(plan: ProvisionPlan) {
  return canBackup(plan) && plan.topology === 'single'
}

function minorOf(version: string) {
  return version.replace(/^v/, '').split('.').slice(0, 2).join('.')
}

/** etcd cannot be restored across Kubernetes minor versions; the server refuses it too. */
export function backupVersionMismatch(plan: ProvisionPlan, backup: ProvisionBackup) {
  return Boolean(backup.kubernetes_version) && minorOf(backup.kubernetes_version) !== minorOf(plan.kubernetes_version)
}

export function canAddons(plan: ProvisionPlan) {
  return canBackup(plan)
}

export function canScale(plan: ProvisionPlan) {
  if (plan.status === 'running' || plan.status === 'draft' || plan.status === 'uninstalled') return false
  if (hasPendingUpgrade(plan)) return false
  return plan.status === 'succeeded' || Boolean(plan.cluster_id)
}

export function canUninstall(plan: ProvisionPlan) {
  return plan.attempt > 0 && ['succeeded', 'failed', 'canceled', 'dry_run'].includes(plan.status)
}

const PLAN_STATUS_RANK: Record<PlanStatus, number> = {
  running: 0,
  failed: 1,
  canceled: 2,
  succeeded: 3,
  checked: 4,
  dry_run: 5,
  draft: 6,
  uninstalled: 7,
}

/** Active plans first (running / failed / succeeded…), uninstalled last. Stable within the same status. */
export function sortPlans(plans: ProvisionPlan[]) {
  return [...plans].sort((a, b) => {
    const rank = (PLAN_STATUS_RANK[a.status] ?? 99) - (PLAN_STATUS_RANK[b.status] ?? 99)
    if (rank !== 0) return rank
    return (b.updated_at || b.created_at || '').localeCompare(a.updated_at || a.created_at || '')
  })
}
