import { useState } from 'react'
import { Link, useSearchParams } from 'react-router-dom'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import {
  createBackup,
  decideApproval,
  getBackup,
  listApprovals,
  listBackups,
  requestRestore,
  previewRestore,
  type RestoreItem,
  type ResourceBackup,
  type ApprovalRequest,
} from '@/api/ops'
import { useAuth } from '@/store/auth'
import { useCluster } from '@/store/cluster'
import { ALL_NAMESPACES, useNamespace } from '@/store/namespace'
import { ChangeTable } from '@/components/ChangePreview'
import { ConfirmDialog } from '@/components/ConfirmDialog'
import { Badge, Button, Card, EmptyState, PageHeader } from '@/components/ui'
import { HudTable, HudTableScroll } from '@/components/HudTableScroll'

function RestoreItems({ items }: { items: RestoreItem[] }) {
  const { t } = useTranslation()
  return (
    <ul className="mt-2 max-h-56 space-y-1 overflow-auto text-xs">
      {items.map(item => (
        <li key={item.kind + '/' + item.name} className="flex flex-wrap justify-between gap-2">
          <span className="break-all font-mono">{item.kind}/{item.name}</span>
          <span className={item.status === 'failed' ? 'text-danger' : 'text-text-dim'}>
            {t('ops.state.' + item.status)} {item.reason}
          </span>
        </li>
      ))}
    </ul>
  )
}

export function BackupPage() {
  const { t } = useTranslation()
  const { clusterId } = useCluster()
  const { namespace } = useNamespace()
  const { canEdit, isAdmin } = useAuth()
  const [secretScope, setSecretScope] = useState('')
  const scope = JSON.stringify([clusterId, namespace])
  const [selected, setSelected] = useState<ResourceBackup>()
  const preview = useQuery({
    queryKey: ['restore-preview', clusterId, selected?.id],
    queryFn: () => previewRestore(selected!.id, clusterId),
    enabled: Boolean(selected && selected.cluster_id === clusterId),
  })
  const qc = useQueryClient()
  const [err, setErr] = useState('')
  const [msg, setMsg] = useState('')
  const q = useQuery({
    queryKey: ['backups', clusterId],
    queryFn: () => listBackups(clusterId),
    enabled: Boolean(clusterId),
  })
  const create = useMutation({
    mutationFn: () => createBackup(namespace, isAdmin && secretScope === scope),
    onSettled: () => setSecretScope(''),
    onSuccess: async () => {
      setErr('')
      setMsg(t('ops.backupCreated'))
      await qc.invalidateQueries({ queryKey: ['backups', clusterId] })
    },
    onError: (e: Error) => setErr(e.message),
  })
  const restore = useMutation({
    mutationFn: (id: string) => requestRestore(id),
    onSuccess: () => {
      setErr('')
      setMsg(t('ops.restoreRequested'))
      setSelected(undefined)
      void qc.invalidateQueries({ queryKey: ['approvals'] })
    },
    onError: (e: Error) => setErr(e.message),
  })

  const download = async (id: string, name: string) => {
    try {
      const row = await getBackup(id)
      const blob = new Blob([row.manifest || ''], { type: 'text/yaml' })
      const url = URL.createObjectURL(blob)
      const a = document.createElement('a')
      a.href = url
      a.download = `${name || id}.yaml`
      a.click()
      URL.revokeObjectURL(url)
    } catch (e) {
      setErr(e instanceof Error ? e.message : t('ops.failed'))
    }
  }

  const nsReady = Boolean(namespace && namespace !== ALL_NAMESPACES)

  return (
    <div className="space-y-4">
      <PageHeader
        title={t('ops.backupsTitle')}
        subtitle={t('ops.backupsSubtitle')}
        action={
          canEdit ? (
            <Button type="button" disabled={!nsReady || create.isPending} onClick={() => create.mutate()}>
              {t('ops.snapshot')}
            </Button>
          ) : null
        }
      />
      <p className="text-xs text-text-dim">{t('ops.backupHint')}</p>
      {isAdmin && nsReady && (
        <label className="flex items-center gap-2 text-xs text-warn">
          <input type="checkbox" checked={secretScope === scope} disabled={create.isPending}
            onChange={e => setSecretScope(e.target.checked ? scope : '')} />
          {t('ops.includeSecrets')}
        </label>
      )}
      <ConfirmDialog
        open={Boolean(selected && selected.cluster_id === clusterId)}
        title={t('ops.preview')}
        danger={false}
        busy={restore.isPending}
        confirmLabel={t('ops.requestRestore')}
        description={
          <div>
            <p>{selected?.cluster_id} · {selected?.namespace} · {selected?.name}</p>
            <p className="mt-2 text-warn">{t('ops.previewHint')}</p>
            {preview.error ? <p className="text-danger">{preview.error.message}</p> : null}
            {restore.error ? <p className="text-danger">{restore.error.message}</p> : null}
            {preview.isLoading ? t('common.loading') : null}
            {preview.data && <RestoreItems items={preview.data} />}
          </div>
        }
        disabled={!preview.isSuccess || !preview.data?.length}
        onClose={() => setSelected(undefined)}
        onConfirm={() => { if (selected && preview.isSuccess) restore.mutate(selected.id) }}
      />
      {err || q.error ? <p className="text-sm text-danger">{err || q.error?.message}</p> : null}
      {msg ? <p className="text-sm text-cyan">{msg}</p> : null}
      <HudTableScroll>
        <HudTable>
          <thead>
            <tr>
              <th>{t('common.name')}</th>
              <th>{t('common.namespace')}</th>
              <th>{t('ops.resources')}</th>
              <th>{t('ops.secrets')}</th>
              <th>{t('common.actions')}</th>
            </tr>
          </thead>
          <tbody>
            {(q.data || []).map((row) => (
              <tr key={row.id}>
                <td>{row.name}</td>
                <td>{row.namespace}</td>
                <td>{row.resource_count}</td>
                <td>{row.include_secrets ? t('adminSettings.on') : t('adminSettings.off')}</td>
                <td className="flex flex-wrap gap-2">
                  {row.include_secrets && !isAdmin ? t('ops.adminOnly') : (
                    <>
                      <button type="button" className="text-xs text-cyan hover:underline"
                        onClick={() => void download(row.id, row.name)}>
                        {t('ops.download')}
                      </button>
                      {canEdit && (
                        <button type="button" className="text-xs text-cyan hover:underline"
                          disabled={restore.isPending}
                          onClick={() => {
                            restore.reset()
                            setSelected(row)
                          }}
                        >
                          {t('ops.preview')}
                        </button>
                      )}
                    </>
                  )}
                </td>
              </tr>
            ))}
            {q.isSuccess && !(q.data || []).length ? (
              <tr>
                <td colSpan={5}>
                  <EmptyState>{t('ops.backupsEmpty')}</EmptyState>
                </td>
              </tr>
            ) : null}
          </tbody>
        </HudTable>
      </HudTableScroll>
    </div>
  )
}

