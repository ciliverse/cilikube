import { useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Archive, ArrowUpCircle, Download, Puzzle, RotateCcw, Trash2 } from 'lucide-react'
import { Badge, Button, Card, EmptyState } from '@/components/ui'
import {
  canAddons,
  canBackup,
  backupVersionMismatch,
  canRestore,
  canRestartUpgrade,
  canResumeUpgrade,
  canUpgrade,
  formatBytes,
  nextMinorGuess,
  versionMissing,
  planAddons,
  planTone,
  provisionApi,
  upgradeCandidates,
  type ProvisionBackup,
  type ProvisionSchedule,
  type ProvisionPlan,
  type StepStatus,
} from '@/api/provision'
import { MaintenancePolicy } from './MaintenancePolicy'
import { ChoiceField } from '@/components/provision/ChoiceField'
import { VersionSourceNote } from '@/components/provision/VersionSourceNote'
import { useKubernetesVersions } from '@/hooks/useKubernetesVersions'

const panel = 'space-y-2 rounded border border-line p-3'

function UpgradePanel({
  plan,
  disabled,
  onSubmit,
  onAbandon,
}: {
  plan: ProvisionPlan
  disabled: boolean
  onSubmit: (version: string) => void
  onAbandon: () => void
}) {
  const { t } = useTranslation()
  const versions = useKubernetesVersions({ plan_id: plan.id }, canUpgrade(plan))
  const candidates = upgradeCandidates(plan.kubernetes_version, versions.data?.releases || [])
  const [version, setVersion] = useState('')
  const touched = useRef(false)
  const first = candidates[0]?.version || ''
  useEffect(() => {
    if (!touched.current) setVersion(first)
  }, [first])
  const picked = candidates.find((c) => c.version === version)
  return (
    <section className={panel}>
      <h3 className="flex items-center gap-2 text-sm font-semibold text-text">
        <ArrowUpCircle className="h-4 w-4 text-cyan" />
        {t('provision.upgradeTitle')}
      </h3>
      <p className="text-xs text-text-dim">{t('provision.upgradeCurrent', { version: plan.kubernetes_version })}</p>
      {canRestartUpgrade(plan) ? (
        <p className="text-xs leading-relaxed text-warn">
          {t('provision.upgradeRestartHint', { version: plan.target_version })}
        </p>
      ) : null}
      {canUpgrade(plan) ? (
        <>
          <ChoiceField
            resetKey={first ? 1 : 0}
            label={t('provision.upgradeTarget')}
            value={version}
            placeholder={
              first || t('provision.upgradeCustomPlaceholder', { version: nextMinorGuess(plan.kubernetes_version) })
            }
            options={candidates.map((c) => ({
              value: c.version,
              label: [
                c.version,
                c.kind === 'patch' ? t('provision.upgradePatch') : t('provision.upgradeMinor'),
                ...(c.verified ? [] : [t('provision.versionUnverified')]),
              ].join(' · '),
            }))}
            onChange={(v) => {
              touched.current = true
              setVersion(v)
            }}
          />
          <VersionSourceNote versions={versions} fallbackHint={t('provision.versionsFallbackUpgrade')} />
          {versions.data && !versions.loading && candidates.length === 0 ? (
            <p className="text-xs text-text-dim">{t('provision.upgradeNoCandidates', { source: versions.data.source })}</p>
          ) : null}
          {!picked && versionMissing(version, versions.data) ? (
            <p className="text-xs leading-relaxed text-warn">
              {t('provision.versionMissingUpgrade', { version: version.trim(), source: versions.data?.source })}
            </p>
          ) : null}
          {picked && !picked.verified ? (
            <p className="text-xs leading-relaxed text-warn">{t('provision.versionUnverifiedHint')}</p>
          ) : null}
          <p className="text-xs leading-relaxed text-text-dim">{t('provision.upgradeHint')}</p>
          <div className="flex flex-wrap gap-2">
            <Button type="button" disabled={disabled || !version.trim()} onClick={() => onSubmit(version.trim())}>
              {t('provision.upgradeRun')}
            </Button>
            {canRestartUpgrade(plan) ? (
              <Button type="button" variant="outline" disabled={disabled} onClick={onAbandon}>
                {t('provision.upgradeAbandon')}
              </Button>
            ) : null}
          </div>
        </>
      ) : (
        <p className="text-xs text-text-dim">
          {canResumeUpgrade(plan)
            ? t('provision.upgradeResumeHint', { version: plan.target_version })
            : t(plan.offline_bundle_id ? 'provision.offline.upgradeHint' : 'provision.upgradeNeedSucceeded')}
        </p>
      )}
    </section>
  )
}

