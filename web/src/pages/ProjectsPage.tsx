import { useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Boxes, Cpu, Database, MemoryStick, Plus, RefreshCw, UsersRound } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { useAuth } from '@/store/auth'
import { useCluster } from '@/store/cluster'
import { Badge, Button, Card, Modal, PageHeader } from '@/components/ui'
import { ResourceQueryNotice } from '@/components/ResourceQueryNotice'
import { AllocationForm, FormError, ProjectForm, TeamForm } from '@/components/ProjectForms'
import { useProjectAction } from '@/lib/useProjectAction'
import { dimensions, type Allocation, type Budget, type Project, type ProjectDetail } from '@/lib/projects'
import { deleteProject, listProjects, listTeams, projectDetail, reconcileAllocation } from '@/api/projects'

const icons = { cpuMilli: Cpu, memoryMi: MemoryStick, storageGi: Database, pods: Boxes }

function BudgetCards({ p }: { p: ProjectDetail }) {
  const { t, i18n } = useTranslation()
  const fmt = new Intl.NumberFormat(i18n.language)
  return <section className="space-y-3">
    <div className="flex flex-wrap items-center justify-between gap-2">
      <h2 className="font-display text-base font-bold">{t('projects.quota')}</h2>
      <span className="text-xs text-text-dim">{t('projects.samples', { samples: p.samples, total: p.namespaceCount })} · {new Date(p.collectedAt).toLocaleTimeString(i18n.language)}</span>
    </div>
    <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 xl:grid-cols-4">
      {dimensions.map(k => {
        const Icon = icons[k]
        const total = p.budget[k]
        const allocated = p.allocated[k]
        const pct = total ? Math.min(100, allocated * 100 / total) : 0
        return <Card key={k} className="min-w-0 space-y-3 p-4">
          <div className="flex flex-wrap items-center justify-between gap-1 text-sm">
            <span className="flex items-center gap-2 font-semibold"><Icon size={16} className="text-cyan" />{t('projects.' + k)}</span>
            <span className="text-xs tabular-nums text-text-dim">{Math.round(pct)}%</span>
          </div>
          <p className="break-words text-xs text-text-dim">{t('projects.allocated')} <strong className="text-base tabular-nums text-text">{fmt.format(allocated)}</strong> / {fmt.format(total)}</p>
          <div className="h-1.5 overflow-hidden rounded-full bg-mist">
            <div style={{ width: pct + '%' }} className={pct >= 90 ? 'h-full bg-warn' : 'h-full bg-cyan'} />
          </div>
          <dl className="space-y-1 text-xs">
            <div className="flex flex-wrap justify-between gap-1"><dt>{t('projects.remaining')}</dt><dd>{fmt.format(total - allocated)}</dd></div>
            <div className="flex flex-wrap justify-between gap-1 text-text-dim"><dt>{t('projects.observed')}</dt><dd>{p.samples ? fmt.format(p.observed[k]) : '—'}</dd></div>
          </dl>
        </Card>
      })}
    </div>
    <p className="text-xs text-text-dim">{t('projects.quotaHint')}</p>
  </section>
}

function amount(b: Budget) {
  return [b.cpuMilli + 'm', b.memoryMi + 'Mi', b.storageGi + 'Gi', b.pods + ' Pods'].join(' · ')
}

