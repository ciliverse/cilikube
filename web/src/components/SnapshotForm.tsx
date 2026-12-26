import { useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { isAxiosError } from 'axios'
import { Camera, CheckCircle2 } from 'lucide-react'
import { confirmSnapshot, previewSnapshot } from '@/api/claimDiagnosis'
import { snapshotFailure, snapshotRequest, validPreview, type ClaimDiagnosis, type SnapshotOutcome, type SnapshotPreview } from '@/lib/claimDiagnosis'
import { Button, HudSelect, Input, Modal } from './ui'

type Props = {
  data: ClaimDiagnosis
  refreshing: boolean
  complete: (name: string, outcome: SnapshotOutcome) => void
}

export function SnapshotForm({ data, refreshing, complete }: Props) {
  const { t, i18n } = useTranslation()
  const [name, setName] = useState('')
  const [className, setClassName] = useState(data.classes.length === 1 ? data.classes[0].name : '')
  const [preview, setPreview] = useState<SnapshotPreview>()
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [confirmed, setConfirmed] = useState(false)
  const selected = data.classes.find(row => row.name === className)
  const canPreview = snapshotRequest(data, name, className)
  const start = useRef<HTMLDivElement>(null)
  const cancel = useRef<HTMLButtonElement>(null)

  useEffect(() => {
    if (!preview) return
    const dialog = cancel.current?.closest('[role="dialog"]')
    const button = start.current
    function handleKey(event: KeyboardEvent) {
      if (event.key !== 'Tab' || !dialog) return
      const controls = dialog.querySelectorAll<HTMLElement>('button:enabled, input:enabled')
      const first = controls[0]
      const last = controls[controls.length - 1]
      const edge = event.shiftKey ? first : last
      if (!dialog.contains(document.activeElement) || document.activeElement === edge) {
        event.preventDefault()
        if (event.shiftKey) last?.focus()
        else first?.focus()
      }
    }
    cancel.current?.focus()
    document.addEventListener('keydown', handleKey)
    return () => {
      document.removeEventListener('keydown', handleKey)
      button?.querySelector('button')?.focus()
    }
  }, [preview])

  useEffect(() => {
    if (!preview || busy) return
    function dismiss(event: KeyboardEvent) {
      if (event.key === 'Escape') setPreview(undefined)
    }
    const timeout = window.setTimeout(() => {
      setPreview(undefined)
      setError('expired')
    }, Math.max(0, Date.parse(preview.expiresAt) - Date.now()))
    document.addEventListener('keydown', dismiss)
    return () => {
      window.clearTimeout(timeout)
      document.removeEventListener('keydown', dismiss)
    }
  }, [preview, busy])

  async function prepare() {
    if (!canPreview || busy || refreshing) return
    setError('')
    setConfirmed(false)
    setBusy(true)
    try {
      setPreview(await previewSnapshot(data, name, className))
    } catch (e) {
      const code = isAxiosError(e) ? e.response?.status : null
      setError(code === 409 ? 'conflict' : code === 403 ? 'denied' : code === 429 ? 'limited' : 'rejected')
    } finally {
      setBusy(false)
    }
  }

  async function submit() {
    if (!preview || !confirmed || busy || refreshing) return
    if (!validPreview(data, name, className, preview, Date.now())) {
      setPreview(undefined)
      setError('expired')
      return
    }
    setBusy(true)
    try {
      await confirmSnapshot(data, name, className, preview)
      complete(name, 'submitted')
      setName('')
    } catch (e) {
      complete(name, snapshotFailure(isAxiosError(e) ? e.response?.status : undefined))
    } finally {
      setPreview(undefined)
      setBusy(false)
    }
  }

  return <>
    <form className="space-y-2 border-t border-line p-4" onSubmit={event => { event.preventDefault(); void prepare() }}>
      <h3 className="text-sm font-semibold">{t('claim.new')}</h3>
      <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-[1fr_1fr_auto] xl:items-end">
        <label className="min-w-0 text-xs text-text-dim">{t('claim.snapshotName')}
          <Input className="mt-1.5 h-10" placeholder="db-before-upgrade" value={name} required maxLength={253}
            autoComplete="off" disabled={busy} onChange={e => { setName(e.target.value); setError('') }} />
        </label>
        <div className="min-w-0 space-y-1.5 text-xs text-text-dim">
          <span>VolumeSnapshotClass</span>
          <HudSelect className="h-10 w-full" aria-label="VolumeSnapshotClass" value={selected?.name || ''} disabled={busy}
            options={data.classes.map(c => ({ value: c.name, label: c.name + ' · ' + c.deletionPolicy }))}
            onChange={next => { setClassName(next); setError('') }} />
        </div>
        <div ref={start} tabIndex={-1} className="min-w-0">
          <Button type="submit" className="h-10 w-full" disabled={busy || refreshing || !canPreview}>
            <Camera size={15} />{t(busy && !preview ? 'common.loading' : 'claim.preview')}
          </Button>
        </div>
      </div>
      {name && selected && !canPreview && <p className="text-xs text-warn">{t('claim.invalid')}</p>}
      {error && <p role="alert" className="text-sm text-danger">{t('claim.' + error)}</p>}
      <p className="text-xs leading-5 text-text-dim">{t('claim.caution')}</p>
    </form>
    <Modal open={!!preview} title={t('claim.confirmTitle')} onClose={() => { if (!busy) setPreview(undefined) }}>
      {preview && <div className="space-y-4 p-4 text-sm sm:p-5">
        <p className="flex items-center gap-2 text-xs text-ok">
          <CheckCircle2 className="shrink-0" size={16}/>{t('claim.expires', { at: new Date(preview.expiresAt).toLocaleTimeString(i18n.language) })}
        </p>
        <dl className="grid gap-3 rounded-xl border border-line bg-mist/50 p-4 sm:grid-cols-2">
          {[
            [t('claim.target'), data.clusterId + ' / ' + data.namespace],
            ['VolumeSnapshot', name], ['PVC', data.name + ' · ' + data.uid],
            ['PV', preview.plan.volume.name + ' · ' + preview.plan.volume.uid],
            ['CSI', preview.plan.driver], ['VolumeSnapshotClass', className + ' · ' + preview.plan.deletionPolicy],
          ].map(([label, value]) => <div key={label} className="min-w-0">
            <dt className="text-xs text-text-dim">{label}</dt><dd className="mt-1 break-all font-medium">{value}</dd>
          </div>)}
        </dl>
        <p className="text-xs leading-5 text-warn">{t('claim.policy.' + preview.plan.deletionPolicy)} {t('claim.caution')}</p>
        <label className="flex items-start gap-2 text-sm">
          <input type="checkbox" className="mt-1" disabled={busy} checked={confirmed} onChange={e => setConfirmed(e.target.checked)} />
          {t('claim.ack')}
        </label>
        <div className="flex flex-wrap justify-end gap-2">
          <button className="rounded-lg border border-line px-4 py-2 text-sm" type="button" ref={cancel}
            disabled={busy} onClick={() => setPreview(undefined)}>{t('common.cancel')}</button>
          <Button disabled={busy || refreshing || !confirmed} onClick={() => void submit()}>
            {t(busy ? 'common.loading' : 'claim.submit')}
          </Button>
        </div>
      </div>}
    </Modal>
  </>
}
