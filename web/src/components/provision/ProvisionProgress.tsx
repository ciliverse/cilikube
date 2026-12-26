import { useEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import { Link } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { useQuery } from '@tanstack/react-query'
import { Ban, CheckCircle2, ChevronDown, ChevronRight, Circle, Loader2, XCircle } from 'lucide-react'
import { Badge, Button, Card, EmptyState } from '@/components/ui'
import {
  PHASE_ORDER,
  canCheck,
  canResumeUpgrade,
  canScale,
  canUninstall,
  elapsed,
  installAction,
  percent,
  planAddons,
  planShape,
  dualRoleHostIds,
  planTone,
  provisionApi,
  stepKind,
  type ProvisionPlan,
  type ProvisionPlanDetail,
  type ProvisionStep,
  type StepStatus,
} from '@/api/provision'
import { CNIRepositoryField } from './CNIRepositoryField'
import { PreflightDetails } from '@/components/provision/PreflightDetails'
import { cn } from '@/lib/utils'

export type PlanAction = 'fresh' | 'resume' | 'check' | 'cancel' | 'uninstall'

function StatusIcon({ status, className }: { status: StepStatus; className?: string }) {
  const base = cn('h-4 w-4 shrink-0', className)
  switch (status) {
    case 'succeeded':
      return <CheckCircle2 className={cn(base, 'text-ok')} />
    case 'failed':
      return <XCircle className={cn(base, 'text-danger')} />
    case 'running':
      return <Loader2 className={cn(base, 'animate-spin text-cyan')} />
    case 'canceled':
      return <Ban className={cn(base, 'text-warn')} />
    default:
      return <Circle className={cn(base, 'text-text-dim/50')} />
  }
}

function useNow(active: boolean) {
  const [now, setNow] = useState(() => Date.now())
  useEffect(() => {
    if (!active) return
    const id = window.setInterval(() => setNow(Date.now()), 1000)
    return () => window.clearInterval(id)
  }, [active])
  return now
}

function phaseStatus(steps: ProvisionStep[]): StepStatus {
  if (steps.some((s) => s.status === 'failed')) return 'failed'
  if (steps.some((s) => s.status === 'running')) return 'running'
  if (steps.some((s) => s.status === 'canceled')) return 'canceled'
  if (steps.length && steps.every((s) => s.status === 'succeeded')) return 'succeeded'
  return 'pending'
}

function groupSteps(steps: ProvisionStep[]) {
  const order: string[] = []
  for (const step of steps) {
    if (!order.includes(step.phase)) order.push(step.phase)
  }
  order.sort((a, b) => {
    const ia = PHASE_ORDER.indexOf(a as (typeof PHASE_ORDER)[number])
    const ib = PHASE_ORDER.indexOf(b as (typeof PHASE_ORDER)[number])
    return (ia < 0 ? 99 : ia) - (ib < 0 ? 99 : ib)
  })
  return order.map((phase) => ({ phase, steps: steps.filter((s) => s.phase === phase) }))
}

export function PlanProgressBar({ plan }: { plan: ProvisionPlan }) {
  const pct = percent(plan.progress)
  return (
    <div className="h-2 w-full overflow-hidden rounded-full bg-cyan-faint" aria-hidden>
      <div
        className={cn(
          'h-full rounded-full transition-all duration-500',
          plan.status === 'failed'
            ? 'bg-danger'
            : plan.status === 'canceled' || plan.status === 'uninstalled'
              ? 'bg-warn'
              : plan.status === 'succeeded'
                ? 'bg-ok'
                : 'bg-cyan',
        )}
        style={{ width: `${pct}%` }}
      />
    </div>
  )
}

/** Proxy, mirror, and add-on settings of a plan, or nothing when none are set. */
export function PlanExtras({ plan }: { plan: ProvisionPlan }) {
  const { t } = useTranslation()
  const addons = planAddons(plan)
  const parts = [
    plan.http_proxy || plan.https_proxy
      ? t('provision.summaryProxy', { proxy: plan.http_proxy || plan.https_proxy })
      : '',
    plan.package_mirror ? t('provision.summaryPackageMirror', { mirror: plan.package_mirror }) : '',
    plan.apt_mirror ? t('provision.summaryAptMirror', { mirror: plan.apt_mirror }) : '',
    addons.length ? t('provision.summaryAddons', { addons: addons.join(', ') }) : '',
  ].filter(Boolean)
  if (!parts.length) return null
  return <span className="text-xs text-text-dim">{parts.join(' · ')}</span>
}

export function PendingUpgradeBadge({ plan }: { plan: ProvisionPlan }) {
  const { t } = useTranslation()
  if (!canResumeUpgrade(plan)) return null
  return <Badge tone="warn">{t('provision.upgradePending', { version: plan.target_version })}</Badge>
}

function StepOutput({ text, follow }: { text: string; follow: boolean }) {
  const { t } = useTranslation()
  const ref = useRef<HTMLPreElement>(null)
  useEffect(() => {
    const el = ref.current
    if (!el || !follow) return
    el.scrollTop = el.scrollHeight
  }, [text, follow])
  return (
    <pre
      ref={ref}
      className="max-h-80 overflow-auto whitespace-pre-wrap break-all rounded border border-line bg-panel-solid p-2 font-mono text-[11px] leading-relaxed text-text-dim"
    >
      {text || t('provision.noOutput')}
    </pre>
  )
}

export function ProvisionProgress({
  planId,
  busy = false,
  onAction,
  onScale,
  onResumeUpgrade,
  extra,
}: {
  planId: string
  /** True while a plan action request is in flight; disables the header buttons. */
  busy?: boolean
  onAction: (id: string, action: PlanAction, cniRepository?: string) => Promise<void>
  onScale?: (plan: ProvisionPlan) => void
  onResumeUpgrade?: (plan: ProvisionPlan) => void
  /** Rendered between the header card and the step list, e.g. the Day-2 operations card. */
  extra?: (plan: ProvisionPlanDetail) => ReactNode
}) {
  const { t } = useTranslation()
  const q = useQuery({
    queryKey: ['provision-plan', planId],
    queryFn: () => provisionApi.plan(planId),
    refetchInterval: (query) => (query.state.data?.status === 'running' ? 1500 : false),
  })
  const plan = q.data
  const running = plan?.status === 'running'
  const now = useNow(!!running)
  const [open, setOpen] = useState<Record<number, boolean>>({})
  const [showEvents, setShowEvents] = useState(false)
  const [cniRepository, setCNIRepository] = useState<string>()

  const groups = useMemo(() => groupSteps(plan?.steps || []), [plan?.steps])

  if (q.isLoading) return <EmptyState>{t('common.loading')}</EmptyState>
  if (!plan) return <EmptyState>{q.error ? String((q.error as Error).message) : t('provision.noPlans')}</EmptyState>

  const p = plan.progress
  const pct = percent(p)
  const install = installAction(plan)
  const current = p.step_key
    ? `${t(`provision.step.${stepKind(p.step_key)}`)}${p.step_host ? ` · ${p.step_host}` : ''}`
    : ''
  const stepLabel = (step: ProvisionStep) => t(`provision.step.${stepKind(step.key)}`)
  const phaseLabel = (phase: string) => {
    const key = `provision.phase.${phase}`
    const translated = t(key)
    return translated === key ? phase : translated
  }

  return (
    <div className="space-y-3">
      <Card className="space-y-3 p-4">
        <div className="flex flex-wrap items-center gap-2">
          <h2 className="text-base font-semibold text-text">{plan.name}</h2>
          <Badge tone={planTone(plan.status)}>{t(`provision.status.${plan.status}`)}</Badge>
          <PendingUpgradeBadge plan={plan} />
          {plan.attempt ? <span className="text-xs text-text-dim">{t('provision.attempt', { n: plan.attempt })}</span> : null}
          <span className="text-xs text-text-dim">
            {planShape(t, plan)} · v{plan.kubernetes_version} · {plan.cni}
            {dualRoleHostIds(plan).length ? ` · ${t('provision.dualRole')} × ${dualRoleHostIds(plan).length}` : ''}
          </span>
          <PlanExtras plan={plan} />
          <span className="ml-auto flex flex-wrap gap-2">
            {plan.cluster_id && plan.status !== 'uninstalled' ? (
              <Link to="/clusters">
                <Button type="button" variant="outline">
                  {t('provision.openCluster')}
                </Button>
              </Link>
            ) : null}
            {running ? (
              <Button type="button" variant="danger" disabled={busy} onClick={() => void onAction(plan.id, 'cancel')}>
                {t('provision.cancel')}
              </Button>
            ) : null}
            {install ? (
              <Button type="button" disabled={busy} onClick={() => void onAction(plan.id, install, install === 'resume' && !plan.offline_bundle_id ? cniRepository : undefined)}>
                {install === 'resume' ? t('provision.resume') : t('provision.run')}
              </Button>
            ) : null}
            {canCheck(plan) ? (
              <Button type="button" variant="outline" disabled={busy} onClick={() => void onAction(plan.id, 'check')}>
                {t('provision.checkOnly')}
              </Button>
            ) : null}
            {canResumeUpgrade(plan) && onResumeUpgrade ? (
              <Button type="button" disabled={busy} onClick={() => onResumeUpgrade(plan)}>
                {t('provision.resumeUpgrade', { version: plan.target_version })}
              </Button>
            ) : null}
            {!running && canScale(plan) && onScale ? (
              <Button type="button" variant="outline" disabled={busy} onClick={() => onScale(plan)}>
                {t('provision.scale')}
              </Button>
            ) : null}
            {!running && canUninstall(plan) ? (
              <Button type="button" variant="danger" disabled={busy} onClick={() => void onAction(plan.id, 'uninstall')}>
                {t('provision.uninstall')}
              </Button>
            ) : null}
          </span>
        </div>
        {install === 'resume' && !plan.offline_bundle_id && plan.cni !== 'cilium' ? (
          <CNIRepositoryField
            cni={plan.cni}
            value={cniRepository ?? plan.cni_image_repository ?? ''}
            onChange={setCNIRepository}
          />
        ) : null}
        <PlanProgressBar plan={plan} />
        <div className="flex flex-wrap items-center gap-x-4 gap-y-1 text-xs text-text-dim">
          <span>{t('provision.progressLabel', { done: p.done, total: p.total, pct })}</span>
          {plan.started_at ? (
            <span>{t('provision.elapsed', { d: elapsed(plan.started_at, plan.finished_at, now) })}</span>
          ) : null}
          {current && running ? <span className="text-cyan">{t('provision.currentStep', { step: current })}</span> : null}
          {current && p.step_error ? <span className="text-danger">{t('provision.failedStep', { step: current })}</span> : null}
        </div>
        {p.step_error && !running ? (
          <p className="rounded border border-danger/30 bg-danger/10 px-3 py-2 text-xs text-danger">{p.step_error}</p>
        ) : null}
        {groups.length ? (
          <ol className="grid grid-cols-2 gap-2 sm:grid-cols-4 lg:grid-cols-7">
            {groups.map(({ phase, steps }) => {
              const status = phaseStatus(steps)
              const done = steps.filter((s) => s.status === 'succeeded').length
              return (
                <li
                  key={phase}
                  className={cn(
                    'flex items-center gap-2 rounded border px-2 py-1.5 text-xs',
                    status === 'running' ? 'border-cyan bg-cyan-faint text-text' : 'border-line text-text-dim',
                    status === 'failed' && 'border-danger/50 text-danger',
                  )}
                >
                  <StatusIcon status={status} />
                  <span className="truncate">{phaseLabel(phase)}</span>
                  {steps.length > 1 ? <span className="ml-auto tabular-nums">{done}/{steps.length}</span> : null}
                </li>
              )
            })}
          </ol>
        ) : null}
      </Card>

      {extra ? extra(plan) : null}

      {groups.map(({ phase, steps }) => (
        <Card key={phase} className="p-0">
          <div className="flex items-center gap-2 border-b border-line px-4 py-2 text-sm font-semibold">
            <StatusIcon status={phaseStatus(steps)} />
            {phaseLabel(phase)}
          </div>
          <ul className="divide-y divide-line">
            {steps.map((step) => {
              const notice = step.phase === 'preflight' && step.status === 'succeeded' &&
                (Boolean(step.message) || step.check_report?.items.some((c) => c.status === 'warn' || c.status === 'unknown'))
              const isOpen = open[step.seq] ?? (step.status === 'running' || step.status === 'failed')
              return (
                <li key={step.seq} className="px-4 py-2">
                  <button
                    type="button"
                    className="flex w-full items-center gap-2 text-left text-sm"
                    onClick={() => setOpen((prev) => ({ ...prev, [step.seq]: !isOpen }))}
                  >
                    {isOpen ? <ChevronDown className="h-4 w-4 text-text-dim" /> : <ChevronRight className="h-4 w-4 text-text-dim" />}
                    <StatusIcon status={step.status} />
                    <span className="text-text">{stepLabel(step)}</span>
                    {step.host_name ? <span className="text-xs text-text-dim">{step.host_name}</span> : null}
                    <span className="ml-auto flex items-center gap-2">
                      {step.started_at ? (
                        <span className="text-xs tabular-nums text-text-dim">
                          {elapsed(step.started_at, step.finished_at, now)}
                        </span>
                      ) : null}
                      <Badge tone={notice ? 'warn' : planTone(step.status)}>
                        {notice ? t('provision.preflight.completedWithNotes') : t(`provision.stepStatus.${step.status}`)}
                      </Badge>
                    </span>
                  </button>
                  {step.message && (notice || step.status !== 'succeeded') ? (
                    <p className={cn('mt-1 pl-6 text-xs', notice ? 'text-warn' : 'text-danger')}>{step.message}</p>
                  ) : null}
                  {step.check_report ? (
                    <div className="mt-2"><PreflightDetails report={step.check_report} /></div>
                  ) : step.phase === 'preflight' && step.finished_at && step.status !== 'canceled' ? (
                    <p className="mt-1 pl-6 text-xs text-text-dim">{t('provision.preflight.legacyStep')}</p>
                  ) : null}
                  {isOpen ? (
                    <div className="mt-2 pl-6">
                      <StepOutput text={step.output} follow={step.status === 'running'} />
                    </div>
                  ) : null}
                </li>
              )
            })}
          </ul>
        </Card>
      ))}

      {plan.log ? (
        <Card className="p-0">
          <button
            type="button"
            className="flex w-full items-center gap-2 px-4 py-2 text-left text-sm font-semibold"
            onClick={() => setShowEvents((v) => !v)}
          >
            {showEvents ? <ChevronDown className="h-4 w-4" /> : <ChevronRight className="h-4 w-4" />}
            {t('provision.events')}
          </button>
          {showEvents ? (
            <pre className="max-h-64 overflow-auto border-t border-line p-4 font-mono text-[11px] text-text-dim">
              {plan.log}
            </pre>
          ) : null}
        </Card>
      ) : null}
    </div>
  )
}
