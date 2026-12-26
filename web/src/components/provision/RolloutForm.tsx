import { useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { isAxiosError } from 'axios'
import { Beaker, Server, ShieldCheck } from 'lucide-react'
import { Badge, Button, Card, Input } from '@/components/ui'
import { createRollout, listCandidates } from '@/api/rollouts'
import { validateBatches, type RolloutInput, type Rollout } from '@/lib/rollouts'

type FormProps = { userId?: number; onSave: (row: Rollout) => void; onClose?: () => void }

const limits = [
  ['minScore', 80, 100], ['minCoverage', 70, 100], ['stableSeconds', 30, 900],
] as const

export function RolloutForm({ userId, onSave, onClose }: FormProps) {
  const { t } = useTranslation()
  const [simulation, setSimulation] = useState(true)
  const [targetVersion, setTarget] = useState('1.36.1')
  const [name, setName] = useState(t('rollouts.example'))
  const [scenario, setScenario] = useState('success')
  const [policy, setPolicy] = useState({ minScore: 90, minCoverage: 80, stableSeconds: 60 })
  const [groups, setGroups] = useState<Record<string, number>>({ 'sim-lab': 1, 'sim-east': 2, 'sim-west': 2 })
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const inventory = useQuery({
    queryKey: ['rollout-sources', userId, simulation],
    queryFn: ({ signal }) => listCandidates(simulation, signal),
    retry: 1,
  })
  const sources = inventory.isSuccess ? inventory.data : undefined
  const count = Math.max(2, ...Object.values(groups))
  const batches = Array.from({ length: count }, (_, index) =>
    Object.keys(groups).filter(id => groups[id] === index + 1))
  const input: RolloutInput = {
    name: name.trim(), targetVersion: targetVersion.trim(), simulation, scenario: simulation ? scenario : '',
    batches, ...policy,
  }
  const hint = validateBatches(input, sources)
  function changeMode(sim: boolean) {
    if (sim === simulation) return
    setGroups(sim ? { 'sim-lab': 1, 'sim-east': 2, 'sim-west': 2 } : {})
    setTarget(sim ? '1.36.1' : '')
    setName(sim ? t('rollouts.example') : '')
    setSimulation(sim)
    setError('')
  }
  async function save() {
    if (busy || !input.name || hint) return
    setBusy(true)
    setError('')
    try {
      onSave(await createRollout(input))
    } catch (e) {
      setError(isAxiosError(e) && e.response?.status === 422 ? 'scope' : 'failed')
      void inventory.refetch()
    } finally {
      setBusy(false)
    }
  }
  return <Card className="min-w-0 p-4 sm:p-5">
    <form className="grid min-w-0 gap-5 text-sm" onSubmit={e => { e.preventDefault(); void save() }}>
      <div className="flex flex-wrap items-center justify-between gap-3">
        <h2 className="text-base font-semibold">{t('rollouts.new')}</h2>
        <div className="flex max-w-full flex-wrap gap-1 rounded-xl bg-mist p-1">
          {[true, false].map(sim => <button key={String(sim)} type="button" aria-pressed={simulation === sim}
            className={'flex items-center gap-2 rounded-lg px-3 py-2 ' + (simulation === sim ? 'bg-panel-solid text-cyan shadow-sm' : 'text-text-dim')}
            onClick={() => changeMode(sim)} disabled={busy}>
            {sim ? <Beaker size={15} /> : <Server size={15} />}
            {t(sim ? 'rollouts.sim' : 'rollouts.live')}
          </button>)}
        </div>
      </div>
      <p className={simulation ? 'text-text-dim' : 'text-warn'}>{t(simulation ? 'rollouts.simHint' : 'rollouts.liveHint')}</p>
      <div className="grid min-w-0 items-end gap-3 sm:grid-cols-2 lg:grid-cols-3">
        <label className="min-w-0 space-y-1"><span>{t('rollouts.name')}</span>
          <Input required maxLength={80} value={name} onChange={e => setName(e.target.value)} />
        </label>
        <label className="min-w-0 space-y-1"><span>{t('inspect.target')}</span>
          <Input required maxLength={16} value={targetVersion} onChange={e => setTarget(e.target.value)} placeholder="1.36.1" />
        </label>
        {simulation && <label className="min-w-0 space-y-1"><span>{t('rollouts.scenario')}</span>
          <select className="hud-field w-full min-w-0" value={scenario} onChange={e => setScenario(e.target.value)}>
            {['success', 'preflight', 'upgrade', 'health'].map(key => <option value={key} key={key}>{t('rollouts.scenario_' + key)}</option>)}
          </select>
        </label>}
      </div>
      <div className="min-w-0 space-y-2">
        <div className="flex flex-wrap items-center gap-2">
          <h3 className="font-semibold">{t('rollouts.assign')}</h3>
          <Badge tone="accent">{t('rollouts.chosen', { n: batches.flat().length })}</Badge>
          {!simulation && sources && <Badge>{t('rollouts.excluded', { n: sources.excluded })}</Badge>}
        </div>
        <p className="text-xs text-text-dim">{t('rollouts.groupHint')}</p>
        {inventory.isError && <p role="alert" className="text-danger">{t('rollouts.failed')}</p>}
        {sources && !sources.candidates.length && <p className="rounded-lg bg-mist p-3 text-text-dim">{t('rollouts.empty')}</p>}
        {sources?.candidates.map(c => <div key={c.planId} className="grid min-w-0 items-center gap-2 rounded-lg border border-line p-3 sm:grid-cols-[1fr_auto]">
          <div className="flex min-w-0 flex-wrap items-center gap-2">
            <span className="break-all font-medium">{c.name}</span>
            <Badge tone={c.pilot ? 'ok' : 'neutral'}>{c.environment || '—'}</Badge>
            <span className="font-mono text-xs text-text-dim">v{c.version}</span>
          </div>
          <select className="hud-field w-full min-w-0 sm:w-44" aria-label={t('rollouts.assignTo', { name: c.name })}
            value={groups[c.planId] || 0} onChange={e => setGroups({ ...groups, [c.planId]: Number(e.target.value) })}>
            <option value={0}>{t('rollouts.skip')}</option>
            {Array.from({ length: Math.min(sources.candidates.length, 12) }, (_, i) =>
              <option value={i + 1} key={i} disabled={!i && !c.pilot}>{i ? t('rollouts.batch', { n: i + 1 }) : t('rollouts.pilot')}</option>)}
          </select>
        </div>)}
      </div>
      <fieldset className="grid min-w-0 gap-3 sm:grid-cols-3">
        <legend className="mb-2 flex items-center gap-2 font-semibold"><ShieldCheck size={16} className="text-cyan" />{t('rollouts.policy')}</legend>
        {limits.map(([key, min, max]) => <label key={key} className="min-w-0 space-y-1">
          <span>{t('rollouts.' + key)} <small className="text-text-dim">{min}–{max}</small></span>
          <Input type="number" min={min} max={max} required value={policy[key] || ''}
            onChange={e => setPolicy({ ...policy, [key]: Number(e.target.value) })} />
        </label>)}
      </fieldset>
      <div className="flex flex-wrap items-center gap-3">
        <Button type="submit" disabled={busy || !input.name || !!hint}>{t('rollouts.save')}</Button>
        {onClose && <Button type="button" variant="ghost" disabled={busy} onClick={onClose}>{t('common.cancel')}</Button>}
        {(error || (hint && hint !== 'groupHint' && sources)) && <span role="alert" className="text-warn">{t('rollouts.' + (error || hint))}</span>}
      </div>
    </form>
  </Card>
}
