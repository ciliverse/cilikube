import { useState } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { load as yamlLoad, JSON_SCHEMA } from 'js-yaml'
import { changeResource, resourcePath, type Preview } from '@/api/changes'
import { useCluster } from '@/store/cluster'
import { useTranslation } from 'react-i18next'
import { yamlTemplate } from '@/lib/yamlTemplates'
import { useAuth } from '@/store/auth'
import { useNamespace } from '@/store/namespace'
import { Button, Modal } from '@/components/ui'
import { ChangePreview } from '@/components/ChangePreview'

type Props = {
  resource: string
  namespaced?: boolean
  onClose: () => void
}

export function ResourceCreateModal({ resource, namespaced = true, onClose }: Props) {
  const { t } = useTranslation()
  const { clusterId } = useCluster()
  const { namespace } = useNamespace()
  const { canMutate } = useAuth()
  const queryClient = useQueryClient()
  const createNs = namespace || 'default'
  // The list mounts a new editor for each open and target. Initialize the
  // draft before the first paint so immediate typing or Escape is safe.
  const [template] = useState(() => yamlTemplate(resource, namespaced ? createNs : undefined))
  const [draft, setDraft] = useState(template)
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState(false)
  const [review, setReview] = useState<{ result: Preview; target: string; key: string; draft: string }>()
  const key = JSON.stringify([clusterId, resource, namespace, namespaced])

  const canWrite = canMutate(resource)
  const preview = review?.key === key && draft === review.draft ? review : undefined
  const create = async (dry: boolean) => {
    if (!canWrite || (!dry && !preview)) return
    setBusy(true)
    setErr('')
    try {
      let parsed: any
      try { parsed = yamlLoad(draft, { schema: JSON_SCHEMA }) } catch { throw new Error(t('release.invalid')) }
      if (!parsed?.metadata?.name) throw new Error(t('resourceList.requireName'))
      if (namespaced) parsed.metadata.namespace ||= createNs
      const ns = parsed.metadata.namespace
      if (namespaced ? typeof ns !== 'string' || !/^[a-z0-9][-a-z0-9]*$/.test(ns) : Boolean(ns)) throw new Error(t('resourceList.invalidScope'))
      const result = await changeResource<Preview>(clusterId, resourcePath(resource, ns), 'post', parsed, dry)
      if (dry) {
        setReview({ result, key, draft, target: [clusterId, ns, resource, parsed.metadata.name].filter(Boolean).join(' / ') })
        return
      }
      void queryClient.invalidateQueries({ queryKey: [resource] })
      setReview(undefined)
      onClose()
    } catch (e: any) {
      setErr(e?.message || t('resourcePages.common.operationFailed'))
      setReview(undefined)
    } finally {
      setBusy(false)
    }
  }

  return (
    <>
      <Modal
        open
        escapeClose={!busy && !preview && draft === template}
        wide
        title={t('common.create') + ' · ' + resource}
        subtitle={namespaced ? t('common.namespace') + ' · ' + createNs : t('resourceList.clusterScoped')}
        onClose={() => !busy && onClose()}
      >
        <div className="flex flex-col">
          {err ? (
            <div className="border-b border-danger/30 bg-danger/10 px-4 py-2 text-sm text-danger">
              {err}
            </div>
          ) : null}
          <div className="flex justify-end gap-2 border-b border-line px-4 py-2">
            <Button variant="ghost" className="px-3 py-1.5 text-xs" type="button" disabled={busy} onClick={onClose}>
              {t('common.cancel')}
            </Button>
            <Button
              variant="primary"
              className="px-3 py-1.5 text-xs"
              type="button"
              disabled={!canWrite || busy}
              onClick={() => void create(true)}
            >
              {t('release.preview')}
            </Button>
          </div>
          <textarea
            aria-label="YAML"
            className="m-0 h-[55vh] w-full resize-none term-surface px-4 py-3 font-mono text-[12px] outline-none"
            disabled={busy} value={draft}
            onChange={(e) => setDraft(e.target.value)}
            spellCheck={false}
          />
        </div>
      </Modal>
      <ChangePreview result={preview?.result} target={preview?.target || ''} busy={busy}
        onClose={() => setReview(undefined)} onConfirm={() => void create(false)} label={t('common.create')} />
    </>
  )
}
