import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router-dom'
import { useQuery } from '@tanstack/react-query'
import { ArrowLeft, CalendarDays, RefreshCw, RotateCcw, Send } from 'lucide-react'
import { apiGet, apiPost } from '@/lib/api'
import { canRetryDelivery, type AuditMaintenance } from '@/lib/auditMaintenance'
import { Badge, Button, Card, EmptyState, PageHeader } from './ui'
import { ConfirmDialog } from './ConfirmDialog'
import { ResourceQueryNotice } from './ResourceQueryNotice'

const counts = ['pending', 'sending', 'retrying', 'sent', 'failed', 'failures'] as const

export function AuditMaintenancePanel({ account, back }: { account: string; back: string }) {
  const { t, i18n } = useTranslation()
  const [selected, setSelected] = useState(0)
  const [busy, setBusy] = useState(false)
  const [receipt, setReceipt] = useState<{ ok: boolean; id: number }>()
  const q = useQuery({
    queryKey: ['audit-maintenance', account], retry: false, gcTime: 0,
    queryFn: ({ signal }) => apiGet<AuditMaintenance>('/api/v1/audit/maintenance', undefined, signal),
  })
  const data = q.isSuccess ? q.data : undefined
  const time = (iso: string) => new Date(iso).toLocaleString(i18n.language)
  const eligible = canRetryDelivery(data, selected)
  const retry = async () => {
    if (!eligible || busy || q.isFetching) return
    setBusy(true)
    setReceipt(undefined)
    try {
      const result = await apiPost<{ auditId: number; queued: boolean }>('/api/v1/audit/deliveries/' + selected + '/retry', { confirm: true })
      setReceipt({ ok: result?.queued === true && result.auditId === selected, id: selected })
    } catch {
      setReceipt({ ok: false, id: selected })
    } finally {
      setSelected(0)
      await q.refetch()
      setBusy(false)
    }
  }
  return <div className="space-y-4 pb-14">
    <PageHeader title={t('auditOps.title')} subtitle={t('auditOps.scope')} action={<>
      <Link className="inline-flex items-center gap-1 px-2 text-sm text-cyan hover:underline" to={back}>
        <ArrowLeft size={15}/>{t('audit.title')}
      </Link>
      <Button variant="outline" className="h-9 px-3" onClick={() => void q.refetch()} disabled={busy || q.isFetching}>
        <RefreshCw size={15} className={q.isFetching ? 'animate-spin' : ''}/>{t('common.refresh')}
      </Button>
    </>} />
    <ResourceQueryNotice query={q}/>
    {q.isLoading && <EmptyState>{t('common.loading')}</EmptyState>}
    {data && !data.database && <Card><EmptyState>{t('auditOps.memory')}</EmptyState></Card>}
    {data?.database && <>
      <Card className="space-y-4 p-4 sm:p-5">
        <div className="flex flex-wrap items-center gap-2">
          <CalendarDays size={17} className="text-cyan"/>
          <h2 className="text-sm font-semibold">{t('auditOps.retention')}</h2>
          <Badge tone={data.autoPrune ? 'warn' : 'neutral'}>{t(data.autoPrune ? 'auditOps.auto' : 'auditOps.manual')}</Badge>
        </div>
        <dl className="grid gap-4 text-sm sm:grid-cols-3">
          <div><dt className="text-xs text-text-dim">{t('adminSettings.auditRetention')}</dt>
            <dd className="mt-1 text-xl font-semibold tabular-nums">{data.cutoff ? data.retentionDays : '—'}</dd></div>
          {(['eligible', 'protected'] as const).map(key => <div key={key}>
            <dt className="text-xs text-text-dim">{t('auditOps.' + key)}</dt>
            <dd className="mt-1 text-xl font-semibold tabular-nums">{data.cutoff ? data[key] : '—'}</dd>
          </div>)}
        </dl>
        <div className="space-y-1 text-xs leading-5 text-text-dim">
          <p>{data.cutoff ? t('auditOps.cutoff', { at: time(data.cutoff) }) : t('auditOps.invalid')}</p>
          <p>{t(data.autoPrune ? 'auditOps.schedule' : 'auditOps.disabled')}</p>
          {data.lastPrune && <p>{t('auditOps.last', { at: time(data.lastPrune), n: data.lastPruned })}</p>}
          {data.pruneError && <p role="alert" className="text-danger">{t('auditOps.pruneError')}</p>}
        </div>
      </Card>
      <Card className="space-y-4 p-4 sm:p-5">
        <div className="flex flex-wrap items-center gap-2">
          <Send size={17} className="text-cyan"/>
          <h2 className="text-sm font-semibold">{t('auditOps.delivery')}</h2>
          <Badge tone={data.enabled ? 'ok' : 'neutral'}>{t(data.enabled ? 'auditOps.on' : 'auditOps.off')}</Badge>
        </div>
        <dl className="grid grid-cols-2 gap-3 sm:grid-cols-3 xl:grid-cols-6">
          {counts.map(key => <div key={key} className="rounded-xl border border-line bg-mist/40 p-3">
            <dt className="text-xs text-text-dim">{t('auditOps.' + key)}</dt>
            <dd className={'mt-1 text-xl font-semibold tabular-nums ' + (key === 'failed' && data.failed ? 'text-danger' : '')}>{data[key]}</dd>
          </div>)}
        </dl>
        <div className="space-y-1 text-xs leading-5 text-text-dim">
          <p>{t('auditOps.attempts', { n: data.attemptLimit })}</p>
          <p>{t('auditOps.envelope')}</p>
          {!!data.paused && <p className="text-warn">{t('auditOps.paused', { n: data.paused })}</p>}
          {data.queueError && <p role="alert" className="text-danger">{t('auditOps.queueError')}</p>}
        </div>
        {receipt && <p role="status" className={receipt.ok ? 'text-sm text-ok' : 'text-sm text-warn'}>
          {t(receipt.ok ? 'auditOps.queued' : 'auditOps.conflict', { id: receipt.id })}
        </p>}
        {!!data.recent.length && <div>
          <h3 className="mb-2 text-xs text-text-dim">{t('auditOps.recent')}</h3>
          {data.recent.map(row => <article key={row.auditId} className="flex flex-wrap items-center justify-between gap-3 border-t border-line py-3 text-sm">
            <div className="flex min-w-0 flex-wrap items-center gap-2">
              <span className="font-semibold">#{row.auditId}</span>
              <Badge tone="warn">{t('auditOps.issue.' + row.issue)}</Badge>
              <span className="text-xs text-text-dim">{t('auditOps.failures')} · {row.failures} · {time(row.updatedAt)}</span>
            </div>
            {canRetryDelivery(data, row.auditId)
              ? <Button variant="outline" className="h-8 px-3 text-xs" disabled={busy || q.isFetching}
                  aria-label={t('auditOps.retry') + ' #' + row.auditId} onClick={() => setSelected(row.auditId)}>
                  <RotateCcw size={14}/>{t('auditOps.retry')}
                </Button>
              : <Badge>{t('auditOps.held')}</Badge>}
          </article>)}
        </div>}
      </Card>
    </>}
    <ConfirmDialog open={!!selected && eligible} onClose={() => { if (!busy) setSelected(0) }} danger={false}
      busy={busy} disabled={q.isFetching} title={t('auditOps.retry')} description={t('auditOps.confirm', { id: selected })}
      cancelLabel={t('common.cancel')} confirmLabel={t('auditOps.retry')} onConfirm={retry} />
  </div>
}