function DeploymentSummary({ row, expanded = false }: { row: ApprovalRequest; expanded?: boolean }) {
  const { t, i18n } = useTranslation()
  const plan = row.change
  if (!plan) return null
  return <div className="mt-2 space-y-1.5 whitespace-normal break-words text-xs">
    <p>{plan.revision ? t('marketplace.rollback') + ' #' + plan.revision + ' · ' + plan.replicaSet : t('delivery.images')}</p>
    {plan.images?.map(i => <p key={String(i.init) + i.container} className="font-mono">
      {i.init && 'init / '}{i.container} · {i.from || '—'} → <span className="text-cyan">{i.to || '—'}</span>
    </p>)}
    <p className="text-text-dim">UID {plan.uid} · RV {plan.version}</p>
    {row.expires_at && <p>{t('delivery.expires')} {new Date(row.expires_at).toLocaleString(i18n.language)}</p>}
    {plan.diff?.length ? <details open={expanded}>
      <summary className="cursor-pointer text-cyan">{t('delivery.diffTitle')} · {plan.diff.length}</summary>
      <ChangeTable rows={plan.diff} headers={[t('yamlEdit.live'), t('yamlEdit.draft'), t('release.admitted')]} />
    </details> : null}
  </div>
}

export function ApprovalsPage() {
  const { t, i18n } = useTranslation()
  const { isAdmin, user } = useAuth()
  const [params] = useSearchParams()
  const [filter, setFilter] = useState('')
  const id = params.get('id') || ''
  const qc = useQueryClient()
  const [err, setErr] = useState('')
  const [selected, setSelected] = useState<ApprovalRequest>()
  // Pending requests created before per-object results were introduced need a fresh preview.
  const preview = useQuery({
    queryKey: ['restore-preview', selected?.cluster_id, selected?.backup_id],
    queryFn: () => previewRestore(selected!.backup_id, selected!.cluster_id),
    enabled: Boolean(selected?.backup_id && !selected.results?.length),
  })
  const items = selected?.results?.length ? selected.results : preview.data
  const q = useQuery({
    queryKey: ['approvals', id],
    queryFn: () => listApprovals(id),
    refetchInterval: query => query.state.data?.some(row => row.status === 'running') ? 5000 : 30000,
  })
  const decide = useMutation({
    mutationFn: (input: { id: string; clusterId: string; status: 'approved' | 'rejected' | 'retry' }) =>
      decideApproval(input.id, input.clusterId, input.status, ''),
    onSuccess: () => setErr(''),
    onSettled: async () => {
      setSelected(undefined)
      await qc.invalidateQueries({ queryKey: ['approvals'] })
    },
    onError: (e: Error) => setErr(e.message),
  })

  return (
    <div className="space-y-4">
      <PageHeader title={t('ops.approvalsTitle')} subtitle={t('ops.approvalsSubtitle')} />
      <div className="flex flex-wrap items-center gap-2">
        <input className="hud-field w-full sm:max-w-sm" type="search" placeholder={t('delivery.filter')} value={filter} onChange={e => setFilter(e.target.value)} />
        {filter.trim() && <Link className="text-sm text-cyan" to={'/approvals?id=' + encodeURIComponent(filter.trim())} onClick={() => setFilter('')}>{t('delivery.lookup')} →</Link>}
        {id && <Link className="text-sm text-cyan" to="/approvals">← {t('ops.approvalsTitle')}</Link>}
      </div>
      {err || q.error ? <p className="text-sm text-danger">{err || q.error?.message}</p> : null}
      <ConfirmDialog
        open={Boolean(selected)}
        title={selected?.change ? t('delivery.approve') : selected?.status === 'pending' ? t('ops.approve') : t('ops.retry')}
        confirmText={selected?.namespace}
        cancelLabel={t('common.cancel')}
        disabled={!selected?.change && (!items?.length || Boolean(preview.error))}
        confirmLabel={selected?.change ? t('delivery.approve') : selected?.status === 'pending' ? t('ops.approve') : t('ops.retry')}
        busy={decide.isPending}
        description={
          <div>
            <p>{selected?.cluster_id} · {selected?.namespace} · {selected?.title}</p>
            {selected?.change ? <DeploymentSummary row={selected} expanded /> : <>
            <p className="mt-2 text-warn">{t('ops.previewHint')}</p>
            {preview.error && <p className="text-danger">{preview.error.message}</p>}
            {items && <RestoreItems items={items} />}</>}
          </div>
        }
        onClose={() => setSelected(undefined)}
        onConfirm={() => {
          if (selected) decide.mutate({ id: selected.id, clusterId: selected.cluster_id,
            status: selected.status === 'pending' ? 'approved' : 'retry' })
        }}
      />
      {q.isLoading && <EmptyState>{t('common.loading')}</EmptyState>}
      {q.isSuccess && !q.data.length && <EmptyState>{t('ops.approvalsEmpty')}</EmptyState>}
      {q.data?.filter(row => [row.id, row.title, row.namespace, row.requested_by].join(' ').toLowerCase().includes(filter.trim().toLowerCase())).map(row =>
        <Card key={row.id} className="min-w-0 space-y-3 p-4 sm:px-5">
          <div className="flex flex-wrap items-center gap-3">
            <Badge tone={row.status === 'failed' ? 'danger' : row.status === 'pending' ? 'warn' :
              ['succeeded','approved'].includes(row.status) ? 'ok' : 'neutral'}>{t('ops.state.' + row.status)}</Badge>
            <h3 className="min-w-0 flex-1 basis-60 break-all text-sm font-semibold">{row.title}</h3>
            <Link className="break-all font-mono text-xs text-cyan" to={'/approvals?id=' + row.id} onClick={() => setFilter('')}>{row.id}</Link>
          </div>
          <div className="grid gap-4 border-t border-line pt-3 lg:grid-cols-[minmax(0,1.4fr)_minmax(0,1fr)_auto]">
            <div className="min-w-0">
              <p className="break-all text-xs text-text-dim">{row.namespace} · {row.cluster_id}</p>
              <DeploymentSummary row={row} />
              {row.results?.length ? <details className="mt-2">
                <summary className="cursor-pointer text-xs text-cyan">{t('ops.progress')} · {row.results.filter(item => item.status === 'succeeded').length}/{row.results.length}</summary>
                <RestoreItems items={row.results} />
              </details> : null}
            </div>
            <div className="space-y-2 break-words text-xs">
              <p>{t('ops.requestedBy')} · {row.requested_by || '—'} · {new Date(row.created_at).toLocaleString(i18n.language)}</p>
              {row.decided_by && <p>{t('delivery.reviewer')} · {row.decided_by} · {row.decided_at && new Date(row.decided_at).toLocaleString(i18n.language)}</p>}
              {row.verification && <p className="text-text-dim">{t('delivery.' + row.verification)} {row.generation && '#' + row.generation}</p>}
              {isAdmin && <Link className="block text-cyan" to={'/audit?approval_id=' + row.id}>{t('delivery.audit')} →</Link>}
            </div>
            <div className="flex flex-wrap items-start gap-2">
              {isAdmin && !row.change && (row.status === 'failed' ||
                (row.status === 'running' && row.lease_until && Date.parse(row.lease_until) < Date.now())) ? (
                <Button type="button" disabled={decide.isPending} onClick={() => setSelected(row)}>
                  {t('ops.retry')}
                </Button>
              ) : isAdmin && row.status === 'pending' && (!row.change || row.requested_by !== user?.username) ? (
                <>
                  <Button type="button" disabled={decide.isPending} onClick={() => setSelected(row)}>
                    {t(row.change ? 'delivery.approve' : 'ops.approve')}
                  </Button>
                  <Button type="button" variant="outline" disabled={decide.isPending} onClick={() => decide.mutate({ id: row.id, clusterId: row.cluster_id, status: 'rejected' })}>
                    {t('ops.reject')}
                  </Button>
                </>
              ) : row.change ? (
                <span className="text-xs text-text-dim">{row.status === 'pending' ? t('delivery.other') : '—'}</span>
              ) : (
                <Link className="text-xs text-cyan hover:underline" to="/backups">
                  {t('nav.backups')}
                </Link>
              )}
            </div>
          </div>
        </Card>
      )}
    </div>
  )
}
