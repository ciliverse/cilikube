import { useQuery } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router-dom'
import { getDrillEvidence } from '@/api/volumeRecovery'
import type { RecoveryReport, Run } from '@/lib/volumeRecovery'
import { useAuth } from '@/store/auth'
import { ReportTools, SnapshotTime } from './ReportTools'
import { ResourceQueryNotice } from './ResourceQueryNotice'
import { Badge, EmptyState, Modal } from './ui'

export function DrillEvidenceDialog({ report, run, close }: {
  report: RecoveryReport; run: Run; close: () => void
}) {
  const { t, i18n } = useTranslation()
  const { user } = useAuth()
  const q = useQuery({
    queryKey: ['drill-evidence', user?.id ?? user?.username, report.clusterId, report.namespace, run.id, run.uid, run.state],
    queryFn: ({ signal }) => getDrillEvidence(report, run, signal),
    gcTime: 0, retry: false, refetchOnWindowFocus: true,
  })
  const record = q.isSuccess ? q.data : undefined
  const date = (value?: string) => value ? new Date(value).toLocaleString(i18n.language) : '—'
  const result = record?.result
  return <Modal open wide escapeClose onClose={close} title={t('drill.title')} subtitle={run.id}>
    <div className="min-w-0 space-y-4 p-4 text-sm sm:p-5">
      <div className="flex flex-wrap items-center justify-end gap-2">
        <ReportTools data={record} name={'drill-' + run.id} refresh={() => q.refetch()} busy={q.isFetching}/>
      </div>
      <ResourceQueryNotice query={q} hideStale/>
      {q.isLoading && <EmptyState>{t('common.loading')}</EmptyState>}
      {record && <>
        <div className="flex flex-wrap items-center gap-2">
          <Badge tone={record.mode === 'simulated' ? 'warn' : 'accent'}>{t('drill.' + record.mode)}</Badge>
          <Badge tone={record.state === 'passed' ? 'ok' : 'warn'}>{t('recovery.' + record.state)}</Badge>
          {record.uid && <Link className="text-xs text-cyan hover:underline"
            to={'/audit?' + new URLSearchParams({ cluster_id: record.clusterId, object_uid: record.uid })}>{t('delivery.audit')}</Link>}
        </div>
        <dl className="grid gap-3 break-all rounded-lg border border-line p-3 sm:grid-cols-2">
          {[
            [t('drill.source'), [record.clusterId, record.namespace, record.claim].join(' / '), record.claimUid],
            [t('drill.backup'), [record.velero, record.backup].join(' / '), record.backupUid],
            [t('drill.destination'), record.target + ' / ' + record.storageClass, record.uid],
            [t('drill.times'), date(record.sampleAt) + ' → ' + date(record.backupCompletedAt)],
            [t('drill.started'), date(record.createdAt)], [t('drill.checked'), date(result?.verifiedAt)],
          ].map(([label, value, uid]) => <div key={label} className="min-w-0">
            <dt className="text-xs text-text-dim">{label}</dt><dd>{value}</dd>
            {uid && <dd className="font-mono text-xs text-text-dim">{uid}</dd>}
          </div>)}
        </dl>
        {result && <div className="space-y-2">
          <div className="flex flex-wrap gap-2">
            <Badge tone={result.checksumOK ? 'ok' : 'danger'}>{t('recovery.checksum')} {result.checksumOK ? '✓' : '✕'}</Badge>
            <Badge tone={result.readWriteOK ? 'ok' : 'danger'}>{t('recovery.rw')} {result.readWriteOK ? '✓' : '✕'}</Badge>
            <Badge tone={result.appReady ? 'ok' : 'danger'}>{t('recovery.ready')} {result.appReady ? '✓' : '✕'}</Badge>
          </div>
          <div className="grid gap-2 sm:grid-cols-2">
            {(['rpo', 'rto'] as const).map(key => {
              const met = key === 'rpo' ? result.rpoMet : result.rtoMet
              return <div key={key} className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-line p-3 tabular-nums">
                <span>{key.toUpperCase()} {key === 'rpo' ? result.rpoSeconds : result.rtoSeconds}s / {key === 'rpo' ? record.rpoLimit : record.rtoLimit}s</span>
                <Badge tone={met ? 'ok' : 'warn'}>{t(met == null ? 'drill.unverified' : met ? 'drill.met' : 'drill.missed')}</Badge>
              </div>
            })}
          </div>
          <p className="text-xs text-text-dim">{t('recovery.timeHelp')}</p>
        </div>}
        <section className="space-y-2">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <h3 className="font-semibold">{t('drill.inventory')}</h3>
            <SnapshotTime at={record.collectedAt}/>
          </div>
          <p className="text-xs leading-5 text-text-dim">{t('drill.scope')}</p>
          {record.inventory.map(row => <div key={row.kind} className="flex flex-wrap items-center justify-between gap-2 border-t border-line pt-2">
            <div className="min-w-0 flex-1 basis-44 break-all">
              <div>{row.kind} · {row.name || '—'}</div>
              <div className="font-mono text-xs text-text-dim">{row.uid || '—'}</div>
            </div>
            <Badge tone={row.state === 'changed' ? 'danger' : ['absent', 'present'].includes(row.state) ? 'neutral' : 'warn'}>{t('drill.' + row.state)}</Badge>
          </div>)}
          <p className="text-xs">{t('drill.policy')} · {record.reclaimPolicy || '—'}</p>
        </section>
        <p className="break-words text-xs leading-5 text-warn">{t('drill.unchecked')} · {record.unchecked.map(key => t('drill.' + key)).join(' / ')}</p>
      </>}
    </div>
  </Modal>
}
