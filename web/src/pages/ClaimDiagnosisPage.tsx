import { useState, type ReactNode } from 'react'
import { useQuery } from '@tanstack/react-query'
import { isAxiosError } from 'axios'
import { Link, useParams, useSearchParams } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { AlertTriangle, ArrowDownRight, Camera, Database, HardDrive, Server, Waypoints } from 'lucide-react'
import { diagnoseClaim } from '@/api/claimDiagnosis'
import type { ClaimDiagnosis, SnapshotOutcome } from '@/lib/claimDiagnosis'
import { useAuth } from '@/store/auth'
import { useCluster } from '@/store/cluster'
import { ResourceQueryNotice } from '@/components/ResourceQueryNotice'
import { ReportRows, ReportTools, SnapshotTime, SourceBadges } from '@/components/ReportTools'
import { SnapshotForm } from '@/components/SnapshotForm'
import { Badge, Card, EmptyState, PageHeader } from '@/components/ui'

function resourceLink(data: ClaimDiagnosis, resource: string, name: string, uid?: string) {
  const query = new URLSearchParams({ targetCluster: data.clusterId })
  if (uid) query.set('evidenceUid', uid)
  return <Link className="break-all font-medium text-cyan hover:underline" to={'/' + resource + '/' + encodeURIComponent(name) + '?' + query}>{name}</Link>
}

function Step({ icon, title, name, children }: { icon: ReactNode; title: string; name: ReactNode; children: ReactNode }) {
  return <div className="min-w-0 p-4">
    <p className="flex items-center gap-2 text-xs text-text-dim">{icon}{title}</p>
    <div className="my-2 break-all text-base font-medium">{name}</div>
    <div className="flex flex-wrap items-center gap-2 break-all text-xs text-text-dim">{children}</div>
  </div>
}

function Binding({ data }: { data: ClaimDiagnosis }) {
  const { t } = useTranslation()
  const full = data.snapshotState !== 'restricted'
  return <Card>
    <div className="grid min-w-0 divide-y divide-line sm:grid-cols-2 sm:divide-x xl:grid-cols-4 xl:divide-y-0">
      <Step icon={<Database size={16}/>} title="PersistentVolumeClaim"
        name={resourceLink(data, 'persistentvolumeclaims/' + data.namespace, data.name, data.uid)}>
        <Badge tone={data.phase === 'Bound' ? 'ok' : 'warn'}>{data.phase || '—'}</Badge>
        <span>{data.namespace}</span>
      </Step>
      <Step icon={<HardDrive size={16}/>} title="PersistentVolume"
        name={data.volume ? resourceLink(data, 'persistentvolumes', data.volume.name, data.volume.uid) : '—'}>
        {data.reclaim && <Badge>{data.reclaim}</Badge>}{data.driver || '—'}
      </Step>
      <Step icon={<Waypoints size={16}/>} title="StorageClass"
        name={data.class && full ? resourceLink(data, 'storageclasses', data.class) : data.class || '—'}>
        <span>{data.bindingMode || '—'}</span>
        {data.expandable != null && <Badge>{t(data.expandable ? 'claim.expandable' : 'claim.fixed')}</Badge>}
      </Step>
      <Step icon={<ArrowDownRight size={16}/>} title={t('claim.capacity')}
        name={(data.capacity || '—') + ' / ' + (data.requested || '—')}>
        <Badge tone={data.expansion === 'settled' ? 'ok' : data.expansion === 'failed' ? 'danger' : 'warn'}>
          {t('claim.expansion.' + data.expansion)}
        </Badge>
      </Step>
    </div>
    {!!data.checks.length && <ul className="space-y-2 border-t border-line p-4 text-sm">
      {data.checks.map(key => <li key={key} className="flex gap-2">
        <AlertTriangle size={15} className="mt-0.5 shrink-0 text-warn"/>{t('claim.check.' + key)}
      </li>)}
    </ul>}
  </Card>
}

function Connections({ data }: { data: ClaimDiagnosis }) {
  const { t } = useTranslation()
  return <Card className="min-w-0">
    <div className="flex flex-wrap items-center gap-2 border-b border-line p-4">
      <Server size={17} className="text-cyan"/>
      <h2 className="text-sm font-semibold">{t('claim.connections')}</h2>
      <Badge>{data.consumers.length} Pod</Badge>
    </div>
    <div className="py-2">
      {!data.consumers.length && <EmptyState>{t(data.sources.pods === 'ready' ? 'claim.noPods' : 'claim.noEvidence')}</EmptyState>}
      <ReportRows rows={data.consumers}>{pod => <article key={pod.uid} className="flex flex-wrap items-center justify-between gap-2 border-b border-line px-4 py-3 text-sm last:border-0">
        <div className="min-w-0">
          {resourceLink(data, 'pods/' + data.namespace, pod.name, pod.uid)}
          {pod.node && <div className="mt-1 text-xs text-text-dim">Node · {resourceLink(data, 'nodes', pod.node)}</div>}
        </div>
        <div className="flex flex-wrap items-center gap-1">
          {pod.readOnly && <Badge>{t('claim.readOnly')}</Badge>}
          <Badge tone={pod.ready ? 'ok' : 'warn'}>{pod.phase || '—'} · {t(pod.ready ? 'claim.ready' : 'claim.notReady')}</Badge>
        </div>
      </article>}</ReportRows>
    </div>
    {data.sources.attachments && <div className="space-y-2 border-t border-line py-3">
      <h3 className="px-4 text-xs text-text-dim">VolumeAttachment · {t('claim.attachedBy')}</h3>
      {!data.attachments.length && <p className="px-4 text-xs text-text-dim">{t('claim.noEvidence')}</p>}
      <ReportRows rows={data.attachments}>{row => <div className="flex flex-wrap items-center justify-between gap-2 px-4 text-sm" key={row.node}>
        {resourceLink(data, 'nodes', row.node)}
        <Badge tone={row.error ? 'danger' : row.attached ? 'ok' : 'warn'}>
          {t(row.error ? 'claim.attachError' : row.attached ? 'claim.attached' : 'claim.detached')}
        </Badge>
      </div>}</ReportRows>
    </div>}
  </Card>
}

