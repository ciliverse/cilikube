import { useState } from 'react'
import { useProjectAction } from '@/lib/useProjectAction'
import { useTranslation } from 'react-i18next'
import { useCluster } from '@/store/cluster'
import { Badge, Button, Input, Modal } from '@/components/ui'
import { validLabel } from '@/lib/kubeName'
import { canAllocate, defaultBudget, dimensions, matchesAllocation, validBudget } from '@/lib/projects'
import type { AllocationPreview, Budget, Project, Team } from '@/lib/projects'
import * as api from '@/api/projects'

type FormProps = { close: () => void; refresh: (id?: string) => void }

export function FormError({ error }: { error: string }) {
  const { t } = useTranslation()
  return error && <p role="alert" className="rounded-lg border border-danger/30 bg-danger/10 p-3 text-sm text-danger">{t('projects.' + error)}</p>
}

function BudgetFields({ value, change }: { value: Budget; change: (next: Budget) => void }) {
  const { t } = useTranslation()
  return <div className="grid grid-cols-2 gap-3">
    {dimensions.map(k => <label key={k} className="min-w-0 space-y-1 text-sm">
      <span>{t('projects.' + k)}</span>
      <Input required type="number" inputMode="numeric" min={k === 'storageGi' ? 0 : 1} step="1"
        value={Number.isNaN(value[k]) ? '' : value[k]}
        onChange={e => change({ ...value, [k]: e.currentTarget.valueAsNumber })} />
    </label>)}
  </div>
}

export function ProjectForm({ project, teams, close, refresh }: FormProps & { project?: Project; teams: Team[] }) {
  const { t } = useTranslation()
  const [name, setName] = useState(project?.name ?? '')
  const [teamId, setTeamId] = useState(project?.teamId ?? teams[0]?.id ?? '')
  const [budget, setBudget] = useState(project?.budget ?? defaultBudget)
  const { run, busy, error } = useProjectAction()
  const valid = validBudget(budget) && (!project || dimensions.every(k => budget[k] >= project.allocated[k]))
  return <Modal open escapeClose={!busy} title={t(project ? 'projects.editProject' : 'projects.newProject')} onClose={() => !busy && close()}>
    <form className="space-y-4" onSubmit={e => {
      e.preventDefault()
      if (valid && name.trim() && teamId) void run(async () => {
        const saved = await api.saveProject(name.trim(), teamId, budget, project)
        refresh(saved.id)
        close()
      })
    }}>
      <label className="block space-y-1 text-sm">{t('projects.projectName')}
        <Input required maxLength={80} value={name} onChange={e => setName(e.target.value)} />
      </label>
      <label className="block space-y-1 text-sm">{t('projects.team')}
        <select className="hud-field" required disabled={Boolean(project)} value={teamId} onChange={e => setTeamId(e.target.value)}>
          {teams.map(team => <option key={team.id} value={team.id}>{team.name}</option>)}
        </select>
      </label>
      <BudgetFields value={budget} change={setBudget} />
      {!valid && <p className="text-xs text-warn">{t('projects.validation')}</p>}
      <FormError error={error} />
      <Button type="submit" disabled={busy || !name.trim() || !teamId || !valid}>{t('projects.save')}</Button>
    </form>
  </Modal>
}

