import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Layers } from 'lucide-react'
import { Button } from '@/components/ui'
import { BatchDialog } from '@/components/WorkloadBatch'
import { argoOwner } from '@/lib/insights'
import { batchKinds, batchLimit, targetOf, type BatchTarget, type BatchResource, type Workload } from '@/lib/workloadBatch'

export function useBatchSelection(resource: string, items: Workload[], scope: string, enabled: boolean, refresh: () => void) {
  const { t } = useTranslation()
  const [selection,setSelection] = useState<{ scope: string; rows: BatchTarget[] }>({ scope, rows: [] })
  const [frozen,setFrozen] = useState<BatchTarget[]>()
  const supported = Object.hasOwn(batchKinds,resource)
  const show = supported && enabled
  const selected = selection.scope === scope ? selection.rows : []
  const candidates = show ? items.filter(item => !argoOwner(item)).map(targetOf).filter(target => target != null) : []
  const marked = new Set(selected.map(item => item.uid))
  const all = !!candidates.length && selected.length === Math.min(candidates.length, batchLimit)
  function choose(rows: BatchTarget[]) { setSelection({ scope, rows }) }
  function checkbox(item?: Workload) {
    if (!show) return null
    const target = item && targetOf(item)
    const checked = item ? !!target && marked.has(target.uid) : all
    const managed = !!item && !!argoOwner(item)
    const title = managed ? t('batch.managed') : item ? t('batch.pick', { name: item.metadata.name, namespace: item.metadata.namespace }) :
      t('batch.page', { n: batchLimit })
    return <input type="checkbox" aria-label={title} title={title} checked={checked}
      ref={input => { if (input && !item) input.indeterminate = !all && selected.length > 0 }}
      className="mr-2 size-3.5 shrink-0 cursor-pointer align-middle accent-cyan disabled:cursor-not-allowed"
      disabled={item ? managed || !target || (!checked && selected.length >= batchLimit) : !candidates.length}
      onChange={() => {
        if (!item) choose(all ? [] : [...selected, ...candidates.filter(c => !marked.has(c.uid))].slice(0, batchLimit))
        else if (target) choose(checked ? selected.filter(s => s.uid !== target.uid) : [...selected,target])
      }} />
  }
  return {
    checkbox,
    button: show && !!selected.length && <Button variant="outline" className="min-h-9 px-3 py-1.5 text-[13px]" onClick={() => setFrozen(selected)}>
      <Layers size={15}/>{t('batch.title')} · {selected.length} / {batchLimit}
    </Button>,
    dialog: supported && frozen && <BatchDialog resource={resource as BatchResource} targets={frozen}
      close={reload => { setFrozen(undefined); choose([]); if (reload) refresh() }} />,
  }
}
