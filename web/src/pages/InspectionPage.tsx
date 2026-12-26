import { useState } from 'react'
import { Link } from 'react-router-dom'
import { useQuery } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { ChevronDown, ArrowUpRight, ClipboardCheck } from 'lucide-react'
import { inspectCluster, type Check, type Inspection } from '@/api/insights'
import { amount, insightLink } from '@/lib/insights'
import { useCluster } from '@/store/cluster'
import { useAuth } from '@/store/auth'
import { ResourceQueryNotice } from '@/components/ResourceQueryNotice'
import { Badge, Button, Card, EmptyState, Input, PageHeader } from '@/components/ui'
import { ReportTools, SnapshotTime } from '@/components/ReportTools'

const tones = { pass: 'ok', warn: 'warn', blocked: 'danger', unknown: 'neutral' } as const
const states = ['blocked','warn','unknown','pass'] as const

function CapacityBars({ report }: { report: Inspection }) {
  const { t } = useTranslation()
  return <div className="grid min-w-0 gap-4 sm:grid-cols-2">
    {(['cpuMilli','memoryBytes'] as const).map(key => {
      const cpu = key === 'cpuMilli'
      const total = report.allocatable[key]
      const requested = report.requested[key]
      const ratio = total > 0 ? requested / total : 0
      return <div key={key}>
        <p className="flex flex-wrap justify-between gap-2 text-xs">
          <span>{t(cpu ? 'report.cpu' : 'report.memory')}</span>
          <span className="font-mono">{amount(requested,cpu)} / {amount(total,cpu)}</span>
        </p>
        <div className="mt-2 h-2 overflow-hidden rounded bg-mist">
          <div className={'h-full rounded ' + (ratio > 1 ? 'bg-danger' : 'bg-cyan')} style={{ width: Math.min(ratio * 100, 100) + '%' }} />
        </div>
      </div>
    })}
  </div>
}

function CheckRow({ item, report }: { item: Check; report: Inspection }) {
  const { t } = useTranslation()
  return <details className="group min-w-0 border-b border-line last:border-0" open={item.state === 'blocked'}>
    <summary className="flex cursor-pointer list-none flex-wrap items-center gap-3 px-4 py-3.5">
      <Badge tone={tones[item.state]}>{t('inspect.' + item.state)}</Badge>
      <span className="min-w-0 flex-1 basis-36 text-sm font-medium">{t('inspect.' + item.key)}</span>
      {item.reason && <span className="max-w-full text-xs text-text-dim">{t('report.' + item.reason)}</span>}
      {item.total > 0 && <span className="text-xs tabular-nums text-text-dim">{t('inspect.affected', { n: item.affected, total: item.total })}</span>}
      <ChevronDown size={15} className="text-text-dim group-open:rotate-180" />
    </summary>
    <div className="space-y-3 bg-mist/60 p-4 text-sm">
      <p>{t('inspect.' + item.key + 'Hint')}</p>
      {item.key === 'capacity' && item.state !== 'unknown' && <CapacityBars report={report} />}
      {item.evidence.map((e,i) => {
        const href = e.kind === 'Backup' ? '/backups' : insightLink(e.kind, e.namespace, e.name)
        const title = [e.kind, e.namespace, e.name].filter(Boolean).join(' / ')
        return <div key={i} className="flex flex-wrap justify-between gap-2 border-t border-line pt-2 text-xs">
          {href ? <Link className="break-all text-cyan hover:underline" to={href}>{title} <ArrowUpRight className="inline" size={13} /></Link> : <span className="break-all">{title}</span>}
          <code className="break-all">{e.value}</code>
        </div>
      })}
      <p className="text-xs text-text-dim">{t('inspect.weight', { n: item.weight })}</p>
    </div>
  </details>
}

