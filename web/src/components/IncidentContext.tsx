import { useQuery } from '@tanstack/react-query'
import { isAxiosError } from 'axios'
import { Link } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { ArrowUpRight, Fingerprint, RefreshCw } from 'lucide-react'
import { apiGet, getClusterId, getToken } from '@/lib/api'
import { incidentAuditLink, incidentResourcePath, resolveIncident, type IncidentObject } from '@/lib/incident'
import { historyLink, type HistoryFilters } from '@/lib/logHistory'
import { useAuth } from '@/store/auth'
import { Badge, Card } from '@/components/ui'

type Props = { clusterId: string; filters: HistoryFilters; at?: string | null; incident?: string | null }

export function IncidentContext({ clusterId, filters, at, incident }: Props) {
  const { t, i18n } = useTranslation()
  const { isAdmin, user, token } = useAuth()
  const { namespace, pod, container, podUid, start, end } = filters
  const owner = useQuery({
    queryKey: ['incident-owners', user?.id, clusterId, namespace, pod, podUid],
    enabled: !!(podUid && pod && namespace),
    gcTime: 0, retry: false, refetchOnMount: 'always', refetchInterval: 30_000,
    queryFn: ({ signal }) => resolveIncident(namespace, pod || '', podUid || '', async (resource, name) => {
      if (clusterId !== getClusterId() || !token || token !== getToken() || signal.aborted) throw new Error('Scope changed')
      const obj = await apiGet<IncidentObject>('/api/v1/namespaces/' + namespace + '/' + resource + '/' + name, { clusterId }, signal)
      if (token !== getToken() || clusterId !== getClusterId()) throw new Error('Scope changed')
      return obj
    }),
  })
  const chain = owner.isSuccess && owner.isFetchedAfterMount ? owner.data.chain : []
  const error = isAxiosError(owner.error) ? owner.error.response?.status : 0
  const state = !podUid ? 'unverified' : owner.isError ?
    error === 403 ? 'denied' : error === 404 ? 'deleted' : 'unavailable' : owner.isFetchedAfterMount && owner.data?.state
  const original = incident && at ? '/alerts?' + new URLSearchParams({
    source: incident.startsWith('am_') ? 'alertmanager' : 'events', targetCluster: clusterId, incident, at,
  }) : ''
  const detached = historyLink(clusterId, { namespace, pod, container }, at || undefined)
  const uidAudit = isAdmin && podUid && incidentAuditLink(clusterId, namespace, podUid, start, end)
  const link = 'inline-flex min-w-0 items-center gap-1 break-all text-xs font-medium text-cyan hover:underline'
  return <Card className="grid min-w-0 gap-2 p-3 text-sm sm:p-4">
    <div className="flex flex-wrap items-center gap-2">
      <Fingerprint size={16} aria-hidden className="text-cyan" />
      <h2 className="font-semibold">{t('incident.title')}</h2>
      {at && <time dateTime={at} className="text-xs text-text-dim">{new Date(at).toLocaleString(i18n.language)}</time>}
      {original && <Link className={link} to={original}>{t('incident.original')}</Link>}
      {podUid && <button type="button" className={link + ' ml-auto'} disabled={owner.isFetching} onClick={() => void owner.refetch()}>
        <RefreshCw size={13} aria-hidden />{t('incident.recheck')}
      </button>}
    </div>
    <div className="flex min-w-0 flex-wrap items-center gap-2 text-xs">
      <span className="break-all">{[namespace, pod, container].filter(Boolean).join(' / ')}</span>
      {podUid && <code className="break-all text-text-dim">UID · {podUid}</code>}
      {uidAudit && <Link className={link} to={uidAudit} target="_blank" rel="noopener noreferrer">{t('incident.podAudit')}<ArrowUpRight size={13} /></Link>}
    </div>
    <p role="status" className={'text-xs ' + (state && state !== 'verified' ? 'text-warn' : 'text-text-dim')}>
      {state ? t('incident.' + state) : t('common.loading')}
    </p>
    {chain.map(ref => {
      const audit = isAdmin && ref.kind !== 'Pod' && incidentAuditLink(clusterId, namespace, ref.uid, start, end)
      return <div key={ref.uid} className="flex min-w-0 flex-wrap items-center gap-2 border-t border-line pt-2">
        <Badge>{ref.kind}</Badge>
        <Link to={incidentResourcePath(namespace, ref) + '?' + new URLSearchParams({ targetCluster: clusterId, evidenceUid: ref.uid })}
          className={link} target="_blank" rel="noopener noreferrer">{ref.name}<ArrowUpRight className="shrink-0" size={13} /></Link>
        {audit && <Link className={link} to={audit} target="_blank" rel="noopener noreferrer">
          {t('incident.workloadAudit', { kind: ref.kind })}<ArrowUpRight size={13} />
        </Link>}
      </div>
    })}
    {detached && <Link replace className={link + ' w-fit'} to={detached}>{t('incident.detach')}</Link>}
  </Card>
}