function AddonsPanel({
  plan,
  options,
  disabled,
  onSubmit,
}: {
  plan: ProvisionPlan
  options: string[]
  disabled: boolean
  onSubmit: (addons: string[]) => void
}) {
  const { t } = useTranslation()
  const installed = planAddons(plan)
  const available = options.filter((name) => !installed.includes(name))
  const [picked, setPicked] = useState<string[]>([])
  return (
    <section className={panel}>
      <h3 className="flex items-center gap-2 text-sm font-semibold text-text">
        <Puzzle className="h-4 w-4 text-cyan" />
        {t('provision.addonsTitle')}
      </h3>
      <div className="flex flex-wrap items-center gap-1.5 text-xs text-text-dim">
        {t('provision.addonsInstalled')}:
        {installed.length ? (
          installed.map((name) => (
            <Badge key={name} tone="ok">
              {t(`provision.addon.${name}.name`, { defaultValue: name })}
            </Badge>
          ))
        ) : (
          <span>{t('provision.addonsNone')}</span>
        )}
      </div>
      {!canAddons(plan) ? (
        <p className="text-xs text-text-dim">{t('provision.addonsNeedSucceeded')}</p>
      ) : available.length === 0 ? (
        <p className="text-xs text-text-dim">{t('provision.addonsAllInstalled')}</p>
      ) : (
        <>
          {available.map((name) => (
            <label key={name} className="flex items-start gap-2 text-sm text-text">
              <input
                type="checkbox"
                className="mt-1"
                checked={picked.includes(name)}
                onChange={(e) =>
                  setPicked((prev) => (e.target.checked ? [...prev, name] : prev.filter((x) => x !== name)))
                }
              />
              <span>
                {t(`provision.addon.${name}.name`, { defaultValue: name })}
                <span className="mt-0.5 block text-xs text-text-dim">
                  {t(`provision.addon.${name}.desc`, { defaultValue: '' })}
                </span>
              </span>
            </label>
          ))}
          <Button type="button" disabled={disabled || picked.length === 0} onClick={() => onSubmit(picked)}>
            {t('provision.addonsRun')}
          </Button>
        </>
      )}
    </section>
  )
}

