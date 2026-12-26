import { useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { dump } from 'js-yaml'
import { changeHelm, getRelease, type HelmChange, type HelmRelease, type HelmReview } from '@/api/helm'
import { useCluster } from '@/store/cluster'
import { useAuth } from '@/store/auth'
import { Badge, Button, Input, Modal } from './ui'
import { ChangeTable } from './ChangePreview'
import { ResourceQueryNotice } from './ResourceQueryNotice'

export function HelmReleaseDialog({ release, close }: { release: HelmRelease; close: () => void }) {
  const { t } = useTranslation()
  const { clusterId, activeCluster } = useCluster()
  const { canEdit } = useAuth()
  const cache = useQueryClient()
  const [chart, setChart] = useState('')
  const [version, setVersion] = useState('')
  const [values, setValues] = useState('')
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const [review, setReview] = useState<{ input: HelmChange; result: HelmReview }>()
  const q = useQuery({
    queryKey: ['helm-detail', clusterId, release.namespace, release.name],
    queryFn: ({ signal }) => getRelease(clusterId, release, signal),
    refetchInterval: query => busy || query.state.data?.busy ? 5000 : 15000,
    gcTime: 0,
  })
  const current = q.data?.history[0]
  const locked = busy || q.data?.busy || !q.isSuccess || current?.status.startsWith('pending')
  async function submit(input: HelmChange, dry: boolean) {
    if (locked || !canEdit || current?.revision !== input.current) return
    setBusy(true)
    setErr('')
    try {
      const result = await changeHelm(clusterId, release, input, dry)
      if (dry) setReview({ input, result })
      else { setReview(undefined); setValues('') }
    } catch (e) {
      setReview(undefined)
      setErr((e as Error).message)
    } finally {
      setBusy(false)
      if (dry) void q.refetch()
      else {
        void cache.invalidateQueries({ queryKey: ['helm-releases', clusterId] })
        void q.refetch()
      }
    }
  }
  return <Modal open wide title={release.name} subtitle={[activeCluster?.name || clusterId, release.namespace, 'Helm'].join(' / ')} onClose={close}>
    <div className="space-y-4 p-4 sm:p-6">
      <ResourceQueryNotice query={q} />
      {err && <p role="alert" className="text-sm text-danger">{err}</p>}
      {(busy || q.data?.busy) && <p role="status" className="text-sm text-cyan">{t('delivery.wait')}</p>}
      {q.isLoading && t('common.loading')}
      {current && q.isSuccess && <>
        <div className="flex flex-wrap items-center gap-3">
          <Badge tone={current.status === 'deployed' ? 'ok' : 'warn'}>{current.status}</Badge>
          <span className="font-mono text-sm">#{current.revision} · {current.chart}</span>
          <Button className="ml-auto py-1 text-xs" variant="outline" onClick={() => void q.refetch()}>{t('streams.retry')}</Button>
        </div>
        {review ? <div className="space-y-4">
          <h3 className="font-semibold">{review.input.revision ? t('delivery.compare') + ' #' + review.input.revision : t('delivery.dry')}</h3>
          <p className="text-xs text-text-dim">{t('delivery.diff')}</p>
          <ChangeTable rows={review.result.changes} headers={[t('release.current'), t('delivery.target')]} />
          {current.revision !== review.input.current && <p className="text-warn">{t('release.changed')}</p>}
          <div className="flex justify-end gap-3">
            <Button variant="ghost" disabled={busy} onClick={() => setReview(undefined)}>{t('common.back')}</Button>
            <Button disabled={locked || current.revision !== review.input.current} onClick={() => void submit(review.input, false)}>
              {t(review.input.revision ? 'release.confirmRollback' : 'delivery.upgrade')}
            </Button>
          </div>
        </div> : <div className="grid gap-5 lg:grid-cols-2">
          <div className="min-w-0 space-y-3">
            <h3 className="text-sm font-semibold">{t('delivery.history')}</h3>
            <div className="max-h-64 overflow-auto">
              {q.data.history.map(row => <div key={row.revision} className="flex flex-wrap items-center gap-2 border-b border-line py-2 text-xs">
                <span>#{row.revision}</span>
                <div className="min-w-0 flex-1 basis-36">
                  <p className="break-all font-mono">{row.chart} · {row.status}</p>
                  <p className="text-text-dim">{row.updated}</p>
                </div>
                {canEdit && row.revision < current.revision && <Button variant="outline" className="py-1 text-xs" disabled={locked}
                  onClick={() => void submit({ current: current.revision, revision: row.revision }, true)}>{t('delivery.compare')}</Button>}
              </div>)}
            </div>
            <h3 className="text-sm font-semibold">{t('delivery.masked')}</h3>
            <pre className="max-h-52 overflow-auto rounded-lg bg-mist p-3 text-xs">{dump(q.data.values, { noRefs: true })}</pre>
          </div>
          {canEdit && <fieldset disabled={locked} className="min-w-0 space-y-3 rounded-xl border border-line p-4">
            <h3 className="text-sm font-semibold">{t('delivery.plan')}</h3>
            <label className="grid gap-1 text-xs">{t('delivery.chart')}<Input value={chart} placeholder="repo/chart" onChange={e => setChart(e.target.value)} /></label>
            <label className="grid gap-1 text-xs">{t('delivery.version')}<Input value={version} placeholder="1.2.3" onChange={e => setVersion(e.target.value)} /></label>
            <label className="grid gap-1 text-xs">{t('delivery.override')}
              <textarea className="term-surface min-h-28 w-full rounded p-3 font-mono" spellCheck={false} value={values} placeholder="replicaCount: 3" onChange={e => setValues(e.target.value)} />
            </label>
            <Button disabled={!chart.trim() || !version.trim()} onClick={() => void submit({
              current: current.revision, chart: chart.trim(), version: version.trim(), values,
            }, true)}>{t('delivery.dry')}</Button>
          </fieldset>}
        </div>}
      </>}
    </div>
  </Modal>
}
