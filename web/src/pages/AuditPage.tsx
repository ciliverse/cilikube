import { useState } from 'react'
import { Link, useSearchParams } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { useQuery } from '@tanstack/react-query'
import { ChartNoAxesColumn, ChevronDown, Download, RefreshCw, Search, SlidersHorizontal } from 'lucide-react'
import { apiGet } from '@/lib/api'
import {
  auditDownload, auditParams, auditWindow, localMinute, readAuditFilters, validAuditFilters,
  type AuditFilters, type AuditList, type AuditRange, type AuditReport,
} from '@/lib/audit'
import { useAuth } from '@/store/auth'
import { useCluster } from '@/store/cluster'
import { AuditMaintenancePanel } from '@/components/AuditMaintenancePanel'
import { AuditEvents } from '@/components/AuditEvents'
import { AuditGeoMap, type GeoStats } from '@/components/AuditGeoMap'
import { Badge, Button, Card, EmptyState, HudSelect, PageHeader, StatCard } from '@/components/ui'

const presets = [1, 24, 168, 720]
const small = 'h-9 px-3 py-1.5 text-xs'

function readRange(search: URLSearchParams): AuditRange {
  const now = new Date()
  const hours = Number(search.get('hours'))
  return {
    hours: search.has('start') || search.has('end') ? 0 : presets.includes(hours) ? hours : 24,
    start: search.get('start') ?? localMinute(new Date(now.getTime() - 86_400_000)),
    end: search.get('end') ?? localMinute(now),
  }
}

function AuditStats({ account, filters, interval, onDenials }: {
  onDenials?: () => void
  account: string; filters: AuditFilters; interval: NonNullable<ReturnType<typeof auditWindow>>
}) {
  const { t } = useTranslation()
  const selected = auditParams(filters)
  const global = !Object.keys(selected).length
  const params = { ...selected, ...interval, summary_only: true }
  const report = useQuery({
    gcTime: 0,
    queryKey: ['audit-report', account, params],
    queryFn: ({ signal }) => apiGet<AuditReport>('/api/v1/audit/report', params, signal),
  })
  const metrics = useQuery({
    gcTime: 0,
    queryKey: ['audit-metrics', account, interval],
    enabled: global,
    queryFn: ({ signal }) => apiGet<{ events_per_hour: number; security_violations: number }>('/api/v1/audit/metrics', interval, signal),
  })
  const geo = useQuery({
    gcTime: 0,
    queryKey: ['audit-geo', account, interval],
    enabled: global,
    queryFn: ({ signal }) => apiGet<GeoStats>('/api/v1/audit/geo', interval, signal),
  })
  if (report.isError) return <p role="alert" className="text-sm text-danger">{t('audit.loadFailed')}</p>
  const summary = report.data
  const actions = Object.entries(summary?.action_summary || {}).sort((a, b) => b[1] - a[1]).slice(0, 5)
  return <div className="space-y-3">
    {summary?.truncated && <p className="text-xs text-warn">{t('audit.partial', { count: summary.total_events, total: summary.matched_events })}</p>}
    <div className="grid grid-cols-2 gap-3 xl:grid-cols-4">
      <StatCard label={t('audit.totalEvents')} value={summary?.matched_events ?? summary?.total_events ?? '—'} />
      <StatCard label={t('audit.loginAttempts')} value={summary?.login_attempts ?? '—'} />
      <StatCard label={t('audit.failedLogins')} value={summary?.failed_logins ?? '—'} />
      {summary?.permission_denials && onDenials && !filters.denials_only
        ? <button type="button" onClick={onDenials} className="rounded-lg text-left hover:ring-1 hover:ring-cyan focus-visible:ring-2 focus-visible:ring-cyan">
          <StatCard label={t('audit.showDenials') + ' →'} value={summary.permission_denials}/>
        </button>
        : <StatCard label={t('audit.permissionDenials')} value={summary?.permission_denials ?? '—'} />}
    </div>
    {actions.length > 0 && <div className="flex flex-wrap items-center gap-2 text-xs text-text-dim">
      <span className="hud-label">{t('audit.topActions')}</span>
      {actions.map(([name, count]) => <Badge key={name} tone="accent">{name} · {count}</Badge>)}
      {global && !metrics.isError && metrics.data && !summary?.truncated && t('audit.metricsLine', {
        rate: metrics.data.events_per_hour.toFixed(1), violations: metrics.data.security_violations,
      })}
    </div>}
    {global ? <Card className="p-4">
      {!geo.isError && <AuditGeoMap stats={geo.data} loading={geo.isLoading} />}
      {geo.isError && <p className="mt-3 text-xs text-warn">{t('audit.geoLoadFailed')}</p>}
    </Card> : <p className="text-xs text-text-dim">{t('audit.filteredStats')}</p>}
  </div>
}

