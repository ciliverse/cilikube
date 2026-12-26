import { useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { isAxiosError } from 'axios'
import { listProjects } from '@/api/projects'
import { oidcSettings, oidcCheck, saveMappings, type OIDCRule, type OIDCSettings } from '@/api/oidc'
import { Badge, Button, Card, Input } from '@/components/ui'
import { useAuth } from '@/store/auth'

type Draft = { revision: number; rules: OIDCRule[] }

export function OIDCPanel() {
  const { t } = useTranslation()
  const { user } = useAuth()
  const qc = useQueryClient()
  const key = ['oidc-settings', user?.id]
  const settings = useQuery({ queryKey: key, queryFn: oidcSettings, retry: 1 })
  const info = settings.data
  const projects = useQuery({ queryKey: ['projects', user?.id], queryFn: listProjects, enabled: !!info?.configured })
  const [draft, setDraft] = useState<Draft>()
  const [confirmed, setConfirmed] = useState(false)
  const [busy, setBusy] = useState(false)
  const [note, setNote] = useState('')
  const [error, setError] = useState('')
  const rules = draft?.rules ?? info?.rules ?? []
  const stale = draft && draft.revision !== info?.revision
  const invalid = rules.some((r, index) => !r.group.trim() || r.group.trim() !== r.group ||
    rules.some((other, i) => i < index && other.group === r.group && other.projectId === r.projectId))
  const edit = (next?: OIDCRule[]) => {
    setDraft(next && info ? { revision: draft?.revision ?? info.revision, rules: next } : undefined)
    setConfirmed(false)
    setNote('')
    setError('')
  }
  const patch = (index: number, change: Partial<OIDCRule>) => {
    edit(rules.map((r, i) => i === index ? { ...r, ...change } : r))
  }
  const perform = async (action: 'test' | 'save' | 'reload') => {
    setNote('')
    setError('')
    setBusy(true)
    try {
      if (action === 'test') {
        await oidcCheck()
        setNote('discovered')
      } else if (action === 'reload') {
        await settings.refetch({ throwOnError: true })
      } else if (draft && confirmed && !stale && !invalid) {
        const result = await saveMappings(draft.revision, rules, confirmed)
        qc.setQueryData<OIDCSettings>(key, old => old && old.revision > result.revision ? old : result)
        for (const item of ['project-detail', 'admin-users']) void qc.invalidateQueries({ queryKey: [item] })
        edit()
        setNote('saved')
      }
    } catch (err) {
      const status = isAxiosError(err) ? err.response?.status : 0
      setError(status === 409 ? 'changed' : status === 400 ? 'invalid' : 'unavailable')
      if (status === 409) void settings.refetch()
    } finally {
      setBusy(false)
    }
  }

  return <Card className="min-w-0 space-y-4 p-5">
    <div className="flex flex-wrap items-center justify-between gap-2">
      <h2 className="font-display text-lg font-bold">{t('oidc.title')}</h2>
      <div className="flex flex-wrap gap-2">
        <Button variant="outline" disabled={busy || settings.isFetching} onClick={() => void perform('reload')}>
          {t('common.refresh')}
        </Button>
        {info?.configured && <Button variant="outline" disabled={busy} onClick={() => void perform('test')}>
          {t('oidc.test')}
        </Button>}
      </div>
    </div>
    {settings.isError ? <p role="alert" className="text-sm text-danger">{t('oidc.loadFailed')}</p>
      : !info ? <p className="text-sm">{t('common.loading')}</p>
      : !info.configured ? <p className="text-sm text-text-dim">{t(info.enabled ? 'oidc.incomplete' : 'oidc.disabled')}</p>
      : <>
        <div className="flex flex-wrap items-center gap-2 text-sm">
          <Badge tone="accent">{info.name}</Badge>
          <span>{t('oidc.summary', { accounts: info.accounts, sessions: info.sessions, minutes: info.sessionMinutes })}</span>
        </div>
        <dl className="grid gap-3 rounded-lg bg-mist p-3 text-sm sm:grid-cols-2">
          {(['issuer', 'clientId', 'redirectUrl', 'groupsClaim'] as const).map(field =>
            <div key={field} className="min-w-0">
              <dt className="text-xs text-text-dim">{t('oidc.' + field)}</dt>
              <dd className="mt-1 break-all font-mono text-xs">{info[field]}</dd>
            </div>)}
        </dl>
        <p className="text-sm leading-relaxed text-text-dim">{t('oidc.hint')}</p>
        <fieldset disabled={busy || !!stale} className="min-w-0 space-y-3">
          <legend className="font-semibold">{t('oidc.rules', { count: rules.length })}</legend>
          {!rules.length && <p className="text-sm text-warn">{t('oidc.noRules')}</p>}
          {rules.map((r, i) => <div key={i} className="grid min-w-0 items-end gap-3 rounded-lg border border-line p-3 md:grid-cols-[minmax(0,1fr)_minmax(0,1fr)_minmax(7rem,0.55fr)_auto]">
            <label className="min-w-0 space-y-1 text-sm">
              <span>{t('oidc.group')}</span>
              <Input required maxLength={256} value={r.group} onChange={e => patch(i, { group: e.target.value })} />
            </label>
            <label className="min-w-0 space-y-1 text-sm">
              <span>{t('oidc.project')}</span>
              <select className="hud-field w-full" value={r.projectId} disabled={!projects.isSuccess}
                onChange={e => patch(i, { projectId: e.target.value })}>
                <option value="">{t('oidc.none')}</option>
                {r.projectId && !projects.data?.some(p => p.id === r.projectId) && <option value={r.projectId} disabled>{r.projectId}</option>}
                {projects.data?.map(p => <option key={p.id} value={p.id}>{p.name}</option>)}
              </select>
            </label>
            <label className="min-w-0 space-y-1 text-sm">
              <span>{t('oidc.role')}</span>
              <select className="hud-field w-full" value={r.role} onChange={e => patch(i, { role: e.target.value === 'editor' ? 'editor' : 'viewer' })}>
                <option value="viewer">{t('projects.viewer')}</option>
                <option value="editor">{t('projects.editor')}</option>
              </select>
            </label>
            <Button variant="ghost" onClick={() => edit(rules.filter((_, n) => n !== i))}>{t('oidc.remove')}</Button>
          </div>)}
          <Button variant="outline" disabled={rules.length >= 100}
            onClick={() => edit([...rules, { group: '', role: 'viewer', projectId: '' }])}>{t('oidc.add')}</Button>
        </fieldset>
        {projects.isError && <p role="alert" className="text-sm text-warn">{t('oidc.projectsError')}</p>}
        {draft && <div className="space-y-3">
          {invalid && <p className="text-sm text-warn">{t('oidc.invalid')}</p>}
          <label className="flex items-start gap-2 rounded-lg border border-warn/40 bg-warn/5 p-3 text-sm">
            <input type="checkbox" className="mt-1 shrink-0" disabled={busy || !!stale} checked={confirmed}
              onChange={e => setConfirmed(e.target.checked)} />
            <span>{t('oidc.confirm', { n: info.sessions })}</span>
          </label>
          <div className="flex flex-wrap gap-2">
            <Button disabled={busy || !confirmed || !!stale || invalid} onClick={() => void perform('save')}>{t('oidc.save')}</Button>
            <Button variant="ghost" disabled={busy} onClick={() => edit()}>{t('common.cancel')}</Button>
          </div>
        </div>}
      </>}
    {note && <p role="status" className="text-sm text-ok">{t('oidc.' + note)}</p>}
    {(error || stale) && <p role="alert" className="text-sm text-danger">{t('oidc.' + (stale ? 'changed' : error))}</p>}
  </Card>
}
