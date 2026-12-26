import { useRef, useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router-dom'
import { ArrowUpRight, CalendarClock, ChevronDown, ClipboardCheck, FileCheck2, ShieldAlert, X } from 'lucide-react'
import { complianceReport } from '@/api/insights'
import { useAuth } from '@/store/auth'
import { useCluster } from '@/store/cluster'
import { useNamespace } from '@/store/namespace'
import { insightLink } from '@/lib/insights'
import {
  deadline, matchReport, openChecks, reviewReport, severities,
  type ComplianceFilters, type ComplianceReport, type ComplianceRow, type ReportOwner,
} from '@/lib/compliance'
import { ResourceQueryNotice } from '@/components/ResourceQueryNotice'
import { ReportRows, ReportTools, SnapshotTime, SourceBadges } from '@/components/ReportTools'
import { Badge, Button, Card, EmptyState, HudSelect, Input, PageHeader } from '@/components/ui'

function Owner({ target, clusterId, ns }: { target: ReportOwner; clusterId: string; ns: string }) {
  const { t } = useTranslation()
  const path = target.uid && insightLink(target.kind, ns, target.name)
  if (!target.name) return <span>{t('compliance.unassigned')}</span>
  const name = target.kind + ' / ' + target.name
  return path && target.uid ? <Link className="break-all text-cyan hover:underline"
    to={path + '?' + new URLSearchParams({ targetCluster: clusterId, evidenceUid: target.uid })}>
    {name} <ArrowUpRight size={13} className="inline" aria-hidden />
  </Link> : <span className="break-all">{name}</span>
}

function SeverityCounts({ row }: { row: ComplianceRow }) {
  const { t } = useTranslation()
  return <span className="flex min-w-0 flex-wrap gap-1.5">
    {severities.filter(s => row.severity[s]).map(s => <Badge key={s}
      tone={s === 'critical' || s === 'high' ? 'danger' : s === 'medium' ? 'warn' : 'neutral'}>
      {t('compliance.' + s)} · {row.severity[s]}
    </Badge>)}
    {!!row.errors && <Badge tone="warn">{t('compliance.errors')} · {row.errors}</Badge>}
    {!!row.skipped && <Badge>{t('compliance.skipped')} · {row.skipped}</Badge>}
    {row.incomplete && <Badge tone="warn">{t('report.incomplete')}</Badge>}
    {!row.incomplete && !openChecks(row) && !row.skipped && <Badge tone="ok">{t('compliance.none')}</Badge>}
  </span>
}

function ReportItem({ row, clusterId, at, compare }: {
  row: ComplianceRow; clusterId: string; at: string; compare: () => void
}) {
  const { t, i18n } = useTranslation()
  const time = (value?: string) => value ? new Date(value).toLocaleString(i18n.language) : '—'
  return <article className="grid min-w-0 gap-3 border-b border-line px-4 py-3 last:border-0 xl:grid-cols-[minmax(0,1.3fr)_minmax(0,1fr)_minmax(0,1.1fr)_auto] xl:items-start">
    <div className="min-w-0">
      <p className="mb-1 flex flex-wrap gap-x-2 text-xs text-text-dim"><span>{row.namespace}</span><span>{t('report.' + row.source)}</span></p>
      <h3 className="text-sm font-semibold"><Owner target={row.workload || row.owner} clusterId={clusterId} ns={row.namespace} /></h3>
      {(row.workload || row.container) && <p className="mt-1 break-all text-xs text-text-dim">
        {[row.workload && row.owner.name, row.container].filter(Boolean).join(' · ')}
      </p>}
    </div>
    <div className="min-w-0">
      <SeverityCounts row={row}/>
      {!!row.exceptions?.length && <div className="mt-2 space-y-1.5">{row.exceptions.map(ref => {
        const bucket = deadline(ref, at)
        return <div className="break-all text-xs leading-5" key={ref.name}>
          <Badge tone={bucket === 'expired' ? 'danger' : bucket === 'soon' ? 'warn' : 'neutral'}>
            {t('compliance.expiry.' + bucket)}
          </Badge> {ref.name}
          <div className="text-text-dim">{t('compliance.date.' + ref.state)} {time(ref.expiresAt)}</div>
        </div>
      })}</div>}
    </div>
    <details className="group min-w-0 break-all text-xs text-text-dim">
      <summary className="cursor-pointer list-none leading-5">
        <ChevronDown className="mr-1 inline group-open:rotate-180" size={14} aria-hidden/>
        {row.name}
        <span className="mt-0.5 block">{t('compliance.reported')} {time(row.reportedAt)}</span>
      </summary>
      <div className="mt-2 space-y-1 rounded-lg bg-mist p-2.5 leading-5">
        <p>{t('compliance.created')} {time(row.createdAt)}</p>
        <p>UID {row.uid} · RV {row.version}</p>
        {row.owner.uid && <p>{row.owner.kind} UID {row.owner.uid}</p>}
        {row.source === 'kyverno' && <>
          <p>{t('compliance.results', row)}</p>
          {!!row.policies?.length && <p>{t('compliance.policy')} {row.policies.join(', ')}</p>}
        </>}
      </div>
    </details>
    <Button variant="outline" className="h-8 justify-self-start px-2.5 text-xs"
      aria-label={t('compliance.pin') + ' ' + row.name} onClick={compare}>
      <ClipboardCheck size={14} />{t('compliance.pin')}
    </Button>
  </article>
}

const initialFilters: ComplianceFilters = { search: '', severity: '', source: '', expiry: '', onlyOpen: false }

function Inventory({ data, refresh, busy }: { data: ComplianceReport; refresh: () => void; busy: boolean }) {
  const { t } = useTranslation()
  const [filters, setFilters] = useState(initialFilters)
  const reviewTitle = useRef<HTMLHeadingElement>(null)
  const [pinned, setPinned] = useState<ComplianceRow>()
  const rows = data.rows.filter(r => matchReport(r, filters, data.collectedAt))
  const review = pinned && reviewReport(pinned, data)
  const due = data.rows.flatMap(r => (r.exceptions || []).filter(e => ['expired', 'soon'].includes(deadline(e, data.collectedAt)))
    .map(e => r.namespace + '/' + e.name))
  const by = (name: keyof ComplianceFilters) => (value: string) => setFilters({ ...filters, [name]: value })
  const options = (values: readonly string[], prefix: string, title: string) =>
    [{ label: t('compliance.' + title), value: '' }, ...values.map(value => ({ label: t(prefix + value), value }))]
  const totals = [
    { label: 'reports', value: data.rows.length, Icon: FileCheck2 },
    { label: 'needsReview', value: data.rows.filter(r => openChecks(r) > 0).length, Icon: ShieldAlert },
    { label: 'due', value: new Set(due).size, Icon: CalendarClock },
  ]
  return <>
    <Card className="min-w-0">
      <div className="grid gap-4 p-4 sm:grid-cols-3">
        {totals.map(({ label, value, Icon }) => <div key={label} className="flex items-center gap-3">
          <span className="rounded-lg bg-mist p-2 text-cyan"><Icon size={19} aria-hidden /></span>
          <div className="min-w-0">
            <p className="text-xs text-text-dim">{t('compliance.' + label)}</p>
            <p className="text-xl font-semibold tabular-nums">{data.rows.length ? value : '—'}</p>
          </div>
        </div>)}
      </div>
      <div className="space-y-2 border-t border-line px-4 py-3">
        <SourceBadges sources={data.sources}/>
        <div className="flex flex-wrap justify-between gap-2 text-xs text-text-dim">
          <span>{t('compliance.hint')}</span><SnapshotTime at={data.collectedAt}/>
        </div>
      </div>
    </Card>
    {pinned && review && <Card className="space-y-3 border-cyan/40 p-4">
      <div className="flex flex-wrap items-center gap-2">
        <h2 ref={reviewTitle} tabIndex={-1} className="mr-auto scroll-mt-6 break-all text-sm font-semibold">{t('compliance.review')} · {pinned.namespace} / {pinned.name}</h2>
        <Button className="h-8 px-3 text-xs" disabled={busy} onClick={refresh}>{t('compliance.recheck')}</Button>
        <Button className="size-8 p-0" variant="ghost" aria-label={t('compliance.clear')} onClick={() => setPinned(undefined)}><X size={16}/></Button>
      </div>
      <div role="status" className="space-y-2 text-sm">
        <p>{t('compliance.check.' + review.status)}</p>
        {review.row && <div className="flex flex-wrap items-center gap-2 text-xs">
          <span>RV {pinned.version}</span><SeverityCounts row={pinned}/><span>→ RV {review.row.version}</span><SeverityCounts row={review.row}/>
        </div>}
      </div>
    </Card>}
    {!data.rows.length ? <Card><EmptyState>{t('compliance.empty')}</EmptyState></Card> : <Card>
      <div className="grid min-w-0 gap-2 border-b border-line p-3 sm:grid-cols-2 xl:grid-cols-[minmax(12rem,1fr)_12rem_10rem_13rem_auto]">
        <Input type="search" className="h-9" placeholder={t('compliance.search')} aria-label={t('compliance.search')} value={filters.search}
          onChange={e => by('search')(e.target.value)}/>
        <HudSelect aria-label={t('compliance.sources')} value={filters.source} onChange={by('source')}
          options={options(['trivyImages','trivyConfig','kyverno'], 'report.', 'sources')}/>
        <HudSelect aria-label={t('compliance.severity')} value={filters.severity} onChange={by('severity')}
          options={options(severities, 'compliance.', 'severity')}/>
        <HudSelect aria-label={t('compliance.deadlines')} value={filters.expiry} onChange={by('expiry')}
          options={options(['any','expired','soon','later','unknown'], 'compliance.expiry.', 'deadlines')}/>
        <label className="flex items-center gap-2 text-xs">
          <input type="checkbox" checked={filters.onlyOpen} onChange={e => setFilters({ ...filters, onlyOpen: e.target.checked })}/>
          {t('compliance.onlyOpen')}
        </label>
      </div>
      <div className="flex flex-wrap items-center justify-between gap-2 border-b border-line bg-mist/50 px-4 py-2 text-xs text-text-dim">
        <span aria-live="polite">{t('compliance.match', { n: rows.length, all: data.rows.length })}</span>
        <Button variant="ghost" className="h-7 px-2 text-xs" onClick={() => setFilters(initialFilters)}>{t('compliance.reset')}</Button>
      </div>
      {rows.length ? <div className="py-2"><ReportRows rows={rows} key={JSON.stringify(filters)}>{row =>
        <ReportItem row={row} key={row.source + '/' + row.uid} at={data.collectedAt} clusterId={data.clusterId}
          compare={() => {
            setPinned(row)
            requestAnimationFrame(() => {
              reviewTitle.current?.focus({ preventScroll: true })
              reviewTitle.current?.scrollIntoView({ block: 'center' })
            })
          }}/>
      }</ReportRows></div> : <EmptyState>{t('report.noData')}</EmptyState>}
    </Card>}
  </>
}

export default function CompliancePage() {
  const { t } = useTranslation()
  const { user } = useAuth()
  const { clusterId, activeCluster, clusterError } = useCluster()
  const { namespace } = useNamespace()
  const account = user?.id ?? user?.username
  const q = useQuery({
    queryKey: ['compliance', clusterId, namespace, account],
    queryFn: ({ signal }) => complianceReport(clusterId, namespace, signal),
    enabled: !!activeCluster && !clusterError,
    retry: false, gcTime: 0,
  })
  const data = q.isEnabled && q.isSuccess ? q.data : undefined
  return <div className="space-y-4 pb-14">
    <PageHeader title={t('compliance.title')} subtitle={[activeCluster?.name, namespace || t('common.allNamespaces'), t('compliance.subtitle')].filter(Boolean).join(' · ')}
      action={clusterId && <ReportTools name="compliance" data={data} busy={q.isFetching || !q.isEnabled} refresh={() => q.refetch()}/>} />
    <ResourceQueryNotice query={q}/>
    {!q.isEnabled && <EmptyState>{t(clusterError ? 'resourceList.failed' : 'topology.pickCluster')}</EmptyState>}
    {q.isLoading && <EmptyState>{t('common.loading')}</EmptyState>}
    {data && <Inventory key={[clusterId, namespace, account].join('/')} data={data} refresh={() => void q.refetch()} busy={q.isFetching}/>}
  </div>
}
