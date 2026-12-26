import { useMemo, useState, type ReactNode } from 'react'
import { Link } from 'react-router-dom'
import { useQuery } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { motion } from 'framer-motion'
import { Activity, Boxes, Container, Server, Siren, RefreshCw, SlidersHorizontal } from 'lucide-react'
import { getCapabilities, getNodeMetrics, getSummary, listEvents } from '@/api/cluster'
import { useCluster } from '@/store/cluster'
import { useAuth } from '@/store/auth'
import { Badge, Button, Card, EmptyState, PageHeader, StatCard } from '@/components/ui'
import { HudTable, HudTableScroll } from '@/components/HudTableScroll'
import { formatPercent } from '@/lib/utils'
import { shouldSkipEnterAnim } from '@/lib/motionPrefs'
import { parseNodeMetricsSummary } from '@/lib/nodeMetricsSummary'

import { loadLayout, type Layout, type Widget } from '@/lib/dashboard'
import { DashboardEditor } from '@/components/DashboardEditor'
import { ClusterChecks } from '@/components/ClusterChecks'
import { isAxiosError } from 'axios'

const skipEnter = shouldSkipEnterAnim()
const container = {
  hidden: skipEnter ? { opacity: 1 } : { opacity: 0 },
  show: {
    opacity: 1,
    transition: skipEnter ? { duration: 0 } : { staggerChildren: 0.06 },
  },
}
const item = {
  hidden: skipEnter ? { opacity: 1, y: 0 } : { opacity: 0, y: 10 },
  show: { opacity: 1, y: 0 },
}

type ResourceTile = {
  key: string
  label: string
  field: string
  to: string
  resource?: string
}

const RESOURCE_TILES: ResourceTile[] = [
  { key: 'nodes', label: 'Nodes', field: 'nodes', to: '/nodes', resource: 'nodes' },
  { key: 'namespaces', label: 'Namespaces', field: 'namespaces', to: '/namespaces', resource: 'namespaces' },
  { key: 'pods', label: 'Pods', field: 'pods', to: '/pods', resource: 'pods' },
  { key: 'deployments', label: 'Deployments', field: 'deployments', to: '/deployments', resource: 'deployments' },
  { key: 'statefulSets', label: 'StatefulSets', field: 'statefulSets', to: '/statefulsets', resource: 'statefulsets' },
  { key: 'daemonSets', label: 'DaemonSets', field: 'daemonSets', to: '/daemonsets', resource: 'daemonsets' },
  { key: 'services', label: 'Services', field: 'services', to: '/services', resource: 'services' },
  { key: 'ingresses', label: 'Ingresses', field: 'ingresses', to: '/ingresses', resource: 'ingresses' },
  { key: 'pvs', label: 'PVs', field: 'persistentVolumes', to: '/persistentvolumes', resource: 'persistentvolumes' },
  { key: 'pvcs', label: 'PVCs', field: 'pvcs', to: '/persistentvolumeclaims', resource: 'persistentvolumeclaims' },
  { key: 'configMaps', label: 'ConfigMaps', field: 'configMaps', to: '/configmaps', resource: 'configmaps' },
  { key: 'secrets', label: 'Secrets', field: 'secrets', to: '/secrets', resource: 'secrets' },
]

function UsageBar({ label, percent, detail }: { label: string; percent: number; detail: string }) {
  const pct = Math.max(0, Math.min(100, percent))
  const tone = pct >= 80 ? 'bg-danger' : pct >= 50 ? 'bg-orange' : 'bg-cyan'
  return (
    <div className="space-y-1.5">
      <div className="flex items-center justify-between gap-2 text-xs">
        <span className="text-text-dim">{label}</span>
        <span className="font-mono text-text">
          {formatPercent(pct)} · {detail}
        </span>
      </div>
      <div className="h-1.5 overflow-hidden rounded-full bg-mist">
        <div className={`h-full rounded-full ${tone}`} style={{ width: `${pct}%` }} />
      </div>
    </div>
  )
}

export function OverviewPage() {
  const { user } = useAuth()
  const account = String(user?.id ?? user?.username)
  return <Dashboard key={account} account={account} />
}

