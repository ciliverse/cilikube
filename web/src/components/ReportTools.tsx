import { useLayoutEffect, useRef, useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { ChevronLeft, ChevronRight, Download, RefreshCw } from 'lucide-react'
import { getClusterId, getToken } from '@/lib/api'
import { useAuth } from '@/store/auth'
import { Badge, Button } from './ui'

type Snapshot = {
  clusterId: string; collectedAt: string; namespace?: string; name?: string; uid?: string; target?: string
}
type Refresh = () => Promise<{ isSuccess: boolean; data?: Snapshot }>

function scope(data?: Snapshot) {
  return JSON.stringify([data?.clusterId, data?.namespace, data?.name, data?.uid, data?.target])
}

// Batch receipts are generated locally. Live reports must be re-authorized
// and re-collected on each export, even when the page has cached data.
export function ExportButton({ name, data, busy, fetchLatest }: {
  name: string; data?: Snapshot; busy?: boolean; fetchLatest?: Refresh
}) {
  const { t } = useTranslation()
  const { token } = useAuth()
  const [saving, setSaving] = useState(false)
  const [failed, setFailed] = useState(false)
  const lifetime = useRef({ active: false, pending: false })
  const identity = scope(data)
  useLayoutEffect(() => {
    const current = { active: true, pending: false }
    lifetime.current = current
    setFailed(false)
    setSaving(false)
    return () => { current.active = false }
  }, [name, token, identity])
  async function download() {
    const request = lifetime.current
    if (!data || busy || !request.active || request.pending) return
    request.pending = true
    setSaving(true)
    setFailed(false)
    try {
      const active = () => token && getToken() === token && getClusterId() === data.clusterId && request.active
      if (!active()) throw new Error('Session changed')
      const result = fetchLatest ? await fetchLatest() : { isSuccess: true, data }
      const latest = result.data
      // A failed refetch can still carry the previous successful data.
      if (!active() || !result.isSuccess || !latest || scope(latest) !== identity) throw new Error('Report changed')
      const file = new Blob([JSON.stringify(latest, null, 2)], { type: 'application/json' })
      const link = document.createElement('a')
      link.href = URL.createObjectURL(file)
      link.download = [name, latest.clusterId, latest.collectedAt.slice(0, 10)].join('-') + '.json'
      link.click()
      setTimeout(() => URL.revokeObjectURL(link.href), 1000)
    } catch {
      if (request.active) setFailed(true)
    } finally {
      request.pending = false
      if (request.active) setSaving(false)
    }
  }
  return <>
    <Button variant="outline" className="h-9 px-3" disabled={!data || busy || saving} onClick={download}>
      <Download size={15}/>{t('report.export')}
    </Button>
    {failed && <span role="alert" className="max-w-64 text-xs text-danger">{t('report.exportFailed')}</span>}
  </>
}

export function ReportTools({ name, data, refresh, busy }: {
  name: string; data?: Snapshot; refresh: Refresh; busy: boolean
}) {
  const { t } = useTranslation()
  return <>
    <ExportButton data={data} name={name} busy={busy} fetchLatest={refresh} />
    <Button className="h-9 px-3" disabled={busy} onClick={() => void refresh()}>
      <RefreshCw size={15} className={busy ? 'animate-spin' : ''}/>{t('common.refresh')}
    </Button>
  </>
}

export function SourceBadges({ sources }: { sources: Record<string, string> }) {
  const { t } = useTranslation()
  return <div className="flex flex-wrap gap-2">
    {Object.entries(sources).map(([key, state]) => <Badge key={key} tone={state === 'ready' ? 'ok' :
      ['unavailable','invalid','forbidden','truncated','incomplete'].includes(state) ? 'warn' : 'neutral'}>
      {t('report.' + key)} · {t('report.' + state)}
    </Badge>)}
  </div>
}

export function SnapshotTime({ at }: { at: string }) {
  const { t, i18n } = useTranslation()
  return <time className="text-xs text-text-dim" dateTime={at}>{t('report.at')} {new Date(at).toLocaleString(i18n.language)}</time>
}

// Keep the DOM bounded even when a report contains thousands of rows.
// Filtering and export always use the complete returned snapshot.
export function ReportRows<T>({ rows, children, limit = 15 }: {
  rows: T[]; children: (row: T) => ReactNode; limit?: number
}) {
  const { t } = useTranslation()
  const [page, setPage] = useState(0)
  const last = Math.max(0, Math.ceil(rows.length / limit) - 1)
  const index = Math.min(page, last)
  const start = index * limit
  return <>
    {last > 0 && <nav className="flex flex-wrap items-center justify-end gap-2 px-3 text-xs tabular-nums text-text-dim" aria-label={t('resourceList.pagination')}>
      <span>{start + 1}–{Math.min(start + limit, rows.length)} / {rows.length}</span>
      <Button className="size-8 p-0" variant="outline" aria-label={t('resourceList.prev')} disabled={!index}
        onClick={() => setPage(index - 1)}><ChevronLeft size={15}/></Button>
      <Button className="size-8 p-0" variant="outline" aria-label={t('resourceList.next')} disabled={index === last}
        onClick={() => setPage(index + 1)}><ChevronRight size={15}/></Button>
    </nav>}
    {rows.slice(start, start + limit).map(row => children(row))}
  </>
}
