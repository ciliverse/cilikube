import { useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router-dom'
import { isAxiosError } from 'axios'
import { LoaderCircle } from 'lucide-react'
import { changeResource, resourcePath, type Preview } from '@/api/changes'
import { apiGet, getClusterId, getToken } from '@/lib/api'
import { argoOwner } from '@/lib/insights'
import {
  acceptedPreview, batchKinds, draftWorkload, matchesOperation, runBatch, validLabel,
  type BatchOperation, type BatchResource, type BatchTarget, type Workload,
} from '@/lib/workloadBatch'
import { useEnvironment } from '@/store/environment'
import { useCluster } from '@/store/cluster'
import { useAuth } from '@/store/auth'
import { Badge, Button, Input, Modal } from './ui'
import { ExportButton } from './ReportTools'
import { ChangeTable } from './ChangePreview'

type Step = 'form' | 'checking' | 'review' | 'applying' | 'finished'
type RowState = 'waiting' | 'busy' | 'ready' | 'unchanged' | 'cancelled' | 'stale' | 'manual' | 'invalid'
  | 'managed' | 'admission' | 'forbidden' | 'failed' | 'unconfirmed' | 'success'
type Row = BatchTarget & { state: RowState; preview?: Preview; draft?: Workload }
type Action = BatchOperation['type']

// randomUUID is unavailable on plain HTTP development hosts.
function batchID() {
  const bytes = crypto.getRandomValues(new Uint8Array(16))
  bytes[6] = (bytes[6] & 15) | 64
  bytes[8] = (bytes[8] & 63) | 128
  return Array.from(bytes, (b,i) => ([4,6,8,10].includes(i) ? '-' : '') + b.toString(16).padStart(2,'0')).join('')
}

function failed(error: unknown, dry: boolean): RowState {
  const code = isAxiosError(error) ? error.response?.status : undefined
  if (code === 403 || code === 401) return 'forbidden'
  if (code === 409 || code === 404) return 'stale'
  if (!dry && (!code || code >= 500 || code === 408)) return 'unconfirmed'
  return 'failed'
}

export function BatchDialog({ resource, targets, close }: {
  resource: BatchResource; targets: BatchTarget[]; close: (refresh: boolean) => void
}) {
  const { t } = useTranslation()
  const { isAdmin, token } = useAuth()
  const { clusterId, activeCluster } = useCluster()
  const { environments } = useEnvironment()
  const production = (value: unknown) => typeof value === 'string' && ['prod','production'].includes(value.trim().toLowerCase())
  const productionSpaces = new Set(environments.filter(e => e.cluster_id === clusterId && production(e.purpose)).map(e => e.namespace))
  const inProduction = (row: BatchTarget) => production(activeCluster?.environment) || productionSpaces.has(row.namespace)
  const productionTargets = targets.filter(inProduction).length
  const [step, setStep] = useState<Step>('form')
  const [action, setAction] = useState<Action>('label')
  const [key, setKey] = useState('')
  const [value, setValue] = useState('')
  const [scale, setScale] = useState('')
  const [batch, setBatch] = useState('')
  const [collectedAt,setCollectedAt] = useState('')
  const [operation, setOperation] = useState<BatchOperation>()
  const [confirm, setConfirm] = useState(false)
  const [rows, setRows] = useState<Row[]>(() => targets.map(target => ({ ...target, state: 'waiting' })))
  const [stopping, setStopping] = useState(false)
  const cancelled = useRef(false)
  const running = useRef(false)
  const busy = step === 'checking' || step === 'applying'
  const actions: Action[] = resource === 'daemonsets' ? ['label','restart'] : ['label','restart','scale']
  const valid = action === 'label' ? validLabel(key,value) : action === 'restart' || (/^(0|[1-9]\d{0,9})$/.test(scale) && Number(scale) <= 2147483647)
  const pending = rows.filter(r => r.state === 'ready')
  const allowed = step === 'review' && !!pending.length && rows.every(r => r.state === 'unchanged' || r.state === 'ready')
  const active = () => !cancelled.current && clusterId === getClusterId() && !!token && getToken() === token
  useEffect(() => () => { cancelled.current = true }, [])
  useEffect(() => {
    if (step !== 'applying') return
    const warn = (event: BeforeUnloadEvent) => { event.preventDefault(); event.returnValue = true }
    window.addEventListener('beforeunload', warn)
    return () => window.removeEventListener('beforeunload', warn)
  }, [step])

  function update(row: BatchTarget, state: RowState, extra?: Partial<Row>) {
    setRows(current => current.map(r => r.uid === row.uid ? { ...r, state, ...extra } : r))
  }

  async function run(dry: boolean) {
    if (running.current || !valid || (dry ? step !== 'form' : !allowed || !confirm || !operation)) return
    const op: BatchOperation = !dry && operation ? operation : action === 'label' ? { type: 'label', key, value } :
      action === 'scale' ? { type: 'scale', replicas: Number(scale) } : { type: 'restart', at: new Date().toISOString() }
    const id = dry ? batchID() : batch
    setBatch(id)
    setOperation(op)
    running.current = true
    cancelled.current = false
    setStopping(false)
    setStep(dry ? 'checking' : 'applying')
    const queue = dry ? rows : pending
    setRows(current => current.map(r => dry || r.state === 'ready' ? { ...r, state: 'waiting' } : r))
    try {
      await runBatch(queue, active, async row => {
        const path = resourcePath(resource, row.namespace, row.name)
        update(row, 'busy')
        try {
          if (dry) {
            const live = await apiGet<Workload>(path, { clusterId })
            if (!active()) return update(row, 'cancelled')
            if (argoOwner(live)) return update(row, 'managed')
            const plan = draftWorkload(resource, row, live, op)
            if (plan.state !== 'draft') return update(row, plan.state)
            const preview = await changeResource<Preview>(clusterId, path, 'put', plan.draft, true, id)
            if (!acceptedPreview(preview, op, resource)) return update(row, 'admission', { preview })
            update(row, 'ready', { preview, draft: plan.draft })
          } else {
            if (!row.draft || !row.preview || !acceptedPreview(row.preview, op, resource)) return update(row, 'invalid')
            const out = await changeResource<Workload>(clusterId, path, 'put', row.draft, false, id)
            const verified = out?.metadata?.uid === row.uid && out.metadata.name === row.name &&
              out.metadata.namespace === row.namespace && !!out.metadata.resourceVersion &&
              out.metadata.resourceVersion !== row.resourceVersion && matchesOperation(out,op)
            update(row, verified ? 'success' : 'unconfirmed', { draft: undefined })
          }
        } catch (err) {
          update(row, failed(err,dry), { draft: undefined })
        }
      }, row => update(row, 'cancelled'))
    } finally {
      running.current = false
      setCollectedAt(new Date().toISOString())
      setStep(dry ? 'review' : 'finished')
    }
  }
  function reset() {
    setStep('form')
    setRows(targets.map(target => ({ ...target, state: 'waiting' })))
    setConfirm(false)
    setOperation(undefined)
    setBatch('')
  }
  function dismiss() {
    if (!running.current) close(step !== 'form')
  }
  const done = rows.filter(r => !['waiting','busy'].includes(r.state)).length
  const success = rows.filter(r => r.state === 'success').length
  const report = {
    clusterId, collectedAt, batchId: batch, resource, action, stage: step,
    rows: rows.map(({ name, namespace, uid, resourceVersion, state }) => ({ name, namespace, uid, resourceVersion, state })),
  }
  return <Modal wide open title={t('batch.title')} subtitle={batchKinds[resource]} onClose={dismiss}>
    <div className="space-y-4 p-4 text-sm">
      <div className="flex flex-wrap items-center gap-2">
        <b className="break-all">{activeCluster?.name || clusterId}</b>
        <Badge tone="accent">{t('batch.scope', { n: rows.length, spaces: new Set(rows.map(r => r.namespace)).size })}</Badge>
        {productionTargets > 0 && <Badge tone="danger">{t('batch.production', { n: productionTargets })}</Badge>}
        {batch && (isAdmin && !busy ? <Link to={'/audit?batch_id=' + batch} className="break-all text-xs text-cyan hover:underline">
          {t('delivery.audit')} · {batch} →
        </Link> : <span className="break-all font-mono text-xs text-text-dim">{batch}</span>)}
      </div>
      <div className="flex flex-wrap items-center gap-2">
        {actions.map(a => <Button key={a} aria-pressed={action === a} className="h-9 px-3" variant={a === action ? 'primary' : 'outline'}
          disabled={step !== 'form'} onClick={() => setAction(a)}>{t('batch.' + a)}</Button>)}
      </div>
      {action === 'label' && <div className="grid gap-3 sm:grid-cols-2">
        <label>{t('batch.key')}<Input className="mt-1" disabled={step !== 'form'} value={key} placeholder="example.org/team" onChange={e => setKey(e.target.value)}/></label>
        <label>{t('batch.value')}<Input className="mt-1" disabled={step !== 'form'} value={value} placeholder="platform" onChange={e => setValue(e.target.value)}/></label>
      </div>}
      {action === 'scale' && <label className="flex flex-wrap items-center gap-3">{t('batch.replicas')}
        <Input className="w-32" disabled={step !== 'form'} inputMode="numeric" value={scale} onChange={e => setScale(e.target.value)}/>
        {valid && <Badge tone={Number(scale) === 0 ? 'danger' : 'warn'}>{t('batch.total', { n: Number(scale) * rows.length })}</Badge>}
      </label>}
      <p className="text-xs leading-relaxed text-text-dim">{t('batch.' + action + 'Hint')} {t('batch.hint')}</p>
      {step === 'form' && !valid && !!(action === 'label' ? key || value : scale) && <p role="alert" className="text-warn">{t('batch.invalid')}</p>}
      <div aria-live="polite" className="flex flex-wrap items-center gap-2 font-medium">
        {busy && <><LoaderCircle size={15} className="animate-spin text-cyan"/>{t('batch.' + step)} · {done} / {rows.length}</>}
        {step === 'review' && <p className={allowed ? 'text-ok' : 'text-warn'}>{t(allowed ? 'batch.review' : !pending.length && rows.every(r => r.state === 'unchanged') ? 'release.same' : 'batch.blocked')}</p>}
        {step === 'finished' && <p>{t('batch.result', { n: success, total: rows.length })} {t(rows.every(r => r.state === 'success' || r.state === 'unchanged') ? 'batch.verify' : 'batch.retry')}</p>}
      </div>
      <div className="max-h-[38dvh] overflow-auto rounded-lg border border-line">
        {rows.map(row => <div key={row.uid} className="space-y-2 border-b border-line p-3 last:border-0">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <span className="break-all font-medium">{row.namespace} / {row.name} {inProduction(row) && <Badge tone="danger">PROD</Badge>}</span>
            {step !== 'form' && <Badge tone={['success','ready'].includes(row.state) ? 'ok' :
              ['waiting','busy','unchanged'].includes(row.state) ? 'neutral' : ['cancelled','unconfirmed'].includes(row.state) ? 'warn' : 'danger'}>
              {t('batch.' + row.state)}
            </Badge>}
          </div>
          {row.preview && (step === 'review' || step === 'checking') && <ChangeTable rows={row.preview.changes} headers={[t('yamlEdit.live'),t('yamlEdit.draft'),t('release.admitted')]}/>}
        </div>)}
      </div>
      {allowed && <label className="flex items-start gap-2">
        <input className="mt-1" type="checkbox" checked={confirm} onChange={e => setConfirm(e.target.checked)}/>
        {t('batch.confirm', { n: pending.length })}
      </label>}
      <div className="flex flex-wrap justify-end gap-2">
        {busy ? <Button variant="danger" disabled={stopping} onClick={() => { cancelled.current = true; setStopping(true) }}>
          {t(stopping ? 'batch.stopping' : 'batch.stop')}
        </Button> : <>
          {step === 'finished' && <ExportButton name={'batch-' + batch} data={report}/>}
          <Button variant="ghost" onClick={dismiss}>{t('common.close')}</Button>
          {step === 'form' && <Button disabled={!valid} onClick={() => void run(true)}>{t('release.preview')}</Button>}
          {step === 'review' && <Button variant="outline" onClick={reset}>{t('delivery.form')}</Button>}
          {allowed && <Button variant="danger" disabled={!confirm} onClick={() => void run(false)}>{t('batch.submit')}</Button>}
        </>}
      </div>
    </div>
  </Modal>
}