function Dashboard({ account }: { account: string }) {
  const { t } = useTranslation()
  const { clusterId, activeCluster } = useCluster()
  const { checkPermission } = useAuth()
  const storageKey = 'cilikube_dashboard_v1:' + account
  const [layout, setLayout] = useState(() => loadLayout(storageKey))
  const [editing, setEditing] = useState(false)
  const [storageError, setStorageError] = useState(false)
  const save = (value: Layout) => {
    setLayout(value)
    setEditing(false)
    try {
      localStorage.setItem(storageKey, JSON.stringify(value))
      setStorageError(false)
    } catch {
      setStorageError(true)
    }
  }
  const enabled = (...ids: Widget[]) => !!clusterId && ids.some(id => !layout.hidden.includes(id))
  const options = { retry: false, refetchInterval: layout.interval ? layout.interval * 1000 : false as const }
  const summaryQ = useQuery({
    ...options,
    queryKey: ['summary', clusterId, account],
    queryFn: ({ signal }) => getSummary(clusterId, signal),
    enabled: enabled('highlights', 'clusterResources'),
  })
  const eventsQ = useQuery({
    ...options,
    queryKey: ['events-recent', clusterId, account],
    queryFn: ({ signal }) => listEvents({ limit: 50, clusterId }, signal),
    enabled: enabled('highlights', 'recentEvents'),
  })
  const metricsQ = useQuery({
    ...options,
    queryKey: ['node-metrics', clusterId, account],
    queryFn: ({ signal }) => getNodeMetrics(clusterId, signal),
    enabled: enabled('highlights', 'nodeSnapshot', 'nodeUsage'),
  })
  const checksQ = useQuery({
    queryKey: ['capabilities', clusterId, account],
    queryFn: ({ signal }) => getCapabilities(clusterId, signal),
    enabled: enabled('capabilities'),
    retry: false, staleTime: 60_000, gcTime: 300_000,
  })
  const active = [summaryQ, eventsQ, metricsQ, checksQ].filter(q => q.isEnabled)
  const fetching = active.some(q => q.isFetching)
  const error = active.find(q => q.isError)?.error
  const metrics = useMemo(() => metricsQ.isError ? [] : metricsQ.data?.nodes || [], [metricsQ.data, metricsQ.isError])
  const events = eventsQ.isError ? [] : eventsQ.data?.events || []
  const warningEvents = events.filter(e => e.type === 'Warning')
  const summary = summaryQ.isError ? undefined : summaryQ.data
  const tiles = RESOURCE_TILES.filter(tile => !tile.resource || checkPermission(tile.resource, 'read'))
  const rollup = useMemo(() => parseNodeMetricsSummary(metrics), [metrics])

  const cards = [
    {
      label: t('overview.nodes'),
      value: summary?.nodes ?? (rollup.totalNodes || '—'),
      icon: <Server className="h-5 w-5" />,
    },
    {
      label: t('overview.namespaces'),
      value: summary?.namespaces ?? '-',
      icon: <Boxes className="h-5 w-5" />,
    },
    {
      label: t('overview.pods'),
      value: summary?.pods ?? '-',
      icon: <Container className="h-5 w-5" />,
    },
    {
      label: t('overview.avgCpu'),
      value: rollup.totalNodes ? formatPercent(rollup.avgCpuUsagePercent) : '-',
      icon: <Activity className="h-5 w-5" />,
    },
    {
      label: t('overview.recentWarnings'),
      value: eventsQ.isSuccess ? warningEvents.length : '—',
      icon: <Siren className="h-5 w-5" />,
    },
  ]

  const sections: Record<Widget, ReactNode> = {
    highlights: (
      <motion.div
        variants={container}
        initial="hidden"
        animate="show"
        className="grid w-full grid-cols-2 gap-2 @md:grid-cols-3 sm:gap-3 @3xl:grid-cols-5"
      >
        {cards.map((card) => (
          <motion.div key={card.label} variants={item}>
            <StatCard label={card.label} value={card.value} icon={card.icon} />
          </motion.div>
        ))}
      </motion.div>
    ),
    clusterResources: (
      <Card className="h-full min-w-0 p-3 sm:p-5">
        <div className="mb-3 flex flex-wrap items-center justify-between gap-2 sm:mb-4">
          <div className="min-w-0">
            <h2 className="text-base font-semibold">
              {t('overview.clusterResources')}
            </h2>
            <p className="mt-1 hidden text-xs text-text-dim sm:block">
              {t('overview.resourceHint')}
            </p>
          </div>
          <Badge tone="neutral">
            {summaryQ.isLoading ? t('common.loading') : t('overview.types', { count: tiles.length })}
          </Badge>
        </div>
        <div className="grid grid-cols-2 gap-1.5 @md:grid-cols-3 sm:gap-2 @2xl:grid-cols-4 @4xl:grid-cols-6">
          {tiles.map((tile) => {
            const count = summary?.[tile.field]
            const value = count == null ? '—' : count
            const inner = (
              <>
                <div className="hud-label text-[10px] sm:text-[11px]">{tile.label}</div>
                <div className="mt-0.5 font-display text-xl font-semibold tracking-[-0.01em] text-text sm:mt-1 sm:text-2xl">
                  {value}
                </div>
              </>
            )
            return (
              <Link
                key={tile.key}
                to={tile.to}
                className="rounded border border-line bg-mist px-2.5 py-2.5 transition hover:border-cyan/40 hover:bg-cyan/10 active:scale-[0.98] sm:px-3 sm:py-3"
              >
                {inner}
              </Link>
            )
          })}
        </div>
        {!summaryQ.isLoading && !summary ? (
          <div className="mt-3">
            <EmptyState>{t('overview.unavailable')}</EmptyState>
          </div>
        ) : null}
      </Card>
    ),
    nodeSnapshot: (
      <Card className="h-full min-w-0 p-3 sm:p-5">
        <div className="mb-3 flex flex-wrap items-center justify-between gap-2 sm:mb-4">
          <div className="min-w-0">
            <h2 className="text-base font-semibold">
              {t('overview.nodeSnapshot')}
            </h2>
            <p className="mt-1 hidden text-xs text-text-dim sm:block">
              {t('overview.snapshotHint')}
            </p>
          </div>
          <Badge tone="neutral">
            {metricsQ.isSuccess && rollup.totalNodes ? rollup.totalNodes : '—'} {t('overview.nodes').toLowerCase()}
          </Badge>
        </div>
        {rollup.totalNodes ? (
          <div className="grid grid-cols-2 gap-2 sm:gap-4 @3xl:grid-cols-4">
            <div className="rounded border border-line bg-mist px-2.5 py-2.5 sm:px-3 sm:py-3">
              <div className="hud-label">{t('overview.avgCpu')}</div>
              <div className="mt-1 font-display text-lg font-semibold text-text sm:text-xl">
                {formatPercent(rollup.avgCpuUsagePercent)}
              </div>
            </div>
            <div className="rounded border border-line bg-mist px-2.5 py-2.5 sm:px-3 sm:py-3">
              <div className="hud-label">{t('overview.memory')}</div>
              <div className="mt-1 font-display text-lg font-semibold text-text sm:text-xl">
                {formatPercent(rollup.avgMemoryUsagePercent)}
              </div>
            </div>
            <div className="rounded border border-line bg-mist px-2.5 py-2.5 sm:px-3 sm:py-3">
              <div className="hud-label">{t('overview.capacity')}</div>
              <div className="mt-1 font-mono text-xs text-text sm:text-sm">
                {rollup.totalCpuCores} cores · {rollup.totalMemoryGB} Gi
              </div>
            </div>
            <div className="col-span-2 space-y-3 rounded border border-line bg-mist px-2.5 py-2.5 sm:px-3 sm:py-3 @3xl:col-span-1">
              <UsageBar
                label="CPU requests"
                percent={rollup.totalCpuRequestsPercent}
                detail={`${rollup.totalCpuRequests} cores`}
              />
              <UsageBar
                label="Mem requests"
                percent={rollup.totalMemoryRequestsPercent}
                detail={`${rollup.totalMemoryRequests} Gi`}
              />
            </div>
          </div>
        ) : (
          <EmptyState>
            {metricsQ.isLoading ? t('common.loading') : t('overview.metricsEmpty')}
          </EmptyState>
        )}
      </Card>
    ),
    capabilities: <ClusterChecks query={checksQ} />,
    nodeUsage: (
        <Card className="h-full min-w-0 overflow-hidden">
          <div className="border-b border-line px-3 py-3 sm:px-5 sm:py-4">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <h2 className="text-base font-semibold">
                {t('overview.nodeUsage')}
              </h2>
              <Badge tone="neutral">{t('overview.snapshot')}</Badge>
            </div>
            <p className="mt-1 hidden text-sm text-text-dim sm:block">
              {t('overview.nodeHint')}
            </p>
          </div>
          <HudTableScroll pinFirst wide>
          <HudTable pinFirst wide>
              <thead>
                <tr>
                  <th>Node</th>
                  <th>CPU</th>
                  <th>Memory</th>
                  <th>CPU req</th>
                  <th>Mem req</th>
                </tr>
              </thead>
              <tbody>
                {metrics.map((n: any) => (
                  <tr key={n.nodeName}>
                    <td>
                      <Link
                        className="font-semibold text-cyan hover:underline"
                        to={`/nodes/${encodeURIComponent(n.nodeName)}`}
                      >
                        {n.nodeName}
                      </Link>
                    </td>
                    <td>{n.cpuPercent || '-'}</td>
                    <td>{n.memoryPercent || '-'}</td>
                    <td>{n.cpuRequestsPercent || '-'}</td>
                    <td>{n.memoryRequestsPercent || '-'}</td>
                  </tr>
                ))}
                {!metricsQ.isLoading && !metrics.length ? (
                  <tr>
                    <td colSpan={5}>
                      <EmptyState>{t('overview.metricsEmpty')}</EmptyState>
                    </td>
                  </tr>
                ) : null}
                {metricsQ.isLoading && !metrics.length ? (
                  <tr>
                    <td colSpan={5}>
                      <EmptyState>{t('common.loading')}</EmptyState>
                    </td>
                  </tr>
                ) : null}
              </tbody>
            </HudTable>
          </HudTableScroll>
        </Card>
    ),
    recentEvents: (
        <Card className="h-full min-w-0 p-3 sm:p-5">
          <div className="mb-3 flex items-center justify-between gap-2 sm:mb-4">
            <h2 className="text-base font-semibold">
              {t('overview.recentEvents')}
            </h2>
            <div className="flex items-center gap-2">
              <Link to="/alerts" className="text-xs text-cyan hover:underline">{t('alerts.title')}</Link>
              {eventsQ.isSuccess && <Badge tone={warningEvents.length ? 'warn' : 'neutral'}>{warningEvents.length} Warning</Badge>}
              <Link to="/events" className="text-xs font-semibold text-cyan hover:underline">
                {t('overview.all')}
              </Link>
            </div>
          </div>
          <div className="space-y-3">
            {events.slice(0, 8).map((event: any) => (
              <div
                key={event.id || `${event.name}-${event.lastTime}`}
                className="rounded border border-line bg-mist px-3 py-2.5"
              >
                <div className="flex items-center justify-between gap-2">
                  <div className="truncate text-sm font-semibold">{event.reason || event.name}</div>
                  <Badge tone={event.type === 'Warning' ? 'warn' : 'ok'}>
                    {event.type || 'Normal'}
                  </Badge>
                </div>
                <div className="mt-1 line-clamp-2 text-xs text-text-dim">
                  {event.message || '-'}
                </div>
              </div>
            ))}
            {!eventsQ.isLoading && !events.length ? (
              <div className="text-sm text-text-dim">{t(eventsQ.isError ? 'overview.unavailable' : 'overview.noEvents')}</div>
            ) : null}
          </div>
        </Card>
    ),
  }
  return (
    <div className="flex w-full min-w-0 flex-col gap-3 pb-14">
      <PageHeader title={t('overview.title')} subtitle={activeCluster?.name || clusterId || t('topology.pickCluster')}
        action={<div className="flex flex-wrap items-center gap-2">
          <Link to="/inspection" className="mr-2 text-sm text-cyan hover:underline">{t('inspect.title')}</Link>
          <Link to="/efficiency" className="mr-2 text-sm text-cyan hover:underline">{t('efficiency.title')}</Link>
          <Link to="/fleet" className="mr-2 text-sm text-cyan hover:underline">{t('overview.viewFleet')}</Link>
          <Button variant="outline" className="size-9 p-0" aria-label={t('common.refresh')} disabled={!clusterId || fetching}
            onClick={() => active.forEach(q => void q.refetch())}>
            <RefreshCw size={15} className={fetching ? 'animate-spin' : ''} />
          </Button>
          <Button variant="outline" className="h-9 px-3" onClick={() => setEditing(true)}>
            <SlidersHorizontal size={15} />{t('overview.customize')}
          </Button>
        </div>} />
      {editing && <DashboardEditor layout={layout} onClose={() => setEditing(false)} onSave={save} />}
      {storageError && <p role="alert" className="text-sm text-warn">{t('overview.storageError')}</p>}
      {error && <p role="alert" className="text-sm text-warn">
        {t(isAxiosError(error) && error.response?.status === 403 ? 'overview.forbidden' : 'overview.partial')}
      </p>}
      {clusterId && <div className="grid grid-cols-1 gap-3 lg:grid-cols-2">
        {layout.order.filter(id => !layout.hidden.includes(id)).map(id => (
          <section key={id} aria-label={t('overview.' + id)} data-widget={id}
            className={'@container min-w-0 ' + (layout.half.includes(id) ? '' : 'lg:col-span-2')}>
            {sections[id]}
          </section>
        ))}
      </div>}
    </div>
  )
}
