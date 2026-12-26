import { isAxiosError } from 'axios'
import { useTranslation } from 'react-i18next'
import { CircleCheck, CircleHelp, RefreshCw } from 'lucide-react'
import type { UseQueryResult } from '@tanstack/react-query'
import type { ClusterCapabilities } from '@/api/cluster'
import { Badge, Card } from '@/components/ui'

const names: Record<string, string> = {
  metrics: 'Metrics API', ingress: 'IngressClass', gateway: 'GatewayClass',
  storage: 'StorageClass', csi: 'CSI Driver', prometheus: 'Prometheus',
}
export function ClusterChecks({ query }: { query: UseQueryResult<ClusterCapabilities> }) {
  const { t } = useTranslation()
  const data = !query.isError && query.data
  const forbidden = isAxiosError(query.error) && query.error.response?.status === 403
  return (
    <Card className="h-full min-w-0 p-4 sm:p-5">
      <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
        <h2 className="text-base font-semibold">{t('overview.capabilities')}</h2>
        <div className="flex items-center gap-3 text-xs text-text-dim">
          {data && data.collectedAt && t('fleet.collected', { time: new Date(data.collectedAt).toLocaleTimeString() })}
          <button className="flex cursor-pointer items-center gap-1 text-cyan" disabled={query.isFetching} onClick={() => void query.refetch()}>
            <RefreshCw size={13} className={query.isFetching ? 'animate-spin' : ''} />{t('capabilities.recheck')}
          </button>
        </div>
      </div>
      {data && data.checks?.length ? (
        <div className="grid grid-cols-[repeat(auto-fit,minmax(min(100%,16rem),1fr))] gap-2">
          {data.checks.map(({ key, state }) => {
            const ready = state === 'ready'
            const hint = state === 'unconfigured' || state === 'missing' ? key : state
            return (
              <div className="rounded-lg border border-line px-3 py-2.5" key={key}>
                <div className="flex items-center gap-2">
                  {ready ? <CircleCheck size={15} className="text-ok" /> : <CircleHelp size={15} className="text-warn" />}
                  <span className="mr-auto text-sm font-medium">{names[key] || key}</span>
                  <Badge tone={ready ? 'ok' : state === 'unavailable' ? 'danger' : 'warn'}>{t('capabilities.' + state)}</Badge>
                </div>
                {!ready && <p className="mt-1.5 text-xs leading-relaxed text-text-dim">{t('capabilities.hints.' + hint)}</p>}
              </div>
            )
          })}
        </div>
      ) : <p role="status" className="text-sm text-text-dim">{t(query.isLoading ? 'common.loading' :
        forbidden ? 'capabilities.access' : 'capabilities.hints.unavailable')}</p>}
    </Card>
  )
}