/** Upgrade, add-ons, and etcd backups for an installed cluster. Renders nothing before the cluster exists. */
export function ProvisionDay2({
  plan,
  addonOptions,
  onStarted,
}: {
  plan: ProvisionPlan
  addonOptions: string[]
  onStarted: () => Promise<void> | void
}) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const running = plan.status === 'running'
  const visible =
    plan.status !== 'uninstalled' && (canBackup(plan) || canResumeUpgrade(plan) || (running && Boolean(plan.cluster_id)))
  const [err, setErr] = useState('')
  const [notice, setNotice] = useState('')
  const [busy, setBusy] = useState(false)
  const policyKey = ['provision-schedules', plan.id]
  const policies = useQuery({
    queryKey: policyKey,
    queryFn: () => provisionApi.schedules(plan.id),
    enabled: visible,
    refetchInterval: 15_000,
  })
  const scheduledRun = policies.data?.some((p) => p.last_status === 'running')
  const scheduledBackup = policies.data?.some((p) => p.kind === 'backup' && p.enabled)
  const backupsQ = useQuery({
    queryKey: ['provision-backups', plan.id],
    queryFn: () => provisionApi.backups(plan.id),
    enabled: visible,
    refetchInterval: running ? 3000 : scheduledBackup ? 15_000 : false,
  })
  const wasRunning = useRef(running)
  useEffect(() => {
    if (wasRunning.current && !running) {
      void queryClient.invalidateQueries({ queryKey: ['provision-backups', plan.id] })
    }
    wasRunning.current = running
  }, [running, plan.id, queryClient])

  if (!visible) return null

  const disabled = Boolean(busy || running || scheduledRun)
  const backups = backupsQ.data || []

  const act = async (fn: () => Promise<string | void>) => {
    setErr('')
    setNotice('')
    setBusy(true)
    try {
      const message = await fn()
      if (message) setNotice(message)
    } catch (e) {
      setErr(e instanceof Error ? e.message : 'failed')
    } finally {
      setBusy(false)
    }
  }

  const started = async () => {
    await onStarted()
    await queryClient.invalidateQueries({ queryKey: ['provision-backups', plan.id] })
  }

  const upgrade = (version: string) => {
    if (!window.confirm(t('provision.confirmUpgrade', { from: plan.kubernetes_version, to: version }))) return
    void act(async () => {
      await provisionApi.upgrade(plan.id, version)
      await started()
    })
  }

  const abandonUpgrade = () => {
    if (!window.confirm(t('provision.confirmAbandonUpgrade', { version: plan.target_version, current: plan.kubernetes_version })))
      return
    void act(async () => {
      await provisionApi.abandonUpgrade(plan.id)
      await started()
    })
  }

  const installAddons = (addons: string[]) => {
    if (!window.confirm(t('provision.confirmAddons', { addons: addons.join(', ') }))) return
    void act(async () => {
      await provisionApi.installAddons(plan.id, addons)
      await started()
    })
  }

  const backupNow = () =>
    void act(async () => {
      await provisionApi.createBackup(plan.id)
      await started()
    })

  const download = (b: ProvisionBackup) =>
    void act(async () => {
      const res = await provisionApi.downloadBackup(plan.id, b)
      return res.verified
        ? t('provision.downloadVerified', { name: res.filename })
        : t('provision.downloadUnverified', { name: res.filename, sha: res.sha256 || b.sha256 })
    })

  const restore = (b: ProvisionBackup) => {
    const typed = window.prompt(t('provision.confirmRestore', { name: b.name }))
    if (typed === null) return
    if (typed.trim() !== b.name) {
      setErr(t('provision.restoreNameMismatch'))
      return
    }
    void act(async () => {
      await provisionApi.restoreBackup(plan.id, b.id)
      await started()
    })
  }

  const remove = (b: ProvisionBackup) => {
    if (!window.confirm(t('provision.confirmDeleteBackup', { name: b.name }))) return
    void act(async () => {
      const res = await provisionApi.deleteBackup(plan.id, b.id)
      await queryClient.invalidateQueries({ queryKey: ['provision-backups', plan.id] })
      return res?.warning ? t('provision.backupDeletedWarn', { warning: res.warning }) : t('provision.backupDeleted')
    })
  }

  return (
    <Card className="space-y-3 p-4">
      <div className="flex flex-wrap items-center gap-2">
        <h2 className="text-sm font-semibold text-text">{t('provision.day2Title')}</h2>
        <span className="text-xs text-text-dim">{running ? t('provision.day2Busy') : t('provision.day2Hint')}</span>
      </div>
      {err ? (
        <div className="rounded border border-danger/30 bg-danger/10 px-3 py-2 text-xs text-danger">{err}</div>
      ) : null}
      {notice ? (
        <div className="rounded border border-ok/30 bg-ok/10 px-3 py-2 text-xs text-ok break-all">{notice}</div>
      ) : null}
      <div className="grid gap-3 md:grid-cols-2">
        <UpgradePanel
          key={`${plan.id}-${plan.kubernetes_version}-${plan.target_version}`}
          plan={plan}
          disabled={disabled}
          onSubmit={upgrade}
          onAbandon={abandonUpgrade}
        />
        <AddonsPanel
          key={`${plan.id}-${planAddons(plan).join(',')}`}
          plan={plan}
          options={addonOptions}
          disabled={disabled}
          onSubmit={installAddons}
        />
      </div>
      {policies.error && <p className="text-xs text-danger">{(policies.error as Error).message}</p>}
      {policies.isLoading && <p className="text-xs text-text-dim">{t('common.loading')}</p>}
      <div className="grid gap-3 md:grid-cols-2">
        {policies.data?.map((p) => <MaintenancePolicy
          key={`${plan.id}-${p.kind}-${p.enabled}-${p.cron}-${p.renew_before_days}`}
          planId={plan.id}
          policy={p}
          disabled={disabled}
          onSaved={(saved) => queryClient.setQueryData<ProvisionSchedule[]>(policyKey, (old) =>
            old?.map((item) => item.kind === saved.kind ? saved : item))}
        />)}
      </div>
      <section className={panel}>
        <div className="flex flex-wrap items-center gap-2">
          <h3 className="flex items-center gap-2 text-sm font-semibold text-text">
            <Archive className="h-4 w-4 text-cyan" />
            {t('provision.backupTitle')}
          </h3>
          <span className="text-xs text-text-dim">
            {plan.topology === 'single' ? t('provision.backupHint') : t('provision.backupHintHa')}
          </span>
          <Button
            type="button"
            className="ml-auto"
            disabled={disabled || !canBackup(plan)}
            onClick={backupNow}
          >
            {t('provision.backupNow')}
          </Button>
        </div>
        {backupsQ.error ? (
          <p className="text-xs text-danger">{(backupsQ.error as Error).message}</p>
        ) : backups.length === 0 ? (
          <EmptyState>{backupsQ.isLoading ? t('common.loading') : t('provision.backupEmpty')}</EmptyState>
        ) : (
          <div className="overflow-x-auto">
            <table className="w-full text-sm">
              <thead className="text-left text-xs text-text-dim">
                <tr>
                  <th className="px-2 py-1.5 font-medium">{t('provision.name')}</th>
                  <th className="px-2 py-1.5 font-medium">{t('provision.backupSize')}</th>
                  <th className="px-2 py-1.5 font-medium">SHA-256</th>
                  <th className="px-2 py-1.5 font-medium">{t('provision.backupStatus')}</th>
                  <th className="px-2 py-1.5 font-medium">{t('provision.backupCreated')}</th>
                  <th className="px-2 py-1.5 text-right font-medium">{t('provision.actions')}</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-line">
                {backups.map((b) => {
                  const ok = b.status === 'succeeded'
                  const mismatch = backupVersionMismatch(plan, b)
                  return (
                    <tr key={b.id} className="align-top">
                      <td className="px-2 py-1.5">
                        <div className="font-mono text-xs text-text">{b.name} {b.scheduled && <Badge tone="neutral">{t('provision.maintenance.scheduled')}</Badge>}</div>
                        {b.host_name || b.kubernetes_version ? (
                          <div className="text-[11px] text-text-dim">
                            {[b.host_name, b.kubernetes_version ? `v${b.kubernetes_version.replace(/^v/, '')}` : '']
                              .filter(Boolean)
                              .join(' · ')}
                          </div>
                        ) : null}
                        {b.message && !ok ? <p className="mt-1 max-w-sm text-xs text-danger">{b.message}</p> : null}
                      </td>
                      <td className="px-2 py-1.5 text-xs tabular-nums text-text-dim">{formatBytes(b.size_bytes)}</td>
                      <td className="px-2 py-1.5 font-mono text-[11px] text-text-dim" title={b.sha256}>
                        {b.sha256 ? b.sha256.slice(0, 12) : '-'}
                      </td>
                      <td className="px-2 py-1.5">
                        <Badge tone={planTone(b.status as StepStatus)}>
                          {t(`provision.stepStatus.${b.status}`, { defaultValue: b.status })}
                        </Badge>
                      </td>
                      <td className="px-2 py-1.5 text-xs text-text-dim">
                        {b.created_at ? new Date(b.created_at).toLocaleString() : '-'}
                      </td>
                      <td className="whitespace-nowrap px-2 py-1.5 text-right">
                        {ok ? (
                          <Button type="button" variant="ghost" disabled={busy} onClick={() => download(b)}>
                            <Download className="h-4 w-4" />
                            {t('provision.backupDownload')}
                          </Button>
                        ) : null}
                        {ok && canRestore(plan) ? (
                          <Button
                            type="button"
                            variant="ghost"
                            disabled={disabled || mismatch}
                            title={
                              mismatch
                                ? t('provision.restoreVersionMismatch', {
                                    backup: b.kubernetes_version.replace(/^v/, ''),
                                    cluster: plan.kubernetes_version.replace(/^v/, ''),
                                  })
                                : undefined
                            }
                            onClick={() => restore(b)}
                          >
                            <RotateCcw className="h-4 w-4" />
                            {t('provision.backupRestore')}
                          </Button>
                        ) : null}
                        <Button type="button" variant="ghost" disabled={disabled} onClick={() => remove(b)}>
                          <Trash2 className="h-4 w-4" />
                          {t('provision.remove')}
                        </Button>
                      </td>
                    </tr>
                  )
                })}
              </tbody>
            </table>
          </div>
        )}
      </section>
    </Card>
  )
}
