import { useState } from 'react'
import { Link, useSearchParams } from 'react-router-dom'
import { useQuery } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { ChevronDown, ExternalLink, GitBranch, GitCommitHorizontal } from 'lucide-react'
import { getMyAccess } from '@/api/environment'
import { gitApps, type GitApp, type GitInventory } from '@/api/insights'
import { insightLink } from '@/lib/insights'
import { useCluster } from '@/store/cluster'
import { useNamespace } from '@/store/namespace'
import { useAuth } from '@/store/auth'
import { ResourceQueryNotice } from '@/components/ResourceQueryNotice'
import { ReportRows, ReportTools, SnapshotTime } from '@/components/ReportTools'
import { Badge, Button, Card, EmptyState, HudSelect, Input, PageHeader } from '@/components/ui'

function Status({ value }: { value: string }) {
  const { t } = useTranslation()
  return <Badge tone={['Healthy','Synced'].includes(value) ? 'ok' : ['Degraded','Missing'].includes(value) ? 'danger'
    : ['OutOfSync','Progressing'].includes(value) ? 'warn' : 'neutral'}>
    <span className="break-all">{value || t('inspect.unknown')}</span>
  </Badge>
}

const drifted = (app: GitApp) => app.sync === 'OutOfSync' || app.resources.some(r => r.prune || r.sync === 'OutOfSync')
const unhealthy = (app: GitApp) => ['Degraded','Missing'].includes(app.health)
const groups: Record<string, string> = {
  Deployment: 'apps', StatefulSet: 'apps', DaemonSet: 'apps', CronJob: 'batch', Job: 'batch',
  Ingress: 'networking.k8s.io', NetworkPolicy: 'networking.k8s.io', HTTPRoute: 'gateway.networking.k8s.io',
  PodDisruptionBudget: 'policy', EndpointSlice: 'discovery.k8s.io',
}

function Application({ app }: { app: GitApp }) {
  const { t, i18n } = useTranslation()
  const [expanded, setExpanded] = useState(() => drifted(app))
  const [diffOnly, setDiffOnly] = useState(false)
  const items = app.resources.filter(r => !diffOnly || r.prune || r.sync === 'OutOfSync')
  return <Card className="min-w-0">
    <div className="flex flex-wrap items-center justify-between gap-3 p-4">
      <div className="min-w-0">
        <h2 className="flex items-center gap-2 break-all text-base font-semibold">
          <GitBranch className="shrink-0 text-cyan" size={17}/>{app.name}
        </h2>
        <p className="mt-1 break-all text-xs text-text-dim">
          {app.project || '—'} · {app.namespace} → {t(app.local ? 'gitops.local' : 'gitops.external')} / {app.destination || '—'}
        </p>
      </div>
      <div className="flex flex-wrap items-center gap-2"><Status value={app.sync} /><Status value={app.health} /></div>
    </div>
    {app.sources.map((source,i) => <div key={i} className="grid grid-cols-1 gap-3 border-t border-line bg-mist/50 px-4 py-3 text-sm lg:grid-cols-[minmax(0,2fr)_minmax(0,1fr)_minmax(0,1.8fr)]">
      <div className="min-w-0 break-all">
        {source.repository?.startsWith('https://') ?
          <a href={source.repository} target="_blank" rel="noreferrer noopener" className="text-cyan hover:underline">
            {source.repository.slice(8)} <ExternalLink size={12} className="inline" />
          </a> : <span className="text-text-dim">{t('gitops.hidden')}</span>}
        {source.path && <p className="mt-1 text-xs text-text-dim">{source.path}</p>}
      </div>
      <div className="break-all">
        <p className="text-xs text-text-dim">{t('gitops.target')}</p>
        <code>{source.target || '—'}</code>
      </div>
      <div className="break-all">
        <p className="text-xs text-text-dim"><GitCommitHorizontal className="mr-1 inline" size={14}/>{t('gitops.revision')}</p>
        <code className="text-xs">{source.revision || '—'}</code>
        <p className="mt-2 text-xs text-text-dim">{t('gitops.deployed')}</p>
        <code className={source.deployed && source.revision && source.deployed !== source.revision ? 'text-xs text-warn' : 'text-xs'}>
          {source.deployed || '—'}
        </code>
      </div>
    </div>)}
    {app.truncated && <p className="px-4 pt-3 text-xs text-warn">{t('report.truncated')}</p>}
    <details className="group border-t border-line" open={expanded} onToggle={event => setExpanded(event.currentTarget.open)}>
      <summary className="flex cursor-pointer list-none flex-wrap items-center gap-2 px-4 py-3 text-sm">
        <ChevronDown size={15} className="group-open:rotate-180" />
        {t('gitops.resources')} · {app.resources.length}
        {app.reconciledAt && Number.isFinite(Date.parse(app.reconciledAt)) && <span className="ml-auto text-xs text-text-dim">
          {t('gitops.reconciled')} {new Date(app.reconciledAt).toLocaleString(i18n.language)}
        </span>}
      </summary>
      <label className="flex items-center gap-2 px-4 pb-3 text-xs"><input type="checkbox" checked={diffOnly}
        onChange={e => setDiffOnly(e.target.checked)} />{t('gitops.diffOnly')}</label>
      {expanded && <ReportRows key={String(diffOnly)} rows={items} limit={20}>{r => {
        const href = app.local && (groups[r.kind] || '') === (r.group || '') ? insightLink(r.kind, r.namespace, r.name) : ''
        const name = [r.kind,r.namespace,r.name].filter(Boolean).join(' / ')
        return <div key={[r.group,r.kind,r.namespace,r.name].join('/')} className="flex flex-wrap items-center justify-between gap-2 border-t border-line px-4 py-2.5 text-sm">
          {href ? <Link className="break-all text-cyan hover:underline" to={href}>{name}</Link> : <span className="break-all">{name}</span>}
          <div className="flex flex-wrap items-center gap-2">
            {r.prune && <Badge tone="danger">{t('gitops.prune')}</Badge>}
            <Status value={r.sync}/>{r.health && <Status value={r.health}/>}
          </div>
        </div>
      }}</ReportRows>}
      {!items.length && <EmptyState>{t('report.noData')}</EmptyState>}
    </details>
  </Card>
}

