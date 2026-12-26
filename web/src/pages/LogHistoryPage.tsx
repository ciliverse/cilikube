import { useEffect, useId, useRef, useState, type FormEvent } from 'react'
import { isAxiosError } from 'axios'
import { useTranslation } from 'react-i18next'
import { useSearchParams } from 'react-router-dom'
import { Clock3, ExternalLink, FileSearch, Search, X } from 'lucide-react'
import { queryHistory, type LogHistory } from '@/api/logHistory'
import { getToken } from '@/lib/api'
import { historyWindow, trustedTrace, validFilters, validIncidentID, validPodUID, type HistoryFilters } from '@/lib/logHistory'
import { useAuth } from '@/store/auth'
import { useCluster } from '@/store/cluster'
import { useNamespace } from '@/store/namespace'
import { validLabel, validResourceName } from '@/lib/kubeName'
import { IncidentContext } from '@/components/IncidentContext'
import { ReportRows } from '@/components/ReportTools'
import { Badge, Button, Card, EmptyState, HudSelect, Input, PageHeader } from '@/components/ui'

function Results({ data }: { data: LogHistory }) {
  const { t, i18n } = useTranslation()
  const [traces, setTraces] = useState(false)
  const rows = traces ? data.lines.filter(line => line.traceId) : data.lines
  const time = (s: string) => new Date(s).toLocaleString(i18n.language, { hour12: false })
  if (data.state !== 'ready') {
    const reason = ['unconfigured','tooLarge','throttled','invalid','unavailable','forbidden','noData','identityUnavailable'].includes(data.state) ? data.state : 'unavailable'
    return <Card><div role="status"><EmptyState>{t('logsHistory.state.' + reason)}</EmptyState></div></Card>
  }
  return <Card className="min-w-0 overflow-hidden">
    <div className="flex flex-wrap items-center gap-3 border-b border-line px-4 py-3 text-xs">
      <Badge tone="accent">{data.namespace} · {rows.length} / {data.lines.length}</Badge>
      <span className="text-text-dim">{time(data.start)} – {time(data.end)}</span>
      <label className="ml-auto flex items-center gap-2">
        <input type="checkbox" checked={traces} onChange={e => setTraces(e.target.checked)} />
        {t('logsHistory.withTrace')}
      </label>
      {data.limited && <p role="status" className="basis-full text-warn">{t('logsHistory.limited')}</p>}
    </div>
    {rows.length === 0 ? <EmptyState>{t('report.noData')}</EmptyState> :
      <div className="space-y-1.5 bg-mist/30 py-3">
        <ReportRows key={String(traces)} rows={rows} limit={40}>{(line) => {
          const link = trustedTrace(line.traceLink, line.traceId)
          return <article key={data.lines.indexOf(line)} className="min-w-0 border-b border-line px-4 py-2 last:border-b-0">
            <div className="mb-1 flex flex-wrap items-baseline gap-x-3 gap-y-1 text-xs">
              <time dateTime={line.at} title={line.at} className="text-text-dim tabular-nums">{time(line.at)}</time>
              <span className="break-all font-medium">{[line.pod, line.container, line.app].filter(Boolean).join(' / ') || '—'}</span>
              {line.traceId && (link ?
                <a href={link} target="_blank" rel="noreferrer noopener" className="max-w-full break-all font-mono text-cyan hover:underline">
                  Trace {line.traceId} <ExternalLink className="inline" size={12} aria-hidden />
                </a> : <span className="max-w-full break-all font-mono text-text-dim">Trace {line.traceId}</span>)}
              {line.shortened && <Badge tone="warn">{t('logsHistory.shortened')}</Badge>}
            </div>
            <pre className="max-h-64 overflow-auto whitespace-pre-wrap break-all font-mono text-xs leading-5 [overflow-wrap:anywhere]">{line.text}</pre>
          </article>
        }}</ReportRows>
      </div>}
  </Card>
}

