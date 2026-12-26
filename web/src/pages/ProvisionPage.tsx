import { Fragment, useEffect, useRef, useState, type RefObject } from 'react'
import { Link } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { ChevronDown, ChevronRight } from 'lucide-react'
import { useAuth } from '@/store/auth'
import { Badge, Button, Card, EmptyState, Input, PageHeader } from '@/components/ui'
import {
  canBackup,
  canCheck,
  canEditPlan,
  canResumeUpgrade,
  canScale,
  canUninstall,
  installAction,
  planTone,
  provisionApi,
  offlineApiReconnecting,
  stepKind,
  supportedAddons,
  planShape,
  workerRoleHostIds,
  sortPlans,
  versionMissing,
  type ProvisionHost,
  type ProvisionPlan,
} from '@/api/provision'
import {
  PendingUpgradeBadge,
  PlanExtras,
  PlanProgressBar,
  ProvisionProgress,
  type PlanAction,
} from '@/components/provision/ProvisionProgress'
import { PreflightDetails, PreflightPreview } from '@/components/provision/PreflightDetails'
import { PackageMirrorChecks } from '@/components/provision/PackageMirrorChecks'
import { CNIRepositoryField } from '@/components/provision/CNIRepositoryField'
import { ChoiceField } from '@/components/provision/ChoiceField'
import { ProvisionDay2 } from '@/components/provision/ProvisionDay2'
import { OfflineBundles, BundlePicker } from '@/components/provision/OfflineBundles'
import { KubernetesVersionField } from '@/components/provision/KubernetesVersionField'
import { VersionSourceNote } from '@/components/provision/VersionSourceNote'
import { useKubernetesVersions } from '@/hooks/useKubernetesVersions'
import { cn } from '@/lib/utils'

type PlanForm = {
  offline_bundle_id: string
  name: string
  cluster_name: string
  kubernetes_version: string
  topology: string
  endpoint_mode: string
  control_plane_endpoint: string
  api_port: string
  cni: string
  runtime: string
  pod_cidr: string
  service_cidr: string
  cni_image_repository: string
  image_repository: string
  dns_domain: string
  extra_sans: string
  vip_interface: string
  kube_vip_image: string
  http_proxy: string
  https_proxy: string
  no_proxy: string
  package_mirror: string
  apt_mirror: string
  addons: string[]
  control_plane_host_ids: string[]
  // null follows the single-node default until the user explicitly selects worker roles.
  worker_host_ids: string[] | null
}

type Tab = 'hosts' | 'plans' | 'progress'

const emptyHost = () => ({
  name: '',
  address: '',
  port: '22',
  user: 'root',
  auth_kind: 'password',
  secret: '',
})

const MASKED = ':***@'

const defaultImageRepository = 'registry.aliyuncs.com/google_containers'

function hasNetworkSettings(p: Pick<PlanForm, 'http_proxy' | 'https_proxy' | 'no_proxy' | 'package_mirror' | 'apt_mirror' | 'cni_image_repository' | 'image_repository'>) {
  return Boolean(p.http_proxy || p.https_proxy || p.no_proxy || p.package_mirror || p.apt_mirror || p.cni_image_repository || p.image_repository !== defaultImageRepository)
}

const emptyPlan = (): PlanForm => ({
  offline_bundle_id: '',
  name: '',
  cluster_name: 'kubernetes',
  kubernetes_version: '1.34.13',
  topology: 'single',
  endpoint_mode: 'node',
  control_plane_endpoint: '',
  api_port: '6443',
  cni: 'calico',
  runtime: 'containerd',
  pod_cidr: '192.168.0.0/16',
  service_cidr: '10.96.0.0/12',
  cni_image_repository: '',
  image_repository: defaultImageRepository,
  dns_domain: 'cluster.local',
  extra_sans: '',
  vip_interface: '',
  kube_vip_image: 'docker.io/plndr/kube-vip:v0.8.9',
  http_proxy: '',
  https_proxy: '',
  no_proxy: '',
  package_mirror: '',
  apt_mirror: '',
  addons: [],
  control_plane_host_ids: [],
  worker_host_ids: null,
})

const planFromDefaults = (d?: Record<string, unknown>): PlanForm => {
  const base = emptyPlan()
  if (!d) return base
  const str = (key: keyof PlanForm) => (typeof d[key] === 'string' && d[key] ? (d[key] as string) : (base[key] as string))
  return {
    ...base,
    cluster_name: str('cluster_name'),
    kubernetes_version: str('kubernetes_version'),
    topology: str('topology'),
    endpoint_mode: str('endpoint_mode'),
    api_port: String(typeof d.api_port === 'number' && d.api_port ? d.api_port : base.api_port),
    cni: str('cni'),
    runtime: str('runtime'),
    pod_cidr: str('pod_cidr'),
    service_cidr: str('service_cidr'),
    cni_image_repository: str('cni_image_repository'),
    image_repository: str('image_repository'),
    dns_domain: str('dns_domain'),
    kube_vip_image: str('kube_vip_image') || base.kube_vip_image,
    http_proxy: str('http_proxy'),
    https_proxy: str('https_proxy'),
    no_proxy: str('no_proxy'),
    package_mirror: str('package_mirror'),
    apt_mirror: str('apt_mirror'),
    addons: Array.isArray(d.addons) ? d.addons.filter((item): item is string => typeof item === 'string') : [],
  }
}

/** copy=false keeps the name for editing; masked proxy passwords are kept so the backend can keep the stored ones. */
const planToForm = (p: ProvisionPlan, copy: boolean): PlanForm => ({
  offline_bundle_id: p.offline_bundle_id || '',
  name: copy ? `${p.name}-copy` : p.name,
  cluster_name: p.cluster_name,
  kubernetes_version: p.kubernetes_version,
  topology: p.topology,
  endpoint_mode: p.endpoint_mode,
  control_plane_endpoint: p.control_plane_endpoint,
  api_port: String(p.api_port),
  cni: p.cni,
  runtime: p.runtime,
  pod_cidr: p.pod_cidr,
  service_cidr: p.service_cidr,
  cni_image_repository: p.cni_image_repository || '',
  image_repository: p.image_repository,
  dns_domain: p.dns_domain,
  extra_sans: p.extra_sans,
  vip_interface: p.vip_interface,
  kube_vip_image: p.kube_vip_image || 'docker.io/plndr/kube-vip:v0.8.9',
  http_proxy: p.http_proxy || '',
  https_proxy: p.https_proxy || '',
  no_proxy: p.no_proxy || '',
  package_mirror: p.package_mirror || '',
  apt_mirror: p.apt_mirror || '',
  addons: p.addons || [],
  control_plane_host_ids: p.control_plane_host_ids,
  worker_host_ids: workerRoleHostIds(p),
})

const selectClass = 'rounded border border-line bg-panel-solid px-3 py-2.5 text-sm text-text'

const field = 'flex flex-col gap-1 text-xs text-text-dim'

function parsePort(value: string) {
  const port = Number(value)
  return /^\d+$/.test(value.trim()) && port >= 1 && port <= 65535 ? port : null
}

function hostSpec(h: ProvisionHost) {
  if (!h.cpus) return ''
  return `${h.cpus} CPU · ${(h.memory_mb / 1024).toFixed(1)} GB`
}

function checkTone(status: ProvisionHost['check_status']) {
  if (status === 'ok') return 'ok' as const
  if (status === 'warn') return 'warn' as const
  if (status === 'fail') return 'danger' as const
  return 'neutral' as const
}

function HostTags({ host, owner, checking }: { host: ProvisionHost; owner?: string; checking?: boolean }) {
  const { t, i18n } = useTranslation()
  return (
    <span className="inline-flex flex-wrap items-center gap-1.5" aria-live="polite">
      {checking ? <Badge tone="neutral">{t('provision.checking')}</Badge> : (
        <>
          <Badge tone={host.ssh_connected == null ? 'neutral' : host.ssh_connected ? 'ok' : 'danger'}>
            {t(host.ssh_connected == null ? 'provision.sshUnknown' : host.ssh_connected ? 'provision.sshOnline' : 'provision.sshFailed')}
          </Badge>
          {host.ssh_connected !== false && host.check_status ? (
            <span title={host.check_message || undefined}>
              <Badge tone={checkTone(host.check_status)}>{t(`provision.checkStatus.${host.check_status}`)}</Badge>
            </span>
          ) : null}
          {host.checked_at ? (
            <time className="text-xs text-text-dim" dateTime={host.checked_at}>
              {t('provision.lastCheck', { time: new Date(host.checked_at).toLocaleString(i18n.language) })}
            </time>
          ) : null}
        </>
      )}
      {owner ? <Badge tone="warn">{t('provision.hostOwnedBy', { plan: owner })}</Badge> : null}
    </span>
  )
}

