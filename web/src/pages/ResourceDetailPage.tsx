import { CronJobPanel } from '@/components/CronJobPanel'
import { WorkloadOverview } from '@/components/WorkloadOverview'
import { WorkloadWarnings } from '@/components/WorkloadWarnings'
import { ReleaseHistory } from '@/components/ReleaseHistory'
import { PodLogs } from '@/components/PodLogs'
import { ResourceQueryNotice } from '@/components/ResourceQueryNotice'
import { RetainedYaml } from '@/components/RetainedYaml'
import { useWorkload } from '@/hooks/useWorkload'
import { ChangePreview } from '@/components/ChangePreview'
import { useMemo, useState } from 'react'
import { diagnosisLink } from '@/lib/claimDiagnosis'
import { useTranslation } from 'react-i18next'
import { Link, useLocation, useNavigate, useParams, useSearchParams } from 'react-router-dom'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { GitOpsNotice } from '@/components/GitOpsNotice'
import { useYamlEditor } from '@/components/useYamlEditor'
import { ArrowLeft, Bot, Pencil, RefreshCw, Save, X } from 'lucide-react'
import { PodReasonNote } from '@/components/PodReasonNote'
import { podStatusView } from '@/lib/podReason'
import {
  getClusterScopedResource,
  getNamespacedResource,
  listNamespacedResource,
  metaName,
  updateNamespacedResource,
} from '@/api/resources'
import { getObjectEvents } from '@/api/cluster'
import { accessDenied, apiPatch } from '@/lib/api'
import { useAuth } from '@/store/auth'
import { useCluster } from '@/store/cluster'
import { Badge, Button, Card, EmptyState, PageHeader } from '@/components/ui'
import { HudTable, HudTableScroll } from '@/components/HudTableScroll'
import { AgeCell, CreatedCell } from '@/components/AgeCell'
import { PercentCell } from '@/components/PodMetricCells'
import { ConfirmDialog } from '@/components/ConfirmDialog'
import { ResourceDeleteButton } from '@/components/ResourceDeleteButton'
import { podMetricsKey, usePodMetricsMap } from '@/hooks/usePodMetricsMap'
import { PromTimeChart } from '@/components/PromTimeChart'
import { ScaleDialog } from '@/components/ScaleDialog'
import { PodWorkbench } from '@/components/PodWorkbench'
import { NodeOpsControls } from '@/components/NodeOpsControls'
import { buildInvestigateHref, kindFromResource } from '@/lib/aiInvestigate'
import { historyLink } from '@/lib/logHistory'
import { pluginTitle } from '@/lib/plugins'
import { usePlugins } from '@/lib/usePlugins'
import { PluginPanel } from '@/components/PluginPanel'

type Tab = 'logs' | 'history' | 'summary' | 'events' | 'yaml' | 'metrics' | 'related'

const KIND_MAP: Record<string, string> = {
  pods: 'Pod',
  deployments: 'Deployment',
  statefulsets: 'StatefulSet',
  daemonsets: 'DaemonSet',
  services: 'Service',
  configmaps: 'ConfigMap',
  secrets: 'Secret',
  jobs: 'Job',
  cronjobs: 'CronJob',
  ingresses: 'Ingress',
  networkpolicies: 'NetworkPolicy',
  gatewayclasses: 'GatewayClass',
  gateways: 'Gateway',
  httproutes: 'HTTPRoute',
  serviceaccounts: 'ServiceAccount',
  persistentvolumeclaims: 'PersistentVolumeClaim',
  persistentvolumes: 'PersistentVolume',
  storageclasses: 'StorageClass',
  roles: 'Role',
  rolebindings: 'RoleBinding',
  clusterroles: 'ClusterRole',
  clusterrolebindings: 'ClusterRoleBinding',
  nodes: 'Node',
  namespaces: 'Namespace',
  replicasets: 'ReplicaSet',
  replicationcontrollers: 'ReplicationController',
  podtemplates: 'PodTemplate',
  endpoints: 'Endpoints',
  endpointslices: 'EndpointSlice',
  leases: 'Lease',
  ingressclasses: 'IngressClass',
  servicecidrs: 'ServiceCIDR',
  priorityclasses: 'PriorityClass',
  runtimeclasses: 'RuntimeClass',
  mutatingwebhookconfigurations: 'MutatingWebhookConfiguration',
  validatingwebhookconfigurations: 'ValidatingWebhookConfiguration',
  volumeattachments: 'VolumeAttachment',
  csidrivers: 'CSIDriver',
  csinodes: 'CSINode',
}