export function AllocationForm({ project: p, close, refresh }: FormProps & { project: Project }) {
  const { t, i18n } = useTranslation()
  const { clusters, clusterId: active } = useCluster()
  const [clusterId, setTarget] = useState(active || clusters[0]?.id || '')
  const [namespace, setNamespace] = useState('')
  const [adopt, setAdopt] = useState(false)
  const [allocation, change] = useState<Budget>({ cpuMilli: 500, memoryMi: 512, storageGi: 1, pods: 5 })
  const [preview, show] = useState<AllocationPreview>()
  const [checked, check] = useState(false)
  const { busy, error, run, setError } = useProjectAction()
  const input = { namespace, clusterId, allocation, adopt }
  const fits = canAllocate(p, allocation)
  const target = clusters.find(c => c.id === clusterId)
  const valid = Boolean(target && validLabel(namespace) && !/^(default$|kube-|ck-drill-)/.test(namespace) && fits)
  const limits = preview?.plan.limitRange.limits[0]
  function reset() { check(false); show(undefined) }
  function submit() {
    if (!valid) return
    void run(async () => {
      if (!preview) {
        const result = await api.previewAllocation(p.id, input)
        if (!matchesAllocation(p, input, result, Date.now())) { setError('changed'); return }
        show(result)
        return
      }
      if (!checked || !matchesAllocation(p, input, preview, Date.now())) {
        setError('changed')
        reset()
        return
      }
      try {
        await api.confirmAllocation(p.id, clusterId, preview.ticket)
        close()
      } finally {
        reset()
        refresh()
      }
    })
  }
  return <Modal open title={t('projects.allocate')} subtitle={p.name} escapeClose={!busy} onClose={() => !busy && close()}>
    <form className="space-y-4" onSubmit={e => { e.preventDefault(); submit() }}>
      {!preview ? <fieldset className="min-w-0 space-y-3" disabled={busy}>
        <label className="block space-y-1 text-sm">{t('projects.chooseCluster')}
          <select className="hud-field" value={clusterId} required onChange={e => setTarget(e.target.value)}>
            {clusters.map(c => <option key={c.id} value={c.id}>{c.name}</option>)}
          </select>
        </label>
        <label className="block space-y-1 text-sm">{t('projects.namespace')}
          <Input required value={namespace} maxLength={63} onChange={e => setNamespace(e.target.value)} />
        </label>
        <label className="flex items-center gap-2 text-sm">
          <input type="checkbox" checked={adopt} onChange={e => setAdopt(e.target.checked)} />{t('projects.adopt')}
        </label>
        <p className="text-xs text-text-dim">{t(adopt ? 'projects.adoptHint' : 'projects.newHint')}</p>
        <BudgetFields value={allocation} change={change} />
        {!fits && <p className="text-xs text-warn">{t(validBudget(allocation) ? 'projects.over' : 'projects.validation')}</p>}
      </fieldset> : <>
        <div className="space-y-2 rounded-lg border border-line bg-mist p-3 text-sm">
          <strong className="break-all">{target?.name} / {namespace}</strong>
          {adopt && <Badge tone="warn">{t('projects.adopt')}</Badge>}
          {preview.plan.namespaceUid && <code className="block break-all text-xs">{preview.plan.namespaceUid}</code>}
          <dl className="grid grid-cols-[1fr_auto] gap-1 text-xs">
            {Object.entries(preview.plan.quota.hard).map(([key, val]) =>
              <div key={key} className="contents"><dt>{key}</dt><dd className="font-mono">{val}</dd></div>)}
          </dl>
          {limits && <p className="text-xs">{t('projects.defaults')} · CPU {limits.defaultRequest.cpu} / {limits.default.cpu} · RAM {limits.defaultRequest.memory} / {limits.default.memory}</p>}
        </div>
        <p className="text-xs text-text-dim">{t('projects.expires', { time: new Date(preview.expiresAt).toLocaleTimeString(i18n.language) })}</p>
        <label className="flex items-center gap-2 text-sm">
          <input type="checkbox" checked={checked} onChange={e => check(e.target.checked)} />{t('projects.check')}
        </label>
      </>}
      <FormError error={error} />
      <div className="flex flex-wrap gap-2">
        {preview && <Button type="button" variant="outline" onClick={reset} disabled={busy}>{t('projects.back')}</Button>}
        <Button type="submit" disabled={busy || !valid || (!!preview && !checked)}>{t(preview ? 'projects.confirm' : 'projects.preview')}</Button>
      </div>
    </form>
  </Modal>
}

