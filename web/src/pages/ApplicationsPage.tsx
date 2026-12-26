import { ApplicationWizard } from '@/components/ApplicationWizard'
import { useAuth } from '@/store/auth'
import { useState } from 'react'
import { useWorkload } from '@/hooks/useWorkload'
import { WorkloadWarnings } from '@/components/WorkloadWarnings'
import { WorkloadOverview } from '@/components/WorkloadOverview'
import { getNamespacedResource } from '@/api/resources'
import type { ApplicationRef } from '@/api/application'
import { hidePreviousResults } from '@/lib/api'
import { ResourceQueryNotice } from '@/components/ResourceQueryNotice'
import { Link, useParams } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { useQuery } from '@tanstack/react-query'
import { getApplication, listApplications } from '@/api/application'
import { useCluster } from '@/store/cluster'
import { ALL_NAMESPACES, useNamespace } from '@/store/namespace'
import { Badge, Button, Card, EmptyState, PageHeader } from '@/components/ui'
import { HudTable, HudTableScroll } from '@/components/HudTableScroll'

export function ApplicationsPage() {
  const { t } = useTranslation()
  const { clusterId } = useCluster()
  const { namespace } = useNamespace()
  const { canMutate } = useAuth()
  const [creating, setCreating] = useState(false)
  const q = useQuery({
    queryKey: ['applications', clusterId, namespace],
    queryFn: () => listApplications(namespace === ALL_NAMESPACES ? undefined : namespace),
    enabled: Boolean(clusterId),
  })
  const items = hidePreviousResults(q.error) ? [] : q.data || []

  return (
    <div className="space-y-5">
      <PageHeader title={t('applications.title')} subtitle={t('applications.subtitle')}
        action={clusterId && <>
          <Link className="mr-2 text-sm text-cyan hover:underline" to="/gitops">{t('gitops.title')}</Link>
          {canMutate('deployments') && canMutate('services') && <Button onClick={() => setCreating(true)}>{t('delivery.create')}</Button>}
        </>} />
      {creating && <ApplicationWizard key={clusterId + '/' + namespace} close={() => setCreating(false)} />}
      <ResourceQueryNotice query={q} />
      <HudTableScroll>
        <HudTable>
          <thead>
            <tr>
              <th>{t('common.name')}</th>
              <th>{t('common.namespace')}</th>
              <th>{t('common.status')}</th>
              <th>{t('applications.replicas')}</th>
              <th>{t('applications.images')}</th>
              <th>{t('common.actions')}</th>
            </tr>
          </thead>
          <tbody>
            {items.map((a) => (
              <tr key={`${a.namespace}/${a.name}`}>
                <td>
                  <Link className="font-semibold text-cyan hover:underline" to={`/applications/${a.namespace}/${a.name}`}>
                    {a.name}
                  </Link>
                </td>
                <td>{a.namespace}</td>
                <td>
                  <Badge tone={a.status === 'healthy' ? 'ok' : a.status === 'unhealthy' ? 'danger' : 'warn'}>{a.status}</Badge>
                </td>
                <td>
                  {a.readyReplicas}/{a.replicas}
                </td>
                <td className="max-w-[20rem] truncate font-mono text-xs">{(a.images || []).join(', ') || '—'}</td>
                <td className="flex flex-wrap gap-2">
                  <Link className="text-xs text-cyan hover:underline" to={`/topology?namespace=${a.namespace}`}>
                    {t('nav.topology')}
                  </Link>
                  <Link
                    className="text-xs text-cyan hover:underline"
                    to={`/ai?q=${encodeURIComponent(`investigate app ${a.name} in ${a.namespace}`)}`}
                  >
                    {t('nav.ai')}
                  </Link>
                </td>
              </tr>
            ))}
            {q.isSuccess && !items.length ? (
              <tr>
                <td colSpan={6}>
                  <EmptyState>{t('applications.empty')}</EmptyState>
                </td>
              </tr>
            ) : null}
          </tbody>
        </HudTable>
      </HudTableScroll>
    </div>
  )
}

