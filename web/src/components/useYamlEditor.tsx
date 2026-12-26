import { ApprovalNotice } from './ChangePreview'
import { useEffect, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { dump, load, JSON_SCHEMA } from 'js-yaml'
import { isAxiosError } from 'axios'
import { getClusterId } from '@/lib/api'
import { changeResource, resourcePath, type Preview } from '@/api/changes'

function clean(obj: any) {
  const copy = structuredClone(obj)
  if (copy?.metadata) delete copy.metadata.managedFields
  return copy
}

type Conflict = {
  reason: 'changed' | 'recreated' | 'deleted' | 'unavailable'
  latest?: any
  submitted: any
}

// Only compare plain JSON values. Sensitive fields use opaque equality markers.
function changes(base: any, live: any, draft: any, secret: boolean) {
  const rows: string[][] = []
  function visit(path: string, values: any[]) {
    if (values.every(v => v === values[0])) return
    if (values.every(v => v === undefined || (v !== null && typeof v === 'object'))) {
      const keys = new Set(values.flatMap(v => Object.keys(v || {})))
      if (keys.size) {
        for (const k of keys) visit(path ? path + '.' + k : k, values.map(v => v?.[k]))
        return
      }
    }
    const raw = values.map(v => JSON.stringify(v))
    if (raw.every(v => v === raw[0])) return
    const mask = secret || values.some(v => v !== null && typeof v === 'object') || /token|password|credential|secret|private|key|annotations|env\.|\.args|\.command|binaryData|^data\.|httpHeaders/i.test(path)
    rows.push([path, ...raw.map(v => v === undefined ? '—' : mask ? '••• ' + (raw.indexOf(v) + 1) : v)])
  }
  visit('', [base, live, draft])
  return rows
}

type Options = {
  clusterId: string
  namespace?: string
  resource: string
  name: string
  open?: boolean
  live: any
  refresh: () => Promise<{ data: any; error: unknown }>
}

export function useYamlEditor({ clusterId, namespace, resource, name, open = true, live, refresh }: Options) {
  const { t } = useTranslation()
  const target = JSON.stringify([clusterId, namespace, resource, name])
  const yamlText = useMemo(() => live ? dump(clean(live), { lineWidth: 120, noRefs: true }) : '', [live])
  const [baseline, setBaseline] = useState<{ target: string; obj: any; text: string }>()
  const [approval, setApproval] = useState('')
  const [draft, setDraft] = useState('')
  const [review, setReview] = useState<{ baseline: typeof baseline; draft: string; result: Preview }>()
  const [conflict, setConflict] = useState<Conflict>()
  const editing = open && baseline?.target === target
  useEffect(() => {
    setApproval('')
    setBaseline(undefined)
    setConflict(undefined)
    setReview(undefined)
    setDraft('')
  }, [open, target])

  function beginEdit() {
    setApproval('')
    setBaseline({ target, obj: clean(live), text: yamlText })
    setConflict(undefined)
    setReview(undefined)
    setDraft(yamlText)
  }

  function cancelEdit() {
    setBaseline(undefined)
    setConflict(undefined)
    setReview(undefined)
    setDraft('')
  }

  const preview = editing && review && review.baseline === baseline && review.draft === draft ? review.result : undefined
  async function saveYaml(dry: boolean) {
    if (!dry && !preview) throw new Error(t('yamlEdit.target'))
    if (!editing || !baseline || conflict || !clusterId || getClusterId() !== clusterId) {
      throw new Error(t('yamlEdit.target'))
    }
    let obj: any
    try { obj = load(draft, { schema: JSON_SCHEMA }) } catch { throw new Error(t('release.invalid')) }
    const meta = baseline.obj?.metadata
    if (!meta?.uid || !meta.resourceVersion || !obj?.metadata ||
        meta.name !== name || (meta.namespace || '') !== (namespace || '') ||
        obj.kind !== baseline.obj.kind || obj.apiVersion !== baseline.obj.apiVersion ||
        ['name', 'namespace', 'uid', 'resourceVersion'].some(k => obj.metadata[k] !== meta[k])) {
      throw new Error(t('yamlEdit.target'))
    }
    try {
      const result = await changeResource<Preview & { approvalId?: string }>(clusterId, resourcePath(resource, namespace, name), 'put', obj, dry)
      if (dry) {
        setReview({ baseline, draft, result })
        return false
      }
      if (result.approvalId) {
        cancelEdit()
        setApproval(result.approvalId)
        return false
      }
    } catch (error) {
      setReview(undefined)
      const code = isAxiosError(error) ? error.response?.status : undefined
      // A UID mismatch may also be reported as 422 by Kubernetes.
      if (code !== 409 && code !== 404 && code !== 422) throw error
      const { data, error: readError } = await refresh()
      const missing = isAxiosError(readError) && readError.response?.status === 404
      const latest = !readError && data ? clean(data) : undefined
      const recreated = latest && latest.metadata?.uid !== meta.uid
      if (code === 422 && !recreated && !missing) throw error
      setConflict({
        reason: missing ? 'deleted' : !latest ? 'unavailable' : recreated ? 'recreated' : 'changed',
        latest, submitted: obj,
      })
      return false
    }
    cancelEdit()
    await refresh()
    return true
  }

  const rows = useMemo(() => conflict?.latest && baseline
    ? changes(baseline.obj, conflict.latest, conflict.submitted, resource === 'secrets')
    : [], [baseline, conflict, resource])
  const conflictView = editing && conflict ? (
    <div role="alert" className="max-h-56 overflow-auto border-b border-warn/40 bg-warn/10 p-3 text-xs">
      <p className="font-semibold text-warn">{t('yamlEdit.' + conflict.reason)}</p>
      <p className="mt-1">{t('yamlEdit.hint')}</p>
      {rows.length > 0 && (
        <table className="mt-2 w-full table-fixed text-left font-mono">
          <thead><tr>{['field', 'base', 'live', 'draft'].map(k => <th key={k}>{t('yamlEdit.' + k)}</th>)}</tr></thead>
          <tbody>{rows.map((row, index) => (
            <tr key={index} className="border-t border-line align-top">
              {row.map((cell, i) => <td key={i} className="break-all py-1 pr-2">{cell}</td>)}
            </tr>
          ))}</tbody>
        </table>
      )}
    </div>
  ) : null
  return { approvalView: approval && <ApprovalNotice id={approval} />, editing, draft, setDraft, preview, closePreview: () => setReview(undefined), beginEdit, cancelEdit, saveYaml, yamlText, conflictView,
    canApply: editing && !conflict && draft !== baseline?.text }
}
