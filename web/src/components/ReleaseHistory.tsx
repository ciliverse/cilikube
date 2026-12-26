import { useState } from 'react'
import { useLocation } from 'react-router-dom'
import { matchesReview, type ReviewBaseline } from '@/lib/aiEvidence'
import { argoOwner } from '@/lib/insights'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { History as HistoryIcon, Undo2 } from 'lucide-react'
import { apiGet } from '@/lib/api'
import { changeResource, resourcePath, type History, type Preview, type Revision } from '@/api/changes'
import { useAuth } from '@/store/auth'
import { useCluster } from '@/store/cluster'
import { Badge, Button, Card, EmptyState } from './ui'
import { ApprovalNotice, ChangePreview, ChangeTable } from './ChangePreview'
import { ResourceQueryNotice } from './ResourceQueryNotice'

export function ReleaseHistory({ deployment, revisions, refresh }: {
  deployment: any; revisions: Revision[]; refresh: () => void
}) {
  const { t, i18n } = useTranslation()
  const { canMutate } = useAuth()
  const { clusterId } = useCluster()
  const cache = useQueryClient()
  const { name, namespace, uid, resourceVersion } = deployment.metadata
  const location = useLocation()
  const [dismissed, setDismissed] = useState(false)
  const draft: ReviewBaseline | undefined = !dismissed && canMutate('deployments') ? location.state?.aiReview : undefined
  const invalid = draft && (!matchesReview(draft, clusterId, deployment.metadata) || !!argoOwner(deployment))
  const candidates = revisions.filter(r => !r.current && r.number > 0 && r.version && r.uid)
  const path = resourcePath('deployments', namespace, name)
  const [from, setFrom] = useState('')
  const [to, setTo] = useState('')
  const [pending, setPending] = useState(false)
  const [review, setReview] = useState<{ result: Preview; version: string; target: Revision }>()
  const [error, setError] = useState('')
  const [approval, setApproval] = useState('')
  const [generation, setGeneration] = useState(0)
  const target = revisions.find(r => r.uid === to)
  const base = revisions.find(r => r.uid === from)
  const fromLabel = base?.number
  const compare = useQuery({
    queryKey: ['template-diff', clusterId, namespace, uid, deployment.metadata.generation, draft && resourceVersion, from, to, base?.version, target?.version],
    enabled: Boolean(!invalid && target && from !== to),
    queryFn: async ({ signal }) => {
      const data = await apiGet<History>(path + '/_history', { clusterId, from, to }, signal)
      if (data.uid !== uid || (draft && (data.version !== draft.version ||
          !data.revisions.some(r => r.uid === target?.uid && r.version === target?.version && !r.current)))) throw new Error(t('release.changed'))
      return data
    },
  })
  const ready = deployment.status || {}
  const desired = deployment.spec.replicas ?? 1
  const done = ready.observedGeneration >= generation && (ready.updatedReplicas ?? 0) === desired &&
    (ready.replicas ?? 0) === desired && (ready.availableReplicas ?? 0) === desired
  const allowed = !invalid && canMutate('deployments') && !deployment.spec.paused && !deployment.metadata.deletionTimestamp
  const change = async (row: Revision, dry: boolean) => {
    if (!allowed || pending || row.current || !row.number || (draft && (!compare.isSuccess || compare.isFetching || row.uid !== to))) return
    setPending(true)
    setApproval('')
    setError('')
    const version = dry ? resourceVersion : review?.version
    try {
      if (!version || version !== resourceVersion || (!dry && review?.target !== row) ||
        !candidates.some(r => r.uid === row.uid && r.version === row.version && r.number === row.number && r.name === row.name)) throw new Error(t('release.changed'))
      const body = { uid, version, target: { uid: row.uid, version: row.version, name: row.name, number: row.number } }
      if (dry) {
        const result = await changeResource<Preview>(clusterId, path + '/_rollback', 'put', body, true)
        setReview({ result, version, target: row })
      } else {
        const result = await changeResource<{ generation: number; approvalId?: string }>(clusterId, path + '/_rollback', 'put', body, false)
        setReview(undefined)
        setDismissed(true)
        setGeneration(result.generation || 0)
        if (result.approvalId) setApproval(result.approvalId)
        setTo('')
        void cache.invalidateQueries({ queryKey: ['deployments', clusterId] })
        refresh()
      }
    } catch (e) {
      setReview(undefined)
      setError(e instanceof Error ? e.message : t('release.changed'))
      refresh()
    } finally { setPending(false) }
  }
  return <Card className="min-w-0 space-y-4 p-4 sm:p-5">
    <div className="flex flex-wrap items-center justify-between gap-3">
      <h2 className="flex items-center gap-2 font-semibold"><HistoryIcon size={17}/>{t('release.history')}</h2>
      <Button variant="outline" className="py-1.5 text-xs" onClick={refresh}>{t('streams.retry')}</Button>
    </div>
    <p className="text-xs text-text-dim">{t('release.templateHint')}</p>
    {draft && <section className="space-y-3 rounded-lg border border-cyan/30 bg-cyan/5 p-3">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h3 className="text-sm font-semibold">{t('investigation.draft')}</h3>
        <Button variant="ghost" className="px-2 py-1 text-xs" disabled={pending}
          onClick={() => { setDismissed(true); setTo(''); setFrom(''); setReview(undefined) }}>{t('investigation.exit')}</Button>
      </div>
      {invalid ? <p role="alert" className="text-sm text-warn">{t('investigation.stale')}</p> :
        !candidates.length ? <p className="text-sm text-text-dim">{t('investigation.noTarget')}</p> : <>
          <p className="text-xs text-text-dim">{t('investigation.collected', { time: new Date(draft.at).toLocaleString(i18n.language) })}</p>
          <select aria-label={t('investigation.choose')} className="hud-field w-full min-w-0 text-sm" value={to} disabled={pending}
            onChange={e => { setTo(e.target.value); setFrom(''); setError('') }}>
            <option value="">{t('investigation.select')}</option>
            {candidates.map(r => <option key={r.uid} value={r.uid}>#{r.number} · {r.images.join(' · ')}</option>)}
          </select>
        </>}
    </section>}
    {approval && <ApprovalNotice id={approval} />}
    {generation > 0 && <p role="status" className="text-sm text-cyan">{t(deployment.metadata.generation > generation ? 'release.superseded' : done ? 'release.ready' : 'release.waiting')}</p>}
    {error && <p role="alert" className="text-sm text-danger">{error}</p>}
    {!revisions.length && <EmptyState>{t('release.noHistory')}</EmptyState>}
    {!draft && revisions.map(r => <div key={r.uid} className="flex flex-wrap items-center gap-3 border-t border-line pt-3">
      <Badge tone={r.current ? 'ok' : 'neutral'}>#{r.number || '—'} {r.current && t('release.current')}</Badge>
      <div className="min-w-0 flex-1 basis-48">
        <p className="break-all font-mono text-sm">{r.images?.join(' · ')}</p>
        <p className="mt-1 break-all text-xs text-text-dim">{r.name} · {new Date(r.created).toLocaleString(i18n.language)}</p>
      </div>
      <Button className="px-3 py-1.5 text-xs" aria-pressed={to === r.uid} variant="outline" onClick={() => { setTo(r.uid); if (from === r.uid) setFrom('') }}>{t('release.compare')}</Button>
      {canMutate('deployments') && <Button className="px-3 py-1.5 text-xs" variant="outline"
        disabled={pending || !allowed || r.current || r.number < 1} onClick={() => void change(r, true)}>
        <Undo2 size={14}/>{t('release.rollback')}
      </Button>}
    </div>)}
    {!invalid && target && <div className="space-y-3 border-t border-line pt-4">
      {!draft && <label className="flex flex-wrap items-center gap-2 text-sm">{t('release.compare')}
        <select className="hud-field max-w-48" value={from} onChange={e => setFrom(e.target.value)}>
          <option value="">{t('release.current')}</option>
          {revisions.filter(r => r.uid !== to).map(r => <option value={r.uid} key={r.uid}>#{r.number}</option>)}
        </select> → #{target.number}
      </label>}
      <ResourceQueryNotice query={compare} />
      {compare.isPending && t('common.loading')}
      {compare.isSuccess && <ChangeTable rows={compare.data.changes || []} headers={[fromLabel ? '#' + fromLabel : t('release.current'), '#' + target.number]} />}
      {compare.data?.truncated && <p className="text-xs text-warn">{t('release.tooMany')}</p>}
      {draft && compare.isSuccess && <Button disabled={pending || !allowed || compare.isFetching}
        onClick={() => void change(target, true)}><Undo2 size={14}/>{t('investigation.preview', { revision: target.number })}</Button>}
    </div>}
    {review && (invalid || resourceVersion !== review.version ||
      !candidates.some(r => r.uid === review.target.uid && r.version === review.target.version))
      ? <p role="alert" className="text-sm text-warn">{t('release.changed')}</p>
      : review && <ChangePreview target={[clusterId, namespace, name, '#' + review.target.number].join(' / ')} result={review.result}
      label={t('release.confirmRollback')} busy={pending} onClose={() => setReview(undefined)} onConfirm={() => void change(review.target, false)} />}
  </Card>
}