export function ApplicationDetailPage() {
  const { t } = useTranslation()
  const { namespace = '', name = '' } = useParams()
  const { clusterId } = useCluster()
  const q = useQuery({
    queryKey: ['application', clusterId, namespace, name],
    queryFn: () => getApplication(namespace, name),
    enabled: Boolean(clusterId && namespace && name),
  })
  const [choice, setChoice] = useState('')
  const a = q.data

  if (q.isLoading) return <div className="text-sm text-text-dim">{t('common.loading')}</div>
  if (q.isError) return <ResourceQueryNotice query={q} />
  if (!a) return <EmptyState>{t('applications.empty')}</EmptyState>

  const selected = a.deployments?.find(r => r.name === choice) || a.deployments?.[0]
  const section = (title: string, kind: string, refs: ApplicationRef[]) => (
    <Card className="space-y-2 p-4">
      <h3 className="font-display text-sm tracking-[0.12em]">{title}</h3>
      {refs.length ? (
        <ul className="space-y-1 text-sm">
          {refs.map((r) => (
            <li key={r.name} className="flex flex-wrap items-center gap-2 break-all">
              <Link className="text-cyan hover:underline" to={`/${kind}/${a.namespace}/${r.name}`}>
                {r.name}
              </Link>
              {r.revision && <Badge tone="accent">#{r.revision}</Badge>}
              {r.via && <span className="text-xs text-text-dim">{t('release.' + r.via)}</span>}
            </li>
          ))}
        </ul>
      ) : (
        <p className="text-xs text-text-dim">—</p>
      )}
    </Card>
  )

  return (
    <div className="space-y-5">
      <PageHeader
        title={a.name}
        subtitle={`${a.namespace} · ${a.readyReplicas}/${a.replicas} · ${(a.images || []).join(', ')}`}
        action={
          <div className="flex flex-wrap gap-3">
            <Link className="text-sm text-cyan hover:underline" to="/applications">
              {t('common.back')}
            </Link>
            <Link className="text-sm text-cyan hover:underline" to={`/topology?namespace=${a.namespace}`}>
              {t('nav.topology')}
            </Link>
            <Link
              className="text-sm text-cyan hover:underline"
              to={`/ai?q=${encodeURIComponent(`investigate app ${a.name} in ${a.namespace}`)}`}
            >
              {t('nav.ai')}
            </Link>
          </div>
        }
      />
      {a.reason ? <p className="text-sm text-text-dim">{a.reason}</p> : null}
      {selected && <div className="space-y-3">
        <label className="flex flex-wrap items-center gap-2 text-sm">{t('release.workload')}
          <select className="hud-field min-w-0 max-w-sm" value={selected.name} onChange={e => setChoice(e.target.value)}>
            {a.deployments.map(r => <option key={r.name} value={r.name}>{r.name}</option>)}
          </select>
        </label>
        <ApplicationWorkload key={[clusterId, namespace, selected.name].join('/')} namespace={namespace} name={selected.name}/>
      </div>}
      <h2 className="text-sm font-semibold">{t('release.relations')}</h2>
      <div className="grid gap-3 md:grid-cols-3">
        {section(t('nav.deployments'), 'deployments', a.deployments || [])}
        {section(t('nav.services'), 'services', a.services || [])}
        {section(t('nav.ingress'), 'ingresses', a.ingresses || [])}
      </div>
    </div>
  )
}

function ApplicationWorkload({ namespace, name }: { namespace: string; name: string }) {
  const { t } = useTranslation()
  const { clusterId } = useCluster()
  const detail = useQuery({
    queryKey: ['detail', clusterId, 'deployments', namespace, name],
    queryFn: () => getNamespacedResource(namespace, 'deployments', name),
    refetchInterval: 15000,
  })
  const work = useWorkload(detail.data, 'deployments', detail.isSuccess, true)
  if (detail.isError) return <ResourceQueryNotice query={detail} />
  if (!detail.data) return <EmptyState>{t('common.loading')}</EmptyState>
  return <>
    <WorkloadOverview resource="deployments" obj={detail.data} />
    <nav className="flex flex-wrap gap-2">
      {['history', 'metrics', 'events', 'logs', 'related'].map(tab =>
        <Link key={tab} className="rounded-lg border border-line bg-panel-solid px-3 py-2 text-sm text-cyan hover:border-cyan"
          to={`/deployments/${namespace}/${name}?tab=${tab}&targetCluster=${encodeURIComponent(clusterId)}`}>
          {t('release.' + tab)} ↗
        </Link>)}
    </nav>
    <ResourceQueryNotice query={work.history} />
    <ResourceQueryNotice query={work.podQuery} />
    {work.podQuery.data?.metadata?.continue && <p className="text-xs text-warn">{t('release.capped')}</p>}
    <WorkloadWarnings work={work}/>
  </>
}