function Inventory({ data }: { data: GitInventory }) {
  const { t } = useTranslation()
  const [params, setParams] = useSearchParams()
  const [filter, setFilter] = useState('all')
  const search = params.get('app') || ''
  const filters = [
    { key: 'all', rows: data.applications },
    { key: 'drift', rows: data.applications.filter(drifted) },
    { key: 'unhealthy', rows: data.applications.filter(unhealthy) },
  ]
  const rows = filters.find(f => f.key === filter)!.rows.filter(app =>
    [app.name, app.namespace, app.project, app.destination, ...app.sources.flatMap(s => [s.revision,s.deployed,s.target])]
      .join(' ').toLowerCase().includes(search.trim().toLowerCase()))
  return <>
    <div className="flex flex-wrap items-center gap-2">
      {filters.map(f => <Button key={f.key} className="h-9 px-3 text-xs" variant={filter === f.key ? 'primary' : 'outline'}
        aria-pressed={filter === f.key} onClick={() => setFilter(f.key)}>
        {t(f.key === 'all' ? 'report.all' : 'gitops.' + f.key)} · {f.rows.length}
      </Button>)}
      <Input className="h-9 sm:ml-auto sm:max-w-xs" type="search" value={search} placeholder={t('gitops.search')}
        onChange={e => {
          const next = new URLSearchParams(params)
          if (e.target.value) next.set('app', e.target.value)
          else next.delete('app')
          setParams(next, { replace: true })
        }} />
    </div>
    {data.truncated && <p className="text-xs text-warn">{t('report.truncated')}</p>}
    {!rows.length && <EmptyState>{t('report.noData')}</EmptyState>}
    <ReportRows key={filter + '/' + search} rows={rows}>{app =>
      <Application key={app.namespace + '/' + app.name} app={app} />
    }</ReportRows>
  </>
}

function GitOpsScope({ clusterId }: { clusterId: string }) {
  const { t } = useTranslation()
  const { activeCluster } = useCluster()
  const { user } = useAuth()
  const { namespace, namespaces } = useNamespace()
  const access = useQuery({ queryKey: ['me-access'], queryFn: getMyAccess })
  const full = access.data?.unrestricted || access.data?.grants.some(g => g.cluster_id === clusterId && !g.namespace)
  const [chosen, setChosen] = useState<string>()
  const options = namespaces.map(value => ({ value, label: value }))
  if (full) options.unshift({ value: '', label: t('common.allNamespaces') })
  const scope = options.some(o => o.value === chosen) ? chosen! : full ? '' :
    namespaces.includes('argocd') ? 'argocd' : namespace || namespaces[0]
  const q = useQuery({
    queryKey: ['gitops', clusterId, scope, user?.id ?? user?.username],
    queryFn: ({ signal }) => gitApps(clusterId, scope, signal),
    enabled: !!clusterId && access.isSuccess && scope != null,
    retry: false,
    gcTime: 0,
  })
  return <div className="space-y-4 pb-16">
    <PageHeader title={t('gitops.title')} subtitle={[activeCluster?.name || clusterId, t('gitops.subtitle')].filter(Boolean).join(' · ')}
      action={clusterId && <ReportTools name="gitops" data={q.isSuccess ? q.data : undefined} busy={q.isFetching || !q.isEnabled} refresh={() => q.refetch()} />} />
    {clusterId ? <Card className="flex flex-wrap items-center gap-3 p-4">
      <span className="text-sm font-medium">{t('gitops.scope')}</span>
      <HudSelect className="w-full sm:w-52" aria-label={t('gitops.scope')} value={scope} onChange={setChosen} options={options}/>
      {q.isSuccess && <SnapshotTime at={q.data.collectedAt}/>}
      <p className="basis-full text-xs leading-relaxed text-text-dim">{t('gitops.scopeHint')}</p>
    </Card> : <EmptyState>{t('topology.pickCluster')}</EmptyState>}
    <ResourceQueryNotice query={access} />
    <ResourceQueryNotice query={q} />
    {(access.isLoading || q.isLoading) && <EmptyState>{t('common.loading')}</EmptyState>}
    {q.isSuccess && (q.data.state === 'ready' ? <Inventory key={scope} data={q.data} /> :
      <Card><EmptyState>
        <p>{t('report.' + q.data.state)}</p>
        <p className="mt-2">{t(q.data.state === 'missing' ? 'gitops.missing' : q.data.state === 'noData' ? 'gitops.none' : 'gitops.unavailable')}</p>
        {q.data.truncated && <p className="text-warn">{t('report.truncated')}</p>}
      </EmptyState></Card>)}
  </div>
}

export default function GitOpsPage() {
  const { clusterId } = useCluster()
  return <GitOpsScope key={clusterId} clusterId={clusterId} />
}
