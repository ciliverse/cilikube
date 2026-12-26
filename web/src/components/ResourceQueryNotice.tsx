import { isAxiosError } from 'axios'
import type { UseQueryResult } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui'
import { FavoritePageError } from '@/lib/resourceView'
import { formatAbsoluteTime } from '@/lib/time'

type QueryState = Pick<UseQueryResult, 'error' | 'dataUpdatedAt' | 'isFetching' | 'refetch'>

export function ResourceQueryNotice({ query, hideStale }: { query: QueryState; hideStale?: boolean }) {
  const { t } = useTranslation()
  const { error, dataUpdatedAt, isFetching, refetch } = query
  if (!error) return null
  const status = isAxiosError(error) ? error.response?.status : undefined
  const timeout = isAxiosError(error) && ['ECONNABORTED', 'ETIMEDOUT'].includes(error.code || '')
  const reason = error instanceof FavoritePageError ? 'favoriteError'
    : status === 403 ? 'forbidden'
    : status === 404 ? 'notFound'
    : status === 410 ? 'expiredSearch'
    : status === 429 ? 'rateLimit'
    : status === 502 || status === 503 ? 'unavailable'
    : timeout || status === 504 || status === 408 ? 'timeout'
    : 'failed'

  return (
    <div role="alert" className="my-2 flex shrink-0 items-center justify-between gap-3 rounded border border-danger/30 bg-danger/5 px-3 py-2 text-sm">
      <div className="min-w-0">
        <p className="text-danger">{t(`resourceList.${reason}`)}</p>
        {reason === 'failed' && error.message ? (
          <p className="max-h-20 overflow-auto break-words text-xs text-text-dim">{error.message}</p>
        ) : null}
        {!hideStale && dataUpdatedAt > 0 && status !== 403 && status !== 404 ? (
          <p className="text-xs text-text-dim">
            {t('resourceList.stale', { time: formatAbsoluteTime(dataUpdatedAt) })}
          </p>
        ) : null}
      </div>
      <Button type="button" variant="outline" disabled={isFetching} onClick={() => void refetch()}>
        {isFetching ? t('common.loading') : t('resourceList.retry')}
      </Button>
    </div>
  )
}
