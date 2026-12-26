import { Link } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import type { Preview } from '@/api/changes'
import { useCluster } from '@/store/cluster'
import { Button, Modal } from './ui'

export function ChangeTable({ rows, headers }: { rows: { field: string; values: string[] }[]; headers: string[] }) {
  const { t } = useTranslation()
  if (!rows.length) return <p className="p-4 text-sm text-text-dim">{t('release.same')}</p>
  return <div className="max-h-[50dvh] overflow-auto rounded-lg border border-line">
    <table className="w-full table-fixed text-left text-xs max-sm:block sm:min-w-[32rem]">
      <thead className="sticky top-0 bg-panel-solid text-text-dim max-sm:sr-only"><tr>
        {[t('yamlEdit.field'), ...headers].map((text, i) => <th className="p-3" key={i}>{text}</th>)}
      </tr></thead>
      <tbody className="max-sm:block">{rows.map(({ field, values }, i) => <tr key={i} className="border-t border-line align-top font-mono max-sm:block">
        <td className="wrap-anywhere p-3 max-sm:block max-sm:py-2">
          {field.split('.').map((part, k) => <span key={k}>{k > 0 && <>.<wbr/></>}{part}</span>)}
        </td>
        {values.slice(0, headers.length).map((value, j) => <td key={j}
          className={'break-all p-3 max-sm:grid max-sm:grid-cols-[6rem_minmax(0,1fr)] max-sm:gap-2 max-sm:py-1.5 ' + (j === 0 ? 'bg-danger/5 text-text-dim' : j === 2 && value !== values[1] ? 'bg-warn/10 text-warn' : 'bg-ok/5 text-ok')}>
          <span aria-hidden="true" className="font-sans text-text-dim sm:hidden">{headers[j]}</span>
          <span>{value}</span>
        </td>)}
      </tr>)}</tbody>
    </table>
  </div>
}

export function ApprovalNotice({ id }: { id: string }) {
  const { t } = useTranslation()
  return <Link role="status" className="block break-all p-3 text-sm text-cyan hover:underline" to={'/approvals?id=' + id}>
    {t('delivery.pending')} · {id} →
  </Link>
}

export function ChangePreview({ result, target, busy, onClose, onConfirm, label }: {
  result?: Preview; target: string; busy: boolean; onClose: () => void; onConfirm: () => void; label?: string
}) {
  const { t } = useTranslation()
  const { activeCluster } = useCluster()
  if (!result) return null
  return <Modal wide open title={t('release.passed')} onClose={() => { if (!busy) onClose() }}>
    <div className="space-y-3 p-4">
      <p className="break-all text-sm font-semibold text-cyan">{activeCluster?.name} · {target}</p>
      <p className="text-xs text-text-dim">{t('release.hint')}</p>
      {result.approvalRequired && <p className="text-sm text-warn">{t('delivery.policy')}</p>}
      <ChangeTable rows={result.changes} headers={[t('yamlEdit.live'), t('yamlEdit.draft'), t('release.admitted')]} />
      {result.truncated && <p role="alert" className="text-sm text-warn">{t('release.tooMany')}</p>}
      <div className="flex flex-wrap justify-end gap-2">
        <Button variant="ghost" disabled={busy} onClick={onClose}>{t('common.cancel')}</Button>
        <Button disabled={busy || result.truncated} onClick={onConfirm}>{result.approvalRequired ? t('delivery.request') : label || t('release.submit')}</Button>
      </div>
    </div>
  </Modal>
}
