import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { isAxiosError } from 'axios'
import { Plus, RotateCw } from 'lucide-react'
import { useAuth } from '@/store/auth'
import { Badge, Button, Card, EmptyState, Input, PageHeader } from '@/components/ui'
import { ConfirmDialog } from '@/components/ConfirmDialog'
import { RolloutForm } from '@/components/provision/RolloutForm'
import { RolloutHistory, RolloutProgress, RolloutState } from '@/components/provision/RolloutProgress'
import { actOnRollout, getRollout, listRollouts } from '@/api/rollouts'
import { rolloutActions, type Operation, type Rollout } from '@/lib/rollouts'

function RolloutControls({ row, refresh }: { row: Rollout; refresh: () => Promise<void> }) {
  const { t } = useTranslation()
  const [pending, setPending] = useState<Operation>()
  const [confirmation, setConfirmation] = useState('')
  const [ack, setAck] = useState(false)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const expected = row.name + '@' + row.targetVersion
  const next = row.batch + (pending === 'advance' ? 1 : 0)
  const targets = row.targets.filter(c => c.batch === next).map(c => c.name).join(' · ')
  async function apply(operation: Operation) {
    if (busy) return
    setBusy(true)
    setError('')
    try {
      await actOnRollout(row, operation, confirmation)
    } catch (e) {
      setError(isAxiosError(e) && e.response?.status === 409 ? 'conflict' : 'failed')
    } finally {
      setPending(undefined)
      await refresh()
      setBusy(false)
    }
  }
  function request(operation: Operation) {
    setAck(false)
    setConfirmation('')
    if (operation === 'cancel' || (!row.simulation && operation !== 'pause')) setPending(operation)
    else void apply(operation)
  }
  return <div className="space-y-2">
    <div className="flex flex-wrap gap-2">
      {rolloutActions(row).map(op => <Button key={op} onClick={() => request(op)} disabled={busy}
        variant={op === 'cancel' ? 'outline' : row.simulation || op === 'pause' ? 'primary' : 'danger'}>
        {t('rollouts.' + op)}
      </Button>)}
    </div>
    {row.pauseRequested && <p role="status" className="text-warn">{t('rollouts.pausing')}</p>}
    {error && <p role="alert" className="text-danger">{t('rollouts.' + error)}</p>}
    {pending && <ConfirmDialog open busy={busy} onClose={() => !busy && setPending(undefined)}
      title={t('rollouts.' + pending)} disabled={pending !== 'cancel' && (!ack || confirmation !== expected)}
      onConfirm={() => apply(pending)} description={pending === 'cancel' ? <p>{t('rollouts.cancelHint')}</p> :
        <div className="space-y-3">
          <p className="text-danger">{t('rollouts.confirmHint')}</p>
          <p className="break-all">{t('rollouts.batch', { n: next })} · {targets} → v{row.targetVersion}</p>
          <label className="flex gap-2">
            <input className="shrink-0" type="checkbox" checked={ack} onChange={e => setAck(e.target.checked)} />
            {t('rollouts.ack')}
          </label>
          <label className="block space-y-2"><span className="break-all">{t('delivery.type', { value: expected })}</span>
            <Input value={confirmation} autoComplete="off" spellCheck={false} onChange={e => setConfirmation(e.target.value)} />
          </label>
        </div>} />}
  </div>
}

