import { useLayoutEffect, useRef, useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { pluginEntry } from '@/api/plugins'
import { pluginDocument, pluginTitle, type ObjectCoordinates, type Plugin } from '@/lib/plugins'
import { useCluster } from '@/store/cluster'
import { useAuth } from '@/store/auth'
import { Button } from '@/components/ui'

type Props = { plugin: Plugin; object?: ObjectCoordinates }

function IsolatedFrame({ plugin, object, html, clusterId, retry }: Props & {
  html: string; clusterId: string; retry: () => void
}) {
  const { t, i18n } = useTranslation()
  const frame = useRef<HTMLIFrameElement>(null)
  const [state, setState] = useState<'waiting' | 'ready' | 'failed'>('waiting')
  const doc = pluginDocument(plugin, html, i18n.language, clusterId, object)

  useLayoutEffect(() => {
    const timeout = setTimeout(() => setState(s => s === 'waiting' ? 'failed' : s), 7_000)
    const receive = (event: MessageEvent) => {
      if (event.origin !== 'null' || !frame.current || event.source !== frame.current.contentWindow) return
      if (event.data === 'ck:plugin:error') setState('failed')
      if (event.data === 'ck:plugin:ready') setState(s => s === 'failed' ? s : 'ready')
    }
    window.addEventListener('message', receive)
    return () => {
      window.removeEventListener('message', receive)
      clearTimeout(timeout)
    }
  }, [])

  if (state === 'failed') return <PluginFailure retry={retry} />
  return <>
    {state === 'waiting' && <p role="status" className="text-sm text-text-dim">{t('common.loading')}</p>}
    <iframe ref={frame} title={pluginTitle(plugin, i18n.language)} sandbox={doc.sandbox} srcDoc={doc.srcDoc}
      referrerPolicy="no-referrer" allow="camera 'none'; microphone 'none'; geolocation 'none'; clipboard-read 'none'; clipboard-write 'none'"
      onError={() => setState('failed')} onLoad={() => { if (!doc.sandbox) setState('ready') }}
      className={'w-full rounded-lg border border-line bg-panel [color-scheme:inherit] ' + (object ? 'h-80' : 'min-h-[420px] flex-1')} />
  </>
}

function PluginFailure({ retry }: { retry: () => void }) {
  const { t } = useTranslation()
  return <div role="alert" className="flex flex-wrap items-center gap-3 rounded-lg border border-warn/40 p-3 text-sm text-warn">
    {t('pluginAdmin.failed')}
    <Button variant="outline" onClick={retry}>{t('pluginAdmin.retry')}</Button>
  </div>
}

export function PluginPanel({ plugin, object }: Props) {
  const { user } = useAuth()
  const { t, i18n } = useTranslation()
  const { clusterId, clusters } = useCluster()
  const qc = useQueryClient()
  const [attempt, setAttempt] = useState(0)
  const current = clusters.some(c => (c.id || c.name) === clusterId) ? clusterId : ''
  const entry = useQuery({
    queryKey: ['plugin-entry', user?.id, plugin.id, plugin.digest, attempt],
    queryFn: ({ signal }) => pluginEntry(plugin, signal),
    gcTime: 0,
    retry: false,
    refetchOnMount: 'always',
  })
  const retry = () => {
    void qc.invalidateQueries({ queryKey: ['plugins'] })
    setAttempt(n => n + 1)
  }
  if (entry.isError) return <PluginFailure retry={retry} />
  if (!entry.data) return <p role="status" className="text-sm text-text-dim">{t('common.loading')}</p>
  return <IsolatedFrame key={JSON.stringify([plugin.digest, attempt, current, object, i18n.language])}
    plugin={plugin} object={object} html={entry.data.html} clusterId={current} retry={retry} />
}
