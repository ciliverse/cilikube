import { useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Badge, Button } from '@/components/ui'
import { provisionApi, type PackageMirror, type MirrorCheckInput, type MirrorResult, type ProvisionHost } from '@/api/provision'

type Props = {
  mirrors: PackageMirror[]
  hosts: ProvisionHost[]
  defaultHost?: string
  settings: Omit<MirrorCheckInput, 'mirror_id' | 'host_id'>
  selected: string
  onSelect: (url: string) => void
}

export function PackageMirrorChecks({ hosts, defaultHost, settings, ...props }: Props) {
  const { t } = useTranslation()
  const [target, setTarget] = useState<string>()
  const preferred = target ?? defaultHost
  const hostId = hosts.find((h) => h.id === preferred)?.id || ''
  const input = { ...settings, host_id: hostId }
  return (
    <div className="space-y-2 rounded border border-line p-3">
      <div className="flex flex-wrap items-center gap-3">
        <label className="flex flex-wrap items-center gap-2 text-sm">
          {t('provision.mirrorCheck.from')}
          <select className="rounded border border-line bg-panel-solid px-2 py-1 text-sm" value={hostId} onChange={(e) => setTarget(e.target.value)}>
            <option value="">{t('provision.mirrorCheck.apiServer')}</option>
            {hosts.map((h) => <option key={h.id} value={h.id}>{h.name} · {h.address}</option>)}
          </select>
        </label>
      </div>
      <p className="text-xs text-text-dim">{t(hostId ? 'provision.mirrorCheck.nodeHint' : 'provision.mirrorCheck.serverHint', { version: settings.version })}</p>
      <MirrorResults key={JSON.stringify(input)} input={input} {...props} />
    </div>
  )
}

function MirrorResults({ mirrors, input, selected, onSelect }: Pick<Props, 'mirrors' | 'selected' | 'onSelect'> & { input: Omit<MirrorCheckInput, 'mirror_id'> }) {
  const { t } = useTranslation()
  const [results, setResults] = useState<Partial<Record<string, MirrorResult>>>({})
  const [started, setStarted] = useState(false)
  const active = useRef<AbortController | null>(null)
  useEffect(() => () => active.current?.abort(), [])
  const checking = started && mirrors.some((m) => !results[m.id])
  const canCheck = mirrors.length > 0 && /^v?1\.(2[4-9]|[3-9]\d)\.\d+$/.test(input.version.trim())
  const check = () => {
    active.current?.abort()
    const controller = new AbortController()
    active.current = controller
    setStarted(true)
    setResults({})
    for (const m of mirrors) {
      void provisionApi.checkPackageMirror({ ...input, mirror_id: m.id }, controller.signal)
        .catch((err: Error): MirrorResult => ({ status: 'error', detail: err.message }))
        .then((r) => {
          if (!controller.signal.aborted) setResults((prev) => ({ ...prev, [m.id]: r }))
        })
    }
  }
  return (
    <div className="space-y-2">
      <Button type="button" variant="outline" disabled={checking || !canCheck} onClick={check}>
        {t(checking ? 'provision.mirrorCheck.checking' : 'provision.mirrorCheck.check')}
      </Button>
      {started ? (
        <ul className="divide-y divide-line" aria-live="polite">
          {mirrors.map((m) => {
            const r = results[m.id]
            const status = r?.status ?? 'checking'
            return (
              <li key={m.id} className="flex flex-wrap items-center gap-x-3 gap-y-1 py-2 text-xs">
                <div className="min-w-0 flex-1">
                  <p className="font-medium text-text">{t(`provision.mirrorName.${m.id}`)}</p>
                  <p className="break-all text-text-dim">{m.url}</p>
                  {r?.detail ? <p className="break-words text-text-dim">{r.detail}</p> : null}
                </div>
                {r?.format ? <span>{r.format}</span> : null}
                {r?.elapsed_ms != null ? <span>{(r.elapsed_ms / 1000).toFixed(1)} s</span> : null}
                <Badge tone={status === 'available' ? 'ok' : status === 'checking' ? 'neutral' : 'warn'}>{t(`provision.mirrorCheck.status.${status}`)}</Badge>
                {status === 'available' ? (
                  <Button type="button" variant="outline" disabled={selected === m.url} onClick={() => onSelect(m.url)}>
                    {t(selected === m.url ? 'provision.mirrorCheck.selected' : 'provision.mirrorCheck.use')}
                  </Button>
                ) : null}
              </li>
            )
          })}
        </ul>
      ) : null}
    </div>
  )
}