export function TeamForm({ teams, close, refresh }: FormProps & { teams: Team[] }) {
  const { t } = useTranslation()
  const [name, setName] = useState('')
  const [selected, select] = useState('')
  const [username, setUser] = useState('')
  const [role, setRole] = useState('viewer')
  const [remove, setRemove] = useState<number>()
  const { busy, error, run, setError } = useProjectAction()
  const team = teams.find(v => v.id === selected) ?? teams[0]
  function reset(id: string) { select(id); setRemove(undefined); setUser(''); setRole('viewer'); setError('') }
  return <Modal open wide title={t('projects.teams')} escapeClose={!busy} onClose={() => !busy && close()}>
    <div className="space-y-4">
      <form className="flex flex-wrap items-end gap-2 border-b border-line pb-4" onSubmit={e => {
        e.preventDefault()
        if (name.trim()) void run(async () => {
          const created = await api.createTeam(name.trim())
          refresh()
          setName('')
          reset(created.id)
        })
      }}>
        <label className="min-w-0 flex-auto space-y-1 text-sm">{t('projects.teamName')}
          <Input required maxLength={80} value={name} onChange={e => setName(e.target.value)} />
        </label>
        <Button disabled={busy || !name.trim()} type="submit">{t('projects.createTeam')}</Button>
      </form>
      {team ? <>
        <label className="block space-y-1 text-sm">{t('projects.chooseTeam')}
          <select className="hud-field" value={team.id} disabled={busy} onChange={e => reset(e.target.value)}>
            {teams.map(v => <option key={v.id} value={v.id}>{v.name}</option>)}
          </select>
        </label>
        <p className="text-xs leading-relaxed text-text-dim">{t('projects.scopeHint')}</p>
        <form className="flex flex-wrap items-end gap-2" onSubmit={e => {
          e.preventDefault()
          if (username.trim()) void run(async () => {
            await api.setMember(team.id, username.trim(), role)
            setUser('')
            refresh()
          })
        }}>
          <label className="min-w-0 flex-auto space-y-1 text-sm">{t('projects.username')}
            <Input value={username} maxLength={50} required onChange={e => setUser(e.target.value)} />
          </label>
          <label className="min-w-0 space-y-1 text-sm">{t('projects.role')}
            <select className="hud-field" value={role} onChange={e => setRole(e.target.value)}>
              <option value="viewer">{t('projects.viewer')}</option>
              <option value="editor">{t('projects.editor')}</option>
            </select>
          </label>
          <Button type="submit" disabled={busy || !username.trim()}>{t('projects.set')}</Button>
        </form>
        <ul className="divide-y divide-line">
          {team.members.map(m => <li key={m.userId} className="flex flex-wrap items-center gap-2 py-2 text-sm">
            <button type="button" className="mr-auto break-all text-cyan" onClick={() => { setUser(m.username); setRole(m.role) }}>{m.username}</button>
            <Badge>{t('projects.' + m.role)}</Badge>
            <Button variant="ghost" disabled={busy} onClick={() => setRemove(m.userId)}>{t('projects.remove')}</Button>
          </li>)}
        </ul>
        {!team.members.length && <div className="flex flex-wrap items-center justify-between gap-2 text-sm">
          <span className="text-text-dim">{t('projects.noMembers')}</span>
          <Button variant="outline" onClick={() => setRemove(0)}>{t('projects.deleteTeam')}</Button>
        </div>}
        {remove !== undefined && <div className="space-y-2 rounded-lg border border-danger/30 p-3 text-sm">
          <p className="break-all">{t('projects.guard', { name: remove ? team.members.find(m => m.userId === remove)?.username : team.name })}</p>
          {!!remove && <p className="text-xs text-text-dim">{t('projects.conflictHint')}</p>}
          <div className="flex gap-2">
            <Button variant="outline" disabled={busy} onClick={() => setRemove(undefined)}>{t('projects.cancel')}</Button>
            <Button variant="danger" disabled={busy} onClick={() => void run(async () => {
              if (remove) await api.removeMember(team.id, remove)
              else await api.deleteTeam(team.id)
              reset(remove ? team.id : '')
              refresh()
            })}>{t('projects.remove')}</Button>
          </div>
        </div>}
      </> : <p className="text-sm text-text-dim">{t('projects.noTeams')}</p>}
      <FormError error={error} />
    </div>
  </Modal>
}