function Report({ data }: { data: Inspection }) {
  const { t } = useTranslation()
  const [filter, setFilter] = useState('')
  const checks = data.checks.filter(c => !filter || c.state === filter)
    .sort((a,b) => states.indexOf(a.state) - states.indexOf(b.state))
  const tone = data.blockers ? 'var(--color-danger)' : data.coverage < 100 ? 'var(--color-warn)' : 'var(--color-cyan)'
  return <>
    <Card className="grid gap-5 p-5 sm:grid-cols-[auto_1fr] sm:items-center">
      <div className="grid size-32 place-items-center rounded-full p-2" style={{ background: 'conic-gradient(' + tone + ' ' + (data.score ?? 0) + '%, var(--color-mist) 0)' }}>
        <div className="flex size-full flex-col items-center justify-center rounded-full bg-panel-solid">
          <strong className="font-display text-3xl tabular-nums">{data.score ?? '—'}</strong>
          <span className="text-xs text-text-dim">{t('inspect.score')}</span>
        </div>
      </div>
      <div className="min-w-0 space-y-2">
        <div className="flex flex-wrap items-center gap-3">
          <h2 className="text-base font-semibold">{t('inspect.blockers', { n: data.blockers })}</h2>
          <Badge tone={data.coverage < 100 ? 'warn' : 'ok'}>{t('inspect.coverage')} {data.coverage}%</Badge>
          <span className="break-all font-mono text-sm">{data.current || '—'} → {data.target || '—'}</span>
        </div>
        <p className="text-xs leading-relaxed text-text-dim">{t('inspect.method')}</p>
        <SnapshotTime at={data.collectedAt} />
      </div>
    </Card>
    <div className="flex flex-wrap items-center gap-2">
      {['',...states].map(state => <Button key={state} className="px-3 py-1.5 text-xs"
        variant={filter === state ? 'primary' : 'outline'} aria-pressed={filter === state} onClick={() => setFilter(state)}>
        {t(state ? 'inspect.' + state : 'report.all')} · {data.checks.filter(c => !state || state === c.state).length}
      </Button>)}
    </div>
    <Card>{checks.map(item => <CheckRow key={item.key} item={item} report={data} />)}
      {!checks.length && <EmptyState>{t('report.noData')}</EmptyState>}
    </Card>
  </>
}

export default function InspectionPage() {
  const { t } = useTranslation()
  const { clusterId, activeCluster } = useCluster()
  const { user } = useAuth()
  const [input, setInput] = useState('')
  const [target, setTarget] = useState('')
  const q = useQuery({
    queryKey: ['inspection', clusterId, user?.id ?? user?.username, target],
    queryFn: ({ signal }) => inspectCluster(clusterId, target, signal),
    enabled: !!clusterId,
    retry: false,
    gcTime: 0,
  })
  const valid = /^(?:v?1\.[1-9][0-9]{0,2})?$/.test(input.trim())
  const next = input.trim() ? 'v' + input.trim().replace(/^v/,'') : ''
  const pendingTarget = !valid || next !== target
  const apply = () => {
    if (next === target) void q.refetch()
    else setTarget(next)
  }
  return <div className="space-y-4 pb-16">
    <PageHeader title={t('inspect.title')} subtitle={[activeCluster?.name || clusterId, t('inspect.subtitle')].filter(Boolean).join(' · ')}
      action={clusterId && <ReportTools name="inspection" data={q.isSuccess ? q.data : undefined} busy={pendingTarget || q.isFetching} refresh={() => q.refetch()} />} />
    {!clusterId ? <EmptyState>{t('topology.pickCluster')}</EmptyState> : <>
      <form className="flex flex-wrap items-center gap-3" onSubmit={e => { e.preventDefault(); if (valid) apply() }}>
        <label className="flex flex-wrap items-center gap-3 text-sm">
          {t('inspect.target')}
          <Input className="h-9 w-40" value={input} placeholder={t('inspect.auto')} aria-invalid={!valid} onChange={e => setInput(e.target.value)} />
        </label>
        <Button type="submit" disabled={!valid || q.isFetching} variant="outline" className="h-9 px-3"><ClipboardCheck size={15}/>{t('inspect.check')}</Button>
        <p className={'text-xs ' + (valid ? 'text-text-dim' : 'text-danger')}>{t('inspect.targetHint')}</p>
      </form>
      <ResourceQueryNotice query={q} />
      {q.isLoading && <EmptyState>{t('common.loading')}</EmptyState>}
      {pendingTarget && <p className="text-sm text-warn" role="status">{t('inspect.pendingTarget')}</p>}
      {q.isSuccess && !pendingTarget && <Report key={clusterId + target} data={q.data} />}
    </>}
  </div>
}
