import { useEffect, useMemo, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Download, Pause, Play, RefreshCw, Trash2 } from 'lucide-react'
import { buildPodWsUrl, podContainers } from '@/api/resources'
import { useCluster } from '@/store/cluster'
import { getClusterId } from '@/lib/api'
import { Badge, Button } from '@/components/ui'

type Source = { name: string; uid: string; container: string }
type Line = { id: number; source: string; text: string }
type State = 'connecting' | 'open' | 'closed' | 'failed' | 'retrying'
type Sample = { container: string; previous: boolean }
type Props = { evidence?: Sample; namespace: string; podName: string; uid?: string; containers: { name: string }[] } | { namespace: string; pods: any[] }

export function PodLogs(props: Props) {
  const { clusterId } = useCluster()
  const sources: Source[] = 'pods' in props
    ? props.pods.flatMap(p => podContainers(p).map(c => ({ name: p.metadata.name, uid: p.metadata.uid, container: c.name })))
    : props.containers.map(c => ({ name: props.podName, uid: props.uid || '', container: c.name }))
  const scope = [clusterId, props.namespace, 'pods' in props ? '' : props.podName].join('/')
  const sample = 'evidence' in props ? props.evidence : undefined
  const initial = sample?.container && sources.find(s => s.container === sample.container)
  if ((sample?.container || sample?.previous) && !initial) return <MissingContainer />
  return <Streams sample={sample} key={scope + JSON.stringify(sample)} clusterId={clusterId} namespace={props.namespace} sources={sources} />
}

function MissingContainer() {
  const { t } = useTranslation()
  return <p className="p-4 text-sm text-warn" role="alert">{t('investigation.missingContainer')}</p>
}

