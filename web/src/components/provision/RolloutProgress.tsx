import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { useQuery } from '@tanstack/react-query'
import { CheckCircle2, Circle, CirclePause } from 'lucide-react'
import { Badge, Button, Card } from '@/components/ui'
import { getRollout } from '@/api/rollouts'
import type { Rollout, RolloutDetail, RolloutGate } from '@/lib/rollouts'

export function RolloutState({ status }: { status: string }) {
  const { t } = useTranslation()
  const tone = ['succeeded', 'healthy'].includes(status) ? 'ok' : status === 'failed' ? 'danger'
    : ['paused', 'review'].includes(status) ? 'warn' : ['running', 'observing', 'upgrading', 'checking'].includes(status) ? 'accent' : 'neutral'
  return <Badge tone={tone}>{t(status === 'failed' ? 'rollouts.targetFailed' : 'rollouts.' + status, { defaultValue: status })}</Badge>
}

function GateSummary({ gate }: { gate: RolloutGate }) {
  const { t, i18n } = useTranslation()
  const label = (key: string) => t(['rollouts.check_' + key, 'inspect.' + key], { defaultValue: key })
  return <div className="grid min-w-0 gap-1 rounded-lg bg-mist p-3 text-xs leading-5">
    <div className="flex flex-wrap justify-between gap-1">
      <strong>{t('rollouts.' + gate.phase)} {gate.version && '· v' + gate.version}</strong>
      <time className="text-text-dim" dateTime={gate.at}>{new Date(gate.at).toLocaleString(i18n.language)}</time>
    </div>
    <p>{t('rollouts.metrics', { score: gate.score, coverage: gate.coverage, samples: gate.samples, nodes: gate.nodes })}</p>
    {gate.backupAt && <span className="text-text-dim">etcd · {new Date(gate.backupAt).toLocaleString(i18n.language)}</span>}
    {!!gate.blocked?.length && <p className="text-danger">{t('inspect.blocked')} · {gate.blocked.map(label).join(' / ')}</p>}
    {!!gate.warnings?.length && <p className="text-warn">{t('inspect.warn')} · {gate.warnings.map(label).join(' / ')}</p>}
    {!!gate.unknown?.length && <p className="text-text-dim">{t('inspect.unknown')} · {gate.unknown.map(label).join(' / ')}</p>}
  </div>
}

export function RolloutProgress({ row }: { row: Rollout }) {
  const { t } = useTranslation()
  return <div className="grid min-w-0 gap-3">
    {Array.from({ length: row.batches }, (_, i) => {
      const batch = i + 1
      const targets = row.targets.filter(target => target.batch === batch)
      const complete = targets.filter(target => target.status === 'healthy').length
      const active = batch === row.batch
      const Icon = complete === targets.length ? CheckCircle2 : active && row.status === 'paused' ? CirclePause : Circle
      return <Card key={batch} className={'min-w-0 p-4 ' + (active ? 'border-cyan/50' : '')}>
        <div className="mb-2 flex flex-wrap items-center gap-2 text-sm">
          <Icon size={16} className={complete === targets.length ? 'text-ok' : active ? 'text-cyan' : 'text-text-dim'} />
          <h3 className="font-semibold">{i ? t('rollouts.batch', { n: batch }) : t('rollouts.pilot')}</h3>
          <span className="text-xs text-text-dim">{t('rollouts.passed', { n: complete, total: targets.length })}</span>
        </div>
        {targets.map(item => <div key={item.planId} className="grid min-w-0 gap-2 border-t border-line py-3 last:pb-0">
          <div className="flex min-w-0 flex-wrap items-center gap-2 text-sm">
            <strong className="break-all font-medium">{item.name}</strong>
            <span className="break-all text-xs text-text-dim">{item.environment || '—'} · v{item.version} → v{row.targetVersion}</span>
            {item.attempts > 0 && <span className="text-xs text-text-dim">{t('rollouts.attempt', { n: item.attempts })}</span>}
            <RolloutState status={item.status} />
          </div>
          {(item.preflight || item.health) && <div className="grid min-w-0 gap-2 lg:grid-cols-2">
            {item.preflight && <GateSummary gate={item.preflight} />}
            {item.health && <GateSummary gate={item.health} />}
          </div>}
        </div>)}
      </Card>
    })}
  </div>
}

export function RolloutHistory({ detail }: { detail: RolloutDetail }) {
  const { t, i18n } = useTranslation()
  const [before, setBefore] = useState(0)
  const row = detail.rollout
  const older = useQuery({
    queryKey: ['rollout-history', row.id, before],
    queryFn: ({ signal }) => getRollout(row.id, before, signal),
    enabled: before > 0,
  })
  const data = before ? older.data : detail
  return <Card className="min-w-0 p-4">
    <details>
      <summary className="cursor-pointer text-sm font-semibold">{t('rollouts.history')}</summary>
      <ol className="mt-3 max-h-96 overflow-y-auto text-xs">
        {data?.events.map(event => <li className="space-y-1 border-t border-line py-2" key={event.id}>
          <div className="flex flex-wrap gap-x-3 gap-y-1">
            <time className="text-text-dim" dateTime={event.at}>{new Date(event.at).toLocaleString(i18n.language)}</time>
            <span>{t('rollouts.batch', { n: event.batch })}</span>
            <span className="break-all font-medium">{row.targets.find(x => x.planId === event.planId)?.name}</span>
            <span>{t('rollouts.' + event.kind, { defaultValue: event.kind })}</span>
            <span className="text-text-dim">{event.actor ? t('rollouts.actor', { n: event.actor }) : t('rollouts.system')}</span>
          </div>
          {event.gate && <details>
            <summary className="cursor-pointer text-cyan">{t('rollouts.evidence')}</summary>
            <GateSummary gate={event.gate} />
          </details>}
        </li>)}
      </ol>
      {older.isError && <p className="text-danger">{t('rollouts.failed')}</p>}
      <div className="mt-2 flex flex-wrap gap-2">
        {data?.more && <Button variant="outline" onClick={() => setBefore(data.events.at(-1)?.id ?? 0)}>{t('rollouts.older')}</Button>}
        {before > 0 && <Button variant="ghost" onClick={() => setBefore(0)}>{t('rollouts.latest')}</Button>}
      </div>
    </details>
  </Card>
}
