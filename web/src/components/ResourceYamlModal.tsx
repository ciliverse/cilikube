import { ChangePreview } from '@/components/ChangePreview'
import { useTranslation } from 'react-i18next'
import { useEffect, useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { GitOpsNotice } from '@/components/GitOpsNotice'
import { useYamlEditor } from '@/components/useYamlEditor'
import { Pencil, Save, X } from 'lucide-react'
import {
  getClusterScopedResource,
  getNamespacedResource,
  metaName,
  metaNamespace,
} from '@/api/resources'
import { useAuth } from '@/store/auth'
import { useCluster } from '@/store/cluster'
import { Button, Modal } from '@/components/ui'
import { ResourceDeleteButton } from '@/components/ResourceDeleteButton'
import { ResourceQueryNotice } from '@/components/ResourceQueryNotice'
import { RetainedYaml } from '@/components/RetainedYaml'
import { accessDenied } from '@/lib/api'

type Props = {
  open: boolean
  resource: string
  item: any | null
  namespaced?: boolean
  onClose: () => void
}

export function ResourceYamlModal({ open, resource, item, namespaced = true, onClose }: Props) {
  const { t } = useTranslation()
  const { clusterId } = useCluster()
  const { canMutate, checkPermission } = useAuth()
  const queryClient = useQueryClient()
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState(false)

  const namespace = metaNamespace(item)
  const name = metaName(item)
  const canWrite = canMutate(resource)
  const canRead = checkPermission(resource, 'read')
  const expectedUid = item?.metadata?.uid

  const detailQ = useQuery({
    queryKey: ['resource-detail', clusterId, resource, namespace, name, open && expectedUid],
    refetchOnMount: 'always',
    retry: false,
    gcTime: 0,
    queryFn: () =>
      namespaced
        ? getNamespacedResource(namespace, resource, name)
        : getClusterScopedResource(resource, name),
    enabled: open && canRead && Boolean(name && name !== '-'),
  })

  const current = detailQ.isFetchedAfterMount && detailQ.isSuccess &&
    (!expectedUid || detailQ.data?.metadata?.uid === expectedUid)
  const { editing, draft, setDraft, beginEdit, cancelEdit, saveYaml, preview, closePreview, yamlText, approvalView, conflictView, canApply } =
    useYamlEditor({ clusterId, name, resource, namespace: namespaced ? namespace : undefined, open, live: current ? detailQ.data : undefined, refresh: detailQ.refetch })

  useEffect(() => {
    if (open) {
      setErr('')
    }
  }, [open, clusterId, namespace, name, resource])

  const applyYaml = async (dry: boolean) => {
    setBusy(true)
    setErr('')
    try {
      if (await saveYaml(dry)) void queryClient.invalidateQueries({ queryKey: [resource] })
    } catch (e: any) {
      setErr(e?.message || t('resourcePages.common.operationFailed'))
    } finally {
      setBusy(false)
    }
  }

  const notice = !canRead ? <p role="alert" className="p-4 text-sm text-warn">{t('resourceList.forbidden')}</p>
    : detailQ.isError ? <ResourceQueryNotice query={detailQ} hideStale />
    : !current && detailQ.isFetchedAfterMount ? <p role="alert" className="p-4 text-sm text-warn">{t('resourceList.replaced')}</p>
    : <p role="status" className="p-4 text-sm">{t('common.loading')}</p>
  if (open && (!canRead || !current)) return (
    <Modal open escapeClose={!editing && !busy} title={name} subtitle={resource} onClose={onClose}>
      {notice}
      {canRead && !accessDenied(detailQ.error) && editing && <>
        {conflictView}
        <RetainedYaml draft={draft} cancel={cancelEdit} />
      </>}
    </Modal>
  )

  return (
    <>
      <Modal
        open={open}
        escapeClose={!busy && !editing}
        wide
        title={name}
        subtitle={namespaced ? `${namespace} · ${resource}` : resource}
        onClose={onClose}
      >
        <div className="flex flex-wrap items-center justify-end gap-2 border-b border-line px-4 py-2">
          <Button
            variant="outline"
            className="px-3 py-1.5 text-xs"
            type="button"
            onClick={() => void navigator.clipboard.writeText(editing ? draft : yamlText)}
          >
            {t('common.copy')}
          </Button>
          {canWrite ? (
            editing ? (
              <>
                <Button
                  variant="ghost"
                  className="px-3 py-1.5 text-xs"
                  type="button"
                  disabled={busy}
                  onClick={() => {
                    cancelEdit()
                    setErr('')
                  }}
                >
                  <X className="h-3.5 w-3.5" />
                  {t('resourceList.cancelEdit')}
                </Button>
                <Button
                  variant="primary"
                  className="px-3 py-1.5 text-xs"
                  type="button"
                  disabled={busy || !current || !canApply}
                  onClick={() => void applyYaml(true)}
                >
                  <Save className="h-3.5 w-3.5" />
                  {t('release.preview')}
                </Button>
              </>
            ) : (
              <Button
                variant="outline"
                className="px-3 py-1.5 text-xs"
                type="button"
                disabled={!detailQ.isSuccess || busy}
                onClick={() => { setErr(''); beginEdit() }}
              >
                <Pencil className="h-3.5 w-3.5" />
                {t('common.edit')}
              </Button>
            )
          ) : null}
          <ResourceDeleteButton resource={resource} name={name} namespace={namespaced ? namespace : undefined}
            metadata={detailQ.data?.metadata} disabled={busy || editing} onError={setErr}
            refresh={detailQ.refetch} onDeleted={onClose} />
        </div>
        {err ? (
          <div role="alert" className="border-b border-danger/30 bg-danger/10 px-4 py-2 text-sm text-danger">{err}</div>
        ) : null}
        {current && <GitOpsNotice object={detailQ.data} />}
        {approvalView}
        {conflictView}
        {editing ? (
          <textarea
            autoFocus
            aria-label="YAML"
            className="m-0 h-[min(62vh,55dvh)] min-h-[220px] w-full resize-none border-0 term-surface px-3 py-3 font-mono text-[12px] leading-5 outline-none sm:h-[62vh] sm:min-h-[360px] sm:px-4"
            disabled={busy}
            value={draft}
            spellCheck={false}
            onChange={(e) => setDraft(e.target.value)}
          />
        ) : (
          <pre className="m-0 h-[min(62vh,55dvh)] min-h-[220px] overflow-auto term-surface px-3 py-3 font-mono text-[12px] leading-5 whitespace-pre sm:h-[62vh] sm:min-h-[360px] sm:px-4">
            {yamlText}
          </pre>
        )}
      </Modal>

      <ChangePreview result={canWrite && current ? preview : undefined} target={[clusterId, namespaced ? namespace : undefined, resource, name].filter(Boolean).join(' / ')}
        busy={busy} onClose={closePreview} onConfirm={() => void applyYaml(false)} />
    </>
  )
}
