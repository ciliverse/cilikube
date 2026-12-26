import { useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router-dom'
import { Play, Pause, Timer } from 'lucide-react'
import { useAuth } from '@/store/auth'
import { useCluster } from '@/store/cluster'
import { listResourcePage } from '@/api/resources'
import { changeResource, resourcePath, type Preview } from '@/api/changes'
import { ChangePreview } from './ChangePreview'
import { Badge, Button, Card, EmptyState } from './ui'
import { PodLogs } from './PodLogs'
import { ResourceQueryNotice } from './ResourceQueryNotice'

function useChildren(namespace: string, resource: string, uid?: string) {
  const { clusterId } = useCluster()
  const { checkPermission, user } = useAuth()
  const query = useQuery({
    queryKey: ['batch-children', clusterId, namespace, resource, uid, user?.id],
    enabled: Boolean(uid && checkPermission(resource, 'read')),
    queryFn: ({ signal }) => listResourcePage({ clusterId, namespace, resource, labels: '', name: '', limit: 500 }, signal),
    refetchInterval: 15000,
    gcTime: 0,
  })
  const rows = query.isSuccess ? query.data.items.filter(item => item.metadata?.namespace === namespace &&
    item.metadata.ownerReferences?.some((r: any) => r.controller && r.uid === uid)) : []
  return { query, rows, capped: query.data?.metadata?.continue }
}

type Action = { path: string; body: unknown; label: string; version: string; result: Preview }
export function CronJobPanel({ cron, refresh }: { cron: any; refresh: () => void }) {
  const { t } = useTranslation()
  const { clusterId } = useCluster()
  const { canMutate, checkPermission } = useAuth()
  const cache = useQueryClient()
  const { namespace, name, uid, resourceVersion } = cron.metadata
  const { spec } = cron
  const [busy, setBusy] = useState(false)
  const [review, setReview] = useState<Action>()
  const [error, setError] = useState('')
  const [selected, setSelected] = useState('')
  const [created, setCreated] = useState('')
  const jobs = useChildren(namespace, 'jobs', uid)
  const current = jobs.rows.find(j => j.metadata.uid === selected)
  const pods = useChildren(namespace, 'pods', current?.metadata.uid)
  const toggle = t(spec.suspend ? 'delivery.resume' : 'delivery.pause')
  const run = t('delivery.run')
  async function change(manual: boolean, action?: Action) {
    if (busy) return
    setBusy(true)
    setError('')
    try {
      if (action) {
        if (resourceVersion !== action.version) throw new Error(t('release.changed'))
        const result = await changeResource<{ name?: string }>(clusterId, action.path, 'put', action.body, false)
        setCreated(result.name || '')
        setReview(undefined)
        void cache.invalidateQueries({ queryKey: ['cronjobs'] })
        void cache.invalidateQueries({ queryKey: ['jobs'] })
        refresh()
        void jobs.query.refetch()
      } else {
        const key = Array.from(crypto.getRandomValues(new Uint8Array(8)), n => n.toString(16).padStart(2, '0')).join('')
        const body = manual ? { uid, version: resourceVersion, key } : { ...cron, spec: { ...spec, suspend: !spec.suspend } }
        const path = resourcePath('cronjobs', namespace, name) + (manual ? '/_run' : '')
        const result = await changeResource<Preview>(clusterId, path, 'put', body, true)
        setReview({ result, path, body, label: manual ? run : toggle, version: resourceVersion })
      }
    } catch (e) {
      setReview(undefined)
      setError((e as Error).message)
      refresh()
      void jobs.query.refetch()
    } finally { setBusy(false) }
  }
  return <Card className="space-y-4 p-4 sm:p-5">
    <div className="flex flex-wrap items-center gap-3">
      <Timer size={18} className="text-cyan" />
      <code className="text-base">{spec.schedule}</code>
      <Badge tone={spec.suspend ? 'warn' : 'ok'}>{t(spec.suspend ? 'delivery.paused' : 'delivery.scheduled')}</Badge>
      <span className="flex-1 text-xs text-text-dim">{spec.timeZone || t('delivery.zone')} · {spec.concurrencyPolicy}</span>
      {canMutate('cronjobs') && <>
        <Button disabled={busy} variant="outline" onClick={() => void change(false)}>{spec.suspend ? <Play size={14}/> : <Pause size={14}/>}{toggle}</Button>
        {canMutate('jobs') && <Button disabled={busy} onClick={() => void change(true)}><Play size={14}/>{run}</Button>}
      </>}
    </div>
    <p className="text-xs text-text-dim">{t('delivery.manualHint')}</p>
    {created && <Link className="block break-all text-sm text-cyan" to={'/jobs/' + namespace + '/' + created}>{t('delivery.created')} · {created} →</Link>}
    {error && <p role="alert" className="text-danger">{error}</p>}
    <h3 className="border-t border-line pt-3 font-semibold">{t('delivery.related')} · {jobs.rows.length}</h3>
    <ResourceQueryNotice query={jobs.query}/>
    {jobs.capped && <p className="text-xs text-warn">{t('delivery.capped')}</p>}
    {!jobs.rows.length && jobs.query.isSuccess && <EmptyState>{t('delivery.empty')}</EmptyState>}
    {jobs.rows.sort((a,b) => Date.parse(b.metadata.creationTimestamp) - Date.parse(a.metadata.creationTimestamp)).map(j => {
      const state = j.status?.conditions?.find((c: any) => ['Complete', 'Failed'].includes(c.type) && c.status === 'True')?.type
      return <div key={j.metadata.uid} className="flex flex-wrap items-center gap-3 text-sm">
        <Link className="min-w-0 flex-1 basis-48 break-all text-cyan" to={'/jobs/' + namespace + '/' + j.metadata.name}>{j.metadata.name}</Link>
        <Badge tone={state === 'Complete' ? 'ok' : state === 'Failed' ? 'danger' : 'neutral'}>{state || t(j.status?.active ? 'ops.state.running' : 'ops.state.pending')}</Badge>
        <span className="text-xs text-text-dim">{new Date(j.metadata.creationTimestamp).toLocaleString()}</span>
        {checkPermission('pods','read') && <Button variant="outline" className="py-1 text-xs" aria-pressed={selected === j.metadata.uid}
          onClick={() => setSelected(selected === j.metadata.uid ? '' : j.metadata.uid)}>{t('release.logs')}</Button>}
      </div>
    })}
    {current && <div className="space-y-2">
      <p className="font-mono text-xs">{current.metadata.name}</p>
      <ResourceQueryNotice query={pods.query}/>
      {pods.capped && <p className="text-xs text-warn">{t('delivery.capped')}</p>}
      {pods.rows.length ? <PodLogs key={selected} namespace={namespace} pods={pods.rows}/> :
        <EmptyState>{pods.query.isLoading ? t('common.loading') : t('release.noPods')}</EmptyState>}
    </div>}
    {review && <ChangePreview target={[clusterId, namespace, name, review.label].join(' / ')} result={review.result} busy={busy}
      label={review.label} onClose={() => setReview(undefined)} onConfirm={() => void change(false, review)} />}
  </Card>
}
