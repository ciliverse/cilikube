import { useState } from 'react'
import { Link } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { useQuery } from '@tanstack/react-query'
import { Boxes, Coins, Cpu, MemoryStick } from 'lucide-react'
import { usageReport, type Efficiency, type Usage } from '@/api/insights'
import { amount } from '@/lib/insights'
import { useCluster } from '@/store/cluster'
import { useNamespace } from '@/store/namespace'
import { useAuth } from '@/store/auth'
import { ResourceQueryNotice } from '@/components/ResourceQueryNotice'
import { ReportRows, ReportTools, SnapshotTime, SourceBadges } from '@/components/ReportTools'
import { Badge, Button, Card, EmptyState, Input, PageHeader, StatCard } from '@/components/ui'

function money(value?: number | null) {
  if (value == null) return '—'
  if (value > 0 && value < 0.01) return '< $0.01'
  return '$' + value.toLocaleString('en-US', { minimumFractionDigits: 2, maximumFractionDigits: 2 })
}

function UsageBar({ row, cpu, known, hours }: { row: Usage; cpu: boolean; known: boolean; hours: number }) {
  const { t } = useTranslation()
  const trend = cpu ? row.cpu : row.memory
  const request = !known || !row.pods ? null : cpu ? row.requested.cpuMilli : row.requested.memoryBytes
  const scale = Math.max(1, request || 0, trend.p95 || 0)
  const advice = trend.advice
  const coverage = Math.floor(100 * trend.samples / hours)
  return <div className="space-y-2">
    <div className="flex flex-wrap items-center justify-between gap-1">
      <b className="text-sm">{t(cpu ? 'report.cpu' : 'report.memory')}</b>
      <Badge tone={advice === 'under' || advice === 'noRequest' ? 'warn' : advice === 'over' ? 'accent' : 'neutral'}>
        {t('efficiency.' + advice)}
      </Badge>
    </div>
    {[request, trend.p95].map((v,i) =>
      <div className="grid grid-cols-[3.75rem_1fr_auto] items-center gap-2 text-xs" key={i}>
        <span className="text-text-dim">{i === 0 ? t('efficiency.request') : 'P95'}</span>
        <div className="h-2 overflow-hidden rounded-sm bg-mist">
          {v != null && <div className={'h-full rounded-sm ' + (i === 0 ? 'bg-text-dim/50' : 'bg-cyan')} style={{ width: v * 100 / scale + '%' }} />}
        </div>
        <span className="text-right font-mono">{amount(v,cpu)}</span>
      </div>)}
    <p className="text-xs text-text-dim">{t('efficiency.coverage')} {coverage}% · {trend.samples} / {hours}</p>
  </div>
}

