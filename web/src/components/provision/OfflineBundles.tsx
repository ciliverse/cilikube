import { useRef, useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { Ban, CheckCircle2, Circle, Loader2, XCircle } from 'lucide-react'
import { Button, Card } from '@/components/ui'
import { bundleStages, formatBytes, formatDuration, type BundleBuildProgress, offlineApiReconnecting, provisionApi, type OfflineBundle, type ProvisionHost, type ProvisionPlan } from '@/api/provision'

const field = 'flex flex-col gap-1 text-xs text-text-dim'
const control = 'max-w-full rounded border border-line bg-panel-solid px-2 py-2 text-sm text-text'

export function BundlePicker({ bundles, value, onSelect, disabled }: {
  bundles: OfflineBundle[]
  value: string
  onSelect: (bundle?: OfflineBundle) => void
  disabled?: boolean
}) {
  const { t } = useTranslation()
  const client = useQueryClient()
  const input = useRef<HTMLInputElement>(null)
  const [progress, setProgress] = useState<number | null>(null)
  const [error, setError] = useState('')
  const upload = async (file: File) => {
    setProgress(0)
    setError('')
    try {
      const bundle = await provisionApi.uploadBundle(file, setProgress)
      await Promise.all([
        client.invalidateQueries({ queryKey: ['provision-bundles'] }),
        client.invalidateQueries({ queryKey: ['provision-offline'] }),
      ])
      onSelect(bundle)
    } catch (err) { setError(err instanceof Error ? err.message : String(err)) }
    finally { setProgress(null); if (input.current) input.current.value = '' }
  }
  return <div className="space-y-1">
    <div className="flex flex-wrap items-end gap-2">
      <label className={field}>{t('provision.offline.source')}
        <select className={control} value={value} disabled={disabled || progress !== null}
          onChange={(e) => onSelect(bundles.find((b) => b.id === e.target.value))}>
          <option value="">{t('provision.offline.online')}</option>
          {bundles.map((b) => <option key={b.id} value={b.id}>
            {b.os} {b.os_version} · {b.arch} · v{b.version} · {b.cni} · {b.id.slice(0, 8)}
          </option>)}
        </select>
      </label>
      <input ref={input} type="file" hidden accept=".tar" onChange={(e) => { const file = e.target.files?.[0]; if (file) void upload(file) }} />
      <Button type="button" variant="outline" disabled={disabled || progress !== null} onClick={() => input.current?.click()}>
        {progress === null ? t('provision.offline.upload') : progress < 100 ? `${progress}%` : t('provision.offline.verifying')}
      </Button>
    </div>
    {error && <p role="alert" className="break-words text-xs text-danger">{error}</p>}
  </div>
}

function BuildProgress({ progress, status }: { progress: BundleBuildProgress; status: string }) {
  const { t } = useTranslation()
  const index = bundleStages.indexOf(progress.stage)
  if (index < 0) return null
  const { stage, done, total, item, host } = progress
  const active = status === 'building'
  const complete = status === 'ready'
  const title = progress.repairing ? t('provision.offline.repairImage') : t(`provision.offline.stages.${stage}`)
  const size = (value: number) => value === 0 ? '0 B' : formatBytes(value)
  let measure = ''
  if (stage === 'images' && total > 0) measure = t('provision.offline.imageCount', { done, total })
  if (stage === 'packages' || stage === 'export') measure = t('provision.offline.stagedBytes', { size: size(done) })
  if (stage === 'checksum' || stage === 'transfer') measure = total > 0 ? `${size(done)} / ${size(total)}` : size(done)
  const received = progress.received_bytes ?? 0
  const reused = progress.reused_bytes ?? 0
  const elapsed = progress.transfer_seconds ?? 0
  const rate = progress.bytes_per_second ?? 0
  const wireTotal = Math.max(0, total - reused)
  const remaining = Math.max(0, wireTotal - received)
  const transferStats = (stage === 'transfer' || stage === 'save') &&
    total > 0 && (progress.received_bytes !== undefined || reused > 0 || progress.transfer_seconds !== undefined)
  return <section aria-label={t('provision.offline.progress')} className="space-y-3 rounded border border-line bg-panel-solid p-3 text-xs">
    <div className="flex flex-wrap items-baseline justify-between gap-2">
      <h3 className="font-semibold">{t('provision.offline.progress')}</h3>
      <span className="text-text-dim">{t('provision.offline.reference')} · {host}</span>
    </div>
    <ol className="flex flex-wrap gap-x-4 gap-y-2">
      {bundleStages.map((s, i) => {
        const current = i === index
        const passed = complete || i < index
        let icon = <Circle className="size-3.5 text-text-dim/50" />
        if (passed) icon = <CheckCircle2 className="size-3.5 text-ok" />
        else if (current && active) icon = <Loader2 className="size-3.5 motion-safe:animate-spin text-cyan" />
        else if (current && status === 'failed') icon = <XCircle className="size-3.5 text-danger" />
        else if (current && status === 'canceled') icon = <Ban className="size-3.5 text-warn" />
        return <li key={s} aria-current={current && !complete ? 'step' : undefined}
          className={`flex items-center gap-1 ${current || passed ? 'text-text' : 'text-text-dim'}`}>
          <span aria-hidden="true">{icon}</span>{t(`provision.offline.stages.${s}`)}
        </li>
      })}
    </ol>
    {!complete && <div className="space-y-1.5 border-t border-line pt-2">
      <div className="flex flex-wrap justify-between gap-2">
        <span role="status">{t(`provision.offline.stageStatus.${status}`, { stage: title })}</span>
        {measure && <span className="tabular-nums text-text-dim">{measure}</span>}
      </div>
      {active && total > 0 && <progress aria-label={title} value={done} max={total} className="block h-1.5 w-full accent-cyan" />}
      {item && <p className="break-all font-mono text-text-dim">{item}</p>}
    </div>}
    {transferStats && <div className="flex flex-wrap gap-x-4 gap-y-1 text-text-dim tabular-nums">
      <span>{t('provision.offline.transferred', { received: size(received), total: size(wireTotal) })}</span>
      {reused > 0 && <span>{t('provision.offline.reusedBytes', { size: size(reused) })}</span>}
      {active && stage === 'transfer' && rate > 0 && remaining > 0 && <>
        <span>{t('provision.offline.transferRate', { rate: size(rate) })}</span>
        <span>{t('provision.offline.transferETA', { time: formatDuration(Math.ceil(remaining / rate) * 1000) })}</span>
      </>}
      {stage === 'save' && elapsed > 0 &&
        <span>{t('provision.offline.transferElapsed', { time: formatDuration(elapsed * 1000) })}</span>}
    </div>}
  </section>
}

export function OfflineBundles({ plan, hosts, refresh }: { plan: ProvisionPlan; hosts: ProvisionHost[]; refresh: () => Promise<void> }) {
  const { t } = useTranslation()
  const client = useQueryClient()
  const state = useQuery({
    queryKey: ['provision-offline', plan.id], queryFn: () => provisionApi.offline(plan.id),
    refetchInterval: (q) => q.state.data?.build_status === 'building' || offlineApiReconnecting(q.state.error) ? 2500 : false,
    refetchOnWindowFocus: true,
  })
  const [host, setHost] = useState(plan.control_plane_host_ids[0] || '')
  const [pick, setPick] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const current = state.data
  const legacyVersionError = current?.build_status === 'failed' && !current.build_progress &&
    /reference node must have kubeadm v\d+\.\d+[^\n]* LTS \([^)]+\) installed/.test(current.build_message)
  const missingContent = current?.build_status === 'failed' && current.build_progress?.stage === 'export' &&
    current.build_message.match(/content digest (sha256:[a-f0-9]{64}): not found/)
  const selected = pick ?? (current?.bundle_id || current?.built_id || '')
  const bundle = current?.bundles.find((b) => b.id === selected)
  const building = current?.build_status === 'building'
  const locked = busy || building || !current || Boolean(state.error) || plan.status === 'running'
  const act = async (fn: () => Promise<unknown>) => {
    setBusy(true); setErr('')
    try {
      await fn()
      await Promise.all([state.refetch(), client.invalidateQueries({ queryKey: ['provision-bundles'] }), refresh()])
    } catch (e) { if (!(e instanceof DOMException && e.name === 'AbortError')) setErr(e instanceof Error ? e.message : String(e)) }
    finally { setBusy(false) }
  }
  return <Card className="space-y-3 p-4">
    <h2 className="text-sm font-semibold">{t('provision.offline.title')}</h2>
    <p className="text-xs text-text-dim">{t('provision.offline.hint')}</p>
    <div className="flex flex-wrap items-end gap-2">
      <label className={field}>{t('provision.offline.reference')}
        <select className={control} value={host} disabled={locked} onChange={(e) => setHost(e.target.value)}>
          {hosts.map((h) => <option key={h.id} value={h.id}>{h.name} · {h.os} {h.os_version} {h.arch}</option>)}
        </select>
      </label>
      <Button type="button" variant="outline" disabled={locked || !host || plan.cni === 'cilium'}
        onClick={() => void act(async () => { await provisionApi.buildBundle(plan.id, host); setPick(null) })}>
        {t(building ? 'provision.offline.building' : 'provision.offline.build')}
      </Button>
      {building && <Button type="button" variant="ghost" onClick={() => void act(() => provisionApi.cancel(plan.id))}>{t('provision.offline.cancel')}</Button>}
    </div>
    {current?.build_progress && <BuildProgress progress={current.build_progress} status={current.build_status} />}
    {current?.build_status === 'ready' && <p className="font-mono text-xs text-ok">{t('provision.offline.ready')} · {current.built_id.slice(0, 12)}</p>}
    {current?.build_status === 'canceled' && <p className="text-xs text-text-dim">{t('provision.offline.canceled')}</p>}
    {(legacyVersionError || missingContent) && current && <div role="alert" className="space-y-1 text-xs">
      <p className="break-words">{missingContent
        ? t('provision.offline.missingContent', { digest: missingContent[1] })
        : t('provision.offline.previousVersionError', { version: plan.kubernetes_version })}</p>
      <details className="text-text-dim"><summary className="cursor-pointer">{t('provision.offline.previousError')}</summary>
        <p className="mt-1 whitespace-pre-wrap break-words">{current.build_message}</p>
      </details>
    </div>}
    {current?.build_message && !legacyVersionError && !missingContent && <p role="alert" className="whitespace-pre-wrap break-words text-xs text-danger">{current.build_message}</p>}
    {current && <>
      <BundlePicker bundles={current.bundles} value={selected} onSelect={(b) => setPick(b?.id || '')} disabled={locked} />
      {bundle && <p className="text-xs text-text-dim">{formatBytes(bundle.size)} · {t('provision.offline.images', { count: bundle.images.length })} · {bundle.cni_repository}</p>}
      <div className="flex flex-wrap items-center gap-2">
        <Button type="button" disabled={locked || selected === current.bundle_id} onClick={() => void act(() => provisionApi.bindBundle(plan.id, selected))}>{t('provision.offline.apply')}</Button>
        {bundle && <Button type="button" variant="outline" disabled={busy} onClick={() => void act(() => provisionApi.downloadBundle(bundle.id))}>{t('provision.offline.download')}</Button>}
        <span className="text-xs text-text-dim">{current.bundle_id ? t('provision.offline.bound', { id: current.bundle_id.slice(0, 12) }) : t('provision.offline.usingOnline')}</span>
      </div>
    </>}
    {state.isPending && <p role="status" className="text-xs text-text-dim">{t('common.loading')}</p>}
    {state.error && <div role="alert" className="flex items-center gap-2 text-xs text-warn">
      <span>{offlineApiReconnecting(state.error) ? t('provision.offline.reconnecting') : state.error.message}</span>
      <Button type="button" variant="ghost" disabled={state.isFetching} onClick={() => void state.refetch()}>{t('provision.offline.retry')}</Button>
    </div>}
    {err && <p role="alert" className="text-xs text-danger">{err}</p>}
  </Card>
}
