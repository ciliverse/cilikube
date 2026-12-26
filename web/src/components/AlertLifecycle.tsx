import { useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { isAxiosError } from 'axios'
import { useAuth } from '@/store/auth'
import { apiGet, apiPost } from '@/lib/api'
import { Badge } from '@/components/ui'
import { ConfirmDialog } from '@/components/ConfirmDialog'
import { ResourceQueryNotice } from '@/components/ResourceQueryNotice'

export type StoredAlert = {
  id: string; title: string; description: string; timestamp: string; level: string; email_status?: string
  version: number; clusterId?: string; resolved?: boolean; acknowledgedBy?: string; silencedUntil?: string
  webhookStatus?: string; attempts?: number; fingerprint?: string
  startsAt?: string; namespace?: string; pod?: string; podUid?: string; container?: string
}

type Action = 'acknowledge' | 'silence' | 'unsilence' | 'resolved'
type Change = { id: number; action: Action | 'firing'; actor: string; at: string }

export function AlertLifecycle({ alert }: { alert: StoredAlert }) {
  const { t, i18n } = useTranslation()
  const { user, isAdmin } = useAuth()
  const client = useQueryClient()
  const [expanded, setExpanded] = useState(false)
  const [confirmation, setConfirmation] = useState<{ action: Action; version: number }>()
  const scope = alert.clusterId ? { source: 'alertmanager', clusterId: alert.clusterId } : { source: 'platform', clusterId: '' }
  const silenced = !!alert.silencedUntil && Date.parse(alert.silencedUntil) > Date.now()
  const history = useQuery({
    queryKey: ['alert-history', user?.id ?? user?.username, scope.clusterId, alert.id, alert.version],
    queryFn: ({ signal }) => apiGet<Change[]>('/api/v1/monitoring/alert-history', { ...scope, id: alert.id }, signal),
    enabled: expanded, retry: false,
  })
  const mutation = useMutation({
    mutationFn: (body: { action: Action; version: number }) =>
      apiPost('/api/v1/admin/alerts/' + encodeURIComponent(alert.id) + '/actions?' + new URLSearchParams(scope), body),
    onSettled: async () => {
      setConfirmation(undefined)
      await Promise.all(['alert-inbox', 'monitoring-alerts'].map(key => client.invalidateQueries({ queryKey: [key] })))
    },
  })
  const actions: Action[] = []
  if (isAdmin && !alert.resolved) {
    if (!alert.acknowledgedBy) actions.push('acknowledge')
    actions.push(silenced ? 'unsilence' : 'silence')
    if (!alert.clusterId) actions.push('resolved')
  }
  return (
    <div className="space-y-2 text-xs text-text-dim">
      <div className="flex flex-wrap items-center gap-2">
        <Badge tone={alert.resolved ? 'ok' : 'warn'}>{t(alert.resolved ? 'alerts.resolved' : 'alerts.active')}</Badge>
        {alert.acknowledgedBy && <span>{t('alerts.acknowledged', { actor: alert.acknowledgedBy })}</span>}
        {silenced && <span>{t('alerts.until', { time: new Date(alert.silencedUntil!).toLocaleString(i18n.language) })}</span>}
        {alert.webhookStatus && <span>Webhook · {t('alerts.' + alert.webhookStatus)} ({alert.attempts || 0})</span>}
      </div>
      <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
        {actions.map(action => <button type="button" key={action} disabled={mutation.isPending}
          onClick={() => setConfirmation({ action, version: alert.version })} className="cursor-pointer text-cyan hover:underline">
          {t('alerts.actions.' + action)}
        </button>)}
        <button type="button" aria-expanded={expanded} onClick={() => setExpanded(!expanded)}
          className="cursor-pointer hover:text-cyan">{t('alerts.history')}</button>
      </div>
      {mutation.isError && <p role="alert" className="text-danger">{t(isAxiosError(mutation.error) &&
        mutation.error.response?.status === 409 ? 'alerts.conflict' : 'alerts.actionFailed')}</p>}
      {expanded && <div className="space-y-2 rounded-lg border border-line p-3">
        {alert.fingerprint && <p className="break-all font-mono">{alert.fingerprint}</p>}
        <ResourceQueryNotice query={{ ...history, dataUpdatedAt: 0 }} />
        {history.isLoading && t('common.loading')}
        {history.isSuccess && history.data.map(change => <div key={change.id} className="flex flex-wrap gap-x-3 gap-y-1">
          <time>{new Date(change.at).toLocaleString(i18n.language)}</time>
          <span className="font-medium text-text">{t('alerts.changes.' + change.action)}</span>
          <span>{change.actor}</span>
        </div>)}
      </div>}
      {confirmation && <ConfirmDialog open title={t('alerts.actions.' + confirmation.action)}
        description={<><p className="break-all font-medium">{alert.title}</p><p>{t('alerts.confirm.' + confirmation.action)}</p></>}
        busy={mutation.isPending} danger={confirmation.action === 'resolved'}
        confirmLabel={t('alerts.actions.' + confirmation.action)} cancelLabel={t('common.cancel')}
        onClose={() => setConfirmation(undefined)} onConfirm={() => mutation.mutate(confirmation)} />}
    </div>
  )
}
