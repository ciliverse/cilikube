import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { CalendarClock, ShieldCheck } from 'lucide-react'
import { Badge, Button } from '@/components/ui'
import { provisionApi, type ProvisionSchedule } from '@/api/provision'

const control = 'rounded border border-line bg-bg px-2 py-1.5 text-sm text-text'

export function MaintenancePolicy({ planId, policy, disabled, onSaved }: {
  planId: string
  policy: ProvisionSchedule
  disabled: boolean
  onSaved: (policy: ProvisionSchedule) => void
}) {
  const { t, i18n } = useTranslation()
  const isBackup = policy.kind === 'backup'
  const Icon = isBackup ? CalendarClock : ShieldCheck
  const initial = /^(\d{1,2}) (\d{1,2}) \* \* (\*|0)$/.exec(policy.cron)
  const [mode, setMode] = useState(initial ? (initial[3] === '*' ? 'daily' : 'weekly') : 'custom')
  const [time, setTime] = useState(initial ? initial[2].padStart(2, '0') + ':' + initial[1].padStart(2, '0') : '02:00')
  const [custom, setCustom] = useState(policy.cron)
  const [enabled, setEnabled] = useState(policy.enabled)
  const [days, setDays] = useState(String(policy.renew_before_days))
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')
  const [hours, minutes] = time.split(':')
  const cron = mode === 'custom' ? custom.trim() : `${Number(minutes)} ${Number(hours)} * * ${mode === 'weekly' ? '0' : '*'}`
  const dirty = cron !== policy.cron || enabled !== policy.enabled || (!isBackup && Number(days) !== policy.renew_before_days)
  const displayTime = (value: string) => new Date(value).toLocaleString(i18n.language, { timeZone: 'Asia/Shanghai', hour12: false })

  const save = async () => {
    setError('')
    setSaving(true)
    try {
      onSaved(await provisionApi.setSchedule(planId, policy.kind, { enabled, cron, renew_before_days: Number(days) }))
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e))
    } finally {
      setSaving(false)
    }
  }

  return (
    <form className="flex flex-col gap-3 rounded border border-line p-3" onSubmit={(e) => { e.preventDefault(); void save() }}>
      <div className="flex items-center gap-2">
        <Icon className="h-4 w-4 text-cyan" />
        <h3 className="text-sm font-semibold text-text">{t(`provision.maintenance.${policy.kind}`)}</h3>
        <Badge tone={policy.enabled ? 'ok' : 'neutral'}>{t(`provision.maintenance.${policy.enabled ? 'on' : 'off'}`)}</Badge>
      </div>
      <p className="text-xs leading-relaxed text-text-dim">{t(`provision.maintenance.${isBackup ? 'backupHint' : 'certHint'}`)}</p>
      <fieldset disabled={saving || disabled} className="flex flex-wrap items-end gap-3 text-xs text-text-dim">
        <label className="flex flex-col gap-1">{t('provision.maintenance.frequency')}
          <select className={control} value={mode} onChange={(e) => { setCustom(cron); setMode(e.target.value) }}>
            {['daily', 'weekly', 'custom'].map((item) => <option key={item} value={item}>{t(`provision.maintenance.${item}`)}</option>)}
          </select>
        </label>
        {mode === 'custom' ? (
          <label className="flex flex-col gap-1">Cron (UTC+8)
            <input className={control} required maxLength={128} value={custom} onChange={(e) => setCustom(e.target.value)} placeholder="0 2 * * *" />
          </label>
        ) : (
          <label className="flex flex-col gap-1">{t('provision.maintenance.time')}
            <input type="time" className={control} required value={time} onChange={(e) => setTime(e.target.value)} />
          </label>
        )}
        {!isBackup && <label className="flex flex-col gap-1">{t('provision.maintenance.threshold')}
          <input type="number" className={control + ' w-24'} required min={1} max={180} value={days} onChange={(e) => setDays(e.target.value)} />
        </label>}
      </fieldset>
      <div className="flex flex-wrap items-center justify-between gap-2">
        <label className="flex items-center gap-2 text-sm text-text">
          <input type="checkbox" checked={enabled} disabled={saving || disabled} onChange={(e) => setEnabled(e.target.checked)} />
          {t('provision.maintenance.enable')}
        </label>
        <Button type="submit" variant="outline" disabled={saving || disabled || !dirty}>{t('common.save')}</Button>
      </div>
      {error && <p role="alert" className="text-xs text-danger">{error}</p>}
      {(policy.next_run || policy.last_run) && <div className="space-y-1 border-t border-line pt-2 text-xs text-text-dim">
        {policy.next_run && <p>{t('provision.maintenance.next', { time: displayTime(policy.next_run) })}</p>}
        {policy.last_run && <p>{t('provision.maintenance.last', { time: displayTime(policy.last_run) })} · {t(`provision.maintenance.result.${policy.last_status}`)}</p>}
        {policy.message && <p className={`whitespace-pre-line break-words ${policy.last_status === 'failed' ? 'text-danger' : ''}`}>{policy.message}</p>}
      </div>}
    </form>
  )
}
