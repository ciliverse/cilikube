import { Link, useParams } from 'react-router-dom'
import { useQuery } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { ArrowRight, ArrowUpRight, Boxes, Globe2, Network, Layers } from 'lucide-react'
import { networkReport, type NetworkReport } from '@/api/insights'
import { insightLink } from '@/lib/insights'
import { useCluster } from '@/store/cluster'
import { useAuth } from '@/store/auth'
import { ResourceQueryNotice } from '@/components/ResourceQueryNotice'
import { Badge, Card, EmptyState, PageHeader } from '@/components/ui'
import { ReportTools, SnapshotTime, SourceBadges } from '@/components/ReportTools'

function Target({ kind, ns, name }: { kind: string; ns: string; name: string }) {
  const href = insightLink(kind, ns, name)
  return href ? <Link className="break-all text-cyan hover:underline" to={href}>
    {name} <ArrowUpRight size={12} className="inline" />
  </Link> : <span className="break-all">{name}</span>
}

function Result({ state }: { state: string }) {
  const { t } = useTranslation()
  const tone = ['matched','ready'].includes(state) ? 'ok' : ['stale','badPort','podNotReady'].includes(state) ? 'danger'
    : ['unknown','disabled'].includes(state) ? 'neutral' : 'warn'
  return <Badge tone={tone}>{t('diagnose.' + state)}</Badge>
}

function Path({ data }: { data: NetworkReport }) {
  const { t } = useTranslation()
  const { namespace: ns, sources } = data
  const shown = (key: string) => ['ready','truncated'].includes(sources[key])
  const steps = [
    { title: t('diagnose.entry'), icon: Globe2, value: shown('ingress') || shown('httpRoutes') ? data.routes.length : '—' },
    { title: 'Service', icon: Network, value: <Target ns={ns} kind="Service" name={data.name}/> },
    { title: 'EndpointSlice', icon: Layers, value: shown('endpoints') ? data.slices : '—' },
    { title: t('diagnose.readyPods'), icon: Boxes, value: shown('pods') ? data.readyPods + ' / ' + data.selectedPods : '—' },
  ]
  return <>
    <Card className="space-y-4 p-4">
      <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-4">
        {steps.map(({ icon: Icon, title, value },i) => <div key={title} className="flex min-w-0 items-center gap-3 rounded-lg border border-line bg-mist/50 p-3">
          <Icon size={18} className="shrink-0 text-cyan" />
          <div className="min-w-0 flex-1"><p className="text-xs text-text-dim">{title}</p>
            <div className="mt-1 text-base font-medium tabular-nums">{value}</div>
          </div>
          {i < 3 && <ArrowRight size={15} className="shrink-0 rotate-90 text-text-dim xl:rotate-0" />}
        </div>)}
      </div>
      <div className="flex flex-wrap items-center justify-between gap-3">
        <SourceBadges sources={sources} /><SnapshotTime at={data.collectedAt} />
      </div>
      <p className="text-xs leading-relaxed text-text-dim">{t('diagnose.method')}</p>
    </Card>
    <div className="grid items-start gap-4 xl:grid-cols-2">
      <Card className="min-w-0">
        <h2 className="p-4 text-sm font-semibold">{t('diagnose.entry')} · Ingress / HTTPRoute</h2>
        {data.routes.map((r,i) => <div key={i} className="flex flex-wrap items-center justify-between gap-2 border-t border-line px-4 py-3 text-sm">
          <div className="min-w-0">
            <p>{r.kind} · <Target kind={r.kind} name={r.name} ns={ns} /></p>
            <p className="mt-1 break-all font-mono text-xs text-text-dim">{r.host || '*'} {r.path || '/'} → {r.port}</p>
          </div>
          <Result state={r.state}/>
        </div>)}
        {!data.routes.length && <EmptyState>{t(sources.ingress === 'ready' &&
          ['ready','missing'].includes(sources.httpRoutes) ? 'diagnose.noRoute' : 'diagnose.routesUnknown')}</EmptyState>}
      </Card>
      <Card className="min-w-0">
        <div className="space-y-1 p-4">
          <h2 className="break-all text-sm font-semibold">{t('diagnose.ports')} · {data.serviceType} {data.clusterIP}</h2>
          <code className="block break-all text-xs text-text-dim">{data.selector || t('report.noSelector')}</code>
          {data.publishNotReady && <p className="text-xs text-warn">{t('diagnose.publish')}</p>}
        </div>
        {data.ports.map((p,i) => <div key={i} className="space-y-2 border-t border-line px-4 py-3 text-sm">
          <p className="break-all font-mono">{p.name && p.name + ' · '}{p.protocol} {p.port} → {p.target}</p>
          {shown('endpoints') ? <div className="flex flex-wrap gap-2">
            <Badge tone={p.ready ? 'ok' : 'warn'}>{t('diagnose.ready')} {p.ready}</Badge>
            <Badge tone={p.waiting ? 'warn' : 'neutral'}>{t('diagnose.waiting')} {p.waiting}</Badge>
            <Badge tone={p.mismatch ? 'danger' : 'neutral'}>{t('diagnose.badPort')} {p.mismatch}</Badge>
            <Badge>{t('diagnose.unknown')} {p.unverified}</Badge>
          </div> : <p className="text-xs text-warn">{t('report.' + sources.endpoints)}</p>}
          {p.examples?.map((e,j) => <p key={j} className="break-all text-xs">
            <Target ns={ns} kind="EndpointSlice" name={e.slice}/>
            {e.pod && <> · <Target ns={ns} kind="Pod" name={e.pod}/></>}
            <span className="ml-2 text-danger">{t('diagnose.expected', { expected: e.expected || '—', actual: e.actual || '—' })}</span>
          </p>)}
        </div>)}
        {!data.ports.length && <EmptyState>{t('diagnose.noPort')}</EmptyState>}
      </Card>
    </div>
    <Card>
      <div className="flex flex-wrap items-center justify-between gap-2 p-4">
        <h2 className="text-sm font-semibold">EndpointSlice → Pod</h2>
        <p className="text-xs text-text-dim">{t('diagnose.endpointHint')}</p>
      </div>
      <div className="max-h-96 overflow-auto">
        {data.endpoints.map((e,i) => <div key={i} className="grid items-center gap-2 border-t border-line px-4 py-3 text-sm md:grid-cols-[1fr_1fr_1fr_auto]">
          <Target ns={ns} kind="EndpointSlice" name={e.slice}/>
          <code className="break-all text-xs">{e.address}</code>
          {e.pod ? <Target ns={ns} kind="Pod" name={e.pod}/> : <span>—</span>}
          <div><Result state={e.state}/></div>
        </div>)}
        {!data.endpoints.length && <EmptyState>{t(shown('endpoints') ? 'diagnose.noEndpoints' : 'report.' + sources.endpoints)}</EmptyState>}
      </div>
      {!!data.unmatched.length && <div className="flex flex-wrap gap-3 border-t border-line p-4 text-sm">
        <span className="text-warn">{t('diagnose.unmatched')}</span>
        {data.unmatched.map(p => <Target key={p} kind="Pod" name={p} ns={ns}/>)}
      </div>}
      <div className="flex flex-wrap items-center gap-3 border-t border-line p-4 text-sm">
        <span>{t('diagnose.policies')}</span>
        {data.policies.map(p => <Target key={p} kind="NetworkPolicy" name={p} ns={ns}/>)}
        {!data.policies.length && <Badge>{t(shown('policies') ? 'report.noData' : 'report.' + sources.policies)}</Badge>}
        <p className="basis-full text-xs text-text-dim">{t('diagnose.policyHint')}</p>
      </div>
    </Card>
    <Card>
      <div className="space-y-1 p-4">
        <h2 className="text-sm font-semibold">{t('diagnose.flows')}</h2>
        <p className="text-xs text-text-dim">{t('diagnose.flowHint')}</p>
      </div>
      {data.flows.map((f,i) => <div key={i} className="flex flex-wrap items-center gap-3 border-t border-line px-4 py-3 text-sm">
        <span className="break-all">{f.source || '—'} → <Target kind="Pod" ns={ns} name={f.destination}/></span>
        <Badge tone={f.verdict === 'DROPPED' ? 'danger' : 'neutral'}><span className="break-all">{[f.verdict,f.reason].filter(Boolean).join(' · ') || '—'}</span></Badge>
        <span className="ml-auto font-mono">{Number(f.rate.toPrecision(4))} / s</span>
      </div>)}
      {!data.flows.length && <EmptyState>{t('report.' + sources.hubble)} · {t('diagnose.static')}</EmptyState>}
    </Card>
  </>
}