function ProjectNamespaces({ p, allocate, review }: { p: ProjectDetail; allocate: () => void; review: (row: Allocation) => void }) {
  const { t } = useTranslation()
  const { clusters } = useCluster()
  const { isAdmin } = useAuth()
  return <Card className="min-w-0 space-y-2 p-4">
    <div className="flex flex-wrap items-center gap-2">
      <h2 className="mr-auto font-display text-base font-bold">{t('projects.namespaces')} · {p.namespaces.length}</h2>
      {!!p.pending && <Badge tone="warn">{t('projects.reviewAmount', { n: p.pending })}</Badge>}
      {isAdmin && <Button onClick={allocate} disabled={!clusters.length}><Plus size={15} />{t('projects.allocate')}</Button>}
    </div>
    {!p.namespaces.length && <p className="py-6 text-center text-sm text-text-dim">{t('projects.empty')}</p>}
    {p.namespaces.map(row => {
      const release = row.health === 'missing' || row.health === 'replaced'
      return <div key={row.id} className="grid min-w-0 gap-2 border-t border-line py-3 sm:grid-cols-2 xl:grid-cols-[1fr_1.3fr_1.3fr_auto] xl:items-center">
        <div className="min-w-0 break-all">
          <p className="font-mono text-sm font-semibold">{row.namespace}</p>
          <p className="text-xs text-text-dim">{clusters.find(c => c.id === row.clusterId)?.name ?? row.clusterId}</p>
        </div>
        <div className="space-y-1 text-xs">
          <p className="text-text-dim">{t('projects.allocated')}</p>
          <p className="break-words font-mono">{amount(row.allocation)}</p>
        </div>
        <div className="space-y-1 text-xs">
          <p className="text-text-dim">{t('projects.observed')}</p>
          <p className="break-words font-mono">{row.used ? amount(row.used) : '—'}</p>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          {row.state !== 'active' && <Badge tone="warn">{t('projects.' + row.state)}</Badge>}
          <Badge tone={row.health === 'ready' ? 'ok' : row.health === 'pending' ? 'neutral' : 'warn'}>{t('projects.' + row.health)}</Badge>
          {isAdmin && (release || row.state !== 'active') && <Button variant="outline" onClick={() => review(row)}>
            {t(release ? 'projects.release' : row.health === 'drift' ? 'projects.retry' : 'projects.recheck')}
          </Button>}
        </div>
      </div>
    })}
  </Card>
}

type Dialog = { mode: 'teams' | 'new' } | { mode: 'budget' | 'allocate' | 'delete'; project: Project } |
  { mode: 'review'; project: Project; row: Allocation }

