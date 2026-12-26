import { useTranslation } from 'react-i18next'
import { Link } from 'react-router-dom'
import { Badge, Card } from './ui'
import { ResourceQueryNotice } from './ResourceQueryNotice'
import type { useWorkload } from '@/hooks/useWorkload'

export function WorkloadWarnings({ work }: { work: ReturnType<typeof useWorkload> }) {
  const { t } = useTranslation()
  return <Card className="min-w-0 space-y-3 p-4">
    <div className="flex flex-wrap items-center justify-between gap-2">
      <h3 className="font-semibold">{t('release.warnings')}</h3>
      <Link to="/alerts" className="text-xs text-cyan">{t('alerts.title')} →</Link>
    </div>
    <p className="text-xs text-text-dim">{t('release.warnScope')}</p>
    <ResourceQueryNotice query={work.events}/>
    {work.events.isPending && t('common.loading')}
    {work.events.isSuccess && !work.alerts.length && <p className="text-sm text-text-dim">{t('alerts.empty')}</p>}
    <div className="max-h-64 space-y-2 overflow-auto">
      {work.alerts.map(e => <div className="space-y-1 break-words border-t border-line pt-2 text-xs" key={e.id}>
        <Badge tone="warn">{e.reason} × {e.count || 1}</Badge> {e.objectKind} / {e.object} · {new Date(e.lastTime).toLocaleString()}
        <p className="break-all text-text-dim">{e.message}</p>
      </div>)}
    </div>
  </Card>
}