function SearchForm({ clusterId }: { clusterId: string }) {
  const { t } = useTranslation()
  const { namespace, namespaces } = useNamespace()
  const { token } = useAuth()
  const [params] = useSearchParams()
  const listId = useId()
  const pinned = params.get('targetCluster') === clusterId
  const at = pinned ? params.get('at') : null
  const incident = pinned ? params.get('incident') : null
  const podUid = pinned ? params.get('podUid') || undefined : undefined
  const locked = !!(incident || podUid)
  const [form, setForm] = useState<HistoryFilters>(() => ({
    ...historyWindow(60, Date.now(), at),
    namespace: pinned ? params.get('namespace') ?? namespace : namespace,
    pod: pinned ? params.get('pod') || '' : '', container: pinned ? params.get('container') || '' : '',
    app: '', contains: '', limit: 200, podUid,
  }))
  const [preset, setPreset] = useState<number | 'around' | null>(at ? 'around' : 60)
  const results = useRef<HTMLDivElement>(null)
  const [data, setData] = useState<LogHistory>()
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const current = useRef<AbortController | undefined>(undefined)
  useEffect(() => () => current.current?.abort(), [])
  useEffect(() => {
    if (data && window.matchMedia('(max-width: 639px)').matches && results.current) {
      results.current.scrollIntoView({ block: 'nearest' })
    }
  }, [data])
  function reset() {
    current.current?.abort()
    current.current = undefined
    setBusy(false)
    setError('')
    setData(undefined)
  }
  function change(next: Partial<HistoryFilters>) {
    reset()
    if ('start' in next || 'end' in next) setPreset(null)
    setForm(prev => ({ ...prev, ...next }))
  }
  function selectWindow(value: number | 'around') {
    change(value === 'around' ? historyWindow(60, Date.now(), at) : historyWindow(value, Date.now()))
    setPreset(value)
  }
  async function submit(event: FormEvent) {
    event.preventDefault()
    reset()
    if (!token || token !== getToken()) return
    const now = Date.now()
    const range = typeof preset === 'number' ? historyWindow(preset, now) : null
    const request = range ? { ...form, ...range } : form
    if (range) setForm(request)
    if (!validFilters(request, now)) return setError('invalid')
    const controller = new AbortController()
    current.current = controller
    setBusy(true)
    try {
      const result = await queryHistory(clusterId, request, controller.signal)
      if (!controller.signal.aborted && token === getToken()) setData(result)
    } catch (err) {
      if (controller.signal.aborted || token !== getToken()) return
      const status = isAxiosError(err) ? err.response?.status : undefined
      setError(status === 403 ? 'forbidden' : status === 400 ? 'invalid' : 'failed')
    } finally {
      if (current.current === controller) {
        current.current = undefined
        setBusy(false)
      }
    }
  }
  if (params.has('podUid') || params.has('incident')) {
    const duplicate = ['targetCluster', 'namespace', 'pod', 'container', 'podUid', 'at', 'incident'].some(key => params.getAll(key).length > 1)
    if (duplicate || !pinned || !validLabel(form.namespace) || (form.pod && !validResourceName(form.pod)) ||
      (form.container && !validLabel(form.container)) || (params.has('at') && !historyWindow(60, Date.now(), at).start) ||
      (params.has('podUid') && (!podUid || !form.pod || !validPodUID(podUid))) ||
      (params.has('incident') && (!incident || !validIncidentID(incident) || !at))) {
      return <p role="alert" className="text-warn">{t('incident.invalid')}</p>
    }
  }
  return <>
    {locked && <IncidentContext clusterId={clusterId} filters={form} incident={incident} at={at} />}
    <Card>
      <form className="min-w-0 space-y-3 p-3 sm:space-y-4 sm:p-4" onSubmit={submit} autoComplete="off">
        <div className="grid min-w-0 grid-cols-2 gap-2 sm:gap-3 xl:grid-cols-4">
          {(['namespace','pod','container','app'] as const).map(field => <label key={field} className="flex min-w-0 flex-col gap-1.5 text-xs font-medium">
            {t('logsHistory.' + field)}
            <Input className="h-9 min-w-0 max-sm:px-2" value={form[field]} required={field === 'namespace'} readOnly={locked && field !== 'app'}
              maxLength={field === 'pod' ? 253 : 63} list={field === 'namespace' ? listId : undefined}
              placeholder={t(field === 'namespace' ? 'logsHistory.enter' : 'report.all')}
              onChange={e => change({ [field]: e.target.value })}/>
          </label>)}
          <datalist id={listId}>{namespaces.map(ns => <option key={ns} value={ns}/>)}</datalist>
        </div>
        <div className="flex flex-wrap items-center gap-1.5 border-t border-line pt-3">
          <Clock3 size={15} className="text-text-dim" aria-hidden/>
          {([15,60,360,1440] as const).map(minutes => <Button type="button" key={minutes} aria-pressed={preset === minutes}
            variant={preset === minutes ? 'primary' : 'outline'} className="h-8 px-2 text-xs"
            onClick={() => selectWindow(minutes)}>
            {t('logsHistory.last' + minutes)}
          </Button>)}
          {at && <Button type="button" className="h-8 px-2 text-xs" aria-pressed={preset === 'around'}
            variant={preset === 'around' ? 'primary' : 'outline'} onClick={() => selectWindow('around')}>{t('logsHistory.around')}</Button>}
        </div>
        <div className="grid min-w-0 grid-cols-2 items-end gap-2 sm:gap-3 xl:grid-cols-[minmax(13rem,1fr)_minmax(13rem,1fr)_minmax(10rem,1.4fr)_7rem_auto]">
          {(['start', 'end'] as const).map(field => <label key={field} className="flex min-w-0 flex-col gap-1.5 text-xs font-medium max-sm:col-span-2">
            {t('logsHistory.' + field)}
            <Input type="datetime-local" required className="h-9 min-w-0 max-w-full px-2" value={form[field]}
              onChange={e => change({ [field]: e.target.value })}/>
          </label>)}
          <label className="flex min-w-0 flex-col gap-1.5 text-xs font-medium max-sm:col-span-2">
            {t('logsHistory.contains')}
            <Input type="search" className="h-9 min-w-0" spellCheck={false} autoComplete="off"
              placeholder={t('logsHistory.literal')} value={form.contains} maxLength={256} onChange={e => change({ contains: e.target.value })}/>
          </label>
          <div className="flex min-w-0 flex-col gap-1.5 text-xs font-medium">
            <span>{t('logsHistory.max')}</span>
            <HudSelect aria-label={t('logsHistory.max')} value={String(form.limit)} onChange={v => change({limit:Number(v)})}
              options={[50,100,200,500].map(n => ({ value:String(n),label:String(n) }))}/>
          </div>
          <Button type="submit" className="h-9 px-3" disabled={busy}><Search size={15}/>{t('common.search')}</Button>
        </div>
        <div className="flex flex-wrap items-center justify-between gap-x-2">
          <p className="text-xs leading-5 text-text-dim">{t(podUid ? 'incident.uidHint' : 'logsHistory.help')}</p>
          <Button type="button" className="h-8 px-2 text-xs" variant="ghost" onClick={() => change({ contains: '' })}>
            <X size={13}/>{t(busy ? 'common.cancel' : 'logsHistory.clear')}
          </Button>
        </div>
      </form>
    </Card>
    {busy && <p role="status" className="p-5 text-sm text-text-dim">{t('common.loading')}</p>}
    {error && <p role="alert" className="break-words text-sm text-danger">{t(error === 'invalid' ? 'logsHistory.invalid' : 'resourceList.' + error)}</p>}
    {data ? <div ref={results} className="scroll-mt-3"><Results data={data}/></div> : !busy && !error && <Card><EmptyState>
      <FileSearch size={23} className="mx-auto mb-3 text-cyan" aria-hidden />{t('logsHistory.empty')}
    </EmptyState></Card>}
  </>
}

export default function LogHistoryPage() {
  const { t } = useTranslation()
  const { clusterId, activeCluster, clusterError } = useCluster()
  const { user } = useAuth()
  const [params] = useSearchParams()
  return <div className="min-w-0 space-y-4 pb-14">
    <PageHeader title={t('logsHistory.title')} subtitle={[activeCluster?.name, t('logsHistory.subtitle')].filter(Boolean).join(' · ')} />
    {clusterId && activeCluster && !clusterError
      ? <SearchForm key={JSON.stringify([clusterId, user?.id ?? user?.username, params.toString()])} clusterId={clusterId}/>
      : <EmptyState>{t(clusterError ? 'resourceList.failed' : 'topology.pickCluster')}</EmptyState>}
  </div>
}