export function UpgradeRolloutsPage() {
  const { user, isAdmin } = useAuth()
  const { t } = useTranslation()
  const qc = useQueryClient()
  const [selected, setSelected] = useState('')
  const [creating, setCreating] = useState(false)
  const list = useQuery({
    queryKey: ['rollouts', user?.id], queryFn: ({ signal }) => listRollouts(signal),
    enabled: isAdmin, retry: 1, refetchInterval: 15_000,
  })
  const rows = list.isSuccess ? list.data : []
  const id = selected || rows[0]?.id || ''
  const detail = useQuery({
    queryKey: ['rollout', user?.id, id], queryFn: ({ signal }) => getRollout(id, 0, signal),
    enabled: isAdmin && !!id && !creating, retry: 1,
    refetchInterval: q => {
      const row = q.state.data?.rollout
      return row?.status === 'running' ? (row.simulation ? 700 : 3500) : 12_000
    },
  })
  if (!isAdmin) return <EmptyState>{t('resourceList.forbidden')}</EmptyState>
  const refresh = async () => {
    await Promise.all([list.refetch(), id && detail.refetch(), qc.invalidateQueries({ queryKey: ['rollout-sources'] })])
  }
  const showForm = creating || (list.isSuccess && !id)
  const row = detail.isSuccess ? detail.data.rollout : undefined
  const batches = row ? Array.from({ length: row.batches }, (_, i) => {
    const targets = row.targets.filter(c => c.batch === i + 1)
    return targets.length > 0 && targets.every(c => c.status === 'healthy')
  }) : []
  const completed = batches.filter(Boolean).length
  return <div className="grid min-w-0 gap-4 text-sm">
    <PageHeader title={t('rollouts.title')} subtitle={t('rollouts.subtitle')}
      action={<>
        <Button variant="outline" disabled={list.isFetching || detail.isFetching} onClick={() => void refresh()}>
          <RotateCw size={15} aria-hidden />{t('common.refresh')}
        </Button>
        {!showForm && <Button onClick={() => setCreating(true)}><Plus size={15} />{t('rollouts.new')}</Button>}
      </>} />
    {(list.isError || (!showForm && detail.isError)) && <p role="alert" className="text-danger">{t('rollouts.failed')}</p>}
    {showForm ? <RolloutForm userId={user?.id} onSave={saved => {
      setSelected(saved.id)
      setCreating(false)
      void list.refetch()
    }} onClose={id ? () => setCreating(false) : undefined} /> : <>
      {!!rows.length && <label className="grid min-w-0 gap-1.5 sm:grid-cols-[auto_minmax(0,1fr)] sm:items-center sm:gap-3">
        <span className="text-text-dim">{t('rollouts.select')}</span>
        <select className="hud-field min-w-0 max-w-full" value={id} onChange={e => setSelected(e.target.value)}>
          {(row && !rows.some(item => item.id === id) ? [row, ...rows] : rows).map(item => {
            const r = item.id === id && row ? row : item
            return <option key={r.id} value={r.id}>{t(r.simulation ? 'rollouts.sim' : 'rollouts.live')} · {r.name} · v{r.targetVersion} · {t('rollouts.' + r.status)} · {r.id.slice(0, 8)}</option>
          })}
        </select>
      </label>}
      {(list.isLoading || detail.isLoading) && <p role="status">{t('common.loading')}</p>}
      {row && detail.isSuccess && <div className="grid min-w-0 gap-4">
        <Card className="grid min-w-0 gap-3 p-4 sm:p-5">
          <div className="flex flex-wrap items-center gap-2">
            <Badge tone={row.simulation ? 'accent' : 'danger'}>{t(row.simulation ? 'rollouts.sim' : 'rollouts.live')}</Badge>
            <h2 className="break-all text-base font-semibold">{row.name}</h2>
            <span className="font-mono text-text-dim">v{row.targetVersion}</span>
            <RolloutState status={row.status} />
          </div>
          <div className="flex flex-wrap gap-1.5" role="progressbar" aria-label={t('rollouts.progress')}
            aria-valuemin={0} aria-valuemax={batches.length} aria-valuenow={completed}
            aria-valuetext={t('rollouts.completed', { n: completed, total: batches.length })}>
            {batches.map((healthy, i) => <span key={i} className={'h-1 min-w-3 flex-1 rounded-full ' +
              (healthy ? 'bg-ok' :
                i + 1 === row.batch ? row.status === 'paused' ? 'bg-warn' : 'bg-cyan' : 'bg-line')} />)}
          </div>
          <p className="text-text-dim">{t('rollouts.summary', { n: row.batch, total: row.batches, score: row.minScore, coverage: row.minCoverage, seconds: row.stableSeconds })}</p>
          {row.simulation && <p className="text-xs text-text-dim">{t('rollouts.scenario_' + row.scenario)} · {t('rollouts.simHint')}</p>}
          <div aria-live="polite">
            {row.reason && <p className="text-warn">{t('rollouts.reason_' + row.reason)}</p>}
            {row.status === 'review' && <p className="text-cyan">{t('rollouts.reviewHint')}</p>}
          </div>
          <RolloutControls key={row.id + '-' + row.revision} row={row} refresh={refresh} />
        </Card>
        <RolloutProgress row={row} />
        <RolloutHistory key={row.id} detail={detail.data} />
      </div>}
    </>}
  </div>
}
