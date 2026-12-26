import { useTranslation } from 'react-i18next'
import { Boxes, CircleCheck, Layers, RotateCw } from 'lucide-react'
import { Badge, Card } from './ui'

export function WorkloadOverview({ obj, resource }: { obj: any; resource: string }) {
  const { t } = useTranslation()
  const { status: st = {}, spec = {}, metadata } = obj
  const daemon = resource === 'daemonsets'
  const desired = daemon ? st.desiredNumberScheduled : (spec.replicas ?? 1)
  const ready = (daemon ? st.numberReady : st.readyReplicas) ?? 0
  const updated = (daemon ? st.updatedNumberScheduled : st.updatedReplicas) ?? 0
  const available = (daemon ? st.numberAvailable : st.availableReplicas) ?? 0
  const observed = st.observedGeneration > 0 && st.observedGeneration >= metadata.generation
  const blocked = observed && !spec.paused && st.conditions?.find((c: any) =>
    (c.type === 'Progressing' && c.status === 'False') || (c.type === 'ReplicaFailure' && c.status === 'True'))
  const current = resource !== 'deployments' || (st.replicas ?? 0) === desired
  const complete = observed && !spec.paused && !blocked && ready === desired && updated === desired && available === desired && current
  const revision = metadata.annotations?.['deployment.kubernetes.io/revision'] || st.updateRevision
  const stats = [
    { label: t('release.replicas'), value: ready + ' / ' + (desired ?? '—'), icon: Boxes },
    { label: t('release.updated'), value: updated, icon: RotateCw },
    { label: t('release.available'), value: available, icon: CircleCheck },
    { label: revision ? t('release.revision') : t('release.generation'), value: revision || metadata.generation, icon: Layers },
  ]
  return <Card className="overflow-hidden">
    <div className="flex flex-wrap items-center gap-2 px-4 pt-4">
      <Badge tone={blocked ? 'danger' : complete ? 'ok' : 'warn'}>{t(spec.paused ? 'release.paused' : blocked ? 'release.blocked' : complete ? 'release.ready' : 'release.waiting')}</Badge>
      {spec.template?.spec?.containers?.map((c: any) => <span className="break-all font-mono text-xs text-text-dim" key={c.name}>{c.name} · {c.image}</span>)}
    </div>
    <div className="grid grid-cols-2 gap-4 p-4 sm:grid-cols-4">
      {stats.map(({ label, value, icon: Icon }) => <div className="min-w-0" key={label}>
        <p className="flex items-center gap-2 text-xs text-text-dim"><Icon size={14}/>{label}</p>
        <p className="mt-1 truncate font-display text-lg font-semibold tabular-nums" title={String(value)}>{value ?? '—'}</p>
      </div>)}
    </div>
    {blocked && <p role="alert" className="break-words px-4 pb-3 text-xs text-danger">
      {[blocked.reason || blocked.type, blocked.message].filter(Boolean).join(' · ')}
    </p>}
    <div className="h-1 bg-mist"><div className={'h-full transition-all ' + (complete ? 'bg-ok' : 'bg-cyan')}
      style={{ width: (desired ? Math.min(100, ready / desired * 100) : complete ? 100 : 0) + '%' }} /></div>
  </Card>
}
