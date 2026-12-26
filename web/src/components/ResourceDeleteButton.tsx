import { useLayoutEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { useQueryClient } from '@tanstack/react-query'
import { isAxiosError } from 'axios'
import { Trash2 } from 'lucide-react'
import { deleteIfCurrent } from '@/api/resources'
import { getClusterId, getToken } from '@/lib/api'
import { reviewedDelete, sameDeleteTarget, type DeleteMetadata, type DeleteTarget } from '@/lib/resourceDelete'
import { useAuth } from '@/store/auth'
import { useCluster } from '@/store/cluster'
import { ResourceDialog } from './ResourceDialog'
import { Button } from './ui'

type Props = {
  resource: string
  name: string
  namespace?: string
  metadata?: DeleteMetadata
  disabled: boolean
  onError: (message: string) => void
  onDeleted: () => void
  refresh: () => void
}

export function ResourceDeleteButton({ resource, namespace, name, metadata, disabled, onDeleted, onError, refresh }: Props) {
  const { t } = useTranslation()
  const { clusterId, activeCluster } = useCluster()
  const { canDelete, token } = useAuth()
  const queries = useQueryClient()
  const [pending, setPending] = useState<DeleteTarget>()
  const [typed, setTyped] = useState('')
  const [busy, setBusy] = useState(false)
  const sending = useRef(false)
  const mounted = useRef(false)
  useLayoutEffect(() => {
    mounted.current = true
    return () => { mounted.current = false }
  }, [])

  if (!canDelete(resource) || resource === 'namespaces') return null
  const current = reviewedDelete(clusterId, resource, namespace, name, metadata)
  const changed = pending && !sameDeleteTarget(pending, current)
  const ready = pending && !changed && !disabled && !busy && typed === pending.name

  async function confirm() {
    if (!pending || !ready || sending.current) return
    if (!token || token !== getToken() || pending.clusterId !== getClusterId()) {
      setPending(undefined)
      onError(t('resourceList.deleteChanged'))
      return
    }
    sending.current = true
    setBusy(true)
    try {
      await deleteIfCurrent(pending)
    } catch (error) {
      if (!mounted.current) return
      const status = isAxiosError(error) ? error.response?.status : undefined
      onError(status === 409 ? t('resourceList.deleteChanged')
        : status === 403 ? t('resourceList.deleteDenied')
        : status === 404 || status === 405 ? t('resourceList.deleteUnavailable')
        : t('resourceList.deleteUnconfirmed'))
      // Re-read for review. An uncertain outcome must never trigger another delete.
      refresh()
      return
    } finally {
      sending.current = false
      setBusy(false)
      setPending(undefined)
    }
    void queries.invalidateQueries({ queryKey: [pending.resource, pending.clusterId] })
    if (mounted.current) onDeleted()
  }

  return <>
    <Button type="button" variant="danger" className="resource-delete-button px-3 py-1.5 text-xs" aria-haspopup="dialog"
      disabled={disabled || !current || busy} title={!current ? t('resourceList.deleteMissing') : undefined}
      onClick={() => { onError(''); setTyped(''); setPending(current) }}>
      <Trash2 className="size-3.5" />{t('common.delete')}
    </Button>
    {pending && <ResourceDialog title={t('resourceList.deleteTitle')} busy={busy} onClose={() => setPending(undefined)}>
      <div className="space-y-3 overflow-auto p-4 text-sm leading-5 [overflow-wrap:anywhere]">
        <p>{t('resourceList.deleteWarning', { resource: pending.resource, name: [pending.namespace, pending.name].filter(Boolean).join('/') })}</p>
        <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-3 gap-y-1 rounded-lg border border-line bg-mist p-3 text-xs">
          <dt className="text-text-dim">{t('nav.cluster')}</dt>
          <dd>{activeCluster?.id === pending.clusterId && activeCluster.name !== pending.clusterId && activeCluster.name + ' · '}{pending.clusterId}</dd>
          <dt className="text-text-dim">UID</dt><dd className="font-mono">{pending.uid}</dd>
          <dt className="text-text-dim">{t('resourceList.deleteVersion')}</dt><dd className="font-mono">{pending.resourceVersion}</dd>
        </dl>
        {changed ? <p role="alert" className="text-warn">{t('resourceList.deleteChanged')}</p> :
          <label className="block">
            {t('resourceList.deleteType')}
            <bdi className="mt-1 block select-all font-mono text-xs font-medium">{pending.name}</bdi>
            <input data-initial-focus className="hud-field mt-2 w-full text-base sm:text-sm" spellCheck={false}
              disabled={busy} autoComplete="off" value={typed} onChange={event => setTyped(event.target.value)} />
          </label>}
      </div>
      <div className="flex shrink-0 flex-wrap justify-end gap-2 border-t border-line p-3">
        <Button type="button" variant="outline" disabled={busy} className="min-h-9 px-3" onClick={() => setPending(undefined)}>
          {t('common.cancel')}
        </Button>
        <Button type="button" variant="danger" className="resource-delete-button min-h-9 px-3" disabled={!ready} onClick={() => void confirm()}>
          {busy ? t('common.loading') : t('resourceList.deletePermanently')}
        </Button>
      </div>
    </ResourceDialog>}
  </>
}
