import { useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { Link, useSearchParams } from 'react-router-dom'
import { ArrowUpRight, Bell, CheckCheck, RefreshCw } from 'lucide-react'
import { Badge, Button, Card, EmptyState, HudSelect, PageHeader } from '@/components/ui'
import { ResourceQueryNotice } from '@/components/ResourceQueryNotice'
import { useAuth } from '@/store/auth'
import { useCluster } from '@/store/cluster'
import { useNamespace } from '@/store/namespace'
import { apiGet } from '@/lib/api'
import { historyLink } from '@/lib/logHistory'
import { listEvents } from '@/api/cluster'
import { kinds, searchKinds } from '@/lib/globalSearch'
import { AlertLifecycle, type StoredAlert } from '@/components/AlertLifecycle'

type Source = 'platform' | 'events' | 'alertmanager'
type Row = {
  id: string; title: string; message: string; time: string; level: string
  alert?: StoredAlert; object?: string; href?: string; delivery?: string; count?: number
  history?: string; incident?: string; started?: string
}
type WarningEvent = {
  id: string; reason: string; message: string; objectKind: string; namespace: string
  object: string; objectUid?: string; lastTime: string; createdAt: string; count: number
}

function eventRow(e: WarningEvent, clusterId: string): Row {
  const kind = kinds.find(k => searchKinds[k] === e.objectKind)
  const path = kind === 'nodes' ? '' : '/' + encodeURIComponent(e.namespace)
  const time = e.lastTime && !e.lastTime.startsWith('0001') ? e.lastTime : e.createdAt
  return {
    id: [e.id, e.count, time].join(':'), level: 'warning', title: e.reason, message: e.message, time, count: e.count,
    object: [e.namespace, e.objectKind, e.object].filter(Boolean).join(' / '),
    incident: e.id, started: time,
    history: e.namespace && time ? historyLink(clusterId, {
      namespace: e.namespace, pod: e.objectKind === 'Pod' ? e.object : undefined,
      podUid: e.objectKind === 'Pod' ? e.objectUid : undefined,
    }, time, e.id) : '',
    href: kind && e.object && (kind === 'nodes' || e.namespace)
      ? '/' + kind + path + '/' + encodeURIComponent(e.object) + '?' +
        new URLSearchParams({ targetCluster: clusterId, ...(e.objectUid && { evidenceUid: e.objectUid }) })
      : undefined,
  }
}

function readIds(key: string): string[] {
  try {
    const ids = JSON.parse(localStorage.getItem(key) || '[]')
    return Array.isArray(ids) ? ids.filter(id => typeof id === 'string').slice(-500) : []
  } catch { return [] }
}

export function AlertsPage() {
  const { user } = useAuth()
  const { clusterId } = useCluster()
  const [params] = useSearchParams()
  const requested = params.get('source')
  const source = requested === 'platform' || requested === 'alertmanager' ? requested : 'events'
  const storageKey = JSON.stringify(['cilikube_alert_reads', user?.id ?? user?.username, source, source === 'platform' ? '' : clusterId])
  return <Inbox key={storageKey} storageKey={storageKey} source={source} />
}

function Inbox({ storageKey, source }: { storageKey: string; source: Source }) {
  const platform = source === 'platform'
  const stored = source !== 'events'
  const [state, setState] = useState('')
  const { t, i18n } = useTranslation()
  const { clusterId, activeCluster } = useCluster()
  const [params] = useSearchParams()
  const pinned = params.get('targetCluster') === clusterId && !platform ? params.get('incident') : ''
  const { namespace } = useNamespace()
  const [needle, setNeedle] = useState('')
  const [severity, setSeverity] = useState('')
  const [onlyUnread, setOnlyUnread] = useState(false)
  const [seen, setSeen] = useState(() => new Set(readIds(storageKey)))
  const [storageError, setStorageError] = useState(false)
  const query = useQuery({
    queryKey: ['alert-inbox', storageKey, stored ? severity : namespace, state],
    queryFn: async ({ signal }): Promise<{ rows: Row[]; more: boolean; persistent?: boolean; receiver?: boolean }> => {
      if (stored) {
        const res = await apiGet<{ alerts: StoredAlert[]; persistent?: boolean; receiver?: boolean }>('/api/v1/monitoring/alerts',
          { source, severity, state, clusterId: platform ? '' : clusterId, limit: 200 }, signal)
        return {
          persistent: res.persistent, receiver: res.receiver,
          rows: res.alerts.map(a => ({
            id: platform ? a.id : JSON.stringify([a.id, a.timestamp]), level: a.level, title: a.title,
            message: a.description, time: a.timestamp, delivery: a.email_status, alert: res.persistent ? a : undefined,
            incident: a.id, started: a.startsAt || a.timestamp,
            history: !platform && a.clusterId === clusterId && a.namespace ? historyLink(clusterId,
              { namespace: a.namespace, pod: a.pod, podUid: a.podUid, container: a.container }, a.startsAt || a.timestamp, a.id) : '',
          })),
          more: res.alerts.length === 200,
        }
      }
      const res = await listEvents({ clusterId, namespace, type: 'Warning', limit: 200 }, signal)
      return { rows: res.events.map(e => eventRow(e, clusterId)), more: res.total > res.events.length }
    },
    enabled: platform || !!clusterId,
    refetchInterval: 30_000,
    retry: false,
  })
  const rows = query.isSuccess ? query.data.rows : []
  const visible = rows.filter(row => (!pinned || (pinned === row.incident && !!row.started &&
    Date.parse(row.started) === Date.parse(params.get('at') || ''))) && (!onlyUnread || !seen.has(row.id)) &&
    [row.title, row.message, row.object].some(v => v?.toLowerCase().includes(needle.trim().toLowerCase())))
  const mark = (items: Row[], read: boolean) => {
    const next = new Set(seen)
    for (const item of items) {
      next.delete(item.id)
      if (read) next.add(item.id)
    }
    const ids = [...next].slice(-500)
    setSeen(new Set(ids))
    try { localStorage.setItem(storageKey, JSON.stringify(ids)) } catch { setStorageError(true) }
  }
  return (
    <div className="flex w-full min-w-0 flex-col gap-3 pb-16">
      <PageHeader title={t('alerts.title')} subtitle={t('alerts.subtitle')}
        action={<Button variant="outline" className="h-9" disabled={!query.isEnabled || query.isFetching} onClick={() => void query.refetch()}>
          <RefreshCw size={14} className={query.isFetching ? 'animate-spin' : ''} />{t('common.refresh')}
        </Button>} />
      <nav className="flex gap-1 overflow-x-auto border-b border-line" aria-label={t('alerts.title')}>
        {['events', 'platform', 'alertmanager'].map(tab => {
          const selected = tab === source
          return <Link key={tab} aria-current={selected ? 'page' : undefined} to={'/alerts?source=' + tab}
            className={'shrink-0 border-b-2 px-1.5 py-2.5 text-xs font-medium sm:px-3 sm:text-sm ' + (selected ? 'border-cyan text-cyan' : 'border-transparent text-text-dim')}>
            {tab === 'events' ? <><span className="sm:hidden">{t('alerts.eventsShort')}</span>
              <span className="hidden sm:inline">{t('alerts.events')}</span></> : t('alerts.' + tab)}
          </Link>
        })}
      </nav>
      <div className="flex flex-wrap items-center gap-2 text-xs text-text-dim">
        <Badge tone="accent">{platform ? t('alerts.global') : activeCluster?.name || clusterId || '—'}</Badge>
        {t('alerts.' + source + 'Hint')}
        {platform && query.data?.persistent === false && <span className="text-warn">{t('alerts.temporary')}</span>}
        {source === 'alertmanager' && query.isSuccess && query.data.receiver === false && <span className="text-warn">{t('alerts.notConfigured')}</span>}
        {query.isSuccess && query.data.more && <span className="text-warn">{t('alerts.capped')}</span>}
      </div>
      <div className="flex flex-wrap items-center gap-3">
        <input className="hud-field h-9 w-full sm:max-w-xs" aria-label={t('alerts.search')} placeholder={t('alerts.search')}
          type="search" value={needle} onChange={e => setNeedle(e.target.value)} />
        {stored && <HudSelect className="w-36" aria-label={t('alerts.severity')} value={severity} onChange={setSeverity}
          options={['', 'critical', 'error', 'warning', 'info'].map(value => ({ value, label: t('alerts.' + (value || 'all')) }))} />}
        {stored && query.data?.persistent !== false && <HudSelect className="w-36" aria-label={t('alerts.state')} value={state} onChange={setState}
          options={['', 'active', 'silenced', 'resolved'].map(value => ({ value, label: t('alerts.' + (value || 'allStates')) }))} />}
        <label className="flex cursor-pointer items-center gap-2 text-sm text-text-dim">
          <input className="accent-cyan" type="checkbox" checked={onlyUnread} onChange={e => setOnlyUnread(e.target.checked)} />
          {t('alerts.unread')}
        </label>
        <Button variant="outline" className="ml-auto h-9 px-3 text-xs" onClick={() => mark(visible, true)}
          disabled={!visible.some(row => !seen.has(row.id))}><CheckCheck size={15} />{t('alerts.markAll')}</Button>
      </div>
      {pinned && <div className="flex flex-wrap items-center gap-3 text-sm">
        <span>{t('incident.pinned')}</span>
        <Link to={'/alerts?' + new URLSearchParams({ source, targetCluster: clusterId })} className="text-cyan hover:underline">{t('incident.all')}</Link>
      </div>}
      {storageError && <p role="alert" className="text-sm text-warn">{t('overview.storageError')}</p>}
      <ResourceQueryNotice query={{ ...query, dataUpdatedAt: 0 }} />
      {!query.isEnabled && <EmptyState>{t('topology.pickCluster')}</EmptyState>}
      {query.isLoading && <EmptyState>{t('common.loading')}</EmptyState>}
      {query.isSuccess && !visible.length && <EmptyState>{t(pinned ? 'incident.notFound' : 'alerts.empty')}</EmptyState>}
      {!!visible.length && <Card className="divide-y divide-line">
        {visible.map(row => {
          const read = seen.has(row.id)
          return <article key={row.id} className="flex min-w-0 gap-3 p-4">
            <Bell size={16} className={'mt-1 hidden shrink-0 sm:block ' + (read ? 'text-text-dim' : 'text-cyan')} />
            <div className="min-w-0 flex-1 space-y-2">
              <div className="flex flex-wrap items-center gap-2">
                <Badge tone={row.level === 'warning' ? 'warn' : row.level === 'info' ? 'neutral' : 'danger'}>{t('alerts.' + row.level)}</Badge>
                <h2 className={'break-all text-sm ' + (read ? 'text-text-dim' : 'font-semibold')}>{row.title}</h2>
                {row.count && row.count > 1 ? <Badge>× {row.count}</Badge> : null}
                <time className="ml-auto text-xs text-text-dim">{row.time && new Date(row.time).toLocaleString(i18n.language)}</time>
              </div>
              <p className="break-words text-sm text-text-dim">{row.message}</p>
              {row.alert && <AlertLifecycle alert={row.alert} />}
              <div className="flex flex-wrap items-center gap-2 text-xs">
                {row.href ? <Link className="inline-flex min-w-0 items-center gap-1 break-all text-cyan hover:underline"
                  to={row.href} target="_blank" rel="noopener noreferrer">{row.object}<ArrowUpRight size={13} /></Link>
                  : <span className="break-all text-text-dim">{row.object}</span>}
                {row.delivery && <span className="text-text-dim">{t('alerts.mail')} · {t('alerts.' + row.delivery)}</span>}
                {row.history && <Link to={row.history} className="inline-flex items-center gap-1 text-cyan hover:underline">
                  {t('logsHistory.title')}<ArrowUpRight size={13}/>
                </Link>}
                <button className="ml-auto cursor-pointer text-cyan hover:underline" onClick={() => mark([row], !read)}>
                  {t(read ? 'alerts.markUnread' : 'alerts.markRead')}
                </button>
              </div>
            </div>
          </article>
        })}
      </Card>}
    </div>
  )
}