export function ProjectsPage() {
  const { isAdmin, user } = useAuth()
  const { t } = useTranslation()
  const qc = useQueryClient()
  const [active, setActive] = useState('')
  const [dialog, open] = useState<Dialog>()
  const { run, busy, error, setError } = useProjectAction()
  const projects = useQuery({ queryKey: ['projects', user?.id], queryFn: listProjects, retry: 1, refetchInterval: 30_000 })
  const teams = useQuery({ queryKey: ['teams', user?.id], queryFn: listTeams, enabled: isAdmin, retry: 1 })
  const choices = projects.data ?? []
  const selected = choices.find(p => p.id === active) ?? choices[0]
  const detail = useQuery({
    queryKey: ['project-detail', user?.id, selected?.id],
    queryFn: ({ signal }) => projectDetail(selected.id, signal),
    enabled: !!selected, retry: 1, refetchInterval: 30_000,
  })
  const p = !projects.isError && !detail.isError && selected ? detail.data : undefined
  const refresh = (id?: string) => {
    if (id !== undefined) setActive(id)
    for (const key of ['projects', 'project-detail', 'teams', 'me-access', 'namespaces']) void qc.invalidateQueries({ queryKey: [key] })
  }
  const close = () => { open(undefined); setError('') }
  const retry = dialog?.mode === 'review' && dialog.row.health === 'drift' && dialog.row.state !== 'active'
  const release = dialog?.mode === 'review' && ['missing', 'replaced'].includes(dialog.row.health)
  return <div className="w-full min-w-0 space-y-4">
    <PageHeader title={t('projects.title')} subtitle={t('projects.intro')} count={choices.length} action={<>
      <Button variant="outline" disabled={projects.isFetching || detail.isFetching} onClick={() => refresh()}>
        <RefreshCw size={14} />{t('projects.reload')}
      </Button>
      {isAdmin && <>
        <Button variant="outline" onClick={() => open({ mode: 'teams' })} disabled={!teams.isSuccess}>
          <UsersRound size={15} />{t('projects.teams')}
        </Button>
        <Button disabled={!teams.data?.length} onClick={() => open({ mode: 'new' })}>
          <Plus size={16} />{t('projects.newProject')}
        </Button>
      </>}
    </>} />
    <ResourceQueryNotice query={projects} hideStale />
    {isAdmin && <ResourceQueryNotice query={teams} hideStale />}
    {selected && <ResourceQueryNotice query={detail} hideStale />}
    {projects.isLoading && <p role="status">{t('projects.loading')}</p>}
    {projects.isSuccess && !choices.length && <Card className="space-y-2 p-8 text-center">
      <UsersRound className="mx-auto text-cyan" size={28} />
      <p>{t('projects.noProjects')}</p>
      {isAdmin && !teams.data?.length && <p className="text-sm text-text-dim">{t('projects.noTeams')}</p>}
    </Card>}
    {selected && <Card className="flex flex-wrap items-center gap-3 p-4">
      <label className="min-w-0 flex-1 basis-52 space-y-1 text-xs text-text-dim">{t('projects.choose')}
        <select className="hud-field text-text" value={selected.id} onChange={e => setActive(e.target.value)}>
          {choices.map(item => <option key={item.id} value={item.id}>{item.name} · {item.teamName}</option>)}
        </select>
      </label>
      <Badge tone="accent">{t('projects.' + selected.role)}</Badge>
      {p && isAdmin && <>
        <Button variant="outline" onClick={() => open({ mode: 'budget', project: p })}>{t('projects.editProject')}</Button>
        {!p.namespaceCount && <Button variant="ghost" onClick={() => open({ mode: 'delete', project: p })}>{t('projects.deleteProject')}</Button>}
      </>}
    </Card>}
    {detail.isLoading && <p role="status">{t('projects.loading')}</p>}
    {p && <>
      <BudgetCards p={p} />
      <ProjectNamespaces p={p} allocate={() => open({ mode: 'allocate', project: p })}
        review={row => open({ mode: 'review', project: p, row })} />
      {isAdmin && <Card className="space-y-2 p-4">
        <h2 className="font-display text-base font-bold">{t('projects.members')}</h2>
        {!p.members?.length && <p className="text-sm text-text-dim">{t('projects.noMembers')}</p>}
        {p.members?.map(m => <div key={m.source + '/' + m.userId} className="flex flex-wrap items-center gap-2 border-t border-line py-2 text-sm">
          <span className="mr-auto break-all">{m.username}</span>
          <Badge>{t(m.source === 'team' ? 'projects.teamSource' : 'projects.oidc')}</Badge>
          <Badge tone="accent">{t('projects.' + m.role)}</Badge>
        </div>)}
      </Card>}
    </>}
    {isAdmin && dialog?.mode === 'teams' && <TeamForm teams={teams.data ?? []} close={close} refresh={refresh} />}
    {isAdmin && (dialog?.mode === 'new' || dialog?.mode === 'budget') &&
      <ProjectForm project={dialog.mode === 'budget' ? dialog.project : undefined} teams={teams.data ?? []} close={close} refresh={refresh} />}
    {isAdmin && dialog?.mode === 'allocate' && <AllocationForm project={dialog.project} close={close} refresh={refresh} />}
    {isAdmin && (dialog?.mode === 'delete' || dialog?.mode === 'review') &&
      <Modal open escapeClose={!busy} onClose={() => !busy && close()} title={dialog.mode === 'delete'
        ? t('projects.guard', { name: dialog.project.name }) : t(release ? 'projects.release' : retry ? 'projects.retry' : 'projects.recheck')}>
        <div className="space-y-4">
          {dialog.mode === 'review' && <div className="space-y-2 text-sm">
            <p className="break-all font-mono">{dialog.row.clusterId} / {dialog.row.namespace}</p>
            <p>{amount(dialog.row.allocation)}</p>
            {retry && <p className="text-warn">{t('projects.retryHint')}</p>}
            {release && <p className="text-text-dim">{t('projects.noDelete')}</p>}
          </div>}
          <FormError error={error} />
          <div className="flex flex-wrap gap-2">
            <Button variant="outline" disabled={busy} onClick={close}>{t('projects.cancel')}</Button>
            <Button disabled={busy} variant={release || dialog.mode === 'delete' ? 'danger' : 'primary'} onClick={() => void run(async () => {
              if (dialog.mode === 'delete') await deleteProject(dialog.project)
              else if (dialog.mode === 'review') await reconcileAllocation(dialog.project.id, dialog.row.id, dialog.row.namespace, release, retry)
              refresh()
              close()
            })}>{t(dialog.mode === 'delete' ? 'projects.deleteProject' : release ? 'projects.release' : retry ? 'projects.retry' : 'projects.recheck')}</Button>
          </div>
        </div>
      </Modal>}
  </div>
}
