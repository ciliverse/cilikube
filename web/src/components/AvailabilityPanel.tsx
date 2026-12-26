import { useQuery } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { Badge, Button, Card } from '@/components/ui'
import { apiGet } from '@/lib/api'

interface Revision {
  clusterVersion: number
  policyVersion: number
}

interface Availability extends Revision {
  enabled: boolean
  database: string
  instance: string
  collectedAt: string
  consistent: boolean
  ttlSeconds: number
  replicas: (Revision & { id: string; version: string; seenAt: string })[]
  leases: { name: string; owner: string; expiresAt: string; cancelRequested: boolean }[]
}

export function AvailabilityPanel() {
  const { t, i18n } = useTranslation()
  const status = useQuery({
    queryKey: ['replica-status'],
    queryFn: () => apiGet<Availability>('/api/v1/admin/availability'),
    refetchInterval: (q) => q.state.data?.enabled ? 10_000 : false,
    retry: 1,
  })
  const info = status.data
  return (
    <Card className="min-w-0 space-y-3 p-5">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <h2 className="font-display text-lg font-bold">{t('availability.title')}</h2>
        <Button variant="outline" disabled={status.isFetching} onClick={() => void status.refetch()}>
          {t('availability.refresh')}
        </Button>
      </div>
      {status.isError ? <p role="alert" className="text-sm text-danger">{t('availability.unknown')}</p>
        : info && <>
          <div className="flex flex-wrap items-center gap-2 text-sm">
            <Badge tone="neutral">{info.database}</Badge>
            {info.enabled ? <>
              <Badge tone={info.consistent ? 'ok' : 'danger'}>{t(info.consistent ? 'availability.healthy' : 'availability.drift')}</Badge>
              {t('availability.live', { ttl: info.ttlSeconds, n: info.replicas.length })}
            </> : <>
              <Badge tone="neutral">{t('availability.standalone')}</Badge>
              <span className="text-xs text-text-dim">{t('availability.standaloneHint')}</span>
            </>}
          </div>
          {info.enabled && <>
            {info.replicas.length < 2 && <p role="status" className="text-sm text-warn">{t('availability.degraded')}</p>}
            <ul className="grid gap-2 md:grid-cols-2 xl:grid-cols-3">
              {info.replicas.map(r => {
                const fresh = r.clusterVersion === info.clusterVersion && r.policyVersion === info.policyVersion
                const age = Math.max(0, Math.floor((Date.parse(info.collectedAt) - Date.parse(r.seenAt)) / 1000))
                return (
                  <li key={r.id} className="space-y-1 rounded-lg border border-line bg-mist p-3 text-xs">
                    <div className="flex flex-wrap items-center gap-2">
                      <code title={r.id}>{r.id.slice(0, 8)}</code>
                      <span>{r.version}</span>
                      {r.id === info.instance && <Badge tone="accent">{t('availability.current')}</Badge>}
                      {!fresh && <Badge tone="warn">{t('availability.lag')}</Badge>}
                    </div>
                    <p>{t('availability.versions', { cluster: r.clusterVersion, policy: r.policyVersion })}</p>
                    <p className="text-text-dim">{t('availability.seen', { age })}</p>
                  </li>
                )
              })}
            </ul>
            <details className="text-sm">
              <summary className="cursor-pointer py-1 font-medium">{t('availability.leases', { n: info.leases.length })}</summary>
              {!info.leases.length && <p className="text-xs text-text-dim">{t('availability.none')}</p>}
              {info.leases.map(lease => <div key={lease.name} className="flex flex-wrap gap-2 border-t border-line py-2 text-xs">
                <code className="break-all">{lease.name}</code>
                <span title={lease.owner}>{lease.owner.slice(0, 8)}</span>
                <span>{t('availability.expires', { time: new Date(lease.expiresAt).toLocaleString(i18n.language) })}</span>
                {lease.cancelRequested && <Badge tone="warn">{t('availability.cancel')}</Badge>}
              </div>)}
            </details>
            <p className="rounded-lg bg-mist p-3 text-sm">{t('availability.managed')}</p>
          </>}
        </>}
    </Card>
  )
}