export function AuditPage() {
  const { t } = useTranslation()
  const { isAdmin, user } = useAuth()
  const [search] = useSearchParams()
  if (!isAdmin) return <p role="alert" className="rounded border border-warn/40 bg-warn/10 p-5 text-sm text-warn">
    {t('audit.adminRequired')}
  </p>
  const account = String(user?.id ?? user?.username)
  if (search.get('view') === 'maintenance') {
    const back = new URLSearchParams(search)
    back.delete('view')
    return <AuditMaintenancePanel key={account} account={account} back={'/audit?' + back}/>
  }
  return <AuditExplorer key={account + '/' + search.toString()} account={account} />
}

function AuditExplorer({ account }: { account: string }) {
  const { t, i18n } = useTranslation()
  const { clusters } = useCluster()
  const [search, setSearch] = useSearchParams()
  const [filters] = useState(() => readAuditFilters(search))
  const [range] = useState(() => readRange(search))
  const [draft, setDraft] = useState(filters)
  const [windowDraft, setWindowDraft] = useState(range)
  const [advanced, setAdvanced] = useState(Boolean(filters.approval_id || filters.batch_id || filters.action || filters.user_id || filters.denials_only))
  const [stats, setStats] = useState(false)
  const [showFilters, setShowFilters] = useState(() => !validAuditFilters(filters) || !auditWindow(range))
  const [page, setPage] = useState(1)
  const [anchor, setAnchor] = useState<number>()
  const selected = auditParams(filters)
  const valid = validAuditFilters(filters) && Boolean(auditWindow(range))
  const ready = validAuditFilters(draft) && Boolean(auditWindow(windowDraft))
  const dirty = JSON.stringify(auditParams(draft)) !== JSON.stringify(selected) || JSON.stringify(windowDraft) !== JSON.stringify(range)
  const clusterNames = new Map(clusters.map(c => [c.id, c.name]))
  const options = [{ value: '', label: t('audit.allClusters') }, ...clusters.map(c => ({ value: c.id, label: c.name }))]
  if (draft.cluster_id && !clusterNames.has(draft.cluster_id)) options.push({ value: draft.cluster_id, label: draft.cluster_id })

  const logs = useQuery({
    gcTime: 0,
    queryKey: ['audit-logs', account, selected, range.hours || range, page, anchor],
    enabled: valid,
    refetchInterval: range.hours && page === 1 && !stats ? 8_000 : false,
    refetchOnWindowFocus: page === 1 && !stats,
    queryFn: async ({ signal }) => {
      // Recalculate relative windows for each poll. Freeze the upper bound
      // after leaving page one so new events cannot shift the next page.
      const interval = auditWindow(range, anchor)
      if (!interval) throw new Error(t('audit.rangeInvalid'))
      const result = await apiGet<AuditList>('/api/v1/audit/logs', { ...selected, ...interval, page, page_size: 50 }, signal)
      return { result, interval }
    },
  })
  const snapshot = logs.isError || !valid ? undefined : logs.data
  const total = snapshot?.result.total ?? 0
  const extraCount = [draft.batch_id, draft.approval_id, draft.action, draft.user_id, draft.denials_only].filter(Boolean).length
  const mobileLabel = [range.hours ? range.hours + 'h' : t('audit.custom'), clusterNames.get(filters.cluster_id) || filters.cluster_id,
    filters.namespace, filters.object_uid && 'UID ' + filters.object_uid.slice(0, 8),
    filters.approval_id && t('audit.approvalId'), filters.batch_id && t('audit.batchId'), filters.action,
    filters.user_id && '#' + filters.user_id, filters.denials_only && t('audit.denialsOnly')].filter(Boolean).join(' · ')
  const pages = Math.max(1, Math.ceil(total / (snapshot?.result.page_size || 50)))
  const busy = logs.isFetching
  function go(next: number) {
    if (!snapshot || !Number.isInteger(next) || next < 1 || next > pages) return
    setAnchor(next === 1 || !range.hours ? undefined : Date.parse(snapshot.interval.end_time))
    setPage(next)
  }
  function apply() {
    if (!ready) return
    if (!dirty) {
      if (page > 1) go(1)
      else void logs.refetch()
      return
    }
    const next = new URLSearchParams(auditParams(draft))
    if (windowDraft.hours) next.set('hours', String(windowDraft.hours))
    else {
      next.set('start', windowDraft.start)
      next.set('end', windowDraft.end)
    }
    setSearch(next)
  }
  function reset() {
    setDraft(readAuditFilters(new URLSearchParams()))
    setWindowDraft(range.hours === 24 ? range : readRange(new URLSearchParams()))
    setPage(1)
    setAnchor(undefined)
    setAdvanced(false)
    setSearch({})
  }
  function download() {
    if (!snapshot || busy || dirty || !snapshot.result.logs.length) return
    const data = auditDownload(snapshot.result, snapshot.interval)
    const file = new Blob([JSON.stringify(data, null, 2)], { type: 'application/json' })
    const link = document.createElement('a')
    link.href = URL.createObjectURL(file)
    link.download = 'audit-' + data.end_time.slice(0, 10) + '-p' + data.page + '.json'
    link.click()
    setTimeout(() => URL.revokeObjectURL(link.href), 1000)
  }
  function field(key: keyof AuditFilters, label: string, placeholder?: string) {
    return <label className="block min-w-0 space-y-1">
      <span className="hud-label">{label}</span>
      <input className="hud-field" name={key} value={draft[key]} maxLength={253} placeholder={placeholder}
        inputMode={key === 'user_id' ? 'numeric' : undefined} autoComplete="off"
        onChange={event => setDraft({ ...draft, [key]: event.target.value })} />
    </label>
  }
  return (
    <div className="flex w-full min-w-0 flex-col gap-4 pb-16">
      <PageHeader title={t('audit.title')} count={snapshot ? total : undefined} subtitle={t('audit.subtitle')}
        action={<>
          <Link className="inline-flex h-9 items-center rounded-lg border border-line px-3 text-xs text-cyan hover:underline"
            to={'/audit?' + new URLSearchParams({ ...Object.fromEntries(search), view: 'maintenance' })}>{t('auditOps.title')}</Link>
          <Button className={small} variant="outline" aria-expanded={stats} disabled={!snapshot || dirty}
            onClick={() => setStats(!stats)}><ChartNoAxesColumn size={15}/>{t('audit.stats')}</Button>
          <Button className={small} variant="outline" title={t('audit.exportHint')}
            disabled={!snapshot?.result.logs.length || busy || dirty} onClick={download}>
            <Download size={15}/>{t('audit.exportPage')}
          </Button>
          <Button className={small} variant="outline" disabled={busy || !valid || dirty}
            onClick={() => void logs.refetch()}><RefreshCw size={15} className={busy ? 'animate-spin' : ''}/>{t('common.refresh')}</Button>
        </>} />
      <Card className="p-3 sm:p-4">
        <button type="button" aria-expanded={showFilters} aria-controls="audit-filters"
          className="flex w-full min-w-0 items-center gap-2 text-left text-sm text-cyan sm:hidden"
          onClick={() => setShowFilters(!showFilters)}>
          <SlidersHorizontal size={15}/>{t('audit.filters')}
          <span className="min-w-0 flex-1 truncate text-right text-xs text-text-dim">{dirty ? t('audit.unapplied') : mobileLabel}</span>
          <ChevronDown size={14} className={showFilters ? 'rotate-180' : ''}/>
        </button>
        <form id="audit-filters" className={'space-y-3 sm:block ' + (showFilters ? 'max-sm:mt-3' : 'hidden')} onSubmit={event => { event.preventDefault(); apply() }}>
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex flex-wrap items-center gap-1">
              <span className="hud-label mr-2">{t('audit.range')}</span>
              {[...presets, 0].map(hours => <Button key={hours} type="button" aria-pressed={windowDraft.hours === hours}
                variant={windowDraft.hours === hours ? 'primary' : 'ghost'} className="px-2.5 py-1.5 text-xs"
                onClick={() => setWindowDraft(hours ? { ...windowDraft, hours } : windowDraft.hours ? {
                  hours: 0, start: localMinute(new Date(Date.now() - windowDraft.hours * 3600_000)), end: localMinute(new Date()),
                } : windowDraft)}>
                {hours ? hours > 24 ? hours / 24 + 'd' : hours + 'h' : t('audit.custom')}
              </Button>)}
            </div>
            <Button type="button" variant="ghost" className="px-2 py-1.5 text-xs" aria-expanded={advanced}
              onClick={() => setAdvanced(!advanced)}>
              <SlidersHorizontal size={14}/>{t('audit.more')}
              {extraCount > 0 && <Badge tone="accent">{extraCount}</Badge>}
              <ChevronDown size={14} className={advanced ? 'rotate-180' : ''}/>
            </Button>
          </div>
          {!windowDraft.hours && <div className="grid min-w-0 gap-3 sm:grid-cols-2">
            {(['start', 'end'] as const).map(key => <label key={key} className="block min-w-0 space-y-1">
              <span className="hud-label">{t(key === 'start' ? 'audit.startTime' : 'audit.endTime')}</span>
              <input type="datetime-local" className="hud-field min-w-0" step={60} required value={windowDraft[key]}
                onChange={event => setWindowDraft({ ...windowDraft, [key]: event.target.value })}/>
            </label>)}
          </div>}
          <div className="grid min-w-0 items-end gap-3 sm:grid-cols-2 lg:grid-cols-[minmax(0,1fr)_minmax(0,1fr)_minmax(0,1.6fr)_auto]">
            <div className="min-w-0 space-y-1">
              <span className="hud-label block">{t('audit.cluster')}</span>
              <HudSelect className="w-full" value={draft.cluster_id} options={options} aria-label={t('audit.cluster')}
                onChange={cluster_id => setDraft({ ...draft, cluster_id })}/>
            </div>
            {field('namespace', t('common.namespace'), t('common.allNamespaces'))}
            {field('object_uid', t('audit.objectUid'), t('audit.uidHint'))}
            <div className="flex items-center justify-end gap-1">
              <Button type="button" className={small} variant="ghost" onClick={reset}>{t('audit.reset')}</Button>
              <Button type="submit" className={small} disabled={!ready}><Search size={15}/>{t('audit.query')}</Button>
            </div>
          </div>
          {advanced && <div className="grid min-w-0 gap-3 border-t border-line pt-3 sm:grid-cols-2 xl:grid-cols-[2fr_2fr_1fr_0.7fr]">
            {field('approval_id', t('audit.approvalId'), 'UUID')}
            {field('batch_id', t('audit.batchId'), 'UUID')}
            {field('action', t('audit.colAction'), 'api_request')}
            {field('user_id', t('audit.filterUserId'), '1')}
            <label className="flex items-center gap-2 text-xs text-text-dim sm:col-span-2">
              <input type="checkbox" name="denials_only" className="size-4 accent-cyan"
                checked={draft.denials_only === 'true'}
                onChange={event => setDraft({ ...draft, denials_only: event.target.checked ? 'true' : '' })} />
              {t('audit.denialsOnly')}
            </label>
          </div>}
          {!ready ? <p role="alert" className="text-xs text-warn">{t(!auditWindow(windowDraft) ? 'audit.rangeInvalid' : 'audit.filterInvalid')}</p>
            : dirty && <p role="status" className="text-xs text-warn">{t('audit.pending')}</p>}
        </form>
      </Card>

      {snapshot && <div className="flex flex-wrap items-center justify-between gap-2 text-xs text-text-dim">
        <span>{t('audit.windowLocal', { window: [snapshot.interval.start_time, snapshot.interval.end_time]
          .map(v => new Date(v).toLocaleString(i18n.language, { hour12: false })).join(' – ') })}</span>
        <span className="inline-flex items-center gap-1.5">
          <span className={'size-1.5 rounded-full ' + (range.hours && page === 1 && !stats ? 'bg-ok' : 'bg-text-dim')}/>
          {t(range.hours && page === 1 && !stats ? 'audit.polling' : 'audit.snapshot')}
        </span>
      </div>}
      {stats && snapshot && <AuditStats account={account} filters={filters} interval={snapshot.interval}
        onDenials={dirty ? undefined : () => {
          const next = new URLSearchParams(search)
          next.set('denials_only', 'true')
          setSearch(next)
        }}/>}
      {logs.isError && <p role="alert" className="rounded-lg border border-danger/30 p-3 text-sm text-danger">{t('audit.loadFailed')}</p>}
      {valid && !logs.isError && <Card className="min-w-0 overflow-hidden">
        {logs.isLoading ? <EmptyState>{t('common.loading')}</EmptyState> :
          snapshot?.result.logs.length ? <AuditEvents rows={snapshot.result.logs} clusters={clusterNames} /> :
            <EmptyState>{t('audit.empty')}</EmptyState>}
        {snapshot && <div className="flex flex-wrap items-center justify-between gap-2 border-t border-line p-3 text-xs text-text-dim">
          <span>{t('audit.pageInfo', { page, pages, total })}</span>
          <div className="flex items-center gap-1">
            <Button variant="ghost" className={small} disabled={page <= 1 || busy} onClick={() => go(page - 1)}>{t('audit.prev')}</Button>
            <input key={page} type="number" aria-label={t('audit.page')} min={1} max={pages} defaultValue={page} className="w-16 rounded-md border border-line bg-panel-solid px-2 py-1.5 text-center text-text"
              onKeyDown={event => { if (event.key === 'Enter' && event.currentTarget.validity.valid) go(event.currentTarget.valueAsNumber) }}/>
            <Button variant="ghost" className={small} disabled={page >= pages || busy} onClick={() => go(page + 1)}>{t('audit.next')}</Button>
          </div>
        </div>}
      </Card>}
      {snapshot && <p className="text-xs leading-5 text-text-dim">{t('audit.exportHint')}</p>}
    </div>
  )
}