function Snapshots({ data, busy, refresh }: { data: ClaimDiagnosis; busy: boolean; refresh: () => void }) {
  const { t, i18n } = useTranslation()
  const [receipt, setReceipt] = useState<{ name: string; outcome: SnapshotOutcome }>()
  const ready = data.snapshotState === 'ready'
  return <Card className="min-w-0">
    <div className="space-y-2 p-4">
      <div className="flex flex-wrap items-center gap-2">
        <Camera size={17} className="text-cyan"/>
        <h2 className="text-sm font-semibold">{t('claim.snapshots')}</h2>
        <Badge>{data.snapshots.length}</Badge>
      </div>
      <p className="text-xs leading-5 text-text-dim">{t('claim.support.' + data.snapshotState)}</p>
      {ready && !data.canCreate && <p className="text-xs text-warn">{t('claim.denied')}</p>}
      {receipt && <p className={'break-all text-sm ' + (receipt.outcome === 'submitted' ? 'text-ok' : 'text-warn')} role="status">
        {t('claim.' + receipt.outcome, { name: receipt.name })}
      </p>}
    </div>
    {ready && data.canCreate && <SnapshotForm data={data} refreshing={busy}
      key={[data.version, data.volume?.version, ...data.classes.map(c => c.uid + '/' + c.version)].join('/')}
      complete={(name, outcome) => { setReceipt({ name, outcome }); refresh() }} />}
    {!!data.snapshots.length && <div className="border-t border-line py-2">
      <ReportRows rows={data.snapshots} limit={8}>{row => <article key={row.name} className="flex flex-wrap items-center justify-between gap-2 border-b border-line px-4 py-3 text-sm last:border-0">
        <div className="min-w-0">
          <h3 className="break-all font-medium">{row.name}</h3>
          <p className="mt-1 break-all text-xs text-text-dim">{row.class || '—'} · {row.createdAt ? new Date(row.createdAt).toLocaleString(i18n.language) : '—'}</p>
        </div>
        <div className="flex flex-wrap gap-1">
          <Badge>{t(row.uidMatched ? 'claim.uidMatch' : 'claim.nameMatch')}</Badge>
          <Badge tone={row.state === 'ready' ? 'ok' : row.state === 'failed' ? 'danger' : 'warn'}>{t('claim.state.' + row.state)}</Badge>
        </div>
      </article>}</ReportRows>
    </div>}
  </Card>
}

export default function ClaimDiagnosisPage() {
  const { t } = useTranslation()
  const { user, isAdmin } = useAuth()
  const { clusterId, activeCluster, clusterError, switching } = useCluster()
  const { namespace = '', name = '' } = useParams()
  const [query] = useSearchParams()
  const uid = query.get('evidenceUid')
  const account = user?.id ?? user?.username
  const q = useQuery({
    queryKey: ['claim-diagnosis', clusterId, namespace, name, uid, account],
    queryFn: ({ signal }) => diagnoseClaim(clusterId, namespace, name, uid, signal),
    enabled: !!activeCluster && !clusterError && !switching,
    retry: false, gcTime: 0, refetchOnWindowFocus: false,
  })
  const data = q.isEnabled && q.isSuccess ? q.data : undefined
  const refresh = () => q.refetch()
  return <div className="space-y-4 pb-14">
    <PageHeader title={t('claim.title')} subtitle={[activeCluster?.name, namespace, name].filter(Boolean).join(' / ')}
      action={<>
        <Link className="text-xs text-cyan hover:underline" to="/persistentvolumeclaims">{t('release.list')}</Link>
        {isAdmin && data && <Link className="text-xs text-cyan hover:underline"
          to={'/audit?' + new URLSearchParams({ cluster_id: clusterId, object_uid: data.uid })}>{t('delivery.audit')}</Link>}
        <ReportTools name="claim" data={data} busy={q.isFetching || !q.isEnabled} refresh={refresh} />
      </>} />
    {isAxiosError(q.error) && q.error.response?.status === 409
      ? <p role="alert" className="text-sm text-warn">{t('claim.changed')}</p> : <ResourceQueryNotice query={q}/>}
    {!q.isEnabled && !switching && <EmptyState>{t(clusterError ? 'resourceList.failed' : 'topology.pickCluster')}</EmptyState>}
    {(switching || q.isLoading) && <EmptyState>{t('common.loading')}</EmptyState>}
    {data && <>
      <Binding data={data}/>
      <div className="grid items-start gap-4 lg:grid-cols-[minmax(0,2fr)_minmax(0,3fr)]">
        <Connections data={data} />
        <Snapshots data={data} key={[account, clusterId, data.uid].join('/')} busy={q.isFetching} refresh={refresh}/>
      </div>
      <div className="space-y-2">
        <SnapshotTime at={data.collectedAt}/>
        <SourceBadges sources={data.sources}/>
      </div>
    </>}
  </div>
}
