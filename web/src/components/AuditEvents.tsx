import { useState } from 'react'
import { Link } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { ChevronRight } from 'lucide-react'
import type { AuditEvent } from '@/lib/audit'
import { regionLabel } from '@/lib/geoRegion'
import { Badge } from './ui'
import { ChangeTable } from './ChangePreview'

function shortUA(ua: string): string {
  if (!ua) return '-'
  // Keep browser / OS hints readable without dumping the full UA string.
  const chrome = ua.match(/Chrome\/([\d.]+)/)
  const firefox = ua.match(/Firefox\/([\d.]+)/)
  const safari = !chrome && ua.match(/Version\/([\d.]+).*Safari/)
  const edge = ua.match(/Edg\/([\d.]+)/)
  const browser = edge
    ? `Edge ${edge[1]}`
    : chrome
      ? `Chrome ${chrome[1]}`
      : firefox
        ? `Firefox ${firefox[1]}`
        : safari
          ? `Safari ${safari[1]}`
          : ua.slice(0, 48)
  const os = ua.includes('Windows')
    ? 'Windows'
    : ua.includes('Mac OS')
      ? 'macOS'
      : ua.includes('Android')
        ? 'Android'
        : ua.includes('iPhone') || ua.includes('iPad')
          ? 'iOS'
          : ua.includes('Linux')
            ? 'Linux'
            : ''
  return os ? `${browser} · ${os}` : browser
}

function resultTone(result: string, status?: number): 'ok' | 'danger' | 'warn' | 'accent' {
  const r = (result || '').toLowerCase()
  if (r === 'failed' || r === 'failure' || r === 'denied' || (status != null && status >= 400)) return 'danger'
  if (r === 'success' || r === 'ok' || r === 'allowed' || (status != null && status >= 200 && status < 400)) return 'ok'
  if (status != null) return 'warn'
  return 'accent'
}

const grid = 'grid grid-cols-[1rem_minmax(0,1fr)_auto] items-center gap-2 px-3 md:grid-cols-[1rem_6.75rem_minmax(0,1fr)_minmax(0,0.6fr)_6rem] md:gap-3 md:px-4 xl:grid-cols-[1rem_7.25rem_minmax(0,1.5fr)_minmax(0,0.8fr)_minmax(0,0.9fr)_7.25rem]'

