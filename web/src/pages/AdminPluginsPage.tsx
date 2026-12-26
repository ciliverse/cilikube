import { useState } from 'react'
import { Link } from 'react-router-dom'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { isAxiosError } from 'axios'
import { Puzzle, RotateCw } from 'lucide-react'
import { useAuth } from '@/store/auth'
import { Badge, Button, Card, EmptyState, Input, PageHeader } from '@/components/ui'
import { ConfirmDialog } from '@/components/ConfirmDialog'
import { pluginCatalog, changePlugin } from '@/api/plugins'
import { pluginTitle, type PluginReport } from '@/lib/plugins'

function Permissions({ item }: { item: PluginReport }) {
  const { t } = useTranslation()
  return <div className="flex flex-wrap items-center gap-1.5">
    <Badge tone="neutral">{item.minRole || '—'}</Badge>
    {item.permissions.map((perm, i) => <span key={i} className="break-all text-xs" title={perm}>
      {t('pluginAdmin.' + perm.replace(':', '_'), { defaultValue: perm })}
    </span>)}
  </div>
}

export function AdminPluginsPage() {
  const { t, i18n } = useTranslation()
  const { isAdmin, user } = useAuth()
  const qc = useQueryClient()
  const [filter, setFilter] = useState('')
  const [target, setTarget] = useState<PluginReport>()
  const [busy, setBusy] = useState(false)
  const [result, setResult] = useState('')
  const catalog = useQuery({
    queryKey: ['plugin-admin', user?.id], queryFn: pluginCatalog, enabled: isAdmin, retry: 1,
  })
  if (!isAdmin) return <EmptyState>{t('resourceList.forbidden')}</EmptyState>
  const items = catalog.isSuccess ? catalog.data.items : []
  const needle = filter.trim().toLowerCase()
  const visible = items.filter(p => [p.name, p.id, p.title, p.titleZh, ...p.resources].some(v => v.toLowerCase().includes(needle)))
  const refresh = async () => {
    await Promise.all([catalog.refetch(), qc.invalidateQueries({ queryKey: ['plugins'] })])
  }
  const save = async () => {
    if (!target || busy) return
    setBusy(true)
    try {
      await changePlugin(target, !target.active)
      qc.removeQueries({ queryKey: ['plugin-entry', user?.id, target.id] })
      setResult('saved')
    } catch (e) {
      setResult(isAxiosError(e) && e.response?.status === 409 ? 'conflict' : 'saveFailed')
    } finally {
      setTarget(undefined)
      await refresh()
      setBusy(false)
    }
  }

  return <div className="flex min-w-0 flex-col gap-4">
    <PageHeader title={t('pluginAdmin.title')} count={items.length} subtitle={t('pluginAdmin.subtitle')}
      action={<Button variant="outline" disabled={busy || catalog.isFetching} onClick={() => void refresh()}>
        <RotateCw size={15} aria-hidden />{t('common.refresh')}
      </Button>} />
    <div className="flex flex-wrap items-center justify-between gap-3">
      <div className="flex flex-wrap items-center gap-2 text-sm">
        <span className="text-text-dim">CiliKube {catalog.data?.hostVersion}</span>
        <Badge tone="ok">{t('pluginAdmin.enabledCount', { n: items.filter(p => p.active).length })}</Badge>
        <Badge tone="neutral">{t('pluginAdmin.offCount', { n: items.filter(p => !p.active && !p.problem && !p.needsReview).length })}</Badge>
        <Badge tone="warn">{t('pluginAdmin.issuesCount', { n: items.filter(p => p.problem || p.needsReview).length })}</Badge>
      </div>
      <Input className="sm:max-w-72" aria-label={t('pluginAdmin.search')} placeholder={t('pluginAdmin.search')}
        value={filter} onChange={e => setFilter(e.target.value)} />
    </div>
    {catalog.isError && <p role="alert" className="text-sm text-danger">{t('pluginAdmin.loadFailed')}</p>}
    {result && <p role={result === 'saved' ? 'status' : 'alert'} className={'text-sm ' + (result === 'saved' ? 'text-ok' : 'text-danger')}>{t('pluginAdmin.' + result)}</p>}
    {catalog.isLoading && <p role="status">{t('common.loading')}</p>}
    {catalog.isSuccess && !catalog.data.persistent && <p className="text-sm text-warn">{t('pluginAdmin.readOnly')}</p>}
    {catalog.isSuccess && !visible.length && <EmptyState>{t('pluginAdmin.empty')}</EmptyState>}
    <div className="grid min-w-0 items-start gap-4 xl:grid-cols-2">
      {visible.map(p => {
        const title = pluginTitle(p, i18n.language)
        const issue = p.problem || (p.needsReview ? 'review' : '')
        return <Card key={p.id} className="min-w-0 space-y-4 p-4 sm:p-5">
          <div className="flex flex-wrap items-center gap-3">
            <span className="rounded-lg bg-cyan-faint p-2 text-cyan"><Puzzle size={20} aria-hidden /></span>
            <div className="min-w-0 flex-1 break-all">
              <h2 className="font-semibold text-text">{title}</h2>
              <p className="font-mono text-xs text-text-dim">{p.id} · {p.version || '—'}</p>
            </div>
            <Badge tone={issue ? 'warn' : p.active ? 'ok' : 'neutral'}>
              {t('pluginAdmin.' + (issue ? 'attention' : p.active ? 'active' : 'disabled'))}
            </Badge>
          </div>
          <dl className="grid min-w-0 gap-3 rounded-lg bg-mist p-3 text-sm">
            <div><dt className="mb-1 text-xs text-text-dim">{t('pluginAdmin.entry')}</dt>
              <dd className="break-all font-mono text-xs">{p.entry || '—'}</dd></div>
            <div><dt className="mb-1 text-xs text-text-dim">{t('pluginAdmin.compatibility')}</dt>
              <dd className="break-all">{p.legacy ? t('pluginAdmin.legacy') : p.minVersion ?
                t('pluginAdmin.range', { min: p.minVersion, max: p.maxVersionExclusive }) : '—'}</dd></div>
            <div><dt className="mb-1 text-xs text-text-dim">{t('pluginAdmin.permissions')}</dt>
              <dd><Permissions item={p} /></dd></div>
            <div><dt className="mb-1 text-xs text-text-dim">{t('pluginAdmin.resources')}</dt>
              <dd className="break-all">{p.resources.join(' · ') || t('pluginAdmin.navOnly')}</dd></div>
          </dl>
          {issue && <p className="text-sm text-warn">{t('pluginAdmin.problem_' + issue)}</p>}
          {p.digest && <div className="flex flex-wrap items-center justify-between gap-3">
            <code className="text-xs text-text-dim" title={p.digest}>SHA-256 · {p.digest.slice(0, 12)}</code>
            <div className="flex flex-wrap items-center gap-3">
              {p.active && <Link className="text-sm text-cyan hover:underline" to={'/plugins/' + p.id}>{t('pluginAdmin.open')}</Link>}
              <Button variant="outline" disabled={busy || !catalog.data?.persistent} onClick={() => { setResult(''); setTarget(p) }}>
                {t(p.active ? 'pluginAdmin.disable' : 'pluginAdmin.enable')}
              </Button>
            </div>
          </div>}
        </Card>
      })}
    </div>
    {target && <ConfirmDialog open title={t(target.active ? 'pluginAdmin.disable' : 'pluginAdmin.enable') + ' · ' + target.name}
      busy={busy} danger={target.active} onClose={() => !busy && setTarget(undefined)} onConfirm={save}
      description={<div className="space-y-3">
        <p>{t(target.active ? 'pluginAdmin.disableHint' : 'pluginAdmin.enableHint')}</p>
        <Permissions item={target} />
        <p className="break-all font-mono text-xs">{target.entry} · {target.digest}</p>
      </div>} />}
  </div>
}