function Streams({ clusterId, namespace, sources, sample }: { sample?: Sample; clusterId: string; namespace: string; sources: Source[] }) {
  const { t } = useTranslation()
  const [selected, setSelected] = useState<string[]>(() => sample?.container && sources.length ? [sources[0].name + '/' + sample.container] : [])
  const [tail, setTail] = useState(sample ? 80 : 200)
  const [sinceSeconds, setSinceSeconds] = useState(sample ? 1800 : 0)
  const [timestamps, setTimestamps] = useState(true)
  const [follow, setFollow] = useState(!sample)
  const [previous, setPrevious] = useState(!!sample?.previous)
  const [filter, setFilter] = useState('')
  const [paused, setPaused] = useState(false)
  const [lines, setLines] = useState<Line[]>([])
  const [states, setStates] = useState<Record<string, State>>({})
  const [bump, setBump] = useState(0)
  const pre = useRef<HTMLPreElement>(null)
  const clear = useRef(() => {})
  const auto = useRef(true)
  const options = sources.map(s => ({ ...s, key: s.name + '/' + s.container }))
  const valid = selected.filter(key => options.some(s => s.key === key))
  const keys = valid.length ? valid : options.slice(0, 1).map(s => s.key)
  const streamKey = JSON.stringify(keys.map(key => options.find(s => s.key === key)))

  useEffect(() => {
    const streams: Source[] = JSON.parse(streamKey)
    let stopped = false, dirty = false, serial = 0, size = 0
    const timers = new Set<number>()
    const sockets = new Set<WebSocket>()
    const queue: Line[] = []
    clear.current = () => { queue.length = 0; size = 0; setLines([]) }
    setLines([])
    setStates({})
    auto.current = true
    const publish = window.setInterval(() => {
      if (dirty) { setLines(queue.slice()); dirty = false }
    }, 120)
    for (const { name, uid, container } of streams) {
      const source = name + '/' + container
      let attempts = 0
      const status = (state: State) => {
        if (!stopped) setStates(last => ({ ...last, [source]: state }))
      }
      const append = (text: string) => {
        if (stopped) return
        queue.push({ source, id: ++serial, text })
        size += text.length
        while (queue.length > 3000 || (size > 2_000_000 && queue.length > 1)) size -= queue.shift()!.text.length
        dirty = true
      }
      const connect = () => {
        if (stopped || !clusterId || clusterId !== getClusterId()) return
        status('connecting')
        const ws = new WebSocket(buildPodWsUrl('logs', namespace, name, {
          container, uid, tailLines: tail, sinceSeconds: sinceSeconds || undefined, timestamps, follow: follow && !previous, previous,
        }))
        sockets.add(ws)
        ws.onopen = () => status('open')
        ws.onmessage = e => { if (typeof e.data === 'string') append(e.data) }
        ws.onclose = e => {
          sockets.delete(ws)
          if (stopped) return
          if (follow && !previous && (e.code === 1006 || e.code === 1011) && attempts < 3) {
            status('retrying')
            const delay = 1000 * 2 ** attempts++
            timers.add(window.setTimeout(() => { append('# ' + t('streams.replay')); connect() }, delay))
          } else status(e.code === 1000 ? 'closed' : 'failed')
        }
      }
      connect()
    }
    return () => {
      stopped = true
      window.clearInterval(publish)
      timers.forEach(timer => window.clearTimeout(timer))
      sockets.forEach(ws => ws.close(1000, 'cleanup'))
    }
  }, [streamKey, clusterId, namespace, tail, sinceSeconds, timestamps, follow, previous, bump, t])

  const visible = useMemo(() => filter ? lines.filter(line =>
    (line.source + ' ' + line.text).toLowerCase().includes(filter.toLowerCase())) : lines, [lines, filter])
  useEffect(() => {
    if (pre.current && auto.current && !paused) pre.current.scrollTop = pre.current.scrollHeight
  }, [visible, paused])
  function download() {
    const link = document.createElement('a')
    link.href = URL.createObjectURL(new Blob(visible.map(l => '[' + l.source + '] ' + l.text + '\n'), { type: 'text/plain' }))
    link.download = namespace + '-logs.txt'
    link.click()
    window.setTimeout(() => URL.revokeObjectURL(link.href), 1000)
  }
  return <div className="flex h-[min(66vh,720px)] min-h-[380px] flex-col">
    <div className="max-h-[60%] space-y-2 overflow-y-auto border-b border-line p-3 text-xs">
      <div className="grid grid-cols-2 items-center gap-2 lg:grid-cols-[minmax(0,1.3fr)_minmax(0,1fr)_9rem_10rem]">
        <select className="hud-field col-span-2 min-w-0 lg:col-span-1" aria-label={t('streams.add')} value="" disabled={keys.length >= 6}
          onChange={e => setSelected([...keys, e.currentTarget.value])}>
          <option value="" disabled>{t('streams.add')} · {keys.length}/6</option>
          {options.map(s => <option key={s.key} value={s.key} disabled={keys.includes(s.key)}>{s.key}</option>)}
        </select>
        <input className="hud-field col-span-2 min-w-0 lg:col-span-1" type="search" placeholder={t('streams.search')} value={filter} onChange={e => setFilter(e.target.value)} />
        <select className="hud-field min-w-0" aria-label={t('streams.time')} value={sinceSeconds} onChange={e => setSinceSeconds(Number(e.target.value))}>
          <option value={0}>{t('streams.time')}</option>
          {[5, 15, 30, 60, 360, 1440].map(minutes => <option key={minutes} value={minutes * 60}>
            {minutes < 60 ? t('streams.minutes', { n: minutes }) : t('streams.hours', { n: minutes / 60 })}
          </option>)}
        </select>
        <select className="hud-field min-w-0" aria-label={t('streams.tail')} value={tail} onChange={e => setTail(Number(e.target.value))}>
          {[50, 80, 200, 500, 1000, 3000].map(n => <option key={n} value={n}>{t('streams.tail')} {n}</option>)}
        </select>
      </div>
      <div className="flex flex-wrap items-center gap-3">
        <label><input type="checkbox" checked={previous} onChange={e => setPrevious(e.target.checked)} /> {t('streams.previous')}</label>
        <label><input type="checkbox" checked={!previous && follow} disabled={previous} onChange={e => setFollow(e.target.checked)} /> {t('streams.follow')}</label>
        <label><input type="checkbox" checked={timestamps} onChange={e => setTimestamps(e.target.checked)} /> {t('streams.timecodes')}</label>
        <div className="ml-auto flex gap-1">
          <Button variant="ghost" className="p-2" title={t(paused ? 'streams.resume' : 'streams.pause')} onClick={() => { auto.current = true; setPaused(!paused) }}>{paused ? <Play size={15}/> : <Pause size={15}/>}</Button>
          <Button variant="ghost" className="p-2" title={t('streams.retry')} onClick={() => setBump(n => n + 1)}><RefreshCw size={15}/></Button>
          <Button variant="ghost" className="p-2" title={t('streams.download')} disabled={!visible.length} onClick={download}><Download size={15}/></Button>
          <Button variant="ghost" className="p-2" title={t('streams.clear')} onClick={() => clear.current()}><Trash2 size={15}/></Button>
        </div>
      </div>
      <div className="flex flex-wrap gap-1">
        {keys.map(key => <button key={key} className="max-w-full break-all text-left" title={t('streams.remove')} disabled={keys.length < 2}
          onClick={() => setSelected(keys.filter(k => k !== key))}>
          <Badge tone={states[key] === 'failed' ? 'danger' : states[key] === 'open' ? 'ok' : 'neutral'}>
            {key} · {t('streams.' + (states[key] || 'connecting'))}{keys.length > 1 ? ' ×' : ''}
          </Badge>
        </button>)}
      </div>
    </div>
    <pre ref={pre} onScroll={e => { const el = e.currentTarget; auto.current = el.scrollTop + el.clientHeight >= el.scrollHeight - 24 }}
      className="term-surface m-0 min-h-0 flex-1 overflow-auto px-4 py-3 font-mono text-xs leading-5 whitespace-pre-wrap break-all">
      {visible.length ? visible.map(l => <div key={l.id}><span className="opacity-65">[{l.source}] </span>
        <span className={/\b(error|fatal|panic)\b/i.test(l.text) ? 'text-danger' : /\bwarn(ing)?\b/i.test(l.text) ? 'text-warn' : ''}>{l.text}</span></div>) : t('streams.empty')}
    </pre>
    <div className="px-3 py-2 text-xs text-text-dim">{visible.length} / {lines.length} · {t('streams.limit')}</div>
  </div>
}