function AuditEntry({ row, cluster }: { row: AuditEvent; cluster?: string }) {
  const { t, i18n } = useTranslation()
  const [open, setOpen] = useState(false)
  const d = row.details
  const actor = row.username || (row.user_id ? '#' + row.user_id : '—')
  const location = regionLabel(row, t)
  const result = row.result || ''
  const label = ['success', 'ok', 'failed', 'failure', 'denied', 'allowed'].includes(result)
    ? t('audit.resultValue.' + result) : result
  const time = new Date(row.created_at)
  const stamp = time.toLocaleTimeString(i18n.language, { hour12: false })
  const date = time.toLocaleDateString(i18n.language)
  const scope = [cluster, d?.namespace].filter(Boolean).join(' / ')
  const kind = row.path?.match(/^\/api\/v1\/(?:namespaces\/[^/]+\/)?([^/]+)/)?.[1]
  const target = d?.object_name ? [kind, d.object_name].filter(Boolean).join(' / ') : row.path || row.resource
  const method = row.method || row.action
  const section = 'audit-event-' + row.id
  const stage = d?.change_stage ? t('audit.' + d.change_stage) : d?.decision ? t('audit.' + d.decision) : ''
  return <li>
    <button type="button" aria-expanded={open} aria-controls={open ? section : undefined}
      className={grid + ' w-full py-3 text-left text-xs transition-colors hover:bg-cyan-faint focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-cyan ' + (open ? 'bg-cyan-faint' : '')}
      onClick={() => setOpen(!open)}>
      <ChevronRight size={15} className={open ? 'rotate-90 text-cyan' : 'text-text-dim'}/>
      <span className="hidden tabular-nums md:block">{stamp}<span className="mt-1 block text-[11px] text-text-dim">{date}</span></span>
      <span className="min-w-0">
        <span className="flex min-w-0 items-center gap-2 font-mono">
          <span className="max-w-28 shrink-0 truncate text-[11px] font-semibold text-cyan">{method}</span>
          <span className="truncate" title={row.path || target}>{target}</span>
        </span>
        <span className="mt-1 block truncate text-[11px] text-text-dim" title={scope}>
          {[stage, scope, row.method && !scope && row.resource].filter(Boolean).join(' · ') || '—'}
        </span>
        <span className="mt-1 block truncate text-[11px] text-text-dim md:hidden">{date} {stamp} · {actor}</span>
      </span>
      <span className="hidden truncate md:block" title={actor}>{actor}
        <span className="mt-1 block truncate text-[11px] text-text-dim">{row.action === 'api_request' ? row.resource_id : row.action}</span>
      </span>
      <span className="hidden truncate text-text-dim xl:block">{row.ip_address || '—'}
        <span className="mt-1 block truncate text-[11px]" title={row.user_agent}>{location} · {shortUA(row.user_agent || '')}</span>
      </span>
      <span className="justify-self-end"><Badge tone={resultTone(result, row.status_code)}>
        {[row.status_code, label].filter(Boolean).join(' · ') || '—'}
      </Badge></span>
    </button>
    {open && <div id={section} className="min-w-0 space-y-3 bg-mist p-3 text-xs sm:p-4">
      <div className="flex flex-wrap items-center gap-2 break-all">
        <span className="font-mono">{[method, row.path || target].join(' ')}</span>
        {row.duration_ms != null && <span className="text-text-dim">{t('audit.duration', { ms: row.duration_ms })}</span>}
        {stage && <Badge tone="accent">{stage}</Badge>}
      </div>
      <dl className="grid gap-3 break-all sm:grid-cols-2 xl:grid-cols-3">
        {[
          [t('audit.target'), [d?.cluster_id, d?.namespace].filter(Boolean).join(' / ')],
          [t('audit.objectUid'), d?.object_uid],
          [t('audit.colUser'), actor],
          [t('audit.colIp'), [row.ip_address, location, row.isp].filter(Boolean).join(' · ')],
          [t('audit.colClient'), row.user_agent],
          [t('audit.colAction'), [row.action, row.resource, row.resource_id].filter(Boolean).join(' / ')],
        ].map(([name, value]) => value && <div key={name}>
          <dt className="mb-1 text-text-dim">{name}</dt><dd>{value}</dd>
        </div>)}
      </dl>
      {(d?.approval_id || d?.batch_id) && <div className="flex flex-wrap gap-3 break-all text-cyan">
        {d.approval_id && <Link to={'/approvals?id=' + encodeURIComponent(d.approval_id)}>{t('audit.approvalId')} · {d.approval_id} →</Link>}
        {d.batch_id && <Link to={'/audit?batch_id=' + encodeURIComponent(d.batch_id)}>{t('audit.batchId')} · {d.batch_id} →</Link>}
      </div>}
      {d?.changes?.length ? <ChangeTable rows={d.changes} headers={[t('yamlEdit.live'), t('yamlEdit.draft'), t('release.admitted')]} /> : null}
      {d?.changes_limited && <p className="text-warn">{t('audit.limited')}</p>}
      <details>
        <summary className="cursor-pointer text-cyan">{t('audit.detailsJson')}</summary>
        <pre className="mt-2 max-h-56 overflow-auto rounded-md border border-line bg-panel-solid p-3 font-mono text-[11px] leading-relaxed whitespace-pre-wrap break-all">
          {JSON.stringify(d || {}, null, 2)}
        </pre>
      </details>
    </div>}
  </li>
}

export function AuditEvents({ rows, clusters }: { rows: AuditEvent[]; clusters: Map<string, string> }) {
  const { t } = useTranslation()
  return <>
    <div aria-hidden="true" className={grid + ' hud-label hidden border-b border-line bg-mist py-2.5 md:grid'}>
      <span/><span>{t('audit.colTime')}</span><span>{t('audit.colResource')} / {t('audit.target')}</span>
      <span>{t('audit.colUser')}</span><span className="hidden xl:block">{t('audit.colClient')}</span>
      <span className="text-right">{t('audit.colResult')}</span>
    </div>
    <ul className="divide-y divide-line">
      {rows.map(row => <AuditEntry key={row.id} row={row}
        cluster={clusters.get(row.details?.cluster_id || '') || row.details?.cluster_id} />)}
    </ul>
  </>
}