export default function ServiceDiagnosticsPage() {
  const { t } = useTranslation()
  const { clusterId, activeCluster } = useCluster()
  const { namespace = '', name = '' } = useParams()
  const { user } = useAuth()
  const q = useQuery({
    queryKey: ['service-diagnosis', clusterId, namespace, name, user?.id ?? user?.username],
    queryFn: ({ signal }) => networkReport(clusterId,namespace,name,signal),
    enabled: !!clusterId && !!namespace && !!name,
    retry: false,
    gcTime: 0,
  })
  return <div className="space-y-4 pb-16">
    <PageHeader title={t('diagnose.title')} subtitle={[activeCluster?.name || clusterId,namespace,name].filter(Boolean).join(' / ')}
      action={<>
        <Link to={'/topology?namespace=' + encodeURIComponent(namespace)} className="mr-2 text-sm text-cyan hover:underline">{t('topology.title')}</Link>
        {clusterId && <ReportTools name="service" data={q.isSuccess ? q.data : undefined} busy={q.isFetching} refresh={() => q.refetch()} />}
      </>} />
    {!clusterId && <EmptyState>{t('topology.pickCluster')}</EmptyState>}
    <ResourceQueryNotice query={q} />
    {q.isLoading && <EmptyState>{t('common.loading')}</EmptyState>}
    {q.isSuccess && <Path data={q.data} />}
  </div>
}