function UsageReport({ data }: { data: Efficiency }) {
  const { t, i18n } = useTranslation()
  const [search, setSearch] = useState('')
  const [issues, setIssues] = useState(false)
  const [group, setGroup] = useState<string>()
  const known = data.sources.pods === 'ready'
  const billed = data.rows.filter(row => row.cost != null)
  const total = billed.reduce((sum,row) => sum + row.cost!.total, 0)
  const projects = new Map<string,{ names: number; billed: number; cost: number }>()
  for (const row of data.rows) {
    const name = row.project
    const current = projects.get(name) || { names: 0, billed: 0, cost: 0 }
    current.names++
    if (row.cost) { current.billed++; current.cost += row.cost.total }
    projects.set(name, current)
  }
  const rows = data.rows.filter(row => (group == null || group === row.project) &&
    [row.namespace,row.project].join(' ').toLowerCase().includes(search.trim().toLowerCase()) &&
    (!issues || [row.cpu.advice, row.memory.advice].some(x => ['noRequest','under','over'].includes(x))))
  const summary = (key: 'cpuMilli' | 'memoryBytes') => known ? amount(data.rows.reduce((n,r) => n + r.requested[key],0), key === 'cpuMilli') : '—'
  return <>
    <div className="grid grid-cols-2 gap-3 xl:grid-cols-4">
      <StatCard label={t('efficiency.activePods')} value={known ? data.rows.reduce((n,r) => n + r.pods,0) : '—'} icon={<Boxes size={18}/>} />
      <StatCard label={t('efficiency.cpu')} value={summary('cpuMilli')} icon={<Cpu size={18}/>} />
      <StatCard label={t('efficiency.memory')} value={summary('memoryBytes')} icon={<MemoryStick size={18}/>} />
      <StatCard label={t('efficiency.allocated')} value={money(billed.length ? total : null)} icon={<Coins size={18}/>} />
    </div>
    <Card className="space-y-3 p-4">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <SourceBadges sources={data.sources} />
        <SnapshotTime at={data.collectedAt} />
      </div>
      {data.sources.opencost === 'ready' && <div className="flex flex-wrap gap-x-6 gap-y-2 text-sm tabular-nums">
        <span>{t('efficiency.billed')} {billed.length} / {data.rows.length}</span>
        {!data.namespace && <>
          <span>{t('efficiency.idle')} {money(data.idle)}</span>
          <span>{t('efficiency.pool')} {money(data.sharedPool)}</span>
          <span>{t('efficiency.unallocated')} {money(data.unallocated)}</span>
        </>}
      </div>}
      <p className="text-xs text-text-dim">{t('efficiency.method', { end: new Date(data.end).toLocaleString(i18n.language) })}</p>
      <p className="text-xs text-text-dim">{t(data.sources.opencost === 'ready' ? 'efficiency.priceHint' : 'efficiency.noCost')}</p>
      {data.rows.some(r => r.project) && <div className="flex max-h-32 flex-wrap gap-2 overflow-auto border-t border-line pt-3">
        {[...projects].map(([name,p]) => <Button key={name} variant={group === name ? 'primary' : 'outline'} className="max-w-full break-all py-1.5 text-xs"
          aria-pressed={group === name} onClick={() => setGroup(group === name ? undefined : name)}>{name || t('efficiency.unassigned')} · {p.names} · {money(p.billed ? p.cost : null)}</Button>)}
      </div>}
    </Card>
    <div className="flex flex-wrap items-center gap-3">
      <Input className="h-9 w-full sm:max-w-xs" type="search" placeholder={t('efficiency.search')} value={search} onChange={e => setSearch(e.target.value)} />
      <label className="flex items-center gap-2 text-sm"><input type="checkbox" checked={issues} onChange={e => setIssues(e.target.checked)} />{t('efficiency.issues')}</label>
      <span className="text-xs text-text-dim">{rows.length} / {data.rows.length}</span>
      <Link className="ml-auto text-sm text-cyan" to="/monitoring">{t('nav.monitoring')} →</Link>
    </div>
    {!rows.length && <EmptyState>{t('report.noData')}</EmptyState>}
    <ReportRows key={JSON.stringify([group,search,issues])} rows={rows}>{row => <Card key={row.namespace} className="grid items-center gap-5 p-4 sm:grid-cols-2 xl:grid-cols-[minmax(8rem,1fr)_minmax(14rem,1.4fr)_minmax(14rem,1.4fr)_minmax(7rem,auto)]">
      <div className="min-w-0">
        <h2 className="break-all text-sm font-semibold">{row.namespace}</h2>
        <p className="mt-2 break-words text-xs text-text-dim">{row.project && row.project + ' · '}{known ? row.pods : '—'} Pods</p>
      </div>
      <UsageBar row={row} cpu known={known} hours={data.hours}/>
      <UsageBar row={row} cpu={false} known={known} hours={data.hours}/>
      <div className="space-y-2 text-sm">
        <p>{t('efficiency.cost')} <strong>{money(row.cost?.total)}</strong></p>
        <p className="text-xs text-text-dim">{t('efficiency.shared')} {money(row.cost?.shared)}</p>
      </div>
    </Card>}</ReportRows>
  </>
}

export default function EfficiencyPage() {
  const { t } = useTranslation()
  const { clusterId, activeCluster } = useCluster()
  const { namespace } = useNamespace()
  const { user } = useAuth()
  const q = useQuery({
    queryKey: ['efficiency', clusterId, namespace, user?.id ?? user?.username],
    queryFn: ({ signal }) => usageReport(clusterId, namespace, signal),
    enabled: !!clusterId,
    retry: false,
    gcTime: 0,
  })
  return <div className="space-y-4 pb-16">
    <PageHeader title={t('efficiency.title')} subtitle={[activeCluster?.name || clusterId, namespace || t('common.allNamespaces'),t('efficiency.subtitle')].filter(Boolean).join(' · ')}
      action={clusterId && <ReportTools name="efficiency" data={q.isSuccess ? q.data : undefined} busy={q.isFetching} refresh={() => q.refetch()} />} />
    <ResourceQueryNotice query={q} />
    {!clusterId && <EmptyState>{t('topology.pickCluster')}</EmptyState>}
    {q.isLoading && <EmptyState>{t('common.loading')}</EmptyState>}
    {q.isSuccess && <UsageReport key={clusterId + '/' + namespace} data={q.data} />}
  </div>
}
