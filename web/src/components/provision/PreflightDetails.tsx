import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import type { PreflightReport, PreflightStatus } from '@/api/provision'
import { Badge } from '@/components/ui'

const tones = { fail: 'danger', warn: 'warn', unknown: 'neutral', skipped: 'neutral', pass: 'ok' } as const
const statuses: PreflightStatus[] = ['fail', 'warn', 'unknown', 'skipped', 'pass']

export function PreflightPreview({ checks }: { checks: unknown }) {
  const { t } = useTranslation()
  if (!Array.isArray(checks) || !checks.length) return null
  return (
    <details className="rounded border border-line px-3 py-2 text-sm">
      <summary className="cursor-pointer font-medium">{t('provision.preflight.preview', { count: checks.length })}</summary>
      <ul className="mt-2 grid list-disc gap-x-5 gap-y-1 pl-5 text-xs text-text-dim sm:grid-cols-2 lg:grid-cols-3">
        {checks.map((key: string) => <li key={key}>{t(`provision.preflight.item.${key}`, { defaultValue: key })}</li>)}
      </ul>
    </details>
  )
}

export function PreflightDetails({ report }: { report: PreflightReport }) {
  const { t } = useTranslation()
  const [onlyIssues, setOnlyIssues] = useState(false)
  const { items } = report
  const counts = new Map<PreflightStatus, number>()
  for (const item of items) counts.set(item.status, (counts.get(item.status) || 0) + 1)
  const hasIssues = counts.has('fail') || counts.has('warn') || counts.has('unknown')
  const visibleItems = onlyIssues && hasIssues ? items.filter((c) => c.status !== 'pass' && c.status !== 'skipped') : items
  const valueText = (value?: string) => {
    if (!value) return '—'
    return /^[a-z_]+$/.test(value) ? t(`provision.preflight.value.${value}`, { defaultValue: value }) : value
  }
  return (
    <details className="rounded border border-line bg-panel-solid px-3 py-2 text-sm">
      <summary className="cursor-pointer">
        <span className="mr-2 font-medium">{t('provision.preflight.details', { count: items.length })}</span>
        <span className="inline-flex flex-wrap gap-1 align-middle">
          {statuses.filter((s) => counts.has(s)).map((s) => (
            <Badge key={s} tone={tones[s]}>{t(`provision.preflight.status.${s}`)} {counts.get(s)}</Badge>
          ))}
        </span>
      </summary>
      <p className="my-2 text-xs text-text-dim">
        {t(`provision.preflight.role.${report.role || 'inventory'}`)}{report.version ? ` · Kubernetes ${report.version}` : ''}
      </p>
      {hasIssues ? (
        <label className="mb-2 flex items-center gap-2 text-xs">
          <input type="checkbox" checked={onlyIssues} onChange={(e) => setOnlyIssues(e.target.checked)} />
          {t('provision.preflight.onlyIssues')}
        </label>
      ) : null}
      <div className="overflow-x-auto">
        <table className="w-full text-left text-xs">
          <thead className="text-text-dim">
            <tr>{['itemLabel', 'result', 'observed', 'expected'].map((k) => <th key={k} scope="col" className="px-2 py-1.5">{t(`provision.preflight.${k}`)}</th>)}</tr>
          </thead>
          <tbody className="divide-y divide-line">
            {visibleItems.map((item) => (
              <tr key={item.key} className="align-top">
                <th scope="row" className="px-2 py-2 font-medium">{t(`provision.preflight.item.${item.key}`, { defaultValue: item.key })}</th>
                <td className="px-2 py-2"><Badge tone={tones[item.status]}>{t(`provision.preflight.status.${item.status}`)}</Badge></td>
                <td className="px-2 py-2 break-words">{valueText(item.value)}</td>
                <td className="max-w-md px-2 py-2 text-text-dim">
                  {item.expected ? valueText(item.expected) : t(`provision.preflight.rule.${item.key}`, { defaultValue: '—' })}
                  {item.message ? <p className="mt-1 break-words text-text">{item.message}</p> : null}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </details>
  )
}