export function ResourceDetailPage({
  resource,
  namespaced = true,
}: {
  resource: string
  namespaced?: boolean
}) {
  const { t, i18n } = useTranslation()
  const { namespace = '', name = '' } = useParams()
  const location = useLocation()
  const [searchParams, setSearchParams] = useSearchParams()
  const { clusterId } = useCluster()
  const pluginsQ = usePlugins()
  const pluginLinks = pluginsQ.items.filter(plugin => plugin.resources.includes(resource))
  const [pluginFrame, setPluginFrame] = useState('')
  const selectedPlugin = pluginLinks.find(plugin => plugin.id === pluginFrame)
  const { canMutate, checkPermission, isAdmin } = useAuth()
  const navigate = useNavigate()
  const queryClient = useQueryClient()
  const listHref = `/${resource}`
  const openConsole = (tab: 'logs' | 'exec') => {
    // replace — do not push a history entry, or browser Back only dismisses the console
    const next = new URLSearchParams(searchParams)
    next.set('console', tab)
    setSearchParams(next, { replace: true, state: location.state })
  }
  const goBack = () => {
    const from = (location.state as { from?: string } | null)?.from
    const idx = (window.history.state as { idx?: number } | null)?.idx
    // Same stack as the browser Back button when we actually navigated here in-app
    if (typeof idx === 'number' && idx > 0) {
      navigate(-1)
      return
    }
    navigate(from || listHref)
  }
  const fromList = location.state?.fromList && location.state?.from === listHref
  const resourceUid = searchParams.get('resourceUid')
  const evidenceUid = resourceUid || searchParams.get('evidenceUid')
  const requested = searchParams.get('tab') as Tab
  const setTab = (id: Tab) => {
    const next = new URLSearchParams(searchParams)
    next.set('tab', id)
    setSearchParams(next, { replace: true, state: location.state })
  }
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState(false)
  const [confirmRestart, setConfirmRestart] = useState(false)
  const [scaleOpen, setScaleOpen] = useState(false)
  const [scaleBusy, setScaleBusy] = useState(false)
  const consoleTab = searchParams.get('console')
  const consoleOpen =
    resource === 'pods' &&
    (consoleTab === 'logs' || consoleTab === 'exec' || consoleTab === 'attach' || consoleTab === 'yaml')

  const canRead = checkPermission(resource, 'read')
  const canWrite = canMutate(resource)
  const kind = KIND_MAP[resource] || kindFromResource(resource) || resource
  const supportsRestart = ['deployments', 'statefulsets', 'daemonsets'].includes(resource)
  const tab: Tab = ['summary', 'yaml', 'events', 'metrics', 'related'].includes(requested) ||
    (supportsRestart && requested === 'logs') || (resource === 'deployments' && requested === 'history') ? requested : 'summary'
  const supportsScale = ['deployments', 'statefulsets'].includes(resource)
  const podMetrics = usePodMetricsMap(namespace, resource === 'pods' && canRead)
  const podSnap =
    resource === 'pods' && name
      ? podMetrics.map.get(podMetricsKey(namespace, name))
      : undefined

  const detailQ = useQuery({
    queryKey: ['detail', clusterId, resource, namespace, name],
    enabled: canRead && Boolean(name && clusterId),
    refetchOnMount: evidenceUid ? 'always' : true,
    refetchInterval: tab === 'history' ? 5000 : (supportsRestart || resource === 'cronjobs') && tab === 'summary' ? 15000 : false,
    queryFn: () =>
      namespaced
        ? getNamespacedResource(namespace, resource, name)
        : getClusterScopedResource(resource, name),
  })

  const verified = !evidenceUid || (detailQ.isFetchedAfterMount && detailQ.isSuccess && detailQ.data?.metadata?.uid === evidenceUid)
  const eventsQ = useQuery({
    queryKey: ['object-events', clusterId, kind, namespace, name, detailQ.data?.metadata?.uid],
    enabled: verified && canRead && tab === 'events' && Boolean(name && clusterId && detailQ.data),
    queryFn: () => getObjectEvents(kind, name, namespaced ? namespace : undefined),
  })

  const obj = verified ? detailQ.data : undefined
  const investigateHref = name && clusterId && obj
    ? buildInvestigateHref({
        kind, clusterId, uid: obj.metadata?.uid,
        name,
        namespace: namespaced ? namespace : undefined,
        resource,
      })
    : ''
  const events = (eventsQ.data?.events || []).filter(e => e.objectUid ? e.objectUid === obj?.metadata?.uid : !evidenceUid)
  const work = useWorkload(obj, resource, supportsRestart && detailQ.isSuccess && tab !== 'yaml' && tab !== 'events', tab === 'history' || tab === 'summary')
  const { editing, draft, setDraft, beginEdit, cancelEdit, saveYaml, preview, closePreview, yamlText, approvalView, conflictView, canApply } =
    useYamlEditor({ clusterId, name, resource, namespace: namespaced ? namespace : undefined, live: obj, refresh: detailQ.refetch })

  const owners = useMemo((): Array<{ kind: string; name: string; apiVersion?: string }> => {
    const refs = obj?.metadata?.ownerReferences || []
    return refs.map((r: any) => ({
      kind: String(r.kind || ''),
      name: String(r.name || ''),
      apiVersion: r.apiVersion ? String(r.apiVersion) : undefined,
    }))
  }, [obj])

  const otherPods = useQuery({
    queryKey: ['related-children', clusterId, resource, namespace, name, obj?.metadata?.uid],
    enabled:
      tab === 'related' &&
      namespaced &&
      Boolean(obj) &&
      ['jobs', 'services'].includes(resource),
    queryFn: async () => {
      const pods = await listNamespacedResource(namespace, 'pods')
      const uid = obj?.metadata?.uid
      const matchLabels: Record<string, string> =
        obj?.spec?.selector?.matchLabels || obj?.spec?.selector || {}

      return pods.filter((p: any) => {
        if (resource === 'jobs') return p.metadata?.ownerReferences?.some((r: any) => r.controller && r.uid === uid)
        if (!Object.keys(matchLabels).length) return false
        const labels = p.metadata?.labels || {}
        return Object.entries(matchLabels).every(([k, v]) => labels[k] === v)
      })
    },
  })

  const relatedQ = supportsRestart ? { ...work.podQuery, data: work.pods } : otherPods
  const podPattern = work.pods.map(p => p.metadata.name.replaceAll('.', '[.]')).join('|')
  const metricSelector = useMemo(() => {
    const ns = JSON.stringify(namespace)
    if (supportsRestart) {
      if (!podPattern || podPattern.length > 5000 || work.podQuery.data?.metadata?.continue) return ''
      return `namespace=${ns},pod=~${JSON.stringify(podPattern)}`
    }
    if (resource === 'pods') return `namespace=${ns},pod=${JSON.stringify(name)}`
    if (resource === 'nodes') return `node=${JSON.stringify(name)}`
    if (namespaced && name) return `namespace=${ns},pod=~${JSON.stringify(name.replaceAll('.', '[.]') + '.*')}`
    return ''
  }, [resource, namespace, name, namespaced, podPattern, supportsRestart, work.podQuery.data?.metadata?.continue])
  const filters = `{${metricSelector},container!="",container!="POD"}`
  const promQuery = metricSelector ? `sum(rate(container_cpu_usage_seconds_total${filters}[5m]))` : ''
  const memoryQuery = `sum(container_memory_working_set_bytes${filters}) / 1024 / 1024`

  const applyYaml = async (dry: boolean) => {
    setBusy(true)
    setErr('')
    try {
      if (await saveYaml(dry)) void queryClient.invalidateQueries({ queryKey: [resource] })
    } catch (e: any) {
      setErr(e?.message || t('resourcePages.common.operationFailed'))
    } finally {
      setBusy(false)
    }
  }

  const doRestart = async () => {
    if (!obj) return
    setBusy(true)
    setErr('')
    try {
      const clone = structuredClone(obj)
      const tpl = clone.spec?.template
      if (!tpl) throw new Error(t('resourceList.noTemplate'))
      tpl.metadata = tpl.metadata || {}
      tpl.metadata.annotations = {
        ...(tpl.metadata.annotations || {}),
        'cilikube.io/restartedAt': new Date().toISOString(),
      }
      await updateNamespacedResource(namespace, resource, name, clone)
      await detailQ.refetch()
      setConfirmRestart(false)
    } catch (e: any) {
      setErr(e?.message || t('resourcePages.common.restartFailed'))
      setConfirmRestart(false)
    } finally {
      setBusy(false)
    }
  }

  const back = <Button variant="ghost" className="px-3 py-1.5 text-xs" type="button"
    autoFocus={Boolean(fromList && !consoleOpen)} onClick={goBack}
    onKeyDown={event => {
      if (event.key === 'Escape' && !event.nativeEvent.isComposing && !editing &&
        !document.querySelector('dialog[open], [aria-modal="true"]')) goBack()
    }}>
    <ArrowLeft className="h-3.5 w-3.5" />
    {t('common.back')}
  </Button>
  if (!canRead) {
    return <div>{back}<EmptyState>{t('resourceList.forbidden')}</EmptyState></div>
  }

  if (detailQ.isError) return <div>
    {back}<ResourceQueryNotice query={detailQ} hideStale />
    {editing && !accessDenied(detailQ.error) && <>
      {conflictView}
      <RetainedYaml draft={draft} cancel={cancelEdit} />
    </>}
  </div>

  if (!verified) {
    if (!detailQ.isFetchedAfterMount) return <p className="p-5">{t('common.loading')}</p>
    return <div className="space-y-3 p-5">
      {back}
      <p role="alert" className="text-sm text-warn">{t(resourceUid ? 'resourceList.replaced' : 'investigation.replaced')}</p>
      {conflictView}
      {editing && <RetainedYaml draft={draft} cancel={cancelEdit} />}
      <Link to={listHref} className="text-sm text-cyan hover:underline">{t('release.list')}</Link>
    </div>
  }

  const tabs: Array<{ id: Tab; label: string }> = [
    { id: 'summary', label: t('release.summary') },
    { id: 'events', label: t('release.events') },
    { id: 'yaml', label: 'YAML' },
    { id: 'metrics', label: t('release.metrics') },
    { id: 'related', label: t('release.related') },
  ]

  if (supportsRestart) tabs.splice(1, 0, { id: 'logs', label: t('release.logs') })
  if (resource === 'deployments') tabs.splice(1, 0, { id: 'history', label: t('release.history') })
  return (
    <div className="flex w-full min-w-0 flex-col gap-4">
      <PageHeader
        title={name}
        subtitle={namespaced ? `${namespace} · ${resource}` : resource}
        action={
          <div className="flex flex-wrap items-center gap-2">
            {back}
            <Link to={listHref} className="text-xs text-cyan hover:underline" onClick={event => {
              if (fromList && !event.ctrlKey && !event.altKey && !event.shiftKey && !event.metaKey) {
                event.preventDefault()
                goBack()
              }
            }}>
              {t('release.list')}
            </Link>
            {isAdmin && obj?.metadata?.uid && clusterId && <Link className="text-xs text-cyan hover:underline"
              to={'/audit?' + new URLSearchParams({ cluster_id: clusterId, object_uid: obj.metadata.uid })}>
              {t('delivery.audit')}
            </Link>}
            {resource === 'persistentvolumeclaims' && namespace && clusterId && obj?.metadata?.uid && <Link
              to={diagnosisLink(clusterId, namespace, name, obj.metadata.uid)}
              className="rounded-lg border border-line px-3 py-1.5 text-xs text-cyan hover:underline">
              {t('claim.title')}
            </Link>}
            {resource === 'services' && namespace && <Link
              to={`/topology/service/${namespace}/${name}`} className="rounded-lg border border-line px-3 py-1.5 text-xs text-cyan hover:underline">
              {t('diagnose.title')}
            </Link>}
            {investigateHref ? (
              <Link
                to={investigateHref}
                className="inline-flex items-center gap-1 rounded border border-cyan/35 bg-cyan/10 px-3 py-1.5 text-xs font-semibold text-cyan hover:bg-cyan/18"
                title={t('ai.investigateHint')}
              >
                <Bot className="h-3.5 w-3.5" />
                {t('ai.investigate')}
              </Link>
            ) : null}
            {resource === 'pods' ? (
              <>
                {clusterId && namespace && <Link className="rounded-lg border border-line px-3 py-1.5 text-xs text-cyan hover:underline"
                  to={historyLink(clusterId, { namespace, pod: name, podUid: obj?.metadata?.uid })}>{t('logsHistory.title')}</Link>}
                <Button
                  variant="outline"
                  className="px-3 py-1.5 text-xs"
                  type="button"
                  onClick={() => openConsole('logs')}
                >
                  {t('release.logs')}
                </Button>
                <Button
                  variant="outline"
                  className="px-3 py-1.5 text-xs"
                  type="button"
                  onClick={() => openConsole('exec')}
                >
                  {t('release.terminal')}
                </Button>
              </>
            ) : null}
            {resource === 'nodes' && obj ? <NodeOpsControls node={obj} /> : null}
            {supportsScale && canWrite ? (
              <Button
                variant="outline"
                className="px-3 py-1.5 text-xs"
                type="button"
                onClick={() => setScaleOpen(true)}
              >
                {t('release.scale')}
              </Button>
            ) : null}
            {supportsRestart && canWrite ? (
              <Button
                variant="outline"
                className="px-3 py-1.5 text-xs"
                type="button"
                onClick={() => setConfirmRestart(true)}
              >
                <RefreshCw className="h-3.5 w-3.5" />
                {t('release.restart')}
              </Button>
            ) : null}
            <ResourceDeleteButton resource={resource} name={name} namespace={namespaced ? namespace : undefined}
              metadata={obj?.metadata} disabled={busy || editing} onError={setErr} refresh={detailQ.refetch}
              onDeleted={() => navigate(listHref)} />
          </div>
        }
      />

      <GitOpsNotice object={obj} />
      {supportsRestart && obj && <WorkloadOverview obj={obj} resource={resource} />}
      {obj && pluginLinks.length ? (
        <div className="space-y-2">
          <div className="flex flex-wrap gap-2 text-xs">
            {pluginLinks.map((plugin) => (
              <button
                key={plugin.id}
                aria-expanded={pluginFrame === plugin.id}
                type="button"
                className={
                  pluginFrame === plugin.id
                    ? 'rounded border border-cyan/40 bg-cyan/15 px-2 py-1 text-cyan'
                    : 'rounded border border-line px-2 py-1 text-text-dim'
                }
                onClick={() => setPluginFrame((cur) => (cur === plugin.id ? '' : plugin.id))}
              >
                {pluginTitle(plugin, i18n.language)}
              </button>
            ))}
          </div>
          {selectedPlugin && <PluginPanel key={selectedPlugin.id} plugin={selectedPlugin}
            object={{ namespace, name, resource }} />}
        </div>
      ) : null}

      <div className="-mx-0.5 flex gap-1.5 overflow-x-auto overscroll-x-contain border-b border-line pb-2 [scrollbar-width:none] [&::-webkit-scrollbar]:hidden sm:flex-wrap sm:gap-2">
        {tabs.map((t) => (
          <button
            key={t.id}
            type="button"
            onClick={() => {
              setTab(t.id)
            }}
            className={
              tab === t.id
                ? 'shrink-0 rounded border border-cyan/40 bg-cyan/15 px-3 py-2 text-xs font-semibold text-cyan sm:py-1.5'
                : 'shrink-0 rounded border border-transparent px-3 py-2 text-xs font-semibold text-text-dim hover:border-line sm:py-1.5'
            }
          >
            {t.label}
          </button>
        ))}
      </div>

      {err ? (
        <div role="alert" className="rounded border border-danger/30 bg-danger/10 px-4 py-2 text-sm text-danger">{err}</div>
      ) : null}

      {supportsRestart && !['events','yaml'].includes(tab) && <>
        <ResourceQueryNotice query={work.history} />
        <ResourceQueryNotice query={work.podQuery} />
        {work.podQuery.data?.metadata?.continue && <p className="text-xs text-warn">{t('release.capped')}</p>}
      </>}
      {tab === 'history' && obj && work.history.isSuccess && <ReleaseHistory key={obj.metadata.uid}
        deployment={obj} revisions={work.revisions} refresh={() => { void detailQ.refetch(); void work.history.refetch() }} />}
      {supportsRestart && obj && (tab === 'summary' || tab === 'history') && <WorkloadWarnings work={work} />}
      {tab === 'logs' && <Card className="overflow-hidden">
        {work.pods.length ? <PodLogs key={obj?.metadata?.uid} namespace={namespace} pods={work.pods} /> :
          <EmptyState>{work.podQuery.isLoading || work.history.isLoading ? t('common.loading') : t('release.noPods')}</EmptyState>}
      </Card>}
      {tab === 'summary' && resource === 'cronjobs' && obj && <CronJobPanel key={obj.metadata.uid} cron={obj} refresh={() => void detailQ.refetch()} />}
      {tab === 'summary' ? (
        <Card className="p-5">
          {detailQ.isLoading ? (
            <EmptyState>{t('common.loading')}</EmptyState>
          ) : (
            <div className="grid gap-3 text-sm md:grid-cols-2">
              <div>
                <div className="hud-label">{t('release.kind')}</div>
                <div className="mt-1 font-semibold">{kind}</div>
              </div>
              <div>
                <div className="hud-label">{t('common.age')}</div>
                <div className="mt-1">
                  <AgeCell value={obj?.metadata?.creationTimestamp} />
                </div>
              </div>
              <div>
                <div className="hud-label">{t('common.created')}</div>
                <div className="mt-1">
                  <CreatedCell value={obj?.metadata?.creationTimestamp} />
                </div>
              </div>
              {!supportsRestart && (obj?.status?.phase || obj?.status?.conditions) ? (
                <div>
                  <div className="hud-label">{t('common.status')}</div>
                  <div className="mt-1">
                    {resource === 'pods' ? (
                      <Badge tone={podStatusView(obj).tone}>{podStatusView(obj).label}</Badge>
                    ) : (
                      <Badge tone="accent">
                        {obj?.status?.phase ||
                          obj?.status?.conditions?.[0]?.type ||
                          '-'}
                      </Badge>
                    )}
                    {resource === 'pods' ? <PodReasonNote pod={obj} verbose /> : null}
                  </div>
                </div>
              ) : null}
              {resource === 'pods' ? (
                <div className="md:col-span-2 rounded border border-line bg-mist px-3 py-3">
                  <div className="hud-label mb-2">{t('resourceList.liveUsage')}</div>
                  {!podMetrics.available ? (
                    <p className="text-xs text-text-dim">
                      {podMetrics.message || t('pods.metricsUnavailable')}
                    </p>
                  ) : (
                    <div className="grid gap-2 sm:grid-cols-3 md:grid-cols-6">
                      <div>
                        <div className="text-[10px] text-text-dim">CPU</div>
                        <div className="font-mono text-sm">{podSnap?.cpu || '-'}</div>
                      </div>
                      <div>
                        <div className="text-[10px] text-text-dim">%CPU/R</div>
                        <PercentCell
                          percent={podSnap?.cpuRequestPercent}
                          ratio={podSnap?.cpuRequestRatio}
                          hint={podSnap?.cpuRequest}
                        />
                      </div>
                      <div>
                        <div className="text-[10px] text-text-dim">%CPU/L</div>
                        <PercentCell
                          percent={podSnap?.cpuLimitPercent}
                          ratio={podSnap?.cpuLimitRatio}
                          hint={podSnap?.cpuLimit}
                        />
                      </div>
                      <div>
                        <div className="text-[10px] text-text-dim">MEM</div>
                        <div className="font-mono text-sm">{podSnap?.memory || '-'}</div>
                      </div>
                      <div>
                        <div className="text-[10px] text-text-dim">%MEM/R</div>
                        <PercentCell
                          percent={podSnap?.memoryRequestPercent}
                          ratio={podSnap?.memoryRequestRatio}
                          hint={podSnap?.memoryRequest}
                        />
                      </div>
                      <div>
                        <div className="text-[10px] text-text-dim">%MEM/L</div>
                        <PercentCell
                          percent={podSnap?.memoryLimitPercent}
                          ratio={podSnap?.memoryLimitRatio}
                          hint={podSnap?.memoryLimit}
                        />
                      </div>
                    </div>
                  )}
                </div>
              ) : null}
              <div className="md:col-span-2">
                <div className="hud-label">{t('release.labels')}</div>
                <div className="mt-1 flex flex-wrap gap-1">
                  {Object.entries(obj?.metadata?.labels || {}).length
                    ? Object.entries(obj.metadata.labels).map(([k, v]) => (
                        <Badge key={k} tone="neutral">
                          {k}={String(v)}
                        </Badge>
                      ))
                    : '-'}
                </div>
              </div>
              <div className="md:col-span-2">
                <div className="hud-label">{t('release.owners')}</div>
                <div className="mt-1 text-text-dim">
                  {owners.length
                    ? owners.map((o) => `${o.kind}/${o.name}`).join(', ')
                    : '—'}
                </div>
              </div>
            </div>
          )}
        </Card>
      ) : null}

      {tab === 'events' && <ResourceQueryNotice query={eventsQ} />}
      {tab === 'events' && !eventsQ.isError ? (
        <Card className="overflow-hidden">
          <HudTableScroll>
          <HudTable>
              <thead>
                <tr>
                  <th>{t('release.kind')}</th>
                  <th>{t('release.reason')}</th>
                  <th>{t('release.message')}</th>
                  <th>{t('release.last')}</th>
                </tr>
              </thead>
              <tbody>
                {events.map((e: any) => (
                  <tr key={e.id || `${e.reason}-${e.lastTime}`}>
                    <td>
                      <Badge tone={e.type === 'Warning' ? 'warn' : 'ok'}>{e.type || 'Normal'}</Badge>
                    </td>
                    <td className="font-semibold">{e.reason}</td>
                    <td className="max-w-md truncate text-text-dim">{e.message}</td>
                    <td className="text-text-dim"><CreatedCell value={e.lastTime} /></td>
                  </tr>
                ))}
                {!eventsQ.isLoading && !events.length ? (
                  <tr>
                    <td colSpan={4}>
                      <EmptyState>{t('release.noEvents')}</EmptyState>
                    </td>
                  </tr>
                ) : null}
              </tbody>
            </HudTable>
          </HudTableScroll>
        </Card>
      ) : null}

      {tab === 'yaml' ? (
        <Card className="overflow-hidden">
          <div className="flex justify-end gap-2 border-b border-line px-4 py-2">
            {canWrite ? (
              editing ? (
                <>
                  <Button
                    variant="ghost"
                    className="px-3 py-1.5 text-xs"
                    type="button"
                    onClick={() => {
                      cancelEdit()
                    }}
                  >
                    <X className="h-3.5 w-3.5" />
                    {t('common.cancel')}
                  </Button>
                  <Button
                    variant="primary"
                    className="px-3 py-1.5 text-xs"
                    type="button"
                    disabled={busy || !canApply}
                    onClick={() => void applyYaml(true)}
                  >
                    <Save className="h-3.5 w-3.5" />
                    {t('release.preview')}
                  </Button>
                </>
              ) : (
                <Button
                  variant="outline"
                  className="px-3 py-1.5 text-xs"
                  type="button"
                  disabled={!detailQ.isSuccess || busy}
                  onClick={() => { setErr(''); beginEdit() }}
                >
                  <Pencil className="h-3.5 w-3.5" />
                  {t('common.edit')}
                </Button>
              )
            ) : null}
          </div>
          {approvalView}
          {conflictView}
          {editing ? (
            <textarea
              aria-label="YAML"
              className="m-0 h-[min(60vh,55dvh)] w-full resize-none term-surface px-3 py-3 font-mono text-[12px] outline-none sm:h-[60vh] sm:px-4"
              disabled={busy}
              value={draft}
              onChange={(e) => setDraft(e.target.value)}
              spellCheck={false}
            />
          ) : (
            <pre className="m-0 h-[min(60vh,55dvh)] overflow-auto term-surface px-3 py-3 font-mono text-[12px] whitespace-pre sm:h-[60vh] sm:px-4">
              {detailQ.isLoading ? t('common.loading') : yamlText}
            </pre>
          )}
        </Card>
      ) : null}

      {tab === 'metrics' ? (
        <Card className="min-w-0 p-5">
          <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
            <h2 className="font-display text-lg font-bold tracking-[0.12em]">{t('release.metrics')} · 1h</h2>
            <Badge tone="neutral">{t('resourceList.promAxis')}</Badge>
          </div>
          {promQuery && <details className="mb-3 break-all font-mono text-xs text-text-dim">
            <summary className="cursor-pointer">PromQL</summary>
            <p>{promQuery}</p><p>{memoryQuery}</p>
          </details>}
          {promQuery ? <div className="grid min-w-0 gap-5 xl:grid-cols-2">
            <div className="min-w-0"><h3 className="text-sm font-semibold">CPU</h3><PromTimeChart title="CPU" query={promQuery} hours={1} unit="cores" /></div>
            <div className="min-w-0"><h3 className="text-sm font-semibold">{t('release.memory')}</h3><PromTimeChart title={t('release.memory')} query={memoryQuery} hours={1} unit="MiB" /></div>
          </div> : <EmptyState>{t('release.noQuery')}</EmptyState>}
        </Card>
      ) : null}

      {tab === 'related' && <ResourceQueryNotice query={otherPods} />}
      {tab === 'related' && !relatedQ.isError ? (
        <div className="grid gap-4 lg:grid-cols-2">
          <Card className="p-5">
            <h2 className="mb-3 font-display text-sm font-bold tracking-[0.12em]">{t('release.owners')}</h2>
            {owners.length ? (
              <ul className="space-y-2 text-sm">
                {owners.map((o) => (
                  <li key={`${o.kind}/${o.name}`} className="flex items-center gap-2">
                    <Badge tone="neutral">{o.kind}</Badge>
                    <span className="font-semibold text-cyan">{o.name}</span>
                  </li>
                ))}
              </ul>
            ) : (
              <EmptyState>{t('release.noOwner')}</EmptyState>
            )}
            <div className="mt-4 rounded border border-line/60 term-surface px-3 py-4 font-mono text-[11px] opacity-90">
              <div className="mb-2 text-cyan">{kind}/{name}</div>
              {owners.map((o) => (
                <div key={`edge-${o.kind}-${o.name}`}>↑ owned by {o.kind}/{o.name}</div>
              ))}
              {(relatedQ.data || []).slice(0, 12).map((p: any) => (
                <div key={`pod-${metaName(p)}`}>↓ Pod/{metaName(p)}</div>
              ))}
              {(relatedQ.data || []).length > 12 ? (
                <div>… +{(relatedQ.data || []).length - 12} more</div>
              ) : null}
            </div>
          </Card>
          <Card className="overflow-hidden">
            <div className="border-b border-line px-4 py-3 font-display text-sm tracking-[0.12em]">
              {t('release.relatedPods')} ({(relatedQ.data || []).length})
            </div>
            <HudTableScroll maxHeightClass="max-h-[50vh]">
              <HudTable>
                <thead>
                  <tr>
                    <th>{t('release.kind')}</th>
                    <th>{t('common.name')}</th>
                    <th>{t('common.status')}</th>
                  </tr>
                </thead>
                <tbody>
                  {(relatedQ.data || []).map((p: any) => {
                    const view = podStatusView(p)
                    return (
                    <tr key={`pod-row-${metaName(p)}`}>
                      <td>Pod</td>
                      <td>
                        <Link
                          className="text-cyan hover:underline"
                          to={`/pods/${namespace}/${metaName(p)}`}
                        >
                          {metaName(p)}
                        </Link>
                      </td>
                      <td>
                        <Badge tone={view.tone}>{view.label}</Badge>
                      </td>
                    </tr>
                    )
                  })}
                  {!relatedQ.isLoading && !(relatedQ.data || []).length ? (
                    <tr>
                      <td colSpan={3}>
                        <EmptyState>
                          {t('release.noPods')}
                        </EmptyState>
                      </td>
                    </tr>
                  ) : null}
                </tbody>
              </HudTable>
            </HudTableScroll>
          </Card>
        </div>
      ) : null}

      <ScaleDialog
        open={scaleOpen}
        resourceName={`${namespace}/${name}`}
        current={obj?.spec?.replicas ?? 0}
        busy={scaleBusy}
        onClose={() => setScaleOpen(false)}
        onConfirm={async (replicas) => {
          setScaleBusy(true)
          setErr('')
          try {
            await apiPatch(`/api/v1/namespaces/${namespace}/${resource}/${name}`, {
              spec: { replicas },
            })
            await detailQ.refetch()
            setScaleOpen(false)
          } catch (e: any) {
            setErr(e?.message || t('resourcePages.common.scaleFailed'))
          } finally {
            setScaleBusy(false)
          }
        }}
      />

      <ChangePreview result={canWrite ? preview : undefined} target={[clusterId, namespaced ? namespace : undefined, resource, name].filter(Boolean).join(' / ')}
        busy={busy} onClose={closePreview} onConfirm={() => void applyYaml(false)} />
      <ConfirmDialog
        open={confirmRestart}
        title={t('resourceList.restartTitle')}
        danger={false}
        confirmLabel={t('release.restart')}
        busy={busy}
        description={t('resourcePages.common.restartConfirm', { target: [resource, namespace, name].join('/') })}
        onClose={() => setConfirmRestart(false)}
        onConfirm={doRestart}
      />
      {resource === 'pods' ? (
        <PodWorkbench
          open={consoleOpen}
          evidence={evidenceUid ? {
            uid: evidenceUid, container: searchParams.get('logContainer') || '', previous: searchParams.get('previous') === '1',
          } : undefined}
          pod={obj || { metadata: { name, namespace } }}
          initialTab={(consoleTab as 'logs' | 'exec' | 'attach' | 'yaml') || 'logs'}
          onClose={() => {
            const next = new URLSearchParams(searchParams)
            next.delete('console')
            next.delete('logContainer')
            next.delete('previous')
            setSearchParams(next, { replace: true, state: location.state })
          }}
          onDeleted={() => {
            void queryClient.invalidateQueries({ queryKey: ['detail', clusterId, resource, namespace, name] })
            navigate('/pods')
          }}
        />
      ) : null}
    </div>
  )
}
