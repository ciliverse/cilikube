import { useState, type MouseEvent } from 'react'
import { Link, useNavigate } from 'react-router-dom'
import { useMutation, useQueries, useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import {
  Activity, AlertTriangle, ArrowRight, Bell, Boxes, CircleAlert, Cloud, Loader2, Plus, RefreshCw, Sparkles,
} from 'lucide-react'
import { getFleetCard, updateCluster, type FleetClusterCard } from '@/api/cluster'
import {
  buildFleetFocusHref,
  buildFleetInspectHref,
  buildFleetTourHref,
} from '@/lib/aiInvestigate'
import { useAuth } from '@/store/auth'
import { useCluster } from '@/store/cluster'
import { Button, EmptyState, HudSelect, PageHeader } from '@/components/ui'
import { cn } from '@/lib/utils'

import { createReadQueue } from '@/lib/readQueue'

const queue = createReadQueue(4)
const ENV_PRESETS = ['production', 'staging', 'development', 'demo'] as const

function statusTone(card: FleetClusterCard): 'ok' | 'warn' | 'danger' | 'neutral' {
  // Signal lamp follows the fleet probe, not the stale statusCache string.
  // (Cache may still say "Unavailable: …" / "Initialization failed" while Nodes/Pods list OK.)
  if (card.forbidden) return 'neutral'
  if (!card.reachable) return 'danger'
  if (
    (card.not_ready_nodes || 0) > 0 ||
    (card.unhealthy_pods || 0) > 0 ||
    (card.warning_events || 0) > 0
  ) {
    return 'warn'
  }
  return card.partial || card.pods_truncated || card.events_truncated ? 'neutral' : 'ok'
}

function shortServer(server?: string) {
  if (!server) return '—'
  try {
    const u = new URL(server)
    return u.host || server
  } catch {
    return server.replace(/^https?:\/\//, '')
  }
}

function sourceLabel(source?: string) {
  const s = (source || '').toLowerCase()
  if (s === 'database' || s === 'db') return 'DB'
  if (s === 'file' || s === 'kubeconfig') return 'File'
  if (s === 'incluster' || s === 'in-cluster') return 'In-cluster'
  return source || '—'
}

function Metric({
  label,
  value,
  warn,
  hint,
  onClick,
  clickTitle,
}: {
  label: string
  value: string | number
  warn?: boolean
  hint?: string
  onClick?: (e: MouseEvent) => void
  clickTitle?: string
}) {
  const valueClass = cn(
    'fleet-value',
    warn ? 'text-warn' : 'text-text',
    onClick && 'underline decoration-dotted underline-offset-2 hover:text-cyan',
  )
  return (
    <div className="fleet-metric">
      <div className="hud-label">{label}</div>
      {onClick ? (
        <button
          type="button"
          title={clickTitle}
          onClick={onClick}
          className={cn(valueClass, 'block text-left')}
        >
          {value}
        </button>
      ) : (
        <div className={valueClass}>{value}</div>
      )}
      {hint ? <div className="mt-0.5 truncate text-[0.65rem] text-warn">{hint}</div> : null}
    </div>
  )
}

function signalLabel(
  tone: ReturnType<typeof statusTone>,
  t: (key: string) => string,
): string {
  if (tone === 'ok') return t('fleet.signalOk')
  if (tone === 'warn') return t('fleet.signalWarn')
  if (tone === 'danger') return t('fleet.signalOffline')
  return t('fleet.signalUnknown')
}

export function FleetPage() {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const queryClient = useQueryClient()
  const { isAdmin, canMutate, user } = useAuth()
  const canWrite = isAdmin || canMutate('clusters')
  const { clusterId, setClusterId, switching, clusters: registry, loading, clusterError } = useCluster()
  const [needle, setNeedle] = useState('')
  const [issuesOnly, setIssuesOnly] = useState(false)
  const targets = clusterError ? [] : [...registry].sort((a, b) => a.name.localeCompare(b.name))
  const probes = useQueries({
    queries: targets.map(({ id }) => ({
      queryKey: ['fleet-summary', user?.id ?? user?.username, id],
      queryFn: ({ signal }: { signal: AbortSignal }) => queue(signal, () => getFleetCard(id, signal)),
      refetchInterval: 30_000,
      retry: false,
    })),
  })
  const fetching = loading || probes.some(q => q.isFetching)
  const refresh = () => {
    void queryClient.invalidateQueries({ queryKey: ['clusters'] })
    void queryClient.invalidateQueries({ queryKey: ['fleet-summary'] })
  }

  const envMut = useMutation({
    mutationFn: ({ id, environment }: { id: string; environment: string }) =>
      updateCluster(id, { environment }),
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: ['fleet-summary'] })
      await queryClient.invalidateQueries({ queryKey: ['clusters'] })
    },
  })

  const clusters = targets.map((target, index) => {
    const q = probes[index]
    const card: FleetClusterCard = q.data && !q.isError ? q.data :
      { id: target.id, name: target.name, reachable: false, error: q.error?.message }
    return { card, q }
  })
  const measured = clusters.filter(c => c.q.isSuccess).map(c => c.card)
  const confirmed = measured.filter(c => !c.forbidden)
  const totalFor = (field: 'unhealthy_pods' | 'warning_events') => {
    const values = measured.filter(c => c[field] != null)
    if (!values.length) return '—'
    const incomplete = values.length < clusters.length || values.some(c =>
      field === 'warning_events' ? c.events_truncated : c.pods_truncated)
    return (incomplete ? '≥ ' : '') + values.reduce((n, c) => n + (c[field] ?? 0), 0)
  }
  const rollup = {
    total: clusters.length,
    reachable: confirmed.filter(c => c.reachable).length,
    unhealthy: totalFor('unhealthy_pods'),
    warnings: totalFor('warning_events'),
  }
  const visible = clusters.filter(({ card, q }) =>
    (!issuesOnly || (!q.isPending && statusTone(card) !== 'ok')) &&
    [card.name, card.environment, card.server].some(text => (text || '').toLowerCase().includes(needle.trim().toLowerCase())))

  const openCluster = (id: string) => {
    if (id && id !== clusterId) setClusterId(id)
    navigate('/overview')
  }

  const openAiInspect = (card: FleetClusterCard, e: MouseEvent) => {
    e.stopPropagation()
    e.preventDefault()
    navigate(
      buildFleetInspectHref({
        clusterId: card.id,
        clusterName: card.name,
      }),
    )
  }

  const openAiFocus = (
    card: FleetClusterCard,
    focus: 'unhealthy' | 'warnings',
    e: MouseEvent,
  ) => {
    e.stopPropagation()
    e.preventDefault()
    navigate(
      buildFleetFocusHref({
        clusterId: card.id,
        clusterName: card.name,
        focus,
      }),
    )
  }

  const openFleetTour = () => {
    navigate(buildFleetTourHref())
  }

  return (
    <div className="fleet-page flex w-full min-w-0 flex-col gap-4">
      <PageHeader
        title={t('fleet.title')}
        subtitle={t('fleet.subtitle')}
        action={
          <div className="flex flex-wrap items-center gap-2">
            <Button
              variant="outline"
              className="h-9 w-9 p-0"
              title={t('common.refresh')}
              aria-label={t('common.refresh')}
              type="button"
              disabled={fetching}
              onClick={() => refresh()}
            >
              <RefreshCw size={15} className={fetching ? 'animate-spin' : ''} />
            </Button>
            <Button
              variant="outline"
              className="h-9 px-3 text-[13px]"
              type="button"
              disabled={!rollup.reachable || switching}
              title={t('fleet.fleetInspectHint')}
              onClick={openFleetTour}
            >
              <Sparkles size={15} className="text-cyan" />
              {t('fleet.fleetInspect')}
            </Button>
            <Link
              to="/clusters"
              className="app-primary inline-flex h-9 items-center gap-1.5 rounded-lg border border-cyan/40 bg-cyan/10 px-3.5 text-[13px] font-medium text-cyan hover:bg-cyan/20"
            >
              <Plus size={16} />
              {t('fleet.manageClusters')}
            </Link>
          </div>
        }
      />

      {envMut.error && <p role="alert" className="text-sm text-danger">{envMut.error.message}</p>}
      {loading ? (
        <div className="flex items-center gap-2 text-sm text-text-dim">
          <Loader2 className="h-4 w-4 animate-spin" />
          {t('common.loading')}
        </div>
      ) : null}

      {clusterError ? (
        <EmptyState>
          <div className="space-y-2">
            <div className="font-semibold text-text">{t('fleet.loadFailed')}</div>
            <div>{clusterError.message || t('fleet.loadFailedHint')}</div>
          </div>
        </EmptyState>
      ) : null}

      {!loading && !clusterError && clusters.length === 0 ? (
        <EmptyState>
          <div className="space-y-3">
            <div className="font-semibold text-text">{t('clusters.empty')}</div>
            <div>{t('fleet.emptyHint')}</div>
            <Link
              to="/clusters"
              className="inline-flex rounded border border-cyan/40 bg-cyan/10 px-3 py-1.5 text-xs font-semibold text-cyan"
            >
              {t('fleet.manageClusters')}
            </Link>
          </div>
        </EmptyState>
      ) : null}

      {!loading && !clusterError && clusters.length > 0 ? (
        <div className="fleet-rollup">
          {[
            { label: t('fleet.rollupClusters'), value: rollup.total, icon: Cloud, tone: 'text-cyan' },
            { label: t('fleet.rollupReachable'), value: !confirmed.length ? '—' :
              confirmed.length < rollup.total ? '≥ ' + rollup.reachable : rollup.reachable,
              icon: Activity, tone: rollup.reachable ? 'text-ok' : 'text-text-dim', total: rollup.total },
            { label: t('fleet.rollupUnhealthy'), value: rollup.unhealthy, icon: CircleAlert, tone: measured.some(c => c.unhealthy_pods) ? 'text-danger' : 'text-text-dim' },
            { label: t('fleet.rollupWarnings'), value: rollup.warnings, icon: Bell, tone: measured.some(c => c.warning_events) ? 'text-warn' : 'text-text-dim' },
          ].map(item => (
            <div key={item.label} className="fleet-stat">
              <div className={cn('fleet-icon', item.tone)}><item.icon /></div>
              <div>
                <div className="text-xs text-text-dim sm:text-[13px]">{item.label}</div>
                <div className="mt-1 text-2xl font-semibold tracking-tight tabular-nums">
                  {item.value}
                  {item.total && <span className="ml-1 text-sm font-normal text-text-dim">/ {item.total}</span>}
                </div>
              </div>
            </div>
          ))}
        </div>
      ) : null}

      {!!clusters.length && <div className="flex flex-wrap items-center gap-3">
        <input className="hud-field h-9 w-full sm:max-w-xs" type="search" aria-label={t('fleet.filter')}
          placeholder={t('fleet.filter')} value={needle} onChange={e => setNeedle(e.target.value)} />
        <label className="flex items-center gap-2 text-sm text-text-dim">
          <input className="accent-cyan" type="checkbox" checked={issuesOnly} onChange={e => setIssuesOnly(e.target.checked)} />
          {t('fleet.issuesOnly')}
        </label>
        <span role="status" className="ml-auto text-xs text-text-dim">
          {t('fleet.progress', { completed: probes.filter(q => !q.isPending).length, total: clusters.length })}
        </span>
      </div>}
      {!fetching && !!clusters.length && !visible.length && <EmptyState>{t('fleet.noMatch')}</EmptyState>}
      <div className="fleet-grid">
        {visible.map(({ card, q }) => {
          const isCurrent = card.id === clusterId || card.name === clusterId
          const tone = q.isPending || q.isError ? 'neutral' : statusTone(card)
          const nodesLabel =
            card.nodes == null
              ? '—'
              : (card.not_ready_nodes || 0) > 0
                ? `${card.nodes - (card.not_ready_nodes || 0)}/${card.nodes}`
                : String(card.nodes)
          const envBusy = envMut.isPending && envMut.variables?.id === card.id

          const environment = card.environment || ''
          const environments = [...new Set<string>([...ENV_PRESETS, environment].filter(Boolean))]

          return (
            <article
              key={card.id || card.name}
              className={cn('fleet-card', isCurrent && 'is-current', switching && 'opacity-70')}
            >
              <div className="flex items-center gap-3">
                <div className="fleet-icon text-cyan"><Boxes /></div>
                <div className="min-w-0 flex-1">
                  <div className="flex items-center gap-2">
                    <h2 className="truncate text-base font-semibold" title={card.name}>{card.name}</h2>
                    {isCurrent && <span className="fleet-current">{t('fleet.current')}</span>}
                  </div>
                  <div className="mt-0.5 truncate text-xs text-text-dim">
                    {[card.version, sourceLabel(card.source)].filter(Boolean).join(' · ')}
                  </div>
                </div>
                <span title={card.status} className={cn('fleet-status',
                  tone === 'danger' ? 'text-danger' : tone === 'warn' ? 'text-warn' : tone === 'neutral' ? 'text-text-dim' : 'text-ok')}>
                  {q.isPending ? t('fleet.probing') : card.forbidden ? t('capabilities.forbidden') : signalLabel(tone, t)}
                </span>
              </div>

              <div className="fleet-meta">
                <span>{t('fleet.apiServer')}</span>
                <span title={card.server} className="truncate font-mono text-text">{shortServer(card.server)}</span>
                <span>{t('fleet.env')}</span>
                {q.isSuccess && canWrite && card.source !== 'showcase' ? (
                  <HudSelect
                    className="fleet-environment"
                    aria-label={card.name + ' · ' + t('fleet.env')}
                    value={environment}
                    onChange={next => {
                      if (next !== environment) envMut.mutate({ id: card.id, environment: next })
                    }}
                    disabled={envMut.isPending || !card.id}
                    options={[
                      { value: '', label: t('fleet.noEnv') },
                      ...environments.map(value => ({ value, label: value })),
                    ]}
                    menuMinWidth={150}
                  />
                ) : <span className="truncate text-text">{environment || '—'}</span>}
                {envBusy && <Loader2 className="absolute right-0 bottom-2 h-3 w-3 animate-spin" />}
              </div>

              {q.isPending ? <div className="flex min-h-20 items-center justify-center gap-2 text-sm text-text-dim">
                <Loader2 size={15} className="animate-spin" />{t('fleet.probing')}
              </div> : card.reachable ? (
                <>
                  <div className="fleet-capacity">
                    <Metric
                      label={t('fleet.nodes')}
                      value={nodesLabel}
                      warn={(card.not_ready_nodes || 0) > 0}
                      hint={
                        (card.not_ready_nodes || 0) > 0
                          ? `${card.not_ready_nodes} ${t('fleet.notReady')}`
                          : undefined
                      }
                    />
                    <Metric label={t('fleet.namespaces')} value={card.namespaces ?? '—'} />
                    <Metric label={t('fleet.pods')} value={card.pods_truncated ? '≥ ' + card.pods : card.pods ?? '—'} />
                  </div>
                  <div className="fleet-issues">
                    <Metric
                      label={t('fleet.unhealthy')}
                      value={card.pods_truncated ? '≥ ' + card.unhealthy_pods : card.unhealthy_pods ?? '—'}
                      warn={(card.unhealthy_pods || 0) > 0}
                      clickTitle={t('fleet.metricDrillUnhealthy')}
                      onClick={
                        (card.unhealthy_pods || 0) > 0
                          ? (e) => openAiFocus(card, 'unhealthy', e)
                          : undefined
                      }
                    />
                    <Metric
                      label={t('fleet.warnings')}
                      value={card.events_truncated ? '≥ ' + card.warning_events : card.warning_events ?? '—'}
                      warn={(card.warning_events || 0) > 0}
                      clickTitle={t('fleet.metricDrillWarnings')}
                      onClick={
                        (card.warning_events || 0) > 0
                          ? (e) => openAiFocus(card, 'warnings', e)
                          : undefined
                      }
                    />
                  </div>
                </>
              ) : (
                <div className="flex items-start gap-2 rounded-lg border border-danger/25 bg-danger/5 px-3 py-2 text-xs text-text-dim">
                  <AlertTriangle className="mt-0.5 h-3.5 w-3.5 shrink-0 text-danger" />
                  <span className="min-w-0 break-all">{card.error || t('fleet.unreachableHint')}</span>
                </div>
              )}

              {(card.partial || card.pods_truncated || card.events_truncated) &&
                <p className="text-xs text-warn">{t('fleet.partial')}</p>}
              <div className="flex items-center justify-between gap-2 text-xs text-text-dim">
                <span>{card.collected_at && t('fleet.collected', { time: new Date(card.collected_at).toLocaleTimeString() })}</span>
                <button type="button" className="fleet-refresh flex cursor-pointer items-center gap-1 hover:text-cyan"
                  aria-label={t('common.refresh') + ' · ' + card.name} disabled={q.isFetching} onClick={() => void q.refetch()}>
                  <RefreshCw size={12} className={q.isFetching ? 'animate-spin' : ''} />
                  {t(q.isError || card.error ? 'resourceList.retry' : 'common.refresh')}
                </button>
              </div>
              <div className="fleet-actions">
                <button
                  type="button"
                  disabled={switching || !card.reachable}
                  onClick={e => openAiInspect(card, e)}
                >
                  <Sparkles size={15} />
                  {t('fleet.aiInspect')}
                </button>
                <button
                  type="button"
                  className="fleet-open"
                  disabled={switching}
                  aria-label={t('fleet.openOverview') + ' · ' + card.name}
                  onClick={() => openCluster(card.id)}
                >
                  {t('fleet.openOverview')}
                  <ArrowRight size={15} />
                </button>
              </div>
            </article>
          )
        })}
      </div>
    </div>
  )
}