export function ProvisionPage() {
  const { t } = useTranslation()
  const { isAdmin, user, logout } = useAuth()
  const queryClient = useQueryClient()
  // The counter brings the banner back into view when the same error is raised again.
  const [errState, setErrState] = useState({ text: '', n: 0 })
  const err = errState.text
  const setErr = (text: string) => setErrState((s) => ({ text, n: s.n + 1 }))
  const [busy, setBusy] = useState(false)
  const [tab, setTab] = useState<Tab | null>(null)
  const [selectedPlan, setSelectedPlan] = useState('')
  const [checking, setChecking] = useState<Record<string, boolean>>({})
  const [host, setHost] = useState(emptyHost)
  const [editingHost, setEditingHost] = useState<ProvisionHost | null>(null)
  const [hostEpoch, setHostEpoch] = useState(0)
  const [plan, setPlan] = useState<PlanForm>(emptyPlan)
  const [editingPlanId, setEditingPlanId] = useState('')
  const [showNetwork, setShowNetwork] = useState(true)
  const [choiceEpoch, setChoiceEpoch] = useState(0)
  const [scalePlan, setScalePlan] = useState<ProvisionPlan | null>(null)
  const [scaleAdd, setScaleAdd] = useState<string[]>([])
  const [scaleRemove, setScaleRemove] = useState<string[]>([])
  const [showUninstalled, setShowUninstalled] = useState(false)
  const initialPlan = useRef(plan)
  const defaultsApplied = useRef(false)
  const topRef = useRef<HTMLDivElement>(null)
  const errRef = useRef<HTMLDivElement>(null)
  const hostFormRef = useRef<HTMLHeadingElement>(null)
  const hostListRef = useRef<HTMLHeadingElement>(null)
  const planFormRef = useRef<HTMLHeadingElement>(null)
  const scrollTarget = useRef<RefObject<HTMLElement | null> | null>(null)
  const [scrollTick, setScrollTick] = useState(0)
  const scrollTo = (ref: RefObject<HTMLElement | null>) => {
    scrollTarget.current = ref
    setScrollTick((n) => n + 1)
  }

  const defaultsQ = useQuery({ queryKey: ['provision-defaults'], queryFn: provisionApi.defaults, enabled: isAdmin })
  const hostsQ = useQuery({
    queryKey: ['provision-hosts'],
    queryFn: provisionApi.hosts,
    enabled: isAdmin,
    refetchOnWindowFocus: true,
  })
  const plansQ = useQuery({
    queryKey: ['provision-plans'],
    queryFn: provisionApi.plans,
    enabled: isAdmin,
    refetchInterval: (query) => ((query.state.data || []).some((item) => item.status === 'running') ? 2000 : false),
  })

  const mirrors = defaultsQ.data?.package_mirrors ?? []
  const hosts = hostsQ.data || []
  const plans = sortPlans(plansQ.data || [])
  const uninstalledCount = plans.filter((p) => p.status === 'uninstalled').length
  const visiblePlans = showUninstalled ? plans : plans.filter((p) => p.status !== 'uninstalled')
  const addonOptions = supportedAddons(defaultsQ.data)
  const runningPlan = plans.find((p) => p.status === 'running')
  const inventoryReady = hostsQ.data !== undefined && plansQ.data !== undefined
  const activeTab = tab ?? (runningPlan ? 'progress' : hosts.length ? 'plans' : 'hosts')
  const bundles = useQuery({
    queryKey: ['provision-bundles'], queryFn: provisionApi.bundles, enabled: isAdmin && activeTab === 'plans',
    refetchInterval: (q) => offlineApiReconnecting(q.state.error) ? 2500 : false,
    refetchOnWindowFocus: true,
  })
  const offlineBundle = bundles.data?.find((b) => b.id === plan.offline_bundle_id)
  useEffect(() => {
    if (inventoryReady && tab === null) setTab(activeTab)
  }, [inventoryReady, activeTab, tab])
  const previousRun = useRef(runningPlan?.id)
  useEffect(() => {
    if (previousRun.current && previousRun.current !== runningPlan?.id) {
      void queryClient.invalidateQueries({ queryKey: ['provision-hosts'] })
    }
    previousRun.current = runningPlan?.id
  }, [runningPlan?.id, queryClient])
  const progressPlanId = selectedPlan || runningPlan?.id || visiblePlans[0]?.id || plans[0]?.id || ''

  // The page scrolls inside the app shell, so window.scrollTo does nothing here.
  useEffect(() => {
    const target = scrollTarget.current
    scrollTarget.current = null
    ;(target ?? topRef).current?.scrollIntoView({ block: 'start' })
  }, [activeTab, scrollTick])
  useEffect(() => {
    if (errState.text) errRef.current?.scrollIntoView({ block: 'nearest' })
  }, [errState])

  // Hosts that another installed or installing plan already owns; preflight would refuse them.
  const hostOwners = (selfId: string) => {
    const owners: Record<string, string> = {}
    for (const p of plans) {
      if (p.id === selfId || !p.attempt || !['running', 'succeeded', 'failed', 'canceled'].includes(p.status)) continue
      for (const id of [...p.control_plane_host_ids, ...p.worker_host_ids]) owners[id] ||= p.name
    }
    return owners
  }
  const owners = hostOwners(editingPlanId)
  const hostOwnerMap = hostOwners('')
  const workerRoles = plan.worker_host_ids ?? (plan.topology === 'single' ? plan.control_plane_host_ids : [])
  const dualRoles = plan.control_plane_host_ids.filter((id) => workerRoles.includes(id))
  const singleHost = inventoryReady && hosts.length === 1 && !owners[hosts[0].id] ? hosts[0].id : undefined
  const scaleOwners = scalePlan ? hostOwners(scalePlan.id) : {}
  const cpLimit = plan.topology === 'ha' ? 3 : 1

  useEffect(() => {
    if (!defaultsQ.data || defaultsApplied.current) return
    defaultsApplied.current = true
    const defaults = planFromDefaults(defaultsQ.data)
    setPlan((current) => current === initialPlan.current ? defaults : current)
  }, [defaultsQ.data])

  useEffect(() => {
    if (!singleHost || editingPlanId || defaultsQ.isPending || plan.topology !== 'single' || plan.control_plane_host_ids.length) return
    setPlan((p) => ({ ...p, control_plane_host_ids: [singleHost] }))
  }, [singleHost, editingPlanId, defaultsQ.isPending, plan.topology, plan.control_plane_host_ids.length])

  // The version list follows the package mirror and proxy typed into the form, read after a pause.
  const [versionSource, setVersionSource] = useState({ mirror: '', proxy: '', no_proxy: '' })
  useEffect(() => {
    const id = window.setTimeout(
      () => setVersionSource({ mirror: plan.package_mirror.trim(), proxy: (plan.https_proxy || plan.http_proxy).trim(), no_proxy: plan.no_proxy.trim() }),
      600,
    )
    return () => window.clearTimeout(id)
  }, [plan.package_mirror, plan.https_proxy, plan.http_proxy, plan.no_proxy])
  const sourceChanging = versionSource.mirror !== plan.package_mirror.trim()
    || versionSource.proxy !== (plan.https_proxy || plan.http_proxy).trim()
    || versionSource.no_proxy !== plan.no_proxy.trim()
  const lookup = useKubernetesVersions(
    { ...versionSource, form_source: true, plan_id: editingPlanId || undefined },
    isAdmin && !sourceChanging && !plan.offline_bundle_id,
  )
  const versions = sourceChanging ? { ...lookup, data: undefined, error: '', loading: true } : lookup
  const releases = versions.data?.releases ?? defaultsQ.data?.version_presets ?? []
  const versionTouched = useRef(false)
  const versionDefault = versions.data?.default
  useEffect(() => {
    if (!versionDefault || !defaultsQ.data || editingPlanId || versionTouched.current) return
    setPlan((p) => (p.kubernetes_version === versionDefault ? p : { ...p, kubernetes_version: versionDefault }))
    setChoiceEpoch((epoch) => epoch + 1)
  }, [versionDefault, defaultsQ.data, editingPlanId])
  const planMinor = plan.kubernetes_version.trim().replace(/^v/, '').split('.').slice(0, 2).join('.')
  const selectedRelease = versions.data?.releases.find((r) => r.minor === planMinor)

  const refresh = async () => {
    await Promise.all([
      queryClient.invalidateQueries({ queryKey: ['provision-hosts'] }),
      queryClient.invalidateQueries({ queryKey: ['provision-plans'] }),
      queryClient.invalidateQueries({ queryKey: ['provision-plan'] }),
    ])
  }

  const guard = async (fn: () => Promise<void>) => {
    setErr('')
    try {
      await fn()
    } catch (e: any) {
      setErr(e?.message || 'failed')
    }
  }

  const checkHost = (id: string) =>
    guard(async () => {
      setChecking((prev) => ({ ...prev, [id]: true }))
      try {
        const result = await provisionApi.checkHost(id)
        queryClient.setQueryData<ProvisionHost[]>(['provision-hosts'], (rows) =>
          rows?.map((item) => item.id === id ? result : item),
        )
      } finally {
        await queryClient.invalidateQueries({ queryKey: ['provision-hosts'] })
        setChecking((prev) => ({ ...prev, [id]: false }))
      }
    })

  const resetHostForm = () => {
    setEditingHost(null)
    setHost(emptyHost())
    setHostEpoch((epoch) => epoch + 1)
  }

  const goToHostForm = () => {
    resetHostForm()
    setTab('hosts')
    scrollTo(hostFormRef)
  }

  const editHost = (item: ProvisionHost) => {
    setEditingHost(item)
    setHost({
      name: item.name,
      address: item.address,
      port: String(item.port),
      user: item.user,
      auth_kind: item.auth_kind,
      secret: '',
    })
    setHostEpoch((epoch) => epoch + 1)
    scrollTo(hostFormRef)
  }

  const saveHost = async () => {
    if (!host.name.trim()) {
      setErr(t('provision.hostNameRequired'))
      return
    }
    if (!host.address.trim()) {
      setErr(t('provision.hostAddressRequired'))
      return
    }
    const port = parsePort(host.port)
    if (port === null) {
      setErr(t('provision.invalidPort', { field: t('provision.port') }))
      return
    }
    if (!editingHost && !host.secret.trim()) {
      setErr(t('provision.hostSecretRequired'))
      return
    }
    if (editingHost && host.auth_kind !== editingHost.auth_kind && !host.secret.trim()) {
      setErr(t('provision.secretNeededForAuth'))
      return
    }
    setBusy(true)
    await guard(async () => {
      const body = { ...host, port }
      const saved = editingHost ? await provisionApi.updateHost(editingHost.id, body) : await provisionApi.createHost(body)
      if (editingHost) resetHostForm()
      else setHost({ ...host, name: '', address: '', secret: '' })
      setTab('hosts')
      await queryClient.invalidateQueries({ queryKey: ['provision-hosts'] })
      scrollTo(hostListRef)
      void checkHost(saved.id)
    })
    setBusy(false)
  }

  const resetPlanForm = () => {
    setEditingPlanId('')
    versionTouched.current = false
    const fresh = planFromDefaults(defaultsQ.data)
    setPlan(versionDefault ? { ...fresh, kubernetes_version: versionDefault } : fresh)
    setChoiceEpoch((epoch) => epoch + 1)
  }

  const savePlan = async () => {
    if (!plan.name.trim()) {
      setErr(t('provision.planNameRequired'))
      return
    }
    if (plan.topology === 'ha' && plan.control_plane_host_ids.length !== 3) {
      setErr(t('provision.needThree'))
      return
    }
    if (plan.topology === 'single' && plan.control_plane_host_ids.length !== 1) {
      setErr(hosts.length === 0 ? t('provision.noControlPlane') : t('provision.pickOne'))
      return
    }
    const apiPort = parsePort(plan.api_port)
    if (apiPort === null) {
      setErr(t('provision.invalidPort', { field: t('provision.apiPort') }))
      return
    }
    const dedicatedWorkers = workerRoles.filter((id) => !plan.control_plane_host_ids.includes(id))
    const picked = [...plan.control_plane_host_ids, ...dedicatedWorkers]
    const conflict = picked.filter((id) => owners[id])
    if (conflict.length) {
      setErr(
        t('provision.hostsOwned', {
          hosts: conflict.map(hostName).join(', '),
          plan: owners[conflict[0]],
        }),
      )
      return
    }
    setBusy(true)
    await guard(async () => {
      const body = {
        ...plan,
        api_port: apiPort,
        worker_host_ids: dedicatedWorkers,
        dual_role_host_ids: dualRoles,
        allow_schedule: dualRoles.length === plan.control_plane_host_ids.length,
        kube_vip_image: plan.endpoint_mode === 'vip' ? plan.kube_vip_image : '',
      }
      if (editingPlanId) {
        await provisionApi.updatePlan(editingPlanId, body)
      } else {
        await provisionApi.createPlan(body)
      }
      resetPlanForm()
      await refresh()
    })
    setBusy(false)
  }

  const planAction = async (id: string, action: PlanAction, cniRepository?: string) => {
    if (action === 'cancel' && !window.confirm(t('provision.confirmCancel'))) return
    if (action === 'uninstall' && !window.confirm(t('provision.confirmUninstall'))) return
    const target = plans.find((p) => p.id === id)
    if (action === 'fresh' && target && target.attempt > 0 && !window.confirm(t('provision.confirmRedeploy'))) return
    setBusy(true)
    await guard(async () => {
      if (action === 'cancel') {
        await provisionApi.cancel(id)
      } else if (action === 'uninstall') {
        await provisionApi.uninstall(id, true)
        setSelectedPlan(id)
        setTab('progress')
      } else {
        await provisionApi.run(id, action, cniRepository)
        // An install makes the plan read-only; a check keeps it editable.
        if (action !== 'check' && editingPlanId === id) resetPlanForm()
        setSelectedPlan(id)
        setTab('progress')
      }
      await refresh()
    })
    setBusy(false)
  }

  const openScale = (item: ProvisionPlan) => {
    setScalePlan(item)
    setScaleAdd([])
    setScaleRemove([])
    setSelectedPlan(item.id)
    setTab('progress')
  }

  const submitScale = async () => {
    if (!scalePlan) return
    if (!scaleAdd.length && !scaleRemove.length) {
      setErr(t('provision.scaleNeedHosts'))
      return
    }
    if (!window.confirm(t('provision.confirmScale'))) return
    setBusy(true)
    await guard(async () => {
      await provisionApi.scale(scalePlan.id, { add_worker_ids: scaleAdd, remove_worker_ids: scaleRemove })
      setScalePlan(null)
      setSelectedPlan(scalePlan.id)
      setTab('progress')
      await refresh()
    })
    setBusy(false)
  }

  const resumeUpgrade = (item: ProvisionPlan) => {
    if (!window.confirm(t('provision.confirmResumeUpgrade', { version: item.target_version }))) return
    void (async () => {
      setBusy(true)
      await guard(async () => {
        await provisionApi.upgrade(item.id, item.target_version)
        setSelectedPlan(item.id)
        setTab('progress')
        await refresh()
      })
      setBusy(false)
    })()
  }

  const openOps = (item: ProvisionPlan) => {
    setSelectedPlan(item.id)
    setTab('progress')
  }

  const forgetKey = (id: string) =>
    guard(async () => {
      if (!window.confirm(t('provision.confirmForgetKey'))) return
      await provisionApi.forgetHostKey(id)
      await queryClient.invalidateQueries({ queryKey: ['provision-hosts'] })
    })

  const removePlan = (id: string) => {
    if (!window.confirm(t('provision.confirmDeletePlan'))) return
    void (async () => {
      setBusy(true)
      await guard(async () => {
        await provisionApi.deletePlan(id)
        if (selectedPlan === id) setSelectedPlan('')
        if (editingPlanId === id) resetPlanForm()
        await refresh()
      })
      setBusy(false)
    })()
  }

  const removeHost = (item: ProvisionHost) => {
    if (!window.confirm(t('provision.confirmDeleteHost', { name: item.name }))) return
    void (async () => {
      setBusy(true)
      await guard(async () => {
        const id = item.id
        await provisionApi.deleteHost(id)
        if (editingHost?.id === id) resetHostForm()
        setPlan((current) => ({
          ...current,
          control_plane_host_ids: current.control_plane_host_ids.filter((hostId) => hostId !== id),
          worker_host_ids: current.worker_host_ids?.filter((hostId) => hostId !== id) ?? null,
        }))
        setScaleAdd((ids) => ids.filter((hostId) => hostId !== id))
        await refresh()
      })
      setBusy(false)
    })()
  }

  const loadToForm = (p: ProvisionPlan, edit = false) => {
    versionTouched.current = true
    setEditingPlanId(edit ? p.id : '')
    const form = planToForm(p, !edit)
    // A copy must not keep hosts that another live plan still owns; the checkboxes would be stuck on.
    if (!edit) {
      const taken = hostOwners('')
      form.control_plane_host_ids = form.control_plane_host_ids.filter((id) => !taken[id])
      form.worker_host_ids = form.worker_host_ids?.filter((id) => !taken[id]) ?? null
    }
    setPlan(form)
    if (hasNetworkSettings(p)) setShowNetwork(true)
    setChoiceEpoch((epoch) => epoch + 1)
    setTab('plans')
    scrollTo(planFormRef)
  }

  const maskedInCopy =
    !editingPlanId && [plan.http_proxy, plan.https_proxy, plan.package_mirror].some((v) => v.includes(MASKED))

  const hostName = (id: string) => hosts.find((item) => item.id === id)?.name || id

  const stages: { id: Tab; title: string; hint: string; count?: number }[] = [
    { id: 'hosts', title: t('provision.stageHosts'), hint: t('provision.stageHostsHint'), count: hosts.length },
    { id: 'plans', title: t('provision.stagePlans'), hint: t('provision.stagePlansHint'), count: plans.length },
    { id: 'progress', title: t('provision.stageProgress'), hint: t('provision.stageProgressHint') },
  ]

  return (
    <div ref={topRef} className="scroll-mt-4 space-y-4">
      <PageHeader title={t('provision.title')} subtitle={t('provision.subtitle')}
        action={isAdmin && <Link to="/provision/rollouts" className="rounded-lg border border-line px-3 py-2 text-sm font-medium text-cyan hover:bg-cyan-faint">{t('rollouts.title')}</Link>} />
      {!isAdmin ? (
        <Card className="space-y-3 p-4">
          <p className="text-sm text-text">{t('provision.adminOnly', { user: user?.username || '' })}</p>
          <Button type="button" onClick={() => void logout()}>
            {t('provision.switchAdmin')}
          </Button>
        </Card>
      ) : null}
      {isAdmin ? (
        <>
          <nav className="grid gap-2 sm:grid-cols-3" aria-label={t('provision.title')}>
            {stages.map((stage, index) => (
              <button
                key={stage.id}
                type="button"
                onClick={() => setTab(stage.id)}
                className={cn(
                  'flex items-start gap-3 rounded border px-3 py-2.5 text-left transition',
                  activeTab === stage.id ? 'border-cyan bg-cyan-faint' : 'border-line bg-panel-solid hover:border-cyan',
                )}
              >
                <span
                  className={cn(
                    'grid h-6 w-6 shrink-0 place-items-center rounded-full border text-xs font-semibold',
                    activeTab === stage.id ? 'border-cyan bg-cyan text-panel-solid' : 'border-line text-text-dim',
                  )}
                >
                  {index + 1}
                </span>
                <span className="min-w-0">
                  <span className="block text-sm font-semibold text-text">
                    {stage.title}
                    {stage.count !== undefined ? <span className="ml-1 text-text-dim">({stage.count})</span> : null}
                    {stage.id === 'progress' && runningPlan ? (
                      <span className="ml-2 text-xs font-normal text-cyan">{t('provision.status.running')}</span>
                    ) : null}
                  </span>
                  <span className="block truncate text-xs text-text-dim">{stage.hint}</span>
                </span>
              </button>
            ))}
          </nav>
          <p className="text-xs leading-relaxed text-text-dim">{t('provision.hint')}</p>
          {err ? (
            <div
              ref={errRef}
              role="alert"
              className="flex scroll-mt-4 items-start gap-2 rounded border border-danger/30 bg-danger/10 px-4 py-2 text-sm text-danger"
            >
              <span className="min-w-0 flex-1 break-words">{err}</span>
              <button type="button" className="shrink-0 text-xs underline-offset-2 hover:underline" onClick={() => setErr('')}>
                {t('provision.dismiss')}
              </button>
            </div>
          ) : null}

          {hostsQ.error || plansQ.error ? (
            <Card className="flex flex-wrap items-center gap-2 p-4">
              <span role="alert">{t('provision.inventoryError', { message: (hostsQ.error || plansQ.error)?.message })}</span>
              <Button type="button" variant="outline" onClick={() => void refresh()}>{t('provision.retryLoad')}</Button>
            </Card>
          ) : !inventoryReady ? <Card className="p-4">{t('common.loading')}</Card> : null}
          {inventoryReady && activeTab === 'hosts' ? (
            <>
              <Card className="space-y-3 p-4">
                <h2 ref={hostFormRef} className="scroll-mt-6 text-sm font-semibold">
                  {editingHost ? t('provision.editHost', { name: editingHost.name }) : t('provision.addHost')}
                </h2>
                {editingHost ? <p className="text-xs text-text-dim">{t('provision.editHostHint')}</p> : null}
                <div className="grid gap-3 md:grid-cols-3">
                  <label className={field}>
                    {t('provision.name')}
                    <Input value={host.name} placeholder="master-1" onChange={(e) => setHost({ ...host, name: e.target.value })} />
                  </label>
                  <label className={field}>
                    {t('provision.address')}
                    <Input
                      value={host.address}
                      placeholder="192.168.1.11"
                      onChange={(e) => setHost({ ...host, address: e.target.value })}
                    />
                  </label>
                  <ChoiceField
                    resetKey={hostEpoch}
                    label={t('provision.port')}
                    value={host.port}
                    options={[
                      { value: '22', label: '22' },
                      { value: '2222', label: '2222' },
                    ]}
                    onChange={(port) => setHost({ ...host, port })}
                  />
                  <ChoiceField
                    resetKey={hostEpoch}
                    label={t('provision.user')}
                    value={host.user}
                    options={['root', 'ubuntu', 'debian', 'rocky', 'almalinux', 'cloud-user'].map((user) => ({
                      value: user,
                      label: user,
                    }))}
                    onChange={(user) => setHost({ ...host, user })}
                  />
                  <ChoiceField
                    resetKey={hostEpoch}
                    label={t('provision.auth')}
                    value={host.auth_kind}
                    allowCustom={false}
                    options={[
                      { value: 'password', label: t('provision.password') },
                      { value: 'key', label: t('provision.key') },
                    ]}
                    onChange={(auth_kind) => setHost({ ...host, auth_kind })}
                  />
                  <label className={field}>
                    {host.auth_kind === 'key' ? t('provision.secretKey') : t('provision.secretPassword')}
                    {host.auth_kind === 'key' ? (
                      <textarea
                        className="min-h-24 rounded border border-line bg-panel-solid px-3 py-2 font-mono text-xs text-text placeholder:text-text-dim/60"
                        value={host.secret}
                        spellCheck={false}
                        placeholder={editingHost ? t('provision.secretKeep') : '-----BEGIN OPENSSH PRIVATE KEY-----'}
                        onChange={(e) => setHost({ ...host, secret: e.target.value })}
                      />
                    ) : (
                      <Input
                        type="password"
                        autoComplete="new-password"
                        value={host.secret}
                        placeholder={editingHost ? t('provision.secretKeep') : undefined}
                        onChange={(e) => setHost({ ...host, secret: e.target.value })}
                      />
                    )}
                  </label>
                </div>
                <PreflightPreview checks={defaultsQ.data?.preflight_checks} />
                <p className="text-xs text-text-dim">{t('provision.sudoHint')}</p>
                <div className="flex gap-2">
                  <Button type="button" disabled={busy} onClick={() => void saveHost()}>
                    {editingHost ? t('provision.save') : t('provision.addHost')}
                  </Button>
                  {editingHost ? (
                    <Button type="button" variant="ghost" onClick={resetHostForm}>
                      {t('provision.cancelEdit')}
                    </Button>
                  ) : null}
                </div>
              </Card>

              <Card className="p-0">
                <div className="flex items-center justify-between border-b border-line px-4 py-2">
                  <h2 ref={hostListRef} className="scroll-mt-4 text-sm font-semibold">{t('provision.hostList')}</h2>
                  {hosts.length ? (
                    <Button type="button" variant="ghost" onClick={() => setTab('plans')}>
                      {t('provision.nextPlans')}
                    </Button>
                  ) : null}
                </div>
                {hosts.length === 0 ? (
                  <EmptyState>{t('provision.emptyHosts')}</EmptyState>
                ) : (
                  <div className="overflow-x-auto">
                    <table className="w-full text-sm">
                      <thead className="text-left text-xs text-text-dim">
                        <tr>
                          <th className="px-4 py-2 font-medium">{t('provision.name')}</th>
                          <th className="px-4 py-2 font-medium">{t('common.status')}</th>
                          <th className="px-4 py-2 font-medium">{t('provision.address')}</th>
                          <th className="px-4 py-2 font-medium">{t('provision.os')}</th>
                          <th className="px-4 py-2 font-medium">{t('provision.spec')}</th>
                          <th className="px-4 py-2 font-medium text-right">{t('provision.actions')}</th>
                        </tr>
                      </thead>
                      <tbody className="divide-y divide-line">
                        {hosts.map((item) => (
                          <Fragment key={item.id}>
                          <tr className="align-top">
                            <td className="px-4 py-2">
                              <div className="font-medium text-text">{item.name}</div>
                              {item.hostname ? <div className="text-xs text-text-dim">{item.hostname}</div> : null}
                            </td>
                            <td className="max-w-sm px-4 py-2">
                              <HostTags host={item} owner={hostOwnerMap[item.id]} checking={checking[item.id]} />
                              {hostOwnerMap[item.id] && item.check_status === 'warn' ? (
                                <p className="mt-1 text-xs text-text-dim">{t('provision.hostInUseHint')}</p>
                              ) : null}
                              {item.check_message ? (
                                <p className="mt-1 text-xs text-text-dim">{item.check_message}</p>
                              ) : null}
                              {item.host_key_fingerprint ? (
                                <p className="mt-1 break-all font-mono text-[10px] text-text-dim">
                                  {t('provision.hostKey')}: {item.host_key_fingerprint}
                                </p>
                              ) : (
                                <p className="mt-1 text-[10px] text-text-dim">{t('provision.hostKeyNone')}</p>
                              )}
                            </td>
                            <td className="px-4 py-2 text-xs text-text-dim">
                              {item.user}@{item.address}:{item.port}
                            </td>
                            <td className="px-4 py-2 text-xs text-text-dim">
                              {item.os ? `${item.os} ${item.os_version} · ${item.arch}` : '-'}
                            </td>
                            <td className="px-4 py-2 text-xs text-text-dim">{hostSpec(item) || '-'}</td>
                            <td className="px-4 py-2 text-right whitespace-nowrap">
                              <Button
                                type="button"
                                variant="outline"
                                disabled={checking[item.id] || busy}
                                onClick={() => void checkHost(item.id)}
                              >
                                {item.checked_at ? t('provision.recheck') : t('provision.check')}
                              </Button>
                              <Button type="button" variant="ghost" disabled={busy || checking[item.id]} onClick={() => editHost(item)}>
                                {t('provision.edit')}
                              </Button>
                              {item.host_key_fingerprint ? (
                                <Button type="button" variant="ghost" disabled={busy || checking[item.id]} onClick={() => void forgetKey(item.id)}>
                                  {t('provision.forgetKey')}
                                </Button>
                              ) : null}
                              <Button type="button" variant="ghost" disabled={busy || checking[item.id]} onClick={() => void removeHost(item)}>
                                {t('provision.remove')}
                              </Button>
                            </td>
                          </tr>
                          {item.checked_at && (
                            <tr><td colSpan={6} className="px-4 pb-3 pt-1">
                              {item.check_report ? <PreflightDetails report={item.check_report} /> : (
                                <p className="text-xs text-text-dim">{t('provision.preflight.legacyHost')}</p>
                              )}
                            </td></tr>
                          )}
                          </Fragment>
                        ))}
                      </tbody>
                    </table>
                  </div>
                )}
              </Card>
            </>
          ) : null}

          {inventoryReady && activeTab === 'plans' ? (
            <>
              <Card className="space-y-3 p-4">
                <h2 ref={planFormRef} className="scroll-mt-6 text-sm font-semibold">
                  {editingPlanId ? t('provision.editPlan', { name: plan.name }) : t('provision.newPlan')}
                </h2>
                {editingPlanId ? <p className="text-xs text-text-dim">{t('provision.editPlanHint')}</p> : null}
                <BundlePicker bundles={bundles.data || []} value={plan.offline_bundle_id} onSelect={(b) => {
                  versionTouched.current = true
                  setPlan((p) => b ? { ...p, offline_bundle_id: b.id, kubernetes_version: b.version, cni: b.cni,
                    pod_cidr: p.cni === b.cni ? p.pod_cidr : b.cni === 'flannel' ? '10.244.0.0/16' : '192.168.0.0/16',
                    image_repository: b.image_repository, cni_image_repository: b.cni_repository,
                    kube_vip_image: b.vip_image || p.kube_vip_image, addons: p.addons.filter((a) => b.addons?.includes(a)) }
                    : { ...p, offline_bundle_id: '' })
                  setChoiceEpoch((n) => n + 1)
                }} />
                {bundles.error && <div role="alert" className="flex items-center gap-2 text-xs text-warn">
                  <span>{offlineApiReconnecting(bundles.error) ? t('provision.offline.reconnecting') : bundles.error.message}</span>
                  <Button type="button" variant="ghost" disabled={bundles.isFetching} onClick={() => void bundles.refetch()}>{t('provision.offline.retry')}</Button>
                </div>}
                <div className="grid gap-3 md:grid-cols-3">
                  <label className={field}>
                    {t('provision.planName')}
                    <Input
                      value={plan.name}
                      placeholder={t('provision.planNamePlaceholder')}
                      onChange={(e) => setPlan({ ...plan, name: e.target.value })}
                    />
                  </label>
                  <ChoiceField
                    resetKey={choiceEpoch}
                    label={t('provision.clusterName')}
                    value={plan.cluster_name}
                    options={[
                      { value: 'kubernetes', label: 'kubernetes' },
                      { value: 'k8s', label: 'k8s' },
                      { value: 'cluster', label: 'cluster' },
                    ]}
                    onChange={(cluster_name) => setPlan({ ...plan, cluster_name })}
                  />
                  {plan.offline_bundle_id ? <label className={field}>{t('provision.version')}<Input readOnly value={plan.kubernetes_version} /></label> :
                  <div className="flex flex-col gap-1">
                    <KubernetesVersionField
                      key={choiceEpoch}
                      value={plan.kubernetes_version}
                      releases={releases}
                      reference={!versions.data?.live}
                      onChange={(kubernetes_version) => {
                        versionTouched.current = true
                        setPlan((current) => ({ ...current, kubernetes_version }))
                      }}
                    />
                    <VersionSourceNote versions={versions} hasReference={releases.length > 0} fallbackHint={t('provision.versionsFallbackInstall')} />
                    {versionMissing(plan.kubernetes_version, versions.data) ? (
                      <p className="text-xs leading-relaxed text-warn">
                        {t('provision.versionMissing', { version: plan.kubernetes_version.trim(), source: versions.data?.source })}
                      </p>
                    ) : selectedRelease && !selectedRelease.verified ? (
                      <p className="text-xs leading-relaxed text-warn">{t('provision.versionUnverifiedHint')}</p>
                    ) : null}
                  </div>}
                  <ChoiceField
                    resetKey={choiceEpoch}
                    label={t('provision.topology')}
                    value={plan.topology}
                    allowCustom={false}
                    options={[
                      { value: 'single', label: t('provision.single') },
                      { value: 'ha', label: t('provision.ha') },
                    ]}
                    onChange={(topology) =>
                      setPlan({
                        ...plan,
                        topology,
                        endpoint_mode: topology === 'ha' ? 'vip' : topology === 'single' ? 'node' : plan.endpoint_mode,
                        control_plane_host_ids:
                          topology === 'single' ? plan.control_plane_host_ids.slice(0, 1) : plan.control_plane_host_ids,
                      })
                    }
                  />
                  <ChoiceField
                    resetKey={choiceEpoch}
                    label={t('provision.endpointMode')}
                    value={plan.endpoint_mode}
                    allowCustom={false}
                    options={[
                      ...(plan.topology === 'ha' ? [] : [{ value: 'node', label: t('provision.endpointNode') }]),
                      ...(plan.topology === 'single' ? [] : [{ value: 'vip', label: t('provision.endpointVip') }]),
                      { value: 'external', label: t('provision.endpointExternal') },
                    ]}
                    onChange={(endpoint_mode) => setPlan({ ...plan, endpoint_mode })}
                  />
                  <ChoiceField
                    resetKey={choiceEpoch}
                    label={t('provision.apiPort')}
                    value={plan.api_port}
                    options={[
                      { value: '6443', label: '6443' },
                      { value: '8443', label: '8443' },
                      { value: '9443', label: '9443' },
                    ]}
                    onChange={(api_port) => setPlan({ ...plan, api_port })}
                  />
                  {plan.endpoint_mode !== 'node' ? (
                    <ChoiceField
                      resetKey={choiceEpoch}
                      label={t('provision.endpoint')}
                      value={plan.control_plane_endpoint}
                      placeholder="192.168.1.10"
                      options={[]}
                      onChange={(control_plane_endpoint) => setPlan({ ...plan, control_plane_endpoint })}
                    />
                  ) : null}
                  {plan.endpoint_mode === 'vip' ? (
                    <>
                      <ChoiceField
                        resetKey={choiceEpoch}
                        label={t('provision.vipInterface')}
                        value={plan.vip_interface}
                        placeholder={t('provision.vipInterfaceHint')}
                        options={[
                          { value: '', label: t('provision.defaultNic') },
                          { value: 'eth0', label: 'eth0' },
                          { value: 'ens18', label: 'ens18' },
                          { value: 'ens33', label: 'ens33' },
                          { value: 'ens160', label: 'ens160' },
                          { value: 'ens192', label: 'ens192' },
                        ]}
                        onChange={(vip_interface) => setPlan({ ...plan, vip_interface })}
                      />
                      <ChoiceField
                        resetKey={choiceEpoch}
                        label={t('provision.kubeVipImage')}
                        value={plan.kube_vip_image}
                        options={[
                          { value: 'docker.io/plndr/kube-vip:v0.8.9', label: 'docker.io/plndr/kube-vip:v0.8.9' },
                          { value: 'ghcr.io/kube-vip/kube-vip:v0.8.9', label: 'ghcr.io/kube-vip/kube-vip:v0.8.9' },
                        ]}
                        onChange={(kube_vip_image) => setPlan({ ...plan, kube_vip_image })}
                      />
                    </>
                  ) : null}
                  {plan.offline_bundle_id ? <label className={field}>{t('provision.cni')}<Input readOnly value={plan.cni} /></label> : <ChoiceField
                    resetKey={choiceEpoch}
                    label={t('provision.cni')}
                    value={plan.cni}
                    allowCustom={false}
                    options={[
                      { value: 'calico', label: 'Calico' },
                      { value: 'flannel', label: 'Flannel' },
                      { value: 'cilium', label: 'Cilium' },
                    ]}
                    onChange={(cni) => {
                      let pod_cidr = plan.pod_cidr
                      if (cni === 'flannel' && plan.pod_cidr === '192.168.0.0/16') pod_cidr = '10.244.0.0/16'
                      if (cni !== 'flannel' && plan.cni === 'flannel' && plan.pod_cidr === '10.244.0.0/16') {
                        pod_cidr = '192.168.0.0/16'
                      }
                      setPlan({ ...plan, cni, pod_cidr, cni_image_repository: '' })
                      if (pod_cidr !== plan.pod_cidr) setChoiceEpoch((epoch) => epoch + 1)
                    }}
                  />}
                  <ChoiceField
                    resetKey={choiceEpoch}
                    label={t('provision.runtime')}
                    value={plan.runtime}
                    allowCustom={false}
                    options={[{ value: 'containerd', label: 'containerd' }]}
                    onChange={(runtime) => setPlan({ ...plan, runtime })}
                  />
                  <ChoiceField
                    resetKey={choiceEpoch}
                    label={t('provision.podCIDR')}
                    value={plan.pod_cidr}
                    placeholder="192.168.0.0/16"
                    options={['192.168.0.0/16', '10.244.0.0/16', '172.16.0.0/16', '10.10.0.0/16'].map((cidr) => ({
                      value: cidr,
                      label: cidr,
                    }))}
                    onChange={(pod_cidr) => setPlan({ ...plan, pod_cidr })}
                  />
                  <ChoiceField
                    resetKey={choiceEpoch}
                    label={t('provision.serviceCIDR')}
                    value={plan.service_cidr}
                    placeholder="10.96.0.0/12"
                    options={['10.96.0.0/12', '10.96.0.0/16', '10.1.0.0/16'].map((cidr) => ({ value: cidr, label: cidr }))}
                    onChange={(service_cidr) => setPlan({ ...plan, service_cidr })}
                  />
                  <ChoiceField
                    resetKey={choiceEpoch}
                    label={t('provision.dnsDomain')}
                    value={plan.dns_domain}
                    options={[
                      { value: 'cluster.local', label: 'cluster.local' },
                      { value: 'k8s.local', label: 'k8s.local' },
                    ]}
                    onChange={(dns_domain) => setPlan({ ...plan, dns_domain })}
                  />
                  <ChoiceField
                    resetKey={choiceEpoch}
                    label={t('provision.extraSANs')}
                    value={plan.extra_sans}
                    placeholder="api.example.com, 10.0.0.8"
                    options={[{ value: '', label: t('provision.noExtraSAN') }]}
                    onChange={(extra_sans) => setPlan({ ...plan, extra_sans })}
                  />
                </div>
                <div className="grid gap-3 md:grid-cols-2">
                  <fieldset className={cn(field, 'rounded border border-line p-3')}>
                    <legend className="px-1">
                      {t('provision.controlPlane')} · {plan.control_plane_host_ids.length}/{cpLimit}
                    </legend>
                    {hosts.length === 0 ? <span>{t('provision.noControlPlane')}</span> : null}
                    {hosts.map((item) => {
                      const selected = plan.control_plane_host_ids.includes(item.id)
                      const atLimit = plan.topology === 'ha' && plan.control_plane_host_ids.length >= cpLimit
                      const disabled = !selected && (Boolean(owners[item.id]) || atLimit)
                      return (
                        <label key={item.id} className={cn('flex flex-wrap items-center gap-2 text-sm text-text', disabled && 'opacity-60')}>
                          <input
                            type={plan.topology === 'single' ? 'radio' : 'checkbox'}
                            name="control-plane"
                            disabled={disabled}
                            checked={selected}
                            onChange={(e) => {
                              const next = plan.topology === 'single' ? [item.id] : e.target.checked
                                ? [...plan.control_plane_host_ids, item.id]
                                : plan.control_plane_host_ids.filter((id) => id !== item.id)
                              setPlan({ ...plan, control_plane_host_ids: next })
                            }}
                          />
                          {item.name}
                          <span className="text-xs text-text-dim">{item.address} {hostSpec(item)}</span>
                          {dualRoles.includes(item.id) ? <Badge tone="accent">{t('provision.dualRole')}</Badge> : null}
                          <HostTags host={item} owner={owners[item.id]} checking={checking[item.id]} />
                        </label>
                      )
                    })}
                  </fieldset>
                  <fieldset className={cn(field, 'rounded border border-line p-3')}>
                    <legend className="px-1">{t('provision.workers')} · {workerRoles.length}</legend>
                    {hosts.map((item) => {
                      const isControlPlane = plan.control_plane_host_ids.includes(item.id)
                      const checked = workerRoles.includes(item.id)
                      const disabled = Boolean(owners[item.id]) && !checked
                      return (
                        <label key={item.id} className={cn('flex flex-wrap items-center gap-2 text-sm text-text', disabled && 'opacity-60')}>
                          <input
                            type="checkbox"
                            disabled={disabled}
                            checked={checked}
                            onChange={(e) => {
                              const next = e.target.checked ? [...workerRoles, item.id] : workerRoles.filter((id) => id !== item.id)
                              setPlan({ ...plan, worker_host_ids: next })
                            }}
                          />
                          {item.name}
                          <span className="text-xs text-text-dim">{item.address} {hostSpec(item)}</span>
                          {isControlPlane ? (
                            <Badge tone={checked ? 'accent' : 'neutral'}>
                              {t(checked ? 'provision.dualRole' : 'provision.controlPlaneOnly')}
                            </Badge>
                          ) : null}
                          <HostTags host={item} owner={owners[item.id]} checking={checking[item.id]} />
                        </label>
                      )
                    })}
                    {hosts.length === 0 || hosts.every((h) => owners[h.id]) ? (
                      <p>{t('provision.noAvailableWorkers')}</p>
                    ) : plan.control_plane_host_ids.length > 0 && !workerRoles.length ? (
                      <p className="text-warn">{t('provision.noSchedulableNodes')}</p>
                    ) : null}
                    {hosts.every((h) => plan.control_plane_host_ids.includes(h.id) || owners[h.id]) ? (
                      <Button type="button" variant="outline" className="self-start" onClick={goToHostForm}>{t('provision.addHost')}</Button>
                    ) : null}
                  </fieldset>
                </div>
                {hosts.length > 0 && hosts.every((h) => owners[h.id]) ? (
                  <p className="text-xs leading-relaxed text-warn">{t('provision.allHostsOwned')}</p>
                ) : null}
                {!plan.offline_bundle_id && <div className="rounded border border-line">
                  <button
                    type="button"
                    className="flex w-full items-center gap-2 px-3 py-2 text-left text-sm font-semibold text-text"
                    aria-expanded={showNetwork}
                    onClick={() => setShowNetwork((v) => !v)}
                  >
                    {showNetwork ? <ChevronDown className="h-4 w-4" /> : <ChevronRight className="h-4 w-4" />}
                    {t('provision.networkSection')}
                    {!showNetwork && hasNetworkSettings(plan) ? (
                      <Badge tone="accent">{t('provision.networkSet')}</Badge>
                    ) : null}
                  </button>
                  {showNetwork ? (
                    <div className="space-y-3 border-t border-line p-3">
                      <div className="grid gap-3 md:grid-cols-2">
                        <ChoiceField
                          resetKey={choiceEpoch}
                          label={t('provision.imageRepository')}
                          value={plan.image_repository}
                          options={[
                            { value: 'registry.aliyuncs.com/google_containers', label: 'registry.aliyuncs.com/google_containers' },
                            { value: 'registry.k8s.io', label: 'registry.k8s.io' },
                          ]}
                          onChange={(image_repository) => setPlan({ ...plan, image_repository })}
                        />
                        <CNIRepositoryField
                          cni={plan.cni}
                          value={plan.cni_image_repository}
                          resetKey={choiceEpoch}
                          onChange={(cni_image_repository) => setPlan({ ...plan, cni_image_repository })}
                        />
                        {plan.cni === 'cilium' ? <p className="self-center text-xs text-text-dim">{t('provision.ciliumRepositoryHint')}</p> : null}
                      </div>
                      <div className="grid gap-3 md:grid-cols-2">
                        <ChoiceField
                          resetKey={choiceEpoch}
                          label={t('provision.packageMirror')}
                          value={plan.package_mirror}
                          placeholder="https://mirrors.example.com/kubernetes-new"
                          options={[
                            { value: '', label: t('provision.packageMirrorOfficial') },
                            ...mirrors.map((m) => ({ value: m.url, label: `${t(`provision.mirrorName.${m.id}`)} · ${m.url}` })),
                          ]}
                          onChange={(package_mirror) => setPlan({ ...plan, package_mirror })}
                        />
                        <ChoiceField
                          resetKey={choiceEpoch}
                          label={t('provision.aptMirror')}
                          value={plan.apt_mirror}
                          placeholder="mirrors.example.com"
                          options={[
                            { value: '', label: t('provision.aptMirrorKeep') },
                            ...['mirrors.aliyun.com', 'mirrors.tuna.tsinghua.edu.cn', 'mirrors.ustc.edu.cn'].map(
                              (mirror) => ({ value: mirror, label: mirror }),
                            ),
                          ]}
                          onChange={(apt_mirror) => setPlan({ ...plan, apt_mirror })}
                        />
                      </div>
                      <PackageMirrorChecks
                        mirrors={mirrors}
                        hosts={hosts}
                        defaultHost={plan.control_plane_host_ids[0]}
                        settings={{ version: plan.kubernetes_version, proxy: (plan.https_proxy || plan.http_proxy).trim(), no_proxy: plan.no_proxy.trim(), plan_id: editingPlanId || undefined }}
                        selected={plan.package_mirror}
                        onSelect={(package_mirror) => {
                          versionTouched.current = true
                          setPlan((current) => ({ ...current, package_mirror }))
                          setChoiceEpoch((epoch) => epoch + 1)
                        }}
                      />
                      <div className="grid gap-3 md:grid-cols-3">
                        <ChoiceField
                          resetKey={choiceEpoch}
                          label={t('provision.httpProxy')}
                          value={plan.http_proxy}
                          placeholder="http://user:pass@10.0.0.2:3128"
                          options={[{ value: '', label: t('provision.noProxy') }]}
                          onChange={(http_proxy) => setPlan({ ...plan, http_proxy })}
                        />
                        <ChoiceField
                          resetKey={choiceEpoch}
                          label={t('provision.httpsProxy')}
                          value={plan.https_proxy}
                          placeholder="http://10.0.0.2:3128"
                          options={[{ value: '', label: t('provision.sameAsHttpProxy') }]}
                          onChange={(https_proxy) => setPlan({ ...plan, https_proxy })}
                        />
                        <ChoiceField
                          resetKey={choiceEpoch}
                          label={t('provision.noProxyList')}
                          value={plan.no_proxy}
                          placeholder="10.0.0.0/8, .corp.example.com"
                          options={[{ value: '', label: t('provision.noProxyAuto') }]}
                          onChange={(no_proxy) => setPlan({ ...plan, no_proxy })}
                        />
                      </div>
                      <p className="text-xs leading-relaxed text-text-dim">{t('provision.networkHint')}</p>
                      {maskedInCopy ? <p className="text-xs text-warn">{t('provision.maskedInCopy')}</p> : null}
                    </div>
                  ) : null}
                </div>}
                <fieldset className={cn(field, 'rounded border border-line p-3')}>
                  <legend className="px-1">{t('provision.addonsLegend')}</legend>
                  {addonOptions.map((name) => (
                    <label key={name} className="flex items-start gap-2 text-sm text-text">
                      <input
                        type="checkbox"
                        className="mt-1"
                        disabled={Boolean(offlineBundle && !offlineBundle.addons?.includes(name))}
                        checked={plan.addons.includes(name)}
                        onChange={(e) =>
                          setPlan({
                            ...plan,
                            addons: e.target.checked
                              ? [...plan.addons, name]
                              : plan.addons.filter((item) => item !== name),
                          })
                        }
                      />
                      <span>
                        {t(`provision.addon.${name}.name`, { defaultValue: name })}
                        <span className="mt-0.5 block text-xs text-text-dim">
                          {t(`provision.addon.${name}.desc`, { defaultValue: '' })}
                        </span>
                      </span>
                    </label>
                  ))}
                </fieldset>
                <PreflightPreview checks={plan.offline_bundle_id && Array.isArray(defaultsQ.data?.preflight_checks)
                  ? [...defaultsQ.data.preflight_checks.filter((key) => !['repository', 'package_version'].includes(key)), 'offline_bundle', 'offline_space']
                  : defaultsQ.data?.preflight_checks} />
                <p className="text-xs text-text-dim">
                  {t('provision.summary')}: {plan.cluster_name} · {planShape(t, plan)}
                  {' · '}v{plan.kubernetes_version} · {plan.cni} · {plan.pod_cidr} / {plan.service_cidr} · {plan.image_repository}
                  {dualRoles.length ? ` · ${t('provision.dualRole')} · ${dualRoles.map(hostName).join(', ')}` : ''}
                  {plan.http_proxy || plan.https_proxy
                    ? ` · ${t('provision.summaryProxy', { proxy: plan.http_proxy || plan.https_proxy })}`
                    : ''}
                  {plan.package_mirror ? ` · ${t('provision.summaryPackageMirror', { mirror: plan.package_mirror })}` : ''}
                  {plan.apt_mirror ? ` · ${t('provision.summaryAptMirror', { mirror: plan.apt_mirror })}` : ''}
                  {plan.addons.length ? ` · ${t('provision.summaryAddons', { addons: plan.addons.join(', ') })}` : ''}
                </p>
                <div className="flex gap-2">
                  <Button type="button" disabled={busy || hosts.length === 0} onClick={() => void savePlan()}>
                    {editingPlanId ? t('provision.savePlan') : t('provision.addPlan')}
                  </Button>
                  {editingPlanId ? (
                    <Button type="button" variant="ghost" onClick={resetPlanForm}>
                      {t('provision.cancelEdit')}
                    </Button>
                  ) : (
                    <Button type="button" variant="ghost" onClick={resetPlanForm}>
                      {t('provision.resetDefaults')}
                    </Button>
                  )}
                </div>
              </Card>

              <Card className="p-0">
                <div className="flex flex-wrap items-center justify-between gap-2 border-b border-line px-4 py-2">
                  <h2 className="text-sm font-semibold">{t('provision.plans')}</h2>
                  {uninstalledCount > 0 ? (
                    <label className="flex items-center gap-2 text-xs text-text-dim">
                      <input
                        type="checkbox"
                        checked={showUninstalled}
                        onChange={(e) => setShowUninstalled(e.target.checked)}
                      />
                      {t('provision.showUninstalled', { n: uninstalledCount })}
                    </label>
                  ) : null}
                </div>
                {visiblePlans.length === 0 ? (
                  <EmptyState>
                    {plans.length === 0
                      ? t('provision.emptyPlans')
                      : t('provision.emptyPlansHidden', { n: uninstalledCount })}
                  </EmptyState>
                ) : (
                  <ul className="divide-y divide-line">
                    {visiblePlans.map((item) => {
                      const running = item.status === 'running'
                      const install = installAction(item)
                      const ops = canBackup(item) || canResumeUpgrade(item)
                      const p = item.progress
                      const step = p.step_key
                        ? `${t(`provision.step.${stepKind(p.step_key)}`)}${p.step_host ? ` · ${p.step_host}` : ''}`
                        : ''
                      return (
                        <li key={item.id} className="space-y-2 px-4 py-3">
                          <div className="flex flex-wrap items-center gap-2">
                            <span className="font-semibold">{item.name}</span>
                            <Badge tone={planTone(item.status)}>{t(`provision.status.${item.status}`)}</Badge>
                            <PendingUpgradeBadge plan={item} />
                            {editingPlanId === item.id ? <Badge tone="accent">{t('provision.editing')}</Badge> : null}
                            <span className="text-xs text-text-dim">
                              {item.cluster_name} · {planShape(t, item)}
                              {' · '}v{item.kubernetes_version} · {item.cni} · {item.pod_cidr} / {item.service_cidr}
                            </span>
                            <PlanExtras plan={item} />
                            <span className="ml-auto flex flex-wrap gap-2">
                              {install ? (
                                <Button type="button" disabled={busy} onClick={() => void planAction(item.id, install)}>
                                  {install === 'resume' ? t('provision.resume') : t('provision.run')}
                                </Button>
                              ) : null}
                              {canCheck(item) ? (
                                <Button
                                  type="button"
                                  variant="outline"
                                  disabled={busy}
                                  onClick={() => void planAction(item.id, 'check')}
                                >
                                  {t('provision.checkOnly')}
                                </Button>
                              ) : null}
                              {running ? (
                                <Button
                                  type="button"
                                  variant="danger"
                                  disabled={busy}
                                  onClick={() => void planAction(item.id, 'cancel')}
                                >
                                  {t('provision.cancel')}
                                </Button>
                              ) : null}
                              {ops && !running ? (
                                <Button type="button" variant="outline" disabled={busy} onClick={() => openOps(item)}>
                                  {t('provision.ops')}
                                </Button>
                              ) : item.status !== 'draft' ? (
                                <Button
                                  type="button"
                                  variant="outline"
                                  onClick={() => {
                                    setSelectedPlan(item.id)
                                    setTab('progress')
                                  }}
                                >
                                  {t('provision.viewProgress')}
                                </Button>
                              ) : null}
                              {canScale(item) ? (
                                <Button type="button" variant="outline" disabled={busy} onClick={() => openScale(item)}>
                                  {t('provision.scale')}
                                </Button>
                              ) : null}
                              {canUninstall(item) ? (
                                <Button
                                  type="button"
                                  variant="danger"
                                  disabled={busy}
                                  onClick={() => void planAction(item.id, 'uninstall')}
                                >
                                  {t('provision.uninstall')}
                                </Button>
                              ) : null}
                              {canEditPlan(item) ? (
                                <Button type="button" variant="ghost" disabled={busy} onClick={() => loadToForm(item, true)}>
                                  {t('provision.edit')}
                                </Button>
                              ) : null}
                              <Button type="button" variant="ghost" disabled={busy} onClick={() => loadToForm(item)}>
                                {t('provision.loadToForm')}
                              </Button>
                              <Button
                                type="button"
                                variant="ghost"
                                disabled={running || busy}
                                onClick={() => void removePlan(item.id)}
                              >
                                {t('provision.remove')}
                              </Button>
                            </span>
                          </div>
                          {item.attempt || p.total ? (
                            <div className="space-y-1">
                              <PlanProgressBar plan={item} />
                              <p className="text-xs text-text-dim">
                                {t('provision.progressLabel', {
                                  done: p.done,
                                  total: p.total,
                                  pct: p.total ? Math.round((p.done / p.total) * 100) : 0,
                                })}
                                {step && running ? ` · ${t('provision.currentStep', { step })}` : ''}
                                {step && p.step_error ? ` · ${t('provision.failedStep', { step })}` : ''}
                              </p>
                            </div>
                          ) : null}
                          <p className="text-xs text-text-dim">
                            {t('provision.controlPlane')}: {item.control_plane_host_ids.map(hostName).join(', ') || '-'}
                            {' · '}
                            {t('provision.workers')}: {workerRoleHostIds(item).map(hostName).join(', ') || '-'}
                          </p>
                        </li>
                      )
                    })}
                  </ul>
                )}
              </Card>
            </>
          ) : null}

          {inventoryReady && activeTab === 'progress' ? (
            plans.length === 0 ? (
              <Card>
                <EmptyState>{t('provision.noPlans')}</EmptyState>
              </Card>
            ) : (
              <div className="space-y-3">
                <label className={cn(field, 'max-w-md')}>
                  {t('provision.pickPlan')}
                  <select
                    className={selectClass}
                    value={progressPlanId}
                    onChange={(e) => setSelectedPlan(e.target.value)}
                  >
                    {plans.map((item) => (
                      <option key={item.id} value={item.id}>
                        {item.name} · {t(`provision.status.${item.status}`)}
                      </option>
                    ))}
                  </select>
                </label>
                {scalePlan && scalePlan.id === progressPlanId ? (
                  <Card className="space-y-3 p-4">
                    <div className="flex items-center justify-between gap-2">
                      <h2 className="text-sm font-semibold">{t('provision.scaleTitle', { name: scalePlan.name })}</h2>
                      <Button type="button" variant="ghost" onClick={() => setScalePlan(null)}>
                        {t('common.cancel')}
                      </Button>
                    </div>
                    <p className="text-xs text-text-dim">{t('provision.scaleHint')}</p>
                    <div className="grid gap-3 md:grid-cols-2">
                      <fieldset className={cn(field, 'rounded border border-line p-3')}>
                        <legend className="px-1">{t('provision.scaleAdd')}</legend>
                        {hosts
                          .filter(
                            (h) =>
                              !scalePlan.control_plane_host_ids.includes(h.id) &&
                              !scalePlan.worker_host_ids.includes(h.id),
                          )
                          .map((h) => {
                            const owned = Boolean(scaleOwners[h.id])
                            return (
                              <label
                                key={h.id}
                                className={cn('flex items-center gap-2 text-sm text-text', owned && 'opacity-60')}
                              >
                                <input
                                  type="checkbox"
                                  disabled={owned}
                                  checked={scaleAdd.includes(h.id)}
                                  onChange={({ target: { checked } }) =>
                                    setScaleAdd((prev) =>
                                      checked ? [...prev, h.id] : prev.filter((id) => id !== h.id),
                                    )
                                  }
                                />
                                {h.name}
                                <span className="text-xs text-text-dim">{h.address}</span>
                                <HostTags host={h} owner={scaleOwners[h.id]} checking={checking[h.id]} />
                              </label>
                            )
                          })}
                        {hosts.every(
                          (h) =>
                            scalePlan.control_plane_host_ids.includes(h.id) ||
                            scalePlan.worker_host_ids.includes(h.id) || Boolean(scaleOwners[h.id]),
                        ) ? (
                          <span className="text-xs text-text-dim">{t('provision.scaleNoSpare')}</span>
                        ) : null}
                      </fieldset>
                      <fieldset className={cn(field, 'rounded border border-line p-3')}>
                        <legend className="px-1">{t('provision.scaleRemove')}</legend>
                        {scalePlan.worker_host_ids.map((id) => {
                          const h = hosts.find((item) => item.id === id)
                          return (
                            <label key={id} className="flex items-center gap-2 text-sm text-text">
                              <input
                                type="checkbox"
                                checked={scaleRemove.includes(id)}
                                onChange={({ target: { checked } }) =>
                                  setScaleRemove((prev) =>
                                    checked ? [...prev, id] : prev.filter((x) => x !== id),
                                  )
                                }
                              />
                              {h?.name || id}
                              <span className="text-xs text-text-dim">{h?.address}</span>
                            </label>
                          )
                        })}
                        {scalePlan.worker_host_ids.length === 0 ? (
                          <span className="text-xs text-text-dim">{t('provision.scaleNoWorkers')}</span>
                        ) : null}
                      </fieldset>
                    </div>
                    <Button type="button" disabled={busy} onClick={() => void submitScale()}>
                      {t('provision.scaleRun')}
                    </Button>
                  </Card>
                ) : null}
                {progressPlanId ? (
                  <ProvisionProgress
                    key={progressPlanId}
                    planId={progressPlanId}
                    busy={busy}
                    onAction={planAction}
                    onScale={openScale}
                    onResumeUpgrade={(item) => void resumeUpgrade(item)}
                    extra={(detail) => (
                      <>
                      <OfflineBundles key={detail.id} plan={detail} hosts={hosts} refresh={refresh} />
                      <ProvisionDay2 key={detail.id + "-ops"} plan={detail} addonOptions={addonOptions} onStarted={refresh} />
                      </>
                    )}
                  />
                ) : null}
              </div>
            )
          ) : null}
        </>
      ) : null}
    </div>
  )
}
