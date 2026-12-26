import { useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { isAxiosError } from 'axios'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router-dom'
import { CalendarCheck, DatabaseBackup, HardDrive, ShieldCheck } from 'lucide-react'
import { useAuth } from '@/store/auth'
import { useCluster } from '@/store/cluster'
import { useNamespace } from '@/store/namespace'
import { postRecovery, recoveryReport } from '@/api/volumeRecovery'
import { validLabel, validResourceName } from '@/lib/kubeName'
import { matchesRecovery, missingClaims, receipt, ref, type Draft, type Evidence, type Point, type Preview, type RecoveryReport, type Run } from '@/lib/volumeRecovery'
import { Badge, Button, Card, EmptyState, HudSelect, Input, Modal, PageHeader, StatCard } from '@/components/ui'
import { DrillEvidenceDialog } from '@/components/DrillEvidenceDialog'
import { ReportRows, ReportTools, SnapshotTime, SourceBadges } from '@/components/ReportTools'
import { ResourceQueryNotice } from '@/components/ResourceQueryNotice'

type Props = { data: RecoveryReport; refresh: () => void }
type Selection = { point: Point } | { run: Run } | { backup: true }

function Phase({ value }: { value: string }) {
  return <Badge tone={['Completed', 'Ready', 'Available'].includes(value) ? 'ok' : /Failed|Canceled|Unavailable/.test(value) ? 'danger' : 'warn'}>{value}</Badge>
}

function Volume({ row }: { row: Evidence }) {
  const { t } = useTranslation()
  return <div className="flex flex-wrap items-center gap-2 text-xs">
    <span>{row.claim} · {t('recovery.' + row.kind)}</span>
    <Phase value={row.phase}/>
    <Badge tone={row.identity === 'matched' ? 'neutral' : 'warn'}>{t('recovery.' + row.identity)}</Badge>
    {row.kind !== 'snapshot' && !row.hasData && <span className="text-warn">{t('recovery.noEvidence')}</span>}
  </div>
}

function DrillForm({ data, refresh, selected, close }: Props & { selected: Selection; close: () => void }) {
  const { t, i18n } = useTranslation()
  const point = 'point' in selected ? selected.point : undefined
  const run = 'run' in selected ? selected.run : undefined
  const action = point ? 'restore' : run ? 'verify' : 'backup'
  const options = data.locations.filter(l => l.phase === 'Available' && !l.readOnly)
  const [locationName, setLocation] = useState(point?.location ?? options[0]?.name ?? '')
  const location = data.locations.find(l => l.name === locationName)
  const claim = data.claims.find(c => c.sample)
  const [target, setTarget] = useState('ck-drill-')
  const [rpo, setRpo] = useState('86400')
  const [rto, setRto] = useState('3600')
  const [pod, setPod] = useState('')
  const [simulated, setSimulated] = useState(true)
  const [raw, setRaw] = useState('')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const [checked, setChecked] = useState(false)
  const [preview, setPreview] = useState<Preview>()
  const sample = receipt(raw)
  const draft: Draft | undefined = !location || run ? undefined : point
    ? validLabel(target) && target.startsWith('ck-drill-') && +rpo > 0 && +rto > 0
      ? { action: 'restore', source: ref(point), location: ref(location), target, rpo: +rpo, rto: +rto } : undefined
    : claim && sample?.readWrite ? { action: 'backup', source: ref(claim), location: ref(location), sample } : undefined
  const enabled = run ? !!sample && validResourceName(pod) : !!draft && (!preview || checked)

  async function submit() {
    if (busy || !enabled) return
    setBusy(true)
    setError('')
    try {
      if (run && validLabel(run.id)) {
        await postRecovery(data, { pod, sample, simulated }, '/' + run.id + '/verify')
      } else if (draft && !preview) {
        const result = await postRecovery<Preview>(data, draft, '/_preview')
        if (!matchesRecovery(data, draft, result, Date.now())) throw new Error()
        setPreview(result)
        return
      } else if (draft && preview && checked) {
        if (!matchesRecovery(data, draft, preview, Date.now())) {
          setError('changed')
          setPreview(undefined)
          setChecked(false)
          return
        }
        await postRecovery(data, { ticket: preview.ticket })
      } else return
      close()
      refresh()
    } catch (e) {
      const code = isAxiosError(e) ? e.response?.status : undefined
      setError(code === 409 ? 'changed' : !code || code >= 500 ? 'inspect' : 'blocked')
      if (preview) {
        setPreview(undefined)
        setChecked(false)
      }
    } finally { setBusy(false) }
  }

  return <Modal open title={t(preview ? 'recovery.review' : 'recovery.' + action)} subtitle={[data.clusterId, data.namespace, point?.name || run?.target || claim?.name].join(' / ')}
    onClose={() => { if (!busy) close() }} escapeClose={!busy}>
    <form className="space-y-4 break-words p-4 text-sm sm:p-5" onSubmit={e => { e.preventDefault(); void submit() }}>
      {preview ? <>
        <p className="text-xs text-ok">{t('claim.expires', { at: new Date(preview.expiresAt).toLocaleTimeString(i18n.language) })}</p>
        <dl className="grid gap-3 break-all rounded-lg border border-line bg-mist p-3 sm:grid-cols-2">
          {[
            ['Velero', preview.plan.velero + ' / ' + preview.plan.id],
            [t('recovery.location'), locationName],
            ['PVC', preview.plan.claim + ' · ' + preview.plan.claimUid],
            ['CSI', preview.plan.driver + ' / ' + preview.plan.storageClass.name],
            ...(point ? [[t('recovery.restore'), target], ['RPO / RTO', rpo + 's / ' + rto + 's']]
              : [['VolumeSnapshotClass', preview.plan.snapshotClass?.name], [t('recovery.time'), sample?.sampleAt]]),
          ].map(([label, value]) => <div key={label}>
            <dt className="text-xs text-text-dim">{label}</dt><dd>{value}</dd>
          </div>)}
        </dl>
        <p>{t(point ? 'recovery.caution' : 'recovery.retention')}</p>
        <label className="flex items-start gap-2"><input type="checkbox" className="mt-1" checked={checked} onChange={e => setChecked(e.target.checked)}/>{t('recovery.ack')}</label>
      </> : <fieldset className="min-w-0 space-y-4" disabled={busy || error === 'inspect'}>
        {point ? <>
          <p>{t('recovery.caution')}</p>
          <label className="block">{t('recovery.target')}<Input className="mt-1.5" autoComplete="off" maxLength={63} required value={target} onChange={e => setTarget(e.target.value)}/></label>
          <div className="grid gap-3 sm:grid-cols-2">
            <label>{t('recovery.rpo')}<Input type="number" className="mt-1.5" required min={1} max={31536000} value={rpo} onChange={e => setRpo(e.target.value)}/></label>
            <label>{t('recovery.rto')}<Input type="number" className="mt-1.5" required min={1} max={31536000} value={rto} onChange={e => setRto(e.target.value)}/></label>
          </div>
          <p className="text-xs text-text-dim">{t('recovery.timeHelp')}</p>
        </> : <>
          {run ? <>
            <p>{t('recovery.verifyHelp')}</p>
            <label className="block">Pod<Input className="mt-1.5" required autoComplete="off" maxLength={253} value={pod} onChange={e => setPod(e.target.value)}/></label>
            <label className="flex gap-2"><input type="checkbox" checked={simulated} onChange={e => setSimulated(e.target.checked)}/>{t('recovery.simulated')}</label>
          </> : <>
            <p>{t('recovery.prepare')}</p>
            <HudSelect className="w-full" value={locationName} aria-label={t('recovery.location')} onChange={setLocation}
              options={options.map(l => ({ label: l.name, value: l.name }))}/>
          </>}
          <label className="block">{t('recovery.receipt')}
            <textarea className="mt-1.5 w-full rounded-lg border border-line bg-panel-solid p-3 font-mono text-xs text-text" rows={4} spellCheck={false}
              required autoComplete="off" maxLength={1024} value={raw} onChange={e => setRaw(e.target.value)}/>
          </label>
          {raw && (!sample || (!run && !sample.readWrite)) && <p className="text-xs text-warn">{t('recovery.invalid')}</p>}
        </>}
      </fieldset>}
      {error && <p role="alert" className="text-sm text-warn">{t('recovery.' + error)}</p>}
      <div className="flex flex-wrap justify-end gap-2">
        <Button variant="outline" type="button" disabled={busy} onClick={() => { close(); if (error) refresh() }}>{t('common.close')}</Button>
        <Button type="submit" disabled={!enabled || busy || error === 'inspect'}>{t(busy ? 'common.loading' : run ? 'recovery.verify' : preview ? 'recovery.confirm' : 'claim.preview')}</Button>
      </div>
    </form>
  </Modal>
}

function Inventory({ data, refresh }: Props) {
  const { t, i18n } = useTranslation()
  const date = (value?: string) => value ? new Date(value).toLocaleString(i18n.language) : '—'
  const [selected, select] = useState<Selection>()
  const [drillId, setDrillId] = useState<string>()
  const drill = data.canManage && data.runs.find(run => run.id === drillId && run.action === 'restore')
  const samples = data.claims.filter(c => c.sample)
  const canBackup = samples.length === 1 && samples[0].phase === 'Bound' && data.locations.some(l => !l.readOnly && l.phase === 'Available') &&
    data.classes.length > 0 && data.drivers.length > 0 && ['ready', 'noData'].includes(data.sources.datauploads)
  return <>
    <div className="grid gap-3 sm:grid-cols-3">
      <StatCard icon={<HardDrive size={18}/>} label={t('recovery.claims')} value={data.claims.length}/>
      <StatCard icon={<DatabaseBackup size={18}/>} label={t('recovery.points')} value={data.full ? data.points.length : '—'}/>
      <StatCard icon={<CalendarCheck size={18}/>} label={t('recovery.runs')} value={data.canManage ? data.runs.length : '—'}/>
    </div>
    <Card className="min-w-0 space-y-3 break-words p-4 text-sm">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h2 className="font-semibold">{t('recovery.sources')}</h2>
        <SnapshotTime at={data.collectedAt}/>
      </div>
      {!data.full && <p className="text-xs text-text-dim">{t('recovery.limited')}</p>}
      {data.full && <div className="grid gap-3 break-all text-xs sm:grid-cols-3">
        <div className="space-y-1"><p className="text-text-dim">Velero / {data.velero}</p>
          {data.locations.map(l => <div key={l.uid} className="flex flex-wrap items-center gap-2">{l.name}<Phase value={l.phase}/>{l.readOnly && t('recovery.readOnly')}</div>)}
        </div>
        <div><p className="text-text-dim">VolumeSnapshotClass</p>{data.classes.join(' · ') || '—'}</div>
        <div><p className="text-text-dim">CSIDriver</p>{data.drivers.join(' · ') || '—'}</div>
      </div>}
      <SourceBadges sources={data.sources}/>
    </Card>
    <Card className="min-w-0 break-all py-3 text-sm">
      <h2 className="px-4 pb-2 font-semibold">{t('recovery.claims')} · {t('claim.snapshots')}</h2>
      {!data.claims.length && !data.snapshots.length && <EmptyState>{t('report.noData')}</EmptyState>}
      <ReportRows rows={data.claims} limit={6}>{row => <div key={row.uid} className="flex flex-wrap items-center gap-2 border-t border-line px-4 py-2">
        <Link className="text-cyan hover:underline" to={'/persistentvolumeclaims/' + data.namespace + '/' + row.name + '/diagnosis?' + new URLSearchParams({ targetCluster: data.clusterId, evidenceUid: row.uid })}>{row.name}</Link>
        <Badge>{row.phase}</Badge><span className="text-xs text-text-dim">{row.storageClass}</span>{row.sample && <Badge tone="accent">recovery-sample</Badge>}
      </div>}</ReportRows>
      <ReportRows rows={data.snapshots} limit={6}>{row => <div key={row.uid} className="flex flex-wrap items-center gap-2 border-t border-line px-4 py-2">
        {row.name}<Volume row={row}/>
      </div>}</ReportRows>
    </Card>
    {data.full && <Card className="min-w-0 py-4 text-sm">
      <div className="flex flex-wrap items-center justify-between gap-2 px-4">
        <h2 className="font-semibold">{t('recovery.points')}</h2>
        {data.canManage && <Button disabled={!canBackup} onClick={() => select({ backup: true })}><DatabaseBackup size={15}/>{t('recovery.backup')}</Button>}
      </div>
      {data.canManage && <p className="my-2 break-words px-4 text-xs leading-5 text-text-dim">{t('recovery.prepare')} {t('recovery.limitations')}</p>}
      {!data.points.length && <EmptyState>{t('recovery.noData')}</EmptyState>}
      <ReportRows rows={data.points}>{point => {
        const gaps = missingClaims(point, data.claims)
        return <article key={point.uid} className="space-y-2 break-all border-t border-line px-4 py-3">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <h3 className="font-medium">{point.name} <Phase value={point.phase}/></h3>
            {point.canRestore && <Button variant="outline" onClick={() => select({ point })}>{t('recovery.restore')}</Button>}
          </div>
          <p className="text-xs text-text-dim">{point.location} · {date(point.startedAt)} → {date(point.completedAt)}
            {point.expiresAt && Date.parse(point.expiresAt) <= Date.parse(data.collectedAt) && <Badge tone="warn">{t('recovery.stale')}</Badge>}
          </p>
          {!point.volumes.length && <p className="text-xs text-warn">{t('recovery.noEvidence')}</p>}
          {point.volumes.map(row => <Volume row={row} key={row.uid}/>)}
          {!!gaps.length && <p className="text-xs text-text-dim">{t('recovery.uncovered')} · {gaps.slice(0, 6).join(', ')}{gaps.length > 6 && ' … (' + gaps.length + ')'}</p>}
        </article>
      }}</ReportRows>
    </Card>}
    {data.canManage && <Card className="min-w-0 space-y-2 py-4 text-sm">
      <h2 className="px-4 font-semibold">{t('recovery.runs')}</h2>
      {!data.runs.length && <EmptyState>{t('recovery.noDrill')}</EmptyState>}
      <ReportRows rows={data.runs}>{run => <article key={run.id} className="space-y-2 break-all border-t border-line px-4 py-3">
        <div className="flex flex-wrap items-center gap-2">
          <h3 className="font-medium">{run.id}</h3>
          <Phase value={run.phase}/>
          <Badge tone={run.state === 'passed' ? 'ok' : run.state === 'submitted' ? 'neutral' : 'warn'}>{t('recovery.' + run.state)}</Badge>
          {run.download && <span className="text-xs">DataDownload · <Phase value={run.download}/></span>}
          {run.action === 'restore' && <Button variant="outline" onClick={() => setDrillId(run.id)}>
            <CalendarCheck size={16}/>{t('drill.title')}
          </Button>}
          {!run.verifiedAt && run.target && run.phase === 'Completed' && run.download === 'Completed' &&
            <Button variant="outline" onClick={() => select({ run })}><ShieldCheck size={16}/>{t('recovery.verify')}</Button>}
        </div>
        <p className="text-xs text-text-dim">{date(run.createdAt)} · {run.claim} {run.target && ' → ' + run.target} · {t('recovery.time')} {date(run.sampleAt)}</p>
        {run.verifiedAt && <>
          <div className="flex flex-wrap gap-2">
            <Badge tone="accent">{t(run.simulated ? 'recovery.simulated' : 'recovery.reported')}</Badge>
            <Badge tone={run.checksumOK ? 'ok' : 'danger'}>{t('recovery.checksum')} {run.checksumOK ? '✓' : '✕'}</Badge>
            <Badge tone={run.readWriteOK ? 'ok' : 'danger'}>{t('recovery.rw')} {run.readWriteOK ? '✓' : '✕'}</Badge>
            <Badge tone={run.appReady ? 'ok' : 'danger'}>{t('recovery.ready')} {run.appReady ? '✓' : '✕'}</Badge>
          </div>
          <p className="text-xs">RPO {run.rpoSeconds}s / {run.rpoLimit}s · RTO {run.rtoSeconds}s / {run.rtoLimit}s</p>
        </>}
      </article>}</ReportRows>
      <p className="px-4 text-xs text-text-dim">{t('recovery.timeHelp')}</p>
    </Card>}
    {drill && <DrillEvidenceDialog report={data} run={drill} close={() => setDrillId(undefined)}/>}
    {selected && <DrillForm data={data} refresh={refresh} selected={selected} close={() => select(undefined)}/>}
  </>
}

export default function VolumeRecoveryPage() {
  const { t } = useTranslation()
  const { user } = useAuth()
  const { clusterId, activeCluster, clusterError, switching } = useCluster()
  const { namespace } = useNamespace()
  const account = user?.id ?? user?.username
  const q = useQuery({
    queryKey: ['volume-recovery', clusterId, namespace, account],
    queryFn: ({ signal }) => recoveryReport(clusterId, namespace, signal),
    enabled: !!activeCluster && !clusterError && !switching && !!namespace,
    retry: false, gcTime: 0, refetchOnWindowFocus: false,
  })
  const data = q.isEnabled && q.isSuccess ? q.data : undefined
  const refresh = () => q.refetch()
  return <div className="min-w-0 space-y-4 pb-12">
    <PageHeader title={t('recovery.title')} subtitle={t('recovery.summary')}
      action={<ReportTools name="volume-recovery" data={data} busy={q.isFetching || !q.isEnabled} refresh={refresh}/>}/>
    <ResourceQueryNotice query={q}/>
    {q.isLoading && <EmptyState>{t('common.loading')}</EmptyState>}
    {!q.isEnabled && !switching && <EmptyState>{t(!namespace ? 'recovery.select' : 'topology.pickCluster')}</EmptyState>}
    {data && <Inventory key={[clusterId, namespace, account].join('/')} data={data} refresh={refresh}/>}
  </div>
}
